package live

import (
	"image"
	"math"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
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
	Tilt  float64       // turn of the face in the picture since the mask, radians
	Roll  float64       // change of the angle through the eyes since the mask, radians
	Cell  float64       // largest change of one of the 4×4 cells of the face (squared distance of normalised patches)
}

// Tilt and Roll are conservative: a turn of the head towards a shoulder moves
// the face's features out from under a mask that was computed upright, and the
// mask is only rotated again by the next segmentation. Cell is far above what
// moving a little changes and far below what a hand over a part of the face does
// (docs/PE5_3_LIVE_BEAUTY.md).
var defaultMaskLimits = MaskLimits{Age: 500 * time.Millisecond, Shift: 0.8, Scale: 1.25, Like: 0.6,
	Tilt: 8 * math.Pi / 180, Roll: 12 * math.Pi / 180, Cell: 0.12}

// faceMask is a mask and the frame it came from.
type faceMask struct {
	alpha      *image.Gray // nil: the segmenter saw no face's skin there
	place      Box         // of the alpha in the source frame, plane pixels
	face       Box         // the face box in the source frame, plane pixels
	look       patch       // what the face looked like then
	source     uint64
	capturedAt time.Time
	computedAt time.Time
	rot        float64 // the track's accumulated rotation in the source frame
	roll       float64 // angle through the eyes then
	rolled     bool    // roll is known
	tone       vision.SkinTone
}

// tilted reports that the head has turned in the picture since the mask was
// computed: by what the following saw, or by what the detector's eyes say.
func (m *faceMask) tilted(tr *track, l MaskLimits) bool {
	if l.Tilt > 0 && math.Abs(tr.rot-m.rot) > l.Tilt {
		return true
	}
	if l.Roll > 0 && m.rolled {
		if now, ok := rollOf(tr.box, tr.marks); ok && math.Abs(angleDiff(now, m.roll)) > l.Roll {
			return true
		}
	}
	return false
}

const cellsPerSide = 4

// keep says, for each cell of a 4×4 grid over the face, whether it still looks
// like it did when the mask was computed (255) or has changed (0): a hand, a
// pen or a sleeve that covers one part of the face leaves the whole face's
// likeness high enough to pass, but not that part. box is where the grid is,
// upright and normalised. A zero box means every cell is fine.
func (m *faceMask) keep(now *patch, box Box, l MaskLimits) (cells [cellsPerSide * cellsPerSide]uint8, at Box) {
	for i := range cells {
		cells[i] = 255
	}
	if l.Cell <= 0 {
		return cells, Box{}
	}
	const cell = patchSide / cellsPerSide
	changed := false
	for cy := 0; cy < cellsPerSide; cy++ {
		for cx := 0; cx < cellsPerSide; cx++ {
			var ssd float32
			for j := 0; j < cell; j++ {
				for i := 0; i < cell; i++ {
					k := (cy*cell+j)*patchSide + cx*cell + i
					d := m.look[k] - now[k]
					ssd += d * d
				}
			}
			if float64(ssd) > l.Cell {
				cells[cy*cellsPerSide+cx] = 0
				changed = true
			}
		}
	}
	if !changed {
		return cells, Box{}
	}
	return cells, box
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
