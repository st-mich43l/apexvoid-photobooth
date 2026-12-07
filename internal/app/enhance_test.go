package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
	"github.com/st-mich43l/apexvoid-photobooth/internal/templates"
)

func setEnhancement(t *testing.T, s *Service, e settings.Enhancement) {
	t.Helper()
	st := s.settings.Get()
	st.Enhancement = e
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
}

// shoot runs a whole simulated session: shots candidates, the first `frame photos` accepted.
func shoot(t *testing.T, s *Service, frame string, shots int, pick []int) capture.Snapshot {
	t.Helper()
	_ = s.StartPreview()
	if err := s.StartShootingWithCount(frame, "", "", shots); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Review)
	if err := s.AcceptSelectedPhotos(pick); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	if done.ResultID == "" || done.Warning != "" {
		t.Fatalf("session must compose: %+v", done)
	}
	if err := s.ResetShooting(); err != nil {
		t.Fatal(err)
	}
	return done
}

func record(t *testing.T, s *Service, mediaID string) enhancementRecord {
	t.Helper()
	m, err := s.store.Media(mediaID)
	if err != nil {
		t.Fatal(err)
	}
	var r enhancementRecord
	if m.Enhancement != "" {
		if err := json.Unmarshal([]byte(m.Enhancement), &r); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func photosOf(t *testing.T, s *Service, sessionID string) []sessions.Media {
	t.Helper()
	ms, err := s.store.ListMedia(sessionID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []sessions.Media
	for _, m := range ms {
		if m.Kind == "photo" {
			out = append(out, m)
		}
	}
	return out
}

// unenhancedRender is what the composition looked like before PE-1.
func unenhancedRender(t *testing.T, s *Service, sessionID string) []byte {
	t.Helper()
	tpl, assets, rc, _, err := s.sessionFrame(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	imgs, err := s.photoImages(sessionID, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _, _, err := templates.Render(tpl, imgs, assets, rc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func fileBytes(t *testing.T, s *Service, id, kind string) []byte {
	t.Helper()
	p, err := s.store.FilePath(id, kind)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEnhancementOffKeepsTheExistingOutputExactly(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	if s.settings.Get().Enhancement.Enabled {
		t.Fatal("enhancement must be off by default")
	}
	done := shoot(t, s, frameFor(3), 3, []int{0, 1, 2})
	if r := record(t, s, done.ResultID); r.Applied || r.Fallback != "" {
		t.Fatalf("no enhancement record expected when it is off: %+v", r)
	}
	if !bytes.Equal(fileBytes(t, s, done.ResultID, "original"), unenhancedRender(t, s, done.SessionID)) {
		t.Fatal("with enhancement off the composition must be byte-identical to the pre-PE-1 render")
	}
	raw, _ := s.store.Enhancement(done.SessionID)
	if snap, _ := enhancement.ParseSnapshot(raw); snap.Enabled {
		t.Fatalf("snapshot %s", raw)
	}
}

func TestEnhancedSessionGradesSelectedPhotosOnly(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "apexvoid-signature", DefaultIntensity: 0.8})
	// eight candidates, a three-photo 2×6 strip
	done := shoot(t, s, frameFor(3), 8, []int{5, 1, 3})
	photos := photosOf(t, s, done.SessionID)
	if len(photos) != 3 {
		t.Fatalf("the unselected-photo lifecycle must not change: %d photos remain", len(photos))
	}
	// originals are untouched: still byte-identical to what was captured
	for _, p := range photos {
		sum := sha256.Sum256(fileBytes(t, s, p.ID, "original"))
		if hex.EncodeToString(sum[:]) != p.SHA256 || p.EditedRel != "" {
			t.Fatalf("original %s changed", p.ID)
		}
	}
	r := record(t, s, done.ResultID)
	if !r.Applied || r.PresetID != "apexvoid-signature" || r.PresetVersion != 1 || r.Photos != 3 || r.Engine != enhancement.ProcessingVersion {
		t.Fatalf("record %+v", r)
	}
	got := fileBytes(t, s, done.ResultID, "original")
	if bytes.Equal(got, unenhancedRender(t, s, done.SessionID)) {
		t.Fatal("the composition must be made from enhanced photos")
	}
	if u, x, y, ok := media.JPEGDensity(got); !ok || u != 1 || x != 300 || y != 300 {
		t.Fatalf("output DPI must be unchanged: %d %d %d %v", u, x, y, ok)
	}
	// re-composing renders from the originals again: same result, never graded twice
	m1, err := s.ComposeSession(done.SessionID, frameFor(3), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fileBytes(t, s, m1.ID, "original"), got) {
		t.Fatal("re-rendering must be deterministic and must not apply the enhancement twice")
	}
}

// Only photo windows change: frame artwork, borders and text are identical with and without enhancement.
func TestFrameArtworkIsNeverGraded(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "golden-film", DefaultIntensity: 1})
	for _, frame := range []string{"rose-pink.strip3", "plain.sheet4"} { // a decorated 2×6 strip and a 4×6 sheet
		n := 3
		if strings.HasSuffix(frame, "sheet4") {
			n = 4
		}
		pick := make([]int, n)
		for i := range pick {
			pick[i] = i
		}
		done := shoot(t, s, frame, n, pick)
		tpl, assets, rc, _, err := s.sessionFrame(done.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := s.photoImages(done.SessionID, nil)
		if err != nil {
			t.Fatal(err)
		}
		graded, rec, err := s.sessionPhotos(done.SessionID, tpl)
		if err != nil || !strings.Contains(rec, `"applied":true`) {
			t.Fatalf("%s: %v %s", frame, err, rec)
		}
		a, err := templates.Compose(tpl, plain, assets, rc)
		if err != nil {
			t.Fatal(err)
		}
		b, err := templates.Compose(tpl, graded, assets, rc)
		if err != nil {
			t.Fatal(err)
		}
		if a.Bounds() != b.Bounds() {
			t.Fatalf("%s: print size changed", frame)
		}
		inWindow := func(x, y int) bool {
			for _, sc := range tpl.SlotCrops(100, 100) {
				if (image.Point{x, y}).In(sc.Window) {
					return true
				}
			}
			return false
		}
		outside, inside, changedInside := 0, 0, 0
		for y := 0; y < a.Bounds().Dy(); y++ {
			for x := 0; x < a.Bounds().Dx(); x++ {
				i := a.PixOffset(x, y)
				same := bytes.Equal(a.Pix[i:i+4], b.Pix[i:i+4])
				if inWindow(x, y) {
					inside++
					if !same {
						changedInside++
					}
					continue
				}
				outside++
				if !same {
					t.Fatalf("%s: frame pixel (%d,%d) changed: %v → %v", frame, x, y, a.Pix[i:i+4], b.Pix[i:i+4])
				}
			}
		}
		if outside == 0 || changedInside < inside/4 {
			t.Fatalf("%s: outside %d pixels, %d of %d window pixels graded", frame, outside, changedInside, inside)
		}
	}
}

func TestSessionKeepsItsStyleWhenSettingsChange(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "seoul-soft", DefaultIntensity: 0.8})
	done := shoot(t, s, frameFor(2), 2, []int{0, 1})
	first := fileBytes(t, s, done.ResultID, "original")
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "noir-glam", DefaultIntensity: 1})
	m, err := s.ComposeSession(done.SessionID, frameFor(2), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if r := record(t, s, m.ID); r.PresetID != "seoul-soft" || r.Intensity != 0.8 {
		t.Fatalf("an existing session must keep its own style: %+v", r)
	}
	if !bytes.Equal(fileBytes(t, s, m.ID, "original"), first) {
		t.Fatal("global settings changed an existing session's output")
	}
	setEnhancement(t, s, settings.Enhancement{Enabled: false, DefaultPresetID: "seoul-soft", DefaultIntensity: 0.8})
	m2, _ := s.ComposeSession(done.SessionID, frameFor(2), "", "", false)
	if !bytes.Equal(fileBytes(t, s, m2.ID, "original"), first) {
		t.Fatal("switching enhancement off must not change sessions that were shot with it")
	}
}

func TestFailedEnhancementFallsBackToOriginalForTheWholeFrame(t *testing.T) {
	s, root, _ := newTestApp(t)
	connectMock(t, s)
	cube := lut.Generate("Warm Import", 9, func(r, g, b float64) (float64, float64, float64) { return r, g * 0.97, b * 0.9 })
	p, err := s.ImportEnhancementLUT("Warm Import.cube", base64.StdEncoding.EncodeToString(cube.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: p.ID, DefaultIntensity: 1})
	if err := s.RemoveEnhancementPreset(p.ID); err == nil {
		t.Fatal("the default style must not be removable")
	}
	// start a session, then lose the LUT before it is composed (deleted by hand, disk failure …)
	_ = s.StartPreview()
	if err := s.StartShootingWithCount(frameFor(2), "", "", 2); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Review)
	if err := os.Remove(filepath.Join(root, "enhancement", "luts", p.LUT.SHA256+".cube")); err != nil {
		t.Fatal(err)
	}
	s.presets, _, _ = presetsReload(t, root) // forget the parsed table, as after a restart
	if err := s.AcceptSelectedPhotos([]int{0, 1}); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	if done.ResultID == "" || done.Warning != "" {
		t.Fatalf("an enhancement failure must not fail the session: %+v", done)
	}
	r := record(t, s, done.ResultID)
	if r.Applied || r.Fallback != "lut_unavailable" {
		t.Fatalf("the composed image must say enhancement was not applied and why: %+v", r)
	}
	if !bytes.Equal(fileBytes(t, s, done.ResultID, "original"), unenhancedRender(t, s, done.SessionID)) {
		t.Fatal("the fallback must use unenhanced photos for every window")
	}
}

func TestRepeatedEnhancedSessionsDoNotLeakGoroutines(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "retro-90s", DefaultIntensity: 0.75})
	shoot(t, s, frameFor(2), 2, []int{0, 1}) // warm up long-lived workers (preview, printing …)
	time.Sleep(100 * time.Millisecond)
	before := runtime.NumGoroutine()
	for i := 0; i < 5; i++ {
		shoot(t, s, frameFor(2), 2, []int{0, 1})
	}
	time.Sleep(200 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+3 {
		t.Fatalf("goroutines grew from %d to %d over five enhanced sessions", before, after)
	}
}

func TestEnhancementPreviewIsServedCachedAndAuthenticated(t *testing.T) {
	s, _, _ := newTestApp(t)
	base, tok := s.httpd.base, s.httpd.token
	get := func(q string) (*http.Response, []byte) {
		r, err := http.Get(base + "/enhance/preview?" + q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r, b
	}
	if r, _ := get("preset=seoul-soft&src=sample"); r.StatusCode != 403 {
		t.Fatalf("no token must be refused, got %d", r.StatusCode)
	}
	r, before := get("preset=original&src=sample&w=300&t=" + tok)
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("before: %d", r.StatusCode)
	}
	_, after := get("preset=tokyo-cool&intensity=0.8&src=sample&w=300&t=" + tok)
	if bytes.Equal(before, after) {
		t.Fatal("before and after must differ")
	}
	start := time.Now()
	_, again := get("preset=tokyo-cool&intensity=0.8&src=sample&w=300&t=" + tok)
	if !bytes.Equal(after, again) || s.enhCache.Stats().Hits < 1 {
		t.Fatal("a repeated preview must come from the cache")
	}
	if d := time.Since(start); d > 150*time.Millisecond {
		t.Fatalf("cached preview took %v", d)
	}
	if img, err := media.Decode(after); err != nil || img.Bounds().Dx() != 300 {
		t.Fatalf("preview decode: %v", err)
	}
	if r, _ := get("preset=does-not-exist&src=sample&t=" + tok); r.StatusCode != 400 {
		t.Fatalf("unknown style must be 400 (bad request), got %d", r.StatusCode)
	}
	if r, _ := get("preset=seoul-soft&src=latest&t=" + tok); r.StatusCode != 404 {
		t.Fatalf("latest photo with an empty library must be 404, got %d", r.StatusCode)
	}
}

func TestImportLUTThroughTheAPI(t *testing.T) {
	s, root, _ := newTestApp(t)
	if _, err := s.ImportEnhancementLUT("film", "!!!not base64"); err == nil {
		t.Fatal("bad base64 must be refused")
	}
	logLUT := base64.StdEncoding.EncodeToString(lut.Identity(5).Encode())
	if _, err := s.ImportEnhancementLUT("Sony S-Log3 to 709.cube", logLUT); err == nil || !strings.Contains(err.Error(), "log") {
		t.Fatalf("a log LUT must be refused with an explanation, got %v", err)
	}
	p, err := s.ImportEnhancementLUT("Soft Film.cube", base64.StdEncoding.EncodeToString(lut.Identity(9).Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Soft Film" || len(s.EnhancementPresets()) != 10 {
		t.Fatalf("imported %+v", p)
	}
	if _, err := os.Stat(filepath.Join(root, "enhancement", "luts", p.LUT.SHA256+".cube")); err != nil {
		t.Fatal("the LUT must be kept in the library")
	}
	if err := s.RemoveEnhancementPreset("seoul-soft"); err == nil {
		t.Fatal("built-in styles are protected")
	}
	if err := s.RemoveEnhancementPreset(p.ID); err != nil || len(s.EnhancementPresets()) != 9 {
		t.Fatalf("remove: %v", err)
	}
}

func presetsReload(t *testing.T, root string) (*presets.Registry, []string, error) {
	t.Helper()
	return presets.New(filepath.Join(root, "enhancement"))
}
