package live

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"testing"
	"time"
)

// CG-1 and the live retouch: the preview keeps the camera's picture exactly as
// large, as cropped and as oriented as it was, and the retouch lands on the face
// wherever the frame is stored.

// storedFrame is the upright scene as a camera would store it for EXIF
// orientation o, with the orientation mark.
func storedFrame(t *testing.T, o int, upright *image.NRGBA) []byte {
	t.Helper()
	uw, uh := upright.Rect.Dx(), upright.Rect.Dy()
	sw, sh := uw, uh
	if o == 6 || o == 8 {
		sw, sh = uh, uw
	}
	stored := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			p := uprightFromStored(o, Point{(float64(x) + 0.5) / float64(sw), (float64(y) + 0.5) / float64(sh)})
			ux, uy := min(uw-1, max(0, int(p.X*float64(uw)))), min(uh-1, max(0, int(p.Y*float64(uh))))
			stored.SetNRGBA(x, y, upright.NRGBAAt(ux, uy))
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, yuv420(stored), &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	plain := b.Bytes()
	if o == 1 {
		return plain
	}
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, byte(o), 0, 0, 0, 0, 0, 0, 0}
	body := append([]byte("Exif\x00\x00"), tiff...)
	app1 := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(body)+2))
	app1 = append(app1, body...)
	return append(append(append([]byte{}, plain[:2]...), app1...), plain[2:]...)
}

func TestTheRetouchKeepsTheCamerasGeometryWhateverTheOrientation(t *testing.T) {
	face := disc{x: 200, y: 150, r: 60}
	upright := synth(640, 360, Point{}, face)
	for _, o := range []int{1, 3, 6, 8} {
		t.Run(map[int]string{1: "landscape", 3: "upside down", 6: "portrait, rotated right", 8: "portrait, rotated left"}[o], func(t *testing.T) {
			frame := storedFrame(t, o, upright)
			src := newFakeSource()
			e := New(src, Options{Workers: 1, Faces: func() (FaceModel, error) { return &colourModel{}, nil }})
			t.Cleanup(e.Close)
			e.SetRecipe(Recipe{Enabled: true, Beauty: softBeauty(t)})
			s := watch(t, e)
			stop := make(chan struct{})
			done := make(chan struct{})
			go func() {
				defer close(done)
				tick := time.NewTicker(33 * time.Millisecond)
				defer tick.Stop()
				for {
					src.pushNow(frame)
					select {
					case <-stop:
						return
					case <-tick.C:
					}
				}
			}()
			t.Cleanup(func() { close(stop); <-done })

			base, _, err := newRenderer().render(renderJob{src: frame, maxShort: 720})
			if err != nil {
				t.Fatal(err)
			}
			var out Output
			until(t, s, "a retouched frame", func(o Output) bool { out = o; return !o.Raw && e.Status().Beauty.Faces > 0 })

			cfg, err := jpeg.DecodeConfig(bytes.NewReader(out.JPEG))
			if err != nil {
				t.Fatal(err)
			}
			orig, _ := jpeg.DecodeConfig(bytes.NewReader(frame))
			if cfg.Width != orig.Width || cfg.Height != orig.Height {
				t.Fatalf("the preview is %d×%d, the camera's frame %d×%d: the retouch changed the geometry", cfg.Width, cfg.Height, orig.Width, orig.Height)
			}
			if !bytes.Equal(exifSegment(out.JPEG), exifSegment(frame)) {
				t.Fatal("the orientation mark was changed or dropped: orientation would be applied twice or not at all")
			}
			// where the retouch landed, against where the face is in the stored picture
			want := storedFromUpright(o, Point{face.x / 640, face.y / 360})
			a, b := decode(t, out.JPEG), decode(t, base)
			minX, minY, maxX, maxY, n := cfg.Width, cfg.Height, 0, 0, 0
			for y := 0; y < cfg.Height; y++ {
				for x := 0; x < cfg.Width; x++ {
					ra, ga, ba, _ := a.At(x, y).RGBA()
					rb, gb, bb, _ := b.At(x, y).RGBA()
					if max(abs(int(ra>>8)-int(rb>>8)), abs(int(ga>>8)-int(gb>>8)), abs(int(ba>>8)-int(bb>>8))) > 3 {
						minX, minY, maxX, maxY, n = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y), n+1
					}
				}
			}
			if n == 0 {
				t.Fatal("nothing was retouched")
			}
			cx, cy := float64(minX+maxX)/2, float64(minY+maxY)/2
			wx, wy := want.X*float64(cfg.Width), want.Y*float64(cfg.Height)
			if abs(int(cx-wx)) > 25 || abs(int(cy-wy)) > 25 {
				t.Fatalf("orientation %d: the retouch is centred at %.0f,%.0f, the face at %.0f,%.0f", o, cx, cy, wx, wy)
			}
			// nothing far from the face: the whole retouched area fits in the face's box plus the mask's reach
			side := 60.0*2 + 40
			if float64(maxX-minX) > side+20 && float64(maxY-minY) > side+20 || float64(maxX-minX) > 2*side || float64(maxY-minY) > 2*side {
				t.Fatalf("orientation %d: the retouch spreads over %d×%d pixels", o, maxX-minX, maxY-minY)
			}
		})
	}
}
