package live

import (
	"image"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// Live beauty (PE-5.3): which faces of a frame may be retouched, and how much
// work is given to it.
//
// The retouch itself is retouch.go. This file decides, for every frame, whether
// the mask of a face may be used at all. A mask is a statement about one frame
// of one camera stream; it is used only if every part of the statement still
// holds for the frame being rendered. When something does not hold, the face is
// left as the camera saw it, at once: there is no fade out, because it would
// keep applying an effect to pixels that are no longer skin. A face whose mask
// becomes valid is eased in (PE-5.4): every frame of that has a valid mask.

// Stages of the beauty ladder, in the order they are given up when the preview
// cannot keep up. Colour quality is only reduced after the last one.
const (
	stageFull    = iota // up to two faces, full retouch
	stageOne            // one face
	stageLite           // one face, without the texture restore and the chroma stage
	stageEconomy        // and the analysis does less (slower detection, one mask)
	stageOff            // beauty is off, colour stays
)

// Budgets of the beauty stage, over the most recent frames.
const (
	beautyBudgetP95   = 15 * time.Millisecond // the retouch of one frame, above this a stage is given up
	beautyComfortP95  = 9 * time.Millisecond  // below this (and a calm preview) a stage may be taken back
	minFaceConfidence = 0.5
	// a face that is selected stays selected unless another is this much larger
	stickyRatio = 1.5
	// a face's retouch reaches full strength this long after its mask became valid,
	// starting at easeFirst: without it every mask that returns is a visible step
	easeIn    = 300 * time.Millisecond
	easeFirst = 0.125
)

// BeautyStatus is the operator's view of the live retouch. Counts and
// durations only.
type BeautyStatus struct {
	Requested bool   `json:"requested"` // the look asks for a retouch
	Active    bool   `json:"active"`    // frames are retouched now
	Available bool   `json:"available"` // the models can be used
	Reason    string `json:"reason,omitempty"`
	Stage     int    `json:"stage"` // 0 full … 4 off
	MaxFaces  int    `json:"maxFaces"`
	Faces     int    `json:"faces"` // enhanced in the latest frame
	// over the most recent frames, milliseconds
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	// totals
	Frames        uint64            `json:"frames"`        // frames with at least one enhanced face
	FacesEnhanced uint64            `json:"facesEnhanced"` // faces retouched, summed over frames
	Rejected      uint64            `json:"rejected"`      // masks not used, summed over frames
	Reasons       map[string]uint64 `json:"reasons"`       // by reason
	Steps         uint64            `json:"steps"`         // times a stage was given up
}

// frameFacts is what the renderer knows about the frame the faces must match.
type frameFacts struct {
	generation uint64
	seq        uint64
	at         time.Time
	width      int // of the camera frame, stored orientation
	height     int
	orient     int
}

// skinGuard decides which faces of a description may be retouched.
type skinGuard struct {
	revision func() uint64 // of the analysis now
	limits   MaskLimits

	mu       sync.Mutex
	gen, rev uint64
	chosen   []int
	eased    map[int]*easing // by track: faces chosen now or less than easeIn ago
	seq      uint64          // newest frame eased describes
	reasons  map[string]uint64
	rejected uint64

	trace *maskTrace     // nil in the product
	whole string         // trace: why the last frame was refused as a whole
	why   map[int]string // trace: why each refused face of it was refused
}

// pickedFace is a face that may be retouched, and how much of the retouch it gets.
type pickedFace struct {
	Face
	strength float64 // 0..1
}

func newSkinGuard(revision func() uint64) *skinGuard {
	return &skinGuard{revision: revision, limits: defaultMaskLimits, reasons: map[string]uint64{}, eased: map[int]*easing{}}
}

// reset forgets the selection: another camera stream or a new analysis.
func (g *skinGuard) reset() {
	g.mu.Lock()
	g.forget()
	g.mu.Unlock()
}

// forget drops the selection and every ease-in; the caller holds the lock.
func (g *skinGuard) forget() {
	g.chosen, g.seq = nil, 0
	clear(g.eased)
}

func (g *skinGuard) reject(why string, n int) {
	g.reasons[why] += uint64(n)
	g.rejected += uint64(n)
}

// refuseAll rejects every face of a description for one reason.
func (g *skinGuard) refuseAll(why string, n int) {
	g.reject(why, n)
	g.whole = why
}

// choose returns the faces of f that may be retouched in the frame described by
// fr, at most limit of them. Everything that says otherwise rejects the face:
//
//   - the description is of another camera stream, another analysis, another
//     frame, another picture size or orientation
//   - the face is not tracked, has no mask, or has a reason to hold it
//   - the mask is older than the limit (500 ms, unchanged since PE-5.2), or from
//     a frame that has not happened yet
//   - the detector's confidence is low
//   - the region is not a sensible part of the picture
func (g *skinGuard) choose(f *Faces, fr frameFacts, limit int) []pickedFace {
	if f != nil && f.Late {
		return nil // says nothing about its faces, and is not shown
	}
	rev := g.revision()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.gen != fr.generation || g.rev != rev {
		g.gen, g.rev = fr.generation, rev
		g.forget()
	}
	picked := g.ease(g.valid(f, fr, rev, limit), fr)
	g.trace.frame(fr, f, g.whole, g.why, picked)
	return picked
}

// easing is how far one face's retouch has come in.
type easing struct {
	level float64   // 0..1, in the last frame the face was chosen
	at    time.Time // capture time of that frame
	on    bool      // that was the newest frame
}

// ease says how much of the retouch each chosen face gets: a little in the first
// frame, all of it after easeIn. A face that is not chosen in a frame gets nothing
// in that frame. When it returns it has lost as much as the gap was long: after a
// frame or two it carries on nearly where it was, after easeIn it starts again.
func (g *skinGuard) ease(faces []Face, fr frameFacts) []pickedFace {
	newest := fr.seq >= g.seq // two workers may get here out of order: an older frame changes nothing
	if newest {
		g.seq = fr.seq
		maps.DeleteFunc(g.eased, func(id int, e *easing) bool {
			if slices.ContainsFunc(faces, func(f Face) bool { return f.Track == id }) {
				return false
			}
			e.on = false
			return fr.at.Sub(e.at) >= easeIn
		})
	}
	var out []pickedFace
	for _, f := range faces {
		e := g.eased[f.Track]
		if e == nil {
			e = &easing{level: easeFirst, at: fr.at, on: true}
			if newest {
				g.eased[f.Track] = e
			}
		} else if newest {
			passed := max(0, float64(fr.at.Sub(e.at))/float64(easeIn))
			if e.on {
				e.level = min(1, e.level+passed*(1-easeFirst))
			} else {
				e.level = max(easeFirst, e.level-passed)
			}
			e.at, e.on = fr.at, true
		}
		out = append(out, pickedFace{f, e.level})
	}
	return out
}

// valid is choose without the easing; the caller holds the lock.
func (g *skinGuard) valid(f *Faces, fr frameFacts, rev uint64, limit int) []Face {
	g.whole, g.why = "", nil
	if f == nil || len(f.List) == 0 || limit <= 0 {
		return nil
	}
	switch {
	case f.Generation != fr.generation:
		g.refuseAll("generation", len(f.List))
		return nil
	case f.Revision != rev:
		g.refuseAll("revision", len(f.List))
		return nil
	case f.Frame != fr.seq:
		g.refuseAll("frame", len(f.List))
		return nil
	case f.SourceWidth != fr.width || f.SourceHeight != fr.height || f.Orientation != fr.orient:
		g.refuseAll("geometry", len(f.List))
		return nil
	case f.State != FacesRunning:
		g.refuseAll("analysis_"+f.State, len(f.List))
		return nil
	}
	var ok []Face
	for _, face := range f.List {
		if why := g.faultOf(face, fr); why != "" {
			g.reject(why, 1)
			if g.trace != nil {
				if g.why == nil {
					g.why = map[int]string{}
				}
				g.why[face.Track] = why
			}
			continue
		}
		ok = append(ok, face)
	}
	return g.pick(ok, limit)
}

func (g *skinGuard) faultOf(face Face, fr frameFacts) string {
	s := face.Skin
	switch {
	case face.Hold != HoldNone:
		return "hold_" + face.Hold
	case s == nil || s.Alpha == nil:
		return "no_skin"
	case face.State != TrackTracked:
		return "track_" + face.State
	case face.Confidence < minFaceConfidence:
		return "confidence"
	case s.Source > fr.seq || fr.at.Sub(s.CapturedAt) > g.limits.Age || fr.at.Before(s.CapturedAt):
		return "age"
	case s.Place.W <= 0 || s.Place.H <= 0 || s.Place.W > 1.5 || s.Place.H > 1.5 || math.IsNaN(s.Place.X+s.Place.Y):
		return "geometry"
	}
	c := s.Place.Center()
	if c.X < 0 || c.X > 1 || c.Y < 0 || c.Y > 1 {
		return "geometry"
	}
	return ""
}

// pick chooses up to limit faces and keeps the choice steady from frame to
// frame: a face that was chosen stays unless another is clearly larger, so two
// similar faces never take turns.
func (g *skinGuard) pick(faces []Face, limit int) []Face {
	if len(faces) == 0 {
		return nil
	}
	area := func(f Face) float64 { return f.Box.W * f.Box.H }
	byArea := slices.Clone(faces)
	slices.SortStableFunc(byArea, func(a, b Face) int {
		switch {
		case area(a) > area(b):
			return -1
		case area(a) < area(b):
			return 1
		}
		return a.Track - b.Track
	})
	var out []Face
	for _, id := range g.chosen {
		if i := slices.IndexFunc(byArea, func(f Face) bool { return f.Track == id }); i >= 0 && len(out) < limit {
			out = append(out, byArea[i])
		}
	}
	for _, f := range byArea {
		if len(out) >= limit {
			break
		}
		if !slices.ContainsFunc(out, func(o Face) bool { return o.Track == f.Track }) {
			out = append(out, f)
		}
	}
	// a clearly larger face that is not chosen takes the place of the smallest that is
	for _, f := range byArea {
		if slices.ContainsFunc(out, func(o Face) bool { return o.Track == f.Track }) {
			continue
		}
		small := 0
		for i := range out {
			if area(out[i]) < area(out[small]) {
				small = i
			}
		}
		if area(f) > stickyRatio*area(out[small]) {
			out[small] = f
		}
		break
	}
	g.chosen = g.chosen[:0]
	for _, f := range out {
		g.chosen = append(g.chosen, f.Track)
	}
	return out
}

func (g *skinGuard) snapshot() (reasons map[string]uint64, rejected uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	reasons = make(map[string]uint64, len(g.reasons))
	for k, v := range g.reasons {
		reasons[k] = v
	}
	return reasons, g.rejected
}

// regionsOf places the chosen faces in a w×h frame of stored orientation: where
// each may be retouched, how wide its smoothing window is, and its own skin
// colour. alpha receives the union of their masks.
func regionsOf(f *Faces, chosen []pickedFace, w, h int, alpha *image.Gray) []skinRegion {
	clear(alpha.Pix)
	out := make([]skinRegion, 0, len(chosen))
	for _, face := range chosen {
		s := face.Skin
		f.writeSkin(alpha, s)
		protectFeatures(alpha, f.Orientation, face.Face, w, h)
		a := storedFromUpright(f.Orientation, Point{s.Place.X, s.Place.Y})
		b := storedFromUpright(f.Orientation, Point{s.Place.X + s.Place.W, s.Place.Y + s.Place.H})
		rect := image.Rect(int(min(a.X, b.X)*float64(w)), int(min(a.Y, b.Y)*float64(h)),
			int(max(a.X, b.X)*float64(w))+1, int(max(a.Y, b.Y)*float64(h))+1).Intersect(image.Rect(0, 0, w, h))
		// the face's size in pixels, whichever way the frame is stored
		size := math.Sqrt(face.Box.W * face.Box.H * float64(w) * float64(h))
		radius := min(5, max(1, int(0.011*size+0.5)))
		t := s.Tone
		out = append(out, skinRegion{rect: rect, radius: radius, held: float32(1 - face.strength), tone: skinTone{y: float32(t.Y), cb: float32(t.Cb), cr: float32(t.Cr), ok: t.OK}})
	}
	return out
}

// protectFeatures keeps the retouch off the eyes, nose tip, mouth and ears of a
// face where the tracker has them in this very frame. The mask has holes there
// from when it was made; the face may have moved since, and a mask carried a few
// frames is a few pixels off, so a hole alone would let the retouch land on a
// moving eye. Only ever lowers alpha, and only for this face's own features.
func protectFeatures(alpha *image.Gray, orient int, face Face, w, h int) {
	if face.State != TrackTracked {
		return
	}
	turned := orient == 6 || orient == 8 // stored sideways: upright width runs down the stored picture
	for i, lm := range face.Landmarks {
		rx, ry := vision.ProtectedRadii(i)
		hr, vr := rx*face.Box.W*float64(w), ry*face.Box.H*float64(h)
		if turned {
			hr, vr = ry*face.Box.H*float64(w), rx*face.Box.W*float64(h)
		}
		if hr < 0.5 || vr < 0.5 {
			continue
		}
		c := storedFromUpright(orient, lm)
		cx, cy := c.X*float64(w), c.Y*float64(h)
		x0, x1 := max(0, int(cx-1.25*hr)), min(w, int(cx+1.25*hr)+2)
		y0, y1 := max(0, int(cy-1.25*vr)), min(h, int(cy+1.25*vr)+2)
		for y := y0; y < y1; y++ {
			row := alpha.Pix[y*alpha.Stride:]
			for x := x0; x < x1; x++ {
				if k := vision.ProtectedKeep(math.Hypot((float64(x)+0.5-cx)/hr, (float64(y)+0.5-cy)/vr)); k < 1 {
					row[x] = uint8(float64(row[x])*k + 0.5)
				}
			}
		}
	}
}
