//go:build windows && amd64 && embedvision

package vision

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		name          string
		expectedFaces int
	}{
		// Ground truth: counted by eye from the source photographs. Three are
		// single-subject portraits; the second is a two-face composite.
		// PE-2 reported 1, 2, 2, 3 because of the anchor-ordering defect.
		{name: "portrait-cc-by-2.0.jpg", expectedFaces: 1},
		{name: "two-faces-cc-by-sa-4.0.jpg", expectedFaces: 2},
		{name: "portrait-woman-cc-by-2.0.jpg", expectedFaces: 1},
		{name: "bearded-man-cc-by-sa-4.0.jpg", expectedFaces: 1},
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
			analysisStart := time.Now()
			analysis, err := analyzer.Analyze(context.Background(), img)
			analysisTime := time.Since(analysisStart)
			if err != nil {
				t.Fatalf("analyze real licensed photo: %v", err)
			}
			if len(analysis.Faces) != tc.expectedFaces {
				t.Fatalf("detected %d faces; ground truth is %d", len(analysis.Faces), tc.expectedFaces)
			}
			if analysis.SkinMask == nil || !nonEmptyMask(analysis.SkinMask) {
				t.Fatal("expected non-empty semantic facial-skin mask")
			}
			regions := make([]image.Rectangle, 0, len(analysis.Faces))
			for _, face := range analysis.Faces {
				regions = append(regions, face.Bounds)
			}
			engine := enhancement.New(enhancement.Options{Workers: 1, MaxConcurrent: 1})
			outputs := make(map[string]image.Image, 4)
			outputs["Original"] = img
			var naturalTime time.Duration
			for _, id := range []string{"natural", "soft", "studio"} {
				profile, ok := enhancement.BeautyProfile(id)
				if !ok {
					t.Fatalf("%s beauty profile is unavailable", id)
				}
				processingStart := time.Now()
				out, err := engine.ProcessWithSkinRegions(
					context.Background(), img,
					enhancement.Config{Beauty: profile},
					analysis.SkinMask, regions,
				)
				processingTime := time.Since(processingStart)
				if err != nil {
					t.Fatalf("process real licensed photo with %s profile: %v", id, err)
				}
				changed, outside := compareMaskConfined(img, out, analysis.SkinMask)
				if changed == 0 || outside != 0 {
					t.Fatalf("%s profile changed %d masked pixels and %d pixels outside the mask; want masked changes and exact outside preservation", id, changed, outside)
				}
				outputs[strings.ToUpper(id[:1])+id[1:]] = out
				if id == "natural" {
					naturalTime = processingTime
				}
			}
			if evidenceDir := os.Getenv("PE2_PORTRAIT_EVIDENCE_DIR"); evidenceDir != "" {
				if err := writePortraitEvidence(evidenceDir, tc.name, img, outputs, analysis.SkinMask, analysis.Faces); err != nil {
					t.Fatalf("write licensed-photo visual review evidence: %v", err)
				}
			}
			// Logs contain only aggregate counts. When visual evidence is enabled,
			// only attributed derivatives of these public CC fixtures are uploaded.
			t.Logf("licensed photo inference and mask-confined Natural, Soft, and Studio processing passed: dimensions=%dx%d faces=%d maskPixels=%d",
				img.Bounds().Dx(), img.Bounds().Dy(), len(analysis.Faces), countMaskPixels(analysis.SkinMask))
			t.Logf("hosted Windows stage timings (not target-device benchmarks): analysis=%s naturalProcessing=%s", analysisTime.Round(time.Millisecond), naturalTime.Round(time.Millisecond))
		})
	}
}

func writePortraitEvidence(root, name string, src image.Image, results map[string]image.Image, mask *image.Gray, faces []Face) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	b := src.Bounds()
	labels := []string{"Original", "Natural", "Soft", "Studio"}
	sheet := image.NewNRGBA(image.Rect(0, 0, 2*b.Dx(), 2*b.Dy()))
	for i, label := range labels {
		img := results[label]
		if img == nil {
			return fmt.Errorf("missing %s comparison image", label)
		}
		dst := image.Rect((i%2)*b.Dx(), (i/2)*b.Dy(), (i%2+1)*b.Dx(), (i/2+1)*b.Dy())
		draw.Draw(sheet, dst, img, img.Bounds().Min, draw.Src)
	}
	if err := saveJPEG(filepath.Join(root, name+"-original-natural-soft-studio.jpg"), sheet); err != nil {
		return err
	}

	overlay := image.NewNRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			base := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			m := uint16(mask.GrayAt(mask.Bounds().Min.X+x-b.Min.X, mask.Bounds().Min.Y+y-b.Min.Y).Y)
			// A translucent magenta mask overlay makes protected features and
			// boundary coverage visible against the source photograph.
			alpha := m * 3 / 5
			blend := func(channel uint8) uint8 { return uint8((uint16(channel)*(255-alpha) + uint16(255)*alpha + 127) / 255) }
			overlay.SetNRGBA(x, y, color.NRGBA{R: blend(base.R), G: uint8((uint16(base.G)*(255-alpha) + 127) / 255), B: blend(base.B), A: 255})
		}
	}
	maskFile, err := os.Create(filepath.Join(root, name+"-skin-mask-overlay.png"))
	if err != nil {
		return err
	}
	if err := png.Encode(maskFile, overlay); err != nil {
		_ = maskFile.Close()
		return err
	}
	if err := maskFile.Close(); err != nil {
		return err
	}

	detections := image.NewNRGBA(b)
	draw.Draw(detections, b, src, b.Min, draw.Src)
	var manifest strings.Builder
	fmt.Fprintf(&manifest, "Fixture: %s\nImage: %d x %d\nDetections: %d\n\n", name, b.Dx(), b.Dy(), len(faces))
	palette := []color.NRGBA{
		{R: 0, G: 255, B: 255, A: 255},
		{R: 255, G: 210, B: 0, A: 255},
		{R: 80, G: 255, B: 80, A: 255},
		{R: 255, G: 80, B: 220, A: 255},
	}
	for i, face := range faces {
		fb := face.Bounds.Intersect(b)
		if fb.Empty() {
			continue
		}
		boxColor := palette[i%len(palette)]
		drawOutline(detections, fb, boxColor, 3)
		fmt.Fprintf(&manifest, "Face %d: confidence=%.4f bounds=(%d,%d)-(%d,%d) normalized=(x=%.5f,y=%.5f,w=%.5f,h=%.5f)\n",
			i+1, face.Confidence, fb.Min.X-b.Min.X, fb.Min.Y-b.Min.Y, fb.Max.X-b.Min.X, fb.Max.Y-b.Min.Y,
			float64(fb.Min.X-b.Min.X)/float64(b.Dx()), float64(fb.Min.Y-b.Min.Y)/float64(b.Dy()),
			float64(fb.Dx())/float64(b.Dx()), float64(fb.Dy())/float64(b.Dy()))
		for j, point := range face.Landmarks {
			px, py := int(point.X), int(point.Y)
			draw.Draw(detections, image.Rect(px-3, py-3, px+4, py+4).Intersect(b), &image.Uniform{C: boxColor}, image.Point{}, draw.Src)
			fmt.Fprintf(&manifest, "  landmark %d: (x=%.5f,y=%.5f)\n", j+1,
				(float64(point.X)-float64(b.Min.X))/float64(b.Dx()),
				(float64(point.Y)-float64(b.Min.Y))/float64(b.Dy()))
		}
		padX, padY := fb.Dx()/3, fb.Dy()/3
		cropBounds := image.Rect(fb.Min.X-padX, fb.Min.Y-padY, fb.Max.X+padX, fb.Max.Y+padY).Intersect(b)
		crop := image.NewNRGBA(image.Rect(0, 0, 2*cropBounds.Dx(), 2*cropBounds.Dy()))
		for variant, label := range labels {
			img := results[label]
			resultMin := img.Bounds().Min
			resultPoint := image.Pt(resultMin.X+cropBounds.Min.X-b.Min.X, resultMin.Y+cropBounds.Min.Y-b.Min.Y)
			dst := image.Rect((variant%2)*cropBounds.Dx(), (variant/2)*cropBounds.Dy(), (variant%2+1)*cropBounds.Dx(), (variant/2+1)*cropBounds.Dy())
			draw.Draw(crop, dst, img, resultPoint, draw.Src)
		}
		if err := saveJPEG(filepath.Join(root, fmt.Sprintf("%s-face-%02d-profile-detail.jpg", name, i+1)), crop); err != nil {
			return err
		}
	}
	if err := savePNG(filepath.Join(root, name+"-face-detections.png"), detections); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, name+"-detections.txt"), []byte(manifest.String()), 0o644); err != nil {
		return err
	}
	return nil
}

func drawOutline(dst *image.NRGBA, rect image.Rectangle, c color.NRGBA, width int) {
	b := rect.Intersect(dst.Bounds())
	if b.Empty() || width < 1 {
		return
	}
	for i := 0; i < width; i++ {
		y0, y1 := min(b.Min.Y+i, b.Max.Y), max(b.Max.Y-i-width, b.Min.Y)
		x0, x1 := min(b.Min.X+i, b.Max.X), max(b.Max.X-i-width, b.Min.X)
		draw.Draw(dst, image.Rect(b.Min.X, y0, b.Max.X, min(y0+1, b.Max.Y)), &image.Uniform{C: c}, image.Point{}, draw.Src)
		draw.Draw(dst, image.Rect(b.Min.X, y1, b.Max.X, min(y1+1, b.Max.Y)), &image.Uniform{C: c}, image.Point{}, draw.Src)
		draw.Draw(dst, image.Rect(x0, b.Min.Y, min(x0+1, b.Max.X), b.Max.Y), &image.Uniform{C: c}, image.Point{}, draw.Src)
		draw.Draw(dst, image.Rect(x1, b.Min.Y, min(x1+1, b.Max.X), b.Max.Y), &image.Uniform{C: c}, image.Point{}, draw.Src)
	}
}

func saveJPEG(path string, img image.Image) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(file, img, &jpeg.Options{Quality: 92}); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func savePNG(path string, img image.Image) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(file, img); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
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
