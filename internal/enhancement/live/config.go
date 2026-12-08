package live

import (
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
	Config  enhancement.Config // colour only; Beauty and grain are not applied live
	Name    string             // for status, e.g. a style id
}

// bypass reports a recipe that leaves frames untouched.
func (r Recipe) bypass() bool {
	c := r.Config
	c.Beauty = enhancement.BeautyConfig{}
	return !r.Enabled || c.IsIdentity()
}

func (r Recipe) key() string {
	if r.bypass() {
		return "raw"
	}
	c := r.Config
	c.Beauty = enhancement.BeautyConfig{}
	return c.Hash()
}

// Options size the engine. Zero values are the product's.
type Options struct {
	// Workers is how many frames are processed at once (default: half the
	// logical CPUs, at most 2). It is the whole CPU budget of the preview.
	Workers int
	// YieldFPS is the processing rate while something more important runs.
	YieldFPS float64

	// tests replace the pixel work and the clock
	render renderFunc
	now    func() time.Time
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
