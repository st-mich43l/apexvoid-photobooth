// Package settings loads and saves the application configuration as a small
// JSON file in the per-user config directory.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"github.com/st-mich43l/apexvoid-photobooth/internal/camera"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/storage"
)

const AppDirName = "ApexVoidPhotobooth"

// Video holds recording preferences.
type Video struct {
	Device     string `json:"device"` // video device name as reported by the platform
	AudioInput string `json:"audioInput"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	FPS        int    `json:"fps"`
	MaxSeconds int    `json:"maxSeconds"`
}

// CameraMode is a remembered capture mode for one camera source.
type CameraMode struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	FPS    int    `json:"fps"`
	Format string `json:"format"`
}

// CameraView says how one camera's live picture relates to its photographs. It affects the preview and the shooting
// area drawn on it only: captured files are never rotated, cropped or rewritten because of it.
type CameraView struct {
	// Rotate turns the live picture clockwise (0, 90, 180, 270) so that it stands the way the photographs do.
	Rotate int `json:"rotate"`
	// Calibrated is set by the operator after measuring, with a physical target, which part of the photograph the live
	// picture shows. FOV is that part as fractions of the photograph; values outside 0..1 describe black bars.
	Calibrated bool    `json:"calibrated"`
	FOVX       float64 `json:"fovX"`
	FOVY       float64 `json:"fovY"`
	FOVW       float64 `json:"fovW"`
	FOVH       float64 `json:"fovH"`
}

// normalize repairs values instead of rejecting them, so a bad entry never moves the settings file aside.
func (v *CameraView) normalize() {
	switch v.Rotate {
	case 0, 90, 180, 270:
	default:
		v.Rotate = 0
	}
	ok := func(x, lo, hi float64) bool { return !math.IsNaN(x) && x >= lo && x <= hi }
	if !v.Calibrated || !ok(v.FOVX, -1, 1) || !ok(v.FOVY, -1, 1) || !ok(v.FOVW, 0.1, 3) || !ok(v.FOVH, 0.1, 3) {
		v.Calibrated, v.FOVX, v.FOVY, v.FOVW, v.FOVH = false, 0, 0, 0, 0
	}
}

// Enhancement is the photo-enhancement configuration (PE-1). Each new session
// snapshots it when the session starts; changing it never alters existing
// sessions.
type Enhancement struct {
	Enabled          bool                     `json:"enabled"`
	DefaultPresetID  string                   `json:"defaultPresetId"`
	DefaultIntensity float64                  `json:"defaultIntensity"` // 0..1
	Beauty           enhancement.BeautyConfig `json:"beauty"`
	// Guest is what booth guests may choose (PE-4). It replaces the never-used
	// allowGuestSelection flag, which is ignored if an old file still has it.
	Guest GuestPolicy `json:"guest"`
	// Live shows the session's colour look on the camera preview (PE-5.1). It is
	// display only: it changes neither photos nor what a session is saved with.
	Live LivePreview `json:"live"`
}

// LivePreview configures the enhanced camera preview.
//
// Mode is what the preview shows when it is on; the camera as it is (Original) is
// "not enabled". There is no second switch for the skin retouch: the modes that
// include it are the switch, and what it does comes from Enhancement.Beauty (or,
// in a session, from the session's frozen look).
type LivePreview struct {
	Enabled         bool   `json:"enabled"`
	Mode            string `json:"mode"`    // color | beauty | both
	Quality         string `json:"quality"` // performance | balanced | quality
	AdaptiveQuality bool   `json:"adaptiveQuality"`
	// Beauty configures the live skin retouch (PE-5.3, experimental).
	Beauty LiveBeauty `json:"beauty"`
}

// LiveBeauty is what is specific to the live retouch.
type LiveBeauty struct {
	// AllowInBooth lets Booth Mode show the retouch on the guest's preview. Off
	// by default: the retouch is experimental until it has been accepted on the
	// real hardware.
	AllowInBooth bool `json:"allowInBooth"`
	MaxFaces     int  `json:"maxFaces"` // 1 or 2
}

func (l *LivePreview) normalize() {
	switch l.Mode {
	case "color", "beauty", "both":
	default:
		l.Mode = "color" // settings from before the retouch existed say "color" or nothing
	}
	if l.Beauty.MaxFaces < 1 || l.Beauty.MaxFaces > 2 {
		l.Beauty.MaxFaces = 2
	}
	switch l.Quality {
	case "performance", "balanced", "quality":
	default:
		l.Quality = "balanced"
	}
}

// GuestPolicy controls the booth guest's choice of look. Studio sessions always
// use the operator's settings above.
type GuestPolicy struct {
	Mode          string      `json:"mode"`          // operator_locked | guest_selection | guest_flexible
	Looks         []GuestLook `json:"looks"`         // the looks guests may pick, in display order
	DefaultLookID string      `json:"defaultLookId"` // preselected; "" = the first one
	AllowOriginal bool        `json:"allowOriginal"` // also offer "Original" (no processing)
	// ShowEnhancedThumbnails shows the candidate photos with the session's look.
	ShowEnhancedThumbnails bool `json:"showEnhancedThumbnails"`
	// RequirePreviews: a thumbnail that cannot be processed must be retried. When
	// false the guest sees the unprocessed photo, marked as such, and may go on.
	RequirePreviews bool `json:"requirePreviews"`
}

// GuestLook is a named combination of colour style and skin profile.
type GuestLook struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"` // optional; "" = derived from the style
	PresetID  string  `json:"presetId"`
	Intensity float64 `json:"intensity"` // 0..1
	Beauty    string  `json:"beauty"`    // off | natural | soft | studio
}

// MaxGuestLooks keeps the guest screen a choice, not a catalogue.
const MaxGuestLooks = 12

func (g *GuestPolicy) normalize() {
	switch g.Mode {
	case enhancement.GuestLocked, enhancement.GuestSelection, enhancement.GuestFlexible:
	default:
		g.Mode = enhancement.GuestLocked
	}
	looks := make([]GuestLook, 0, len(g.Looks))
	seen := map[string]bool{enhancement.OriginalLookID: true}
	for _, l := range g.Looks {
		if !presetIDRe.MatchString(l.ID) || seen[l.ID] || !presetIDRe.MatchString(l.PresetID) || len(looks) == MaxGuestLooks {
			continue
		}
		seen[l.ID] = true
		if math.IsNaN(l.Intensity) || math.IsInf(l.Intensity, 0) {
			l.Intensity = DefaultEnhancementIntensity
		}
		l.Intensity = math.Max(0, math.Min(1, l.Intensity))
		if _, ok := enhancement.BeautyProfile(l.Beauty); !ok {
			l.Beauty = "off"
		}
		name := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, l.Name)))
		l.Name = string(name[:min(len(name), 40)])
		looks = append(looks, l)
	}
	g.Looks = looks
	if g.DefaultLookID != "" && !(seen[g.DefaultLookID] && (g.DefaultLookID != enhancement.OriginalLookID || g.AllowOriginal)) {
		g.DefaultLookID = ""
	}
}

// Enhancement defaults: off, so existing installations keep their look.
const (
	DefaultEnhancementPreset    = "seoul-soft"
	DefaultEnhancementIntensity = 0.8
)

var presetIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// normalize repairs instead of rejecting: an unusable value must never make the
// whole settings file be set aside. Whether the style still exists is checked
// when a session starts (an unavailable style falls back to Original).
func (e *Enhancement) normalize() {
	if !presetIDRe.MatchString(e.DefaultPresetID) {
		e.DefaultPresetID = DefaultEnhancementPreset
	}
	if math.IsNaN(e.DefaultIntensity) || math.IsInf(e.DefaultIntensity, 0) {
		e.DefaultIntensity = DefaultEnhancementIntensity
	}
	e.DefaultIntensity = math.Max(0, math.Min(1, e.DefaultIntensity))
	if err := e.Beauty.Validate(); err != nil {
		e.Beauty = enhancement.BeautyConfig{}
	}
	e.Guest.normalize()
	e.Live.normalize()
}

// Settings is the persisted configuration.
type Settings struct {
	Language         string `json:"language"`
	GuestLanguage    string `json:"guestLanguage"`
	MediaDir         string `json:"mediaDir"` // empty = default data directory
	CountdownSeconds int    `json:"countdownSeconds"`
	Shots            int    `json:"shots"`           // candidate photographs taken per session; the selected frame may use fewer
	ShotsConfigured  bool   `json:"shotsConfigured"` // distinguishes the new operator preference from the old unused value
	TemplateID       string `json:"templateId"`      // the frame preselected on the frame-selection screen
	// OutputDPI is the print resolution of built-in frames: 300 (standard) or 600 (high). Custom frames keep the DPI set in the Frame Builder.
	OutputDPI int `json:"outputDpi"`
	// PreviewMirror flips the live preview horizontally (like a mirror) for guests. It is display only: photos are never mirrored.
	PreviewMirror    bool   `json:"previewMirror"`
	AutoReconnect    bool   `json:"autoReconnect"`
	EnableMock       bool   `json:"enableMock"`  // development: expose the simulated camera
	FFmpegPath       string `json:"ffmpegPath"`  // empty = beside the exe, then PATH
	CanonSDKDir      string `json:"canonSdkDir"` // empty = beside the exe, ./sdk/canon, PATH
	PrinterName      string `json:"printerName"`
	PrintPaper       string `json:"printPaper"` // default paper size name (as reported by the printer)
	PrintOrientation string `json:"printOrientation"`
	PrintFit         string `json:"printFit"`
	PrintCopies      int    `json:"printCopies"`
	PrintTwoUp       string `json:"printTwoUp"` // auto | on | off
	// Preferred sources, separate for Photo and Video mode. Restored at start-up;
	// when one is missing the operator is asked before another source is used.
	PhotoCamera camera.Preferred `json:"photoCamera"`
	VideoCamera camera.Preferred `json:"videoCamera"`
	// CameraModes remembers the chosen resolution/fps per camera source id.
	CameraModes map[string]CameraMode `json:"cameraModes"`
	// CameraViews remembers, per camera source id, how its live picture is turned and calibrated.
	CameraViews map[string]CameraView `json:"cameraViews,omitempty"`
	// KioskPin is "pbkdf2$iterations$salt$hash" ("" = kiosk protection off). It is never sent to the UI.
	KioskPin    string      `json:"kioskPin"`
	KioskPinSet bool        `json:"kioskPinSet"` // computed for the UI; ignored when saving
	Video       Video       `json:"video"`
	Enhancement Enhancement `json:"enhancement"`
	// Animation is the boomerang GIF of a session (GIF-1).
	Animation Animation `json:"animation"`
}

// Animation configures the boomerang GIF. It is off by default.
type Animation struct {
	// Enabled records the live view of each countdown and, after the session, makes a looping GIF of
	// the first chosen photo's countdown in the look the guest approved. It needs FFmpeg.
	Enabled bool `json:"enabled"`
}

// Default returns factory settings.
func Default() Settings {
	return Settings{
		Language: "en", GuestLanguage: "en", CountdownSeconds: 3, Shots: 8, ShotsConfigured: true, TemplateID: "plain.strip4", OutputDPI: 300, AutoReconnect: true,
		PrintOrientation: "auto", PrintFit: "fit", PrintCopies: 1, PrintTwoUp: "auto",
		Video: Video{Width: 1280, Height: 720, FPS: 30, MaxSeconds: 30},
		Enhancement: Enhancement{DefaultPresetID: DefaultEnhancementPreset, DefaultIntensity: DefaultEnhancementIntensity,
			Live:  LivePreview{Mode: "color", Quality: "balanced", AdaptiveQuality: true, Beauty: LiveBeauty{MaxFaces: 2}},
			Guest: GuestPolicy{Mode: enhancement.GuestLocked, Looks: []GuestLook{}, AllowOriginal: true, ShowEnhancedThumbnails: true}},
	}
}

// Validate normalises and checks values.
func (s *Settings) Validate() error {
	if s.Language == "" {
		s.Language = "en"
	}
	if s.Language != "en" && s.Language != "vi" {
		return errors.New("unsupported language")
	}
	if s.GuestLanguage == "" {
		s.GuestLanguage = "en"
	}
	if s.GuestLanguage != "en" && s.GuestLanguage != "vi" {
		return errors.New("unsupported guest language")
	}
	if s.PrintOrientation == "" {
		s.PrintOrientation = "auto"
	}
	if s.PrintFit == "" {
		s.PrintFit = "fit"
	}
	if s.PrintCopies == 0 {
		s.PrintCopies = 1
	}
	if s.PrintTwoUp == "" {
		s.PrintTwoUp = "auto"
	}
	if s.PrintOrientation != "auto" && s.PrintOrientation != "portrait" && s.PrintOrientation != "landscape" {
		return errors.New("invalid default print orientation")
	}
	if s.PrintFit != "fit" && s.PrintFit != "fill" && s.PrintFit != "actual" {
		return errors.New("invalid default print placement")
	}
	if s.PrintCopies < 1 || s.PrintCopies > 10 {
		return errors.New("default print copies must be 1–10")
	}
	if s.PrintTwoUp != "auto" && s.PrintTwoUp != "on" && s.PrintTwoUp != "off" {
		return errors.New("invalid default two-up setting")
	}
	if s.OutputDPI == 0 { // settings written before this option existed
		s.OutputDPI = 300
	}
	if s.OutputDPI != 300 && s.OutputDPI != 600 {
		return errors.New("print resolution must be 300 or 600 dpi")
	}
	if s.CountdownSeconds < 1 || s.CountdownSeconds > 10 {
		return errors.New("countdown must be 1-10 seconds")
	}
	if s.Shots < 1 || s.Shots > 12 {
		return errors.New("number of photographs must be 1–12")
	}
	if s.Video.Width < 160 || s.Video.Height < 120 || s.Video.FPS < 1 || s.Video.FPS > 120 {
		return errors.New("invalid video resolution or frame rate")
	}
	if s.Video.MaxSeconds < 1 || s.Video.MaxSeconds > 3600 {
		return errors.New("recording duration must be 1-3600 seconds")
	}
	for id, m := range s.CameraModes {
		if m.Width < 160 || m.Height < 120 || m.FPS < 1 || m.FPS > 120 {
			return fmt.Errorf("invalid capture mode for camera %q", id)
		}
	}
	s.Enhancement.normalize()
	if len(s.CameraViews) > 0 {
		views := make(map[string]CameraView, len(s.CameraViews)) // the map may be shared with a caller: never edit it in place
		for id, v := range s.CameraViews {
			v.normalize()
			views[id] = v
		}
		s.CameraViews = views
	}
	if s.MediaDir != "" && !filepath.IsAbs(s.MediaDir) {
		return errors.New("media folder must be an absolute path")
	}
	return nil
}

// defaultDataDirOther is the library location on macOS/Linux (Windows uses
// <Documents>\apexvoid-studio, see library.go).
func defaultDataDirOther() string {
	switch runtime.GOOS {
	case "darwin":
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, "Library", "Application Support", AppDirName)
		}
	default:
		if d := os.Getenv("XDG_DATA_HOME"); d != "" {
			return filepath.Join(d, AppDirName)
		}
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, ".local", "share", AppDirName)
		}
	}
	return filepath.Join(os.TempDir(), AppDirName)
}

// Manager persists Settings at Path.
type Manager struct {
	Path string
	mu   sync.RWMutex
	cur  Settings
}

// DefaultPath is <user config dir>/ApexVoidPhotobooth/settings.json.
func DefaultPath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, AppDirName, "settings.json")
}

// Load reads settings; a missing file yields defaults, a corrupt file is
// moved aside (settings.json.corrupt) and defaults are used so the app still
// starts.
func Load(path string) (*Manager, error) {
	m := &Manager{Path: path, cur: Default()}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	s := Default()
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(b, &fields)
	_, hasShotPreference := fields["shotsConfigured"]
	if err := json.Unmarshal(b, &s); err != nil || s.Validate() != nil {
		_ = os.Rename(path, path+".corrupt")
		return m, nil
	}
	if !hasShotPreference {
		// Older releases stored an unused legacy `shots` value while the frame
		// controlled the capture count. Start those installations at the new
		// eight-photo default; from here on the operator's preference is saved.
		s.Shots = 8
		s.ShotsConfigured = true
	}
	m.cur = s
	return m, nil
}

// Get returns a copy of the current settings.
func (m *Manager) Get() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cur
}

// Save validates and persists s.
func (m *Manager) Save(s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := storage.WriteReplace(m.Path, b); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	m.mu.Lock()
	m.cur = s
	m.mu.Unlock()
	return nil
}
