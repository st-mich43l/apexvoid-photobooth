package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
	"github.com/st-mich43l/apexvoid-photobooth/internal/templates"
)

// FrameView is a frame as the UI sees it: the full definition plus derived facts.
type FrameView struct {
	templates.Template
	Favorite bool   `json:"favorite"`
	Photos   int    `json:"photos"` // distinct photo slots the frame needs
	Format   string `json:"format"`
	PixelW   int    `json:"pixelW"`
	PixelH   int    `json:"pixelH"`
	// Warnings are codes about the frame's shooting area (see shooting_api.go), for any common camera shape.
	Warnings []string `json:"warnings,omitempty"`
}

// FramesResult lists frames and the problems found in user frame files.
type FramesResult struct {
	Frames     []FrameView `json:"frames"`
	Categories []string    `json:"categories"`
	Errors     []string    `json:"errors"`
	Dir        string      `json:"dir"`
	Default    string      `json:"default"` // preselected frame id
}

// viewOf describes a frame for the UI. dpi (0 = none) is the output resolution that applies to built-in frames.
func viewOf(t templates.Template, dpi int) FrameView {
	if t.Builtin && dpi > 0 {
		t.DPI = dpi
	}
	w, h := t.PixelSize()
	return FrameView{Template: t, Photos: t.Photos(), Format: t.Format(), PixelW: w, PixelH: h, Warnings: areaWarnings(t)}
}

// cameraShapes are the photograph shapes a frame is checked against: 3:2, 2:3, 4:3 and 16:9.
var cameraShapes = [][2]int{{6000, 4000}, {4000, 6000}, {4000, 3000}, {1920, 1080}}

// areaWarnings reports a frame whose windows are so differently shaped that no useful shooting area is common to them.
func areaWarnings(t templates.Template) []string {
	out := ""
	for _, c := range cameraShapes {
		switch a := t.CaptureArea(c[0], c[1]); {
		case len(a.Slots) == 0:
		case a.Mode == templates.AreaNone:
			out = warnNoCommonArea
		case !a.Meaningful && out == "":
			out = warnSmallCommonArea
		}
	}
	if out == "" {
		return nil
	}
	return []string{out}
}

// ListFrames returns the frames guests can choose (or, for the Studio frame
// manager, every frame including disabled ones). Legacy layouts are never listed.
func (s *Service) ListFrames(includeDisabled bool) FramesResult {
	res := FramesResult{Frames: []FrameView{}, Categories: []string{}, Errors: s.tpl.Errs, Dir: s.db.Layout.TemplatesDir()}
	if s.inBooth() { // guests see what is switched on, and no folder or file errors
		includeDisabled, res.Errors, res.Dir = false, nil, ""
	}
	if res.Errors == nil {
		res.Errors = []string{}
	}
	seen := map[string]bool{}
	_, favorites := s.tpl.Catalogue()
	dpi := s.settings.Get().OutputDPI
	for _, t := range s.tpl.All() {
		if t.Legacy || (!includeDisabled && !t.Enabled) {
			continue
		}
		v := viewOf(t, dpi)
		v.Favorite = favorites[t.ID]
		res.Frames = append(res.Frames, v)
		seen[t.Category] = true
	}
	for _, c := range templates.Categories {
		if seen[c] {
			res.Categories = append(res.Categories, c)
			delete(seen, c)
		}
	}
	var rest []string
	for c := range seen {
		rest = append(rest, c)
	}
	sort.Strings(rest)
	res.Categories = append(res.Categories, rest...)
	res.Default = s.settings.Get().TemplateID
	return res
}

// SetFrameCatalogue saves ordering and favorites without changing designs.
func (s *Service) SetFrameCatalogue(order []string, favorites map[string]bool) error {
	if err := s.operatorOnly(); err != nil {
		return err
	}
	if err := s.guardWrite(); err != nil {
		return err
	}
	return userErr(s.tpl.SetCatalogue(order, favorites))
}

// SetFrameEnabled offers or withdraws a frame in Booth Mode (Studio).
func (s *Service) SetFrameEnabled(id string, enabled bool) error {
	if err := s.operatorOnly(); err != nil {
		return err
	}
	if err := s.guardWrite(); err != nil {
		return err
	}
	if err := s.tpl.SetEnabled(id, enabled); err != nil {
		return newUserErr(err.Error(), "")
	}
	s.frames.purge()
	return nil
}

// ---- preview cache ----

type frameCache struct {
	mu    sync.Mutex
	m     map[string][]byte
	order []string
}

func (c *frameCache) get(k string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[k]
	return b, ok
}

func (c *frameCache) put(k string, b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string][]byte{}
	}
	if _, ok := c.m[k]; !ok {
		c.order = append(c.order, k)
	}
	c.m[k] = b
	for len(c.order) > 400 {
		delete(c.m, c.order[0])
		c.order = c.order[1:]
	}
}

func (c *frameCache) purge() {
	c.mu.Lock()
	c.m, c.order = nil, nil
	c.mu.Unlock()
}

// frameJPEG renders a frame preview (sample photos, never camera images) with
// the same renderer that makes the final media.
func (s *Service) frameJPEG(id, variant, caption string, width int) ([]byte, error) {
	if width < 60 {
		width = 60
	}
	if width > 1600 {
		width = 1600
	}
	t := s.tpl.Get(id)
	if t == nil {
		return nil, fmt.Errorf("unknown frame %q", id)
	}
	day := time.Now().Format("2006-01-02")
	key := fmt.Sprintf("%s|%s|%d|%s|%d|%s", id, variant, t.Revision, caption, width, day)
	if b, ok := s.frames.get(key); ok {
		return b, nil
	}
	r, err := t.WithVariant(variant)
	if err != nil {
		return nil, err
	}
	if !t.Caption {
		caption = ""
	}
	img, err := templates.Preview(r, s.tpl.Assets(id), templates.RenderContext{Caption: caption, Date: time.Now()}, width)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	s.frames.put(key, buf.Bytes())
	return buf.Bytes(), nil
}

// PreviewFrame returns a preview as a data URL (width in pixels).
func (s *Service) PreviewFrame(id, variant, caption string, width int) (string, error) {
	if err := s.operatorOnly(); err != nil {
		return "", err
	}
	b, err := s.frameJPEG(id, variant, caption, width)
	if err != nil {
		return "", newUserErr(err.Error(), "")
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b), nil
}

// PreviewTemplate is kept for older callers: a small preview of frame id.
func (s *Service) PreviewTemplate(id string) (string, error) {
	if err := s.operatorOnly(); err != nil {
		return "", err
	}
	return s.PreviewFrame(id, "", "", 240)
}

func atoi(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

// ---- per-session frame ----

func (s *Service) sessionFramesDir(sessionID string) string {
	return filepath.Join(s.db.Layout.SessionDir(sessionID), "frames")
}

// validateChoice resolves the frame a guest or operator picked and applies the
// rules that never change silently: it must exist and be offered.
func (s *Service) validateChoice(frameID, variantID string) (*templates.Template, error) {
	t := s.tpl.Get(frameID)
	if t == nil {
		return nil, newUserErr("That frame is no longer available.", "Choose another frame.")
	}
	if t.Legacy || !t.Enabled {
		return nil, newUserErr("“"+t.Name+"” is not available right now.", "Choose another frame.")
	}
	if _, err := t.WithVariant(variantID); err != nil {
		return nil, newUserErr("That colour is not available for “"+t.Name+"”.", "Choose another colour.")
	}
	if err := t.Validate(); err != nil {
		return nil, newUserErr("“"+t.Name+"” has a problem and cannot be used: "+err.Error(), "Ask the host to fix or disable this frame.")
	}
	if n := t.Photos(); n < 1 || n > 12 {
		return nil, newUserErr("“"+t.Name+"” needs an unsupported number of photos.", "Choose another frame.")
	}
	return t, nil
}

// freezeFrame takes an immutable snapshot of the frame for the session and
// makes it the session's current frame. Earlier snapshots stay on disk.
func (s *Service) freezeFrame(sessionID, frameID, variantID, caption string) (templates.Snapshot, error) {
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	sess, err := s.store.Session(sessionID)
	if err != nil {
		return templates.Snapshot{}, err
	}
	dir := s.sessionFramesDir(sessionID)
	n := 0
	if es, err := os.ReadDir(dir); err == nil {
		for _, e := range es {
			if e.IsDir() && !strings.HasSuffix(e.Name(), ".tmp") {
				n++
			}
		}
	}
	snapDir := filepath.Join(dir, fmt.Sprintf("%03d", n+1))
	date := time.Now()
	if t, err := time.Parse(time.RFC3339Nano, sess.CreatedAt); err == nil {
		date = t.Local()
	}
	snap, err := s.tpl.TakeSnapshot(snapDir, frameID, variantID, caption, date, s.settings.Get().OutputDPI)
	if err != nil {
		return templates.Snapshot{}, err
	}
	rel, err := s.db.Layout.Rel(snapDir)
	if err != nil {
		return templates.Snapshot{}, err
	}
	if err := s.store.SetFrame(sessionID, sessions.FrameRef{ID: snap.FrameID, Name: snap.Name, Variant: snap.VariantID, Caption: snap.Caption, Dir: rel, Revision: snap.Revision}); err != nil {
		return templates.Snapshot{}, err
	}
	return snap, nil
}

// beginSession is the capture engine hook: freeze the chosen frame and the
// enhancement style before any shot.
func (s *Service) beginSession(sessionID string, cfg capture.Config) error {
	s.guest.begin(cfg.LookID != "")
	if _, err := s.freezeFrame(sessionID, cfg.FrameID, cfg.VariantID, cfg.Caption); err != nil {
		return newUserErr("Could not prepare the frame: "+err.Error(), "Choose the frame again.")
	}
	if cfg.LookID != "" {
		return s.snapshotGuestEnhancement(sessionID, cfg.LookID)
	}
	s.snapshotEnhancement(sessionID)
	return nil
}

// sessionFrame loads the frame a session renders with: its snapshot, or for
// sessions made before frames existed the layout id stored with the session.
func (s *Service) sessionFrame(sessionID string) (templates.Template, fs.FS, templates.RenderContext, sessions.FrameRef, error) {
	sess, err := s.store.Session(sessionID)
	if err != nil {
		return templates.Template{}, nil, templates.RenderContext{}, sessions.FrameRef{}, err
	}
	if sess.FrameDir != "" {
		abs, err := s.db.Layout.Abs(sess.FrameDir)
		if err != nil {
			return templates.Template{}, nil, templates.RenderContext{}, sessions.FrameRef{}, err
		}
		snap, assets, err := templates.ReadSnapshot(abs)
		if err != nil {
			return templates.Template{}, nil, templates.RenderContext{}, sessions.FrameRef{}, fmt.Errorf("the frame of this session cannot be read: %w", err)
		}
		return snap.Frame, assets, snap.Context(), sessions.FrameRef{ID: snap.FrameID, Name: snap.Name, Variant: snap.VariantID, Caption: snap.Caption, Dir: sess.FrameDir, Revision: snap.Revision}, nil
	}
	t := s.tpl.Get(sess.TemplateID)
	if t == nil {
		return templates.Template{}, nil, templates.RenderContext{}, sessions.FrameRef{}, fmt.Errorf("layout %q is no longer available", sess.TemplateID)
	}
	d := time.Now()
	if c, err := time.Parse(time.RFC3339Nano, sess.CreatedAt); err == nil {
		d = c.Local()
	}
	return *t, s.tpl.Assets(t.ID), templates.RenderContext{Date: d}, sessions.FrameRef{ID: t.ID, Name: t.Name, Revision: t.Revision}, nil
}

// frameChanged reports whether the session's current frame is a later snapshot than the one frozen before shooting.
func frameChanged(ref sessions.FrameRef) bool {
	return ref.Dir != "" && path.Base(filepath.ToSlash(ref.Dir)) != "001"
}

// photoImages loads the session's active photos in slot order (edited version when present).
// each, when set, transforms every photo right after it is decoded, so only one
// full-resolution decode is alive at a time.
func (s *Service) photoImages(sessionID string, each photoTransform) ([]image.Image, error) {
	ms, err := s.store.ListMedia(sessionID, 100, 0)
	if err != nil {
		return nil, err
	}
	var photos []sessionsPhoto
	for _, m := range ms {
		if m.Kind == "photo" {
			photos = append(photos, sessionsPhoto{slot: m.Slot, id: m.ID, sha: m.SHA256})
		}
	}
	sort.Slice(photos, func(i, j int) bool { return photos[i].slot < photos[j].slot })
	return s.decodePhotos(photos, each)
}

// photoTransform processes one decoded photo.
type photoTransform func(id, sha, contentSHA string, img image.Image) (image.Image, error)

// decodePhotos loads the given photos in the given order.
func (s *Service) decodePhotos(photos []sessionsPhoto, each photoTransform) ([]image.Image, error) {
	imgs := make([]image.Image, 0, len(photos))
	for _, p := range photos {
		path, err := s.store.FilePath(p.id, "edited")
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		img, err := media.Decode(data)
		if err != nil {
			return nil, err
		}
		if each != nil {
			contentSum := sha256.Sum256(data)
			if img, err = each(p.id, p.sha, hex.EncodeToString(contentSum[:]), img); err != nil {
				return nil, err
			}
		}
		imgs = append(imgs, img)
	}
	return imgs, nil
}

type sessionsPhoto struct {
	slot    int
	id, sha string
}

// finalizeStrip composes the session's photos into its own frame snapshot and
// stores the result as a separate "strip" media item. Originals are only read.
// Photos are enhanced (per the session's snapshot) before composition, so frame
// artwork, text and overlays are never graded.
func (s *Service) finalizeStrip(sessionID string) (string, error) {
	defer s.live.yield()() // the picture that gets printed comes before the preview
	t, assets, rc, ref, err := s.sessionFrame(sessionID)
	if err != nil {
		return "", err
	}
	if d := s.guest.approved(sessionID); d != nil {
		return s.commitApproved(d, t.ID, ref)
	}
	imgs, applied, err := s.sessionPhotos(sessionID, t)
	if err != nil {
		return "", err
	}
	data, w, h, err := templates.Render(t, imgs, assets, rc)
	if err != nil {
		return "", err
	}
	m, err := s.store.AddComposition(sessionID, "strip", t.ID, data, w, h, ref, applied)
	if err != nil {
		return "", err
	}
	return m.ID, nil
}

// SetSessionFrame changes the design of a session whose photos are already
// taken, without retaking anything. The new frame must use the number of photos
// that were taken; a frame that needs fewer is only used when useFirst is true
// (the extra photos stay in the library). It never substitutes another frame.
func (s *Service) SetSessionFrame(sessionID, frameID, variantID, caption string, useFirst bool) error {
	if err := s.guestSessionOnly(sessionID); err != nil {
		return err
	}
	if err := s.guardWrite(); err != nil {
		return err
	}
	reviewing := false // the guest is still choosing among the captured candidates: any frame that fits them will do
	if snap := s.eng.Snapshot(); snap.SessionID == sessionID {
		switch snap.State {
		case capture.Countdown, capture.Capturing, capture.Saving, capture.Preview:
			return newUserErr("Photos are still being taken.", "Change the frame after the photos are shot.")
		case capture.Review:
			reviewing = true
		}
	}
	t, err := s.validateChoice(frameID, variantID)
	if err != nil {
		return err
	}
	have, err := s.countPhotos(sessionID)
	if err != nil {
		return userErr(err)
	}
	need := t.Photos()
	switch {
	case have == 0:
		return newUserErr("This session has no photos.", "")
	case need > have:
		return newUserErr(fmt.Sprintf("“%s” needs %d photos but only %d were taken.", t.Name, need, have), fmt.Sprintf("Choose a frame for %d photos, or start over with this frame.", have))
	case need < have && !useFirst && !reviewing:
		return newUserErr(fmt.Sprintf("“%s” uses %d photos but %d were taken.", t.Name, need, have), fmt.Sprintf("Use the first %d photos, or choose a frame for %d photos.", need, have))
	}
	if _, err := s.freezeFrame(sessionID, frameID, variantID, caption); err != nil {
		return userErr(err)
	}
	if reviewing {
		// the guest now has to choose as many photos as the new frame has windows
		if err := s.eng.SetFramePhotos(sessionID, need); err != nil {
			return userErr(err)
		}
	}
	return nil
}

func (s *Service) countPhotos(sessionID string) (int, error) {
	return s.store.SessionPhotoCount(sessionID)
}

// ComposeSession gives a finished session another design: it switches the
// session to the chosen frame and renders a new image from the original photos.
// The earlier compositions stay in the library.
func (s *Service) ComposeSession(sessionID, frameID, variantID, caption string, useFirst bool) (sessions.Media, error) {
	if err := s.SetSessionFrame(sessionID, frameID, variantID, caption, useFirst); err != nil {
		return sessions.Media{}, err
	}
	id, err := s.finalizeStrip(sessionID)
	if err != nil {
		return sessions.Media{}, newUserErr("Could not compose the photos: "+err.Error(), "Your original photos are safe. Try again.")
	}
	m, err := s.store.Media(id)
	if s.inBooth() {
		m = redactedMedia(m)
	}
	return m, userErr(err)
}
