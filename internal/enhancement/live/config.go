package live

import (
	"fmt"
	"runtime"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

// Quality names. Each is a ceiling: frames are never enlarged and the camera is
// never asked for more than it already sends.
const (
	Performance = "performance"
	Balanced    = "balanced"
	Quality     = "quality"
)

// Level is one step of the quality ladder.
type Level struct {
	Name     string  `json:"name"`
	MaxShort int     `json:"maxShort"` // short side of the processed frame
	MaxFPS   float64 `json:"maxFps"`   // processing is not attempted faster than this
}

// ladder runs from the most to the least expensive. "reduced" is only reached
// by adapting: it is not a setting.
var ladder = []Level{
	{Quality, 1080, 30},
	{Balanced, 720, 24},
	{Performance, 480, 24},
	{"reduced", 480, 15},
}

func levelIndex(quality string) int {
	for i, l := range ladder[:3] {
		if l.Name == quality {
			return i
		}
	}
	return 1
}

// Recipe is the look to show.
type Recipe struct {
	Enabled bool               // false: show the camera's frames as they are
	Config  enhancement.Config // colour only; its Beauty and grain are not applied live
	// Beauty is the live retouch asked for (PE-5.3): skin only, before the colour
	// look. It is separate from Config so that a retouch with the Original colour
	// is not mistaken for nothing to do.
	Beauty enhancement.BeautyConfig
	// MaxFaces is how many faces are retouched at most (default 2, at most 2).
	MaxFaces int
	Name     string // for status, e.g. a style id
}

// Faces retouched at most. Two is what a booth shows; more would cost every
// viewer's frame rate for faces nobody is looking at.
const maxBeautyFaces = 2

func (r Recipe) maxFaces() int {
	if r.MaxFaces <= 0 {
		return maxBeautyFaces
	}
	return min(r.MaxFaces, maxBeautyFaces)
}

// params are the strengths of the retouch: the same five controls as the still
// pass, with the same meaning.
func (r Recipe) params() retouchParams {
	b := r.Beauty
	return retouchParams{smoothing: float32(b.Smoothing), tone: float32(b.ToneBalance), light: float32(b.Illumination),
		texture: float32(b.TexturePreservation), redness: float32(b.RednessCorrection)}
}

// colour reports that frames are to be graded.
func (r Recipe) colour() bool {
	c := r.Config
	c.Beauty = enhancement.BeautyConfig{}
	return r.Enabled && !c.IsIdentity()
}

// retouch reports that skin is to be retouched.
func (r Recipe) retouch() bool { return r.Enabled && !r.Beauty.IsIdentity() }

// bypass reports a recipe that leaves frames untouched.
func (r Recipe) bypass() bool { return !r.colour() && !r.retouch() }

func (r Recipe) key() string {
	if r.bypass() {
		return "raw"
	}
	c := r.Config
	c.Beauty = enhancement.BeautyConfig{}
	if r.retouch() {
		c.Beauty = r.Beauty
		return c.Hash() + fmt.Sprintf("+faces%d", r.maxFaces())
	}
	return c.Hash()
}

// Options size the engine. Zero values are the product's.
type Options struct {
	// Workers is how many frames are processed at once (default: half the
	// logical CPUs, at most 2). It is the whole CPU budget of the preview.
	Workers int
	// YieldFPS is the processing rate while something more important runs.
	YieldFPS float64
	// Faces opens the models for facial analysis, the first time someone asks
	// for it. nil: there is no facial analysis.
	Faces func() (FaceModel, error)

	// tests replace the pixel work and the clock, and keep analysis on a slow machine
	render    renderFunc
	now       func() time.Time
	keepFaces bool
	trace     *maskTrace // the evaluation tests record what happens to the masks
}

func (o *Options) defaults() {
	if o.Workers <= 0 {
		o.Workers = min(2, max(1, runtime.NumCPU()/2))
	}
	if o.YieldFPS <= 0 {
		o.YieldFPS = 8
	}
	if o.now == nil {
		o.now = time.Now
	}
}

// Limits on what the engine will decode.
const (
	maxSide   = 4096
	maxPixels = 12_600_000
)
