package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

func beautyOf(profile string) enhancement.BeautyConfig {
	b, _ := enhancement.BeautyProfile(profile)
	return b
}

func lookWith(colour bool, preset string, intensity float64, beauty string) StudioLook {
	return StudioLook{Enabled: colour, DefaultPresetID: preset, DefaultIntensity: intensity, Beauty: beautyOf(beauty)}
}

// studioApp has one captured photo to work on.
func studioApp(t *testing.T) (*Service, *fakeAnalyzer, string) {
	t.Helper()
	s, _, _ := newTestApp(t)
	fake := &fakeAnalyzer{}
	s.visionOverride = fake
	connectMock(t, s)
	done := shoot(t, s, frameFor(1), 1, []int{0})
	return s, fake, photosOf(t, s, done.SessionID)[0].ID
}

func render(t *testing.T, s *Service, source string, look StudioLook, width int, seq int64) StudioPreview {
	t.Helper()
	p, err := s.RenderStudioPreview(StudioPreviewRequest{Source: source, Look: look, Width: width, Seq: seq})
	if err != nil {
		t.Fatal(err)
	}
	if p.Superseded {
		t.Fatalf("request %d was superseded", seq)
	}
	return p
}

func result(t *testing.T, s *Service, key string) []byte {
	t.Helper()
	b, ok := s.enhCache.Get(key)
	if !ok {
		t.Fatalf("no image for key %s", key)
	}
	return b
}

// Every colour/beauty combination reports what it really did, from one source
// and one analysis, and the Before never changes with the look.
func TestStudioCombinationsReportWhatWasApplied(t *testing.T) {
	s, fake, id := studioApp(t)
	var before string
	for i, c := range []struct {
		name         string
		look         StudioLook
		colour, skin bool
		sameAsSource bool
	}{
		{"original, no skin", lookWith(true, "original", 1, "off"), false, false, true},
		{"original + natural", lookWith(true, "original", 1, "natural"), false, true, false},
		{"colour off + soft", lookWith(false, "seoul-soft", 0.8, "soft"), false, true, false},
		{"colour off, no skin", lookWith(false, "seoul-soft", 0.8, "off"), false, false, true},
		{"zero intensity + studio", lookWith(true, "seoul-soft", 0, "studio"), false, true, false},
		{"colour only", lookWith(true, "noir-glam", 1, "off"), true, false, false},
		{"colour + natural", lookWith(true, "noir-glam", 1, "natural"), true, true, false},
	} {
		p := render(t, s, id, c.look, 480, int64(i+1))
		if p.Color.Applied != c.colour || p.Beauty.Applied != c.skin || p.Beauty.Requested != c.skin || p.Beauty.Reason != "" {
			t.Errorf("%s: colour %+v skin %+v", c.name, p.Color, p.Beauty)
		}
		if p.Source != id || p.SourceRevision == "" || p.ConfigHash == "" || p.ProcessingVersion != enhancement.ProcessingVersion || p.AnalysisRecipe != canonicalVersion {
			t.Errorf("%s: identity %+v", c.name, p)
		}
		if before == "" {
			before = p.BeforeKey
		}
		if p.BeforeKey != before {
			t.Errorf("%s: the Before changed with the look", c.name)
		}
		a, b := nrgba(t, result(t, s, p.AfterKey)), nrgba(t, result(t, s, p.BeforeKey))
		if a.Bounds() != b.Bounds() || a.Bounds().Dx() != p.Width || a.Bounds().Dy() != p.Height {
			t.Fatalf("%s: geometry %v %v", c.name, a.Bounds(), b.Bounds())
		}
		if same := meanDiff(a, b) < 0.01; same != c.sameAsSource {
			t.Errorf("%s: unchanged=%v, want %v", c.name, same, c.sameAsSource)
		}
	}
	// the print of the one shot analysed nothing (no look then); all previews share one analysis
	if fake.calls() != 1 {
		t.Fatalf("analysed %d times, want 1", fake.calls())
	}
}

// What the studio shows at full resolution is what the session prints.
func TestStudioFullResolutionMatchesThePrintRender(t *testing.T) {
	s, _, _ := newTestApp(t)
	s.visionOverride = &fakeAnalyzer{}
	connectMock(t, s)
	look := lookWith(true, "seoul-soft", 0.8, "natural")
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: look.DefaultPresetID, DefaultIntensity: look.DefaultIntensity, Beauty: look.Beauty})
	done := shoot(t, s, frameFor(1), 1, []int{0})
	m := photosOf(t, s, done.SessionID)[0]
	tpl := *s.tpl.Get(frameFor(1))
	imgs, _, err := s.sessionPhotos(done.SessionID, tpl)
	if err != nil {
		t.Fatal(err)
	}
	p := render(t, s, m.ID, look, 0, 1)
	if !p.FullResolution || p.Width != m.Width || p.Height != m.Height {
		t.Fatalf("not full resolution: %+v", p)
	}
	if imgs[0].Bounds().Dx() != p.Width {
		t.Skipf("the frame reduces this photo (%v), nothing to compare pixel for pixel", imgs[0].Bounds())
	}
	printed, err := media.EncodeJPEG(imgs[0], 90)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(printed, result(t, s, p.AfterKey)) {
		t.Fatalf("preview and print differ (mean %.3f)", meanDiff(nrgba(t, printed), nrgba(t, result(t, s, p.AfterKey))))
	}
}

func TestStudioSourceIsSpecificAndFollowsEdits(t *testing.T) {
	s, _, id := studioApp(t)
	look := lookWith(true, "seoul-soft", 0.8, "off")
	for _, bad := range []string{"", "latest", "M-does-not-exist"} {
		if _, err := s.RenderStudioPreview(StudioPreviewRequest{Source: bad, Look: look, Width: 320, Seq: 1}); err == nil {
			t.Errorf("source %q was accepted", bad)
		}
	}
	if p := render(t, s, "sample", look, 320, 2); p.Faces != -1 || p.Width != 320 {
		t.Fatalf("sample: %+v", p)
	}
	first := render(t, s, id, look, 320, 3)
	if _, err := s.SaveEdits(id, media.Edits{Brightness: 0.4}); err != nil {
		t.Fatal(err)
	}
	edited := render(t, s, id, look, 320, 4)
	if edited.SourceRevision == first.SourceRevision || edited.BeforeKey == first.BeforeKey || edited.AfterKey == first.AfterKey {
		t.Fatalf("an edited photo kept its old identity: %+v", edited)
	}
	if _, err := s.RenderStudioPreview(StudioPreviewRequest{Source: id, Look: lookWith(true, "no-such-style", 1, "off"), Width: 320, Seq: 5}); err == nil {
		t.Fatal("unknown style accepted")
	}
	if err := s.TrashMedia(id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenderStudioPreview(StudioPreviewRequest{Source: id, Look: look, Width: 320, Seq: 6}); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("trashed photo: %v", err)
	}
}

// A skin profile that cannot run is reported, and the colour style still applies.
func TestStudioNeverClaimsSkinEnhancementThatDidNotRun(t *testing.T) {
	s, fake, id := studioApp(t)
	look := lookWith(true, "noir-glam", 1, "natural")
	colourOnly := render(t, s, id, lookWith(true, "noir-glam", 1, "off"), 320, 1)

	fake.err = errors.New("inference failed")
	p := render(t, s, id, look, 320, 2)
	if p.Beauty.Applied || p.Beauty.Reason != "beauty_analysis_failed" || !p.Color.Applied || p.AfterKey != colourOnly.AfterKey {
		t.Fatalf("analysis failure: %+v", p)
	}

	s.visionOverride = noFaceAnalyzer{}
	s.visionCache = vision.NewAnalysisCache(1 << 20)
	p = render(t, s, id, look, 320, 3)
	if p.Beauty.Applied || p.Beauty.Reason != "no_face_detected" || p.Faces != 0 || !p.Color.Applied {
		t.Fatalf("no face: %+v", p)
	}
	// the older preview route keeps working for such a photo too
	if _, err := s.enhancementPreviewWithBeauty(context.Background(), id, "noir-glam", 1, 320, look.Beauty); err != nil {
		t.Fatalf("preview of a photo without a face: %v", err)
	}

	// no runtime at all (this platform): reported, and Off keeps working
	s.visionOverride = nil
	s.visionTried, s.visionErr = true, vision.ErrUnavailable
	s.visionCache = vision.NewAnalysisCache(1 << 20)
	p = render(t, s, id, look, 320, 4)
	if p.Beauty.Applied || p.Beauty.Reason != "beauty_unavailable" || !p.Color.Applied {
		t.Fatalf("unavailable: %+v", p)
	}
	if st := s.SkinEnhancementStatus(); st.State != vision.StateUnavailable {
		t.Fatalf("status %+v", st)
	}
	if p := render(t, s, id, lookWith(true, "noir-glam", 1, "off"), 320, 5); p.Beauty.Requested || !p.Color.Applied {
		t.Fatalf("beauty off: %+v", p)
	}
}

type noFaceAnalyzer struct{}

func (noFaceAnalyzer) Analyze(context.Context, image.Image) (vision.Analysis, error) {
	return vision.Analysis{}, nil
}

func TestRecheckRetriesAFailedRuntimeLoad(t *testing.T) {
	s, _, _ := newTestApp(t)
	s.visionTried, s.visionErr = true, errors.New("could not extract the runtime")
	if st := s.SkinEnhancementStatus(); st.State != vision.StateError {
		t.Fatalf("status %+v", st)
	}
	// loading is attempted again; on this platform it ends as "unavailable" or ready
	if st := s.RecheckSkinEnhancement(); st.State == vision.StateError {
		t.Fatalf("recheck did not retry: %+v", st)
	}
}

type blockingAnalyzer struct {
	entered, release chan struct{}
}

func (b blockingAnalyzer) Analyze(ctx context.Context, _ image.Image) (vision.Analysis, error) {
	b.entered <- struct{}{}
	<-b.release
	return vision.Analysis{}, nil
}

// A newer request replaces an older one: the old answer carries no images.
func TestStudioNewerRequestSupersedesOlder(t *testing.T) {
	s, _, id := studioApp(t)
	block := blockingAnalyzer{entered: make(chan struct{}, 1), release: make(chan struct{})}
	s.visionOverride = block
	old := make(chan StudioPreview, 1)
	go func() {
		p, _ := s.RenderStudioPreview(StudioPreviewRequest{Source: id, Look: lookWith(true, "seoul-soft", 0.8, "natural"), Width: 480, Seq: 10})
		old <- p
	}()
	<-block.entered
	newer := render(t, s, id, lookWith(true, "seoul-soft", 0.8, "off"), 480, 11)
	if newer.AfterKey == "" {
		t.Fatal("newer request has no image")
	}
	close(block.release)
	if p := <-old; !p.Superseded || p.AfterKey != "" {
		t.Fatalf("older request: %+v", p)
	}
	// and a request that arrives late is not rendered at all
	late, err := s.RenderStudioPreview(StudioPreviewRequest{Source: id, Look: lookWith(true, "original", 1, "off"), Width: 480, Seq: 3})
	if err != nil || !late.Superseded {
		t.Fatalf("late request: %+v %v", late, err)
	}
}

func TestStudioApplyWritesOnlyTheLookAndRefusesAStaleDraft(t *testing.T) {
	s, _, _ := studioApp(t)
	base := lookOf(s.settings.Get().Enhancement)
	next := lookWith(true, "tokyo-cool", 0.6, "soft")
	st := s.settings.Get()
	st.CountdownSeconds = 7 // an unrelated change made while the studio was open
	st.Enhancement.Guest = guestPolicyFor(enhancement.GuestSelection).Guest
	guest := st.Enhancement.Guest
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplyStudioLook(base, next)
	if err != nil || res.Conflict || !sameLook(res.Saved, next) || res.Settings == nil {
		t.Fatalf("apply: %+v %v", res, err)
	}
	if got := s.settings.Get(); got.CountdownSeconds != 7 || !sameLook(lookOf(got.Enhancement), next) || !reflect.DeepEqual(got.Enhancement.Guest, guest) {
		t.Fatalf("settings after apply: %+v", got.Enhancement)
	}
	// the look has moved on: the same base may not overwrite it
	res, err = s.ApplyStudioLook(base, lookWith(true, "noir-glam", 1, "off"))
	if err != nil || !res.Conflict || !sameLook(res.Saved, next) {
		t.Fatalf("stale draft: %+v %v", res, err)
	}
	if !sameLook(lookOf(s.settings.Get().Enhancement), next) {
		t.Fatal("a refused apply changed the settings")
	}
	if _, err := s.ApplyStudioLook(next, lookWith(true, "no-such-style", 1, "off")); err == nil {
		t.Fatal("invalid look saved")
	}
}

// A booth that never used skin enhancement stores no profile name, and the UI
// sends "off": that is the same look, not a change made elsewhere.
func TestStudioApplyOnUntouchedSettings(t *testing.T) {
	s, _, _ := newTestApp(t)
	base := lookOf(s.settings.Get().Enhancement)
	if base.Beauty.Profile != "" {
		t.Fatalf("fresh settings now name a profile: %q", base.Beauty.Profile)
	}
	base.Beauty.Profile = "off"
	res, err := s.ApplyStudioLook(base, lookWith(true, "tokyo-cool", 0.6, "off"))
	if err != nil || res.Conflict {
		t.Fatalf("apply: %+v %v", res, err)
	}
}

// A running session keeps the look it started with; the next one gets the new look.
func TestStudioApplyDoesNotTouchARunningSession(t *testing.T) {
	s, _, _ := newTestApp(t)
	s.visionOverride = &fakeAnalyzer{}
	connectMock(t, s)
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "seoul-soft", DefaultIntensity: 0.8})
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartShootingWithCount(frameFor(1), "", "", 1); err != nil {
		t.Fatal(err)
	}
	sn := waitShoot(t, s, capture.Review)
	was, _ := s.store.Enhancement(sn.SessionID)
	if _, err := s.ApplyStudioLook(lookOf(s.settings.Get().Enhancement), lookWith(true, "noir-glam", 1, "natural")); err != nil {
		t.Fatal(err)
	}
	if now, _ := s.store.Enhancement(sn.SessionID); now != was {
		t.Fatalf("running session changed: %s", now)
	}
	if err := s.CancelShooting(); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Cancelled)
	if err := s.ResetShooting(); err != nil {
		t.Fatal(err)
	}
	done := shoot(t, s, frameFor(1), 1, []int{0})
	r := record(t, s, done.ResultID)
	if r.PresetID != "noir-glam" || !r.BeautyApplied || r.AnalysisRecipe != canonicalVersion || r.Compatibility != "" {
		t.Fatalf("next session: %+v", r)
	}
	raw, _ := s.store.Enhancement(done.SessionID)
	if snap, _ := enhancement.ParseSnapshot(raw); snap.AnalysisRecipe != canonicalVersion || snap.BeautyModel == nil {
		t.Fatalf("snapshot does not pin the analysis: %s", raw)
	}
}

// Re-rendering an older session never silently uses a different analysis recipe.
func TestOlderSnapshotsAreReRenderedExplicitly(t *testing.T) {
	s, _, _ := newTestApp(t)
	s.visionOverride = &fakeAnalyzer{}
	connectMock(t, s)
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "seoul-soft", DefaultIntensity: 0.8, Beauty: beautyOf("natural")})
	done := shoot(t, s, frameFor(1), 1, []int{0})
	original := record(t, s, done.ResultID)
	raw, _ := s.store.Enhancement(done.SessionID)
	base, err := enhancement.ParseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	tpl := *s.tpl.Get(frameFor(1))
	for _, c := range []struct {
		name                    string
		edit                    func(*enhancement.Snapshot)
		beauty                  bool
		fallback, compatibility string
	}{
		{"same build", func(*enhancement.Snapshot) {}, true, "", ""},
		{"PE-3.0 snapshot without a recorded recipe", func(x *enhancement.Snapshot) { x.AnalysisRecipe = "" }, true, "", ""},
		{"older preprocessing", func(x *enhancement.Snapshot) {
			m := *x.BeautyModel
			m.Preprocessing = "blazeface-letterbox-v1+selfie-square-v1"
			x.BeautyModel = &m
		}, false, "beauty_model_unavailable", ""},
		{"unknown analysis recipe", func(x *enhancement.Snapshot) { x.AnalysisRecipe = "canon9" }, false, "beauty_analysis_recipe_unavailable", ""},
		{"older engine", func(x *enhancement.Snapshot) { x.Engine = "pe2.2" }, false, "beauty_processing_version_unavailable", "processing_version_differs"},
		{"no engine recorded", func(x *enhancement.Snapshot) { x.Engine, x.Beauty = "", enhancement.BeautyConfig{} }, false, "", "processing_version_unrecorded"},
		{"unpinned models", func(x *enhancement.Snapshot) { x.BeautyModel, x.AnalysisRecipe = nil, "" }, true, "", "analysis_recipe_unrecorded"},
	} {
		snap := base
		c.edit(&snap)
		if err := s.store.SetEnhancement(done.SessionID, snap.String()); err != nil {
			t.Fatal(err)
		}
		_, applied, err := s.sessionPhotos(done.SessionID, tpl)
		if err != nil {
			t.Fatal(err)
		}
		r := parseRecord(t, applied)
		if r.BeautyApplied != c.beauty || r.BeautyFallback != c.fallback || r.Compatibility != c.compatibility {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
	if again := record(t, s, done.ResultID); again.String() != original.String() {
		t.Fatal("the stored composition's record changed")
	}
}

func TestStudioAnalysisAndMediaRoutes(t *testing.T) {
	s, fake, id := studioApp(t)
	a, err := s.AnalyzeStudioSource(id)
	if err != nil || len(a.Faces) != 1 || a.Cached || a.SourceRevision == "" {
		t.Fatalf("analysis %+v %v", a, err)
	}
	f := a.Faces[0]
	if f.X < 0.24 || f.X > 0.26 || f.W < 0.49 || f.W > 0.51 || a.SkinCoverage < 0.2 || a.SkinCoverage > 0.3 {
		t.Fatalf("geometry %+v coverage %v", f, a.SkinCoverage)
	}
	if again, _ := s.AnalyzeStudioSource(id); !again.Cached || fake.calls() != 1 {
		t.Fatalf("analysis was repeated: %+v, %d calls", again, fake.calls())
	}
	p := render(t, s, id, lookWith(true, "seoul-soft", 0.8, "natural"), 320, 1)
	if fake.calls() != 1 || p.Faces != 1 {
		t.Fatalf("rendering analysed again: %d", fake.calls())
	}

	get := func(path string) (int, []byte, http.Header) {
		r, err := http.Get(s.httpd.base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, b, r.Header
	}
	tok := "&t=" + s.httpd.token
	for _, path := range []string{"/enhance/result?key=" + p.AfterKey, "/enhance/overlay?src=" + id + "&layer=mask"} {
		if code, _, _ := get(path); code != http.StatusForbidden {
			t.Errorf("%s without a token: %d", path, code)
		}
		code, body, h := get(path + tok)
		if code != http.StatusOK || len(body) == 0 || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %q", path, code, h.Get("Cache-Control"))
		}
	}
	_, body, _ := get("/enhance/overlay?src=" + id + "&layer=mask" + tok)
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, alpha := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA(); alpha == 0 {
		t.Fatal("the mask overlay is empty over the face")
	}
	if code, _, _ := get("/enhance/overlay?src=" + id + "&layer=identity" + tok); code != http.StatusBadRequest {
		t.Errorf("unknown layer: %d", code)
	}
	if code, _, _ := get("/enhance/result?key=nope" + tok); code != http.StatusNotFound {
		t.Errorf("unknown key: %d", code)
	}
	_, _, h := get("/enhance/preview?preset=original&w=160&src=" + id + tok)
	if h.Get("Cache-Control") != "no-store" {
		t.Errorf("a browser may keep a preview across an edit: %q", h.Get("Cache-Control"))
	}
}

func parseRecord(t *testing.T, raw string) enhancementRecord {
	t.Helper()
	var r enhancementRecord
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	return r
}
