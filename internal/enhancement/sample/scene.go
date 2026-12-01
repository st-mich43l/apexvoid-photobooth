// Package sample draws a deterministic synthetic test scene used for preset
// tuning, visual regression tests, the comparison contact sheet and the
// operator's sample preview. It contains no photographs of people: three
// stylised portraits (light, medium and deep skin), a 24-patch chart with the
// published ColorChecker sRGB reference values, a row of skin tones, a neutral
// ramp and a hue sweep.
package sample

import (
	"image"
	"image/color"
	"math"
)

// ColorChecker sRGB reference values (D65), row by row.
var ColorChecker = [24]color.NRGBA{
	{115, 82, 68, 255}, {194, 150, 130, 255}, {98, 122, 157, 255}, {87, 108, 67, 255}, {133, 128, 177, 255}, {103, 189, 170, 255},
	{214, 126, 44, 255}, {80, 91, 166, 255}, {193, 90, 99, 255}, {94, 60, 108, 255}, {157, 188, 64, 255}, {224, 163, 46, 255},
	{56, 61, 150, 255}, {70, 148, 73, 255}, {175, 54, 60, 255}, {231, 199, 31, 255}, {187, 86, 149, 255}, {8, 133, 161, 255},
	{243, 243, 242, 255}, {200, 200, 200, 255}, {160, 160, 160, 255}, {122, 122, 121, 255}, {85, 85, 85, 255}, {52, 52, 52, 255},
}

// SkinTones spans light to deep complexions (not a standard scale).
var SkinTones = [6]color.NRGBA{
	{241, 212, 192, 255}, {224, 182, 152, 255}, {198, 147, 112, 255}, {161, 110, 79, 255}, {120, 80, 58, 255}, {82, 54, 42, 255},
}

type person struct {
	cx, cy, s  float64 // centre and scale as fractions of the portrait area
	skin, hair color.NRGBA
	shirt      color.NRGBA
}

var people = []person{
	{0.20, 0.47, 1.00, SkinTones[0], color.NRGBA{58, 40, 30, 255}, color.NRGBA{236, 236, 232, 255}},
	{0.50, 0.44, 1.08, SkinTones[2], color.NRGBA{24, 20, 20, 255}, color.NRGBA{40, 60, 110, 255}},
	{0.80, 0.47, 1.00, SkinTones[4], color.NRGBA{18, 14, 14, 255}, color.NRGBA{196, 64, 70, 255}},
}

// Scene renders the scene at w×h (any size; 3:2 is the intended shape).
func Scene(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	top := int(float64(h) * 0.66) // portrait area height
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var c [3]float64
			if y < top {
				c = portrait(float64(x)/float64(w), float64(y)/float64(top), float64(w)/float64(top))
			} else {
				c = charts(float64(x)/float64(w), float64(y-top)/float64(h-top))
			}
			img.SetNRGBA(x, y, color.NRGBA{q(c[0]), q(c[1]), q(c[2]), 255})
		}
	}
	return img
}

func portrait(u, v, aspect float64) [3]float64 {
	// warm studio backdrop with a soft light falloff and two out-of-focus lights
	bg := [3]float64{0.80 - 0.18*v, 0.74 - 0.20*v, 0.70 - 0.22*v}
	for _, l := range [][3]float64{{0.10, 0.18, 0.10}, {0.88, 0.22, 0.08}} {
		d := math.Hypot((u-l[0])*aspect, v-l[1]) / l[2]
		if d < 1 {
			k := 0.25 * (1 - d*d)
			bg = [3]float64{bg[0] + (1-bg[0])*k, bg[1] + (0.97-bg[1])*k, bg[2] + (0.9-bg[2])*k}
		}
	}
	c := bg
	for _, p := range people {
		dx, dy := (u-p.cx)*aspect/p.s, (v-p.cy)/p.s
		// shoulders and shirt
		if dy > 0.30 {
			if sh := (dx*dx)/(0.30*0.30) + (dy-0.62)*(dy-0.62)/(0.36*0.36); sh < 1 {
				c = shade(p.shirt, 0.85+0.15*(1-sh))
			}
		}
		// neck
		if math.Abs(dx) < 0.045 && dy > 0.12 && dy < 0.34 {
			c = shade(p.skin, 0.82)
		}
		// hair behind the head
		if hr := dx*dx/(0.155*0.155) + (dy+0.02)*(dy+0.02)/(0.20*0.20); hr < 1 {
			c = shade(p.hair, 0.9+0.25*(1-hr))
		}
		// face: soft key light from the left, gentle falloff
		if f := dx*dx/(0.12*0.12) + dy*dy/(0.165*0.165); f < 1 && dy > -0.10 {
			light := 1.06 - 0.22*f - 0.25*clamp((dx+0.02)/0.12)
			c = shade(p.skin, light)
			// cheek warmth
			for _, s := range []float64{-0.06, 0.06} {
				if d := math.Hypot(dx-s, dy-0.05) / 0.035; d < 1 {
					k := 0.12 * (1 - d)
					c[0], c[1], c[2] = c[0]+0.04*k*4, c[1]-0.02*k*4, c[2]-0.01*k*4
				}
			}
			// eyes and lips
			for _, s := range []float64{-0.045, 0.045} {
				if math.Hypot((dx-s)*1.0, (dy+0.01)*1.8) < 0.016 {
					c = [3]float64{0.12, 0.09, 0.08}
				}
			}
			if math.Hypot(dx, (dy-0.085)*2.6) < 0.035 {
				c = shade(color.NRGBA{170, 82, 84, 255}, light)
			}
		}
	}
	return c
}

func charts(u, v float64) [3]float64 {
	switch {
	case v < 0.52: // 6×4 chart, small gaps
		col, row := int(u*6), int(v/0.52*4)
		fu, fv := u*6-float64(col), v/0.52*4-float64(row)
		if fu < 0.06 || fu > 0.94 || fv < 0.08 || fv > 0.92 {
			return [3]float64{0.08, 0.08, 0.08}
		}
		return rgb(ColorChecker[row*6+min(col, 5)])
	case v < 0.70: // skin tones
		i := min(int(u*6), 5)
		if fu := u*6 - float64(i); fu < 0.06 || fu > 0.94 {
			return [3]float64{0.08, 0.08, 0.08}
		}
		return rgb(SkinTones[i])
	case v < 0.85: // smooth neutral ramp (banding check)
		return [3]float64{u, u, u}
	default: // hue sweep at moderate saturation
		h := u * 6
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
		return [3]float64{0.25 + 0.6*r, 0.25 + 0.6*g, 0.25 + 0.6*b}
	}
}

func rgb(c color.NRGBA) [3]float64 {
	return [3]float64{float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255}
}

func shade(c color.NRGBA, k float64) [3]float64 {
	v := rgb(c)
	return [3]float64{v[0] * k, v[1] * k, v[2] * k}
}

func clamp(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func q(v float64) uint8 { return uint8(math.Round(clamp(v) * 255)) }
