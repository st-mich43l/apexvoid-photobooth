//go:build windows && amd64 && embedvision

package vision

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

// TestPerformanceProfile times the whole enhancement path on the evaluation
// photographs, split the way production splits it:
//
//	cold start    loading the bundled runtime and both models
//	analysis      detector + segmenter + feature protection on the canonical
//	              image, once per photo (cached by content afterwards)
//	preview       beauty processing at a preview width with the analysis warm
//	              (what a slider drag costs)
//	print         beauty processing at the photo's full resolution
//
// It records p50/p95, peak heap and CPU time. It asserts nothing about speed:
// the machine it runs on is not the deployment mini-PC.
func TestPerformanceProfile(t *testing.T) {
	root, out := os.Getenv("PE3_EVAL_DIR"), os.Getenv("PE3_EVAL_OUT")
	if root == "" || out == "" {
		t.Skip("PE3_EVAL_DIR and PE3_EVAL_OUT are not set")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "eval-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man evalManifest
	if err := json.Unmarshal(raw, &man); err != nil {
		t.Fatal(err)
	}

	var peak atomic.Uint64
	stop := make(chan struct{})
	go func() {
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(15 * time.Millisecond):
				runtime.ReadMemStats(&m)
				if m.HeapInuse > peak.Load() {
					peak.Store(m.HeapInuse)
				}
			}
		}
	}()
	defer close(stop)

	cpu0 := processCPU()
	wall0 := time.Now()
	t0 := time.Now()
	analyzer, err := NewBundledAnalyzer(2)
	if err != nil {
		t.Fatal(err)
	}
	defer analyzer.Close()
	coldStart := time.Since(t0)

	engine := enhancement.New(enhancement.Options{Workers: 2, MaxConcurrent: 2})
	profile, _ := enhancement.BeautyProfile("natural")
	cfg := enhancement.Config{Beauty: profile}

	type sample struct{ analysis, p480, p960, p1280, print, slider float64 }
	var samples []sample
	var firstAnalysis time.Duration
	for i, im := range man.Images {
		f, err := os.Open(filepath.Join(root, im.File))
		if err != nil {
			t.Fatal(err)
		}
		full, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		canon := evalCanonical(full)
		a0 := time.Now()
		analysis, err := analyzer.Analyze(context.Background(), canon)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			firstAnalysis = time.Since(a0)
		}
		s := sample{analysis: ms(time.Since(a0))}
		if analysis.SkinMask == nil {
			continue
		}
		render := func(width int) float64 {
			b := full.Bounds()
			if width <= 0 || width > b.Dx() {
				width = b.Dx()
			}
			h := max(1, b.Dy()*width/b.Dx())
			src := image.NewNRGBA(image.Rect(0, 0, width, h))
			xdraw.CatmullRom.Scale(src, src.Bounds(), full, b, xdraw.Src, nil)
			mask := image.NewGray(src.Bounds())
			xdraw.BiLinear.Scale(mask, mask.Bounds(), analysis.SkinMask, analysis.SkinMask.Bounds(), xdraw.Src, nil)
			regions := make([]image.Rectangle, 0, len(analysis.Faces))
			sx, sy := float64(width)/float64(canon.Bounds().Dx()), float64(h)/float64(canon.Bounds().Dy())
			for _, fc := range analysis.Faces {
				regions = append(regions, image.Rect(int(float64(fc.Bounds.Min.X)*sx), int(float64(fc.Bounds.Min.Y)*sy), int(float64(fc.Bounds.Max.X)*sx), int(float64(fc.Bounds.Max.Y)*sy)))
			}
			p0 := time.Now()
			if _, err := engine.ProcessWithSkinRegions(context.Background(), src, cfg, mask, regions); err != nil {
				t.Fatal(err)
			}
			return ms(time.Since(p0))
		}
		s.p480, s.p960, s.p1280, s.print = render(480), render(960), render(1280), render(0)
		s.slider = s.p960
		samples = append(samples, s)
		fmt.Printf("%-44s %dx%d analysis=%.0fms preview480=%.0fms 960=%.0fms 1280=%.0fms print=%.0fms\n", im.File, full.Bounds().Dx(), full.Bounds().Dy(), s.analysis, s.p480, s.p960, s.p1280, s.print)
	}

	// Repeat the whole set to show session-to-session stability and memory growth.
	var ms0, ms1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms0)
	for round := 0; round < 3; round++ {
		for _, im := range man.Images {
			f, _ := os.Open(filepath.Join(root, im.File))
			full, _, err := image.Decode(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := analyzer.Analyze(context.Background(), evalCanonical(full)); err != nil {
				t.Fatal(err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&ms1)

	col := func(f func(sample) float64) []float64 {
		v := make([]float64, len(samples))
		for i, s := range samples {
			v[i] = f(s)
		}
		sort.Float64s(v)
		return v
	}
	pct := func(v []float64, p float64) float64 { return v[min(len(v)-1, int(p*float64(len(v))))] }
	line := func(name string, v []float64) {
		fmt.Printf("%-26s n=%d p50=%.0fms p95=%.0fms max=%.0fms\n", name, len(v), pct(v, 0.5), pct(v, 0.95), v[len(v)-1])
	}
	fmt.Printf("RUNTIME %s GOMAXPROCS=%d\n", runtime.GOARCH, runtime.GOMAXPROCS(0))
	fmt.Printf("cold start (runtime+models)  %.0f ms; first analysis %.0f ms\n", ms(coldStart), ms(firstAnalysis))
	line("analysis (canonical 1280)", col(func(s sample) float64 { return s.analysis }))
	line("preview 480 (slider)", col(func(s sample) float64 { return s.p480 }))
	line("preview 960 (slider)", col(func(s sample) float64 { return s.p960 }))
	line("preview 1280", col(func(s sample) float64 { return s.p1280 }))
	line("print full resolution", col(func(s sample) float64 { return s.print }))
	wall := time.Since(wall0)
	cpu := processCPU() - cpu0
	fmt.Printf("peak heap in use %.0f MiB; CPU %.1f s over %.1f s wall (%.2f cores average)\n", float64(peak.Load())/(1<<20), cpu.Seconds(), wall.Seconds(), cpu.Seconds()/wall.Seconds())
	fmt.Printf("heap after 3 repeated rounds of %d analyses: %.1f -> %.1f MiB\n", len(man.Images), float64(ms0.HeapInuse)/(1<<20), float64(ms1.HeapInuse)/(1<<20))
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func processCPU() time.Duration {
	var creation, exit, kernel, user syscall.Filetime
	h, _ := syscall.GetCurrentProcess()
	if err := syscall.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return 0
	}
	ft := func(f syscall.Filetime) time.Duration {
		return time.Duration(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) * 100
	}
	return ft(kernel) + ft(user)
}
