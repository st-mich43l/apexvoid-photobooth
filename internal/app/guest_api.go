package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
	"github.com/st-mich43l/apexvoid-photobooth/internal/templates"
)

// PE-4 guest choice of look.
//
//	policy    settings.enhancement.guest (operator). Default: operator_locked.
//	start     StartGuestShooting freezes every allowed look, complete with its
//	          recipe, into the session's own enhancement snapshot
//	review    candidate photos are previewed with the chosen look; flexible mode
//	          may change it (the revision increases; photos and order stay)
//	approval  GenerateCompositionPreview renders the real composition in memory;
//	          ConfirmComposition stores exactly those bytes
//
// Every guest call is answered only for the session on screen, and only within
// the policy frozen for it. No guest call can reach an earlier session.

const (
	guestThumbMaxW = 640
	guestCardMaxW  = 720
	guestMinW      = 160
	// guestThumbW is what the selection grid asks for; background preparation
	// renders the same size so the grid finds it cached.
	guestThumbW = 480
	// Every candidate of one session stays decoded (12 at most), so showing a
	// thumbnail again does not read the full photo again.
	guestSourceEntries = 12
	guestThumbCacheMB  = 16
	maxSampleBytes     = 30 << 20
	guestSampleFile    = "guest-sample.jpg"
)

var (
	// ErrGuestForbidden: the request is outside the current session or its policy.
	ErrGuestForbidden = errors.New("not available for this session")
	// ErrGuestStale: the request refers to a look that has since been changed.
	ErrGuestStale = errors.New("this preview is out of date")
)

// GuestLookView is a look as the booth shows it.
type GuestLookView struct {
	ID       string `json:"id"`
	Name     string `json:"name"` // "" = name it after the style
	PresetID string `json:"presetId"`
	Beauty   string `json:"beauty"`
	Limited  bool   `json:"limited"` // skin enhancement unavailable: colour only
	// The style's name, so the booth needs no operator call to label a card.
	StyleName    string `json:"styleName,omitempty"`
	StyleNameKey string `json:"styleNameKey,omitempty"`
}

// GuestOptionsView is what a guest may choose before a session starts.
type GuestOptionsView struct {
	Mode          string          `json:"mode"` // operator_locked means: show no choice
	Looks         []GuestLookView `json:"looks"`
	DefaultLookID string          `json:"defaultLookId"`
	Sample        string          `json:"sample"` // identity of the card picture, for cache busting
}

// GuestSessionView is the current session's choice.
type GuestSessionView struct {
	SessionID       string          `json:"sessionId"`
	Mode            string          `json:"mode"`
	LookID          string          `json:"lookId"`
	Revision        int             `json:"revision"`
	Looks           []GuestLookView `json:"looks"`
	CanChange       bool            `json:"canChange"`
	Processed       bool            `json:"processed"`  // the chosen look changes the pixels
	Thumbnails      bool            `json:"thumbnails"` // show candidates with the look
	RequirePreviews bool            `json:"requirePreviews"`
	Sample          string          `json:"sample"`
}

// CompositionPreview describes a rendered, not yet saved, composition.
type CompositionPreview struct {
	Key      string `json:"key"`
	Revision int    `json:"revision"`
	LookID   string `json:"lookId"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	// Status says what the picture really contains: applied, color_only
	// (skin enhancement could not run), no_face, original (chosen), or
	// unprocessed (the look could not be applied).
	Status string `json:"status"`
}

type guestDraft struct {
	sessionID, key string
	revision       int
	slots          []int
	photoIDs       []string // in selection order
	frameDir       string
	data           []byte
	width, height  int
	applied        string
}

// guestState holds what is only needed while a guest session is on screen.
type guestState struct {
	mu         sync.Mutex
	draft      *guestDraft
	confirming *guestDraft
	seq        uint64 // newest composition request
	cancel     context.CancelFunc
	live       bool // a session is being shot or reviewed
	chosen     bool // that session is a guest-choice one
}

// begin resets the state for a new session.
func (g *guestState) begin(chosen bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clearLocked()
	g.chosen = chosen
}

// follow notes whether a session is on screen and reports when one has just been left.
func (g *guestState) follow(live bool) (left bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	left = g.live && !live
	g.live = live
	return left
}

// forgetSession drops everything derived from a guest's photos that is only held
// in memory: thumbnails, decoded pictures and face analysis. Operator-locked
// sessions keep their analysis, which Studio previews of the same photo reuse.
func (s *Service) forgetSession() {
	s.guest.mu.Lock()
	chosen := s.guest.chosen
	s.guest.chosen = false
	s.guest.clearLocked()
	s.guest.mu.Unlock()
	if !chosen {
		return
	}
	s.guestCache.Purge()
	s.guestSources.clear()
	s.visionCache.Purge()
}

// clear drops the draft and stops its rendering.
func (g *guestState) clear() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clearLocked()
}

func (g *guestState) clearLocked() {
	g.draft = nil
	g.seq++
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
}

func (g *guestState) approved(sessionID string) *guestDraft {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.confirming != nil && g.confirming.sessionID == sessionID {
		return g.confirming
	}
	return nil
}

// ---- policy -------------------------------------------------------------

// guestLooks resolves the operator's policy into the looks that can really be
// offered now. Looks whose style is gone are left out; without the skin runtime
// a beauty-only look is left out and a combined one is offered as colour only.
func (s *Service) guestLooks() []enhancement.SessionLook {
	p := s.settings.Get().Enhancement.Guest
	var out []enhancement.SessionLook
	if p.AllowOriginal {
		out = append(out, enhancement.SessionLook{ID: enhancement.OriginalLookID, PresetID: presets.OriginalID, Beauty: "off", Recipe: enhancement.Disabled()})
	}
	var beautyChecked, beautyReady bool
	for _, l := range p.Looks {
		if _, ok := s.presets.Get(l.PresetID); !ok {
			continue
		}
		beauty, _ := enhancement.BeautyProfile(l.Beauty)
		limited := false
		if beauty.Enabled {
			if !beautyChecked {
				_, err := s.skinAnalyzer()
				beautyChecked, beautyReady = true, err == nil
			}
			if !beautyReady {
				if l.PresetID == presets.OriginalID || l.Intensity == 0 {
					continue
				}
				beauty, limited = enhancement.BeautyConfig{}, true
			}
		}
		recipe := s.effectiveSnapshot(true, l.PresetID, l.Intensity, beauty)
		if recipe.Fallback != "" {
			continue
		}
		pinBeauty(&recipe)
		out = append(out, enhancement.SessionLook{ID: l.ID, Name: l.Name, PresetID: l.PresetID, Beauty: l.Beauty, Limited: limited, Recipe: recipe})
	}
	return out
}

// guestPolicy returns the effective mode, looks and default. With nothing to
// offer the booth behaves as operator_locked.
func (s *Service) guestPolicy() (mode string, looks []enhancement.SessionLook, def string) {
	p := s.settings.Get().Enhancement.Guest
	if p.Mode == enhancement.GuestLocked {
		return enhancement.GuestLocked, nil, ""
	}
	looks = s.guestLooks()
	// "Original" alone is not a choice the operator set up.
	if !slices.ContainsFunc(looks, func(l enhancement.SessionLook) bool { return l.ID != enhancement.OriginalLookID }) {
		return enhancement.GuestLocked, nil, ""
	}
	def = p.DefaultLookID
	if !slices.ContainsFunc(looks, func(l enhancement.SessionLook) bool { return l.ID == def }) {
		def = looks[0].ID
		for _, l := range looks {
			if l.ID != enhancement.OriginalLookID {
				def = l.ID
				break
			}
		}
	}
	return p.Mode, looks, def
}

func (s *Service) lookViews(looks []enhancement.SessionLook) []GuestLookView {
	out := make([]GuestLookView, 0, len(looks))
	for _, l := range looks {
		p, _ := s.presets.Get(l.PresetID)
		out = append(out, GuestLookView{ID: l.ID, Name: l.Name, PresetID: l.PresetID, Beauty: l.Beauty, Limited: l.Limited, StyleName: p.Name, StyleNameKey: p.NameKey})
	}
	return out
}

// GuestEnhancementOptions lists what a booth guest may choose.
func (s *Service) GuestEnhancementOptions() GuestOptionsView {
	mode, looks, def := s.guestPolicy()
	return GuestOptionsView{Mode: mode, Looks: s.lookViews(looks), DefaultLookID: def, Sample: s.guestSampleIdentity()}
}

func errLookUnavailable() error {
	return newUserErr("That look is not available.", "Choose another look.")
}

// StartGuestShooting is StartShooting with the guest's look. It is refused when
// the operator has not enabled guest choice.
func (s *Service) StartGuestShooting(frameID, variantID, caption, lookID string) error {
	mode, looks, def := s.guestPolicy()
	if mode == enhancement.GuestLocked {
		return newUserErr("Choosing a look is not enabled.", "Start again.")
	}
	if lookID == "" {
		lookID = def
	}
	if !slices.ContainsFunc(looks, func(l enhancement.SessionLook) bool { return l.ID == lookID }) {
		return errLookUnavailable()
	}
	return s.startShooting(frameID, variantID, caption, lookID, 0)
}

// snapshotGuestEnhancement freezes the policy and the chosen look into a new
// session. Unlike the operator snapshot, a failure stops the session: the guest
// must not get a different look from the one they picked without knowing.
func (s *Service) snapshotGuestEnhancement(sessionID, lookID string) error {
	mode, looks, _ := s.guestPolicy()
	p := s.settings.Get().Enhancement.Guest
	g := enhancement.GuestSession{Mode: mode, Looks: looks, Thumbnails: p.ShowEnhancedThumbnails, RequirePreviews: p.RequirePreviews}
	look, ok := g.Look(lookID)
	if !ok {
		return errLookUnavailable()
	}
	if err := s.store.SetEnhancement(sessionID, g.WithLook(look, 1).String()); err != nil {
		return newUserErr("Could not save the look for this session.", "Start again.")
	}
	return nil
}

// ---- the session on screen ----------------------------------------------

// liveSession checks that sessionID is the one being shot or reviewed.
func (s *Service) liveSession(sessionID string) (capture.Snapshot, error) {
	sn := s.eng.Snapshot()
	if sessionID == "" || sn.SessionID != sessionID {
		return sn, ErrGuestForbidden
	}
	switch sn.State {
	case capture.Countdown, capture.Capturing, capture.Review, capture.Saving:
		return sn, nil
	}
	return sn, ErrGuestForbidden
}

func (s *Service) sessionSnapshot(sessionID string) (enhancement.Snapshot, error) {
	raw, err := s.store.Enhancement(sessionID)
	if err != nil {
		return enhancement.Snapshot{}, err
	}
	return enhancement.ParseSnapshot(raw)
}

// SessionEnhancement reports the current session's look choice. Sessions without
// guest choice report operator_locked and nothing else.
func (s *Service) SessionEnhancement(sessionID string) (GuestSessionView, error) {
	locked := GuestSessionView{SessionID: sessionID, Mode: enhancement.GuestLocked, Looks: []GuestLookView{}}
	if _, err := s.liveSession(sessionID); err != nil {
		return locked, newUserErr("This session is no longer active.", "Start again.")
	}
	snap, err := s.sessionSnapshot(sessionID)
	if err != nil || snap.Guest == nil {
		return locked, nil
	}
	return s.guestView(sessionID, snap), nil
}

func (s *Service) guestView(sessionID string, snap enhancement.Snapshot) GuestSessionView {
	g := snap.Guest
	return GuestSessionView{
		SessionID: sessionID, Mode: g.Mode, LookID: g.LookID, Revision: g.Revision, Looks: s.lookViews(g.Looks),
		CanChange: g.Mode == enhancement.GuestFlexible, Processed: snap.Active(),
		Thumbnails: g.Thumbnails, RequirePreviews: g.RequirePreviews, Sample: s.guestSampleIdentity(),
	}
}

// SetSessionLook changes the look during review (flexible mode only). revision
// is the one the screen shows; a late tap from an older screen is refused.
// Photos, their order and the captured originals are not touched.
func (s *Service) SetSessionLook(sessionID, lookID string, revision int) (GuestSessionView, error) {
	if err := s.guardWrite(); err != nil {
		return GuestSessionView{}, err
	}
	refused := newUserErr("The look cannot be changed now.", "")
	s.guest.mu.Lock()
	defer s.guest.mu.Unlock()
	sn, err := s.liveSession(sessionID)
	if err != nil || sn.State != capture.Review || s.guest.confirming != nil {
		return GuestSessionView{}, refused
	}
	snap, err := s.sessionSnapshot(sessionID)
	if err != nil || snap.Guest == nil || snap.Guest.Mode != enhancement.GuestFlexible || snap.Guest.Revision != revision {
		return GuestSessionView{}, refused
	}
	look, ok := snap.Guest.Look(lookID)
	if !ok {
		return GuestSessionView{}, errLookUnavailable()
	}
	if lookID == snap.Guest.LookID {
		return s.guestView(sessionID, snap), nil
	}
	next := snap.Guest.WithLook(look, revision+1)
	if err := s.store.SetEnhancement(sessionID, next.String()); err != nil {
		return GuestSessionView{}, newUserErr("Could not save the look.", "Try again.")
	}
	s.guest.clearLocked()
	s.applyLive()
	for _, shot := range sn.Taken {
		s.thumbs.add(sessionID, shot.MediaID)
	}
	return s.guestView(sessionID, next), nil
}

// sessionMedia returns a photo only if it belongs to the capture on screen.
func (s *Service) sessionMedia(sn capture.Snapshot, mediaID string) (sessions.Media, error) {
	if !slices.ContainsFunc(sn.Taken, func(sh capture.Shot) bool { return sh.MediaID == mediaID }) {
		return sessions.Media{}, ErrGuestForbidden
	}
	m, err := s.store.Media(mediaID)
	if err != nil || m.SessionID != sn.SessionID || m.Kind != "photo" {
		return sessions.Media{}, ErrGuestForbidden
	}
	return m, nil
}

// guestPhotoPreview renders one candidate photo with the session's look.
func (s *Service) guestPhotoPreview(ctx context.Context, sessionID, mediaID string, revision, width int) ([]byte, error) {
	sn, err := s.liveSession(sessionID)
	if err != nil {
		return nil, err
	}
	m, err := s.sessionMedia(sn, mediaID)
	if err != nil {
		return nil, err
	}
	snap, err := s.sessionSnapshot(sessionID)
	if err != nil || snap.Guest == nil {
		return nil, ErrGuestForbidden
	}
	if snap.Guest.Revision != revision {
		return nil, ErrGuestStale
	}
	canon, err := s.loadCanonicalIn(s.guestSources, m)
	if err != nil {
		return nil, err
	}
	seed := enhancement.Seed(m.ID, m.SHA256)
	data, err := s.renderPreview(ctx, s.guestCache, canon, m.ID, snap, seed, max(guestMinW, min(width, guestThumbMaxW)))
	if err != nil {
		return nil, err
	}
	// The session may have ended while this was rendering.
	if _, err := s.liveSession(sessionID); err != nil {
		return nil, err
	}
	return data, nil
}

// ---- cards ----------------------------------------------------------------

func (s *Service) guestSamplePath() string {
	return filepath.Join(s.db.Layout.Root, "enhancement", guestSampleFile)
}

// guestSample is the one picture all look cards show: a portrait the operator
// imported, or the built-in illustration. Never a customer's photo.
func (s *Service) guestSample() canonicalSource {
	path := s.guestSamplePath()
	info, err := os.Stat(path)
	if err != nil {
		return sampleCanonical()
	}
	key := contentKey{path: path, size: info.Size(), mtime: info.ModTime().UnixNano()}
	if src, ok := s.previewSources.get(key); ok {
		return src
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return sampleCanonical()
	}
	img, err := media.Decode(data)
	if err != nil {
		return sampleCanonical()
	}
	src := canonicalSource{Identity: "guest-sample:" + contentSum(data), Image: canonicalImage(img)}
	s.previewSources.put(key, src)
	return src
}

func (s *Service) guestSampleIdentity() string {
	info, err := os.Stat(s.guestSamplePath())
	if err != nil {
		return "illustration"
	}
	return fmt.Sprintf("portrait-%d", info.ModTime().UnixNano())
}

// GuestSampleStatus is "illustration" (built in) or "portrait-<revision>".
func (s *Service) GuestSampleStatus() string {
	if s.inBooth() {
		return ""
	}
	return s.guestSampleIdentity()
}

// ImportGuestSample stores the operator's sample portrait for the look cards.
// It is reduced and re-encoded, which drops camera metadata such as location.
func (s *Service) ImportGuestSample(dataBase64 string) error {
	if err := s.operatorOnly(); err != nil {
		return err
	}
	if err := s.guardWrite(); err != nil {
		return err
	}
	bad := newUserErr("This picture cannot be used.", "Choose a JPEG or PNG portrait smaller than 30 MB.")
	if base64.StdEncoding.DecodedLen(len(dataBase64)) > maxSampleBytes+3 {
		return bad
	}
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return bad
	}
	img, err := media.Decode(data)
	if err != nil {
		return bad
	}
	out, err := media.EncodeJPEG(canonicalImage(img), 92)
	if err != nil {
		return bad
	}
	path := s.guestSamplePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return userErr(err)
	}
	if err := os.WriteFile(path+".tmp", out, 0o600); err != nil {
		return userErr(err)
	}
	return userErr(os.Rename(path+".tmp", path))
}

// RemoveGuestSample goes back to the built-in illustration.
func (s *Service) RemoveGuestSample() error {
	if err := s.operatorOnly(); err != nil {
		return err
	}
	if err := s.guardWrite(); err != nil {
		return err
	}
	if err := os.Remove(s.guestSamplePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return userErr(err)
	}
	return nil
}

// guestCard renders the sample with one allowed look. With a session id it uses
// that session's frozen looks.
func (s *Service) guestCard(ctx context.Context, sessionID, lookID string, width int) ([]byte, error) {
	var looks []enhancement.SessionLook
	if sessionID != "" {
		if _, err := s.liveSession(sessionID); err != nil {
			return nil, err
		}
		snap, err := s.sessionSnapshot(sessionID)
		if err != nil || snap.Guest == nil {
			return nil, ErrGuestForbidden
		}
		looks = snap.Guest.Looks
	} else {
		_, looks, _ = s.guestPolicy()
	}
	i := slices.IndexFunc(looks, func(l enhancement.SessionLook) bool { return l.ID == lookID })
	if i < 0 {
		return nil, ErrGuestForbidden
	}
	return s.renderPreview(ctx, s.enhCache, s.guestSample(), "", looks[i].Recipe, enhancement.Seed("sample"), max(guestMinW, min(width, guestCardMaxW)))
}

// ---- composition preview and approval -------------------------------------

// GenerateCompositionPreview renders the composition the chosen photos would
// make, at print quality, without selecting, discarding or saving anything.
// slots are capture slots in the order they go into the frame.
func (s *Service) GenerateCompositionPreview(sessionID string, revision int, slots []int) (CompositionPreview, error) {
	var none CompositionPreview
	failed := newUserErr("The preview could not be made.", "Try again.")
	sn, err := s.liveSession(sessionID)
	if err != nil || sn.State != capture.Review {
		return none, failed
	}
	// Sessions without a guest choice of look have revision 0 and only get a preview after a change of frame (below).
	snap, err := s.sessionSnapshot(sessionID)
	if err != nil || (snap.Guest == nil && revision != 0) || (snap.Guest != nil && snap.Guest.Revision != revision) {
		return none, failed
	}
	defer s.live.yield()()
	t, assets, rc, ref, err := s.sessionFrame(sessionID)
	if err != nil {
		return none, failed
	}
	// Without a choice of look there is nothing to approve, unless the frame was changed after the photos were taken.
	if snap.Guest == nil && !frameChanged(ref) {
		return none, failed
	}
	photos, err := s.selectedPhotos(sn, slots, t.Photos())
	if err != nil {
		return none, newUserErr(err.Error(), "Choose the photos again.")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.guest.mu.Lock()
	s.guest.clearLocked()
	seq := s.guest.seq
	s.guest.cancel = cancel
	s.guest.mu.Unlock()

	imgs, applied, err := s.renderPhotos(ctx, sessionID, t, func(each photoTransform) ([]image.Image, error) {
		return s.decodePhotos(photos, func(id, sha, contentSHA string, img image.Image) (image.Image, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if each == nil {
				return img, nil
			}
			return each(id, sha, contentSHA, img)
		})
	})
	if err != nil {
		return none, failed
	}
	data, w, h, err := templates.Render(t, imgs, assets, rc)
	if err != nil {
		s.log.Warn("composition preview failed", "session_id", sessionID, "error", err.Error())
		return none, failed
	}
	d := &guestDraft{sessionID: sessionID, key: draftKey(), revision: revision, slots: slices.Clone(slots), frameDir: ref.Dir, data: data, width: w, height: h, applied: applied}
	for _, p := range photos {
		d.photoIDs = append(d.photoIDs, p.id)
	}

	s.guest.mu.Lock()
	defer s.guest.mu.Unlock()
	// A newer request, a change of look or the end of the session supersedes this one.
	if s.guest.seq != seq {
		return none, failed
	}
	if now, err := s.liveSession(sessionID); err != nil || now.State != capture.Review {
		return none, failed
	}
	s.guest.draft = d
	out := CompositionPreview{Key: d.key, Revision: revision, Width: w, Height: h, Status: compositionStatus(snap, applied)}
	if snap.Guest != nil {
		out.LookID = snap.Guest.LookID
	}
	return out, nil
}

// selectedPhotos validates a choice against the capture on screen.
func (s *Service) selectedPhotos(sn capture.Snapshot, slots []int, need int) ([]sessionsPhoto, error) {
	if len(slots) != need {
		return nil, fmt.Errorf("choose exactly %d photos", need)
	}
	seen := map[int]bool{}
	var out []sessionsPhoto
	for _, slot := range slots {
		i := slices.IndexFunc(sn.Taken, func(sh capture.Shot) bool { return sh.Slot == slot })
		if i < 0 || seen[slot] {
			return nil, errors.New("the chosen photos are not available")
		}
		seen[slot] = true
		m, err := s.sessionMedia(sn, sn.Taken[i].MediaID)
		if err != nil {
			return nil, errors.New("the chosen photos are not available")
		}
		out = append(out, sessionsPhoto{slot: slot, id: m.ID, sha: m.SHA256})
	}
	return out, nil
}

func draftKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func compositionStatus(snap enhancement.Snapshot, applied string) string {
	if applied == "" {
		if snap.Guest != nil && snap.Guest.LookID == enhancement.OriginalLookID {
			return "original"
		}
		return "applied" // a look that is neutral by definition
	}
	var rec enhancementRecord
	if json.Unmarshal([]byte(applied), &rec) != nil {
		return "unprocessed"
	}
	switch {
	case rec.Applied && rec.BeautyFallback != "":
		return "color_only"
	case rec.BeautyFallback == "" && rec.BeautyProfile != "" && !rec.BeautyApplied && rec.Photos > 0 && rec.SkippedBeautyPhotos == rec.Photos:
		return "no_face"
	case rec.Applied:
		if snap.Guest == nil {
			return "applied"
		}
		if l, ok := snap.Guest.Look(snap.Guest.LookID); ok && l.Limited {
			return "color_only"
		}
		return "applied"
	case rec.Fallback == "no_face_detected", rec.Fallback == "no_reliable_skin_mask":
		return "no_face"
	}
	return "unprocessed"
}

// compositionDraft serves the pending preview of the session on screen.
func (s *Service) compositionDraft(sessionID, key string) ([]byte, error) {
	if _, err := s.liveSession(sessionID); err != nil {
		return nil, err
	}
	s.guest.mu.Lock()
	defer s.guest.mu.Unlock()
	d := s.guest.draft
	if d == nil {
		d = s.guest.confirming
	}
	if d == nil || d.sessionID != sessionID || d.key != key {
		return nil, ErrGuestStale
	}
	return d.data, nil
}

// ConfirmComposition saves the previewed composition: the selection becomes the
// session's photos and the stored image is the very one that was shown. Nothing
// is printed.
func (s *Service) ConfirmComposition(sessionID string, revision int, key string) error {
	if err := s.guardWrite(); err != nil {
		return err
	}
	stale := newUserErr("The preview is out of date.", "Check the photos again.")
	s.guest.mu.Lock()
	d := s.guest.draft
	sn, err := s.liveSession(sessionID)
	if err != nil || sn.State != capture.Review || d == nil || d.sessionID != sessionID || d.key != key || d.revision != revision || s.guest.confirming != nil {
		s.guest.mu.Unlock()
		return stale
	}
	if sess, err := s.store.Session(sessionID); err != nil || sess.FrameDir != d.frameDir {
		s.guest.mu.Unlock()
		return stale
	}
	s.guest.confirming = d
	s.guest.mu.Unlock()
	// Not under the lock: finalizing publishes engine events and reads the draft.
	err = s.eng.AcceptSelected(d.slots)
	done := s.eng.Snapshot()
	s.guest.mu.Lock()
	s.guest.confirming = nil
	if err == nil {
		s.guest.draft = nil
	}
	s.guest.mu.Unlock()
	if err != nil {
		return userErr(err)
	}
	if done.SessionID == sessionID && done.ResultID != "" {
		if snap, err := s.sessionSnapshot(sessionID); err == nil && snap.Guest != nil {
			snap.Guest.Approved = true
			if err := s.store.SetEnhancement(sessionID, snap.String()); err != nil {
				s.log.Warn("approval not recorded", "session_id", sessionID, "error", err.Error())
			}
		}
	}
	return nil
}

// commitApproved stores the approved bytes, after checking that the session's
// photos and frame are still the ones the guest saw.
func (s *Service) commitApproved(d *guestDraft, templateID string, ref sessions.FrameRef) (string, error) {
	ms, err := s.store.ListMedia(d.sessionID, 100, 0)
	if err != nil {
		return "", err
	}
	var photos []sessions.Media
	for _, m := range ms {
		if m.Kind == "photo" {
			photos = append(photos, m)
		}
	}
	slices.SortFunc(photos, func(a, b sessions.Media) int { return a.Slot - b.Slot })
	ids := make([]string, len(photos))
	for i, m := range photos {
		ids[i] = m.ID
	}
	if !slices.Equal(ids, d.photoIDs) || ref.Dir != d.frameDir {
		return "", errors.New("the session changed after the preview was approved")
	}
	m, err := s.store.AddComposition(d.sessionID, "strip", templateID, d.data, d.width, d.height, ref, d.applied)
	if err != nil {
		return "", err
	}
	return m.ID, nil
}
