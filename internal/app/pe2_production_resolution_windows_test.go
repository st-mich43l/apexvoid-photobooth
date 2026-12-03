//go:build windows && amd64 && embedvision

package app

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

// This exercises the same analysis → frame-window downscale → resized mask
// → face-scaled Natural pass used by sessionPhotos, without publishing or
// modifying the public CC source photographs.
func TestLicensedPortraitProductionResolution(t *testing.T) {
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the ephemeral licensed-fixture directory")
	}
	s, _, _ := newTestApp(t)
	analyzer, err := s.skinAnalyzer()
	if err != nil {
		t.Fatalf("initialize bundled analyzer: %v", err)
	}
	defer analyzer.Close()
	profile, ok := enhancement.BeautyProfile("natural")
	if !ok {
		t.Fatal("Natural beauty profile is missing")
	}
	tpl := s.tpl.Get("plain.sheet4")
	if tpl == nil {
		t.Fatal("plain.sheet4 template is missing")
	}

	fixtures := []string{
		"portrait-cc-by-2.0.jpg",
		"two-faces-cc-by-sa-4.0.jpg",
		"portrait-woman-cc-by-2.0.jpg",
		"bearded-man-cc-by-sa-4.0.jpg",
	}
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			file, err := os.Open(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			original, _, decodeErr := image.Decode(file)
			closeErr := file.Close()
			if decodeErr != nil {
				t.Fatalf("decode portrait: %v", decodeErr)
			}
			if closeErr != nil {
				t.Fatal(closeErr)
			}

			analysisStart := time.Now()
			analysis, err := analyzer.Analyze(context.Background(), original)
			analysisTime := time.Since(analysisStart)
			if err != nil {
				t.Fatalf("analyze portrait: %v", err)
			}
			if len(analysis.Faces) == 0 || !hasSkinMask(analysis.SkinMask) {
				t.Fatalf("production path requires a detected face and nonempty skin mask, faces=%d", len(analysis.Faces))
			}

			src := renderSource(*tpl, original)
			mask := analysis.SkinMask
			if mask.Bounds().Dx() != src.Bounds().Dx() || mask.Bounds().Dy() != src.Bounds().Dy() {
				mask = resizeSkinMask(mask, src.Bounds().Dx(), src.Bounds().Dy())
			}
			regions := scaleFaceRegions(analysis.Faces, original.Bounds(), src.Bounds())
			processingStart := time.Now()
			out, err := s.enh.ProcessWithSkinRegions(context.Background(), src, enhancement.Config{Beauty: profile}, mask, regions)
			processingTime := time.Since(processingStart)
			if err != nil {
				t.Fatalf("process frame-resolution portrait: %v", err)
			}
			changed, outside := compareBeautyMask(src, out, mask)
			if changed == 0 || outside != 0 {
				t.Fatalf("production resolution changed %d masked pixels and %d outside; want masked changes and exact outside preservation", changed, outside)
			}
			t.Logf("production-path timings (GitHub Windows runner, not target device): source=%dx%d render=%dx%d faces=%d analysis=%s NaturalProcessing=%s",
				original.Bounds().Dx(), original.Bounds().Dy(), src.Bounds().Dx(), src.Bounds().Dy(), len(analysis.Faces),
				analysisTime.Round(time.Millisecond), processingTime.Round(time.Millisecond))
		})
	}
}

func compareBeautyMask(src, out image.Image, mask *image.Gray) (changed, outside int) {
	if src == nil || out == nil || mask == nil || src.Bounds().Dx() != out.Bounds().Dx() || src.Bounds().Dy() != out.Bounds().Dy() {
		return 0, -1
	}
	sb, mb := src.Bounds(), mask.Bounds()
	for y := 0; y < sb.Dy(); y++ {
		for x := 0; x < sb.Dx(); x++ {
			before := color.NRGBAModel.Convert(src.At(sb.Min.X+x, sb.Min.Y+y)).(color.NRGBA)
			after := color.NRGBAModel.Convert(out.At(out.Bounds().Min.X+x, out.Bounds().Min.Y+y)).(color.NRGBA)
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
