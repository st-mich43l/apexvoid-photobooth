package presets

import (
	"context"
	"flag"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	e "github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
)

// go test ./internal/enhancement/presets -run TestContactSheets -contact ../../../docs/img/pe1
var contactDir = flag.String("contact", "", "write the preset comparison contact sheets to this folder")

var names = map[string]string{
	"original": "Original", "seoul-soft": "Seoul Soft", "studio-clean": "Studio Clean", "rose-bloom": "Rose Bloom",
	"golden-film": "Golden Film", "tokyo-cool": "Tokyo Cool", "retro-90s": "Retro 90s", "noir-glam": "Noir Glam",
	"apexvoid-signature": "ApexVoid Signature",
}

func TestContactSheets(t *testing.T) {
	if *contactDir == "" {
		t.Skip("set -contact DIR to write the comparison sheets")
	}
	r := registry(t)
	list := r.List()
	// 1. every style on the same source, at its default intensity
	const tw, th, pad, label = 600, 400, 12, 26
	src := sample.Scene(tw, th)
	sheet := image.NewNRGBA(image.Rect(0, 0, 3*tw+4*pad, 3*(th+label)+4*pad))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.NRGBA{24, 18, 38, 255}), image.Point{}, draw.Src)
	for i, p := range list {
		x, y := pad+(i%3)*(tw+pad), pad+(i/3)*(th+label+pad)
		draw.Draw(sheet, image.Rect(x, y, x+tw, y+th), render(t, r, p.ID, -1, src), image.Point{}, draw.Src)
		text(sheet, x, y+th+18, names[p.ID]+intensityLabel(p))
	}
	write(t, "pe1-contact-sheet.jpg", sheet)

	// 2. lighting matrix: the same scene under, over, warm and cool (rows) through every style (columns)
	variants := []struct {
		name string
		a    e.Adjustments
	}{{"as shot", e.Adjustments{}}, {"under -1 EV", e.Adjustments{Exposure: -1}}, {"over +1 EV", e.Adjustments{Exposure: 1}},
		{"warm light", e.Adjustments{Temperature: 0.6}}, {"cool light", e.Adjustments{Temperature: -0.6}}, {"hard light", e.Adjustments{Contrast: 0.6}}}
	const mw, mh, ml = 240, 160, 170
	matrix := image.NewNRGBA(image.Rect(0, 0, ml+len(list)*(mw+6), label+len(variants)*(mh+6)))
	draw.Draw(matrix, matrix.Bounds(), image.NewUniform(color.NRGBA{24, 18, 38, 255}), image.Point{}, draw.Src)
	base := sample.Scene(mw, mh)
	eng := e.New(e.Options{})
	for j, p := range list {
		text(matrix, ml+j*(mw+6), 18, names[p.ID])
	}
	for i, v := range variants {
		lit, err := eng.Process(context.Background(), base, e.Config{Adjustments: v.a, Intensity: 1})
		if err != nil {
			t.Fatal(err)
		}
		y := label + i*(mh+6)
		text(matrix, 6, y+mh/2, v.name)
		for j, p := range list {
			x := ml + j*(mw+6)
			draw.Draw(matrix, image.Rect(x, y, x+mw, y+mh), render(t, r, p.ID, -1, lit), image.Point{}, draw.Src)
		}
	}
	write(t, "pe1-lighting-matrix.jpg", matrix)

	// 3. intensity: 0, 25, 50, 75, 100 % of one style
	strip := image.NewNRGBA(image.Rect(0, 0, 5*(mw+6), mh+label))
	draw.Draw(strip, strip.Bounds(), image.NewUniform(color.NRGBA{24, 18, 38, 255}), image.Point{}, draw.Src)
	for i, k := range []float64{0, 0.25, 0.5, 0.75, 1} {
		draw.Draw(strip, image.Rect(i*(mw+6), 0, i*(mw+6)+mw, mh), render(t, r, "apexvoid-signature", k, base), image.Point{}, draw.Src)
		text(strip, i*(mw+6)+4, mh+18, "Signature "+itoa(int(k*100))+"%")
	}
	write(t, "pe1-intensity.jpg", strip)
}

func intensityLabel(p Preset) string {
	if p.ID == OriginalID {
		return ""
	}
	return " - " + itoa(int(p.DefaultIntensity*100+0.5)) + "%"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

// text draws a label at 2× the basic bitmap font (no font files needed).
func text(dst *image.NRGBA, x, y int, s string) {
	small := image.NewNRGBA(image.Rect(0, 0, 7*len(s)+2, 16))
	d := font.Drawer{Dst: small, Src: image.NewUniform(color.NRGBA{235, 228, 250, 255}), Face: basicfont.Face7x13, Dot: fixed.P(1, 12)}
	d.DrawString(s)
	r := image.Rect(x, y-24, x+small.Bounds().Dx()*2, y+8)
	xdraw.NearestNeighbor.Scale(dst, r, small, small.Bounds(), xdraw.Over, nil)
}

func write(t *testing.T, name string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(*contactDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(*contactDir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 88}); err != nil {
		t.Fatal(err)
	}
}
