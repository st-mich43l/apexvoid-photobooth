package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/cache"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/templates"
)

// Photo enhancement (PE-1) integration:
//
//	session start  → the current enhancement settings are frozen into sessions.enhancement
//	finalize       → each selected photo is loaded from its original (or its non-destructive
//	                 edit), reduced to the resolution its frame window needs, graded, and only
//	                 then handed to templates.Render; frame artwork is drawn afterwards and is
//	                 never graded
//	re-compose     → the same path with the session's own snapshot (never the live settings)
//	failure        → the whole frame is rendered from unenhanced photos, the composed media
//	                 records why, and a structured warning is logged
//
// Originals are only read. Nothing enhanced is written except the composed image itself.

const (
	enhanceFinalizeTimeout = 2 * time.Minute
	enhancePreviewCacheMB  = 48
	maxLUTUploadBytes      = lut.MaxFileBytes
)

// enhancementRecord is stored on a composed image (media.enhancement).
type enhancementRecord struct {
	Applied             bool                             `json:"applied"`
	PresetID            string                           `json:"presetId,omitempty"`
	PresetVersion       int                              `json:"presetVersion,omitempty"`
	Intensity           float64                          `json:"intensity"`
	Engine              string                           `json:"engine,omitempty"`
	Photos              int                              `json:"photos,omitempty"`
	DurationMs          int64                            `json:"durationMs,omitempty"`
	Fallback            string                           `json:"fallback,omitempty"`
	BeautyProfile       string                           `json:"beautyProfile,omitempty"`
	BeautyApplied       bool                             `json:"beautyApplied,omitempty"`
	BeautyModel         *enhancement.BeautyModelIdentity `json:"beautyModel,omitempty"`
	BeautyFallback      string                           `json:"beautyFallback,omitempty"`
	NoFacePhotos        int                              `json:"noFacePhotos,omitempty"`
	SkippedBeautyPhotos int                              `json:"skippedBeautyPhotos,omitempty"`
	AnalysisRecipe      string                           `json:"analysisRecipe,omitempty"`
	// Compatibility says why this render may not be pixel-identical to what the
	// session would have produced when it was shot.
	Compatibility string `json:"compatibility,omitempty"`
}

// compatibility names what a stored snapshot cannot guarantee in this build.
func compatibility(snap enhancement.Snapshot) string {
	switch {
	case snap.Engine == "":
		return "processing_version_unrecorded"
	case snap.Engine != enhancement.ProcessingVersion:
		return "processing_version_differs"
	case snap.Beauty.Enabled && snap.BeautyModel == nil:
		return "analysis_recipe_unrecorded"
	}
	return ""
}

func (r enhancementRecord) String() string {
	b, _ := json.Marshal(r)
	return string(b)
}

func (s *Service) skinAnalyzer() (vision.Analyzer, error) {
	if s.visionOverride != nil {
		return s.visionOverride, nil
	}
	s.visionMu.Lock()
	defer s.visionMu.Unlock()
	if !s.visionTried {
		s.visionAnalyzer, s.visionErr = vision.NewBundledAnalyzer(2)
		s.visionTried = true
	}
	if s.visionErr != nil {
		return nil, s.visionErr
	}
	return s.visionAnalyzer, nil
}

// SkinEnhancementStatus reports local runtime readiness without contacting a
// network service. Loading happens only through the same pinned bundled assets
// used when a session requests skin enhancement.
func (s *Service) SkinEnhancementStatus() vision.Status {
	if s.inBooth() {
		return vision.Status{}
	}
	if s.visionOverride == nil {
		if !s.visionMu.TryLock() {
			return vision.Status{State: vision.StateInitializing, Version: enhancement.ProcessingVersion}
		}
		s.visionMu.Unlock()
	}
	_, err := s.skinAnalyzer()
	if err == nil {
		return vision.Status{State: vision.StateReady, Version: enhancement.ProcessingVersion}
	}
	state := vision.StateError
	if errors.Is(err, vision.ErrUnavailable) {
		state = vision.StateUnavailable
	}
	return vision.Status{State: state, Version: enhancement.ProcessingVersion, Message: err.Error()}
}

// RecheckSkinEnhancement tries to load the runtime again after a failure, then
// reports the status.
func (s *Service) RecheckSkinEnhancement() vision.Status {
	if s.inBooth() {
		return vision.Status{}
	}
	if s.visionMu.TryLock() {
		if s.visionErr != nil {
			s.visionTried = false
		}
		s.visionMu.Unlock()
	}
	return s.SkinEnhancementStatus()
}

func currentBeautyModelIdentity() enhancement.BeautyModelIdentity {
	m := vision.BundledModelIdentity()
	return enhancement.BeautyModelIdentity{
		Runtime: m.Runtime, RuntimeSHA256: m.RuntimeSHA256,
		Detector: m.Detector, DetectorVersion: m.DetectorVersion, DetectorSHA256: m.DetectorSHA256,
		Segmenter: m.Segmenter, SegmenterVersion: m.SegmenterVersion, SegmenterSHA256: m.SegmenterSHA256,
		Preprocessing: m.Preprocessing,
	}
}

// pinBeauty records what a new session's skin enhancement was set up with.
func pinBeauty(snap *enhancement.Snapshot) {
	if !snap.Beauty.Enabled {
		return
	}
	model := currentBeautyModelIdentity()
	snap.BeautyModel = &model
	snap.AnalysisRecipe = canonicalVersion
}

// snapshotEnhancement freezes the current enhancement settings for a new session.
// A failure leaves the session unenhanced (consistent: ” means none) and is logged.
func (s *Service) snapshotEnhancement(sessionID string) {
	st := s.settings.Get().Enhancement
	snap := s.effectiveSnapshot(st.Enabled, st.DefaultPresetID, st.DefaultIntensity, st.Beauty)
	pinBeauty(&snap)
	if snap.Fallback != "" {
		s.log.Warn("enhancement style unavailable; the session uses Original", "session_id", sessionID, "preset_id", st.DefaultPresetID, "fallback_reason", snap.Fallback)
	}
	if err := s.store.SetEnhancement(sessionID, snap.String()); err != nil {
		s.log.Warn("enhancement snapshot not stored; the session is not enhanced", "session_id", sessionID, "error", err.Error())
	}
}

// photoLoader decodes a set of photos in order, passing each through the transform.
type photoLoader func(each photoTransform) ([]image.Image, error)

// sessionPhotos loads the session's photos for composition, enhanced according to
// its snapshot. The returned record is stored with the composed image ("" when the
// session has no active enhancement).
func (s *Service) sessionPhotos(sessionID string, t templates.Template) ([]image.Image, string, error) {
	return s.renderPhotos(context.Background(), sessionID, t, func(each photoTransform) ([]image.Image, error) {
		return s.photoImages(sessionID, each)
	})
}

// renderPhotos is sessionPhotos for any ordered choice of the session's photos:
// the print path and the guest's composition preview both use it, so a preview
// cannot be rendered differently from what is printed.
func (s *Service) renderPhotos(parent context.Context, sessionID string, t templates.Template, load photoLoader) ([]image.Image, string, error) {
	raw, err := s.store.Enhancement(sessionID)
	if err != nil {
		return nil, "", err
	}
	snap, perr := enhancement.ParseSnapshot(raw)
	if perr != nil {
		s.log.Warn("enhancement snapshot unreadable; photos are used unenhanced", "session_id", sessionID, "fallback_reason", "snapshot_unreadable")
		imgs, err := load(nil)
		return imgs, enhancementRecord{Fallback: "snapshot_unreadable"}.String(), err
	}
	if !snap.Active() {
		imgs, err := load(nil)
		return imgs, "", err
	}
	rec := enhancementRecord{PresetID: snap.PresetID, PresetVersion: snap.PresetVersion, Intensity: snap.Intensity, Engine: snap.Engine, BeautyProfile: snap.Beauty.Profile, Compatibility: compatibility(snap)}
	if snap.Beauty.Enabled {
		rec.AnalysisRecipe = canonicalVersion
	}
	ctx, cancel := context.WithTimeout(parent, enhanceFinalizeTimeout)
	defer cancel()
	start := time.Now()
	var inW, inH, outW, outH int
	currentModel := currentBeautyModelIdentity()
	imgs, err := load(func(id, sha, contentSHA string, img image.Image) (image.Image, error) {
		src := renderSource(t, img)
		cfg, err := s.presets.Config(snap, enhancement.Seed(id, sha))
		if err != nil {
			reason := fallbackReason(err)
			if reason == "processing_failed" {
				reason = "configuration_invalid"
			}
			return nil, &enhanceError{reason: reason, err: err}
		}
		var out image.Image
		if cfg.Beauty.Enabled {
			if snap.Engine != enhancement.ProcessingVersion {
				return nil, &enhanceError{
					reason: "beauty_processing_version_unavailable",
					err:    fmt.Errorf("session requires %s but this build provides %s", snap.Engine, enhancement.ProcessingVersion),
				}
			}
			if snap.AnalysisRecipe != "" && snap.AnalysisRecipe != canonicalVersion {
				return nil, &enhanceError{reason: "beauty_analysis_recipe_unavailable", err: fmt.Errorf("session requires analysis recipe %s but this build provides %s", snap.AnalysisRecipe, canonicalVersion)}
			}
			if snap.BeautyModel != nil && *snap.BeautyModel != currentModel {
				return nil, &enhanceError{reason: "beauty_model_unavailable", err: errors.New("the model assets pinned by this session are unavailable in this build")}
			}
			// The same canonical analysis the previews use: one analysis per
			// photo content, taken before the print-resolution reduction so a
			// small face in a group is never lost to the frame window size.
			if _, analyzerErr := s.skinAnalyzer(); analyzerErr != nil {
				return nil, &enhanceError{reason: "beauty_unavailable", err: analyzerErr}
			}
			canon := canonicalSource{Identity: contentSHA, Image: canonicalImage(img)}
			analysis, analysisErr := s.canonicalAnalysis(ctx, canon)
			if analysisErr != nil {
				return nil, &enhanceError{reason: "beauty_analysis_failed", err: analysisErr}
			}
			if len(analysis.Faces) == 0 {
				rec.NoFacePhotos++
			}
			if !hasSkinMask(analysis.SkinMask) {
				rec.SkippedBeautyPhotos++
			}
			mask, regions := analysisFor(analysis, canon.Image.Bounds(), src.Bounds())
			out, err = s.processSkin(ctx, src, cfg, mask, regions)
		} else {
			out, err = s.enh.Process(ctx, src, cfg)
		}
		if err != nil {
			reason := fallbackReason(err)
			if cfg.Beauty.Enabled {
				reason = "beauty_processing_failed"
			}
			return nil, &enhanceError{reason: reason, err: err}
		}
		inW, inH = img.Bounds().Dx(), img.Bounds().Dy()
		outW, outH = out.Bounds().Dx(), out.Bounds().Dy()
		return out, nil
	})
	rec.DurationMs = time.Since(start).Milliseconds()
	if err == nil {
		rec.Photos = len(imgs)
		rec.BeautyApplied = snap.Beauty.Enabled && rec.SkippedBeautyPhotos < len(imgs)
		if rec.BeautyApplied {
			model := currentModel
			rec.BeautyModel = &model
		}
		rec.Applied = rec.BeautyApplied || (snap.Enabled && snap.PresetID != presets.OriginalID && snap.Intensity > 0)
		if snap.Beauty.Enabled && rec.SkippedBeautyPhotos == len(imgs) && !rec.Applied {
			if rec.NoFacePhotos == len(imgs) {
				rec.Fallback = "no_face_detected"
			} else {
				rec.Fallback = "no_reliable_skin_mask"
			}
		}
		s.log.Info("photo enhancement applied", "session_id", sessionID, "preset_id", snap.PresetID, "preset_version", snap.PresetVersion,
			"intensity", snap.Intensity, "engine", snap.Engine, "photos", len(imgs), "input_size", fmt.Sprintf("%dx%d", inW, inH),
			"output_size", fmt.Sprintf("%dx%d", outW, outH), "duration_ms", rec.DurationMs)
		return imgs, rec.String(), nil
	}
	if parent.Err() != nil {
		return nil, "", parent.Err() // the caller gave up: a fallback image would be of no use to anyone
	}
	var ee *enhanceError
	if snap.Beauty.Enabled && errors.As(err, &ee) && len(ee.reason) >= len("beauty_") && ee.reason[:len("beauty_")] == "beauty_" {
		// A PE-2 runtime failure must not discard a valid PE-1 look or mix only
		// some beauty-processed photos into one finished frame.
		rec.NoFacePhotos = 0
		rec.BeautyApplied = false
		rec.BeautyFallback = ee.reason
		colorOnly := snap
		colorOnly.Beauty = enhancement.BeautyConfig{}
		imgs, colorErr := load(func(id, sha, _ string, img image.Image) (image.Image, error) {
			cfg, configErr := s.presets.Config(colorOnly, enhancement.Seed(id, sha))
			if configErr != nil {
				return nil, configErr
			}
			return s.enh.Process(ctx, renderSource(t, img), cfg)
		})
		if colorErr == nil {
			rec.Applied = snap.Enabled && snap.PresetID != presets.OriginalID && snap.Intensity > 0
			rec.Photos = len(imgs)
			rec.Fallback = "beauty_runtime_unavailable_color_only"
			rec.DurationMs = time.Since(start).Milliseconds()
			s.log.Warn("skin enhancement failed; PE-1 color processing was retained for the complete frame", "session_id", sessionID, "fallback_reason", ee.reason, "duration_ms", rec.DurationMs)
			return imgs, rec.String(), nil
		}
		err = colorErr
	}
	// never mix enhanced and unenhanced photos in one frame: start again from the originals
	rec.Fallback = "photo_load_failed"
	ee = nil
	if errors.As(err, &ee) {
		rec.Fallback = ee.reason
	}
	s.log.Warn("photo enhancement not applied; the frame uses unenhanced photos", "session_id", sessionID, "preset_id", snap.PresetID,
		"preset_version", snap.PresetVersion, "fallback_reason", rec.Fallback, "duration_ms", rec.DurationMs, "error", err.Error())
	imgs, err = load(nil)
	return imgs, rec.String(), err
}

// processSkin applies a recipe with skin enhancement. A photo without a face has
// no mask: that is not a failure, the photo simply gets the rest of the recipe.
// (The analyzer returns no mask at all in that case, and the engine refuses a
// nil mask, which used to turn one faceless photo into a whole-frame fallback.)
func (s *Service) processSkin(ctx context.Context, src image.Image, cfg enhancement.Config, mask *image.Gray, regions []image.Rectangle) (image.Image, error) {
	if mask == nil {
		cfg.Beauty = enhancement.BeautyConfig{}
		return s.enh.Process(ctx, src, cfg)
	}
	return s.enh.ProcessWithSkinRegions(ctx, src, cfg, mask, regions)
}

func hasSkinMask(mask *image.Gray) bool {
	if mask == nil {
		return false
	}
	for _, alpha := range mask.Pix {
		if alpha != 0 {
			return true
		}
	}
	return false
}

func (s *Service) analyzeSkin(ctx context.Context, analyzer vision.Analyzer, sourceIdentity string, src image.Image) (vision.Analysis, error) {
	key := vision.AnalysisCacheKey(sourceIdentity, src.Bounds())
	return s.visionCache.GetOrAnalyze(ctx, key, func(ctx context.Context) (vision.Analysis, error) {
		if s.live != nil {
			defer s.live.yield()() // a photograph comes before the preview
		}
		return analyzer.Analyze(ctx, src)
	})
}

// resizeSkinMask maps an ephemeral analysis mask to the reduced image used for
// print composition. Bilinear interpolation keeps the segmentation confidence
// soft at the boundary; it does not persist mask data or change the source.
func resizeSkinMask(src *image.Gray, width, height int) *image.Gray {
	if src == nil || width <= 0 || height <= 0 {
		return nil
	}
	sb := src.Bounds()
	dst := image.NewGray(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		sy := (float64(y)+0.5)*float64(sb.Dy())/float64(height) - 0.5
		y0 := max(0, min(sb.Dy()-1, int(math.Floor(sy))))
		y1 := min(sb.Dy()-1, y0+1)
		fy := max(0, min(1, sy-float64(y0)))
		for x := 0; x < width; x++ {
			sx := (float64(x)+0.5)*float64(sb.Dx())/float64(width) - 0.5
			x0 := max(0, min(sb.Dx()-1, int(math.Floor(sx))))
			x1 := min(sb.Dx()-1, x0+1)
			fx := max(0, min(1, sx-float64(x0)))
			v00 := float64(src.GrayAt(sb.Min.X+x0, sb.Min.Y+y0).Y)
			v10 := float64(src.GrayAt(sb.Min.X+x1, sb.Min.Y+y0).Y)
			v01 := float64(src.GrayAt(sb.Min.X+x0, sb.Min.Y+y1).Y)
			v11 := float64(src.GrayAt(sb.Min.X+x1, sb.Min.Y+y1).Y)
			top := v00 + (v10-v00)*fx
			bottom := v01 + (v11-v01)*fx
			dst.SetGray(x, y, color.Gray{Y: uint8(math.Round(top + (bottom-top)*fy))})
		}
	}
	return dst
}

type enhanceError struct {
	reason string
	err    error
}

func (e *enhanceError) Error() string { return e.reason + ": " + e.err.Error() }
func (e *enhanceError) Unwrap() error { return e.err }

func fallbackReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, enhancement.ErrLUTMissing):
		return "lut_unavailable"
	case errors.Is(err, enhancement.ErrTooLarge):
		return "image_too_large"
	case errors.Is(err, enhancement.ErrInvalidImage):
		return "invalid_image"
	}
	return "processing_failed"
}

// scaleFaceRegions maps detector geometry into the image that the pixel pass
// will process. Face bounds affect smoothing scale only; the resized semantic
// skin mask remains the gate for changed pixels.
func scaleFaceRegions(faces []vision.Face, from, to image.Rectangle) []image.Rectangle {
	if len(faces) == 0 || from.Empty() || to.Empty() {
		return nil
	}
	regions := make([]image.Rectangle, 0, len(faces))
	for _, face := range faces {
		b := face.Bounds.Intersect(from)
		if b.Empty() {
			continue
		}
		x0 := to.Min.X + (b.Min.X-from.Min.X)*to.Dx()/from.Dx()
		y0 := to.Min.Y + (b.Min.Y-from.Min.Y)*to.Dy()/from.Dy()
		x1 := to.Min.X + ((b.Max.X-from.Min.X)*to.Dx()+from.Dx()-1)/from.Dx()
		y1 := to.Min.Y + ((b.Max.Y-from.Min.Y)*to.Dy()+from.Dy()-1)/from.Dy()
		region := image.Rect(x0, y0, x1, y1).Intersect(to)
		if !region.Empty() {
			regions = append(regions, region)
		}
	}
	return regions
}

// renderSource reduces a photo towards the resolution its largest frame window
// needs (never below it, never upscaled), so grading a 24 MP capture costs only
// what the print can show. It uses an integer box reduction (each source pixel
// read once, no aliasing) and only when the window needs half the resolution
// or less; the compositor still performs the final resample, as it always has.
func renderSource(t templates.Template, img image.Image) image.Image {
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return img
	}
	need := 0.0
	for _, sc := range t.SlotCrops(b.Dx(), b.Dy()) {
		need = math.Max(need, math.Max(float64(sc.Window.Dx())/float64(b.Dx()), float64(sc.Window.Dy())/float64(b.Dy())))
	}
	if need <= 0 {
		return img
	}
	k := int(math.Floor(1 / need))
	if k < 2 {
		return img
	}
	return media.ShrinkBox(img, k)
}

// ---- operator API ----

// EnhancementPresets lists the styles: built-ins in their fixed order, then custom styles.
func (s *Service) EnhancementPresets() []presets.Preset { return s.presets.List() }

// ImportEnhancementLUT adds a custom style from a 3D .cube LUT (base64 file content).
// The file is validated and stored once in the library; the source file is not needed afterwards.
func (s *Service) ImportEnhancementLUT(name, dataBase64 string) (presets.Preset, error) {
	if err := s.operatorOnly(); err != nil {
		return presets.Preset{}, err
	}
	if err := s.guardWrite(); err != nil {
		return presets.Preset{}, err
	}
	if base64.StdEncoding.DecodedLen(len(dataBase64)) > maxLUTUploadBytes+3 {
		return presets.Preset{}, newUserErr("This LUT file is larger than 16 MB.", "Use a 3D LUT of 65³ points or fewer.")
	}
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return presets.Preset{}, newUserErr("The LUT file could not be read.", "Choose the .cube file again.")
	}
	p, err := s.presets.ImportLUT(name, data)
	if err != nil {
		switch {
		case errors.Is(err, presets.ErrLogLUT):
			return presets.Preset{}, newUserErr(err.Error(), "Use a LUT made for normal photos (sRGB / Rec.709 display).")
		case errors.Is(err, lut.ErrUnsupported1D):
			return presets.Preset{}, newUserErr(err.Error(), "")
		}
		return presets.Preset{}, newUserErr("This LUT cannot be used: "+err.Error(), "Use a valid 3D .cube LUT.")
	}
	s.log.Info("enhancement LUT imported", "preset_id", p.ID, "lut_sha256", p.LUT.SHA256, "lut_size", p.LUT.Size)
	return p, nil
}

// RemoveEnhancementPreset removes a custom style. Sessions that used it keep their look:
// its LUT stays in the library.
func (s *Service) RemoveEnhancementPreset(id string) error {
	if err := s.operatorOnly(); err != nil {
		return err
	}
	if err := s.guardWrite(); err != nil {
		return err
	}
	if s.settings.Get().Enhancement.DefaultPresetID == id {
		return newUserErr("This style is the default style.", "Choose another default style first.")
	}
	if err := s.presets.Remove(id); err != nil {
		return newUserErr(err.Error(), "")
	}
	return nil
}

// enhancementPreview renders a preview with the colour style only (no beauty).
func (s *Service) enhancementPreview(ctx context.Context, source, presetID string, intensity float64, width int) ([]byte, error) {
	return s.enhancementPreviewWithBeauty(ctx, source, presetID, intensity, width, enhancement.BeautyConfig{})
}

// enhancementPreviewWithBeauty renders exactly what a session would produce for
// the same settings: the same effective snapshot, the same content identity and
// the same canonical analysis as the print path, reduced to the preview width.
// source is "sample" or a media ID; "latest" is accepted for compatibility but
// callers should resolve it once with ResolveEnhancementSource.
func (s *Service) enhancementPreviewWithBeauty(ctx context.Context, source, presetID string, intensity float64, width int, beauty enhancement.BeautyConfig) ([]byte, error) {
	if _, ok := s.presets.Get(presetID); !ok {
		return nil, fmt.Errorf("%w: unknown style", ErrPreviewBadRequest)
	}
	if math.IsNaN(intensity) {
		intensity = 0
	}
	width = max(64, min(width, canonicalAnalysisSide))
	intensity = math.Max(0, math.Min(1, intensity))
	if beauty.Enabled {
		if err := beauty.Validate(); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrPreviewBadRequest, err)
		}
	}
	var (
		canon canonicalSource
		seed  = enhancement.Seed("sample")
		owner = ""
	)
	if source == "" || source == sampleSourceID {
		canon = sampleCanonical()
	} else {
		m, err := s.photoForSource(source)
		if err != nil {
			return nil, err
		}
		if canon, err = s.loadCanonical(m); err != nil {
			return nil, err
		}
		seed, owner = enhancement.Seed(m.ID, m.SHA256), m.ID
	}
	return s.renderPreview(ctx, s.enhCache, canon, owner, s.effectiveSnapshot(true, presetID, intensity, beauty), seed, width)
}

// renderPreview renders one canonical source with a complete recipe, cached in
// store by everything that can change the pixels.
func (s *Service) renderPreview(ctx context.Context, store *cache.Cache, canon canonicalSource, owner string, snap enhancement.Snapshot, seed uint64, width int) ([]byte, error) {
	cfg, err := s.presets.Config(snap, seed)
	if err != nil {
		return nil, err
	}
	lutSum := ""
	if snap.LUT != nil {
		lutSum = snap.LUT.SHA256
	}
	identity := analysisIdentity(canon.Identity)
	if owner != "" {
		identity += "|" + owner // the grain seed follows the media record
	}
	cb := canon.Image.Bounds()
	if width > cb.Dx() && width > cb.Dy() {
		width = max(cb.Dx(), cb.Dy())
	}
	key := cache.Key(identity, snap.PresetID+"@"+strconv.Itoa(snap.PresetVersion), cfg.Hash(), lutSum, enhancement.ProcessingVersion, strconv.Itoa(width))
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, previewDeadline)
	defer cancel()
	data, hit, err := store.Do(ctx, key, func() ([]byte, error) {
		img := media.Fit(canon.Image, width, width)
		var out image.Image
		var err error
		if cfg.Beauty.Enabled {
			analysis, aerr := s.canonicalAnalysis(ctx, canon)
			if aerr != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, fmt.Errorf("%w: %v", ErrPreviewUnavailable, aerr)
			}
			mask, regions := analysisFor(analysis, cb, img.Bounds())
			out, err = s.processSkin(ctx, img, cfg, mask, regions)
		} else {
			out, err = s.enh.Process(ctx, img, cfg)
		}
		if err != nil {
			return nil, err
		}
		return media.EncodeJPEG(out, 85)
	})
	s.log.Debug("enhancement preview", "preset_id", snap.PresetID, "preset_version", snap.PresetVersion, "cache_hit", hit, "width", width, "duration_ms", time.Since(started).Milliseconds())
	return data, err
}
