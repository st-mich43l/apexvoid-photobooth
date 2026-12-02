//go:build windows && amd64 && embedvision

package vision

import (
	"context"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"testing"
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
		name          string
		minimumFaces  int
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
			// Keep logs to anonymous aggregate metrics. Never log or upload image
			// contents, face coordinates, or per-person analysis.
			t.Logf("licensed photo inference passed: dimensions=%dx%d faces=%d maskPixels=%d",
				img.Bounds().Dx(), img.Bounds().Dy(), len(analysis.Faces), countMaskPixels(analysis.SkinMask))
		})
	}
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
