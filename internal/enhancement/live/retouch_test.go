package live

import (
	"bytes"
	"image"
	"image/jpeg"
	"math"
	"math/rand"
	"testing"
)

// A synthetic face for the retouch tests: skin with pore noise and one soft
// shadow edge, a darker brow band, a lip patch of another colour and a bright
// background. It checks the arithmetic of the retouch (what may change, by how
// much); it is not evidence of how it looks on a photograph.
type testFace struct {
	w, h  int
	src   [3]plane
	alpha *image.Gray
	rect  image.Rectangle
	skin  func(x, y int) bool
}

func newTestFace(w, h int, seed int64) *testFace {
	rng := rand.New(rand.NewSource(seed))
	f := &testFace{w: w, h: h, alpha: image.NewGray(image.Rect(0, 0, w, h))}
	cw, ch := (w+1)/2, (h+1)/2
	f.src = [3]plane{
		{pix: make([]byte, w*h), stride: w, w: w, h: h},
		{pix: make([]byte, cw*ch), stride: cw, w: cw, h: ch},
		{pix: make([]byte, cw*ch), stride: cw, w: cw, h: ch},
	}
	f.rect = image.Rect(w/5, h/8, w-w/5, h-h/8)
	cx, cy := float64(w)/2, float64(h)/2
	rx, ry := float64(f.rect.Dx())/2, float64(f.rect.Dy())/2
	inFace := func(x, y int) bool {
		dx, dy := (float64(x)-cx)/rx, (float64(y)-cy)/ry
		return dx*dx+dy*dy < 1
	}
	brow := func(x, y int) bool { return y > f.rect.Min.Y+f.rect.Dy()/5 && y < f.rect.Min.Y+f.rect.Dy()/5+h/30 }
	lips := func(x, y int) bool {
		return y > f.rect.Min.Y+f.rect.Dy()*3/4 && y < f.rect.Min.Y+f.rect.Dy()*3/4+h/20 && x > w/2-w/10 && x < w/2+w/10
	}
	f.skin = func(x, y int) bool { return inFace(x, y) && !brow(x, y) && !lips(x, y) }
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := 175.0 + rng.NormFloat64()*4 // pore noise
			if x > w/2 {
				v -= 18 // a soft shadow edge through the face
			}
			switch {
			case !inFace(x, y):
				v = 235 // background
			case brow(x, y):
				v = 70
			case lips(x, y):
				v = 120
			}
			f.src[0].pix[y*w+x] = clampU8(float32(v))
			if f.skin(x, y) {
				f.alpha.Pix[y*f.alpha.Stride+x] = 255
			}
		}
	}
	for y := 0; y < ch; y++ {
		for x := 0; x < cw; x++ {
			cb, cr := 110.0+rng.NormFloat64()*1.5, 150.0+rng.NormFloat64()*1.5
			if lips(2*x, 2*y) {
				cb, cr = 120, 190
			}
			if !inFace(2*x, 2*y) {
				cb, cr = 128, 128
			}
			// a small red blemish on the cheek
			if inFace(2*x, 2*y) && x >= cw/2-cw/6 && x < cw/2-cw/6+5 && y >= ch/2 && y < ch/2+5 {
				cr += 16
			}
			f.src[1].pix[y*cw+x], f.src[2].pix[y*cw+x] = clampU8(float32(cb)), clampU8(float32(cr))
		}
	}
	return f
}

func (f *testFace) clone() [3]plane {
	var d [3]plane
	for i, p := range f.src {
		d[i] = p
		d[i].pix = bytes.Clone(p.pix)
	}
	return d
}

func (f *testFace) region() skinRegion {
	return skinRegion{rect: f.rect, radius: 3, tone: skinTone{y: 175, cb: 110, cr: 150, ok: true}}
}

var fullBeauty = retouchParams{smoothing: 1, tone: 1, light: 1, texture: 0.5, redness: 1}

func TestRetouchAtZeroStrengthIsTheIdentity(t *testing.T) {
	f := newTestFace(240, 300, 1)
	dst := f.clone()
	var rt retoucher
	rt.retouch(dst, f.src, f.alpha, []skinRegion{f.region()}, retouchParams{texture: 1})
	for i := range dst {
		if !bytes.Equal(dst[i].pix, f.src[i].pix) {
			t.Fatalf("plane %d changed at zero strength", i)
		}
	}
}

func TestRetouchNeverChangesWhatIsNotSkinAndNeverTouchesTheSource(t *testing.T) {
	f := newTestFace(240, 300, 2)
	orig := f.clone()
	dst := f.clone()
	var rt retoucher
	rt.retouch(dst, f.src, f.alpha, []skinRegion{f.region()}, fullBeauty)

	for i := range orig {
		if !bytes.Equal(f.src[i].pix, orig[i].pix) {
			t.Fatalf("source plane %d was modified", i)
		}
	}
	changed, lumaOutside := 0, 0
	for y := 0; y < f.h; y++ {
		for x := 0; x < f.w; x++ {
			d := int(dst[0].pix[y*f.w+x]) - int(orig[0].pix[y*f.w+x])
			if d != 0 {
				changed++
				if f.alpha.Pix[y*f.alpha.Stride+x] == 0 {
					lumaOutside++
				}
			}
		}
	}
	if changed == 0 {
		t.Fatal("full beauty changed no luma at all")
	}
	if lumaOutside != 0 {
		t.Fatalf("%d luma pixels outside the mask changed", lumaOutside)
	}
	// chroma: a sample may change only if all of its 4 luma pixels and its 8
	// neighbours' are inside the mask (the erosion that limits JPEG bleed)
	cw := f.src[1].w
	for y := 0; y < f.src[1].h; y++ {
		for x := 0; x < cw; x++ {
			if dst[1].pix[y*cw+x] == orig[1].pix[y*cw+x] && dst[2].pix[y*cw+x] == orig[2].pix[y*cw+x] {
				continue
			}
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					for k := 0; k < 4; k++ {
						lx, ly := 2*(x+dx)+k&1, 2*(y+dy)+k>>1
						if lx < 0 || ly < 0 || lx >= f.w || ly >= f.h {
							continue
						}
						if f.alpha.Pix[ly*f.alpha.Stride+lx] == 0 {
							t.Fatalf("chroma sample (%d,%d) changed next to a non-skin pixel (%d,%d)", x, y, lx, ly)
						}
					}
				}
			}
		}
	}
}

func TestRetouchIsBounded(t *testing.T) {
	f := newTestFace(240, 300, 3)
	dst := f.clone()
	var rt retoucher
	rt.retouch(dst, f.src, f.alpha, []skinRegion{f.region()}, fullBeauty)
	cw := f.src[1].w
	for i := 1; i <= 2; i++ {
		for k := range dst[i].pix {
			if d := math.Abs(float64(dst[i].pix[k]) - float64(f.src[i].pix[k])); d > maxToneShift+maxRedShift*0+1 && i == 1 {
				t.Fatalf("Cb moved by %.0f levels (limit %d) at %d,%d", d, maxToneShift, k%cw, k/cw)
			} else if i == 2 && d > maxToneShift+maxRedShift+1 {
				t.Fatalf("Cr moved by %.0f levels", d)
			}
		}
	}
	// luma: a bounded smoothing of noise and edges, never a runaway
	var worst float64
	for k := range dst[0].pix {
		worst = math.Max(worst, math.Abs(float64(dst[0].pix[k])-float64(f.src[0].pix[k])))
	}
	if worst > 40 {
		t.Fatalf("luma moved by %.0f levels", worst)
	}
}

func TestRetouchSmoothsPoresAndKeepsTheShadowEdge(t *testing.T) {
	f := newTestFace(240, 300, 4)
	dst := f.clone()
	var rt retoucher
	rt.retouch(dst, f.src, f.alpha, []skinRegion{f.region()}, retouchParams{smoothing: 1, texture: 0})

	noise := func(p plane) float64 { // std of the left cheek, flat skin
		var sum, sq, n float64
		for y := f.h/2 - 20; y < f.h/2+20; y++ {
			for x := f.w/2 - 60; x < f.w/2-20; x++ {
				v := float64(p.pix[y*p.stride+x])
				sum += v
				sq += v * v
				n++
			}
		}
		m := sum / n
		return math.Sqrt(sq/n - m*m)
	}
	before, after := noise(f.src[0]), noise(dst[0])
	if after > before*0.6 {
		t.Fatalf("pore noise std %.2f → %.2f: not smoothed enough", before, after)
	}
	// the 18-level shadow edge through the middle of the face
	y := f.h / 2
	edge := func(p plane) float64 {
		var l, r float64
		for x := f.w/2 - 8; x < f.w/2-3; x++ {
			l += float64(p.pix[y*p.stride+x])
		}
		for x := f.w/2 + 4; x < f.w/2+9; x++ {
			r += float64(p.pix[y*p.stride+x])
		}
		return (l - r) / 5
	}
	if e0, e1 := edge(f.src[0]), edge(dst[0]); e1 < e0*0.75 {
		t.Fatalf("shadow edge %.1f → %.1f: softened too much", e0, e1)
	}
	// no halo: smoothing may not push a pixel past its neighbourhood's range
	for y := f.rect.Min.Y; y < f.rect.Max.Y; y++ {
		for x := f.rect.Min.X; x < f.rect.Max.X; x++ {
			if f.alpha.Pix[y*f.alpha.Stride+x] == 0 {
				continue
			}
			lo, hi := 255, 0
			for dy := -4; dy <= 4; dy++ {
				for dx := -4; dx <= 4; dx++ {
					if v := int(f.src[0].pix[(y+dy)*f.w+x+dx]); true {
						lo, hi = min(lo, v), max(hi, v)
					}
				}
			}
			if v := int(dst[0].pix[y*f.w+x]); v < lo-1 || v > hi+1 {
				t.Fatalf("overshoot at %d,%d: %d outside [%d,%d]", x, y, v, lo, hi)
			}
		}
	}
}

func TestRetouchProtectsLipsBrowsAndBlemishRednessIsReducedAndBounded(t *testing.T) {
	f := newTestFace(240, 300, 5)
	dst := f.clone()
	var rt retoucher
	rt.retouch(dst, f.src, f.alpha, []skinRegion{f.region()}, retouchParams{tone: 1, redness: 1})
	// the blemish loses some of its red, never more than the bound
	cw := f.src[1].w
	x, y := cw/2-cw/6+2, f.src[1].h/2+2
	before, after := int(f.src[2].pix[y*cw+x]), int(dst[2].pix[y*cw+x])
	if after >= before {
		t.Fatalf("blemish Cr %d → %d: not reduced", before, after)
	}
	if before-after > maxToneShift+maxRedShift+1 {
		t.Fatalf("blemish Cr moved by %d", before-after)
	}
	// lips (Cr 190) are untouched
	for y := 0; y < f.src[1].h; y++ {
		for x := 0; x < cw; x++ {
			if f.src[2].pix[y*cw+x] == 190 && dst[2].pix[y*cw+x] != 190 {
				t.Fatalf("lip chroma changed at %d,%d", x, y)
			}
		}
	}
}

func TestRetouchLiteChangesOnlyLumaInsideTheMask(t *testing.T) {
	f := newTestFace(240, 300, 6)
	var rt retoucher
	lite := f.clone()
	p := fullBeauty
	p.lite = true
	rt.retouch(lite, f.src, f.alpha, []skinRegion{f.region()}, p)
	if !bytes.Equal(lite[1].pix, f.src[1].pix) || !bytes.Equal(lite[2].pix, f.src[2].pix) {
		t.Fatal("the reduced-complexity pass changed chroma")
	}
	changed := 0
	for k := range lite[0].pix {
		if lite[0].pix[k] != f.src[0].pix[k] {
			changed++
			if f.alpha.Pix[k] == 0 {
				t.Fatal("the reduced-complexity pass changed a pixel outside the mask")
			}
		}
	}
	if changed == 0 {
		t.Fatal("the reduced-complexity pass did nothing")
	}
}

func TestRetouchWorksAtTheEdgesAndOnTinyFaces(t *testing.T) {
	var rt retoucher
	for _, c := range []struct{ w, h int }{{241, 301}, {64, 48}, {17, 13}} {
		f := newTestFace(c.w, c.h, 7)
		// a face that runs out of the frame
		f.rect = image.Rect(-10, -10, c.w+10, c.h+10)
		for i := range f.alpha.Pix {
			f.alpha.Pix[i] = 255
		}
		dst := f.clone()
		rt.retouch(dst, f.src, f.alpha, []skinRegion{{rect: f.rect, radius: 4}}, fullBeauty)
		rt.retouch(dst, f.src, f.alpha, []skinRegion{{rect: image.Rect(0, 0, 0, 0)}, {rect: image.Rect(c.w, c.h, c.w+5, c.h+5)}}, fullBeauty)
	}
}

func TestRetouchSecondRegionNeverStacksOnTheFirst(t *testing.T) {
	f := newTestFace(240, 300, 8)
	one, two := f.clone(), f.clone()
	var rt retoucher
	rt.retouch(one, f.src, f.alpha, []skinRegion{f.region()}, fullBeauty)
	rt.retouch(two, f.src, f.alpha, []skinRegion{f.region(), f.region()}, fullBeauty)
	for i := range one {
		if !bytes.Equal(one[i].pix, two[i].pix) {
			t.Fatalf("plane %d: two overlapping regions give a different result than one", i)
		}
	}
}

// ycc wraps working planes as a 4:2:0 image for the JPEG encoder.
func ycc(p [3]plane) *image.YCbCr {
	return &image.YCbCr{
		Y: p[0].pix, Cb: p[1].pix, Cr: p[2].pix,
		YStride: p[0].stride, CStride: p[1].stride,
		SubsampleRatio: image.YCbCrSubsampleRatio420,
		Rect:           image.Rect(0, 0, p[0].w, p[0].h),
	}
}

// upsampled returns Y, Cb and Cr at luma resolution with a bilinear chroma
// upsample, the way a browser decodes a 4:2:0 JPEG ("fancy upsampling").
func upsampled(img *image.YCbCr) (y, cb, cr []float64, w, h int) {
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	y, cb, cr = make([]float64, w*h), make([]float64, w*h), make([]float64, w*h)
	cw, ch := (w+1)/2, (h+1)/2
	at := func(pix []byte, x, yy int) float64 {
		x, yy = min(max(x, 0), cw-1), min(max(yy, 0), ch-1)
		return float64(pix[yy*img.CStride+x])
	}
	for j := 0; j < h; j++ {
		for i := 0; i < w; i++ {
			y[j*w+i] = float64(img.Y[j*img.YStride+i])
			fx, fy := (float64(i)+0.5)/2-0.5, (float64(j)+0.5)/2-0.5
			x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
			tx, ty := fx-float64(x0), fy-float64(y0)
			for _, c := range []struct {
				src []byte
				dst []float64
			}{{img.Cb, cb}, {img.Cr, cr}} {
				v := at(c.src, x0, y0)*(1-tx)*(1-ty) + at(c.src, x0+1, y0)*tx*(1-ty) + at(c.src, x0, y0+1)*(1-tx)*ty + at(c.src, x0+1, y0+1)*tx*ty
				c.dst[j*w+i] = v
			}
		}
	}
	return
}

// spill counts, outside the retouched region, the pixels whose encoded and
// decoded value differs from the colour-only baseline by more than 2 levels.
type spillResult struct{ outside, raw, jpegPix, grown int }

func measureSpill(t *testing.T, f *testFace, dst [3]plane, quality int) spillResult {
	t.Helper()
	enc := func(p [3]plane) *image.YCbCr {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, ycc(p), &jpeg.Options{Quality: quality}); err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(&buf)
		if err != nil {
			t.Fatal(err)
		}
		return img.(*image.YCbCr)
	}
	base, out := enc(f.src), enc(dst)
	by, bcb, bcr, w, h := upsampled(base)
	oy, ocb, ocr, _, _ := upsampled(out)
	sy, scb, scr, _, _ := upsampled(ycc(f.src))
	dy, dcb, dcr, _, _ := upsampled(ycc(dst))
	// "outside": further than 2 pixels from any mask pixel
	near := func(x, y int) bool {
		for dy := -2; dy <= 2; dy++ {
			for dx := -2; dx <= 2; dx++ {
				xx, yy := x+dx, y+dy
				if xx >= 0 && yy >= 0 && xx < w && yy < h && f.alpha.Pix[yy*f.alpha.Stride+xx] != 0 {
					return true
				}
			}
		}
		return false
	}
	var r spillResult
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if near(x, y) {
				continue
			}
			r.outside++
			i := y*w + x
			if math.Abs(dy[i]-sy[i]) > 2 || math.Abs(dcb[i]-scb[i]) > 2 || math.Abs(dcr[i]-scr[i]) > 2 {
				r.raw++
			}
			if math.Abs(oy[i]-by[i]) > 2 || math.Abs(ocb[i]-bcb[i]) > 2 || math.Abs(ocr[i]-bcr[i]) > 2 {
				r.jpegPix++
			}
		}
	}
	return r
}

func TestRetouchDoesNotSpillOutsideTheSkinAfterEncoding(t *testing.T) {
	f := newTestFace(480, 640, 9)
	dst := f.clone()
	var rt retoucher
	rt.retouch(dst, f.src, f.alpha, []skinRegion{f.region()}, fullBeauty)
	r := measureSpill(t, f, dst, 85)
	t.Logf("pixels more than 2 px from the mask: %d; changed before encoding: %d; differing from the colour-only JPEG after encoding and fancy upsampling: %d", r.outside, r.raw, r.jpegPix)
	if r.raw != 0 {
		t.Fatalf("%d pixels away from the mask changed before encoding", r.raw)
	}
	// JPEG is blockwise: a block that contains skin and non-skin is quantised
	// again. That has to stay a small fraction of the area away from the mask.
	if frac := float64(r.jpegPix) / float64(r.outside); frac > 0.01 {
		t.Fatalf("%.2f %% of the pixels away from the mask differ from the colour-only JPEG", frac*100)
	}
}

func BenchmarkRetouch(b *testing.B) {
	// "close" is a face filling most of the frame (a worst case for the booth);
	// "typical" a face about 40 % of the frame height.
	for _, c := range []struct {
		name string
		w, h int
		frac float64
		lite bool
	}{
		{"480p-close", 640, 480, 0, false}, {"480p-typical", 640, 480, 0.4, false},
		{"720p-close", 1280, 720, 0, false}, {"720p-close-lite", 1280, 720, 0, true},
		{"720p-typical", 1280, 720, 0.4, false}, {"720p-typical-lite", 1280, 720, 0.4, true},
		{"1080p-typical", 1920, 1080, 0.4, false},
	} {
		b.Run(c.name, func(b *testing.B) {
			f := newTestFace(c.w, c.h, 1)
			if c.frac > 0 {
				fh := int(float64(c.h) * c.frac)
				fw := fh * 3 / 4
				f.rect = image.Rect((c.w-fw)/2, (c.h-fh)/2, (c.w+fw)/2, (c.h+fh)/2)
				for i := range f.alpha.Pix {
					f.alpha.Pix[i] = 0
				}
				for y := f.rect.Min.Y; y < f.rect.Max.Y; y++ {
					for x := f.rect.Min.X; x < f.rect.Max.X; x++ {
						f.alpha.Pix[y*f.alpha.Stride+x] = 255
					}
				}
			}
			dst := f.clone()
			var rt retoucher
			p := fullBeauty
			p.lite = c.lite
			rg := []skinRegion{{rect: f.rect, radius: max(1, f.rect.Dy()/110), tone: skinTone{y: 175, cb: 110, cr: 150, ok: true}}}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				rt.retouch(dst, f.src, f.alpha, rg, p)
			}
		})
	}
}
