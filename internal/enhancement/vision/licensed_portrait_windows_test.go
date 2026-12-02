//go:build windows && amd64 && embedvision

package vision

import (
	"context"
	"image"
	"image/color"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

func TestLicensedPortraitInference(t *testing.T) {
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the ephemeral licensed-fixture directory")
	}
	analyzer, err := NewBundledAnalyzer(2)
	if err != nil {
		t.Fatalf("initialize bundled local analyzer: %v", err)
	}
	defer analyzer.Close()

	cases := []struct {
		name         string
		minimumFaces int
	}{
		{name: "portrait-cc-by-2.0.jpg", minimumFaces: 1},
		{name: "two-faces-cc-by-sa-4.0.jpg", minimumFaces: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file, err := os.Open(filepath.Join(root, tc.name))
			if err != nil {
				t.Fatal(err)
			}
			img, _, decodeErr := image.Decode(file)
			closeErr := file.Close()
			if decodeErr != nil {
				t.Fatalf("decode fixture: %v", decodeErr)
			}
			if closeErr != nil {
				t.Fatal(closeErr)
			}
			analysis, err := analyzer.Analyze(context.Background(), img)
			if err != nil {
				t.Fatalf("analyze real licensed photo: %v", err)
			}
			if len(analysis.Faces) < tc.minimumFaces {
				t.Fatalf("detected %d faces; want at least %d", len(analysis.Faces), tc.minimumFaces)
			}
			if analysis.SkinMask == nil || !nonEmptyMask(analysis.SkinMask) {
				t.Fatal("expected non-empty semantic facial-skin mask")
			}
			profile, ok := enhancement.BeautyProfile("natural")
			if !ok {
				t.Fatal("natural beauty profile is unavailable")
			}
			out, err := enhancement.New(enhancement.Options{Workers: 1, MaxConcurrent: 1}).ProcessWithSkin(
				context.Background(), img,
				enhancement.Config{Beauty: profile},
				analysis.SkinMask,
			)
			if err != nil {
				t.Fatalf("process real licensed photo with natural profile: %v", err)
			}
			changed, outside := compareMaskConfined(img, out, analysis.SkinMask)
			if changed == 0 || outside != 0 {
				t.Fatalf("natural profile changed %d masked pixels and %d pixels outside the mask; want masked changes and exact outside preservation", changed, outside)
			}
			// Keep logs to anonymous aggregate metrics. Never log or upload image
			// contents, face coordinates, or per-person analysis.
			t.Logf("licensed photo inference and mask-confined Natural processing passed: dimensions=%dx%d faces=%d maskPixels=%d changedPixels=%d",
				img.Bounds().Dx(), img.Bounds().Dy(), len(analysis.Faces), countMaskPixels(analysis.SkinMask), changed)
		})
	}
}

func compareMaskConfined(src, out image.Image, mask *image.Gray) (changed, outside int) {
	if src == nil || out == nil || mask == nil || src.Bounds().Dx() != out.Bounds().Dx() || src.Bounds().Dy() != out.Bounds().Dy() {
		return 0, -1
	}
	b := src.Bounds()
	mb := mask.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			before := color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			after := color.NRGBAModel.Convert(out.At(x, y)).(color.NRGBA)
			if before == after {
				continue
			}
			if mask.GrayAt(mb.Min.X+x, mb.Min.Y+y).Y == 0 {
				outside++
			} else {
				changed++
			}
		}
	}
	return changed, outside
}

func nonEmptyMask(mask *image.Gray) bool { return countMaskPixels(mask) > 0 }

func countMaskPixels(mask *image.Gray) int {
	if mask == nil {
		return 0
	}
	n := 0
	for _, v := range mask.Pix {
		if v != 0 {
			n++
		}
	}
	return n
}
