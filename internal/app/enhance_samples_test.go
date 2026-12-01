package app

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	xdraw "golang.org/x/image/draw"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/templates"
)

// go test ./internal/app -run TestWriteFrameSamples -pe1samples ../../docs/img/pe1
var pe1Samples = flag.String("pe1samples", "", "write composed-frame comparison samples to this folder")

// TestWriteFrameSamples composes a decorated 2×6 strip and a 4×6 sheet from the
// same synthetic photos with Original and three styles, through the real
// production path (render source + engine + templates.Render).
func TestWriteFrameSamples(t *testing.T) {
	if *pe1Samples == "" {
		t.Skip("set -pe1samples DIR")
	}
	s, _, _ := newTestApp(t)
	scene := sample.Scene(3000, 2000)
	styles := []string{"original", "seoul-soft", "golden-film", "noir-glam"}
	for _, frame := range []string{"rose-pink.strip3", "plain.sheet4"} {
		tpl := s.tpl.Get(frame)
		if tpl == nil {
			t.Fatalf("no frame %s", frame)
		}
		var tiles []image.Image
		for _, id := range styles {
			cfg, err := s.presets.Config(s.presets.Snapshot(true, id, -1), enhancement.Seed("sample"))
			if err != nil {
				t.Fatal(err)
			}
			p, _ := s.presets.Get(id)
			cfg.Intensity = p.DefaultIntensity
			graded, err := s.enh.Process(context.Background(), renderSource(*tpl, scene), cfg)
			if err != nil {
				t.Fatal(err)
			}
			photos := make([]image.Image, tpl.Photos())
			for i := range photos {
				photos[i] = graded
			}
			data, _, _, err := templates.Render(*tpl, photos, s.tpl.Assets(tpl.ID), templates.RenderContext{})
			if err != nil {
				t.Fatal(err)
			}
			img, err := media.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			tiles = append(tiles, img)
		}
		// side by side at a common height
		h := 900
		var row []image.Image
		w := 0
		for _, im := range tiles {
			b := im.Bounds()
			nw := b.Dx() * h / b.Dy()
			dst := image.NewNRGBA(image.Rect(0, 0, nw, h))
			xdraw.CatmullRom.Scale(dst, dst.Bounds(), im, b, xdraw.Src, nil)
			row = append(row, dst)
			w += nw + 16
		}
		sheet := image.NewNRGBA(image.Rect(0, 0, w+16, h+32))
		draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.NRGBA{24, 18, 38, 255}), image.Point{}, draw.Src)
		x := 16
		for _, im := range row {
			draw.Draw(sheet, image.Rect(x, 16, x+im.Bounds().Dx(), 16+h), im, image.Point{}, draw.Src)
			x += im.Bounds().Dx() + 16
		}
		var buf bytes.Buffer
		_ = jpeg.Encode(&buf, sheet, &jpeg.Options{Quality: 86})
		_ = os.MkdirAll(*pe1Samples, 0o755)
		name := fmt.Sprintf("pe1-frame-%s.jpg", tpl.ID)
		if err := os.WriteFile(filepath.Join(*pe1Samples, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s (left to right: %v)", name, styles)
	}
}

// BenchmarkFinalizeComposition measures what finalize does for one 4×6 sheet
// with four 6000×4000 (Canon R100 class) JPEGs, enhancement off versus on:
// decode each photo (one at a time, as finalize does), optionally reduce it to
// its window resolution and grade it, then compose and encode the frame. The
// difference between "off" and a style is the latency enhancement adds.
func BenchmarkFinalizeComposition(b *testing.B) {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, sample.Scene(6000, 4000), &jpeg.Options{Quality: 92})
	data := buf.Bytes()
	s, _, _ := newTestApp(b)
	for _, dpi := range []int{300, 600} {
		tpl := s.tpl.Get("plain.sheet4").Clone()
		tpl.DPI = dpi
		for _, style := range []string{"off", "studio-clean", "golden-film"} {
			var cfg enhancement.Config
			if style != "off" {
				var err error
				if cfg, err = s.presets.Config(s.presets.Snapshot(true, style, 0.8), 1); err != nil {
					b.Fatal(err)
				}
			}
			b.Run(fmt.Sprintf("4x6@%ddpi/%s", dpi, style), func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					photos := make([]image.Image, 4)
					for p := range photos {
						img, err := media.Decode(data)
						if err != nil {
							b.Fatal(err)
						}
						if style != "off" {
							if img, err = s.enh.Process(context.Background(), renderSource(tpl, img), cfg); err != nil {
								b.Fatal(err)
							}
						}
						photos[p] = img
					}
					if _, _, _, err := templates.Render(tpl, photos, s.tpl.Assets(tpl.ID), templates.RenderContext{}); err != nil {
						b.Fatal(err)
					}
				}
				if mb := peakRSSMB(); mb > 0 {
					b.ReportMetric(mb, "peakRSS_MB") // process high-water mark: run one case per process to compare
				}
			})
		}
	}
}

// BenchmarkEnhancementPreview: a 640 px before/after preview, rendered (cold, cache
// purged every iteration) and served from the derivative cache (cached).
func BenchmarkEnhancementPreview(b *testing.B) {
	s, _, _ := newTestApp(b)
	ctx := context.Background()
	b.Run("cold/640px", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			s.enhCache.Purge()
			if _, err := s.enhancementPreview(ctx, "sample", "apexvoid-signature", 0.8, 640); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("cached/640px", func(b *testing.B) {
		_, _ = s.enhancementPreview(ctx, "sample", "apexvoid-signature", 0.8, 640)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := s.enhancementPreview(ctx, "sample", "apexvoid-signature", 0.8, 640); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// peakRSSMB is the process's peak resident memory on Linux (0 elsewhere).
func peakRSSMB() float64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmHWM:") {
			var kb float64
			if _, err := fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(line, "VmHWM:")), "%f", &kb); err == nil {
				return kb / 1024
			}
		}
	}
	return 0
}
