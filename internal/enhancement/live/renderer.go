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
	srcW, srcH, outW, outH       int
}

type renderFunc func(src []byte, c *cube, maxShort int) ([]byte, timings, error)

// renderer holds one worker's buffers, reused between frames.
type renderer struct {
	y, cb, cr []byte
	out       image.YCbCr
	scaler    scaler
	buf       bytes.Buffer
	quality   int
}

func newRenderer() *renderer { return &renderer{quality: 85} }

var errTooLarge = errors.New("live: the frame is too large")
var errFormat = errors.New("live: unsupported JPEG colour format")

// render grades one frame. The result is a new slice; src is only read.
func (r *renderer) render(src []byte, c *cube, maxShort int) ([]byte, timings, error) {
	var tm timings
	mark := time.Now()
	lap := func(d *time.Duration) {
		now := time.Now()
		*d, mark = now.Sub(mark), now
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return nil, tm, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return nil, tm, errTooLarge
	}
	img, err := jpeg.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, tm, err
	}
	var yp, cbp, crp plane
	switch s := img.(type) {
	case *image.YCbCr:
		w, h := s.Rect.Dx(), s.Rect.Dy()
		cw, ch := chromaSize(w, h, s.SubsampleRatio)
		yp = plane{s.Y, s.YStride, w, h}
		cbp, crp = plane{s.Cb, s.CStride, cw, ch}, plane{s.Cr, s.CStride, cw, ch}
	case *image.Gray:
		w, h := s.Rect.Dx(), s.Rect.Dy()
		yp = plane{s.Pix, s.Stride, w, h}
		grey := []byte{128}
		cbp, crp = plane{grey, 1, 1, 1}, plane{grey, 1, 1, 1}
	default:
		return nil, tm, errFormat
	}
	lap(&tm.decode)

	tm.srcW, tm.srcH = yp.w, yp.h
	w, h := fit(yp.w, yp.h, maxShort)
	tm.outW, tm.outH = w, h
	cw, ch := (w+1)/2, (h+1)/2
	yp = r.scaler.resize(yp, w, h, &r.y)
	cbp = r.scaler.resize(cbp, cw, ch, &r.cb)
	crp = r.scaler.resize(crp, cw, ch, &r.cr)
	lap(&tm.scale)

	r.prepare(w, h)
	grade(&r.out, yp, cbp, crp, c)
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
