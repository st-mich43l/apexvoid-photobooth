package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/cache"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// PE-3.1 Enhancement Studio (operator only).
//
// One render call returns a Before and an After cut from the same decoded
// source, together with a description of what the After really contains. The
// two images are then fetched by key, so the description can never belong to a
// different picture from the one on screen. The studio changes nothing until
// ApplyStudioLook, and no studio call touches a session.

// StudioLook is the booth's enhancement configuration, as edited in the studio.
// The JSON names are those of the settings object.
type StudioLook struct {
	Enabled          bool                     `json:"enabled"` // colour grading
	DefaultPresetID  string                   `json:"defaultPresetId"`
	DefaultIntensity float64                  `json:"defaultIntensity"`
	Beauty           enhancement.BeautyConfig `json:"beauty"`
}

// StudioPreviewRequest asks for one comparison. Seq must increase with every
// request; a newer one cancels the render still running for an older one.
type StudioPreviewRequest struct {
	Source string     `json:"source"` // "sample" or a media ID, never "latest"
	Look   StudioLook `json:"look"`
	Width  int        `json:"width"` // longest side; 0 = the photo's full resolution
	Seq    int64      `json:"seq"`
}

// StudioColor is the colour grading the After really received.
type StudioColor struct {
	Applied   bool    `json:"applied"`
	PresetID  string  `json:"presetId"`
	Intensity float64 `json:"intensity"`
	Fallback  string  `json:"fallback,omitempty"`
}

// StudioBeauty is the skin enhancement the After really received.
type StudioBeauty struct {
	Requested bool                     `json:"requested"`
	Applied   bool                     `json:"applied"`
	Reason    string                   `json:"reason,omitempty"` // why it was requested and not applied
	Config    enhancement.BeautyConfig `json:"config"`
}

// StudioPreview describes one rendered comparison.
type StudioPreview struct {
	Seq               int64        `json:"seq"`
	Superseded        bool         `json:"superseded"` // a newer request replaced this one; there are no images
	Source            string       `json:"source"`
	SourceRevision    string       `json:"sourceRevision"` // changes when the photo's content changes
	BeforeKey         string       `json:"beforeKey"`
	AfterKey          string       `json:"afterKey"`
	Width             int          `json:"width"`
	Height            int          `json:"height"`
	SourceWidth       int          `json:"sourceWidth"`
	SourceHeight      int          `json:"sourceHeight"`
	FullResolution    bool         `json:"fullResolution"` // the images have every pixel of the source
	ConfigHash        string       `json:"configHash"`
	ProcessingVersion string       `json:"processingVersion"`
	AnalysisRecipe    string       `json:"analysisRecipe"`
	Color             StudioColor  `json:"color"`
	Beauty            StudioBeauty `json:"beauty"`
	Faces             int          `json:"faces"` // -1: the photo was not analysed
	AnalysisMs        int64        `json:"analysisMs"`
	RenderMs          int64        `json:"renderMs"`
	Cached            bool         `json:"cached"`
}

// StudioFace is one detected face in coordinates relative to the picture (0..1).
type StudioFace struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	W          float64 `json:"w"`
	H          float64 `json:"h"`
	Confidence float64 `json:"confidence"`
}

// StudioAnalysis is what the inspector shows. It holds geometry only, is never
// stored, and identifies nobody.
type StudioAnalysis struct {
	Source         string       `json:"source"`
	SourceRevision string       `json:"sourceRevision"`
	Faces          []StudioFace `json:"faces"`
	SkinCoverage   float64      `json:"skinCoverage"` // share of the picture the mask would change
	AnalysisMs     int64        `json:"analysisMs"`
	Cached         bool         `json:"cached"`
}

// StudioApplyResult answers ApplyStudioLook.
type StudioApplyResult struct {
	Conflict bool               `json:"conflict"` // the booth settings changed since the draft was started; nothing was saved
	Saved    StudioLook         `json:"saved"`    // what the booth uses now
	Settings *settings.Settings `json:"settings,omitempty"`
}

type studioState struct {
	mu     sync.Mutex
	seq    int64
	cancel context.CancelFunc
	full   sync.Mutex // one full-resolution render at a time
}

// begin makes seq the newest request. ok is false when a newer one already ran.
func (st *studioState) begin(seq int64) (context.Context, context.CancelFunc, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if seq < st.seq {
		return nil, nil, false
	}
	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), previewDeadline)
	st.seq, st.cancel = seq, cancel
	return ctx, cancel, true
}

func (st *studioState) superseded(seq int64) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return seq < st.seq
}

// studioSource is one decoded source: the picture to render and the canonical
// image its analysis runs on, both from the same bytes.
type studioSource struct {
	canon   canonicalSource
	full    image.Image // nil unless full resolution was asked for
	owner   string      // media ID: the grain seed follows it
	seed    uint64
	sourceW int
	sourceH int
}

func (s *Service) studioSource(source string, full bool) (studioSource, error) {
	if source == sampleSourceID {
		c := sampleCanonical()
		return studioSource{canon: c, seed: enhancement.Seed(sampleSourceID), sourceW: sampleCanonicalW, sourceH: sampleCanonicalH}, nil
	}
	if source == "" || source == "latest" {
		return studioSource{}, fmt.Errorf("%w: choose a specific photo", ErrPreviewBadRequest)
	}
	m, err := s.photoForSource(source)
	if err != nil {
		return studioSource{}, err
	}
	out := studioSource{owner: m.ID, seed: enhancement.Seed(m.ID, m.SHA256), sourceW: m.Width, sourceH: m.Height}
	if !full {
		if out.canon, err = s.loadCanonical(m); err != nil {
			return studioSource{}, err
		}
		return out, nil
	}
	path, err := s.store.FilePath(m.ID, "edited")
	if err != nil {
		return studioSource{}, ErrPreviewSourceNotFound
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return studioSource{}, ErrPreviewSourceNotFound
	}
	img, err := media.Decode(data)
	if err != nil {
		return studioSource{}, err
	}
	out.full = img
	out.sourceW, out.sourceH = img.Bounds().Dx(), img.Bounds().Dy()
	out.canon = canonicalSource{Identity: contentSum(data), Image: canonicalImage(img)}
	return out, nil
}

func (s *Service) validStudioLook(l StudioLook) error {
	if _, ok := s.presets.Get(l.DefaultPresetID); !ok {
		return fmt.Errorf("%w: unknown style", ErrPreviewBadRequest)
	}
	if math.IsNaN(l.DefaultIntensity) || l.DefaultIntensity < 0 || l.DefaultIntensity > 1 {
		return fmt.Errorf("%w: intensity must be between 0 and 1", ErrPreviewBadRequest)
	}
	if l.Beauty.Enabled {
		if err := l.Beauty.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrPreviewBadRequest, err)
		}
	}
	return nil
}

// RenderStudioPreview renders the comparison for one draft. It follows the
// print path's rules: the same effective snapshot and canonical analysis, and
// the same fallback to colour only when skin enhancement cannot run.
func (s *Service) RenderStudioPreview(req StudioPreviewRequest) (StudioPreview, error) {
	if err := s.operatorOnly(); err != nil {
		return StudioPreview{}, err
	}
	out := StudioPreview{Seq: req.Seq, Source: req.Source, Faces: -1, ProcessingVersion: enhancement.ProcessingVersion, AnalysisRecipe: canonicalVersion}
	if err := s.validStudioLook(req.Look); err != nil {
		return out, studioError(err)
	}
	ctx, cancel, ok := s.studio.begin(req.Seq)
	if !ok {
		out.Superseded = true
		return out, nil
	}
	defer cancel()
	superseded := func(err error) (StudioPreview, error) {
		if s.studio.superseded(req.Seq) {
			out.Superseded, out.BeforeKey, out.AfterKey = true, "", ""
			return out, nil
		}
		return out, studioError(err)
	}
	full := req.Width <= 0
	if full {
		s.studio.full.Lock()
		defer s.studio.full.Unlock()
		if err := ctx.Err(); err != nil {
			return superseded(err)
		}
	}
	src, err := s.studioSource(req.Source, full)
	if err != nil {
		return superseded(err)
	}
	canonBounds := src.canon.Image.Bounds()
	var img image.Image
	switch {
	case src.full != nil:
		img = src.full
	case full:
		img = src.canon.Image // the sample scene has no larger original
	default:
		w := max(64, min(req.Width, max(canonBounds.Dx(), canonBounds.Dy())))
		img = media.Fit(src.canon.Image, w, w)
	}
	out.Width, out.Height = img.Bounds().Dx(), img.Bounds().Dy()
	out.SourceWidth, out.SourceHeight = src.sourceW, src.sourceH
	out.FullResolution = out.Width >= src.sourceW && out.Height >= src.sourceH
	out.SourceRevision = src.canon.Identity

	look := req.Look
	snap := s.effectiveSnapshot(look.Enabled, look.DefaultPresetID, look.DefaultIntensity, look.Beauty)
	out.Color = StudioColor{PresetID: snap.PresetID, Intensity: snap.Intensity, Fallback: snap.Fallback,
		Applied: snap.Enabled && snap.PresetID != presets.OriginalID && snap.Intensity > 0}
	out.Beauty = StudioBeauty{Requested: snap.Beauty.Enabled, Config: snap.Beauty}
	cfg, err := s.presets.Config(snap, src.seed)
	if err != nil {
		return superseded(err)
	}

	var mask *image.Gray
	var regions []image.Rectangle
	if cfg.Beauty.Enabled {
		started := time.Now()
		analysis, aerr := s.canonicalAnalysis(ctx, src.canon)
		out.AnalysisMs = time.Since(started).Milliseconds()
		switch {
		case aerr != nil && ctx.Err() != nil:
			return superseded(ctx.Err())
		case aerr != nil:
			out.Beauty.Reason = "beauty_analysis_failed"
			if _, runtimeErr := s.skinAnalyzer(); runtimeErr != nil {
				out.Beauty.Reason = "beauty_unavailable"
			}
		default:
			out.Faces = len(analysis.Faces)
			switch {
			case len(analysis.Faces) == 0:
				out.Beauty.Reason = "no_face_detected"
			case !hasSkinMask(analysis.SkinMask):
				out.Beauty.Reason = "no_reliable_skin_mask"
			default:
				mask, regions = analysisFor(analysis, canonBounds, img.Bounds())
				out.Beauty.Applied = true
			}
		}
		if !out.Beauty.Applied {
			cfg.Beauty = enhancement.BeautyConfig{}
		}
	}

	started := time.Now()
	width := strconv.Itoa(out.Width) + "x" + strconv.Itoa(out.Height)
	lutSum := ""
	if snap.LUT != nil {
		lutSum = snap.LUT.SHA256
	}
	identity := analysisIdentity(src.canon.Identity)
	out.ConfigHash = cfg.Hash()
	out.BeforeKey = cache.Key("studio-before", identity, width)
	out.AfterKey = cache.Key("studio-after", identity, src.owner, out.ConfigHash, lutSum, enhancement.ProcessingVersion, width)
	quality := 90
	if _, _, err := s.enhCache.Do(ctx, out.BeforeKey, func() ([]byte, error) { return media.EncodeJPEG(img, quality) }); err != nil {
		return superseded(err)
	}
	_, hit, err := s.enhCache.Do(ctx, out.AfterKey, func() ([]byte, error) {
		var processed image.Image
		var perr error
		if cfg.Beauty.Enabled {
			processed, perr = s.processSkin(ctx, img, cfg, mask, regions)
		} else {
			processed, perr = s.enh.Process(ctx, img, cfg)
		}
		if perr != nil {
			return nil, perr
		}
		return media.EncodeJPEG(processed, quality)
	})
	if err != nil {
		return superseded(err)
	}
	// a result that came from the cache can still belong to an abandoned request
	if s.studio.superseded(req.Seq) {
		return superseded(context.Canceled)
	}
	out.Cached = hit
	out.RenderMs = time.Since(started).Milliseconds()
	s.log.Debug("studio preview", "preset_id", snap.PresetID, "width", out.Width, "cache_hit", hit, "analysis_ms", out.AnalysisMs, "render_ms", out.RenderMs, "beauty_reason", out.Beauty.Reason)
	return out, nil
}

// studioError words a preview failure for the operator.
func studioError(err error) error {
	switch {
	case errors.Is(err, ErrPreviewSourceNotFound):
		return newUserErr("That photo is not available any more.", "Choose another photo.")
	case errors.Is(err, ErrPreviewBadRequest):
		return newUserErr("The preview settings are not valid.", "Revert the changes and try again.")
	case errors.Is(err, context.DeadlineExceeded):
		return newUserErr("The preview took too long.", "Try again, or use a smaller preview.")
	}
	return newUserErr("The preview could not be made.", "Try again.")
}

// AnalyzeStudioSource runs (or reuses) the analysis of one source for the
// inspector and for face-detail zooming.
func (s *Service) AnalyzeStudioSource(source string) (StudioAnalysis, error) {
	if err := s.operatorOnly(); err != nil {
		return StudioAnalysis{}, err
	}
	out := StudioAnalysis{Source: source, Faces: []StudioFace{}}
	src, analysis, cached, ms, err := s.studioAnalysis(context.Background(), source)
	if err != nil {
		if errors.Is(err, ErrPreviewSourceNotFound) || errors.Is(err, ErrPreviewBadRequest) {
			return out, studioError(err)
		}
		return out, newUserErr("Skin analysis is not available.", "Colour styles still work. Check the runtime again.")
	}
	out.SourceRevision, out.Cached, out.AnalysisMs = src.canon.Identity, cached, ms
	b := src.canon.Image.Bounds()
	for _, f := range analysis.Faces {
		out.Faces = append(out.Faces, StudioFace{
			X: float64(f.Bounds.Min.X-b.Min.X) / float64(b.Dx()), Y: float64(f.Bounds.Min.Y-b.Min.Y) / float64(b.Dy()),
			W: float64(f.Bounds.Dx()) / float64(b.Dx()), H: float64(f.Bounds.Dy()) / float64(b.Dy()), Confidence: float64(f.Confidence),
		})
	}
	if analysis.SkinMask != nil && len(analysis.SkinMask.Pix) > 0 {
		sum := 0
		for _, a := range analysis.SkinMask.Pix {
			sum += int(a)
		}
		out.SkinCoverage = float64(sum) / 255 / float64(b.Dx()*b.Dy())
	}
	return out, nil
}

func (s *Service) studioAnalysis(ctx context.Context, source string) (studioSource, vision.Analysis, bool, int64, error) {
	src, err := s.studioSource(source, false)
	if err != nil {
		return src, vision.Analysis{}, false, 0, err
	}
	_, cached := s.visionCache.Get(vision.AnalysisCacheKey(analysisIdentity(src.canon.Identity), src.canon.Image.Bounds()))
	ctx, cancel := context.WithTimeout(ctx, previewDeadline)
	defer cancel()
	started := time.Now()
	analysis, err := s.canonicalAnalysis(ctx, src.canon)
	return src, analysis, cached, time.Since(started).Milliseconds(), err
}

// studioOverlay draws one inspector layer as a transparent PNG the size of the
// canonical image: "mask" (where skin enhancement acts, magenta) or "protected"
// (the eyes, nose, mouth and ear areas kept out of it, cyan).
func (s *Service) studioOverlay(ctx context.Context, source, layer string) ([]byte, error) {
	if layer != "mask" && layer != "protected" {
		return nil, ErrPreviewBadRequest
	}
	src, analysis, _, _, err := s.studioAnalysis(ctx, source)
	if err != nil {
		return nil, err
	}
	b := src.canon.Image.Bounds()
	alpha := analysis.SkinMask
	tint := color.NRGBA{R: 255, G: 0, B: 200}
	if layer == "protected" {
		alpha = vision.ProtectionMap(b, analysis.Faces)
		tint = color.NRGBA{R: 0, G: 220, B: 255}
	}
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if alpha != nil {
		ab := alpha.Bounds()
		for y := 0; y < min(b.Dy(), ab.Dy()); y++ {
			for x := 0; x < min(b.Dx(), ab.Dx()); x++ {
				if a := alpha.GrayAt(ab.Min.X+x, ab.Min.Y+y).Y; a > 0 {
					tint.A = uint8(int(a) * 150 / 255)
					out.SetNRGBA(x, y, tint)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func lookOf(e settings.Enhancement) StudioLook {
	return StudioLook{Enabled: e.Enabled, DefaultPresetID: e.DefaultPresetID, DefaultIntensity: e.DefaultIntensity, Beauty: e.Beauty}
}

func sameLook(a, b StudioLook) bool {
	near := func(x, y float64) bool { return math.Abs(x-y) < 1e-6 }
	p, q := a.Beauty, b.Beauty
	// settings that never used skin enhancement store no profile name; the UI calls that "off"
	if p.Profile == "" {
		p.Profile = "off"
	}
	if q.Profile == "" {
		q.Profile = "off"
	}
	return a.Enabled == b.Enabled && a.DefaultPresetID == b.DefaultPresetID && near(a.DefaultIntensity, b.DefaultIntensity) &&
		p.Enabled == q.Enabled && p.Profile == q.Profile && p.ProtectSkinColors == q.ProtectSkinColors &&
		near(p.Smoothing, q.Smoothing) && near(p.ToneBalance, q.ToneBalance) && near(p.Illumination, q.Illumination) &&
		near(p.TexturePreservation, q.TexturePreservation) && near(p.RednessCorrection, q.RednessCorrection)
}

// ApplyStudioLook saves a draft as the booth's look. base is the saved look the
// draft started from: if the settings have changed since, nothing is written.
// Only the four look fields are changed. Sessions already started keep their
// own snapshot.
func (s *Service) ApplyStudioLook(base, next StudioLook) (StudioApplyResult, error) {
	if err := s.operatorOnly(); err != nil {
		return StudioApplyResult{}, err
	}
	if err := s.guardWrite(); err != nil {
		return StudioApplyResult{}, err
	}
	if err := s.validStudioLook(next); err != nil {
		return StudioApplyResult{}, studioError(err)
	}
	s.patchMu.Lock()
	defer s.patchMu.Unlock()
	st := s.settings.Get()
	if current := lookOf(st.Enhancement); !sameLook(current, base) {
		return StudioApplyResult{Conflict: true, Saved: current}, nil
	}
	st.Enhancement.Enabled, st.Enhancement.DefaultPresetID = next.Enabled, next.DefaultPresetID
	st.Enhancement.DefaultIntensity, st.Enhancement.Beauty = next.DefaultIntensity, next.Beauty
	if _, err := s.SaveSettings(st); err != nil {
		return StudioApplyResult{}, err
	}
	pub := s.publicSettings()
	return StudioApplyResult{Saved: lookOf(s.settings.Get().Enhancement), Settings: &pub}, nil
}
