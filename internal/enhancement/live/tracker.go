package live

import (
	"math"
	"slices"
	"time"
)

const (
	maxTracks    = 8
	expireUnseen = 1200 * time.Millisecond // without the detector confirming it
	expireLost   = 700 * time.Millisecond
	missLost     = 2    // detector passes in a row without it: lost
	missGone     = 4    // and gone
	overlapIoU   = 0.12 // two faces this much over each other cannot be told apart safely
	sameIoU      = 0.65 // two tracks this much over each other are one
	frameGap     = 500 * time.Millisecond
	historyLen   = 64
	recentFrames = 24  // about a second: how late a detector result can be
	confirmScore = 0.8 // a first sighting this sure needs no second one
	lostLikeness = 0.3 // this unlike the face the detector last saw: it is covered or gone
	smoothCutoff = 1.5 // Hz at rest
	smoothBeta   = 0.08
)

// trackedFrame is a preview frame as the tracker keeps it: small and upright.
type trackedFrame struct {
	seq   uint64
	at    time.Time
	pyr   pyramid
	thumb thumb
}

func newTrackedFrame(seq uint64, at time.Time, y plane, orientation int) *trackedFrame {
	g := shrinkLuma(y, orientation)
	return &trackedFrame{seq: seq, at: at, pyr: buildPyramid(g), thumb: thumbOf(g)}
}

func (f *trackedFrame) size() (float64, float64) { return float64(f.pyr[0].w), float64(f.pyr[0].h) }

type position struct {
	seq uint64
	box Box
	rot float64
}

type track struct {
	id       int
	state    string
	box      Box      // measured: moved by the picture, corrected by the detector
	shown    Box      // smoothed
	marks    [6]Point // relative to the box
	score    float64
	quality  float64 // of the last following
	look     patch   // now
	seenLook patch   // when the detector last confirmed it
	hits     int
	misses   int
	seenAt   time.Time
	lostAt   time.Time
	overlap  bool
	mask     *faceMask
	history  []position
	smooth   [4]oneEuro
	rot      float64 // in-plane rotation accumulated since the track began, radians
}

func (t *track) remember(seq uint64, box Box) {
	if len(t.history) >= historyLen {
		t.history = append(t.history[:0], t.history[1:]...)
	}
	t.history = append(t.history, position{seq, box, t.rot})
}

// rotAt is the track's accumulated rotation in a given frame.
func (t *track) rotAt(seq uint64) (float64, bool) {
	for i := len(t.history) - 1; i >= 0; i-- {
		if t.history[i].seq == seq {
			return t.history[i].rot, true
		}
	}
	return 0, false
}

// was is where the track was in a given frame, if it existed then.
func (t *track) was(seq uint64) (Box, bool) {
	for i := len(t.history) - 1; i >= 0; i-- {
		if t.history[i].seq == seq {
			return t.history[i].box, true
		}
	}
	return Box{}, false
}

func (t *track) resetSmoothing() {
	for i := range t.smooth {
		t.smooth[i] = oneEuro{cutoff: smoothCutoff, beta: smoothBeta}
	}
}

func (t *track) show(dt float64) {
	c := t.box.Center()
	t.shown = centred(Point{t.smooth[0].filter(c.X, dt), t.smooth[1].filter(c.Y, dt)},
		t.smooth[2].filter(t.box.W, dt), t.smooth[3].filter(t.box.H, dt))
}

// sighting is a detection that belongs to a track: which one, and where that face
// was in the frame the detector looked at.
type sighting struct {
	track int
	box   Box
}

// detection is one detector result in plane pixels.
type detection struct {
	box   Box
	marks [6]Point
	score float64
}

func (d detection) relativeMarks() (m [6]Point) {
	for i, p := range d.marks {
		m[i] = Point{(p.X - d.box.X) / d.box.W, (p.Y - d.box.Y) / d.box.H}
	}
	return m
}

// tracker follows the faces of one camera stream. It is not safe for concurrent use.
type tracker struct {
	tracks    []*track
	prev      *trackedFrame
	recent    []*trackedFrame // since the last cut, in the order they were followed
	next      int
	lost      uint64 // faces whose following broke
	recovered uint64 // and was picked up again
	cuts      uint64 // scene changes and gaps that dropped everything
}

func (t *tracker) lose(tr *track, at time.Time) {
	if tr.state != TrackLost {
		tr.state, tr.lostAt, tr.mask = TrackLost, at, nil
		t.lost++
	}
}

// advance follows every face from the previous frame into this one.
func (t *tracker) advance(f *trackedFrame) {
	prev := t.prev
	t.prev = f
	if len(t.recent) >= recentFrames {
		t.recent = append(t.recent[:0], t.recent[1:]...)
	}
	t.recent = append(t.recent, f)
	if prev == nil {
		return
	}
	gap := f.at.Sub(prev.at).Abs() // workers may finish two frames out of order
	if gap > frameGap || prev.pyr[0].w != f.pyr[0].w || prev.pyr[0].h != f.pyr[0].h || sceneChanged(&prev.thumb, &f.thumb) {
		if len(t.tracks) > 0 {
			t.cuts++
		}
		t.tracks = nil
		t.recent = append(t.recent[:0], f)
		return
	}
	dt := max(0.005, gap.Seconds())
	w, h := f.size()
	for _, tr := range t.tracks {
		if tr.state != TrackLost {
			m, ok := medianFlow(&prev.pyr, &f.pyr, tr.box)
			tr.quality = m.quality
			if ok {
				tr.box = m.box
				tr.rot += m.rot
			} else {
				t.lose(tr, f.at)
			}
		}
		tr.look = patchOf(f.pyr[0], tr.box)
		if tr.state != TrackLost && likeness(&tr.look, &tr.seenLook) < lostLikeness {
			t.lose(tr, f.at)
		}
		tr.show(dt)
		tr.remember(f.seq, tr.box)
	}
	t.tracks = slices.DeleteFunc(t.tracks, func(tr *track) bool {
		return f.at.Sub(tr.seenAt) > expireUnseen || (tr.state == TrackLost && f.at.Sub(tr.lostAt) > expireLost) || tr.box.visible(w, h) < 0.35
	})
	t.overlaps()
}

// apply takes in the detector results of an earlier frame ref. It returns the
// sighting of every detection that now belongs to a track, by detection index.
func (t *tracker) apply(ref *trackedFrame, found []detection) map[int]sighting {
	cur := t.prev
	if cur == nil || cur.pyr[0].w != ref.pyr[0].w || cur.pyr[0].h != ref.pyr[0].h {
		return nil
	}
	var known []*track // tracks that existed in ref
	var boxes []Box
	for _, tr := range t.tracks {
		if box, ok := tr.was(ref.seq); ok {
			known, boxes = append(known, tr), append(boxes, box)
		}
	}
	detBoxes := make([]Box, len(found))
	for i, d := range found {
		detBoxes[i] = d.box
	}
	m := associate(boxes, detBoxes)
	out := map[int]sighting{}
	drop := map[*track]bool{}
	for _, i := range m.ambiguous {
		drop[known[i]] = true
		t.lost++
	}
	taken := make([]bool, len(found))
	matched := map[*track]bool{}
	for d, i := range m.pairs {
		tr, det, was := known[i], found[d], boxes[i]
		taken[d], matched[tr] = true, true
		tr.score, tr.misses, tr.seenAt = det.score, 0, ref.at
		tr.hits++
		tr.seenLook = patchOf(ref.pyr[0], det.box)
		if tr.state == TrackLost {
			// where it was left means nothing now: find it again from the detection
			box, rot, ok := t.bring(ref, det.box)
			if !ok {
				continue
			}
			// the rotation goes on from the detector's frame: a mask made from that
			// frame is compared with it (faceMask.tilted)
			then, _ := tr.rotAt(ref.seq)
			tr.box, tr.state, tr.quality, tr.rot = box, TrackTracked, 1, then+rot
			tr.look = patchOf(cur.pyr[0], box)
			tr.resetSmoothing()
			tr.show(1)
			tr.remember(cur.seq, box)
			t.recovered++
			out[d] = sighting{tr.id, det.box}
			continue
		}
		// the picture says how it moved since ref, the detector where it was:
		// correct gently when they nearly agree, at once when they do not
		a, b := was.Center(), det.box.Center()
		alpha := 0.4
		if math.Hypot(b.X-a.X, b.Y-a.Y) > 0.15*was.Size() || math.Abs(det.box.Size()/was.Size()-1) > 0.2 {
			alpha = 1
		}
		sw, sh := 1+alpha*(det.box.W/was.W-1), 1+alpha*(det.box.H/was.H-1)
		move := Point{alpha * (b.X - a.X), alpha * (b.Y - a.Y)}
		fix := func(box Box) Box {
			c := box.Center()
			return centred(Point{c.X + move.X, c.Y + move.Y}, box.W*sw, box.H*sh)
		}
		tr.box = fix(tr.box)
		for k := range tr.history {
			tr.history[k].box = fix(tr.history[k].box)
		}
		rel := det.relativeMarks()
		for k := range tr.marks {
			tr.marks[k] = Point{tr.marks[k].X + 0.5*(rel[k].X-tr.marks[k].X), tr.marks[k].Y + 0.5*(rel[k].Y-tr.marks[k].Y)}
		}
		if tr.state == TrackTentative && tr.hits >= 2 {
			tr.state = TrackTracked
		}
		out[d] = sighting{tr.id, fix(was)}
	}
	for _, tr := range known {
		if matched[tr] || drop[tr] {
			continue
		}
		tr.misses++
		if tr.misses >= missGone {
			drop[tr] = true
		} else if tr.misses >= missLost || tr.state == TrackTentative {
			t.lose(tr, cur.at)
		}
	}
	t.tracks = slices.DeleteFunc(t.tracks, func(tr *track) bool { return drop[tr] })

	for d, det := range found {
		if taken[d] || len(t.tracks) >= maxTracks {
			continue
		}
		box, rot, ok := t.bring(ref, det.box)
		if !ok || slices.ContainsFunc(t.tracks, func(tr *track) bool { return tr.box.IoU(box) > sameIoU }) {
			continue
		}
		t.next++
		tr := &track{id: t.next, state: TrackTentative, box: box, marks: det.relativeMarks(), score: det.score, quality: 1,
			look: patchOf(cur.pyr[0], box), seenLook: patchOf(ref.pyr[0], det.box), hits: 1, seenAt: ref.at}
		if det.score >= confirmScore {
			tr.state = TrackTracked
		}
		tr.resetSmoothing()
		tr.show(1)
		tr.remember(ref.seq, det.box)
		tr.rot = rot // turned since the detector's frame
		if cur.seq != ref.seq {
			tr.remember(cur.seq, box)
		}
		t.tracks = append(t.tracks, tr)
		out[d] = sighting{tr.id, det.box}
	}
	t.overlaps()
	return out
}

// bring finds a box of an earlier frame in the current one by following it
// through every frame in between: each step is small, the whole may not be. rot is
// how far it turned on the way, radians.
func (t *tracker) bring(ref *trackedFrame, box Box) (at Box, rot float64, ok bool) {
	first := slices.IndexFunc(t.recent, func(f *trackedFrame) bool { return f.seq == ref.seq })
	if first < 0 {
		return box, 0, false // from before a cut, or too long ago
	}
	for i := first + 1; i < len(t.recent); i++ {
		m, ok := medianFlow(&t.recent[i-1].pyr, &t.recent[i].pyr, box)
		if !ok {
			return box, 0, false
		}
		box = m.box
		rot += m.rot
	}
	return box, rot, true
}

// overlaps marks faces that cover each other and merges tracks of one face.
func (t *tracker) overlaps() {
	for _, tr := range t.tracks {
		tr.overlap = false
	}
	gone := map[*track]bool{}
	for i, a := range t.tracks {
		for _, b := range t.tracks[i+1:] {
			if gone[a] || gone[b] {
				continue
			}
			switch iou := a.box.IoU(b.box); {
			case iou > sameIoU:
				gone[b] = true // the younger one
			case iou > overlapIoU:
				a.overlap, b.overlap = true, true
				a.mask, b.mask = nil, nil // only what is computed after they part is used
			}
		}
	}
	if len(gone) > 0 {
		t.tracks = slices.DeleteFunc(t.tracks, func(tr *track) bool { return gone[tr] })
	}
}

func (t *tracker) find(id int) *track {
	for _, tr := range t.tracks {
		if tr.id == id {
			return tr
		}
	}
	return nil
}

// faces describes the tracks on the current frame.
func (t *tracker) faces(limits MaskLimits) []Face {
	f := t.prev
	if f == nil {
		return nil
	}
	w, h := f.size()
	out := make([]Face, 0, len(t.tracks))
	for _, tr := range t.tracks {
		face := Face{Track: tr.id, State: tr.state, Box: tr.shown.scaled(1/w, 1/h),
			Confidence: max(0, min(1, tr.score*min(1, tr.quality/0.8)))}
		for k, m := range tr.marks {
			face.Landmarks[k] = Point{(tr.shown.X + m.X*tr.shown.W) / w, (tr.shown.Y + m.Y*tr.shown.H) / h}
		}
		switch {
		case tr.state == TrackLost:
			face.Hold, face.Confidence = HoldLost, 0
		case tr.state == TrackTentative:
			face.Hold = HoldTentative
		case tr.overlap:
			face.Hold = HoldOverlap
		case tr.box.visible(w, h) < 0.7:
			face.Hold = HoldEdge
		case tr.mask == nil:
			face.Hold = HoldNoMask
		default:
			place, age, hold := tr.mask.carried(tr.box, &tr.look, f.at, limits)
			if hold == HoldNone && tr.mask.tilted(tr, limits) {
				hold = HoldTilt
			}
			if face.Hold = hold; hold == HoldNone {
				face.Skin = &Skin{Alpha: tr.mask.alpha, Place: place.scaled(1/w, 1/h), Source: tr.mask.source,
					CapturedAt: tr.mask.capturedAt, ComputedAt: tr.mask.computedAt, Age: age, Tone: tr.mask.tone}
				face.Skin.Keep, face.Skin.KeepBox = tr.mask.keep(&tr.look, tr.box.scaled(1/w, 1/h), limits)
			}
		}
		out = append(out, face)
	}
	return out
}

// stale lists the tracks that need a segmentation, the most urgent first. A mask
// is renewed before it expires: when it is refresh old or has been carried half
// as far as allowed.
func (t *tracker) stale(refresh time.Duration, limits MaskLimits) []int {
	f := t.prev
	if f == nil {
		return nil
	}
	w, h := f.size()
	type want struct {
		id      int
		urgency float64
	}
	var list []want
	for _, tr := range t.tracks {
		if tr.state != TrackTracked || tr.overlap || tr.box.visible(w, h) < 0.7 {
			continue
		}
		urgency := 1e9 + tr.box.Size() // never segmented: first, larger faces first
		if m := tr.mask; m != nil {
			age := f.at.Sub(m.capturedAt)
			half := limits
			half.Shift, half.Scale = limits.Shift/2, 1+(limits.Scale-1)/2
			_, _, hold := m.carried(tr.box, &tr.look, f.at, half)
			if age < refresh && (hold == HoldNone || hold == HoldNotSkin) {
				continue
			}
			urgency = age.Seconds()
		}
		list = append(list, want{tr.id, urgency})
	}
	slices.SortStableFunc(list, func(a, b want) int {
		switch {
		case a.urgency > b.urgency:
			return -1
		case a.urgency < b.urgency:
			return 1
		}
		return 0
	})
	ids := make([]int, len(list))
	for i, v := range list {
		ids[i] = v.id
	}
	return ids
}
