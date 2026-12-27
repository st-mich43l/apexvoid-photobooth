package live

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// Scheduling of the models. There is at most one request, taken from the newest
// frame at the moment the models are free, so nothing ever queues. One goroutine
// owns the models for the life of the engine: they are opened once, never used
// concurrently, and closed after it ends.

const (
	workingLong      = 640 // the frame the skin segmentation crops from
	detectEvery      = 125 * time.Millisecond
	detectAtLeast    = 333 * time.Millisecond // however slow the machine
	maskRefresh      = 250 * time.Millisecond
	maskedFaces      = 4 // the largest; more faces are tracked but not segmented
	inferenceTimeout = 3 * time.Second
	failuresBeforeUs = 3
	retryAfterFail   = 5 * time.Second
	retryAfterAbsent = time.Minute
	shedFor          = 30 * time.Second
	tileScore        = 0.65 // a face only a tile sees needs this much (PE-3.0 measurements)
	regionsPerPass   = 3    // extra searches around tracks the whole-frame pass missed
)

type analysisRequest struct {
	revision uint64
	frame    *trackedFrame
	img      image.Image // the decoded camera frame; nobody writes to it
	orient   int
	// when it was asked for, when a worker took it, and when the detector was done:
	// only the evaluation reads them
	submitted, began, detected time.Time
}

// analysis is the engine's facial analysis.
type analysis struct {
	open   func() (FaceModel, error)
	model  FaceModel // owned by the worker goroutine
	name   string
	recipe string
	now    func() time.Time
	limits MaskLimits
	trace  *maskTrace // nil in the product

	mu       sync.Mutex
	active   bool
	started  bool
	closed   bool
	paused   int
	economy  bool // the preview is short of time: fewer, later model runs (never a looser mask)
	revision uint64
	gen      uint64
	faces    tracker
	pending  *analysisRequest
	ready    chan struct{}
	stop     chan struct{}
	done     chan struct{}
	busy     bool
	cancel   context.CancelFunc
	opened   bool
	absent   string // why the models cannot be opened
	failures int
	retryAt  time.Time
	offUntil time.Time
	last     time.Time // when the last request was made
	cost     time.Duration
	passes   uint64
	scaler   scaler // worker goroutine only

	detected                        int
	detects, segments               times
	detectCost, segmentCost, follow durations
	inferences, stale, errored      uint64
	late                            uint64 // frames that arrived after a newer one was followed
	lastSeq                         uint64 // newest frame the tracker has followed, of generation gen
	since                           time.Time
}

func newAnalysis(open func() (FaceModel, error), now func() time.Time) *analysis {
	return &analysis{open: open, name: vision.LiveModelName(), recipe: vision.LivePreprocessVersion, now: now, limits: defaultMaskLimits,
		ready: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
}

// setActive starts or stops looking at frames. Stopping forgets everything.
func (a *analysis) setActive(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.active == on {
		return
	}
	a.active = on
	a.resetLocked()
	if on {
		a.since = a.now()
		a.offUntil, a.retryAt, a.failures = time.Time{}, time.Time{}, 0
		if !a.started {
			a.started = true
			go a.work()
		}
	}
}

// reset forgets every face: another camera stream, or the operator left.
func (a *analysis) reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.resetLocked()
}

func (a *analysis) resetLocked() {
	a.revision++
	a.lastSeq = 0
	a.faces = tracker{lost: a.faces.lost, recovered: a.faces.recovered, cuts: a.faces.cuts}
	a.pending = nil
	a.detected = 0
	if a.cancel != nil {
		a.cancel()
	}
}

// pause holds back the models while something more important runs. Calls nest.
func (a *analysis) pause(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if on {
		a.paused++
		a.pending = nil
		if a.cancel != nil {
			a.cancel()
		}
	} else {
		a.paused--
	}
}

// setEconomy asks the analysis to do less: the detector at its slowest allowed
// pace and one mask at a time. Nothing about when a mask may be used changes, so
// masks only get older and are refused sooner.
func (a *analysis) setEconomy(on bool) {
	a.mu.Lock()
	a.economy = on
	a.mu.Unlock()
}

// state is the analysis state now.
func (a *analysis) state() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stateLocked()
}

// shed switches the analysis off for a while because the preview cannot keep up.
func (a *analysis) shed() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.offUntil = a.now().Add(shedFor)
	a.resetLocked()
}

func (a *analysis) shedding() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.now().Before(a.offUntil)
}

func (a *analysis) close() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed, a.active = true, false
	a.resetLocked()
	started := a.started
	close(a.stop)
	a.mu.Unlock()
	if started {
		<-a.done
	}
}

// observe follows the faces into a decoded camera frame, asks the models about
// it when they are free, and describes it. It returns nil while analysis is off.
func (a *analysis) observe(generation, seq uint64, at time.Time, img image.Image, orient int) *Faces {
	a.mu.Lock()
	active, off := a.active, a.now().Before(a.offUntil)
	revision := a.revision
	a.mu.Unlock()
	if !active {
		return nil
	}
	out := &Faces{Generation: generation, Frame: seq, CapturedAt: at, Orientation: orient, Model: a.name, Recipe: a.recipe}
	y, _, _, err := planesOf(img)
	if err != nil || !supportedOrientation(orient) {
		out.State = FacesUnsupported
		return out
	}
	out.SourceWidth, out.SourceHeight = y.w, y.h
	if off {
		out.State = FacesOverloaded
		return out
	}
	start := a.now()
	frame := newTrackedFrame(seq, at, y, orient)

	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.active {
		return nil
	}
	if a.revision != revision {
		// reset while this frame was being prepared: it says nothing about faces
		out.Revision, out.State = a.revision, a.stateLocked()
		return out
	}
	if a.gen != generation {
		a.gen = generation
		a.resetLocked()
	}
	if seq <= a.lastSeq {
		// Workers can finish two frames out of order. The tracker only moves
		// forward: an older frame is marked late rather than walking the tracks
		// back, and the engine does not show it (the newer one is on its way).
		a.late++
		out.Revision, out.State, out.Late = a.revision, a.stateLocked(), true
		return out
	}
	a.lastSeq = seq
	a.faces.advance(frame)
	out.Revision = a.revision
	out.List = a.faces.faces(a.limits)
	a.trace.observe(at, a.faces.tracks, a.limits)
	a.follow.add(a.now().Sub(start))
	out.State = a.stateLocked()
	a.submitLocked(frame, img, orient)
	return out
}

// current is the revision of what the analysis knows. A description made under
// another one is out of date.
func (a *analysis) current() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.revision
}

func (a *analysis) stateLocked() string {
	now := a.now()
	switch {
	case !a.active:
		return FacesOff
	case now.Before(a.offUntil):
		return FacesOverloaded
	case a.absent != "":
		return FacesUnavailable
	case a.failures >= failuresBeforeUs:
		return FacesFailing
	case a.paused > 0:
		return FacesPaused
	case !a.opened:
		return FacesStarting
	}
	return FacesRunning
}

// submitLocked hands this frame to the models if they are free and it is time.
func (a *analysis) submitLocked(frame *trackedFrame, img image.Image, orient int) {
	now := a.now()
	if a.busy || a.pending != nil || a.paused > 0 || now.Before(a.retryAt) {
		return
	}
	// slower machines ask less often, so inference never takes a whole core's time
	every := min(max(detectEvery, a.cost+a.cost/2), detectAtLeast)
	if a.economy {
		every = detectAtLeast
	}
	if now.Sub(a.last) < every {
		return
	}
	a.last = now
	a.pending = &analysisRequest{revision: a.revision, frame: frame, img: img, orient: orient, submitted: now}
	select {
	case a.ready <- struct{}{}:
	default:
	}
}

func (a *analysis) work() {
	defer close(a.done)
	defer func() {
		if a.model != nil {
			_ = a.model.Close()
			a.model = nil
		}
	}()
	for {
		select {
		case <-a.stop:
			return
		case <-a.ready:
		}
		a.mu.Lock()
		req := a.pending
		a.pending = nil
		if req == nil || a.paused > 0 {
			a.mu.Unlock()
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), inferenceTimeout)
		a.busy, a.cancel = true, cancel
		a.mu.Unlock()

		start := a.now()
		req.began = start
		err := a.run(ctx, req)
		cancelled := errors.Is(ctx.Err(), context.Canceled)
		cancel()

		a.mu.Lock()
		a.busy, a.cancel = false, nil
		switch {
		case a.model == nil: // the models could not be opened
		case cancelled:
			a.stale++
		case err != nil:
			a.errored++
			if a.failures++; a.failures >= failuresBeforeUs {
				a.retryAt = a.now().Add(retryAfterFail)
			}
		default:
			a.failures = 0
			a.cost = a.now().Sub(start)
		}
		a.mu.Unlock()
	}
}

// run is one request: find the faces of its frame, then segment the ones whose
// masks are due.
func (a *analysis) run(ctx context.Context, req *analysisRequest) (err error) {
	defer func() {
		if p := recover(); p != nil { // a bad output must not take the application down
			err = fmt.Errorf("live: facial analysis: %v", p)
		}
	}()
	if a.model == nil {
		model, err := a.open()
		a.mu.Lock()
		defer a.mu.Unlock()
		if err != nil {
			a.absent, a.retryAt = err.Error(), a.now().Add(retryAfterAbsent)
			return err
		}
		a.model, a.absent, a.opened = model, "", true
		return nil // opening took a while: this frame is no longer recent
	}
	work, err := workingImage(&a.scaler, req.img, req.orient, workingLong)
	if err != nil {
		return err
	}
	start := a.now()
	found, err := a.search(ctx, req, work)
	if err != nil {
		return err
	}
	pw, ph := req.frame.size()
	sx, sy := pw/float64(work.Rect.Dx()), ph/float64(work.Rect.Dy())
	dets := make([]detection, len(found))
	for i, f := range found {
		r := f.Bounds
		dets[i] = detection{box: Box{float64(r.Min.X), float64(r.Min.Y), float64(r.Dx()), float64(r.Dy())}.scaled(sx, sy), score: float64(f.Confidence)}
		for k, p := range f.Landmarks[:min(6, len(f.Landmarks))] {
			dets[i].marks[k] = Point{float64(p.X) * sx, float64(p.Y) * sy}
		}
	}

	a.mu.Lock()
	if req.revision != a.revision {
		a.stale++
		a.mu.Unlock()
		return nil
	}
	a.inferences++
	req.detected = a.now()
	a.detected = len(found)
	a.detects.add(a.now())
	a.detectCost.add(a.now().Sub(start))
	seen := a.faces.apply(req.frame, dets)
	due := a.faces.stale(maskRefresh, a.limits)
	largest := a.largestLocked()
	economy := a.economy
	if economy {
		largest = largest[:min(1, len(largest))]
	}
	a.mu.Unlock()

	budget := 1
	if len(due) > 1 && !economy {
		budget = 2
	}
	for _, id := range due {
		if budget == 0 || ctx.Err() != nil {
			break
		}
		if !slices.Contains(largest, id) {
			continue
		}
		for i, s := range seen {
			if s.track != id {
				continue
			}
			budget--
			if err := a.segment(ctx, req, work, found[i], s, 1/sx, 1/sy); err != nil {
				return err
			}
			break
		}
	}
	return nil
}

func (a *analysis) largestLocked() []int {
	list := slices.Clone(a.faces.tracks)
	slices.SortStableFunc(list, func(x, y *track) int {
		switch {
		case x.box.Size() > y.box.Size():
			return -1
		case x.box.Size() < y.box.Size():
			return 1
		}
		return 0
	})
	ids := []int{}
	for _, t := range list[:min(len(list), maskedFaces)] {
		ids = append(ids, t.id)
	}
	return ids
}

// search looks for faces: one pass over the whole frame; one around each known
// face that pass missed (a small face in a group); and on every other request one
// of the overlapping tiles, in turn, to discover faces too small for the whole.
func (a *analysis) search(ctx context.Context, req *analysisRequest, work *image.NRGBA) ([]vision.Face, error) {
	small := work
	if max(work.Rect.Dx(), work.Rect.Dy()) > 480 {
		small = halved(work)
	}
	found, err := a.model.Faces(ctx, small, small.Rect)
	if err != nil {
		return nil, err
	}
	up := float64(work.Rect.Dx()) / float64(small.Rect.Dx())
	for i := range found {
		found[i] = scaleFace(found[i], up)
	}
	add := func(more []vision.Face, floor float32) {
		for _, f := range more {
			if f.Confidence >= floor && !slices.ContainsFunc(found, func(o vision.Face) bool { return sameFaceBox(o.Bounds, f.Bounds) }) {
				found = append(found, f)
			}
		}
	}

	pw, ph := req.frame.size()
	ww, wh := float64(work.Rect.Dx()), float64(work.Rect.Dy())
	var known []image.Rectangle
	a.mu.Lock()
	for _, t := range a.faces.tracks {
		b := t.box.scaled(ww/pw, wh/ph)
		known = append(known, image.Rect(int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H)))
	}
	pass := a.passes
	a.passes++
	a.mu.Unlock()
	extra := 0
	for _, k := range known {
		if extra >= regionsPerPass || slices.ContainsFunc(found, func(f vision.Face) bool { return sameFaceBox(f.Bounds, k) }) {
			continue
		}
		side := int(2.5 * float64(max(k.Dx(), k.Dy())))
		if side >= min(work.Rect.Dx(), work.Rect.Dy()) {
			continue // the whole-frame pass already saw it at that size
		}
		if err := ctx.Err(); err != nil {
			return nil, err // cancelled: the next model call is not worth starting
		}
		c := image.Pt((k.Min.X+k.Max.X)/2, (k.Min.Y+k.Max.Y)/2)
		more, err := a.model.Faces(ctx, work, image.Rect(c.X-side/2, c.Y-side/2, c.X+side/2, c.Y+side/2))
		if err != nil {
			return nil, err
		}
		add(more, 0)
		extra++
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pass%2 == 0 {
		tiles := discoveryTiles(work.Rect)
		more, err := a.model.Faces(ctx, work, tiles[int(pass/2)%len(tiles)])
		if err != nil {
			return nil, err
		}
		add(more, tileScore)
	}
	slices.SortStableFunc(found, func(x, y vision.Face) int {
		return y.Bounds.Dx()*y.Bounds.Dy() - x.Bounds.Dx()*x.Bounds.Dy()
	})
	return found[:min(len(found), maxTracks)], nil
}

// discoveryTiles are overlapping squares of 60 % of the shorter side.
func discoveryTiles(b image.Rectangle) []image.Rectangle {
	side := max(1, min(b.Dx(), b.Dy())*6/10)
	steps := func(length int) []int {
		n := max(1, int(math.Ceil(float64(length-side)/(float64(side)*0.6)))+1)
		at := make([]int, n)
		for i := 1; i < n; i++ {
			at[i] = i * (length - side) / (n - 1)
		}
		return at
	}
	var out []image.Rectangle
	for _, y := range steps(b.Dy()) {
		for _, x := range steps(b.Dx()) {
			out = append(out, image.Rect(b.Min.X+x, b.Min.Y+y, b.Min.X+x+side, b.Min.Y+y+side))
		}
	}
	return out
}

func sameFaceBox(a, b image.Rectangle) bool {
	i := a.Intersect(b)
	if i.Empty() {
		return false
	}
	in := float64(i.Dx() * i.Dy())
	aa, ba := float64(a.Dx()*a.Dy()), float64(b.Dx()*b.Dy())
	return in/(aa+ba-in) > 0.3 || in/min(aa, ba) > 0.6
}

func scaleFace(f vision.Face, s float64) vision.Face {
	r := f.Bounds
	f.Bounds = image.Rect(int(float64(r.Min.X)*s), int(float64(r.Min.Y)*s), int(float64(r.Max.X)*s+0.5), int(float64(r.Max.Y)*s+0.5))
	marks := slices.Clone(f.Landmarks)
	for i := range marks {
		marks[i].X, marks[i].Y = marks[i].X*float32(s), marks[i].Y*float32(s)
	}
	f.Landmarks = marks
	return f
}

// segment computes one face's skin and gives it to its track, if the track is
// still the same face by the time it is done. toWork scales plane to working.
func (a *analysis) segment(ctx context.Context, req *analysisRequest, work *image.NRGBA, face vision.Face, seen sighting, toWorkX, toWorkY float64) error {
	start := a.now()
	region, err := a.model.Skin(ctx, work, face)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	a.segments.add(now)
	a.segmentCost.add(now.Sub(start))
	t := a.faces.find(seen.track)
	if req.revision != a.revision || t == nil || t.state != TrackTracked || t.overlap {
		a.stale++
		return nil
	}
	rot, known := t.rotAt(req.frame.seq)
	if !known {
		a.stale++ // the track did not exist in that frame: the mask has no pose to be compared with
		return nil
	}
	m := &faceMask{face: seen.box, look: patchOf(req.frame.pyr[0], seen.box), source: req.frame.seq, capturedAt: req.frame.at, computedAt: now,
		rot: rot, tone: region.Tone}
	m.roll, m.rolled = rollOf(seen.box, t.marks)
	if r := region.Alpha; r != nil {
		m.alpha = r
		m.place = Box{float64(r.Rect.Min.X), float64(r.Rect.Min.Y), float64(r.Rect.Dx()), float64(r.Rect.Dy())}.scaled(1/toWorkX, 1/toWorkY)
	}
	t.mask = m
	a.trace.mask(maskEvent{track: seen.track, captured: req.frame.at, submitted: req.submitted, began: req.began, detected: req.detected,
		segStart: start, done: now, hasAlpha: region.Alpha != nil})
	return nil
}

// durations keeps recent costs for percentiles.
type durations struct {
	d    [128]time.Duration
	n, i int
}

func (r *durations) add(d time.Duration) {
	r.d[r.i] = d
	r.i = (r.i + 1) % len(r.d)
	r.n = min(r.n+1, len(r.d))
}

func (r *durations) percentiles() (p50, p95 float64) {
	s := slices.Clone(r.d[:r.n])
	slices.Sort(s)
	return ms(percentile(s, .5)), ms(percentile(s, .95))
}
