package enhancement

import (
	"encoding/binary"
	"encoding/hex"
	"math"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
)

// Processing order (every photograph, every preset):
//
//  1. decode 8-bit sRGB → linear light (EXIF orientation was applied when the
//     photo was decoded; nothing here rotates)
//  2. exposure and white balance gains in linear light, soft shoulder for
//     values pushed past white, back to the sRGB encoding
//  3. tone: white level (per channel, soft shoulder), then black point,
//     midtones, contrast, whites and blacks as one hue-preserving tone table
//  4. luminance tone: shadows, highlights, brightness; then fade (matte levels)
//  5. colour: saturation and vibrance, or the monochrome mix; then split toning
//  6. tone curves: master (hue-preserving), then red / green / blue
//  7. 3D LUT (trilinear), mixed by its amount
//  8. intensity blend with the untouched input (encoded space)
//  9. film grain (luminance), then dithered quantisation to 8 bits
//
// Stage 2 and the white level depend only on one 8-bit channel value and are
// precomputed into 256-entry tables; tone, curves and luma use 1024/4096-entry
// tables.

const (
	curveSteps = 4096
	lumaSteps  = 1024
)

type pipeline struct {
	t1          [3][256]float64
	tt          []float64 // tone table, nil = identity
	ty          []float64 // nil = identity
	fade        bool
	fadeLo      float64
	fadeHi      float64
	colour      bool
	sat, vib    float64
	mono        bool
	monoMix     Monochrome
	monoT       []float64
	split       bool
	sv, hv      [3]float64
	balance     float64
	mt          []float64    // master curve (hue-preserving), nil = identity
	ct          [3][]float64 // channel curves, nil = identity
	lut         *lut.Table
	lutAmt      float64
	intensity   float64
	grain       float64
	grainSize   float64
	seed        uint64
	protectSkin bool
}

func compile(c Config) (*pipeline, error) {
	a := c.Adjustments
	p := &pipeline{intensity: c.Intensity, protectSkin: c.Beauty.Enabled && c.Beauty.ProtectSkinColors && !a.Mono.Enabled}
	gains := WhiteBalanceGains(a.Exposure, a.Temperature, a.Tint)
	top := math.Max(1, math.Max(gains[0], math.Max(gains[1], gains[2])))
	for ch := 0; ch < 3; ch++ {
		for v := 0; v < 256; v++ {
			x := SRGBToLinear(float64(v)/255) * gains[ch]
			p.t1[ch][v] = WhiteLevel(LinearToSRGB(Shoulder(x, 0.75, top)), a.WhiteLevel)
		}
		monotone(p.t1[ch][:])
	}
	if a.BlackPoint != 0 || a.Midtones != 0 || a.Contrast != 0 || a.Whites != 0 || a.Blacks != 0 {
		p.tt = make([]float64, curveSteps+1)
		for i := range p.tt {
			p.tt[i] = ToneCurve(float64(i)/curveSteps, a)
		}
		monotone(p.tt)
	}
	if a.Shadows != 0 || a.Highlights != 0 || a.Brightness != 0 {
		p.ty = make([]float64, lumaSteps+1)
		for i := range p.ty {
			p.ty[i] = ToneLuma(float64(i)/lumaSteps, a)
		}
		monotone(p.ty)
	}
	if a.Fade > 0 {
		p.fade = true
		p.fadeLo, p.fadeHi = FadeLevels(a.Fade)
	}
	if a.Mono.Enabled {
		p.mono, p.monoMix = true, a.Mono
		p.monoT = make([]float64, lumaSteps+1)
		for i := range p.monoT {
			p.monoT[i] = ContrastCurve(float64(i)/lumaSteps, a.Mono.Contrast)
		}
	} else if a.Saturation != 0 || a.Vibrance != 0 {
		p.colour, p.sat, p.vib = true, a.Saturation, a.Vibrance
	}
	if a.Split.ShadowAmount > 0 || a.Split.HighlightAmount > 0 {
		p.split, p.balance = true, a.Split.Balance
		sv, hv := HueVector(a.Split.ShadowHue), HueVector(a.Split.HighlightHue)
		for i := 0; i < 3; i++ {
			p.sv[i] = sv[i] * a.Split.ShadowAmount * 0.12
			p.hv[i] = hv[i] * a.Split.HighlightAmount * 0.12
		}
	}
	master, err := NewCurve(a.Curves.Master, true)
	if err != nil {
		return nil, err
	}
	if master != nil {
		p.mt = make([]float64, curveSteps+1)
		for i := range p.mt {
			p.mt[i] = clamp01(master.Eval(float64(i) / curveSteps))
		}
		monotone(p.mt)
	}
	for ch, pts := range [][]Point{a.Curves.Red, a.Curves.Green, a.Curves.Blue} {
		cc, err := NewCurve(pts, false)
		if err != nil {
			return nil, err
		}
		if cc != nil {
			p.ct[ch] = make([]float64, curveSteps+1)
			for i := range p.ct[ch] {
				p.ct[ch][i] = clamp01(cc.Eval(float64(i) / curveSteps))
			}
		}
	}
	if c.LUT != nil && c.LUT.Amount > 0 {
		p.lut, p.lutAmt = c.LUTTable, c.LUT.Amount
	}
	if a.Grain.Amount > 0 {
		p.grain = 0.045 * a.Grain.Amount * c.Intensity
		p.grainSize = a.Grain.Size
		if p.grainSize == 0 {
			p.grainSize = 1
		}
	}
	// grain and dither depend on the photograph and on the recipe, never on time or scheduling
	h, _ := hex.DecodeString(c.Hash()[:16])
	p.seed = mix64(c.Seed ^ binary.LittleEndian.Uint64(h))
	return p, nil
}

// monotone makes a table non-decreasing (no tonal reversals).
func monotone(t []float64) {
	for i := 1; i < len(t); i++ {
		if t[i] < t[i-1] {
			t[i] = t[i-1]
		}
	}
}

func lookup(t []float64, v float64) float64 {
	if !(v > 0) {
		return t[0]
	}
	n := len(t) - 1
	x := v * float64(n)
	if x >= float64(n) {
		return t[n]
	}
	i := int(x)
	f := x - float64(i)
	return t[i] + (t[i+1]-t[i])*f
}

// pixel transforms one pixel. x, y and the grain cell are in output pixels.
func (p *pipeline) pixel(r8, g8, b8 uint8, x, y int, cell float64) (uint8, uint8, uint8) {
	r, g, b := p.grade(r8, g8, b8)
	if p.grain > 0 {
		l := Luma(r, g, b)
		n := p.noise(x, y, cell) * p.grain * (0.15 + 3.4*l*(1-l))
		r, g, b = r+n, g+n, b+n
	}
	d := unit(hash2(p.seed^0x5bd1e995, x, y)) + unit(hash2(p.seed^0x1b873593, x, y)) - 1 // triangular ±1 LSB
	return quant(r, d), quant(g, d), quant(b, d)
}

// grade is the colour transform of one pixel (stages 1–8): it depends on the
// pixel's own value only, never on its position.
func (p *pipeline) grade(r8, g8, b8 uint8) (float64, float64, float64) {
	or, og, ob := float64(r8)/255, float64(g8)/255, float64(b8)/255
	r, g, b := p.t1[0][r8], p.t1[1][g8], p.t1[2][b8]
	if p.tt != nil {
		r, g, b = ApplyNorm(r, g, b, p.tt)
	}
	if p.ty != nil {
		l := Luma(r, g, b)
		r, g, b = ApplyLuma(r, g, b, l, lookup(p.ty, l))
	}
	if p.fade {
		s := p.fadeHi - p.fadeLo
		r, g, b = p.fadeLo+clamp01(r)*s, p.fadeLo+clamp01(g)*s, p.fadeLo+clamp01(b)*s
	}
	if p.mono {
		l := lookup(p.monoT, MonoMix(r, g, b, p.monoMix))
		r, g, b = l, l, l
	} else if p.colour {
		r, g, b = SaturationVibrance(r, g, b, p.sat, p.vib)
	}
	if p.split {
		l := clamp01(Luma(r, g, b))
		ws, wh := SplitWeights(l, p.balance)
		k := 1 - 0.85*SkinWeight(r, g, b)
		r += (ws*p.sv[0] + wh*p.hv[0]) * k
		g += (ws*p.sv[1] + wh*p.hv[1]) * k
		b += (ws*p.sv[2] + wh*p.hv[2]) * k
	}
	if p.mt != nil {
		r, g, b = ApplyNorm(r, g, b, p.mt)
	}
	if p.ct[0] != nil {
		r = lookup(p.ct[0], r)
	}
	if p.ct[1] != nil {
		g = lookup(p.ct[1], g)
	}
	if p.ct[2] != nil {
		b = lookup(p.ct[2], b)
	}
	if p.lut != nil {
		lr, lg, lb := p.lut.Sample(float32(clamp01(r)), float32(clamp01(g)), float32(clamp01(b)))
		r += (float64(lr) - r) * p.lutAmt
		g += (float64(lg) - g) * p.lutAmt
		b += (float64(lb) - b) * p.lutAmt
	}
	r, g, b = clamp01(r), clamp01(g), clamp01(b)
	if p.intensity < 1 {
		r, g, b = or+(r-or)*p.intensity, og+(g-og)*p.intensity, ob+(b-ob)*p.intensity
	}
	return r, g, b
}

func quant(v, d float64) uint8 {
	if v*255 <= 0.5 { // exact black and white are never dithered
		return 0
	}
	if v*255 >= 254.5 {
		return 255
	}
	q := v*255 + d + 0.5 // v is above 0.5/255 here, so truncation rounds half up
	if q < 1 {
		return 0
	}
	if q >= 255 {
		return 255
	}
	return uint8(q)
}

// noise is zero-mean value noise in about -1..1 on a lattice of the given cell size.
func (p *pipeline) noise(x, y int, cell float64) float64 {
	if cell <= 1.01 {
		return unit(hash2(p.seed, x, y)) + unit(hash2(p.seed^0x9e37, x, y)) - 1
	}
	fx, fy := float64(x)/cell, float64(y)/cell
	ix, iy := int(math.Floor(fx)), int(math.Floor(fy))
	tx, ty := fx-float64(ix), fy-float64(iy)
	tx, ty = tx*tx*(3-2*tx), ty*ty*(3-2*ty)
	v := func(i, j int) float64 { return 2*unit(hash2(p.seed, i, j)) - 1 }
	a := v(ix, iy) + (v(ix+1, iy)-v(ix, iy))*tx
	b := v(ix, iy+1) + (v(ix+1, iy+1)-v(ix, iy+1))*tx
	return (a + (b-a)*ty) * 1.4
}

func mix64(z uint64) uint64 {
	z ^= z >> 30
	z *= 0xbf58476d1ce4e5b9
	z ^= z >> 27
	z *= 0x94d049bb133111eb
	z ^= z >> 31
	return z
}

func hash2(seed uint64, x, y int) uint64 {
	return mix64(seed ^ uint64(x)*0x9E3779B97F4A7C15 ^ uint64(y)*0xC2B2AE3D27D4EB4F)
}

func unit(h uint64) float64 { return float64(h>>11) / (1 << 53) }
