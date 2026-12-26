package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/live"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// PE-5.3: which live recipe a look and a mode make, who may see it, and what it
// leaves alone. The retouch itself is tested in internal/enhancement/live.

func softProfile(t *testing.T) enhancement.BeautyConfig {
	t.Helper()
	b, ok := enhancement.BeautyProfile("soft")
	if !ok {
		t.Fatal("no soft profile")
	}
	return b
}

func TestTheLiveRecipeFollowsTheModeAndBoothPermission(t *testing.T) {
	s, _ := liveApp(t)
	soft := softProfile(t)
	colourAndSkin := s.presets.SnapshotWithBeauty(true, "golden-film", 1, soft)
	skinOnly := s.presets.SnapshotWithBeauty(false, presets.OriginalID, 1, soft)
	colourOnly := s.presets.SnapshotWithBeauty(true, "golden-film", 1, enhancement.BeautyConfig{})
	original := enhancement.Disabled()

	mode := func(m string, allow bool) settings.LivePreview {
		return settings.LivePreview{Enabled: true, Mode: m, Beauty: settings.LiveBeauty{AllowInBooth: allow, MaxFaces: 2}}
	}
	type want struct{ colour, skin bool }
	for _, c := range []struct {
		name  string
		snap  enhancement.Snapshot
		mode  settings.LivePreview
		booth bool
		want  want
	}{
		{"colour mode, colour and skin look", colourAndSkin, mode("color", false), false, want{true, false}},
		{"beauty mode, colour and skin look", colourAndSkin, mode("beauty", false), false, want{false, true}},
		{"both modes, colour and skin look", colourAndSkin, mode("both", false), false, want{true, true}},
		{"both modes, colour only look", colourOnly, mode("both", false), false, want{true, false}},
		{"beauty mode, colour only look", colourOnly, mode("beauty", false), false, want{false, false}},
		{"both modes, skin only look", skinOnly, mode("both", false), false, want{false, true}},
		{"colour mode, skin only look", skinOnly, mode("color", false), false, want{false, false}},
		{"Original shows the camera", original, mode("both", true), false, want{false, false}},
		{"booth, retouch not allowed", colourAndSkin, mode("both", false), true, want{true, false}},
		{"booth, retouch allowed", colourAndSkin, mode("both", true), true, want{true, true}},
		{"booth, Original even when allowed", original, mode("both", true), true, want{false, false}},
		{"booth, beauty mode, not allowed", colourAndSkin, mode("beauty", false), true, want{false, false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s.access.booth.Store(c.booth)
			t.Cleanup(func() { s.access.booth.Store(false) })
			r := s.liveRecipe(c.snap, c.mode)
			if !r.Enabled {
				t.Fatal("a recipe is always enabled; Original is a recipe with nothing in it")
			}
			if got := !r.Config.IsIdentity(); got != c.want.colour {
				t.Errorf("colour = %v, want %v", got, c.want.colour)
			}
			if got := !r.Beauty.IsIdentity(); got != c.want.skin {
				t.Errorf("skin = %v, want %v", got, c.want.skin)
			}
			if c.want.skin && r.Beauty != c.snap.Beauty {
				t.Errorf("the retouch is not the look's own: %+v", r.Beauty)
			}
			if c.want.skin && r.MaxFaces != 2 {
				t.Errorf("faces %d", r.MaxFaces)
			}
			if r.Config.Beauty != (enhancement.BeautyConfig{}) {
				t.Error("the colour config must not carry the retouch: it would be baked into the colour table")
			}
		})
	}
}

func TestTheLiveRetouchComesFromTheOperatorsBeautySettings(t *testing.T) {
	s, _ := liveApp(t)
	patchEnhancement(t, s, map[string]any{
		"enabled": true, "defaultPresetId": "golden-film", "defaultIntensity": 1,
		"beauty": map[string]any{"enabled": true, "profile": "soft", "smoothing": 0.3, "toneBalance": 0.1, "illumination": 0.1, "texturePreservation": 0.9, "rednessCorrection": 0.2},
		"live":   map[string]any{"enabled": true, "mode": "both"},
	})
	r := s.liveRecipe(s.liveLook(), s.settings.Get().Enhancement.Live)
	if r.Beauty.Smoothing != 0.3 || r.Beauty.TexturePreservation != 0.9 || r.Config.IsIdentity() {
		t.Fatalf("recipe %+v", r)
	}
	// and with the strengths at zero there is nothing to do
	patchEnhancement(t, s, map[string]any{"beauty": map[string]any{"smoothing": 0, "toneBalance": 0, "illumination": 0, "rednessCorrection": 0}})
	if r := s.liveRecipe(s.liveLook(), s.settings.Get().Enhancement.Live); !r.Beauty.IsIdentity() {
		t.Fatalf("zero strengths give a retouch: %+v", r.Beauty)
	}
}

func TestUpgradedSettingsGiveNoRetouchUntilTheOperatorChoosesOne(t *testing.T) {
	s, _ := liveApp(t)
	patchEnhancement(t, s, map[string]any{"enabled": true, "defaultPresetId": "golden-film", "defaultIntensity": 1,
		"beauty": map[string]any{"enabled": true, "profile": "soft", "smoothing": 0.4, "toneBalance": 0.3, "illumination": 0.1, "texturePreservation": 0.8, "rednessCorrection": 0.2},
		"live":   map[string]any{"enabled": true}})
	live := s.settings.Get().Enhancement.Live
	if live.Mode != "color" || live.Beauty.AllowInBooth {
		t.Fatalf("%+v", live)
	}
	if r := s.liveRecipe(s.liveLook(), live); !r.Beauty.IsIdentity() || r.Config.IsIdentity() {
		t.Fatalf("a configured beauty profile alone retouched the preview: %+v", r)
	}
}

func TestTheOperatorsRetouchStatusStaysOutOfTheBooth(t *testing.T) {
	s, _ := liveApp(t)
	patchEnhancement(t, s, map[string]any{"enabled": true, "defaultPresetId": "golden-film", "defaultIntensity": 1,
		"beauty": map[string]any{"enabled": true, "profile": "soft", "smoothing": 0.4, "toneBalance": 0.3, "illumination": 0.1, "texturePreservation": 0.8, "rednessCorrection": 0.2},
		"live":   map[string]any{"enabled": true, "mode": "both"}})
	op := s.LivePreviewStatus()
	if op.Metrics == nil || op.RequestedMode != "both" || op.EffectiveMode == "" {
		t.Fatalf("the operator's status: %+v", op)
	}
	if !op.Metrics.Beauty.Requested {
		t.Fatalf("beauty status: %+v", op.Metrics.Beauty)
	}
	s.EnterBooth()
	guest := s.LivePreviewStatus()
	b, err := json.Marshal(guest)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"metrics", "beauty", "mask", "face", "track", "reasons", "requestedMode", "effectiveMode", "stage"} {
		if strings.Contains(strings.ToLower(string(b)), leak) {
			t.Fatalf("a guest's status mentions %q: %s", leak, b)
		}
	}
}

func TestChangingTheLiveModeNeverTouchesAFrozenSessionLook(t *testing.T) {
	s, _ := liveApp(t)
	guestPolicyOn(t, s, enhancement.GuestSelection)
	s.EnterBooth()
	snap := startBoothSession(t, s, "warm")
	sid := snap.SessionID
	before, err := s.sessionSnapshot(sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"beauty", "both", "color"} {
		patchEnhancementBooth(t, s, m)
		s.applyLive()
	}
	after, err := s.sessionSnapshot(sid)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Fatalf("the session's look changed:\n%s\n%s", a, b)
	}
}

// patchEnhancementBooth sets the live mode as the operator would, from outside
// Booth Mode's refusals.
func patchEnhancementBooth(t *testing.T, s *Service, mode string) {
	t.Helper()
	cur := s.settings.Get()
	cur.Enhancement.Live.Mode = mode
	cur.Enhancement.Live.Beauty.AllowInBooth = true
	if err := s.settings.Save(cur); err != nil {
		t.Fatal(err)
	}
}

// PE-5.3 must not open a stream of its own: the retouch rides on the one
// processor the live preview already has, and the diagnostics' viewers come and
// go without touching it (the v0.6.1 leak, the limit of camera streams and the
// eviction of the oldest are tested in stream_limit_test.go).
func TestTheRetouchOpensNoStreamOfItsOwn(t *testing.T) {
	s, _ := liveApp(t)
	liveOn(t, s, "golden-film")
	beautyOn(t, s)
	viewers := []*subscriber{subscribe(t, liveURL(s)), subscribe(t, liveURL(s))}
	until(t, "two viewers", func() bool { return s.live.engine.Status().Subscribers == 2 })
	for _, mode := range []string{"beauty", "both", "color", "both", "beauty"} {
		patchEnhancement(t, s, map[string]any{"live": map[string]any{"mode": mode}})
		if n := s.live.engine.Status().Subscribers; n != 2 {
			t.Fatalf("mode %s: %d viewers of the preview, want 2", mode, n)
		}
	}
	for range 5 { // the operator opens the diagnostics and goes back
		d := subscribe(t, facesURL(s))
		until(t, "three viewers", func() bool { return s.live.engine.Status().Subscribers == 3 })
		d.close()
		until(t, "two viewers again", func() bool { return s.live.engine.Status().Subscribers == 2 })
	}
	s.EnterBooth()
	if n := s.live.engine.Status().Subscribers; n != 2 {
		t.Fatalf("entering the booth: %d viewers", n)
	}
	for _, v := range viewers {
		v.close()
	}
	until(t, "no viewers", func() bool { return s.live.engine.Status().Subscribers == 0 })
	if st := s.live.engine.FaceStatus(); st.State != live.FacesOff {
		t.Fatalf("with nobody watching the analysis is %q", st.State)
	}
}
