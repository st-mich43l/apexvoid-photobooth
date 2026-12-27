package live

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

// The colour recipe is baked once per look into a 3D table and applied to the
// frame's planes. Grid points sit on exact 8-bit values (every fifth one), so at
// those inputs the table holds exactly what the still-photo pipeline computes;
// between them it interpolates over a tetrahedron. Outputs are stored already
// converted to Y, Cb and Cr, which is what the JPEG encoder needs.
const (
	cubeStep = 5
	cubeSize = 255/cubeStep + 1 // 52
	cubeFrac = 6                // fraction bits of stored values
)

type cube struct {
	v []int16 // cubeSize³ × (Y, Cb, Cr), r major
}

var cubeIndex, cubeWeight [256]int32

func init() {
	for v := 0; v < 256; v++ {
		i, f := v/cubeStep, v%cubeStep
		if i == cubeSize-1 {
			i, f = i-1, cubeStep
		}
		cubeIndex[v], cubeWeight[v] = int32(i), int32((f*256+cubeStep/2)/cubeStep)
	}
}

func bake(cfg enhancement.Config) (*cube, error) {
	t, err := enhancement.NewColorTransform(cfg)
	if err != nil || t == nil {
		if err == nil {
			err = errors.New("live: the recipe changes nothing")
		}
		return nil, err
	}
	c := &cube{v: make([]int16, cubeSize*cubeSize*cubeSize*3)}
	fix := func(v float64) int16 {
		return int16(min(max(v, 0), 255)*(1<<cubeFrac) + 0.5)
	}
	i := 0
	for ri := 0; ri < cubeSize; ri++ {
		for gi := 0; gi < cubeSize; gi++ {
			for bi := 0; bi < cubeSize; bi++ {
				r, g, b := t.RGB(uint8(ri*cubeStep), uint8(gi*cubeStep), uint8(bi*cubeStep))
				r, g, b = r*255, g*255, b*255
				// JFIF full-range BT.601, as image/color and image/jpeg use it
				c.v[i] = fix(0.299*r + 0.587*g + 0.114*b)
				c.v[i+1] = fix(-0.168736*r - 0.331264*g + 0.5*b + 128)
				c.v[i+2] = fix(0.5*r - 0.418688*g - 0.081312*b + 128)
				i += 3
			}
		}
	}
	return c, nil
}

// at interpolates the table. Results keep cubeFrac fraction bits.
func (c *cube) at(r, g, b uint8) (y, cb, cr int32) {
	const dr, dg, db = cubeSize * cubeSize * 3, cubeSize * 3, 3
	fr, fg, fb := cubeWeight[r], cubeWeight[g], cubeWeight[b]
	i := int(cubeIndex[r])*dr + int(cubeIndex[g])*dg + int(cubeIndex[b])*db
	var a, m int
	var w0, w1, w2, w3 int32
	switch {
	case fr >= fg && fg >= fb:
		a, m, w0, w1, w2, w3 = dr, dr+dg, 256-fr, fr-fg, fg-fb, fb
	case fr >= fb && fb >= fg:
		a, m, w0, w1, w2, w3 = dr, dr+db, 256-fr, fr-fb, fb-fg, fg
	case fb >= fr && fr >= fg:
		a, m, w0, w1, w2, w3 = db, db+dr, 256-fb, fb-fr, fr-fg, fg
	case fg >= fr && fr >= fb:
		a, m, w0, w1, w2, w3 = dg, dg+dr, 256-fg, fg-fr, fr-fb, fb
	case fg >= fb && fb >= fr:
		a, m, w0, w1, w2, w3 = dg, dg+db, 256-fg, fg-fb, fb-fr, fr
	default:
		a, m, w0, w1, w2, w3 = db, db+dg, 256-fb, fb-fg, fg-fr, fr
	}
	v := c.v
	p0, p1, p2, p3 := v[i:i+3:i+3], v[i+a:i+a+3:i+a+3], v[i+m:i+m+3:i+m+3], v[i+dr+dg+db:i+dr+dg+db+3:i+dr+dg+db+3]
	y = (int32(p0[0])*w0 + int32(p1[0])*w1 + int32(p2[0])*w2 + int32(p3[0])*w3) >> 8
	cb = (int32(p0[1])*w0 + int32(p1[1])*w1 + int32(p2[1])*w2 + int32(p3[1])*w3) >> 8
	cr = (int32(p0[2])*w0 + int32(p1[2])*w1 + int32(p2[2])*w2 + int32(p3[2])*w3) >> 8
	return
}

// timings of one frame, and its size before and after.
type timings struct {
	decode, scale, grade, encode time.Duration
	beauty                       time.Duration // the retouch of the skin, when there was one
	enhanced                     int           // faces retouched
	srcW, srcH, outW, outH       int
}

// renderJob is one frame to make.
type renderJob struct {
	src      []byte
	cube     *cube // nil: the colour is left as it is
	maxShort int
	// tap is shown the decoded frame and returns what is known about its faces.
	// It may be nil.
	tap    func(image.Image) *Faces
	beauty *beautyJob // nil: no retouch
}

// beautyJob is what the retouch of one frame needs from the engine.
type beautyJob struct {
	params retouchParams
	// choose returns the faces that may be retouched, given the frame's facts
	// (its size and orientation, which only the decoder knows).
	choose func(f *Faces, w, h, orient int) []pickedFace
}

// renderFunc makes a frame: skin retouch first, then the colour look.
type renderFunc func(renderJob) ([]byte, timings, error)

// decodeFrame decodes a camera frame of a plausible size.
func decodeFrame(src []byte) (image.Image, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return nil, errTooLarge
	}
	return jpeg.Decode(bytes.NewReader(src))
}

// renderer holds one worker's buffers, reused between frames.
type renderer struct {
	y, cb, cr []byte
	out       image.YCbCr
	scaler    scaler
	buf       bytes.Buffer
	quality   int

	// retouch: working copies of the planes (the decoded and the scaled planes
	// are never written to), the mask at the shown size, and the scratch memory
	wy, wcb, wcr []byte
	alpha        *image.Gray
	rt           retoucher
}

func newRenderer() *renderer { return &renderer{quality: 85} }

var errTooLarge = errors.New("live: the frame is too large")
var errFormat = errors.New("live: unsupported JPEG colour format")

// render makes one frame. The result is a new slice; the source is only read.
func (r *renderer) render(j renderJob) ([]byte, timings, error) {
	var tm timings
	mark := time.Now()
	lap := func(d *time.Duration) {
		now := time.Now()
		*d, mark = now.Sub(mark), now
	}
	src := j.src
	img, err := decodeFrame(src)
	if err != nil {
		return nil, tm, err
	}
	yp, cbp, crp, err := planesOf(img)
	if err != nil {
		return nil, tm, err
	}
	lap(&tm.decode)
	var faces *Faces
	if j.tap != nil {
		faces = j.tap(img)
		mark = time.Now() // following faces is measured on its own
	}

	tm.srcW, tm.srcH = yp.w, yp.h
	w, h := fit(yp.w, yp.h, j.maxShort)
	tm.outW, tm.outH = w, h
	cw, ch := (w+1)/2, (h+1)/2
	sw, sh := yp.w, yp.h
	yp = r.scaler.resize(yp, w, h, &r.y)
	cbp = r.scaler.resize(cbp, cw, ch, &r.cb)
	crp = r.scaler.resize(crp, cw, ch, &r.cr)
	lap(&tm.scale)

	if j.beauty != nil && faces != nil {
		if chosen := j.beauty.choose(faces, sw, sh, orientationOf(src)); len(chosen) > 0 {
			yp, cbp, crp = r.retouch(faces, chosen, yp, cbp, crp, j.beauty.params)
			tm.enhanced = len(chosen)
		}
		lap(&tm.beauty)
	}

	r.prepare(w, h)
	if j.cube != nil {
		grade(&r.out, yp, cbp, crp, j.cube)
	} else {
		copyPlane(r.out.Y, r.out.YStride, yp)
		copyPlane(r.out.Cb, r.out.CStride, cbp)
		copyPlane(r.out.Cr, r.out.CStride, crp)
	}
	lap(&tm.grade)

	r.buf.Reset()
	if err := jpeg.Encode(&r.buf, &r.out, &jpeg.Options{Quality: r.quality}); err != nil {
		return nil, tm, err
	}
	enc := r.buf.Bytes()
	exif := exifSegment(src) // the browser orients the result as it would the original
	out := make([]byte, 0, len(enc)+len(exif))
	out = append(append(append(out, enc[:2]...), exif...), enc[2:]...)
	lap(&tm.encode)
	return out, tm, nil
}

// retouch works on copies of the planes, which it returns. The planes it is given
// may be the decoded frame itself (when nothing was scaled), which the facial
// analysis still reads, so they are never written to.
func (r *renderer) retouch(faces *Faces, chosen []pickedFace, yp, cbp, crp plane, p retouchParams) (plane, plane, plane) {
	w, h := yp.w, yp.h
	if r.alpha == nil || r.alpha.Rect.Dx() != w || r.alpha.Rect.Dy() != h {
		r.alpha = image.NewGray(image.Rect(0, 0, w, h))
	}
	regions := regionsOf(faces, chosen, w, h, r.alpha)
	work := [3]plane{
		copyOf(yp, &r.wy), copyOf(cbp, &r.wcb), copyOf(crp, &r.wcr),
	}
	r.rt.retouch(work, [3]plane{yp, cbp, crp}, r.alpha, regions, p)
	return work[0], work[1], work[2]
}

// copyOf returns a tightly packed copy of p in *buf.
func copyOf(p plane, buf *[]byte) plane {
	if cap(*buf) < p.w*p.h {
		*buf = make([]byte, p.w*p.h)
	}
	d := (*buf)[:p.w*p.h]
	for y := 0; y < p.h; y++ {
		copy(d[y*p.w:(y+1)*p.w], p.pix[y*p.stride:y*p.stride+p.w])
	}
	return plane{pix: d, stride: p.w, w: p.w, h: p.h}
}

func copyPlane(dst []byte, stride int, p plane) {
	for y := 0; y < p.h; y++ {
		copy(dst[y*stride:y*stride+p.w], p.pix[y*p.stride:y*p.stride+p.w])
	}
}

func (r *renderer) prepare(w, h int) {
	if r.out.Rect.Dx() == w && r.out.Rect.Dy() == h {
		return
	}
	r.out = *image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
}

// grade applies the table to 4:2:0 planes: every luma pixel is looked up with
// its block's chroma, and the block's new chroma is their average.
func grade(dst *image.YCbCr, yp, cbp, crp plane, c *cube) {
	w, h := yp.w, yp.h
	for cy := 0; cy < cbp.h; cy++ {
		y0 := 2 * cy
		y1 := min(y0+1, h-1) // an odd height has a last block of one row
		in0, in1 := yp.pix[y0*yp.stride:][:w], yp.pix[y1*yp.stride:][:w]
		out0, out1 := dst.Y[y0*dst.YStride:][:w], dst.Y[y1*dst.YStride:][:w]
		cbIn, crIn := cbp.pix[cy*cbp.stride:][:cbp.w], crp.pix[cy*crp.stride:][:cbp.w]
		cbOut, crOut := dst.Cb[cy*dst.CStride:][:cbp.w], dst.Cr[cy*dst.CStride:][:cbp.w]
		for cx := range cbOut {
			x0 := 2 * cx
			x1 := min(x0+1, w-1) // and an odd width one column
			cb1 := int32(cbIn[cx]) - 128
			cr1 := int32(crIn[cx]) - 128
			rd, gd, bd := 91881*cr1, -22554*cb1-46802*cr1, 116130*cb1
			px := func(y uint8) (int32, int32, int32) {
				yy := int32(y) * 0x10101
				return c.at(clamp8(yy+rd), clamp8(yy+gd), clamp8(yy+bd))
			}
			ay, ab, ar := px(in0[x0])
			by, bb, br := px(in0[x1])
			cyy, cbb, cr := px(in1[x0])
			dy, db, dr := px(in1[x1])
			const half = 1 << (cubeFrac - 1)
			out0[x0], out0[x1] = uint8((ay+half)>>cubeFrac), uint8((by+half)>>cubeFrac)
			out1[x0], out1[x1] = uint8((cyy+half)>>cubeFrac), uint8((dy+half)>>cubeFrac)
			cbOut[cx] = uint8(min((ab+bb+cbb+db+4*half)>>(cubeFrac+2), 255))
			crOut[cx] = uint8(min((ar+br+cr+dr+4*half)>>(cubeFrac+2), 255))
		}
	}
}

// clamp8 converts a 16.16 channel value, as color.YCbCrToRGB does.
func clamp8(v int32) uint8 {
	v >>= 16
	if uint32(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return uint8(v)
}

func chromaSize(w, h int, r image.YCbCrSubsampleRatio) (int, int) {
	switch r {
	case image.YCbCrSubsampleRatio422:
		return (w + 1) / 2, h
	case image.YCbCrSubsampleRatio420:
		return (w + 1) / 2, (h + 1) / 2
	case image.YCbCrSubsampleRatio440:
		return w, (h + 1) / 2
	case image.YCbCrSubsampleRatio411:
		return (w + 3) / 4, h
	case image.YCbCrSubsampleRatio410:
		return (w + 3) / 4, (h + 1) / 2
	}
	return w, h
}

// fit limits the short side, keeping the aspect ratio and never enlarging.
func fit(w, h, maxShort int) (int, int) {
	short := min(w, h)
	if maxShort <= 0 || short <= maxShort {
		return w, h
	}
	return max(1, (w*maxShort+short/2)/short), max(1, (h*maxShort+short/2)/short)
}

// exifSegment returns the whole APP1 Exif segment of a JPEG, or nil.
func exifSegment(b []byte) []byte {
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		marker := b[i+1]
		if marker == 0xda || marker == 0xd9 {
			break
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		if marker == 0xe1 && n >= 8 && string(b[i+4:i+10]) == "Exif\x00\x00" {
			return b[i : i+2+n]
		}
		i += 2 + n
	}
	return nil
}
