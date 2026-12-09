package live

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"strconv"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// Layers are what the operator asked to see on the diagnostic view.
type Layers struct{ Boxes, Landmarks, Tracks, Skin, Protected bool }

// Annotate draws what is known about a frame's faces onto that same frame, so a
// diagnostic picture can never show one moment's faces on another's. The result
// is upright, with its longer side at most long.
func Annotate(jpg []byte, f *Faces, layers Layers, long int) ([]byte, error) {
	img, err := decodeFrame(jpg)
	if err != nil {
		return nil, err
	}
	orient := orientationOf(jpg)
	if !supportedOrientation(orient) {
		orient = 1
	}
	var s scaler
	out, err := workingImage(&s, img, orient, long)
	if err != nil {
		return nil, err
	}
	if f != nil {
		annotate(out, f, layers)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, out, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// trackColours tell faces apart; the numbers do not mean anything beyond that.
var trackColours = []color.NRGBA{
	{255, 214, 0, 255}, {0, 229, 255, 255}, {255, 64, 129, 255}, {118, 255, 3, 255},
	{255, 145, 0, 255}, {179, 136, 255, 255}, {255, 255, 255, 255}, {255, 82, 82, 255},
}

var protectedColour = color.NRGBA{64, 120, 255, 255}

func annotate(out *image.NRGBA, f *Faces, layers Layers) {
	w, h := out.Rect.Dx(), out.Rect.Dy()
	fw, fh := float64(w), float64(h)
	if layers.Skin {
		upright := *f
		upright.Orientation = 1 // the picture being drawn on is upright
		alpha := image.NewGray(out.Rect)
		upright.SkinAlpha(alpha)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if a := int(alpha.Pix[y*alpha.Stride+x]) * 150 / 255; a > 0 {
					p := out.Pix[y*out.Stride+4*x:]
					p[0] = uint8(int(p[0]) * (255 - a) / 255)
					p[1] = uint8((int(p[1])*(255-a) + 255*a) / 255)
					p[2] = uint8((int(p[2])*(255-a) + 90*a) / 255)
				}
			}
		}
	}
	set := func(x, y int, c color.NRGBA) {
		if image.Pt(x, y).In(out.Rect) {
			out.SetNRGBA(x, y, c)
		}
	}
	dot := func(x, y, r int, c color.NRGBA) {
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				set(x+dx, y+dy, c)
			}
		}
	}
	for _, face := range f.List {
		c := trackColours[(face.Track-1+len(trackColours))%len(trackColours)]
		x0, y0 := int(face.Box.X*fw), int(face.Box.Y*fh)
		x1, y1 := int((face.Box.X+face.Box.W)*fw), int((face.Box.Y+face.Box.H)*fh)
		if layers.Protected && face.State == TrackTracked {
			for i, m := range face.Landmarks {
				rx, ry := vision.ProtectedRadii(i)
				for a := 0.0; a < 2*math.Pi; a += 0.12 {
					set(int(m.X*fw+rx*face.Box.W*fw*math.Cos(a)), int(m.Y*fh+ry*face.Box.H*fh*math.Sin(a)), protectedColour)
				}
			}
		}
		if layers.Boxes {
			// solid: followed; dashed: lost or not yet trusted
			solid := face.State == TrackTracked
			for x := x0; x <= x1; x++ {
				if solid || (x-x0)/6%2 == 0 {
					set(x, y0, c)
					set(x, y1, c)
					set(x, y0+1, c)
					set(x, y1-1, c)
				}
			}
			for y := y0; y <= y1; y++ {
				if solid || (y-y0)/6%2 == 0 {
					set(x0, y, c)
					set(x1, y, c)
					set(x0+1, y, c)
					set(x1-1, y, c)
				}
			}
		}
		if layers.Landmarks && face.State != TrackLost {
			for _, m := range face.Landmarks {
				dot(int(m.X*fw), int(m.Y*fh), 1, c)
			}
		}
		if layers.Tracks {
			label(out, x0, y0-18, strconv.Itoa(face.Track), c)
		}
	}
}

// digits is a 3×5 font, one bit per pixel, top row first.
var digits = [10]uint16{
	0b111_101_101_101_111, 0b010_110_010_010_111, 0b111_001_111_100_111, 0b111_001_111_001_111, 0b101_101_111_001_001,
	0b111_100_111_001_111, 0b111_100_111_101_111, 0b111_001_001_001_001, 0b111_101_111_101_111, 0b111_101_111_001_111,
}

// label writes a number on a dark plate, at three times the font's size.
func label(out *image.NRGBA, x, y int, text string, c color.NRGBA) {
	const k = 3
	x, y = max(0, x), max(0, y)
	fill := func(r image.Rectangle, c color.NRGBA) {
		r = r.Intersect(out.Rect)
		for py := r.Min.Y; py < r.Max.Y; py++ {
			for px := r.Min.X; px < r.Max.X; px++ {
				out.SetNRGBA(px, py, c)
			}
		}
	}
	fill(image.Rect(x, y, x+len(text)*4*k+k, y+7*k), color.NRGBA{0, 0, 0, 255})
	for i, ch := range text {
		if ch < '0' || ch > '9' {
			continue
		}
		bits := digits[ch-'0']
		for row := 0; row < 5; row++ {
			for col := 0; col < 3; col++ {
				if bits&(1<<(14-row*3-col)) != 0 {
					px, py := x+k+i*4*k+col*k, y+k+row*k
					fill(image.Rect(px, py, px+k, py+k), c)
				}
			}
		}
	}
}
