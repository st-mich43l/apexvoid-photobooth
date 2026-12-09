package live

import (
	"image"
	"math"
	"time"
)

// A skin mask describes the frame it was computed from. It is shown on a later
// frame only by moving and scaling it with the face, and only while that is a
// fair description of what happened: recent, not moved far, not resized much,
// still looking like the same thing, and not covered by another face.

// MaskLimits say how far a mask may be carried. The values are measured, see
// docs/LIVE_FACE_TRACKING_BENCHMARKS.md.
type MaskLimits struct {
	Age   time.Duration // since the frame it was computed from
	Shift float64       // movement of the centre, of the face size
	Scale float64       // largest size ratio either way
	Like  float64       // least likeness to the segmented face
}

var defaultMaskLimits = MaskLimits{Age: 600 * time.Millisecond, Shift: 0.8, Scale: 1.25, Like: 0.6}

// faceMask is a mask and the frame it came from.
type faceMask struct {
	alpha      *image.Gray // nil: the segmenter saw no face's skin there
	place      Box         // of the alpha in the source frame, plane pixels
	face       Box         // the face box in the source frame, plane pixels
	look       patch       // what the face looked like then
	source     uint64
	capturedAt time.Time
	computedAt time.Time
}

// carried places the mask on a frame where the face is at now and looks like look.
func (m *faceMask) carried(now Box, look *patch, at time.Time, l MaskLimits) (Box, time.Duration, string) {
	age := max(0, at.Sub(m.capturedAt))
	if m.alpha == nil {
		return Box{}, age, HoldNotSkin
	}
	if age > l.Age {
		return Box{}, age, HoldAge
	}
	from, to := m.face.Center(), now.Center()
	scale := now.Size() / m.face.Size()
	if math.Hypot(to.X-from.X, to.Y-from.Y) > l.Shift*m.face.Size() || scale > l.Scale || scale < 1/l.Scale {
		return Box{}, age, HoldMoved
	}
	if likeness(&m.look, look) < l.Like {
		return Box{}, age, HoldChanged
	}
	pc := m.place.Center()
	c := Point{to.X + (pc.X-from.X)*scale, to.Y + (pc.Y-from.Y)*scale}
	return centred(c, m.place.W*scale, m.place.H*scale), age, HoldNone
}
