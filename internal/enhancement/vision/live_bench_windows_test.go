//go:build windows && amd64 && embedvision

package vision

import (
	"context"
	"encoding/json"
	"image"
	_ "image/jpeg"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	xdraw "golang.org/x/image/draw"
)

// What the pinned models cost and find in the way the live preview uses them:
// one pass over a reduced frame. Set LIVE_BENCH=1 and PE3_EVAL_DIR.
func TestLiveModelCost(t *testing.T) {
	dir := os.Getenv("PE3_EVAL_DIR")
	if os.Getenv("LIVE_BENCH") == "" || dir == "" {
		t.Skip("set LIVE_BENCH=1 and PE3_EVAL_DIR")
	}
	raw, err := os.ReadFile("testdata/eval-manifest.json")
	if err != nil {
		raw, err = os.ReadFile(filepath.Join(dir, "eval-manifest.json"))
	}
	if err != nil {
		t.Fatal(err)
	}
	var manifest evalManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	reduced := func(src image.Image, long int) *image.NRGBA {
		b := src.Bounds()
		s := float64(long) / float64(max(b.Dx(), b.Dy()))
		dst := image.NewNRGBA(image.Rect(0, 0, int(float64(b.Dx())*s+0.5), int(float64(b.Dy())*s+0.5)))
		xdraw.ApproxBiLinear.Scale(dst, dst.Rect, src, b, xdraw.Src, nil)
		return dst
	}
	ctx := context.Background()
	m, err := NewBundledLiveModel(2)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	type photo struct {
		img  image.Image
		item evalImage
	}
	var photos []photo
	for _, item := range manifest.Images {
		f, err := os.Open(filepath.Join(dir, item.File))
		if err != nil {
			continue
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		photos = append(photos, photo{img, item})
	}
	t.Logf("%d photographs", len(photos))

	for _, long := range []int{320, 480, 640, 1280} {
		var single, tiled, expected, falseSingle, falseTiled int
		var passes []time.Duration
		for _, p := range photos {
			img := reduced(p.img, long)
			var truth []image.Rectangle
			for _, f := range p.item.Faces {
				w, h := float64(img.Rect.Dx()), float64(img.Rect.Dy())
				truth = append(truth, image.Rect(int(f[0]*w), int(f[1]*h), int(f[2]*w), int(f[3]*h)))
			}
			expected += len(truth)
			boxes := func(faces []Face) (out []image.Rectangle) {
				for _, f := range faces {
					out = append(out, f.Bounds)
				}
				return out
			}
			start := time.Now()
			full, err := m.Faces(ctx, img, img.Rect)
			passes = append(passes, time.Since(start))
			if err != nil {
				t.Fatal(err)
			}
			// the discovery tiles the live scheduler rotates through
			all := full
			for _, r := range tileGrid(img.Rect, min(img.Rect.Dx(), img.Rect.Dy())*6/10) {
				found, err := m.Faces(ctx, img, r)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range found {
					if f.Confidence >= tileClusterMinConfidence && !slices.ContainsFunc(all, func(o Face) bool { return sameFace(o.Bounds, f.Bounds) }) {
						all = append(all, f)
					}
				}
			}
			tp, _ := matchFaces(truth, boxes(full))
			single, falseSingle = single+tp, falseSingle+len(full)-tp
			tp, _ = matchFaces(truth, boxes(all))
			tiled, falseTiled = tiled+tp, falseTiled+len(all)-tp
		}
		slices.Sort(passes)
		t.Logf("long side %4d: one pass finds %d/%d (%d false), with 60%% tiles %d/%d (%d false); full pass p50 %v max %v",
			long, single, expected, falseSingle, tiled, expected, falseTiled, passes[len(passes)/2], passes[len(passes)-1])
	}

	// XNNPACK against the plain kernels on the same inputs
	files, err := bundledFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, threads := range []int{1, 2, 4} {
		plain, err := NewSegmenter(files, threads)
		if err != nil {
			t.Fatal(err)
		}
		fast, err := NewAcceleratedSegmenter(files, threads)
		if err != nil {
			t.Fatal(err)
		}
		var plainTimes, fastTimes []time.Duration
		var worst, sum float64
		var n int
		for _, p := range photos {
			img := reduced(p.img, 640)
			faces, err := m.Faces(ctx, img, img.Rect)
			if err != nil || len(faces) == 0 {
				continue
			}
			input := segmenterNRGBA(img, faceCrop(faces[0].Bounds, img.Rect))
			run := func(s *Segmenter, times *[]time.Duration) []float32 {
				var out []float32
				for i := 0; i < 4; i++ {
					start := time.Now()
					if out, err = s.Run(ctx, input); err != nil {
						t.Fatal(err)
					}
					if i > 0 {
						*times = append(*times, time.Since(start))
					}
				}
				c, err := FaceSkinConfidence(out)
				if err != nil {
					t.Fatal(err)
				}
				return c
			}
			a, b := run(plain, &plainTimes), run(fast, &fastTimes)
			for i := range a {
				d := math.Abs(float64(a[i] - b[i]))
				worst, sum, n = max(worst, d), sum+d, n+1
			}
		}
		slices.Sort(plainTimes)
		slices.Sort(fastTimes)
		t.Logf("threads %d invoke: plain p50 %v, XNNPACK p50 %v p95 %v; skin confidence difference max %.4f mean %.6f",
			threads, plainTimes[len(plainTimes)/2], fastTimes[len(fastTimes)/2], fastTimes[len(fastTimes)*95/100], worst, sum/float64(n))
		plain.Close()
		fast.Close()
	}

	// segmentation of one face, by interpreter threads
	for _, p := range photos {
		img := reduced(p.img, 640)
		faces, err := m.Faces(ctx, img, img.Rect)
		if err != nil || len(faces) == 0 {
			continue
		}
		for _, threads := range []int{1, 2, 4} {
			sm, err := NewBundledLiveModel(threads)
			if err != nil {
				t.Fatal(err)
			}
			var det, seg []time.Duration
			var support float64
			for i := 0; i < 22; i++ {
				start := time.Now()
				if _, err := sm.Faces(ctx, img, img.Rect); err != nil {
					t.Fatal(err)
				}
				mid := time.Now()
				region, err := sm.Skin(ctx, img, faces[0])
				if err != nil {
					t.Fatal(err)
				}
				support = region.Support
				if i >= 2 {
					det, seg = append(det, mid.Sub(start)), append(seg, time.Since(mid))
				}
			}
			sm.Close()
			slices.Sort(det)
			slices.Sort(seg)
			t.Logf("threads %d: detection pass p50 %v p95 %v; skin of one face (%v px box, support %.2f) p50 %v p95 %v",
				threads, det[10], det[18], faces[0].Bounds.Size(), support, seg[10], seg[18])
		}
		break
	}
}
