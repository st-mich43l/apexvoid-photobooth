package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRoundTripAndDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s", "settings.json")
	m, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if g := m.Get(); g.CountdownSeconds != 3 || g.Shots != 8 {
		t.Fatalf("defaults %+v", g)
	}
	s := m.Get()
	s.CountdownSeconds, s.Shots = 5, 2
	if err := m.Save(s); err != nil {
		t.Fatal(err)
	}
	m2, _ := Load(p)
	if g := m2.Get(); g.CountdownSeconds != 5 || g.Shots != 2 {
		t.Fatalf("not persisted: %+v", g)
	}
}

func TestValidation(t *testing.T) {
	m, _ := Load(filepath.Join(t.TempDir(), "s.json"))
	bad := []func(*Settings){
		func(s *Settings) { s.CountdownSeconds = 0 },
		func(s *Settings) { s.Shots = 13 },
		func(s *Settings) { s.MediaDir = "relative/dir" },
		func(s *Settings) { s.Video.FPS = 0 },
	}
	for i, f := range bad {
		s := m.Get()
		f(&s)
		if err := m.Save(s); err == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
}

func TestCorruptFileFallsBackToDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	_ = os.WriteFile(p, []byte("{not json"), 0o644)
	m, err := Load(p)
	if err != nil || m.Get().Shots != 8 {
		t.Fatalf("corrupt file should yield defaults: %v", err)
	}
	if _, err := os.Stat(p + ".corrupt"); err != nil {
		t.Fatal("corrupt file not preserved")
	}
}

func TestOutputDPIDefaultsTo300ForOldSettingsAndOnlyAllows300Or600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"countdownSeconds":3,"shots":4,"video":{"width":1280,"height":720,"fps":30,"maxSeconds":30}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(path)
	if err != nil || m.Get().OutputDPI != 300 {
		t.Fatalf("%v %d", err, m.Get().OutputDPI)
	}
	s := m.Get()
	for _, bad := range []int{72, 150, 450, 1200} {
		s.OutputDPI = bad
		if err := m.Save(s); err == nil {
			t.Fatalf("%d accepted", bad)
		}
	}
	s.OutputDPI = 600
	if err := m.Save(s); err != nil {
		t.Fatal(err)
	}
	m2, _ := Load(path)
	if m2.Get().OutputDPI != 600 {
		t.Fatal("not persisted")
	}
}

func TestPreviewMirrorIsOffByDefaultAndPersists(t *testing.T) {
	if Default().PreviewMirror {
		t.Fatal("the preview must not be mirrored unless the operator asks for it")
	}
	m, err := Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := m.Get()
	s.PreviewMirror = true
	if err := m.Save(s); err != nil {
		t.Fatal(err)
	}
	if !m.Get().PreviewMirror {
		t.Fatal("not saved")
	}
}

func TestLanguageDefaultsAndValidation(t *testing.T) {
	s := Default()
	s.Language = ""
	if err := s.Validate(); err != nil || s.Language != "en" {
		t.Fatalf("default: %+v %v", s, err)
	}
	s.Language = "vi"
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.Language = "unsupported"
	if err := s.Validate(); err == nil {
		t.Fatal("expected unsupported language error")
	}
}

func TestLanguagePersistsAcrossReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	m, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := m.Get()
	cfg.Language = "vi"
	if err := m.Save(cfg); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Get().Language != "vi" {
		t.Fatalf("language was not persisted: %q", reloaded.Get().Language)
	}
}

func TestGuestLanguageDefaultsAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"language":"vi"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s := m.Get()
	if s.Language != "vi" || s.GuestLanguage != "en" {
		t.Fatalf("legacy settings: %+v", s)
	}
	s.GuestLanguage = "vi"
	if err := m.Save(s); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil || reloaded.Get().GuestLanguage != "vi" {
		t.Fatalf("guest language did not persist: %v", err)
	}
	s.GuestLanguage = "fr"
	if err := m.Save(s); err == nil {
		t.Fatal("unsupported guest language accepted")
	}
}

// A settings file written before PE-1 has no "enhancement" object: enhancement
// stays off and every other value survives.
func TestEnhancementSettingsMigrateSafely(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	old := `{"language":"vi","countdownSeconds":5,"shots":6,"shotsConfigured":true,"outputDpi":600,"printCopies":2,
		"video":{"width":1280,"height":720,"fps":30,"maxSeconds":30}}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	s := m.Get()
	if s.Language != "vi" || s.CountdownSeconds != 5 || s.OutputDPI != 600 || s.PrintCopies != 2 {
		t.Fatalf("existing settings lost: %+v", s)
	}
	if s.Enhancement.Enabled || s.Enhancement.DefaultPresetID != "seoul-soft" || s.Enhancement.DefaultIntensity != 0.8 || s.Enhancement.Guest.Mode != "operator_locked" || !s.Enhancement.Guest.AllowOriginal || !s.Enhancement.Guest.ShowEnhancedThumbnails {
		t.Fatalf("enhancement must default to off / seoul-soft / 0.8: %+v", s.Enhancement)
	}
	// unusable values are repaired, never a reason to set the whole file aside
	bad := `{"enhancement":{"enabled":true,"defaultPresetId":"../../evil","defaultIntensity":7},
		"video":{"width":1280,"height":720,"fps":30,"maxSeconds":30}}`
	_ = os.WriteFile(p, []byte(bad), 0o600)
	m, _ = Load(p)
	e := m.Get().Enhancement
	if !e.Enabled || e.DefaultPresetID != "seoul-soft" || e.DefaultIntensity != 1 {
		t.Fatalf("repaired enhancement: %+v", e)
	}
	if _, err := os.Stat(p + ".corrupt"); err == nil {
		t.Fatal("an odd enhancement value must not make the settings file be set aside")
	}
	// a partial object keeps the defaults of the missing fields
	_ = os.WriteFile(p, []byte(`{"enhancement":{"enabled":true},"video":{"width":1280,"height":720,"fps":30,"maxSeconds":30}}`), 0o600)
	m, _ = Load(p)
	if e := m.Get().Enhancement; !e.Enabled || e.DefaultPresetID != "seoul-soft" || e.DefaultIntensity != 0.8 {
		t.Fatalf("partial enhancement object: %+v", e)
	}
	// and it round-trips
	s = m.Get()
	s.Enhancement.Enabled, s.Enhancement.DefaultPresetID, s.Enhancement.DefaultIntensity = true, "noir-glam", 0.55
	s.Enhancement.Guest = GuestPolicy{Mode: "guest_flexible", DefaultLookID: "warm", AllowOriginal: false,
		Looks: []GuestLook{{ID: "warm", Name: "Warm", PresetID: "seoul-soft", Intensity: 0.7, Beauty: "natural"}}}
	if err := m.Save(s); err != nil {
		t.Fatal(err)
	}
	m2, _ := Load(p)
	if !reflect.DeepEqual(m2.Get().Enhancement, s.Enhancement) {
		t.Fatalf("round trip: %+v", m2.Get().Enhancement)
	}
}

// A guest policy is repaired, never a reason to lose the settings file, and a
// file with the old, never-used allowGuestSelection flag still loads.
func TestGuestPolicyNormalize(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	raw := `{"enhancement":{"allowGuestSelection":true,"guest":{"mode":"anything","defaultLookId":"gone","looks":[
		{"id":"warm","name":"  Warm\u0000 day  ","presetId":"seoul-soft","intensity":4,"beauty":"extreme"},
		{"id":"warm","presetId":"seoul-soft"},{"id":"original","presetId":"seoul-soft"},{"id":"../x","presetId":"seoul-soft"}]}},
		"video":{"width":1280,"height":720,"fps":30,"maxSeconds":30}}`
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	g := m.Get().Enhancement.Guest
	if g.Mode != "operator_locked" || g.DefaultLookID != "" || !g.AllowOriginal || len(g.Looks) != 1 {
		t.Fatalf("policy not repaired: %+v", g)
	}
	if l := g.Looks[0]; l.Name != "Warm day" || l.Intensity != 1 || l.Beauty != "off" {
		t.Fatalf("look not repaired: %+v", l)
	}
}

// PE-5.3: settings written before the live retouch existed must keep meaning
// what they meant, and nothing may switch the retouch on by itself.
func TestLivePreviewSettingsFromBeforeTheRetouchStayColourOnly(t *testing.T) {
	for name, live := range map[string]string{
		"PE-5.1 file":        `{"enabled": true, "mode": "color", "quality": "quality", "adaptiveQuality": false}`,
		"no mode at all":     `{"enabled": true}`,
		"an unknown mode":    `{"enabled": true, "mode": "sparkle"}`,
		"a bad face count":   `{"enabled": true, "mode": "both", "beauty": {"maxFaces": 40}}`,
		"a negative count":   `{"enabled": true, "beauty": {"maxFaces": -1}}`,
		"nothing is allowed": `{"beauty": {"allowInBooth": false}}`,
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(p, []byte(`{"enhancement": {"live": `+live+`}}`), 0o644); err != nil {
				t.Fatal(err)
			}
			m, err := Load(p)
			if err != nil {
				t.Fatal(err)
			}
			l := m.Get().Enhancement.Live
			if name != "a bad face count" && l.Mode != "color" {
				t.Fatalf("mode %q", l.Mode)
			}
			if l.Beauty.AllowInBooth || l.Beauty.MaxFaces < 1 || l.Beauty.MaxFaces > 2 {
				t.Fatalf("beauty %+v", l.Beauty)
			}
		})
	}
	// a valid choice is kept
	p := filepath.Join(t.TempDir(), "settings.json")
	_ = os.WriteFile(p, []byte(`{"enhancement": {"live": {"enabled": true, "mode": "both", "beauty": {"allowInBooth": true, "maxFaces": 1}}}}`), 0o644)
	m, _ := Load(p)
	if l := m.Get().Enhancement.Live; l.Mode != "both" || !l.Beauty.AllowInBooth || l.Beauty.MaxFaces != 1 {
		t.Fatalf("%+v", l)
	}
	if d := Default().Enhancement.Live; d.Enabled || d.Mode != "color" || d.Beauty.AllowInBooth {
		t.Fatalf("defaults %+v", d)
	}
}
