package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"strconv"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/cache"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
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
	Applied       bool    `json:"applied"`
	PresetID      string  `json:"presetId,omitempty"`
	PresetVersion int     `json:"presetVersion,omitempty"`
	Intensity     float64 `json:"intensity"`
	Engine        string  `json:"engine,omitempty"`
	Photos        int     `json:"photos,omitempty"`
	DurationMs    int64   `json:"durationMs,omitempty"`
	Fallback      string  `json:"fallback,omitempty"`
}

func (r enhancementRecord) String() string {
	b, _ := json.Marshal(r)
	return string(b)
}

// snapshotEnhancement freezes the current enhancement settings for a new session.
// A failure leaves the session unenhanced (consistent: ” means none) and is logged.
func (s *Service) snapshotEnhancement(sessionID string) {
	st := s.settings.Get().Enhancement
	snap := s.presets.Snapshot(st.Enabled, st.DefaultPresetID, st.DefaultIntensity)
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
	rec := enhancementRecord{PresetID: snap.PresetID, PresetVersion: snap.PresetVersion, Intensity: snap.Intensity, Engine: snap.Engine}
	ctx, cancel := context.WithTimeout(context.Background(), enhanceFinalizeTimeout)
	defer cancel()
	start := time.Now()
	var inW, inH, outW, outH int
	imgs, err := s.photoImages(sessionID, func(id, sha string, img image.Image) (image.Image, error) {
		src := renderSource(t, img)
		cfg, err := s.presets.Config(snap, enhancement.Seed(id, sha))
		if err != nil {
			reason := fallbackReason(err)
			if reason == "processing_failed" {
				reason = "configuration_invalid"
			}
			return nil, &enhanceError{reason: reason, err: err}
		}
		out, err := s.enh.Process(ctx, src, cfg)
		if err != nil {
			return nil, &enhanceError{reason: fallbackReason(err), err: err}
		}
		inW, inH = img.Bounds().Dx(), img.Bounds().Dy()
		outW, outH = out.Bounds().Dx(), out.Bounds().Dy()
		return out, nil
	})
	rec.DurationMs = time.Since(start).Milliseconds()
	if err == nil {
		rec.Applied, rec.Photos = true, len(imgs)
		s.log.Info("photo enhancement applied", "session_id", sessionID, "preset_id", snap.PresetID, "preset_version", snap.PresetVersion,
			"intensity", snap.Intensity, "engine", snap.Engine, "photos", len(imgs), "input_size", fmt.Sprintf("%dx%d", inW, inH),
			"output_size", fmt.Sprintf("%dx%d", outW, outH), "duration_ms", rec.DurationMs)
		return imgs, rec.String(), nil
	}
	// never mix enhanced and unenhanced photos in one frame: start again from the originals
	rec.Fallback = "photo_load_failed"
	var ee *enhanceError
	if errors.As(err, &ee) {
		rec.Fallback = ee.reason
	}
	s.log.Warn("photo enhancement not applied; the frame uses unenhanced photos", "session_id", sessionID, "preset_id", snap.PresetID,
		"preset_version", snap.PresetVersion, "fallback_reason", rec.Fallback, "duration_ms", rec.DurationMs, "error", err.Error())
	imgs, err = s.photoImages(sessionID, nil)
	return imgs, rec.String(), err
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
		out, err := s.enh.Process(ctx, img, c)
		if err != nil {
			return nil, err
		}
		return media.EncodeJPEG(out, 85)
	})
	s.log.Debug("enhancement preview", "preset_id", snap.PresetID, "preset_version", snap.PresetVersion, "cache_hit", hit, "width", width, "duration_ms", time.Since(started).Milliseconds())
	return data, err
}
