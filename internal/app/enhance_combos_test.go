package app

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// fakeAnalyzer stands in for the Windows-only LiteRT runtime so the preview and
// print plumbing is exercised on every platform. It reports one face over the
// middle of any image and a soft skin mask covering that face. The real model
// behaviour is covered by the Windows inference tests.
type fakeAnalyzer struct {
	mu     sync.Mutex
	bounds []image.Rectangle
	err    error
}

func (f *fakeAnalyzer) Analyze(_ context.Context, src image.Image) (vision.Analysis, error) {
	f.mu.Lock()
	f.bounds = append(f.bounds, src.Bounds())
	f.mu.Unlock()
	if f.err != nil {
		return vision.Analysis{}, f.err
	}
	b := src.Bounds()
	face := image.Rect(b.Min.X+b.Dx()/4, b.Min.Y+b.Dy()/4, b.Min.X+b.Dx()*3/4, b.Min.Y+b.Dy()*3/4)
	mask := image.NewGray(b)
	for y := face.Min.Y; y < face.Max.Y; y++ {
		for x := face.Min.X; x < face.Max.X; x++ {
			mask.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	return vision.Analysis{Faces: []vision.Face{{Bounds: face, Confidence: 0.9}}, SkinMask: mask}, nil
}

func (f *fakeAnalyzer) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bounds)
}

func nrgba(t *testing.T, data []byte) *image.NRGBA {
	t.Helper()
	img, err := media.Decode(data)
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

func meanDiff(a, b *image.NRGBA) float64 {
	if a.Bounds() != b.Bounds() {
		return math.Inf(1)
	}
	var sum float64
	for i := range a.Pix {
		sum += math.Abs(float64(a.Pix[i]) - float64(b.Pix[i]))
	}
	return sum / float64(len(a.Pix))
}

// The seven effective-configuration combinations the operator can reach. For
// each, the preview must show what a session would produce, and the print path
// must record the same intent. Colour and beauty are independent.
func TestColourAndBeautyCombinationsAgreeBetweenPreviewAndPrint(t *testing.T) {
	s, _, _ := newTestApp(t)
	fake := &fakeAnalyzer{}
	s.visionOverride = fake
	connectMock(t, s)
	done := shoot(t, s, frameFor(1), 1, []int{0})
	src := photosOf(t, s, done.SessionID)[0].ID
	ctx := context.Background()

	natural, _ := enhancement.BeautyProfile("natural")
	soft, _ := enhancement.BeautyProfile("soft")
	off, _ := enhancement.BeautyProfile("off")

	preview := func(preset string, intensity float64, b enhancement.BeautyConfig) *image.NRGBA {
		t.Helper()
		data, err := s.enhancementPreviewWithBeauty(ctx, src, preset, intensity, 400, b)
		if err != nil {
			t.Fatalf("preview %s/%v/%s: %v", preset, intensity, b.Profile, err)
		}
		return nrgba(t, data)
	}

	original := preview("original", 1, enhancement.BeautyConfig{})
	// 1. Original + Beauty Off: byte-for-byte the colour-only original.
	if d := meanDiff(original, preview("original", 1, off)); d != 0 {
		t.Fatalf("Original + Beauty Off must equal Original, difference %.3f", d)
	}
	// 2, 3. Original + Natural / Soft: beauty alone must change the photo, and differently.
	origNatural, origSoft := preview("original", 1, natural), preview("original", 1, soft)
	if d := meanDiff(original, origNatural); d < 0.02 {
		t.Fatalf("Original + Natural did not apply beauty (difference %.4f)", d)
	}
	if d := meanDiff(origNatural, origSoft); d < 0.01 {
		t.Fatalf("Natural and Soft are indistinguishable with Original colour (difference %.4f)", d)
	}
	// 4. disabled colour is not a precondition for beauty (the style is ignored when off).
	// 5. zero colour intensity + beauty: still beauty-only.
	zero := preview("seoul-soft", 0, natural)
	if d := meanDiff(origNatural, zero); d > 0.001 {
		t.Fatalf("zero colour intensity + Natural must equal Original + Natural, difference %.4f", d)
	}
	// 6. colour + Beauty Off: colour only (and the analyzer is not needed).
	before := fake.calls()
	colourOnly := preview("seoul-soft", 0.9, off)
	if fake.calls() != before {
		t.Fatal("colour-only preview ran facial analysis")
	}
	if d := meanDiff(original, colourOnly); d < 2 {
		t.Fatalf("colour + Beauty Off did not apply colour (difference %.3f)", d)
	}
	// 7. colour + beauty: differs from both parts.
	both := preview("seoul-soft", 0.9, natural)
	if meanDiff(both, colourOnly) < 0.01 || meanDiff(both, origNatural) < 2 {
		t.Fatal("colour + Natural must combine both effects")
	}

	// Print path: the same combinations, recorded against real sessions.
	for _, tc := range []struct {
		name          string
		cfg           settings.Enhancement
		wantApplied   bool
		wantBeauty    bool
		wantPresetOff bool
	}{
		{"original + beauty off", settings.Enhancement{Enabled: true, DefaultPresetID: "original", DefaultIntensity: 1, Beauty: off}, false, false, true},
		{"original + natural", settings.Enhancement{Enabled: true, DefaultPresetID: "original", DefaultIntensity: 1, Beauty: natural}, true, true, true},
		{"original + soft", settings.Enhancement{Enabled: true, DefaultPresetID: "original", DefaultIntensity: 1, Beauty: soft}, true, true, true},
		{"colour disabled + natural", settings.Enhancement{Enabled: false, DefaultPresetID: "seoul-soft", DefaultIntensity: 0.9, Beauty: natural}, true, true, true},
		{"zero intensity + natural", settings.Enhancement{Enabled: true, DefaultPresetID: "seoul-soft", DefaultIntensity: 0, Beauty: natural}, true, true, false},
		{"colour + beauty off", settings.Enhancement{Enabled: true, DefaultPresetID: "seoul-soft", DefaultIntensity: 0.9, Beauty: off}, true, false, false},
		{"colour + natural", settings.Enhancement{Enabled: true, DefaultPresetID: "seoul-soft", DefaultIntensity: 0.9, Beauty: natural}, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setEnhancement(t, s, tc.cfg)
			d := shoot(t, s, frameFor(1), 1, []int{0})
			r := record(t, s, d.ResultID)
			if r.Applied != tc.wantApplied || r.BeautyApplied != tc.wantBeauty {
				t.Fatalf("applied=%v beauty=%v, want applied=%v beauty=%v (%+v)", r.Applied, r.BeautyApplied, tc.wantApplied, tc.wantBeauty, r)
			}
			if r.BeautyFallback != "" || (tc.wantBeauty && r.BeautyModel == nil) {
				t.Fatalf("unexpected fallback or missing model identity: %+v", r)
			}
		})
	}
}

// One photograph is analysed once, whatever the preview width and whether the
// request is a preview or the final render. Small faces are therefore judged on
// the same canonical image everywhere.
func TestAnalysisIsSharedAcrossPreviewSizesAndPrint(t *testing.T) {
	s, _, _ := newTestApp(t)
	fake := &fakeAnalyzer{}
	s.visionOverride = fake
	connectMock(t, s)
	natural, _ := enhancement.BeautyProfile("natural")
	setEnhancement(t, s, settings.Enhancement{Enabled: true, DefaultPresetID: "seoul-soft", DefaultIntensity: 0.8, Beauty: natural})
	done := shoot(t, s, frameFor(1), 1, []int{0})
	if fake.calls() != 1 {
		t.Fatalf("print render analysed %d times, want 1", fake.calls())
	}
	src := photosOf(t, s, done.SessionID)[0].ID
	for _, w := range []int{160, 320, 640, 1000} {
		if _, err := s.enhancementPreviewWithBeauty(context.Background(), src, "seoul-soft", 0.8, w, natural); err != nil {
			t.Fatal(err)
		}
	}
	if fake.calls() != 1 {
		t.Fatalf("previews at four widths re-analysed the photo (%d analyses)", fake.calls())
	}
	b := fake.bounds[0]
	if b.Dx() > canonicalAnalysisSide || b.Dy() > canonicalAnalysisSide {
		t.Fatalf("analysis ran on %v, larger than the canonical %d", b, canonicalAnalysisSide)
	}
}

// "latest" is resolved to one fixed media ID by the API; a newer capture does
// not change what a held source points to, and unknown / trashed ids are typed.
func TestPreviewSourceIsPinnedAndErrorsAreTyped(t *testing.T) {
	s, _, _ := newTestApp(t)
	s.visionOverride = &fakeAnalyzer{}
	connectMock(t, s)
	if _, err := s.ResolveEnhancementSource("latest"); !errors.Is(err, ErrPreviewSourceNotFound) {
		t.Fatalf("empty library: %v", err)
	}
	first := shoot(t, s, frameFor(1), 1, []int{0})
	a, err := s.ResolveEnhancementSource("latest")
	if err != nil || a.Kind != "photo" || a.ID != photosOf(t, s, first.SessionID)[0].ID {
		t.Fatalf("resolve latest: %+v %v", a, err)
	}
	second := shoot(t, s, frameFor(1), 1, []int{0})
	b, _ := s.ResolveEnhancementSource("latest")
	if b.ID == a.ID || b.ID != photosOf(t, s, second.SessionID)[0].ID {
		t.Fatalf("latest did not move to the newer capture: %+v %+v", a, b)
	}
	if got, err := s.ResolveEnhancementSource(a.ID); err != nil || got.ID != a.ID {
		t.Fatalf("a fixed id must resolve to itself: %+v %v", got, err)
	}
	if sample, err := s.ResolveEnhancementSource("sample"); err != nil || sample.Kind != "sample" {
		t.Fatalf("sample: %+v %v", sample, err)
	}
	list, err := s.ListEnhancementSources(10)
	if err != nil || len(list) != 3 || list[0].Kind != "sample" || list[1].ID != b.ID {
		t.Fatalf("source list: %+v %v", list, err)
	}

	ctx := context.Background()
	if _, err := s.enhancementPreviewWithBeauty(ctx, "no-such-media", "original", 1, 300, enhancement.BeautyConfig{}); !errors.Is(err, ErrPreviewSourceNotFound) {
		t.Fatalf("unknown media: %v", err)
	}
	if _, err := s.enhancementPreviewWithBeauty(ctx, a.ID, "no-such-style", 1, 300, enhancement.BeautyConfig{}); !errors.Is(err, ErrPreviewBadRequest) {
		t.Fatalf("unknown style: %v", err)
	}
	bad := enhancement.BeautyConfig{Enabled: true, Smoothing: 7}
	if _, err := s.enhancementPreviewWithBeauty(ctx, a.ID, "original", 1, 300, bad); !errors.Is(err, ErrPreviewBadRequest) {
		t.Fatalf("out-of-range beauty: %v", err)
	}
	natural, _ := enhancement.BeautyProfile("natural")
	s.visionOverride = &fakeAnalyzer{err: errors.New("runtime exploded")}
	if _, err := s.enhancementPreviewWithBeauty(ctx, a.ID, "original", 1, 300, natural); !errors.Is(err, ErrPreviewUnavailable) {
		t.Fatalf("analysis failure must be reported as unavailable: %v", err)
	}
	for err, want := range map[error]int{
		ErrPreviewBadRequest: http.StatusBadRequest, ErrPreviewSourceNotFound: http.StatusNotFound,
		ErrPreviewUnavailable: http.StatusServiceUnavailable, context.DeadlineExceeded: http.StatusGatewayTimeout,
		errors.New("boom"): http.StatusInternalServerError,
	} {
		if got, _ := previewErrorStatus(err); got != want {
			t.Errorf("%v -> %d, want %d", err, got, want)
		}
	}
}

// The preview cache identity follows the content that is rendered. Re-editing a
// photo in place (same media id, same path) must not serve the old preview.
func TestPreviewCacheFollowsEditedContent(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	done := shoot(t, s, frameFor(1), 1, []int{0})
	m := photosOf(t, s, done.SessionID)[0]
	ctx := context.Background()
	before, err := s.enhancementPreview(ctx, m.ID, "original", 1, 300)
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.store.FilePath(m.ID, "edited")
	if err != nil {
		t.Fatal(err)
	}
	// replace the rendition with different content at the same path
	img := image.NewNRGBA(image.Rect(0, 0, 600, 400))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 200, 40, 40, 255
	}
	data, err := media.EncodeJPEG(img, 90)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := s.enhancementPreview(ctx, m.ID, "original", 1, 300)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) == string(after) {
		t.Fatal("an edited photo was served from the preview cache entry of its previous content")
	}
}
