package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// openAt starts a Service on an existing settings file and library, as the next launch of the application does.
func openAt(t *testing.T, cfg, root string) *Service {
	t.Helper()
	sm, err := settings.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st := sm.Get()
	st.MediaDir, st.EnableMock, st.CountdownSeconds, st.Shots = root, true, 1, 1
	if err := sm.Save(st); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Version: "test", ConfigPath: cfg, Emit: (&events{}).emit, Tick: 5 * time.Millisecond,
		DisableDriver: map[string]bool{"canon-edsdk": true, "uvc": true}, PrintDriver: newFakePrinter()})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"plain.sheet4", "rose-pink.strip3"} {
		if err := s.tpl.SetEnabled(id, true); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// The Studio panel saves through PatchSettings; the choice must survive a restart and be what the next session receives.
func TestEnhancementChoiceSurvivesRestartAndReachesTheNextSession(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "settings.json")
	root := t.TempDir()
	s := openAt(t, cfg, root)
	// exactly what the UI sends: the whole enhancement object under one key
	res, err := s.PatchSettings(map[string]any{"enhancement": map[string]any{"enabled": true, "defaultPresetId": "tokyo-cool", "defaultIntensity": 0.65, "allowGuestSelection": false}})
	if err != nil || res.Settings == nil || !res.Settings.Enhancement.Enabled {
		t.Fatalf("patch: %v %+v", err, res)
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}

	s2 := openAt(t, cfg, root)
	t.Cleanup(func() { _ = s2.ServiceShutdown() })
	if e := s2.GetSettings().Enhancement; !e.Enabled || e.DefaultPresetID != "tokyo-cool" || e.DefaultIntensity != 0.65 {
		t.Fatalf("settings after restart: %+v", e)
	}
	connectMock(t, s2)
	done := shoot(t, s2, frameFor(2), 2, []int{0, 1})
	raw, err := s2.store.Enhancement(done.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := enhancement.ParseSnapshot(raw)
	if !snap.Enabled || snap.PresetID != "tokyo-cool" || snap.Intensity != 0.65 || snap.Engine != enhancement.ProcessingVersion {
		t.Fatalf("the next session must receive the saved configuration: %s", raw)
	}
	if r := record(t, s2, done.ResultID); !r.Applied || r.PresetID != "tokyo-cool" {
		t.Fatalf("composition record %+v", r)
	}
	// the other settings in the file were not lost by the enhancement patch
	if s2.GetSettings().OutputDPI != 300 || s2.GetSettings().Language != "en" {
		t.Fatalf("unrelated settings changed: %+v", s2.GetSettings())
	}
}

func TestBeautySnapshotPinsRequestedModelsAndRecordsUnavailableFallback(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	beauty, ok := enhancement.BeautyProfile("natural")
	if !ok {
		t.Fatal("Natural beauty profile is missing")
	}
	setEnhancement(t, s, settings.Enhancement{Beauty: beauty})
	done := shoot(t, s, frameFor(1), 1, []int{0})
	raw, err := s.store.Enhancement(done.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := enhancement.ParseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Schema != 3 || snap.BeautyModel == nil || *snap.BeautyModel != currentBeautyModelIdentity() {
		t.Fatalf("beauty snapshot did not pin the requested assets: %s", raw)
	}
	rec := record(t, s, done.ResultID)
	if rec.BeautyApplied || rec.BeautyModel != nil || rec.BeautyFallback == "" {
		t.Fatalf("unavailable inference was incorrectly recorded as applied: %+v", rec)
	}
}

func TestOlderBeautyProcessingVersionFallsBackWithoutSilentRerender(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	beauty, ok := enhancement.BeautyProfile("natural")
	if !ok {
		t.Fatal("Natural beauty profile is missing")
	}
	setEnhancement(t, s, settings.Enhancement{Beauty: beauty})
	done := shoot(t, s, frameFor(1), 1, []int{0})
	raw, err := s.store.Enhancement(done.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := enhancement.ParseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	snap.Engine = "pe2.3"
	if err := s.store.SetEnhancement(done.SessionID, snap.String()); err != nil {
		t.Fatal(err)
	}
	tpl, _, _, _, err := s.sessionFrame(done.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	_, recordJSON, err := s.sessionPhotos(done.SessionID, tpl)
	if err != nil {
		t.Fatal(err)
	}
	var applied enhancementRecord
	if err := json.Unmarshal([]byte(recordJSON), &applied); err != nil {
		t.Fatal(err)
	}
	if applied.BeautyApplied || applied.BeautyFallback != "beauty_processing_version_unavailable" || applied.Fallback != "beauty_runtime_unavailable_color_only" {
		t.Fatalf("older PE-2 snapshot was silently rendered with current processing: %+v", applied)
	}
}

// Both print formats are enhanced end to end through real sessions, and the sizes are the frame's own.
func TestBothPrintFormatsAreEnhancedEndToEnd(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "golden-film", DefaultIntensity: 0.9})
	for _, c := range []struct {
		frame  string
		photos int
		w, h   int // pixels at 300 dpi
	}{{"rose-pink.strip3", 3, 600, 1800}, {"plain.sheet4", 4, 1200, 1800}} {
		pick := make([]int, c.photos)
		for i := range pick {
			pick[i] = i
		}
		done := shoot(t, s, c.frame, c.photos, pick)
		m, err := s.store.Media(done.ResultID)
		if err != nil {
			t.Fatal(err)
		}
		if m.Width != c.w || m.Height != c.h {
			t.Fatalf("%s: composed size %dx%d, want %dx%d", c.frame, m.Width, m.Height, c.w, c.h)
		}
		if r := record(t, s, m.ID); !r.Applied || r.PresetID != "golden-film" || r.Photos != c.photos {
			t.Fatalf("%s: record %+v", c.frame, r)
		}
		if bytes.Equal(fileBytes(t, s, m.ID, "original"), unenhancedRender(t, s, done.SessionID)) {
			t.Fatalf("%s: the composition is not enhanced", c.frame)
		}
	}
}

// The preview renderer, on one identical photograph: every built-in style differs from the original and from the
// others, intensity moves the result monotonically, and intensity 0 is the original.
func TestPreviewsOnAnIdenticalPhotoShowEveryStyleAndIntensity(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	done := shoot(t, s, frameFor(1), 1, []int{0})
	photos := photosOf(t, s, done.SessionID)
	if len(photos) != 1 {
		t.Fatal("no source photo")
	}
	src := photos[0].ID
	ctx := context.Background()
	prev := func(preset string, intensity float64) *image.NRGBA {
		b, err := s.enhancementPreview(ctx, src, preset, intensity, 400)
		if err != nil {
			t.Fatalf("%s: %v", preset, err)
		}
		img, err := media.Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		n := image.NewNRGBA(img.Bounds())
		for y := 0; y < n.Bounds().Dy(); y++ {
			for x := 0; x < n.Bounds().Dx(); x++ {
				n.Set(x, y, img.At(x, y))
			}
		}
		return n
	}
	diff := func(a, b *image.NRGBA) float64 {
		var sum float64
		for i := range a.Pix {
			sum += math.Abs(float64(a.Pix[i]) - float64(b.Pix[i]))
		}
		return sum / float64(len(a.Pix))
	}
	orig := prev("original", 1)
	byStyle := map[string]*image.NRGBA{}
	for _, p := range s.EnhancementPresets() {
		if p.ID == "original" {
			continue
		}
		out := prev(p.ID, p.DefaultIntensity)
		if d := diff(orig, out); d < 2 {
			t.Errorf("%s is not visibly different from the original on the same photo (mean difference %.2f)", p.ID, d)
		}
		byStyle[p.ID] = out
	}
	if len(byStyle) != 8 {
		t.Fatalf("expected the eight built-in styles, got %d", len(byStyle))
	}
	for a := range byStyle {
		for b := range byStyle {
			if a < b && diff(byStyle[a], byStyle[b]) < 1.5 {
				t.Errorf("%s and %s look the same on one photo", a, b)
			}
		}
	}
	// intensity: 0 = original, then a growing distance from it
	if d := diff(orig, prev("seoul-soft", 0)); d > 0.01 {
		t.Fatalf("intensity 0 must equal the original, difference %.3f", d)
	}
	d25, d60, d100 := diff(orig, prev("seoul-soft", 0.25)), diff(orig, prev("seoul-soft", 0.6)), diff(orig, prev("seoul-soft", 1))
	if !(d25 > 0.5 && d25 < d60 && d60 < d100) {
		t.Fatalf("intensity must move the result steadily: 25%% %.2f, 60%% %.2f, 100%% %.2f", d25, d60, d100)
	}
	// the source photograph was only read: its content still matches the recorded checksum
	if sum := sha256.Sum256(fileBytes(t, s, src, "original")); hex.EncodeToString(sum[:]) != photos[0].SHA256 {
		t.Fatal("generating previews changed the original photograph")
	}
}

// A saved enhancement object that names a style which no longer exists must not break the next session.
func TestSessionStartsWithOriginalWhenTheSavedStyleIsGone(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "was-deleted", DefaultIntensity: 0.8})
	done := shoot(t, s, frameFor(2), 2, []int{0, 1})
	raw, _ := s.store.Enhancement(done.SessionID)
	var snap enhancement.Snapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil || snap.PresetID != "original" || snap.Fallback != "preset_unavailable" {
		t.Fatalf("snapshot %s (%v)", raw, err)
	}
	// nothing was graded, so the result is exactly the pre-PE-1 render
	if !bytes.Equal(fileBytes(t, s, done.ResultID, "original"), unenhancedRender(t, s, done.SessionID)) {
		t.Fatal("an unavailable style must leave the composition untouched")
	}
}

// Overlapping saves from the Studio panel each send only the field they changed; the backend merges them into its
// current values, so a later, slower request can never put an earlier change back (a lost update seen in acceptance).
func TestEnhancementPatchesMergeFieldwise(t *testing.T) {
	s, _, _ := newTestApp(t)
	for _, p := range []map[string]any{
		{"enhancement": map[string]any{"enabled": true}},
		{"enhancement": map[string]any{"defaultPresetId": "golden-film"}},
		{"enhancement": map[string]any{"defaultIntensity": 0.7}},
	} {
		if _, err := s.PatchSettings(p); err != nil {
			t.Fatal(err)
		}
	}
	e := s.GetSettings().Enhancement
	if !e.Enabled || e.DefaultPresetID != "golden-film" || e.DefaultIntensity != 0.7 {
		t.Fatalf("each field must survive the later patches: %+v", e)
	}
	// nested beauty controls merge field by field as well: two quick slider
	// saves, each carrying only its own value, must both survive
	for _, p := range []map[string]any{
		{"enhancement": map[string]any{"beauty": map[string]any{"enabled": true, "profile": "natural", "smoothing": 0.3, "toneBalance": 0.2}}},
		{"enhancement": map[string]any{"beauty": map[string]any{"illumination": 0.4}}},
		{"enhancement": map[string]any{"beauty": map[string]any{"smoothing": 0.5}}},
	} {
		if _, err := s.PatchSettings(p); err != nil {
			t.Fatal(err)
		}
	}
	if b := s.GetSettings().Enhancement.Beauty; !b.Enabled || b.Profile != "natural" || b.Smoothing != 0.5 || b.ToneBalance != 0.2 || b.Illumination != 0.4 {
		t.Fatalf("nested beauty patches overwrote each other: %+v", b)
	}
	if e := s.GetSettings().Enhancement; !e.Enabled || e.DefaultPresetID != "golden-film" || e.DefaultIntensity != 0.7 {
		t.Fatalf("beauty patches disturbed the colour fields: %+v", e)
	}
	// an invalid value is repaired by the same normalisation as everywhere else
	if _, err := s.PatchSettings(map[string]any{"enhancement": map[string]any{"defaultIntensity": 9}}); err != nil {
		t.Fatal(err)
	}
	if e := s.GetSettings().Enhancement; !e.Enabled || e.DefaultPresetID != "golden-film" || e.DefaultIntensity != 1 {
		t.Fatalf("after an out-of-range patch: %+v", e)
	}
	// other nested settings keep replace semantics
	if _, err := s.PatchSettings(map[string]any{"cameraModes": map[string]any{"a": map[string]any{"width": 640, "height": 480, "fps": 30, "format": "mjpeg"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchSettings(map[string]any{"cameraModes": map[string]any{"b": map[string]any{"width": 800, "height": 600, "fps": 30, "format": "mjpeg"}}}); err != nil {
		t.Fatal(err)
	}
	if m := s.GetSettings().CameraModes; len(m) != 1 || m["b"].Width != 800 {
		t.Fatalf("cameraModes must still be replaced whole: %+v", m)
	}
}
