package enhancement

import "math"

// Working colour space
//
// Decoded 8-bit values are treated as sRGB-encoded (the Go JPEG decoder ignores
// embedded ICC profiles; photobooth cameras deliver sRGB JPEGs). Exposure and
// white balance are multiplicative and run in LINEAR light. Every later stage
// runs on sRGB-ENCODED values in 0..1 (the "display" space photographic
// controls, curves and LUTs are designed for). Luma uses Rec.709 weights.

// SRGBToLinear converts an sRGB-encoded value (0..1) to linear light.
func SRGBToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// LinearToSRGB converts linear light (0..1) to the sRGB encoding.
func LinearToSRGB(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

// Luma is Rec.709 luma of encoded values.
func Luma(r, g, b float64) float64 { return 0.2126*r + 0.7152*g + 0.0722*b }

// WhiteBalanceGains returns linear per-channel gains for exposure (EV),
// temperature and tint. The gains are normalised so neutral grey keeps its
// luminance: temperature and tint move colour, exposure alone moves brightness.
// They are relative to the decoded image; this is not RAW white balance.
func WhiteBalanceGains(ev, temperature, tint float64) [3]float64 {
	r := math.Exp(0.22 * temperature)
	b := math.Exp(-0.30 * temperature)
	g := math.Exp(-0.16 * tint) // positive tint = magenta = less green
	y := 0.2126*r + 0.7152*g + 0.0722*b
	e := math.Exp2(ev)
	return [3]float64{e * r / y, e * g / y, e * b / y}
}

// Shoulder compresses linear values in [knee, top] smoothly into [knee, 1]:
// slope 1 at the knee, 1 exactly at top, never above 1. With top <= 1 it is the
// identity (clamped). It brings values pushed beyond white by exposure or
// warming back without a hard clip; it cannot restore detail the JPEG had
// already clipped.
func Shoulder(x, knee, top float64) float64 {
	if x <= knee || top <= 1 {
		return clamp01(x)
	}
	if x >= top {
		return 1
	}
	t := (x - knee) / (top - knee)
	s := (top - knee) / (1 - knee)
	return knee + (1-knee)*(1-math.Pow(1-t, s))
}

// ContrastCurve applies a monotone S-curve (c>0) or its inverse (c<0) around
// 0.5. Endpoints are fixed, so blacks and whites never clip.
func ContrastCurve(x, c float64) float64 {
	if c == 0 {
		return x
	}
	x = clamp01(x)
	if c > 0 {
		s := x * x * (3 - 2*x) // smoothstep
		return x + c*(s-x)
	}
	inv := 0.5 - math.Sin(math.Asin(1-2*x)/3) // inverse smoothstep
	return x - c*(inv-x)
}

// bumps are smooth weights that are zero at 0 and 1 (black and white stay put)
func bumpShadow(y float64) float64    { return y * (1 - y) * (1 - y) * (1 - y) / 0.10546875 } // peak 1 at 0.25
func bumpHighlight(y float64) float64 { return y * y * y * (1 - y) / 0.10546875 }             // peak 1 at 0.75
func bumpMid(y float64) float64       { return 4 * y * (1 - y) }                              // peak 1 at 0.5

// WhiteLevel moves the input white point down (brighter whites) per channel
// with a soft shoulder instead of a hard clip.
func WhiteLevel(e, level float64) float64 {
	if level <= 0 {
		return e
	}
	top := 1 / (1 - level)
	return Shoulder(e*top, 0.8, top)
}

// ToneCurve is the tonal response of the tone stage: black point, midtones
// (gamma), contrast, whites and blacks. It is applied with ApplyNorm, so it
// changes brightness without twisting hue or saturation.
func ToneCurve(e float64, a Adjustments) float64 {
	if a.BlackPoint > 0 {
		e = math.Max(0, (e-a.BlackPoint)/(1-a.BlackPoint))
	}
	if a.Midtones != 0 {
		e = math.Pow(clamp01(e), math.Exp2(-0.7*a.Midtones))
	}
	e = ContrastCurve(e, a.Contrast)
	e += 0.12*a.Whites*bumpHighlight(e) + 0.12*a.Blacks*bumpShadow(e)
	return clamp01(e)
}

// ApplyNorm applies a monotone tone table to a colour without changing its
// hue or saturation: the brightest channel follows the table exactly and the
// others are scaled by the same ratio. A raised table start (lifted blacks) is
// added to every channel, so lifted blacks stay neutral. Neutral greys get
// exactly the table value. Applying tone curves to R, G and B separately would
// instead twist hue and saturation in the shadows, which shows most on darker
// complexions.
func ApplyNorm(r, g, b float64, t []float64) (float64, float64, float64) {
	r, g, b = clamp01(r), clamp01(g), clamp01(b)
	f0 := t[0]
	m := max(r, g, b)
	if m <= 1e-6 {
		return f0, f0, f0
	}
	k := (lookup(t, m) - f0) / m
	return f0 + r*k, f0 + g*k, f0 + b*k
}

// ToneLuma maps luma for highlights, shadows and brightness. The caller makes
// the table monotone.
func ToneLuma(y float64, a Adjustments) float64 {
	return clamp01(y + 0.20*a.Shadows*bumpShadow(y) + 0.20*a.Highlights*bumpHighlight(y) + 0.10*a.Brightness*bumpMid(y))
}

// ApplyLuma moves a pixel to a new luma. Colour is kept by scaling the channels
// (hue and saturation preserved); near black, where a ratio is unstable, the
// change becomes additive.
func ApplyLuma(r, g, b, y, ny float64) (float64, float64, float64) {
	d := ny - y
	if d == 0 {
		return r, g, b
	}
	w := clamp01(y / 0.25)
	if y <= 0 {
		return r + d, g + d, b + d
	}
	k := d / y
	return r + d*(1-w) + w*r*k, g + d*(1-w) + w*g*k, b + d*(1-w) + w*b*k
}

// FadeLevels returns the matte output black and white levels.
func FadeLevels(fade float64) (lo, hi float64) { return 0.16 * fade, 1 - 0.04*fade }

// SkinWeight estimates (0..1) how much a colour looks like skin: hues of about
// 10°–45° with some chroma, the range where colour casts are most noticeable.
// It is a heuristic colour weight, not face detection.
func SkinWeight(r, g, b float64) float64 {
	if !(r > g && g > b) {
		return 0
	}
	c := r - b
	h := (g - b) / c // 0 = red, 1 = yellow (hue/60° in this sector)
	// thresholds are low enough that deep complexions (r ≈ 0.3) are protected as much as light ones
	return clamp01(1-math.Abs(h-0.42)/0.36) * clamp01(c*8) * clamp01((r-0.06)*6)
}

// SaturationVibrance scales chroma around luma. Vibrance acts mostly on muted
// colours and is reduced on skin.
func SaturationVibrance(r, g, b, sat, vib float64) (float64, float64, float64) {
	y := Luma(r, g, b)
	f := 1 + sat
	if vib != 0 {
		c := max(r, g, b) - min(r, g, b)
		f *= 1 + vib*(1-c)*(1-c)*(1-0.7*SkinWeight(r, g, b))
	}
	if f < 0 {
		f = 0
	}
	return y + (r-y)*f, y + (g-y)*f, y + (b-y)*f
}

// HueVector is a luminance-neutral colour direction for a hue (degrees).
func HueVector(deg float64) [3]float64 {
	h := math.Mod(deg, 360) / 60
	x := 1 - math.Abs(math.Mod(h, 2)-1)
	var r, g, b float64
	switch int(h) {
	case 0:
		r, g, b = 1, x, 0
	case 1:
		r, g, b = x, 1, 0
	case 2:
		r, g, b = 0, 1, x
	case 3:
		r, g, b = 0, x, 1
	case 4:
		r, g, b = x, 0, 1
	default:
		r, g, b = 1, 0, x
	}
	y := Luma(r, g, b)
	return [3]float64{r - y, g - y, b - y}
}

// SplitWeights are the shadow and highlight weights of a luma.
func SplitWeights(y, balance float64) (ws, wh float64) {
	return (1 - y) * (1 - y) * (1 - balance), y * y * (1 + balance)
}

// MonoMix is the luminance of a normalised channel mix.
func MonoMix(r, g, b float64, m Monochrome) float64 {
	s := m.Red + m.Green + m.Blue
	return clamp01((m.Red*r + m.Green*g + m.Blue*b) / s)
}

func clamp01(v float64) float64 {
	if !(v > 0) { // also NaN
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
