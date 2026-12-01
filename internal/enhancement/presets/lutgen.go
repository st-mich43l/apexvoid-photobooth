package presets

import (
	"math"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
)

// The built-in LUTs are ORIGINAL ApexVoid work, generated from the functions
// below (no third-party LUT was copied or sampled). They hold hue-selective
// colour changes that the parametric controls cannot express. The committed
// .cube files in assets/ must equal Generate…() output; the test
// TestBuiltinLUTAssetsAreReproducible checks it (go test -run that -update
// rewrites them).
//
// Every shift is scaled down on skin-like colours (skinGuard), keeps the
// pixel's luma, and leaves neutrals untouched (shifts scale with saturation).

const builtinLUTSize = 17

var builtinLUTs = map[string]func(r, g, b float64) (float64, float64, float64){
	"golden-film": goldenFilm,
	"retro-90s":   retro90s,
}

// GenerateBuiltinLUT returns the generated table for a built-in LUT name.
func GenerateBuiltinLUT(name string) *lut.Table {
	f := builtinLUTs[name]
	if f == nil {
		return nil
	}
	return lut.Generate("ApexVoid "+name+" (original, generated)", builtinLUTSize, f)
}

// goldenFilm: warm analogue colour. Greens lean olive, blues lean teal and
// soften, reds lean slightly orange, yellow/orange saturation is capped.
func goldenFilm(r, g, b float64) (float64, float64, float64) {
	return hueShift(r, g, b, func(h, s float64) (dh, ks float64) {
		dh = -22*bump(h, 120, 55) - 12*bump(h, 215, 40) + 6*bump(h, 0, 22)
		ks = (1 - 0.22*bump(h, 120, 55)) * (1 - 0.15*bump(h, 215, 40)) * (1 - 0.14*bump(h, 48, 24))
		return
	})
}

// retro90s: restrained vintage print. Magentas and purples fade and drift
// red, greens drift towards cyan, blues towards cyan, reds a little orange.
func retro90s(r, g, b float64) (float64, float64, float64) {
	return hueShift(r, g, b, func(h, s float64) (dh, ks float64) {
		dh = 10*bump(h, 300, 40) + 10*bump(h, 120, 45) - 10*bump(h, 225, 35) + 5*bump(h, 0, 20)
		ks = (1 - 0.30*bump(h, 300, 40)) * (1 - 0.15*bump(h, 120, 45)) * (1 - 0.15*bump(h, 225, 35)) * (1 - 0.08*bump(h, 0, 20))
		return
	})
}

func hueShift(r, g, b float64, f func(h, s float64) (dh, ks float64)) (float64, float64, float64) {
	h, s, v := toHSV(r, g, b)
	if s == 0 {
		return r, g, b
	}
	dh, ks := f(h, s)
	guard := 1 - 0.8*skinGuard(h, s, v)
	sw := math.Min(1, s/0.15) // near-neutral colours barely move
	h += dh * guard * sw
	s *= 1 + (ks-1)*guard
	nr, ng, nb := fromHSV(math.Mod(h+360, 360), math.Min(1, s), v)
	d := enhancement.Luma(r, g, b) - enhancement.Luma(nr, ng, nb)
	return clamp(nr + d), clamp(ng + d), clamp(nb + d)
}

// skinGuard is 1 on typical complexion colours (hue 10°–45°, moderate saturation).
func skinGuard(h, s, v float64) float64 {
	if v < 0.12 {
		return 0
	}
	hue := 1 - math.Min(1, math.Abs(h-26)/22)
	sat := 1 - math.Min(1, math.Abs(s-0.38)/0.32)
	return math.Max(0, hue) * math.Max(0, sat)
}

// bump is a smooth circular window (1 at centre, 0 beyond width degrees).
func bump(h, centre, width float64) float64 {
	d := math.Abs(math.Mod(h-centre+540, 360) - 180)
	if d >= width {
		return 0
	}
	return 0.5 + 0.5*math.Cos(math.Pi*d/width)
}

func toHSV(r, g, b float64) (h, s, v float64) {
	mx, mn := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	v = mx
	if mx <= 0 {
		return 0, 0, 0
	}
	c := mx - mn
	s = c / mx
	if c == 0 {
		return 0, s, v
	}
	switch mx {
	case r:
		h = math.Mod((g-b)/c, 6)
	case g:
		h = (b-r)/c + 2
	default:
		h = (r-g)/c + 4
	}
	return math.Mod(h*60+360, 360), s, v
}

func fromHSV(h, s, v float64) (float64, float64, float64) {
	c := v * s
	hp := h / 60
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var r, g, b float64
	switch int(hp) % 6 {
	case 0:
		r, g, b = c, x, 0
	case 1:
		r, g, b = x, c, 0
	case 2:
		r, g, b = 0, c, x
	case 3:
		r, g, b = 0, x, c
	case 4:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	m := v - c
	return r + m, g + m, b + m
}

func clamp(v float64) float64 { return math.Max(0, math.Min(1, v)) }
