package live

import (
	"encoding/binary"
	"image"
)

// Coordinate spaces of the facial analysis.
//
//	stored   the pixel grid of the camera's JPEG
//	upright  that picture turned the way its EXIF orientation says it is seen
//	plane    upright pixels of the small image faces are followed in
//	working  upright pixels of the reduced image the models read
//
// Everything a result carries is upright and normalised: x and y run from 0 to 1
// across the upright frame, so it does not depend on the camera's size, on the
// processing level or on which of the images above it was measured in. Mirroring
// is a matter of display only and never appears here.

// Point is a position.
type Point struct{ X, Y float64 }

// Box is an axis-aligned rectangle: top-left corner and size.
type Box struct{ X, Y, W, H float64 }

// Center of the box.
func (b Box) Center() Point { return Point{b.X + b.W/2, b.Y + b.H/2} }

// Size is the longer side: the measure motion is compared with.
func (b Box) Size() float64 { return max(b.W, b.H) }

func (b Box) area() float64 { return max(0, b.W) * max(0, b.H) }

func (b Box) intersect(o Box) Box {
	x0, y0 := max(b.X, o.X), max(b.Y, o.Y)
	x1, y1 := min(b.X+b.W, o.X+o.W), min(b.Y+b.H, o.Y+o.H)
	return Box{x0, y0, max(0, x1-x0), max(0, y1-y0)}
}

// IoU is the intersection over the union of two boxes.
func (b Box) IoU(o Box) float64 {
	i := b.intersect(o).area()
	u := b.area() + o.area() - i
	if u <= 0 {
		return 0
	}
	return i / u
}

// scaled multiplies the coordinates, for moving between spaces of one orientation.
func (b Box) scaled(sx, sy float64) Box { return Box{b.X * sx, b.Y * sy, b.W * sx, b.H * sy} }

// centred makes a box of the given size around a point.
func centred(c Point, w, h float64) Box { return Box{c.X - w/2, c.Y - h/2, w, h} }

// visible is the part of the box inside a w×h frame, as a fraction of the box.
func (b Box) visible(w, h float64) float64 {
	if b.area() <= 0 {
		return 0
	}
	return b.intersect(Box{0, 0, w, h}).area() / b.area()
}

// Supported EXIF orientations: upright and the three rotations. Mirrored ones
// are not produced by cameras; analysis reports them unsupported.
func supportedOrientation(o int) bool { return o == 1 || o == 3 || o == 6 || o == 8 }

// uprightSize is the size of the upright picture of a w×h stored one.
func uprightSize(o, w, h int) (int, int) {
	if o == 6 || o == 8 {
		return h, w
	}
	return w, h
}

// storedFromUpright maps a normalised upright point to the stored picture.
func storedFromUpright(o int, p Point) Point {
	switch o {
	case 3:
		return Point{1 - p.X, 1 - p.Y}
	case 6: // seen rotated a quarter turn clockwise
		return Point{p.Y, 1 - p.X}
	case 8:
		return Point{1 - p.Y, p.X}
	}
	return p
}

// uprightFromStored is the inverse of storedFromUpright.
func uprightFromStored(o int, p Point) Point {
	switch o {
	case 3:
		return Point{1 - p.X, 1 - p.Y}
	case 6:
		return Point{1 - p.Y, p.X}
	case 8:
		return Point{p.Y, 1 - p.X}
	}
	return p
}

// storedPixel is the stored pixel that upright pixel (x, y) of a uw×uh picture
// shows.
func storedPixel(o, x, y, uw, uh int) (int, int) {
	switch o {
	case 3:
		return uw - 1 - x, uh - 1 - y
	case 6:
		return y, uw - 1 - x
	case 8:
		return uh - 1 - y, x
	}
	return x, y
}

// orientationOf reads the EXIF orientation of a JPEG; 1 when it has none.
func orientationOf(jpg []byte) int {
	seg := exifSegment(jpg)
	if len(seg) < 18 {
		return 1
	}
	t := seg[10:] // the TIFF header after "Exif\0\0"
	var order binary.ByteOrder = binary.LittleEndian
	if string(t[:2]) == "MM" {
		order = binary.BigEndian
	}
	at := int(order.Uint32(t[4:]))
	if at < 8 || at+2 > len(t) {
		return 1
	}
	for i, n := 0, int(order.Uint16(t[at:])); i < n; i++ {
		e := at + 2 + 12*i
		if e+12 > len(t) {
			break
		}
		if order.Uint16(t[e:]) == 0x0112 {
			if v := int(order.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			break
		}
	}
	return 1
}

// planesOf returns the decoded planes of a camera frame. Chroma of a grey frame
// is a single neutral sample.
func planesOf(img image.Image) (y, cb, cr plane, err error) {
	switch s := img.(type) {
	case *image.YCbCr:
		w, h := s.Rect.Dx(), s.Rect.Dy()
		cw, ch := chromaSize(w, h, s.SubsampleRatio)
		return plane{s.Y, s.YStride, w, h}, plane{s.Cb, s.CStride, cw, ch}, plane{s.Cr, s.CStride, cw, ch}, nil
	case *image.Gray:
		w, h := s.Rect.Dx(), s.Rect.Dy()
		grey := []byte{128}
		return plane{s.Pix, s.Stride, w, h}, plane{grey, 1, 1, 1}, plane{grey, 1, 1, 1}, nil
	}
	return y, cb, cr, errFormat
}

// workingImage is the frame as the models read it: upright RGB with the longer
// side reduced to long.
func workingImage(s *scaler, img image.Image, o, long int) (*image.NRGBA, error) {
	yp, cbp, crp, err := planesOf(img)
	if err != nil {
		return nil, err
	}
	w, h := yp.w, yp.h
	if m := max(w, h); m > long {
		w, h = max(1, (w*long+m/2)/m), max(1, (h*long+m/2)/m)
	}
	var yb, cbb, crb []byte
	yp = s.resize(yp, w, h, &yb)
	cbp = s.resize(cbp, w, h, &cbb)
	crp = s.resize(crp, w, h, &crb)
	uw, uh := uprightSize(o, w, h)
	out := image.NewNRGBA(image.Rect(0, 0, uw, uh))
	for y := 0; y < uh; y++ {
		row := out.Pix[y*out.Stride:]
		for x := 0; x < uw; x++ {
			sx, sy := storedPixel(o, x, y, uw, uh)
			yy := int32(yp.pix[sy*yp.stride+sx]) * 0x10101
			cb := int32(cbp.pix[sy*cbp.stride+sx]) - 128
			cr := int32(crp.pix[sy*crp.stride+sx]) - 128
			row[4*x] = clamp8(yy + 91881*cr)
			row[4*x+1] = clamp8(yy - 22554*cb - 46802*cr)
			row[4*x+2] = clamp8(yy + 116130*cb)
			row[4*x+3] = 255
		}
	}
	return out, nil
}

// halved averages 2×2 blocks.
func halved(src *image.NRGBA) *image.NRGBA {
	w, h := src.Rect.Dx()/2, src.Rect.Dy()/2
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		a, b := src.Pix[2*y*src.Stride:], src.Pix[(2*y+1)*src.Stride:]
		row := out.Pix[y*out.Stride:]
		for x := 0; x < w; x++ {
			for k := 0; k < 4; k++ {
				row[4*x+k] = uint8((int(a[8*x+k]) + int(a[8*x+4+k]) + int(b[8*x+k]) + int(b[8*x+4+k]) + 2) / 4)
			}
		}
	}
	return out
}
