package live

import (
	"image"
	"math"
)

// Live skin retouch (PE-5.3).
//
// It works on the 8-bit Y, Cb and Cr planes of one preview frame, in stored
// orientation and at the size the frame is shown, before the colour look is
// applied. Only pixels of a validated skin mask can change; everything else is
// copied exactly. The five operations mirror the still-photo pass
// (enhancement.ApplyBeauty) so that a look means the same thing live and on the
// print, with one deliberate difference: the still pass averages with a
// per-pixel bilateral window, which costs seconds on a large photograph. Live
// uses a mask-weighted guided filter, which costs the same for any radius.
//
// Measured alternatives and why this one: docs/LIVE_BEAUTY_BENCHMARKS.md.
//
//	smoothing    mask-weighted self-guided filter on luma (edge preserving);
//	             the base layer replaces the bilateral mean of the still pass
//	texture      a 3×3 detail residual added back in proportion to Texture
//	tone         chroma pulled towards the face's own local mean, bounded
//	redness      only chroma of red above the local mean, bounded
//	illumination dark skin lifted a little, bounded, never above its own mean
//
// A mask-weighted filter (normalised convolution) means pixels that are not skin
// have no weight in any window, so hair, glasses, lips and background cannot
// bleed into the skin.

// retouchParams are the strengths of one frame, 0..1, and its complexity.
type retouchParams struct {
	smoothing, tone, light, texture, redness float32
	lite                                     bool // reduced complexity: no texture restore, no chroma stage
}

func (p retouchParams) none() bool {
	return p.smoothing <= 0 && p.tone <= 0 && p.light <= 0 && p.redness <= 0
}

// skinTone is a face's own skin colour (8-bit Y, Cb, Cr medians) when its mask
// was computed. It lets the current frame be checked against it.
type skinTone struct {
	y, cb, cr float32
	ok        bool
}

// skinRegion is where one face may be retouched.
type skinRegion struct {
	rect   image.Rectangle // luma pixels, inside the frame
	radius int             // luma pixels: the smoothing window
	tone   skinTone
	held   float32 // share of the retouch held back while a face eases in: 0 is all of it
}

// Bounds of what the retouch may do to one sample, in 8-bit levels.
const (
	maxToneShift = 8 // chroma, towards the local mean
	maxRedShift  = 8 // chroma, of red above the local mean
	redMargin    = 4.5
	maxLift      = 30   // luma; reached only at black with the slider at 100 %
	guidedEps    = 400  // (20 levels)²: edges steeper than this are kept; the still pass uses the same range sigma
	lowLight     = 0.48 // fraction of white below which skin counts as under-lit (as in the still pass)
)

// retoucher holds one worker's scratch memory: a pool of float buffers that is
// reused from frame to frame. Nothing in it is shared between workers.
type retoucher struct {
	f   [24][]float32
	acc []float64
}

// buf returns pool buffer i with n samples (contents undefined).
func (rt *retoucher) buf(i, n int) []float32 {
	if cap(rt.f[i]) < n {
		rt.f[i] = make([]float32, n)
	}
	rt.f[i] = rt.f[i][:n]
	return rt.f[i]
}

// boxSum writes into dst the sum of src over the (2r+1)² window around every
// sample, clipped at the edges of the w×h array. tmp has the same size.
func (rt *retoucher) boxSum(dst, src, tmp []float32, w, h, r int) {
	for y := 0; y < h; y++ {
		row, out := src[y*w:(y+1)*w], tmp[y*w:(y+1)*w]
		var sum float64
		for x := 0; x <= min(r, w-1); x++ {
			sum += float64(row[x])
		}
		out[0] = float32(sum)
		for x := 1; x < w; x++ {
			if x+r < w {
				sum += float64(row[x+r])
			}
			if x-r-1 >= 0 {
				sum -= float64(row[x-r-1])
			}
			out[x] = float32(sum)
		}
	}
	if cap(rt.acc) < w {
		rt.acc = make([]float64, w)
	}
	acc := rt.acc[:w]
	clear(acc)
	for y := 0; y <= min(r, h-1); y++ {
		for x, v := range tmp[y*w : (y+1)*w] {
			acc[x] += float64(v)
		}
	}
	for y := 0; y < h; y++ {
		if y > 0 {
			if y+r < h {
				for x, v := range tmp[(y+r)*w : (y+r+1)*w] {
					acc[x] += float64(v)
				}
			}
			if y-r-1 >= 0 {
				for x, v := range tmp[(y-r-1)*w : (y-r)*w] {
					acc[x] -= float64(v)
				}
			}
		}
		out := dst[y*w : (y+1)*w]
		for x := range out {
			out[x] = float32(acc[x])
		}
	}
}

func ramp32(v, start, end float32) float32 {
	if v <= start {
		return 0
	}
	if v >= end {
		return 1
	}
	return (v - start) / (end - start)
}

// keep is how much of a pixel's retouch survives the check against the face's
// own colour: 1 for skin, towards 0 for much darker pixels (brows, beard, hair,
// glasses frames), much brighter low-chroma ones (glare, teeth) and pixels of
// another colour (lips, make-up, objects). The numbers are those of the still
// pass (vision.skinModel.protection), applied to the current frame.
func (t skinTone) keep(y, cb, cr float32) float32 {
	if !t.ok {
		// no model of this face: only a loose check that the colour is a skin colour
		g := ramp32(cb, 60, 70) * (1 - ramp32(cb, 132, 142)) * ramp32(cr, 118, 128) * (1 - ramp32(cr, 182, 192))
		return g
	}
	rel := y / max(t.y, 30)
	dark := ramp32(1-rel, 1-0.80, 1-0.58)
	dcb, dcr := cb-t.cb, cr-t.cr
	dc := float32(math.Sqrt(float64(dcb*dcb + dcr*dcr)))
	chroma := ramp32(dc, 14, 30)
	var bright float32
	if dc <= 21 {
		bright = ramp32(rel, 1.28, 1.55)
	}
	return 1 - max(dark, chroma, bright)
}

// retouch changes dst inside the regions. dst starts as a copy of src (every
// plane); src is only read, so overlapping regions never stack: a pixel that two
// regions reach gets the result of the later one, not both. alpha is the frame's
// skin alpha at luma size; a pixel with alpha 0 is never written.
func (rt *retoucher) retouch(dst, src [3]plane, alpha *image.Gray, regions []skinRegion, p retouchParams) {
	if p.none() {
		return
	}
	for _, g := range regions {
		g.rect = g.rect.Intersect(image.Rect(0, 0, src[0].w, src[0].h))
		if g.rect.Empty() {
			continue
		}
		rt.region(dst, src, alpha, g, p)
	}
}

func (rt *retoucher) region(dst, src [3]plane, alpha *image.Gray, g skinRegion, p retouchParams) {
	yp, cbp, crp := src[0], src[1], src[2]
	frame := image.Rect(0, 0, yp.w, yp.h)
	r := max(1, g.radius)
	// the window around the face, with room for the filter
	pad := image.Rect(g.rect.Min.X-r-1, g.rect.Min.Y-r-1, g.rect.Max.X+r+1, g.rect.Max.Y+r+1).Intersect(frame)
	pw, ph := pad.Dx(), pad.Dy()
	n := pw * ph
	m := rt.buf(0, n)   // weight of every pixel: skin alpha × check against the face's colour
	lum := rt.buf(1, n) // luma
	// Easing in scales every weight alike. The filters divide by their weights, so
	// their means do not move; only how much of the result is written does.
	full := (1 - min(1, max(0, g.held))) / 255

	for y := 0; y < ph; y++ {
		sy := pad.Min.Y + y
		arow := alpha.Pix[sy*alpha.Stride+pad.Min.X : sy*alpha.Stride+pad.Max.X]
		yrow := yp.pix[sy*yp.stride+pad.Min.X : sy*yp.stride+pad.Max.X]
		cbrow, crrow := cbp.pix[(sy/2)*cbp.stride:], crp.pix[(sy/2)*crp.stride:]
		for x := 0; x < pw; x++ {
			lum[y*pw+x] = float32(yrow[x])
			a := arow[x]
			if a == 0 {
				m[y*pw+x] = 0
				continue
			}
			sx := (pad.Min.X + x) / 2
			keep := g.tone.keep(float32(yrow[x]), float32(cbrow[sx]), float32(crrow[sx]))
			m[y*pw+x] = float32(a) * full * keep
		}
	}

	if p.smoothing > 0 || p.light > 0 {
		var base, n3w, n3l []float32
		if p.smoothing > 0 {
			base = rt.guided(m, lum, pw, ph, r, 2)
			if !p.lite {
				// weighted sums over the 3×3 neighbourhood of every pixel
				ml, tmp := rt.buf(20, n), rt.buf(21, n)
				for i := range m {
					ml[i] = m[i] * lum[i]
				}
				n3w, n3l = rt.buf(22, n), rt.buf(23, n)
				rt.boxSum(n3w, m, tmp, pw, ph, 1)
				rt.boxSum(n3l, ml, tmp, pw, ph, 1)
			}
		}
		lo := g.rect.Min.Sub(pad.Min)
		hi := g.rect.Max.Sub(pad.Min)
		lowY := float32(lowLight * 255)
		for y := lo.Y; y < hi.Y; y++ {
			for x := lo.X; x < hi.X; x++ {
				i := y*pw + x
				a := m[i]
				if a <= 0 {
					continue
				}
				y0 := lum[i]
				out := y0
				if base != nil {
					// the fine detail (this pixel against its weighted 3×3 neighbourhood)
					// that the smoothing took away, put back in proportion to Texture
					fine := float32(0)
					if n3w != nil && n3w[i] > 0 {
						fine = y0 - n3l[i]/n3w[i]
					}
					out += (base[i]-y0)*p.smoothing*a + fine*p.texture*0.5*p.smoothing*a
				}
				if p.light > 0 && y0 < lowY {
					out += (lowY - y0) / lowY * p.light * maxLift * a
				}
				dst[0].pix[(pad.Min.Y+y)*dst[0].stride+pad.Min.X+x] = clampU8(out)
			}
		}
	}

	if !p.lite && (p.tone > 0 || p.redness > 0) {
		rt.chroma(dst, src, m, pad, g, p)
	}
}

// chroma balances tone and reduces redness on the (half-size) Cb and Cr planes.
//
// A chroma sample belongs to four luma pixels. Its weight is the smallest of their
// weights, then the smallest in its 3×3 neighbourhood: the JPEG decoder of the
// browser upsamples chroma with a smoothing filter, so a corrected chroma sample
// reaches about one sample beyond its own position, and eroding the weight keeps
// that from landing on a protected neighbour.
func (rt *retoucher) chroma(dst, src [3]plane, m []float32, pad image.Rectangle, g skinRegion, p retouchParams) {
	cbp, crp := src[1], src[2]
	pw := pad.Dx()
	// chroma window: samples whose four luma pixels lie inside the face's rectangle
	cr := image.Rect((g.rect.Min.X+1)/2, (g.rect.Min.Y+1)/2, g.rect.Max.X/2, g.rect.Max.Y/2).Intersect(image.Rect(0, 0, cbp.w, cbp.h))
	if cr.Empty() {
		return
	}
	rc := min(10, max(2, g.rect.Dy()/40))
	win := image.Rect(pad.Min.X/2, pad.Min.Y/2, (pad.Max.X+1)/2, (pad.Max.Y+1)/2).Intersect(image.Rect(0, 0, cbp.w, cbp.h))
	win = win.Intersect(image.Rect(cr.Min.X-rc-1, cr.Min.Y-rc-1, cr.Max.X+rc+1, cr.Max.Y+rc+1))
	ww, wh := win.Dx(), win.Dy()
	n := ww * wh

	min4 := rt.buf(3, n)
	for y := 0; y < wh; y++ {
		for x := 0; x < ww; x++ {
			v := float32(1)
			for k := 0; k < 4; k++ {
				lx, ly := 2*(win.Min.X+x)+k&1-pad.Min.X, 2*(win.Min.Y+y)+k>>1-pad.Min.Y
				if lx < 0 || ly < 0 || lx >= pw || ly >= pad.Dy() {
					if lx+pad.Min.X >= src[0].w || ly+pad.Min.Y >= src[0].h {
						continue // beyond an odd frame edge
					}
					v = 0
					break
				}
				v = min(v, m[ly*pw+lx])
			}
			min4[y*ww+x] = v
		}
	}
	c := rt.buf(4, n)
	for y := 0; y < wh; y++ {
		for x := 0; x < ww; x++ {
			v := min4[y*ww+x]
			for dy := -1; dy <= 1 && v > 0; dy++ {
				yy := y + dy
				if yy < 0 || yy >= wh {
					continue
				}
				for dx := -1; dx <= 1; dx++ {
					xx := x + dx
					if xx < 0 || xx >= ww {
						continue
					}
					v = min(v, min4[yy*ww+xx])
				}
			}
			c[y*ww+x] = v
		}
	}

	// weighted local means of Cb and Cr
	cb, crr := rt.buf(5, n), rt.buf(6, n)
	wcb, wcr := rt.buf(7, n), rt.buf(8, n)
	for y := 0; y < wh; y++ {
		for x := 0; x < ww; x++ {
			i := y*ww + x
			cb[i] = float32(cbp.pix[(win.Min.Y+y)*cbp.stride+win.Min.X+x])
			crr[i] = float32(crp.pix[(win.Min.Y+y)*crp.stride+win.Min.X+x])
			wcb[i], wcr[i] = c[i]*cb[i], c[i]*crr[i]
		}
	}
	tmp := rt.buf(9, n)
	s0, s1, s2 := rt.buf(10, n), rt.buf(11, n), rt.buf(12, n)
	rt.boxSum(s0, c, tmp, ww, wh, rc)
	rt.boxSum(s1, wcb, tmp, ww, wh, rc)
	rt.boxSum(s2, wcr, tmp, ww, wh, rc)

	for y := cr.Min.Y - win.Min.Y; y < cr.Max.Y-win.Min.Y; y++ {
		for x := cr.Min.X - win.Min.X; x < cr.Max.X-win.Min.X; x++ {
			i := y*ww + x
			a := c[i]
			if a <= 0 || s0[i] <= 1e-6 {
				continue
			}
			meanCb, meanCr := s1[i]/s0[i], s2[i]/s0[i]
			ncb, ncr := cb[i], crr[i]
			if p.tone > 0 {
				ncb += clamp32((meanCb-cb[i])*p.tone*a, -maxToneShift, maxToneShift)
				ncr += clamp32((meanCr-crr[i])*p.tone*a, -maxToneShift, maxToneShift)
			}
			if p.redness > 0 {
				if red := crr[i] - meanCr - redMargin; red > 0 {
					ncr -= min(red, maxRedShift) * p.redness * a
				}
			}
			o := (win.Min.Y+y)*dst[1].stride + win.Min.X + x
			dst[1].pix[o], dst[2].pix[o] = clampU8(ncb), clampU8(ncr)
		}
	}
}

func clamp32(v, lo, hi float32) float32 { return min(hi, max(lo, v)) }

func clampU8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

// guided returns the edge-preserving base layer of luma, filtered only over the
// weighted (skin) pixels: q = mean(a)·I + mean(b), a = var/(var+eps), with every
// mean taken over the weights. base is the first of eight pool buffers it uses.
// Where a window has no weight the base is the pixel itself.
func (rt *retoucher) guided(m, lum []float32, w, h, r, base int) []float32 {
	n := w * h
	mi, mii, bw := rt.buf(base, n), rt.buf(base+1, n), rt.buf(base+2, n)
	s0, s1, s2, tmp := rt.buf(base+3, n), rt.buf(base+4, n), rt.buf(base+5, n), rt.buf(base+6, n)
	for i := range m {
		mi[i] = m[i] * lum[i]
		mii[i] = mi[i] * lum[i]
	}
	rt.boxSum(s0, m, tmp, w, h, r)
	rt.boxSum(s1, mi, tmp, w, h, r)
	rt.boxSum(s2, mii, tmp, w, h, r)
	// a and b, weighted by m so that the next box sums average over skin only
	a, b := mi, mii
	for i := range m {
		if m[i] <= 0 || s0[i] <= 1e-6 {
			a[i], b[i] = 0, 0
			continue
		}
		mean := s1[i] / s0[i]
		variance := max(0, s2[i]/s0[i]-mean*mean)
		k := variance / (variance + guidedEps)
		a[i], b[i] = m[i]*k, m[i]*mean*(1-k)
	}
	rt.boxSum(bw, a, tmp, w, h, r)
	rt.boxSum(s1, b, tmp, w, h, r)
	q := s2
	for i := range q {
		if s0[i] <= 1e-6 {
			q[i] = lum[i]
			continue
		}
		q[i] = (bw[i]*lum[i] + s1[i]) / s0[i]
	}
	return q
}
