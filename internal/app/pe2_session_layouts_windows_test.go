//go:build windows && amd64 && embedvision

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
)

// Verify real PE-2 output reaches both standard guest compositions from the
// same four original images, with no retouching of stored source files.
func TestLicensedPortraitSessionComposesTwoBySixAndFourBySix(t *testing.T) {
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the ephemeral licensed-fixture directory")
	}
	s, _, _ := newTestApp(t)
	profile, ok := enhancement.BeautyProfile("natural")
	if !ok {
		t.Fatal("Natural beauty profile is missing")
	}
	strip := s.tpl.Get("plain.strip4")
	sheet := s.tpl.Get("plain.sheet4")
	if strip == nil || sheet == nil || strip.Photos() != 4 || sheet.Photos() != 4 {
		t.Fatal("plain 2x6 strip and 4x6 sheet templates with four photos are required")
	}

	fixtures := []string{
		"portrait-cc-by-2.0.jpg",
		"two-faces-cc-by-sa-4.0.jpg",
		"portrait-woman-cc-by-2.0.jpg",
		"bearded-man-cc-by-sa-4.0.jpg",
	}
	type storedFixture struct {
		data []byte
		id   string
		sum  [sha256.Size]byte
	}
	stored := make([]storedFixture, 0, len(fixtures))
	sess, err := s.store.Create("photo", len(fixtures), strip.ID, true)
	if err != nil {
		t.Fatalf("create 2x6 fixture session: %v", err)
	}
	for slot, name := range fixtures {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		photo, err := s.store.AddPhoto(sess.ID, sessions.PhotoInput{Slot: slot, Data: data, Simulated: true, Source: "public-cc-fixture"})
		if err != nil {
			t.Fatalf("store fixture %s: %v", name, err)
		}
		stored = append(stored, storedFixture{data: data, id: photo.ID, sum: sha256.Sum256(data)})
	}
	snap := s.presets.SnapshotWithBeauty(true, presets.OriginalID, 1, profile)
	model := currentBeautyModelIdentity()
	snap.BeautyModel = &model
	if err := s.store.SetEnhancement(sess.ID, snap.String()); err != nil {
		t.Fatalf("pin enhancement snapshot: %v", err)
	}
	if _, err := s.skinAnalyzer(); err != nil {
		t.Fatalf("initialize bundled analyzer: %v", err)
	}
	stripTpl, _, _, _, err := s.sessionFrame(sess.ID)
	if err != nil {
		t.Fatalf("load 2x6 session frame: %v", err)
	}
	photos, recordJSON, err := s.sessionPhotos(sess.ID, stripTpl)
	if err != nil {
		t.Fatalf("process selected photos for 2x6 strip: %v", err)
	}
	if len(photos) != len(stored) {
		t.Fatalf("session returned %d photos, want %d", len(photos), len(stored))
	}
	var applied enhancementRecord
	if err := json.Unmarshal([]byte(recordJSON), &applied); err != nil {
		t.Fatalf("decode actual applied-state metadata: %v", err)
	}
	if !applied.BeautyApplied || applied.BeautyFallback != "" || applied.BeautyModel == nil {
		t.Fatalf("2x6 session did not report applied beauty: %+v", applied)
	}
	for i, fixture := range stored {
		original, err := media.Decode(fixture.data)
		if err != nil {
			t.Fatalf("decode fixture %d: %v", i, err)
		}
		rendered := renderSource(stripTpl, original)
		if photos[i].Bounds().Dx() != rendered.Bounds().Dx() || photos[i].Bounds().Dy() != rendered.Bounds().Dy() {
			t.Fatalf("2x6 session photo %d dimensions %v, want %v", i, photos[i].Bounds(), rendered.Bounds())
		}
		contentSum := sha256.Sum256(fixture.data)
		cacheKey := fixture.id + ":" + hex.EncodeToString(fixture.sum[:]) + ":" + hex.EncodeToString(contentSum[:])
		analysis, err := s.analyzeSkin(context.Background(), mustSkinAnalyzer(t, s), cacheKey, original)
		if err != nil {
			t.Fatalf("read session analysis for fixture %d: %v", i, err)
		}
		mask := analysis.SkinMask
		if mask.Bounds().Dx() != rendered.Bounds().Dx() || mask.Bounds().Dy() != rendered.Bounds().Dy() {
			mask = resizeSkinMask(mask, rendered.Bounds().Dx(), rendered.Bounds().Dy())
		}
		changed, outside := compareBeautyMask(rendered, photos[i], mask)
		if changed == 0 || outside != 0 {
			t.Fatalf("2x6 session photo %d changed %d masked pixels and %d outside the mask", i, changed, outside)
		}
	}

	stripID, err := s.finalizeStrip(sess.ID)
	if err != nil {
		t.Fatalf("compose enhanced 2x6 strip: %v", err)
	}
	stripRecord := record(t, s, stripID)
	if !stripRecord.BeautyApplied || stripRecord.BeautyFallback != "" || stripRecord.BeautyModel == nil {
		t.Fatalf("2x6 composition did not retain applied model metadata: %+v", stripRecord)
	}
	stripMedia, err := s.store.Media(stripID)
	if err != nil {
		t.Fatal(err)
	}
	stripW, stripH := stripTpl.PixelSize()
	if stripMedia.FrameID != strip.ID || stripMedia.Width != stripW || stripMedia.Height != stripH {
		t.Fatalf("2x6 composition got frame=%q size=%dx%d, want frame=%q size=%dx%d", stripMedia.FrameID, stripMedia.Width, stripMedia.Height, strip.ID, stripW, stripH)
	}

	sheetMedia, err := s.ComposeSession(sess.ID, sheet.ID, "", "", false)
	if err != nil {
		t.Fatalf("compose enhanced 4x6 sheet: %v", err)
	}
	sheetRecord := record(t, s, sheetMedia.ID)
	if !sheetRecord.BeautyApplied || sheetRecord.BeautyFallback != "" || sheetRecord.BeautyModel == nil {
		t.Fatalf("4x6 composition did not retain applied model metadata: %+v", sheetRecord)
	}
	sheetW, sheetH := sheet.PixelSize()
	if sheetMedia.FrameID != sheet.ID || sheetMedia.Width != sheetW || sheetMedia.Height != sheetH {
		t.Fatalf("4x6 composition got frame=%q size=%dx%d, want frame=%q size=%dx%d", sheetMedia.FrameID, sheetMedia.Width, sheetMedia.Height, sheet.ID, sheetW, sheetH)
	}

	for i, fixture := range stored {
		originalPath, err := s.store.FilePath(fixture.id, "original")
		if err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(originalPath)
		if err != nil {
			t.Fatal(err)
		}
		if fixture.sum != sha256.Sum256(after) {
			t.Fatalf("composition modified the original bytes for fixture %d", i)
		}
	}
}
