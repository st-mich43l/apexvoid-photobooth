package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// guestPolicyFor is a policy with a colour look, a combined look and a
// beauty-only look.
func guestPolicyFor(mode string) settings.Enhancement {
	return settings.Enhancement{
		DefaultPresetID: "seoul-soft", DefaultIntensity: 0.8,
		Guest: settings.GuestPolicy{Mode: mode, AllowOriginal: true, ShowEnhancedThumbnails: true, DefaultLookID: "warm",
			Looks: []settings.GuestLook{
				{ID: "warm", Name: "Warm", PresetID: "seoul-soft", Intensity: 0.9, Beauty: "off"},
				{ID: "noir", PresetID: "noir-glam", Intensity: 1, Beauty: "natural"},
				{ID: "skin", PresetID: "original", Intensity: 1, Beauty: "soft"},
				{ID: "gone", PresetID: "no-such-style", Intensity: 1, Beauty: "off"},
			}},
	}
}

func guestApp(t *testing.T, mode string) *Service {
	t.Helper()
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	s.visionOverride = &fakeAnalyzer{}
	st := s.settings.Get()
	st.Shots = 4
	st.Enhancement = guestPolicyFor(mode)
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	return s
}

// guestReview starts a guest session for a three-photo frame and waits for review.
func guestReview(t *testing.T, s *Service, look string) capture.Snapshot {
	t.Helper()
	_ = s.StartPreview()
	if err := s.StartGuestShooting(frameFor(3), "", "", look); err != nil {
		t.Fatal(err)
	}
	return waitShoot(t, s, capture.Review)
}

func guestGet(t *testing.T, s *Service, path string, q url.Values) (int, []byte) {
	t.Helper()
	b := s.Bootstrap()
	q.Set("t", b.MediaToken)
	res, err := http.Get(b.MediaBase + path + "?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("guest pictures must not be cached by the web view: %q", cc)
	}
	return res.StatusCode, data
}

func photoQuery(session, mediaID string, revision int) url.Values {
	return url.Values{"session": {session}, "media": {mediaID}, "rev": {strconv.Itoa(revision)}, "w": {"480"}}
}

func lookIDs(looks []GuestLookView) []string {
	var out []string
	for _, l := range looks {
		out = append(out, l.ID)
	}
	return out
}

func TestGuestChoiceIsOffByDefault(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	if o := s.GuestEnhancementOptions(); o.Mode != enhancement.GuestLocked || len(o.Looks) != 0 {
		t.Fatalf("default must be operator locked with nothing to choose: %+v", o)
	}
	_ = s.StartPreview()
	if err := s.StartGuestShooting(frameFor(1), "", "", "original"); err == nil {
		t.Fatal("a direct call must not enable guest choice")
	}
	if err := s.StartShooting(frameFor(1), "", ""); err != nil {
		t.Fatal(err)
	}
	rv := waitShoot(t, s, capture.Review)
	if v, err := s.SessionEnhancement(rv.SessionID); err != nil || v.Mode != enhancement.GuestLocked || len(v.Looks) != 0 {
		t.Fatalf("an operator session offers nothing: %+v %v", v, err)
	}
	if _, err := s.SetSessionLook(rv.SessionID, "original", 0); err == nil {
		t.Fatal("an operator session's look cannot be changed")
	}
	if _, err := s.GenerateCompositionPreview(rv.SessionID, 0, []int{0}); err == nil {
		t.Fatal("no guest preview for an operator session")
	}
	if code, _ := guestGet(t, s, "/guest/photo", photoQuery(rv.SessionID, rv.Taken[0].MediaID, 0)); code != http.StatusForbidden {
		t.Fatalf("guest photo of an operator session: %d", code)
	}
	if code, _ := guestGet(t, s, "/guest/card", url.Values{"look": {"original"}}); code != http.StatusForbidden {
		t.Fatalf("guest card with guest choice off: %d", code)
	}
}

func TestGuestSelectionOffersOnlyApprovedLooksAndFreezesThem(t *testing.T) {
	s := guestApp(t, enhancement.GuestSelection)
	o := s.GuestEnhancementOptions()
	if o.Mode != enhancement.GuestSelection || o.DefaultLookID != "warm" || !slices.Equal(lookIDs(o.Looks), []string{"original", "warm", "noir", "skin"}) {
		t.Fatalf("options: %+v", o)
	}
	_ = s.StartPreview()
	for _, bad := range []string{"gone", "mono", "../x"} {
		if err := s.StartGuestShooting(frameFor(3), "", "", bad); err == nil {
			t.Fatalf("look %q must be refused", bad)
		}
	}
	before := s.settings.Get().Enhancement
	rv := guestReview(t, s, "noir")

	// the operator changes everything mid-session; the guest's session does not move
	st := s.settings.Get()
	st.Enhancement.Guest.Mode = enhancement.GuestLocked
	st.Enhancement.Guest.Looks = nil
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	v, err := s.SessionEnhancement(rv.SessionID)
	if err != nil || v.Mode != enhancement.GuestSelection || v.LookID != "noir" || v.Revision != 1 || v.CanChange || !v.Processed {
		t.Fatalf("frozen session choice: %+v %v", v, err)
	}
	if _, err := s.SetSessionLook(rv.SessionID, "warm", 1); err == nil {
		t.Fatal("selection mode fixes the look once shooting starts")
	}
	if code, data := guestGet(t, s, "/guest/photo", photoQuery(rv.SessionID, rv.Taken[0].MediaID, 1)); code != 200 || len(data) == 0 {
		t.Fatalf("own photo with the frozen look: %d", code)
	}
	if err := s.AcceptSelectedPhotos([]int{0, 1, 2}); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	rec := record(t, s, done.ResultID)
	if !rec.Applied || rec.PresetID != "noir-glam" || !rec.BeautyApplied || rec.BeautyProfile != "natural" {
		t.Fatalf("the chosen look must be what was rendered: %+v", rec)
	}
	if before.DefaultPresetID != "seoul-soft" || s.settings.Get().Enhancement.DefaultPresetID != "seoul-soft" || s.settings.Get().Enhancement.Enabled {
		t.Fatal("a guest's choice must never change the operator's settings")
	}
}

func TestGuestFlexibleChangePreviewAndApproval(t *testing.T) {
	s := guestApp(t, enhancement.GuestFlexible)
	rv := guestReview(t, s, "") // "" = the configured default
	v, err := s.SessionEnhancement(rv.SessionID)
	if err != nil || v.LookID != "warm" || !v.CanChange || v.Revision != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	originals := map[string][]byte{}
	for _, sh := range rv.Taken {
		originals[sh.MediaID] = fileBytes(t, s, sh.MediaID, "original")
	}
	order := []int{2, 0, 3}

	first, err := s.GenerateCompositionPreview(rv.SessionID, 1, order)
	if err != nil || first.Status != "applied" || first.Key == "" {
		t.Fatalf("preview: %+v %v", first, err)
	}
	// a preview saves, selects and discards nothing
	if sn := s.ShootState(); sn.State != capture.Review || len(sn.Taken) != 4 || sn.ResultID != "" {
		t.Fatalf("preview must not finalize: %+v", sn)
	}
	if n, err := s.countPhotos(rv.SessionID); err != nil || n != 4 {
		t.Fatalf("candidates must all remain: %d %v", n, err)
	}
	q := url.Values{"session": {rv.SessionID}, "key": {first.Key}}
	code, warmBytes := guestGet(t, s, "/guest/composition", q)
	if code != 200 {
		t.Fatalf("draft: %d", code)
	}

	// change the look: old preview and old revision are dead
	v, err = s.SetSessionLook(rv.SessionID, "noir", 1)
	if err != nil || v.LookID != "noir" || v.Revision != 2 {
		t.Fatalf("change: %+v %v", v, err)
	}
	if _, err := s.SetSessionLook(rv.SessionID, "warm", 1); err == nil {
		t.Fatal("a stale change must be refused")
	}
	if err := s.ConfirmComposition(rv.SessionID, 1, first.Key); err == nil {
		t.Fatal("an outdated preview must not be confirmable")
	}
	if code, _ := guestGet(t, s, "/guest/composition", q); code != http.StatusConflict {
		t.Fatalf("old draft: %d", code)
	}
	if code, _ := guestGet(t, s, "/guest/photo", photoQuery(rv.SessionID, rv.Taken[0].MediaID, 1)); code != http.StatusConflict {
		t.Fatalf("old revision: %d", code)
	}
	if _, err := s.GenerateCompositionPreview(rv.SessionID, 1, order); err == nil {
		t.Fatal("a preview for an old revision must be refused")
	}
	for name, bad := range map[string][]int{"too few": {0, 1}, "duplicate": {0, 0, 1}, "unknown": {0, 1, 9}} {
		if _, err := s.GenerateCompositionPreview(rv.SessionID, 2, bad); err == nil {
			t.Fatalf("%s selection", name)
		}
	}

	second, err := s.GenerateCompositionPreview(rv.SessionID, 2, order)
	if err != nil {
		t.Fatal(err)
	}
	code, approved := guestGet(t, s, "/guest/composition", url.Values{"session": {rv.SessionID}, "key": {second.Key}})
	if code != 200 || bytes.Equal(approved, warmBytes) {
		t.Fatalf("the preview must follow the new look: %d", code)
	}
	if err := s.ConfirmComposition(rv.SessionID, 2, second.Key); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	if done.ResultID == "" || done.Warning != "" {
		t.Fatalf("%+v", done)
	}
	if !bytes.Equal(fileBytes(t, s, done.ResultID, "original"), approved) {
		t.Fatal("the saved composition must be byte for byte the approved one")
	}
	photos := photosOf(t, s, rv.SessionID)
	slices.SortFunc(photos, func(a, b sessions.Media) int { return a.Slot - b.Slot })
	for i, m := range photos {
		want := rv.Taken[order[i]].MediaID
		if m.ID != want || !bytes.Equal(fileBytes(t, s, m.ID, "original"), originals[m.ID]) {
			t.Fatalf("selection order / untouched originals: %d %s want %s", i, m.ID, want)
		}
	}
	snap, err := s.sessionSnapshot(rv.SessionID)
	if err != nil || snap.Guest == nil || !snap.Guest.Approved || snap.Guest.LookID != "noir" || snap.PresetID != "noir-glam" {
		t.Fatalf("approval record: %+v %v", snap.Guest, err)
	}
	if err := s.ConfirmComposition(rv.SessionID, 2, second.Key); err == nil {
		t.Fatal("a second confirm must be refused")
	}
	if _, err := s.SetSessionLook(rv.SessionID, "warm", 2); err == nil {
		t.Fatal("a finished session's look must not change")
	}
	// the approved image does not depend on anything configured later
	st := s.settings.Get()
	st.Enhancement.Guest.Looks = nil
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	m, err := s.ComposeSession(rv.SessionID, frameFor(3), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fileBytes(t, s, m.ID, "original"), approved) {
		t.Fatal("re-composing the same frame must reproduce the approved look")
	}
}

func TestGuestCannotReachAnotherSession(t *testing.T) {
	s := guestApp(t, enhancement.GuestFlexible)
	first := guestReview(t, s, "warm")
	draft, err := s.GenerateCompositionPreview(first.SessionID, 1, []int{0, 1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmComposition(first.SessionID, 1, draft.Key); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Completed)
	old := photosOf(t, s, first.SessionID)[0]
	s.thumbs.keep("") // nothing queued may refill the cache after this point
	check := func(stage string, wantCurrent bool, session string) {
		t.Helper()
		for name, q := range map[string]url.Values{
			"old session":                   photoQuery(first.SessionID, old.ID, 1),
			"old photo via current session": photoQuery(session, old.ID, 1),
		} {
			if code, _ := guestGet(t, s, "/guest/photo", q); code != http.StatusForbidden {
				t.Fatalf("%s: %s: %d", stage, name, code)
			}
		}
		if code, _ := guestGet(t, s, "/guest/composition", url.Values{"session": {first.SessionID}, "key": {draft.Key}}); code != http.StatusForbidden {
			t.Fatalf("%s: old composition: %d", stage, code)
		}
		if _, err := s.SessionEnhancement(first.SessionID); err == nil {
			t.Fatalf("%s: old session state must not be readable", stage)
		}
	}
	if n := s.guestCache.Stats().Entries; n != 0 {
		t.Fatalf("the finished guest's thumbnails must be dropped from memory: %d", n)
	}
	check("result screen", false, first.SessionID)
	if err := s.ResetShooting(); err != nil {
		t.Fatal(err)
	}
	check("idle", false, "")

	// the next guest starts from the default, and cannot see the previous one
	second := guestReview(t, s, "")
	if second.SessionID == first.SessionID {
		t.Fatal("a new session is expected")
	}
	check("next guest", true, second.SessionID)
	if v, err := s.SessionEnhancement(second.SessionID); err != nil || v.LookID != "warm" || v.Revision != 1 {
		t.Fatalf("every session starts at the default: %+v %v", v, err)
	}
	if err := s.ConfirmComposition(second.SessionID, 1, draft.Key); err == nil {
		t.Fatal("the previous guest's preview must not be usable")
	}
	// without the per-run token nothing is served
	res, err := http.Get(s.Bootstrap().MediaBase + "/guest/photo?" + photoQuery(second.SessionID, second.Taken[0].MediaID, 1).Encode())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("no token: %d", res.StatusCode)
	}
}

func TestGuestOriginalAndBeautyOnly(t *testing.T) {
	s := guestApp(t, enhancement.GuestSelection)
	rv := guestReview(t, s, enhancement.OriginalLookID)
	v, _ := s.SessionEnhancement(rv.SessionID)
	if v.Processed {
		t.Fatal("Original applies neither colour nor skin enhancement")
	}
	p, err := s.GenerateCompositionPreview(rv.SessionID, 1, []int{0, 1, 2})
	if err != nil || p.Status != "original" {
		t.Fatalf("%+v %v", p, err)
	}
	if err := s.ConfirmComposition(rv.SessionID, 1, p.Key); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	if !bytes.Equal(fileBytes(t, s, done.ResultID, "original"), unenhancedRender(t, s, done.SessionID)) {
		t.Fatal("Original must equal the unprocessed composition")
	}
	if err := s.ResetShooting(); err != nil {
		t.Fatal(err)
	}

	rv = guestReview(t, s, "skin")
	p, err = s.GenerateCompositionPreview(rv.SessionID, 1, []int{0, 1, 2})
	if err != nil || p.Status != "applied" {
		t.Fatalf("beauty only: %+v %v", p, err)
	}
	if err := s.ConfirmComposition(rv.SessionID, 1, p.Key); err != nil {
		t.Fatal(err)
	}
	done = waitShoot(t, s, capture.Completed)
	if r := record(t, s, done.ResultID); !r.BeautyApplied || r.BeautyProfile != "soft" {
		t.Fatalf("%+v", r)
	}
	// a guest session pins its analysis like any other, so Gallery has no compatibility note
	raw, err := s.store.Enhancement(done.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snap, err := enhancement.ParseSnapshot(raw); err != nil || snap.AnalysisRecipe != canonicalVersion {
		t.Fatalf("%+v %v", snap, err)
	}
	if r := record(t, s, done.ResultID); r.Compatibility != "" {
		t.Fatalf("%+v", r)
	}
}

func TestGuestSkinRuntimeFailureIsReportedNeverClaimed(t *testing.T) {
	s := guestApp(t, enhancement.GuestSelection)
	s.visionOverride = &fakeAnalyzer{err: errors.New("runtime exploded")}

	rv := guestReview(t, s, "noir") // colour + skin
	if code, _ := guestGet(t, s, "/guest/photo", photoQuery(rv.SessionID, rv.Taken[0].MediaID, 1)); code != http.StatusServiceUnavailable {
		t.Fatalf("a thumbnail that cannot be made says so: %d", code)
	}
	p, err := s.GenerateCompositionPreview(rv.SessionID, 1, []int{0, 1, 2})
	if err != nil || p.Status != "color_only" {
		t.Fatalf("%+v %v", p, err)
	}
	if err := s.ConfirmComposition(rv.SessionID, 1, p.Key); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	if r := record(t, s, done.ResultID); r.BeautyApplied || !r.Applied || r.BeautyFallback == "" {
		t.Fatalf("%+v", r)
	}
	if err := s.ResetShooting(); err != nil {
		t.Fatal(err)
	}

	rv = guestReview(t, s, "skin") // skin only: nothing is left to apply
	p, err = s.GenerateCompositionPreview(rv.SessionID, 1, []int{0, 1, 2})
	if err != nil || p.Status != "unprocessed" {
		t.Fatalf("%+v %v", p, err)
	}
}

// Without the skin runtime a skin-only look is not offered and a combined look
// is offered, and labelled, as colour only.
func TestGuestLooksWithoutSkinRuntime(t *testing.T) {
	s := guestApp(t, enhancement.GuestSelection)
	s.visionOverride = nil
	s.visionTried, s.visionErr = true, errors.New("runtime not bundled")
	o := s.GuestEnhancementOptions()
	if !slices.Equal(lookIDs(o.Looks), []string{"original", "warm", "noir"}) || !o.Looks[2].Limited {
		t.Fatalf("%+v", o.Looks)
	}
	rv := guestReview(t, s, "noir")
	p, err := s.GenerateCompositionPreview(rv.SessionID, 1, []int{0, 1, 2})
	if err != nil || p.Status != "color_only" {
		t.Fatalf("%+v %v", p, err)
	}
}

// A change of frame after the preview makes the preview unusable.
func TestGuestPreviewFollowsTheFrame(t *testing.T) {
	s := guestApp(t, enhancement.GuestFlexible)
	rv := guestReview(t, s, "warm")
	p, err := s.GenerateCompositionPreview(rv.SessionID, 1, []int{0, 1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSessionFrame(rv.SessionID, "rose-pink.strip3", "", "", false); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmComposition(rv.SessionID, 1, p.Key); err == nil {
		t.Fatal("the guest approved a different frame")
	}
	if sn := s.ShootState(); sn.State != capture.Review || len(sn.Taken) != 4 {
		t.Fatalf("%+v", sn)
	}
}

func TestGuestCardsUseTheSampleNeverACustomerPhoto(t *testing.T) {
	s := guestApp(t, enhancement.GuestSelection)
	// a previous customer's photo is in the library
	guestReview(t, s, "warm")
	if err := s.AcceptSelectedPhotos([]int{0, 1, 2}); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Completed)
	if err := s.ResetShooting(); err != nil {
		t.Fatal(err)
	}
	card := func() []byte {
		code, data := guestGet(t, s, "/guest/card", url.Values{"look": {"original"}, "w": {"360"}, "src": {"latest"}})
		if code != 200 {
			t.Fatalf("card: %d", code)
		}
		return data
	}
	illustration := card()
	want, err := s.renderPreview(context.Background(), s.enhCache, sampleCanonical(), "", enhancement.Disabled(), enhancement.Seed("sample"), 360)
	if err != nil || !bytes.Equal(illustration, want) {
		t.Fatalf("the default card is the built-in illustration: %v", err)
	}
	if code, _ := guestGet(t, s, "/guest/card", url.Values{"look": {"gone"}}); code != http.StatusForbidden {
		t.Fatalf("unapproved look: %d", code)
	}

	img := image.NewNRGBA(image.Rect(0, 0, 1800, 2400))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 190, 140, 120, 255
	}
	jpg, err := media.EncodeJPEG(img, 90)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ImportGuestSample(base64.StdEncoding.EncodeToString(jpg)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.GuestSampleStatus(), "portrait-") || bytes.Equal(card(), illustration) {
		t.Fatal("the imported portrait must be used")
	}
	if got := s.guestSample().Image.Bounds(); got.Dy() > canonicalAnalysisSide {
		t.Fatalf("the sample is reduced on import: %v", got)
	}
	if err := s.ImportGuestSample("bm90IGFuIGltYWdl"); err == nil {
		t.Fatal("not an image")
	}
	if err := s.RemoveGuestSample(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(card(), illustration) {
		t.Fatal("removing the portrait restores the illustration")
	}
}

// The real analyzer returns no mask at all for a picture without a face. That
// picture keeps its colour; it is not a failure of the skin runtime.
type facelessAnalyzer struct{}

func (facelessAnalyzer) Analyze(context.Context, image.Image) (vision.Analysis, error) {
	return vision.Analysis{}, nil
}

func TestGuestPhotosWithoutAFaceKeepTheColour(t *testing.T) {
	s := guestApp(t, enhancement.GuestSelection)
	s.visionOverride = facelessAnalyzer{}
	if code, data := guestGet(t, s, "/guest/card", url.Values{"look": {"noir"}}); code != 200 || len(data) == 0 {
		t.Fatalf("a card with skin settings over the drawing: %d", code)
	}
	for look, wantColour := range map[string]bool{"noir": true, "skin": false} {
		rv := guestReview(t, s, look)
		if code, _ := guestGet(t, s, "/guest/photo", photoQuery(rv.SessionID, rv.Taken[0].MediaID, 1)); code != 200 {
			t.Fatalf("%s thumbnail: %d", look, code)
		}
		p, err := s.GenerateCompositionPreview(rv.SessionID, 1, []int{0, 1, 2})
		if err != nil || p.Status != "no_face" {
			t.Fatalf("%s: %+v %v", look, p, err)
		}
		if err := s.ConfirmComposition(rv.SessionID, 1, p.Key); err != nil {
			t.Fatal(err)
		}
		done := waitShoot(t, s, capture.Completed)
		r := record(t, s, done.ResultID)
		if r.Applied != wantColour || r.BeautyApplied || r.BeautyFallback != "" || r.NoFacePhotos != 3 {
			t.Fatalf("%s: %+v", look, r)
		}
		if err := s.ResetShooting(); err != nil {
			t.Fatal(err)
		}
	}
}
