//go:build windows && amd64 && embedvision

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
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
			fixturePath := filepath.Join(root, name)
			data, err := os.ReadFile(fixturePath)
			if err != nil {
				t.Fatal(err)
			}
			original, err := media.Decode(data)
			if err != nil {
				t.Fatalf("decode portrait with production media decoder: %v", err)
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
			verifyLicensedPortraitSessionComposition(t, s, name, data, original, profile)
			t.Logf("production-path timings (GitHub Windows runner, not target device): source=%dx%d render=%dx%d faces=%d analysis=%s NaturalProcessing=%s",
				original.Bounds().Dx(), original.Bounds().Dy(), src.Bounds().Dx(), src.Bounds().Dy(), len(analysis.Faces),
				analysisTime.Round(time.Millisecond), processingTime.Round(time.Millisecond))
		})
	}
	t.Run("two-by-six-and-four-by-six", verifyLicensedPortraitSessionCompositions)
}

// Exercise the real session photo loader, snapshot handling and final strip
// composition with the public photo as an original media asset. This closes the
// gap between testing the frame-resolution math and the actual operator result.
func verifyLicensedPortraitSessionComposition(t *testing.T, s *Service, name string, data []byte, original image.Image, profile enhancement.BeautyConfig) {
	t.Helper()
	sess, err := s.store.Create("photo", 1, "plain.single", true)
	if err != nil {
		t.Fatalf("create fixture session: %v", err)
	}
	photo, err := s.store.AddPhoto(sess.ID, sessions.PhotoInput{Slot: 0, Data: data, Simulated: true, Source: "public-cc-fixture"})
	if err != nil {
		t.Fatalf("store public portrait in fixture session: %v", err)
	}
	snap := s.presets.SnapshotWithBeauty(true, presets.OriginalID, 1, profile)
	model := currentBeautyModelIdentity()
	snap.BeautyModel = &model
	if err := s.store.SetEnhancement(sess.ID, snap.String()); err != nil {
		t.Fatalf("pin enhancement snapshot: %v", err)
	}
	tpl, _, _, _, err := s.sessionFrame(sess.ID)
	if err != nil {
		t.Fatalf("load fixture session frame: %v", err)
	}
	photos, recordJSON, err := s.sessionPhotos(sess.ID, tpl)
	if err != nil {
		t.Fatalf("run selected-photo session processing: %v", err)
	}
	if len(photos) != 1 {
		t.Fatalf("session returned %d photos, want 1", len(photos))
	}
	var applied enhancementRecord
	if err := json.Unmarshal([]byte(recordJSON), &applied); err != nil {
		t.Fatalf("decode actual applied-state metadata: %v", err)
	}
	if !applied.BeautyApplied || applied.BeautyFallback != "" || applied.BeautyModel == nil || applied.PresetID != presets.OriginalID {
		t.Fatalf("actual session did not report Original + applied beauty: %+v", applied)
	}
	rendered := renderSource(tpl, original)
	if photos[0].Bounds().Dx() != rendered.Bounds().Dx() || photos[0].Bounds().Dy() != rendered.Bounds().Dy() {
		t.Fatalf("session processing dimensions %v, want frame render %v", photos[0].Bounds(), rendered.Bounds())
	}
	contentSum := sha256.Sum256(data)
	analysis, err := s.analyzeSkin(context.Background(), mustSkinAnalyzer(t, s), photo.ID+":"+photo.SHA256+":"+hex.EncodeToString(contentSum[:]), original)
	if err != nil {
		t.Fatalf("read cached session analysis: %v", err)
	}
	mask := analysis.SkinMask
	if mask.Bounds().Dx() != rendered.Bounds().Dx() || mask.Bounds().Dy() != rendered.Bounds().Dy() {
		mask = resizeSkinMask(mask, rendered.Bounds().Dx(), rendered.Bounds().Dy())
	}
	changed, outside := compareBeautyMask(rendered, photos[0], mask)
	if changed == 0 || outside != 0 {
		t.Fatalf("session photo changed %d masked pixels and %d outside the mask", changed, outside)
	}

	stripID, err := s.finalizeStrip(sess.ID)
	if err != nil {
		t.Fatalf("compose final strip from enhanced fixture session: %v", err)
	}
	stripRecord := record(t, s, stripID)
	if !stripRecord.BeautyApplied || stripRecord.BeautyFallback != "" || stripRecord.BeautyModel == nil {
		t.Fatalf("final composition did not retain the actual applied model metadata: %+v", stripRecord)
	}
	originalPath, err := s.store.FilePath(photo.ID, "original")
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(originalPath)
	if err != nil {
		t.Fatal(err)
	}
	if contentSum != sha256.Sum256(after) {
		t.Fatal("final composition modified the original public photograph")
	}
}

func mustSkinAnalyzer(t *testing.T, s *Service) vision.Analyzer {
	t.Helper()
	a, err := s.skinAnalyzer()
	if err != nil {
		t.Fatal(err)
	}
	return a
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
