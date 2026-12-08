package app

import (
	"container/list"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"image"
	"os"
	"sync"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
)

// PE-3.0 shared enhancement inputs.
//
// Preview and print used to analyse different images (the preview analysed the
// downscaled preview, the print analysed the full capture), keyed the cache on
// different identities, and built their configuration along different paths.
// Everything below is the single definition both use:
//
//	source identity   one fixed media ID (or "sample"); "latest" is resolved once,
//	                  by ResolveEnhancementSource, never per request
//	content identity  SHA-256 of the bytes of the edited image that is rendered,
//	                  so a re-edited photo can never be served from an old entry
//	analysis image    the photo reduced to at most canonicalAnalysisSide on its long
//	                  side (same orientation, same resampler for every caller)
//	effective config  effectiveSnapshot, which the print snapshot also uses

const (
	// canonicalAnalysisSide bounds the analysis image. It is the largest size
	// any preview requests, so every preview is a pure reduction of it.
	canonicalAnalysisSide = 1280
	// canonicalVersion invalidates cached analysis and previews if the
	// canonicalisation or analysis recipe changes.
	canonicalVersion = "canon2"
	// previewSourceEntries bounds decoded canonical images kept for previews
	// (4 x ≤ 6.5 MB). Slider drags reuse the decode; it is not a durable store.
	previewSourceEntries = 4
	sampleSourceID       = "sample"
	sampleCanonicalW     = 960
	sampleCanonicalH     = 640
)

// Preview failure classes. The HTTP layer maps them to distinct statuses so the
// UI can tell "this photo is gone" from "the runtime is unavailable" from a bug.
var (
	ErrPreviewSourceNotFound = errors.New("the photo is not available")
	ErrPreviewBadRequest     = errors.New("the preview request is not valid")
	ErrPreviewUnavailable    = errors.New("skin enhancement is unavailable")
)

// EnhancementSource names one preview source. ID is "sample" or a media ID and
// is never "latest": a resolved source stays the same photo for as long as the
// caller holds it, even if a newer photo is captured meanwhile.
type EnhancementSource struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // sample | photo
	SessionID  string `json:"sessionId,omitempty"`
	CapturedAt string `json:"capturedAt,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
}

// ResolveEnhancementSource turns "sample", "latest" or a media ID into a fixed
// source. It is the one place "latest" is interpreted.
func (s *Service) ResolveEnhancementSource(source string) (EnhancementSource, error) {
	if err := s.operatorOnly(); err != nil {
		return EnhancementSource{}, err
	}
	switch source {
	case "", sampleSourceID:
		return EnhancementSource{ID: sampleSourceID, Kind: "sample", Width: sampleCanonicalW, Height: sampleCanonicalH}, nil
	}
	m, err := s.photoForSource(source)
	if err != nil {
		return EnhancementSource{}, err
	}
	return sourceOf(m), nil
}

// ListEnhancementSources lists recent photos a studio can pick from, newest
// first, as fixed sources (the PE-3.1 photo selector consumes this).
func (s *Service) ListEnhancementSources(limit int) ([]EnhancementSource, error) {
	if err := s.operatorOnly(); err != nil {
		return nil, err
	}
	limit = max(1, min(limit, 60))
	rows, err := s.store.RecentPhotos(limit)
	if err != nil {
		return nil, err
	}
	out := make([]EnhancementSource, 0, len(rows)+1)
	out = append(out, EnhancementSource{ID: sampleSourceID, Kind: "sample", Width: sampleCanonicalW, Height: sampleCanonicalH})
	for _, m := range rows {
		out = append(out, sourceOf(m))
	}
	return out, nil
}

func sourceOf(m sessions.Media) EnhancementSource {
	return EnhancementSource{ID: m.ID, Kind: "photo", SessionID: m.SessionID, CapturedAt: m.CapturedAt, Width: m.Width, Height: m.Height}
}

func (s *Service) photoForSource(source string) (sessions.Media, error) {
	var m sessions.Media
	var err error
	if source == "latest" {
		m, err = s.store.LatestPhoto()
	} else {
		m, err = s.store.Media(source)
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sessions.Media{}, ErrPreviewSourceNotFound
		}
		return sessions.Media{}, err
	}
	if m.Kind != "photo" || m.Status == sessions.MediaTrashed {
		return sessions.Media{}, ErrPreviewSourceNotFound
	}
	return m, nil
}

// effectiveSnapshot is the single definition of "the look that will be applied"
// from the operator's colour style and beauty controls. Print snapshots and
// previews both call it, so they cannot drift:
//
//	colour off + beauty on  -> neutral colour, beauty only
//	colour on  + beauty off -> colour only
//	beauty absent/disabled  -> exactly the PE-1 path (beauty is zeroed, so a
//	                           disabled profile name cannot change the result)
func (s *Service) effectiveSnapshot(colorEnabled bool, presetID string, intensity float64, beauty enhancement.BeautyConfig) enhancement.Snapshot {
	if !beauty.Enabled {
		beauty = enhancement.BeautyConfig{}
	}
	return s.presets.SnapshotWithBeauty(colorEnabled, presetID, intensity, beauty)
}

// ---- content identity --------------------------------------------------

// contentKey identifies one on-disk edited rendition by path, size and mtime.
// It is only a cheap invalidation key for the decoded-source cache: the
// identity that reaches every cache key is the SHA-256 of the bytes.
type contentKey struct {
	path  string
	size  int64
	mtime int64
}

func contentSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ---- canonical source ---------------------------------------------------

// canonicalSource is the one image every enhancement path analyses.
type canonicalSource struct {
	Identity string      // content identity (SHA-256 of the rendered edit, or "sample:v1")
	Image    image.Image // read-only; long side ≤ canonicalAnalysisSide
}

// canonicalImage is the single reduction used for analysis everywhere. The
// print path hands it the full-resolution capture; previews hand it the same
// decoded photo, so both obtain pixel-identical analysis images.
func canonicalImage(img image.Image) image.Image {
	return media.Fit(img, canonicalAnalysisSide, canonicalAnalysisSide)
}

type sourceCache struct {
	mu  sync.Mutex
	max int
	ll  *list.List
	idx map[contentKey]*list.Element
}

type sourceEntry struct {
	key contentKey
	src canonicalSource
}

func newSourceCache(max int) *sourceCache {
	return &sourceCache{max: max, ll: list.New(), idx: map[contentKey]*list.Element{}}
}

func (c *sourceCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.idx = map[contentKey]*list.Element{}
}

func (c *sourceCache) get(k contentKey) (canonicalSource, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.idx[k]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*sourceEntry).src, true
	}
	return canonicalSource{}, false
}

func (c *sourceCache) put(k contentKey, src canonicalSource) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.idx[k]; ok {
		e.Value.(*sourceEntry).src = src
		c.ll.MoveToFront(e)
		return
	}
	c.idx[k] = c.ll.PushFront(&sourceEntry{key: k, src: src})
	for c.ll.Len() > c.max {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.idx, last.Value.(*sourceEntry).key)
	}
}

// loadCanonical returns the canonical image and content identity of one photo's
// edited rendition. The file is stat-ed on every call (cheap); it is read,
// hashed and decoded only when its size or modification time changed.
func (s *Service) loadCanonical(m sessions.Media) (canonicalSource, error) {
	return s.loadCanonicalIn(s.previewSources, m)
}

func (s *Service) loadCanonicalIn(decoded *sourceCache, m sessions.Media) (canonicalSource, error) {
	path, err := s.store.FilePath(m.ID, "edited")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, sql.ErrNoRows) {
			return canonicalSource{}, ErrPreviewSourceNotFound
		}
		return canonicalSource{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return canonicalSource{}, ErrPreviewSourceNotFound
		}
		return canonicalSource{}, err
	}
	key := contentKey{path: path, size: info.Size(), mtime: info.ModTime().UnixNano()}
	if src, ok := decoded.get(key); ok {
		return src, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return canonicalSource{}, err
	}
	img, err := media.Decode(data)
	if err != nil {
		return canonicalSource{}, err
	}
	sum := contentSum(data)
	src := canonicalSource{Identity: sum, Image: canonicalImage(img)}
	decoded.put(key, src)
	return src, nil
}

func sampleCanonical() canonicalSource {
	return canonicalSource{Identity: "sample:v1", Image: sample.Scene(sampleCanonicalW, sampleCanonicalH)}
}

// ---- canonical analysis -------------------------------------------------

// analysisIdentity pins everything that changes an analysis result: the image
// content, the analysis recipe and the pinned detector/segmenter assets.
func analysisIdentity(contentIdentity string) string {
	m := vision.BundledModelIdentity()
	return canonicalVersion + "|" + contentIdentity + "|" + m.Preprocessing + "|" + m.DetectorSHA256[:12] + "|" + m.SegmenterSHA256[:12]
}

// canonicalAnalysis analyses the canonical image once per content identity. It
// is shared by every preview size and by the print render of the same photo.
func (s *Service) canonicalAnalysis(ctx context.Context, src canonicalSource) (vision.Analysis, error) {
	analyzer, err := s.skinAnalyzer()
	if err != nil {
		return vision.Analysis{}, err
	}
	return s.analyzeSkin(ctx, analyzer, analysisIdentity(src.Identity), src.Image)
}

// analysisFor maps a canonical analysis onto the image a caller will actually
// process (a preview width or the print render source). Face geometry is
// scaled; the soft mask is resampled bilinearly.
func analysisFor(a vision.Analysis, from, to image.Rectangle) (*image.Gray, []image.Rectangle) {
	mask := a.SkinMask
	if mask != nil && (mask.Bounds().Dx() != to.Dx() || mask.Bounds().Dy() != to.Dy()) {
		mask = resizeSkinMask(mask, to.Dx(), to.Dy())
	}
	return mask, scaleFaceRegions(a.Faces, from, to)
}

// previewDeadline bounds one preview render; callers also cancel through the
// request context when the browser abandons the request.
const previewDeadline = 45 * time.Second
