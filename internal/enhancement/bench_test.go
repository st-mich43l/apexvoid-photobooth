package enhancement

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
)

// heavy exercises every stage, including a 33³ LUT and grain (worst case for a preset).
func heavy() Config {
	t := lut.Generate("bench", 33, func(r, g, b float64) (float64, float64, float64) { return r*0.95 + 0.03, g, b*0.9 + 0.05 })
	t.SHA256 = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	return Config{Intensity: 0.8, Seed: 1, LUT: &LUTRef{SHA256: t.SHA256, Amount: 0.6}, LUTTable: t, Adjustments: Adjustments{
		Exposure: 0.2, Temperature: 0.1, Contrast: 0.2, Highlights: -0.3, Shadows: 0.2, Fade: 0.1, Vibrance: 0.2, Saturation: -0.1,
		Split:  SplitTone{ShadowHue: 250, ShadowAmount: 0.4, HighlightHue: 35, HighlightAmount: 0.3},
		Curves: Curves{Master: []Point{{0, 0.03}, {0.5, 0.52}, {1, 0.97}}}, Grain: Grain{Amount: 0.3},
	}}
}

var benchSizes = []struct {
	name string
	w, h int
}{{"thumbnail_640x480", 640, 480}, {"preview_1920x1080", 1920, 1080}, {"photo_4000x3000", 4000, 3000}, {"canon_r100_6000x4000", 6000, 4000}}

// BenchmarkProcess grades a decoded JPEG (YCbCr, as the library delivers it).
// Workers default to min(CPUs, 4), the setting the application uses.
func BenchmarkProcess(b *testing.B) {
	for _, s := range benchSizes {
		var buf bytes.Buffer
		_ = jpeg.Encode(&buf, sample.Scene(s.w, s.h), &jpeg.Options{Quality: 90})
		src, _ := jpeg.Decode(bytes.NewReader(buf.Bytes()))
		for _, workers := range []int{1, 4} {
			b.Run(fmt.Sprintf("%s/workers=%d", s.name, workers), func(b *testing.B) {
				e := New(Options{Workers: workers})
				c := heavy()
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := e.Process(context.Background(), src, c); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(s.w*s.h)/1e6, "MP")
			})
		}
	}
}

// BenchmarkBypass is Original mode: no pixel work at all.
func BenchmarkBypass(b *testing.B) {
	src := image.NewNRGBA(image.Rect(0, 0, 6000, 4000))
	e := New(Options{})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out, _ := e.Process(context.Background(), src, Config{Intensity: 0}); out != image.Image(src) {
			b.Fatal("bypass must return the input")
		}
	}
}
