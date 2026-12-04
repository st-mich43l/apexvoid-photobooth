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
	"os"
	"strconv"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/cache"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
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
}

func (r enhancementRecord) String() string {
	b, _ := json.Marshal(r)
	return string(b)
}

func (s *Service) skinAnalyzer() (*vision.RuntimeAnalyzer, error) {
	s.visionOnce.Do(func() { s.visionAnalyzer, s.visionErr = vision.NewBundledAnalyzer(2) })
	return s.visionAnalyzer, s.visionErr
}

// SkinEnhancementStatus reports local runtime readiness without contacting a
// network service. Loading happens only through the same pinned bundled assets
// used when a session requests skin enhancement.
func (s *Service) SkinEnhancementStatus() vision.Status {
	_, err := s.skinAnalyzer()
	if err != nil {
		return vision.Status{State: vision.StateUnavailable, Version: enhancement.ProcessingVersion, Message: err.Error()}
	}
	return vision.Status{State: vision.StateReady, Version: enhancement.ProcessingVersion}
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

// snapshotEnhancement freezes the current enhancement settings for a new session.
// A failure leaves the session unenhanced (consistent: ” means none) and is logged.
func (s *Service) snapshotEnhancement(sessionID string) {
	st := s.settings.Get().Enhancement
	snap := s.presets.SnapshotWithBeauty(st.Enabled, st.DefaultPresetID, st.DefaultIntensity, st.Beauty)
	if snap.Beauty.Enabled {
		model := currentBeautyModelIdentity()
		snap.BeautyModel = &model
	}
	if snap.Fallback != "" {
		s.log.Warn("enhancement style unavailable; the session uses Original", "session_id", sessionID, "preset_id", st.DefaultPresetID, "fallback_reason", snap.Fallback)
	}
	if err := s.store.SetEnhancement(sessionID, snap.String()); err != nil {
		s.log.Warn("enhancement snapshot not stored; the session is not enhanced", "session_id", sessionID, "error", err.Error())
	}
}

// sessionPhotos loads the session's photos for composition, enhanced according to
// its snapshot. The returned record is stored with the composed image ("" when the
// session has no active enhancement).
func (s *Service) sessionPhotos(sessionID string, t templates.Template) ([]image.Image, string, error) {
	raw, err := s.store.Enhancement(sessionID)
	if err != nil {
		return nil, "", err
	}
	snap, perr := enhancement.ParseSnapshot(raw)
	if perr != nil {
		s.log.Warn("enhancement snapshot unreadable; photos are used unenhanced", "session_id", sessionID, "fallback_reason", "snapshot_unreadable")
		imgs, err := s.photoImages(sessionID, nil)
		return imgs, enhancementRecord{Fallback: "snapshot_unreadable"}.String(), err
	}
	if !snap.Active() {
		imgs, err := s.photoImages(sessionID, nil)
		return imgs, "", err
	}
	rec := enhancementRecord{PresetID: snap.PresetID, PresetVersion: snap.PresetVersion, Intensity: snap.Intensity, Engine: snap.Engine, BeautyProfile: snap.Beauty.Profile}
	ctx, cancel := context.WithTimeout(context.Background(), enhanceFinalizeTimeout)
	defer cancel()
	start := time.Now()
	var inW, inH, outW, outH int
	currentModel := currentBeautyModelIdentity()
	imgs, err := s.photoImages(sessionID, func(id, sha, contentSHA string, img image.Image) (image.Image, error) {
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
			if snap.BeautyModel != nil && *snap.BeautyModel != currentModel {
				return nil, &enhanceError{reason: "beauty_model_unavailable", err: errors.New("the model assets pinned by this session are unavailable in this build")}
			}
			analyzer, analyzerErr := s.skinAnalyzer()
			if analyzerErr != nil {
				return nil, &enhanceError{reason: "beauty_unavailable", err: analyzerErr}
			}
			// Analyze before the print-resolution optimization. A small face in a
			// group may disappear when renderSource reduces a high-resolution
			// capture to the frame window size. The mask is then mapped to the
			// exact render source dimensions before pixel processing.
			analysis, analysisErr := s.analyzeSkin(ctx, analyzer, id+":"+sha+":"+contentSHA, img)
			if analysisErr != nil {
				return nil, &enhanceError{reason: "beauty_analysis_failed", err: analysisErr}
			}
			if len(analysis.Faces) == 0 {
				rec.NoFacePhotos++
			}
			if !hasSkinMask(analysis.SkinMask) {
				rec.SkippedBeautyPhotos++
			}
			mask := analysis.SkinMask
			if mask != nil && (mask.Bounds().Dx() != src.Bounds().Dx() || mask.Bounds().Dy() != src.Bounds().Dy()) {
				mask = resizeSkinMask(mask, src.Bounds().Dx(), src.Bounds().Dy())
			}
			regions := scaleFaceRegions(analysis.Faces, img.Bounds(), src.Bounds())
			out, err = s.enh.ProcessWithSkinRegions(ctx, src, cfg, mask, regions)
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
	var ee *enhanceError
	if snap.Beauty.Enabled && errors.As(err, &ee) && len(ee.reason) >= len("beauty_") && ee.reason[:len("beauty_")] == "beauty_" {
		// A PE-2 runtime failure must not discard a valid PE-1 look or mix only
		// some beauty-processed photos into one finished frame.
		rec.NoFacePhotos = 0
		rec.BeautyApplied = false
		rec.BeautyFallback = ee.reason
		colorOnly := snap
		colorOnly.Beauty = enhancement.BeautyConfig{}
		imgs, colorErr := s.photoImages(sessionID, func(id, sha, _ string, img image.Image) (image.Image, error) {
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
	imgs, err = s.photoImages(sessionID, nil)
	return imgs, rec.String(), err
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

// enhancementPreview renders a before/after preview (preset "original" = before)
// of the sample scene, the latest photo ("latest") or one photo (its media ID).
// Results are cached; identical concurrent requests are processed once.
func (s *Service) enhancementPreview(ctx context.Context, source, presetID string, intensity float64, width int) ([]byte, error) {
	return s.enhancementPreviewWithBeauty(ctx, source, presetID, intensity, width, enhancement.BeautyConfig{})
}

func (s *Service) enhancementPreviewWithBeauty(ctx context.Context, source, presetID string, intensity float64, width int, beauty enhancement.BeautyConfig) ([]byte, error) {
	if _, ok := s.presets.Get(presetID); !ok {
		return nil, presets.ErrNotFound
	}
	width = max(64, min(width, 1600))
	intensity = math.Max(0, math.Min(1, intensity))
	if math.IsNaN(intensity) {
		intensity = 0
	}
	snap := s.presets.Snapshot(true, presetID, intensity)
	srcID, load := "sample:v1", func() (image.Image, error) { return sample.Scene(width, width*2/3), nil }
	seed := enhancement.Seed("sample")
	if source != "" && source != "sample" {
		var m sessions.Media
		var err error
		if source == "latest" {
			m, err = s.store.LatestPhoto()
		} else {
			m, err = s.store.Media(source)
		}
		if err != nil || m.Kind != "photo" {
			return nil, errors.New("no such photo")
		}
		srcID, seed = m.ID+":"+m.SHA256+":"+m.EditedRel, enhancement.Seed(m.ID, m.SHA256)
		id := m.ID
		load = func() (image.Image, error) {
			path, err := s.store.FilePath(id, "edited")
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
			return media.Fit(img, width, width), nil
		}
	}
	cfg := snap.Config(seed, nil)
	if beauty.Enabled {
		if err := beauty.Validate(); err != nil {
			return nil, err
		}
		cfg.Beauty = beauty
	}
	lutSum := ""
	if snap.LUT != nil {
		lutSum = snap.LUT.SHA256
	}
	key := cache.Key(srcID, snap.PresetID+"@"+strconv.Itoa(snap.PresetVersion), cfg.Hash(), lutSum, enhancement.ProcessingVersion, strconv.Itoa(width))
	started := time.Now()
	data, hit, err := s.enhCache.Do(ctx, key, func() ([]byte, error) {
		img, err := load()
		if err != nil {
			return nil, err
		}
		c, err := s.presets.Config(snap, seed)
		if err != nil {
			return nil, err
		}
		if beauty.Enabled {
			c.Beauty = beauty
			analyzer, err := s.skinAnalyzer()
			if err != nil {
				return nil, err
			}
			analysis, err := s.analyzeSkin(ctx, analyzer, srcID, img)
			if err != nil {
				return nil, err
			}
			regions := scaleFaceRegions(analysis.Faces, img.Bounds(), img.Bounds())
			out, err := s.enh.ProcessWithSkinRegions(ctx, img, c, analysis.SkinMask, regions)
			if err != nil {
				return nil, err
			}
			return media.EncodeJPEG(out, 85)
		}
		out, err := s.enh.Process(ctx, img, c)
		if err != nil {
			return nil, err
		}
		return media.EncodeJPEG(out, 85)
	})
	s.log.Debug("enhancement preview", "preset_id", snap.PresetID, "preset_version", snap.PresetVersion, "cache_hit", hit, "width", width, "duration_ms", time.Since(started).Milliseconds())
	return data, err
}
