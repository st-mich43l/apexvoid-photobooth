package live

import (
	"image"
	"math"
	"testing"
	"time"
)

// The smoothing base layer, four ways, on the same synthetic skin. This is how
// the guided filter was chosen (docs/LIVE_BEAUTY_BENCHMARKS.md); it is kept so
// that the table can be reproduced:
//
//	go test ./internal/enhancement/live -run TestSmoothingAlternatives -v
//
// Synthetic skin shows cost and edge behaviour. It does not show how any of them
// looks on a person.

// baseBilateral is the still pass's filter: a mask-weighted bilateral over a
// (2r+1)² window, range sigma as in internal/enhancement/beauty.go.
func baseBilateral(m, lum []float32, w, h, r int) []float32 {
	out := make([]float32, len(lum))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			if m[i] <= 0 {
				out[i] = lum[i]
				continue
			}
			var sw, sv float32
			for dy := -r; dy <= r; dy++ {
				yy := y + dy
				if yy < 0 || yy >= h {
					continue
				}
				for dx := -r; dx <= r; dx++ {
					xx := x + dx
					if xx < 0 || xx >= w {
						continue
					}
					j := yy*w + xx
					d := (lum[j] - lum[i]) / 255
					k := m[j] * float32(math.Exp(float64(-d*d/0.012)))
					sw += k
					sv += k * lum[j]
				}
			}
			out[i] = sv / sw
		}
	}
	return out
}

// baseSeparable approximates it with a horizontal then a vertical pass.
func baseSeparable(m, lum []float32, w, h, r int) []float32 {
	pass := func(src []float32, horizontal bool) []float32 {
		out := make([]float32, len(src))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := y*w + x
				if m[i] <= 0 {
					out[i] = src[i]
					continue
				}
				var sw, sv float32
				for d := -r; d <= r; d++ {
					xx, yy := x, y
					if horizontal {
						xx += d
					} else {
						yy += d
					}
					if xx < 0 || yy < 0 || xx >= w || yy >= h {
						continue
					}
					j := yy*w + xx
					e := (src[j] - src[i]) / 255
					k := m[j] * float32(math.Exp(float64(-e*e/0.012)))
					sw += k
					sv += k * src[j]
				}
				out[i] = sv / sw
			}
		}
		return out
	}
	return pass(pass(lum, true), false)
}

// baseSeparableLUT is baseSeparable with the range weight taken from a table of
// the 256 possible luma differences, which is how it would be shipped.
func baseSeparableLUT(m, lum []float32, w, h, r int) []float32 {
	var table [256]float32
	for d := range table {
		e := float64(d) / 255
		table[d] = float32(math.Exp(-e * e / 0.012))
	}
	pass := func(src []float32, horizontal bool) []float32 {
		out := make([]float32, len(src))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := y*w + x
				if m[i] <= 0 {
					out[i] = src[i]
					continue
				}
				var sw, sv float32
				c := src[i]
				for d := -r; d <= r; d++ {
					xx, yy := x, y
					if horizontal {
						xx += d
					} else {
						yy += d
					}
					if xx < 0 || yy < 0 || xx >= w || yy >= h {
						continue
					}
					j := yy*w + xx
					e := int(src[j] - c)
					if e < 0 {
						e = -e
					}
					k := m[j] * table[min(e, 255)]
					sw += k
					sv += k * src[j]
				}
				out[i] = sv / sw
			}
		}
		return out
	}
	return pass(pass(lum, true), false)
}

func TestSmoothingAlternatives(t *testing.T) {
	const frameW, frameH = 1280, 720
	f := newTestFace(frameW, frameH, 11)
	fh := int(float64(frameH) * 0.4)
	fw := fh * 3 / 4
	f.rect = image.Rect((frameW-fw)/2, (frameH-fh)/2, (frameW+fw)/2, (frameH+fh)/2)
	for i := range f.alpha.Pix {
		f.alpha.Pix[i] = 0
	}
	// the face's skin: an ellipse, so there is an edge to the background too
	cx, cy := float64(frameW)/2, float64(frameH)/2
	for y := f.rect.Min.Y; y < f.rect.Max.Y; y++ {
		for x := f.rect.Min.X; x < f.rect.Max.X; x++ {
			dx, dy := (float64(x)-cx)/(float64(fw)/2), (float64(y)-cy)/(float64(fh)/2)
			if dx*dx+dy*dy < 1 {
				f.alpha.Pix[y*f.alpha.Stride+x] = 255
			}
		}
	}
	// all of them work on the window around the face, as the retouch does
	win := image.Rect(f.rect.Min.X-8, f.rect.Min.Y-8, f.rect.Max.X+8, f.rect.Max.Y+8).Intersect(image.Rect(0, 0, frameW, frameH))
	fullM, fullL := make([]float32, frameW*frameH), make([]float32, frameW*frameH)
	for i := range fullM {
		fullM[i] = float32(f.alpha.Pix[i]) / 255
		fullL[i] = float32(f.src[0].pix[i])
	}
	ww, wh := win.Dx(), win.Dy()
	m, lum := make([]float32, ww*wh), make([]float32, ww*wh)
	for y := 0; y < wh; y++ {
		for x := 0; x < ww; x++ {
			m[y*ww+x], lum[y*ww+x] = fullM[(win.Min.Y+y)*frameW+win.Min.X+x], fullL[(win.Min.Y+y)*frameW+win.Min.X+x]
		}
	}
	r := max(1, fh/110)
	w, h := ww, wh // the arrays below are the window
	sx, sy := win.Min.X, win.Min.Y
	var rt retoucher
	cases := []struct {
		name string
		run  func() []float32
	}{
		{"A bilateral, per pixel (the still pass)", func() []float32 { return baseBilateral(m, lum, w, h, r) }},
		{"B bilateral, two separable passes", func() []float32 { return baseSeparable(m, lum, w, h, r) }},
		{"B' separable bilateral, table weights", func() []float32 { return baseSeparableLUT(m, lum, w, h, r) }},
		{"C guided filter, mask-weighted", func() []float32 { return rt.guided(m, lum, w, h, r, 2) }},
		{"A at radius 5", func() []float32 { return baseBilateral(m, lum, w, h, 5) }},
		{"B' at radius 5", func() []float32 { return baseSeparableLUT(m, lum, w, h, 5) }},
		{"C at radius 5", func() []float32 { return rt.guided(m, lum, w, h, 5, 2) }},
	}
	flat := func(b []float32) float64 { // std on the left cheek
		var sum, sq, n float64
		for y := h/2 - 25; y < h/2+25; y++ {
			for x := w/2 - 70; x < w/2-20; x++ {
				v := float64(b[y*w+x])
				sum, sq, n = sum+v, sq+v*v, n+1
			}
		}
		mean := sum / n
		return math.Sqrt(sq/n - mean*mean)
	}
	edge := func(b []float32) float64 { // the 18-level step through the face
		y := h / 2
		var l, rr float64
		for x := w/2 - 12; x < w/2-6; x++ {
			l += float64(b[y*w+x])
		}
		for x := w/2 + 7; x < w/2+13; x++ {
			rr += float64(b[y*w+x])
		}
		return (l - rr) / 6
	}
	overshoot := func(b []float32) int { // pixels outside the range of their 9×9 neighbourhood of the source
		n := 0
		for y := f.rect.Min.Y - sy + 4; y < f.rect.Max.Y-sy-4; y += 3 {
			for x := f.rect.Min.X - sx + 4; x < f.rect.Max.X-sx-4; x += 3 {
				if m[y*w+x] < 1 {
					continue
				}
				lo, hi := float32(255), float32(0)
				for dy := -4; dy <= 4; dy++ {
					for dx := -4; dx <= 4; dx++ {
						v := lum[(y+dy)*w+x+dx]
						lo, hi = min(lo, v), max(hi, v)
					}
				}
				if v := b[y*w+x]; v < lo-0.5 || v > hi+0.5 {
					n++
				}
			}
		}
		return n
	}
	t.Logf("source: pore noise std %.2f, shadow step %.1f levels; radius %d px; face %d×%d px in a %d×%d frame", flat(lum), edge(lum), r, fw, fh, frameW, frameH)
	var ref []float32
	for _, c := range cases {
		const reps = 5
		c.run() // warm
		start := time.Now()
		var b []float32
		for i := 0; i < reps; i++ {
			b = c.run()
		}
		per := time.Since(start) / reps
		if ref == nil {
			ref = append([]float32(nil), b...)
		}
		var se float64
		var n int
		for i := range b {
			if m[i] >= 1 {
				d := float64(b[i] - ref[i])
				se, n = se+d*d, n+1
			}
		}
		t.Logf("%-42s %7.2f ms  pore std %.2f  shadow step %.1f  overshoot px %d  RMSE vs A %.2f", c.name, float64(per.Microseconds())/1000, flat(b), edge(b), overshoot(b), math.Sqrt(se/float64(n)))
	}
}
