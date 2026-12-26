package live

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
)

func scene(w, h int) image.Image { return sample.Scene(w, h) }

func encode(t testing.TB, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func decode(t testing.TB, b []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// builtins are the product's styles as a session would freeze them.
func builtins(t testing.TB) map[string]enhancement.Config {
	t.Helper()
	reg, _, err := presets.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]enhancement.Config{}
	for _, p := range reg.List() {
		snap := reg.Snapshot(true, p.ID, 1)
		cfg := snap.Config(1, nil)
		if snap.LUT != nil {
			if cfg.LUTTable, err = reg.Table(snap.LUT.SHA256); err != nil {
				t.Fatal(err)
			}
		}
		out[p.ID] = cfg
	}
	return out
}

func customLUT() enhancement.Config {
	tb := lut.Generate("test", 17, func(r, g, b float64) (float64, float64, float64) { return b, r*0.8 + 0.1, g })
	tb.SHA256 = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	return enhancement.Config{Intensity: 0.9, LUT: &enhancement.LUTRef{SHA256: tb.SHA256, Amount: 1}, LUTTable: tb}
}

func rgbDiff(a, b image.Image) (mean float64, p99, worst int) {
	var all []int
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p, q := color.NRGBAModel.Convert(a.At(x, y)).(color.NRGBA), color.NRGBAModel.Convert(b.At(x, y)).(color.NRGBA)
			for _, d := range []int{int(p.R) - int(q.R), int(p.G) - int(q.G), int(p.B) - int(q.B)} {
				all = append(all, max(d, -d))
			}
		}
	}
	slices.Sort(all)
	sum := 0
	for _, d := range all {
		sum += d
	}
	return float64(sum) / float64(len(all)), all[len(all)*99/100], all[len(all)-1]
}

// The table must be the still-photo colour transform, not a look of its own.
func TestTableMatchesTheStillPipeline(t *testing.T) {
	cases := builtins(t)
	cases["custom-lut"] = customLUT()
	rng := rand.New(rand.NewPCG(1, 2))
	for id, cfg := range cases {
		tr, err := enhancement.NewColorTransform(cfg)
		if err != nil {
			t.Fatal(id, err)
		}
		if tr == nil {
			if id != "original" {
				t.Errorf("%s changes nothing", id)
			}
			continue
		}
		c, err := bake(cfg)
		if err != nil {
			t.Fatal(id, err)
		}
		var diffs []int
		for i := 0; i < 40000; i++ {
			r, g, b := uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(rng.IntN(256))
			er, eg, eb := tr.RGB(r, g, b)
			// compare in Y, Cb, Cr: what is stored and encoded
			er, eg, eb = er*255, eg*255, eb*255
			want := [3]float64{0.299*er + 0.587*eg + 0.114*eb, -0.168736*er - 0.331264*eg + 0.5*eb + 128, 0.5*er - 0.418688*eg - 0.081312*eb + 128}
			y, cb, cr := c.at(r, g, b)
			for k, v := range []int32{y, cb, cr} {
				d := float64(v)/(1<<cubeFrac) - min(max(want[k], 0), 255)
				diffs = append(diffs, int(max(d, -d)*100))
			}
		}
		slices.Sort(diffs)
		sum := 0
		for _, d := range diffs {
			sum += d
		}
		mean, p999, worst := float64(sum)/float64(len(diffs))/100, float64(diffs[len(diffs)*999/1000])/100, float64(diffs[len(diffs)-1])/100
		t.Logf("table  %-20s mean %.2f  p99.9 %.2f  max %.2f levels", id, mean, p999, worst)
		if mean > 0.5 || p999 > 4 {
			t.Errorf("%s: the table differs from the pipeline (mean %.2f, p99.9 %.2f)", id, mean, p999)
		}
	}
}

// A whole preview frame against the same frame processed as a photograph. The
// yardstick is what JPEG compression alone does to that photograph: the preview
// may not be noticeably further from it than a saved copy of it is.
func TestPreviewFrameLooksLikeThePhotograph(t *testing.T) {
	src := encode(t, scene(640, 480))
	engine := enhancement.New(enhancement.Options{})
	r := newRenderer()
	cases := builtins(t)
	cases["custom-lut"] = customLUT()
	for id, cfg := range cases {
		if cfg.IsIdentity() {
			continue
		}
		cfg.Adjustments.Grain = enhancement.Grain{} // the preview has no grain
		still, err := engine.Process(context.Background(), decode(t, src), cfg)
		if err != nil {
			t.Fatal(id, err)
		}
		var saved bytes.Buffer
		_ = jpeg.Encode(&saved, still, &jpeg.Options{Quality: r.quality})
		c, err := bake(cfg)
		if err != nil {
			t.Fatal(id, err)
		}
		out, _, err := r.gradeFrame(src, c, 1080)
		if err != nil {
			t.Fatal(id, err)
		}
		jm, j99, _ := rgbDiff(still, decode(t, saved.Bytes()))
		mean, p99, worst := rgbDiff(still, decode(t, out))
		t.Logf("frame  %-20s preview: mean %.2f p99 %d max %d | saved copy of the photograph: mean %.2f p99 %d", id, mean, p99, worst, jm, j99)
		if mean > jm+0.5 || p99 > j99+2 {
			t.Errorf("%s: preview differs from the photograph (mean %.2f, p99 %d; JPEG alone %.2f, %d)", id, mean, p99, jm, j99)
		}
	}
}

func TestMonochromeStaysNeutral(t *testing.T) {
	c, err := bake(builtins(t)["noir-glam"])
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := newRenderer().gradeFrame(encode(t, scene(320, 240)), c, 1080)
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, out).(*image.YCbCr)
	for i := range img.Cb {
		// noir carries a faint tint of its own; no colour of the scene may remain
		if d, e := int(img.Cb[i])-128, int(img.Cr[i])-128; max(d, -d) > 6 || max(e, -e) > 6 {
			t.Fatalf("colour left in a monochrome look: Cb %d Cr %d", img.Cb[i], img.Cr[i])
		}
	}
}

func TestRenderingIsRepeatableAndLeavesTheCameraBytesAlone(t *testing.T) {
	src := encode(t, scene(800, 600))
	keep := bytes.Clone(src)
	c, err := bake(builtins(t)["retro-90s"]) // a style with grain
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := newRenderer().gradeFrame(src, c, 480)
	if err != nil {
		t.Fatal(err)
	}
	r := newRenderer()
	_, _, _ = r.gradeFrame(encode(t, scene(320, 200)), c, 480) // used buffers must not matter
	b, _, err := r.gradeFrame(src, c, 480)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("the same frame gave different pictures: the preview would shimmer")
	}
	if !bytes.Equal(src, keep) {
		t.Fatal("the camera frame was modified")
	}
}

func TestSizesKeepTheAspectAndNeverGrow(t *testing.T) {
	c, _ := bake(warm(1).Config)
	r := newRenderer()
	for _, s := range []struct{ w, h, max, ow, oh int }{
		{1920, 1080, 1080, 1920, 1080}, {1920, 1080, 720, 1280, 720}, {1920, 1080, 480, 853, 480},
		{1080, 1920, 720, 720, 1280}, {640, 427, 720, 640, 427}, {641, 479, 480, 641, 479}, {333, 1001, 111, 111, 334},
	} {
		out, _, err := r.gradeFrame(encode(t, scene(s.w, s.h)), c, s.max)
		if err != nil {
			t.Fatal(err)
		}
		if b := decode(t, out).Bounds(); b.Dx() != s.ow || b.Dy() != s.oh {
			t.Errorf("%dx%d at %d: got %dx%d want %dx%d", s.w, s.h, s.max, b.Dx(), b.Dy(), s.ow, s.oh)
		}
	}
}

func TestScalingAveragesAndKeepsBrightness(t *testing.T) {
	var s scaler
	flat := plane{bytes.Repeat([]byte{201}, 97*61), 97, 97, 61}
	var buf []byte
	for _, size := range [][2]int{{64, 40}, {33, 20}, {1, 1}, {97, 61}} {
		out := s.resize(flat, size[0], size[1], &buf)
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				if v := out.pix[y*out.stride+x]; v != 201 {
					t.Fatalf("%v: %d at %d,%d", size, v, x, y)
				}
			}
		}
	}
	half := s.resize(plane{[]byte{0, 100, 200, 100}, 4, 4, 1}, 2, 1, &buf)
	if half.pix[0] != 50 || half.pix[1] != 150 {
		t.Fatalf("not an average: %v", half.pix[:2])
	}
}

// Webcams and FFmpeg commonly send 4:2:2; the Go encoder only writes 4:2:0.
func TestOtherChromaLayouts(t *testing.T) {
	c, _ := bake(warm(1).Config)
	engine := enhancement.New(enhancement.Options{})
	for name, fixture := range map[string]string{"4:2:2": jpeg422, "4:4:4": jpeg444} {
		src, err := base64.StdEncoding.DecodeString(fixture)
		if err != nil {
			t.Fatal(err)
		}
		still, err := engine.Process(context.Background(), decode(t, src), warm(1).Config)
		if err != nil {
			t.Fatal(err)
		}
		out, _, err := newRenderer().gradeFrame(src, c, 1080)
		if err != nil {
			t.Fatal(name, err)
		}
		got := decode(t, out)
		if got.Bounds() != still.Bounds() {
			t.Fatal(name, got.Bounds())
		}
		// the fixture has a hard colour edge every 4:2:0 block can straddle
		if mean, _, _ := rgbDiff(still, got); mean > 5 {
			t.Errorf("%s: mean difference %.2f", name, mean)
		}
	}
	gray := image.NewGray(image.Rect(0, 0, 40, 30))
	for i := range gray.Pix {
		gray.Pix[i] = 90
	}
	out, _, err := newRenderer().gradeFrame(encode(t, gray), c, 1080)
	if err != nil {
		t.Fatal(err)
	}
	if r, _, b, _ := decode(t, out).At(10, 10).RGBA(); r <= b {
		t.Error("a warm look must warm a grey camera")
	}
}

func TestBadFramesAreRefused(t *testing.T) {
	c, _ := bake(warm(1).Config)
	r := newRenderer()
	good := encode(t, scene(64, 48))
	for name, b := range map[string][]byte{"empty": nil, "not a picture": []byte("hello"), "truncated": good[:len(good)/2]} {
		if _, _, err := r.gradeFrame(b, c, 720); err == nil {
			t.Error(name, "accepted")
		}
	}
	if _, _, err := r.gradeFrame(encode(t, image.NewGray(image.Rect(0, 0, maxSide+1, 8))), c, 720); !errors.Is(err, errTooLarge) {
		t.Error("an oversized frame was accepted:", err)
	}
	if _, _, err := r.gradeFrame(good, c, 720); err != nil {
		t.Fatal("the renderer must survive bad frames:", err)
	}
}

// A camera that marks a frame as rotated must stay rotated after processing.
func TestOrientationMarkIsKept(t *testing.T) {
	// APP1 Exif with a single Orientation=6 entry
	tiff := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	body := append([]byte("Exif\x00\x00"), tiff...)
	app1 := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(body)+2))
	app1 = append(app1, body...)
	plain := encode(t, scene(120, 80))
	src := append(append(append([]byte{}, plain[:2]...), app1...), plain[2:]...)
	c, _ := bake(warm(1).Config)
	out, _, err := newRenderer().gradeFrame(src, c, 720)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(exifSegment(out), app1) {
		t.Fatal("orientation was dropped")
	}
	if exifSegment(plain) != nil {
		t.Fatal("invented a mark")
	}
	decode(t, out)
}

func BenchmarkFrame(b *testing.B) {
	cfg := builtins(b)["apexvoid-signature"]
	c, err := bake(cfg)
	if err != nil {
		b.Fatal(err)
	}
	for _, s := range []struct {
		name       string
		w, h, ceil int
	}{{"480p", 640, 480, 480}, {"720p", 1280, 720, 720}, {"1080p", 1920, 1080, 1080}, {"1080p_at_720", 1920, 1080, 720}, {"1080p_at_480", 1920, 1080, 480}} {
		src := encode(b, scene(s.w, s.h))
		b.Run(s.name, func(b *testing.B) {
			r := newRenderer()
			var sum timings
			b.ReportAllocs()
			for b.Loop() {
				_, tm, err := r.gradeFrame(src, c, s.ceil)
				if err != nil {
					b.Fatal(err)
				}
				sum.decode += tm.decode
				sum.scale += tm.scale
				sum.grade += tm.grade
				sum.encode += tm.encode
			}
			n := float64(b.N) * 1000
			b.ReportMetric(float64(sum.decode.Microseconds())/n, "decode_ms")
			b.ReportMetric(float64(sum.scale.Microseconds())/n, "scale_ms")
			b.ReportMetric(float64(sum.grade.Microseconds())/n, "grade_ms")
			b.ReportMetric(float64(sum.encode.Microseconds())/n, "encode_ms")
		})
	}
}

func BenchmarkBake(b *testing.B) {
	cfg := builtins(b)["apexvoid-signature"]
	for b.Loop() {
		if _, err := bake(cfg); err != nil {
			b.Fatal(err)
		}
	}
}

// gradeFrame renders a frame with the colour look only, the PE-5.1 pass.
func (r *renderer) gradeFrame(src []byte, c *cube, maxShort int) ([]byte, timings, error) {
	return r.render(renderJob{src: src, cube: c, maxShort: maxShort})
}
