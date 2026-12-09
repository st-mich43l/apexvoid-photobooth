//go:build windows && amd64 && embedvision

package live

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// The bundled models in the live pipeline, on moving pictures of real faces.

// borrowed lets several engines use one model.
type borrowed struct{ *vision.LiveModel }

func (borrowed) Close() error { return nil }

func openModels(t *testing.T) *vision.LiveModel {
	t.Helper()
	m, err := vision.NewBundledLiveModel(2)
	if err != nil {
		t.Fatalf("open the bundled models: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func loadImage(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func toNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(n, n.Rect, src, b.Min, draw.Src)
	return n
}

// place draws src so that the point `at` of src lands on `to`, scaled and turned.
func place(dst *image.NRGBA, src image.Image, at, to Point, scale, turn float64) {
	sin, cos := math.Sincos(turn)
	m := f64.Aff3{
		scale * cos, -scale * sin, to.X - scale*(cos*at.X-sin*at.Y),
		scale * sin, scale * cos, to.Y - scale*(sin*at.X+cos*at.Y),
	}
	xdraw.BiLinear.Transform(dst, m, src, src.Bounds(), xdraw.Over, nil)
}

// reducedTo scales a photograph so that its face box is width pixels wide.
func reducedTo(photo *image.NRGBA, face image.Rectangle, width float64) (*image.NRGBA, Box) {
	s := width / float64(face.Dx())
	out := image.NewNRGBA(image.Rect(0, 0, int(float64(photo.Rect.Dx())*s), int(float64(photo.Rect.Dy())*s)))
	xdraw.CatmullRom.Scale(out, out.Rect, photo, photo.Rect, xdraw.Src, nil)
	return out, Box{float64(face.Min.X), float64(face.Min.Y), float64(face.Dx()), float64(face.Dy())}.scaled(s, s)
}

// played is one output of a sequence.
type played struct {
	frame int
	faces *Faces
}

// play feeds the frames to an engine in real time and returns what it said about
// each one it showed.
func play(t *testing.T, model *vision.LiveModel, frames [][]byte, fps float64) ([]played, FaceStatus) {
	t.Helper()
	src := newFakeSource()
	e := New(src, Options{Faces: func() (FaceModel, error) { return borrowed{model}, nil }})
	defer e.Close()
	e.SetRecipe(warm(1)) // the colour pipeline runs too, as in use
	s, err := e.SubscribeFaces()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// open the models and settle before the sequence starts
	for i := 0; i < int(fps); i++ {
		src.pushNow(frames[0])
		time.Sleep(time.Duration(float64(time.Second) / fps))
	}
	before := src.latest.Seq
	done := make(chan []played)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		var out []played
		for {
			o, err := s.Next(ctx)
			if err != nil {
				done <- out
				return
			}
			if o.Source > before {
				out = append(out, played{int(o.Source - before - 1), o.Faces})
			}
		}
	}()
	start := time.Now()
	for i, f := range frames {
		time.Sleep(time.Until(start.Add(time.Duration(float64(i) / fps * float64(time.Second)))))
		src.pushNow(f)
	}
	time.Sleep(300 * time.Millisecond)
	status := e.FaceStatus()
	cancel()
	return <-done, status
}

func encodeAll(t *testing.T, frames []*image.NRGBA) [][]byte {
	t.Helper()
	out := make([][]byte, len(frames))
	for i, f := range frames {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, f, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatal(err)
		}
		out[i] = b.Bytes()
	}
	return out
}

// A licensed portrait swaying and coming closer: the real detector and segmenter
// must find it, the tracker must stay on it and the mask must stay on its skin.
func TestBundledModelsFollowAMovingPortrait(t *testing.T) {
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the ephemeral licensed-fixture directory")
	}
	model := openModels(t)
	photo := toNRGBA(loadImage(t, filepath.Join(root, "portrait-woman-cc-by-2.0.jpg")))
	// where the face is in the photograph, by the same model at full size
	found, err := model.Faces(context.Background(), photo, photo.Rect)
	if err != nil || len(found) == 0 {
		t.Fatalf("no face in the fixture: %v", err)
	}
	const w, h, fps, n = 960, 540, 30.0, 180
	// reduced once so that the face is 200 px wide, someone at a booth
	photo, face := reducedTo(photo, found[0].Bounds, 200)
	centre := face.Center()
	var frames []*image.NRGBA
	var truth []Box
	for i := 0; i < n; i++ {
		t := float64(i) / fps
		scale := 1 + 0.12*math.Sin(2*math.Pi*t/4)
		to := Point{w/2 + 140*math.Sin(2*math.Pi*t/3), h/2 + 20*math.Sin(2*math.Pi*t/2)}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(img, img.Rect, image.NewUniform(photo.At(5, 5)), image.Point{}, draw.Src)
		place(img, photo, centre, to, scale, 0)
		frames = append(frames, img)
		truth = append(truth, centred(to, face.W*scale, face.H*scale))
	}
	jpgs := encodeAll(t, frames)
	out, st := play(t, model, jpgs, fps)
	if dir := os.Getenv("PE52_EVIDENCE_DIR"); dir != "" { // frames for review, with everything drawn on
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for k, p := range out {
			if k%12 != 0 {
				continue
			}
			picture, err := Annotate(jpgs[p.frame], p.faces, Layers{Boxes: true, Landmarks: true, Tracks: true, Skin: true, Protected: true}, 640)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("moving-portrait-%04d.jpg", p.frame+1)), picture, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	var errs []float64
	tracked, masked := 0, 0
	for _, p := range out {
		if p.faces == nil || len(p.faces.List) == 0 {
			continue
		}
		f, gt := p.faces.List[0], truth[p.frame]
		if f.State == TrackTracked {
			tracked++
			c := f.Box.Center()
			errs = append(errs, math.Hypot(c.X*w-gt.Center().X, c.Y*h-gt.Center().Y)/gt.W)
		}
		if f.Skin != nil {
			masked++
			c := f.Skin.Place.Center()
			if d := math.Hypot(c.X*w-gt.Center().X, c.Y*h-gt.Center().Y) / gt.W; d > 0.35 {
				t.Errorf("frame %d: the skin region is %.0f%% of a face width off", p.frame, 100*d)
			}
		}
		if len(p.faces.List) > 1 {
			t.Errorf("frame %d: %d faces in a picture of one", p.frame, len(p.faces.List))
		}
	}
	slices.Sort(errs)
	if len(errs) == 0 {
		t.Fatalf("never tracked: %+v", st)
	}
	p50, p95 := errs[len(errs)/2], errs[len(errs)*95/100]
	t.Logf("%d frames shown of %d: tracked %d, skin region %d; centre error p50 %.1f%% p95 %.1f%% of the face; search p95 %.0f ms, skin p95 %.0f ms, following p95 %.1f ms, %.1f / %.1f per second",
		len(out), n, tracked, masked, 100*p50, 100*p95, st.DetectP95, st.SegmentP95, st.FollowP95, st.DetectHz, st.SegmentHz)
	if tracked < len(out)*8/10 || masked < len(out)/3 || p50 > 0.12 || p95 > 0.25 {
		t.Errorf("tracked %d and masked %d of %d, error p50 %.3f p95 %.3f", tracked, masked, len(out), p50, p95)
	}
}
