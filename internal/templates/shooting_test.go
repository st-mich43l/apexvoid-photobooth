package templates

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
)

// coordinatePhoto encodes every pixel's own position: red = x as a fraction of the width, green = y of the height. What
// a composed canvas shows can then be read back as "which part of the photograph is this".
func coordinatePhoto(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(math.Round(255 * (float64(x) + 0.5) / float64(w))), uint8(math.Round(255 * (float64(y) + 0.5) / float64(h))), 128, 255})
		}
	}
	return img
}

// assertRendered composes t from coordinate photographs and checks that the four sides of every window show the
// coordinates the capture area says are at the sides of its crop.
func assertRendered(t *testing.T, tpl Template, srcW, srcH int) {
	t.Helper()
	photo := coordinatePhoto(srcW, srcH)
	photos := make([]image.Image, tpl.Photos())
	for i := range photos {
		photos[i] = photo
	}
	canvas, err := Compose(tpl, photos, nil, RenderContext{})
	if err != nil {
		t.Fatalf("%s: %v", tpl.ID, err)
	}
	area := tpl.CaptureArea(srcW, srcH)
	if len(area.Slots) != len(tpl.Slots) {
		t.Fatalf("%s: %d windows for %d slots", tpl.ID, len(area.Slots), len(tpl.Slots))
	}
	const inset = 3
	const tolerance = 0.012 // two grey levels of the encoding plus resampling at the edge
	for _, s := range area.Slots {
		w := image.Rect(s.Window.X, s.Window.Y, s.Window.X+s.Window.W, s.Window.Y+s.Window.H)
		// where a canvas pixel of this window should come from
		want := func(p image.Point) (float64, float64) {
			return s.Area.X + (float64(p.X-w.Min.X)+0.5)/float64(w.Dx())*s.Area.W,
				s.Area.Y + (float64(p.Y-w.Min.Y)+0.5)/float64(w.Dy())*s.Area.H
		}
		mid := image.Pt((w.Min.X+w.Max.X)/2, (w.Min.Y+w.Max.Y)/2)
		for _, p := range []image.Point{{w.Min.X + inset, mid.Y}, {w.Max.X - 1 - inset, mid.Y}, {mid.X, w.Min.Y + inset}, {mid.X, w.Max.Y - 1 - inset}, mid} {
			got := canvas.NRGBAAt(p.X, p.Y)
			x, y := want(p)
			if math.Abs(float64(got.R)/255-x) > tolerance || math.Abs(float64(got.G)/255-y) > tolerance {
				t.Errorf("%s %dx%d slot %d at %v: the canvas shows (%.3f, %.3f), the area says (%.3f, %.3f)",
					tpl.ID, srcW, srcH, s.Index, p, float64(got.R)/255, float64(got.G)/255, x, y)
				return
			}
		}
	}
}

var shootingSources = [][2]int{{900, 600}, {800, 600}, {960, 540}, {600, 900}}

var nineLayouts = []string{"strip2", "strip3", "strip4", "twoup4", "sheet2", "sheet4", "sheet6", "p57", "single"}

func plainFrame(t *testing.T, layout string, dpi int) Template {
	t.Helper()
	for _, f := range Builtin() {
		if f.ID == "plain."+layout {
			f.DPI = dpi
			return f
		}
	}
	t.Fatalf("no plain.%s", layout)
	return Template{}
}

func TestEveryBuiltinLayoutShowsExactlyItsCaptureArea(t *testing.T) {
	if len(layouts()) != len(nineLayouts) {
		t.Fatalf("%d layouts; update this list and the documented geometry table", len(layouts()))
	}
	for _, layout := range nineLayouts {
		for _, src := range shootingSources {
			for _, dpi := range []int{300, 600} {
				tpl := plainFrame(t, layout, dpi)
				a := tpl.CaptureArea(src[0], src[1])
				if !a.Meaningful || a.Mode != AreaSingle || a.Share < 0.999 {
					t.Errorf("%s %v @%d: mode %s share %.3f: built-in windows are all alike", layout, src, dpi, a.Mode, a.Share)
				}
				for _, s := range a.Slots {
					if !a.Safe.Intersect(s.Area).same(a.Safe) {
						t.Errorf("%s: the common area leaves window %d", layout, s.Index)
					}
				}
				if dpi == 300 {
					assertRendered(t, tpl, src[0], src[1])
				}
			}
		}
	}
}

// Every frame of the catalogue, with its borders and rounded corners, keeps what the area says.
func TestDecoratedFramesKeepTheSameAreaAtBothResolutions(t *testing.T) {
	for _, f := range Builtin() {
		if f.Legacy {
			continue
		}
		low := f.CaptureArea(6000, 4000)
		f.DPI = 600
		high := f.CaptureArea(6000, 4000)
		if !low.Meaningful || !high.Meaningful {
			t.Errorf("%s: not usable (%s %.2f)", f.ID, low.Mode, low.Share)
		}
		// a pixel of rounding at the lower resolution
		if math.Abs(low.Safe.X-high.Safe.X) > 0.004 || math.Abs(low.Safe.W-high.Safe.W) > 0.008 || math.Abs(low.Safe.Y-high.Safe.Y) > 0.004 || math.Abs(low.Safe.H-high.Safe.H) > 0.008 {
			t.Errorf("%s: 300 and 600 dpi differ: %+v %+v", f.ID, low.Safe, high.Safe)
		}
	}
}

func custom(id string, border float64, slots ...Slot) Template {
	return Template{ID: id, Name: id, Geometry: Geometry{WidthIn: 4, HeightIn: 6, DPI: 300, Slots: slots}, Style: Style{Background: "#101010", BorderIn: border, BorderCol: "#ffffff"}}
}

func TestMixedAndRepeatedWindowsShareACommonArea(t *testing.T) {
	// a wide and a tall window, the wide photograph repeated, with borders and fractional positions
	tpl := custom("mixed", 0.033,
		Slot{X: 0.137, Y: 0.141, W: 3.711, H: 2.003, Photo: 0},
		Slot{X: 0.137, Y: 2.3, W: 1.801, H: 3.4, Photo: 1, FocusX: 0.2},
		Slot{X: 2.04, Y: 2.3, W: 1.8, H: 1.7, Photo: 0},
	)
	for _, src := range shootingSources {
		a := tpl.CaptureArea(src[0], src[1])
		if a.Mode != AreaCommon || !a.Meaningful {
			t.Fatalf("%v: %s %.2f", src, a.Mode, a.Share)
		}
		for _, s := range a.Slots {
			if in := a.Safe.Intersect(s.Area); !in.same(a.Safe) {
				t.Errorf("%v: the common area leaves window %d: %+v of %+v", src, s.Index, in, a.Safe)
			}
		}
		assertRendered(t, tpl, src[0], src[1])
		// the first photograph is in two differently shaped windows: only what both keep is certain to be visible
		first, ok := a.PhotoArea(0)
		if !ok || !first.same(a.Slots[0].Area.Intersect(a.Slots[2].Area)) {
			t.Errorf("%v: area of photo 1 = %+v", src, first)
		}
		if second, ok := a.PhotoArea(1); !ok || !second.same(a.Slots[1].Area) {
			t.Errorf("%v: area of photo 2 = %+v", src, second)
		}
		if _, ok := a.PhotoArea(7); ok {
			t.Error("a photograph no window shows has no area")
		}
	}
}

func TestWindowsWithNothingUsableInCommon(t *testing.T) {
	apart := custom("apart", 0, // two thin bands anchored at opposite edges
		Slot{X: 0, Y: 0, W: 4, H: 0.8, Photo: 0, FocusY: 0.001}, Slot{X: 0, Y: 1, W: 4, H: 0.8, Photo: 1, FocusY: 1})
	if a := apart.CaptureArea(900, 600); a.Mode != AreaNone || a.Meaningful || !a.Safe.Empty() || a.Share != 0 {
		t.Errorf("no common part: %+v", a)
	}
	barely := custom("barely", 0,
		Slot{X: 0, Y: 0, W: 4, H: 1.6, Photo: 0, FocusY: 0.001}, Slot{X: 0, Y: 2, W: 4, H: 1.6, Photo: 1, FocusY: 1})
	if a := barely.CaptureArea(900, 600); a.Mode != AreaCommon || a.Meaningful || a.Safe.Empty() || a.Share >= MinSafeShare {
		t.Errorf("a sliver in common is not a shooting area: %+v", a)
	}
	for _, bad := range [][2]int{{0, 600}, {900, 0}, {-1, -1}} {
		if a := apart.CaptureArea(bad[0], bad[1]); a.Mode != AreaNone || a.Meaningful || len(a.Slots) != 0 {
			t.Errorf("%v: %+v", bad, a)
		}
	}
}

func TestOnPreview(t *testing.T) {
	r := NormRect{0.1, 0.2, 0.5, 0.6}
	near := func(a, b NormRect) bool { return a.same(b) }
	cases := []struct {
		name    string
		view    LiveView
		want    NormRect
		clipped bool
	}{
		{"same field of view", LiveView{}, r, false},
		{"mirrored", LiveView{Mirror: true}, NormRect{0.4, 0.2, 0.5, 0.6}, false},
		{"live shows the middle", LiveView{FOV: NormRect{0.1, 0.1, 0.8, 0.8}}, NormRect{0, 0.125, 0.625, 0.75}, false},
		{"live shows less than the area", LiveView{FOV: NormRect{0.25, 0, 0.5, 1}}, NormRect{0, 0.2, 0.7, 0.6}, true},
		{"live has black bars", LiveView{FOV: NormRect{0, -0.25, 1, 1.5}}, NormRect{0.1, 0.3, 0.5, 0.4}, false},
		{"mirrored and cropped", LiveView{Mirror: true, FOV: NormRect{0.1, 0.1, 0.8, 0.8}}, NormRect{0.375, 0.125, 0.625, 0.75}, false},
	}
	for _, c := range cases {
		got, clipped := c.view.OnPreview(r)
		if !near(got, c.want) || clipped != c.clipped {
			t.Errorf("%s: %+v clipped=%v, want %+v %v", c.name, got, clipped, c.want, c.clipped)
		}
	}
}

// asStored turns a displayed picture into the pixels a camera would store with EXIF orientation o.
func asStored(shown *image.NRGBA, o int) *image.NRGBA {
	w, h := shown.Rect.Dx(), shown.Rect.Dy()
	if o >= 5 {
		w, h = h, w
	}
	// where the stored pixel (x, y) appears when displayed, per the EXIF definition
	at := [9]func(x, y int) (int, int){
		1: func(x, y int) (int, int) { return x, y },
		2: func(x, y int) (int, int) { return w - 1 - x, y },
		3: func(x, y int) (int, int) { return w - 1 - x, h - 1 - y },
		4: func(x, y int) (int, int) { return x, h - 1 - y },
		5: func(x, y int) (int, int) { return y, x },
		6: func(x, y int) (int, int) { return h - 1 - y, x },
		7: func(x, y int) (int, int) { return h - 1 - y, w - 1 - x },
		8: func(x, y int) (int, int) { return y, w - 1 - x },
	}[o]
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := at(x, y)
			out.SetNRGBA(x, y, shown.NRGBAAt(dx, dy))
		}
	}
	return out
}

// exifJPEG encodes img and tags it with the orientation.
func exifJPEG(t *testing.T, img image.Image, o int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, byte(o), 0, 0, 0, 0, 0, 0}
	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{}, buf.Bytes()[:2]...)
	out = binary.BigEndian.AppendUint16(append(out, 0xFF, 0xE1), uint16(len(seg)+2))
	return append(append(out, seg...), buf.Bytes()[2:]...)
}

// The geometry is always in displayed coordinates: whatever the camera stores, the same part of what the guest saw
// ends up in the window.
func TestEveryEXIFOrientationKeepsTheSameArea(t *testing.T) {
	for _, displayed := range [][2]int{{900, 600}, {600, 900}} {
		shown := coordinatePhoto(displayed[0], displayed[1])
		for o := 1; o <= 8; o++ {
			data := exifJPEG(t, asStored(shown, o), o)
			w, h, err := media.Dimensions(data)
			if err != nil || w != displayed[0] || h != displayed[1] {
				t.Fatalf("orientation %d: displayed size %dx%d %v", o, w, h, err)
			}
			decoded, err := media.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			for _, layout := range []string{"strip2", "strip4", "sheet6"} {
				tpl := plainFrame(t, layout, 300)
				photos := make([]image.Image, tpl.Photos())
				for i := range photos {
					photos[i] = decoded
				}
				canvas, err := Compose(tpl, photos, nil, RenderContext{})
				if err != nil {
					t.Fatal(err)
				}
				for _, s := range tpl.CaptureArea(w, h).Slots {
					x, y := s.Window.X+3, s.Window.Y+s.Window.H/2
					got := canvas.NRGBAAt(x, y)
					wantX := s.Area.X + 3.5/float64(s.Window.W)*s.Area.W
					wantY := s.Area.Y + (float64(s.Window.H/2)+0.5)/float64(s.Window.H)*s.Area.H
					if math.Abs(float64(got.R)/255-wantX) > 0.02 || math.Abs(float64(got.G)/255-wantY) > 0.02 {
						t.Fatalf("orientation %d %s slot %d: (%.3f, %.3f), want (%.3f, %.3f)", o, layout, s.Index,
							float64(got.R)/255, float64(got.G)/255, wantX, wantY)
					}
				}
			}
		}
	}
}
