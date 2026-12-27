package app

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/camera"
	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/live"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// The live preview shows the camera with the colour look the photographs will
// get. Which look that is, is decided here and never by a request:
//
//	a session is being shot or reviewed  -> the look frozen for that session
//	Booth Mode with guest choice, before -> the look the guest has picked,
//	                                        else the operator's default one
//	otherwise                            -> the operator's current style
//
// Film grain is never shown live. Skin retouch is, when the operator's live mode
// includes it (PE-5.3, experimental, and in Booth Mode only when allowed). The
// preview is a display derivative: capture, storage, composition and printing
// never read it.

// cameraSource lets the live engine follow the camera manager.
type cameraSource struct{ m *camera.Manager }

func (c cameraSource) Generation() (uint64, <-chan struct{}) { return c.m.Stream() }

func (c cameraSource) Wait(ctx context.Context, after uint64) (live.Frame, error) {
	for {
		f, err := c.m.WaitFrame(ctx, after)
		if err != nil {
			return live.Frame{}, err
		}
		// a leftover of an earlier stream is not the camera now
		if f.At.IsZero() || !f.At.Before(c.m.StreamSince()) {
			return live.Frame{Seq: f.Seq, At: f.At, JPEG: f.JPEG}, nil
		}
		after = f.Seq
	}
}

type liveState struct {
	engine *live.Engine

	colour, retouch bool // what the look now applied asks for; under mu

	apply sync.Mutex // one resolution of the look at a time, so an older one cannot win

	mu    sync.Mutex
	pick  string            // the booth guest's look before a session exists
	holds map[string]func() // why the preview is currently yielding
	cpu   time.Duration     // for the CPU figure: the previous reading
	cpuAt time.Time
	load  float64

	kick       chan struct{}
	stop, done chan struct{}
	closeOnce  sync.Once
}

// metricsEvery is how often a running preview writes one summary line to the log.
const metricsEvery = time.Minute

func (s *Service) newLive() *liveState {
	l := &liveState{
		engine: live.New(cameraSource{s.mgr}, live.Options{Faces: s.openFaceModel}),
		holds:  map[string]func(){}, kick: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
	go func() {
		defer close(l.done)
		t := time.NewTicker(metricsEvery)
		defer t.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-l.kick:
				s.applyLive()
			case <-t.C:
				s.logLive()
			}
		}
	}()
	return l
}

func (l *liveState) close() {
	l.closeOnce.Do(func() {
		close(l.stop)
		<-l.done
		l.engine.Close()
	})
}

// hold slows the preview while a named, more important activity runs.
func (l *liveState) hold(reason string, on bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch resume, held := l.holds[reason]; {
	case on && !held:
		l.holds[reason] = l.engine.Yield()
	case !on && held:
		resume()
		delete(l.holds, reason)
	}
}

// yield is hold for the length of one call: defer s.live.yield()().
func (l *liveState) yield() func() { return l.engine.Yield() }

func (l *liveState) setPick(id string) {
	l.mu.Lock()
	l.pick = id
	l.mu.Unlock()
}

// kickLive asks for the look to be resolved again, from places that must not wait.
func (s *Service) kickLive() {
	if s.live == nil {
		return
	}
	select {
	case s.live.kick <- struct{}{}:
	default:
	}
}

// applyLive gives the engine the look and quality that are right now.
func (s *Service) applyLive() {
	if s.live == nil || s.eng == nil {
		return
	}
	s.live.apply.Lock()
	defer s.live.apply.Unlock()
	cfg := s.settings.Get().Enhancement.Live
	s.live.engine.SetQuality(cfg.Quality, cfg.AdaptiveQuality)
	recipe := live.Recipe{}
	if cfg.Enabled {
		recipe = s.liveRecipe(s.liveLook(), cfg)
	}
	s.live.mu.Lock()
	s.live.colour, s.live.retouch = !recipe.Config.IsIdentity() && recipe.Enabled, recipe.Enabled && !recipe.Beauty.IsIdentity()
	s.live.mu.Unlock()
	s.live.engine.SetRecipe(recipe)
}

// liveLook is the enhancement the preview stands for.
func (s *Service) liveLook() enhancement.Snapshot {
	sn := s.eng.Snapshot()
	switch sn.State {
	case capture.Countdown, capture.Capturing, capture.Review, capture.Saving, capture.Error:
		sid := sn.SessionID
		if s.inBooth() {
			sid = s.boothSession()
		}
		if sid != "" {
			snap, err := s.sessionSnapshot(sid)
			if err != nil {
				return enhancement.Disabled()
			}
			return snap
		}
	}
	if s.inBooth() {
		if mode, looks, def := s.guestPolicy(); mode != enhancement.GuestLocked {
			s.live.mu.Lock()
			id := s.live.pick
			s.live.mu.Unlock()
			i := slices.IndexFunc(looks, func(l enhancement.SessionLook) bool { return l.ID == id })
			if i < 0 {
				i = slices.IndexFunc(looks, func(l enhancement.SessionLook) bool { return l.ID == def })
			}
			if i >= 0 {
				return looks[i].Recipe
			}
		}
	}
	st := s.settings.Get().Enhancement
	return s.effectiveSnapshot(st.Enabled, st.DefaultPresetID, st.DefaultIntensity, st.Beauty)
}

// liveRecipe is what the preview is to show of a look: its colour, its skin
// retouch, both or neither, as the operator's live mode says. The look itself
// (a session's frozen recipe, a guest's choice, the operator's style) was
// chosen by liveLook; nothing here can change it, and nothing here is stored.
func (s *Service) liveRecipe(snap enhancement.Snapshot, mode settings.LivePreview) live.Recipe {
	r := live.Recipe{Enabled: true}
	if !snap.Enabled {
		return r // Original: the camera as it is
	}
	if mode.Mode != "beauty" {
		// A missing LUT leaves the table empty: the engine reports the failure
		// and shows the camera instead of a different look.
		if cfg, ok, _ := s.colourConfig(snap); ok {
			r.Config, r.Name = cfg, snap.PresetID
		}
	}
	// The retouch is experimental: Booth Mode shows it only when the operator has
	// said so, and only the retouch the look itself carries.
	if mode.Mode != "color" && (!s.inBooth() || mode.Beauty.AllowInBooth) && snap.Beauty.Enabled && !snap.Beauty.IsIdentity() {
		r.Beauty, r.MaxFaces = snap.Beauty, mode.Beauty.MaxFaces
		if r.Name == "" {
			r.Name = "beauty"
		}
	}
	return r
}

// colourConfig is the colour part of a look and nothing else: no skin retouch and no film grain. The live preview
// and the boomerang GIF both take their colour from here, so there is one definition of what a look does to colour.
// ok is false when the look leaves colours as they are. lutErr is set when the look names a LUT that cannot be read;
// the config is then not the look.
func (s *Service) colourConfig(snap enhancement.Snapshot) (cfg enhancement.Config, ok bool, lutErr error) {
	if !snap.Enabled || snap.Intensity <= 0 {
		return enhancement.Config{}, false, nil
	}
	cfg = snap.Config(0, nil)
	cfg.Beauty = enhancement.BeautyConfig{}
	cfg.Adjustments.Grain = enhancement.Grain{}
	if snap.LUT != nil {
		cfg.LUTTable, lutErr = s.presets.Table(snap.LUT.SHA256)
	}
	return cfg, !cfg.IsIdentity(), lutErr
}

// SetLiveLook shows the booth guest's choice on the preview before the session
// starts. It changes no setting. "" returns to the default look.
func (s *Service) SetLiveLook(lookID string) error {
	if lookID == "" { // forgetting a choice is always allowed
		s.live.setPick("")
		s.applyLive()
		return nil
	}
	mode, looks, _ := s.guestPolicy()
	if mode == enhancement.GuestLocked || !slices.ContainsFunc(looks, func(l enhancement.SessionLook) bool { return l.ID == lookID }) {
		return errLookUnavailable()
	}
	switch s.eng.Snapshot().State {
	case capture.Countdown, capture.Capturing, capture.Review, capture.Saving:
		return newUserErr("The look cannot be changed now.", "")
	}
	s.live.setPick(lookID)
	s.applyLive()
	return nil
}

// LiveStatus is what the screens need to know about the live preview.
type LiveStatus struct {
	Enabled    bool   `json:"enabled"`    // the operator switched the live look on
	Look       string `json:"look"`       // style shown; "" = the camera as it is
	Processing bool   `json:"processing"` // frames are being graded right now
	Fallback   string `json:"fallback"`   // "" | overload | error: the camera is shown instead

	// Studio only.
	// RequestedMode is what the operator chose (original | color | beauty | both);
	// EffectiveMode is what frames show now, after any fallback.
	RequestedMode string       `json:"requestedMode,omitempty"`
	EffectiveMode string       `json:"effectiveMode,omitempty"`
	Metrics       *live.Status `json:"metrics,omitempty"`
	CPUPercent    float64      `json:"cpuPercent,omitempty"` // of one core, the whole application
	WorkingSetMB  uint64       `json:"workingSetMb,omitempty"`
	PeakMB        uint64       `json:"peakMb,omitempty"`
}

// LivePreviewStatus reports the preview. In Booth Mode it carries no diagnostics.
func (s *Service) LivePreviewStatus() LiveStatus {
	st := s.live.engine.Status()
	cfg := s.settings.Get().Enhancement.Live
	out := LiveStatus{Enabled: cfg.Enabled, Look: st.Look, Processing: st.Processing, Fallback: st.Fallback}
	if s.inBooth() {
		return out // a guest's screen gets nothing about faces, masks or models
	}
	out.Metrics = &st
	out.RequestedMode, out.EffectiveMode = "original", "original"
	if cfg.Enabled {
		out.RequestedMode = cfg.Mode
		s.live.mu.Lock()
		colour, retouch := s.live.colour, s.live.retouch
		s.live.mu.Unlock()
		colour = colour && st.Processing
		retouch = retouch && st.Beauty.Active
		switch {
		case colour && retouch:
			out.EffectiveMode = "both"
		case colour:
			out.EffectiveMode = "color"
		case retouch:
			out.EffectiveMode = "beauty"
		}
	}
	if cpu, ws, peak, ok := processUsage(); ok {
		out.WorkingSetMB, out.PeakMB = ws>>20, peak>>20
		s.live.mu.Lock()
		if now := time.Now(); now.Sub(s.live.cpuAt) >= 500*time.Millisecond {
			if !s.live.cpuAt.IsZero() {
				s.live.load = 100 * float64(cpu-s.live.cpu) / float64(now.Sub(s.live.cpuAt))
			}
			s.live.cpu, s.live.cpuAt = cpu, now
		}
		out.CPUPercent = s.live.load
		s.live.mu.Unlock()
	}
	return out
}

// logLive writes one summary line for a preview that is running.
func (s *Service) logLive() {
	st := s.live.engine.Status()
	if !st.Running || st.Look == "" {
		return
	}
	s.log.Info("live preview", "look", st.Look, "level", st.Level.Name, "input_fps", round1(st.InputFPS), "output_fps", round1(st.OutputFPS),
		"process_p50_ms", round1(st.ProcessP50), "process_p95_ms", round1(st.ProcessP95), "age_p95_ms", round1(st.AgeP95),
		"decode_ms", round1(st.DecodeMS), "encode_ms", round1(st.EncodeMS), "dropped", st.Dropped, "errors", st.Errors,
		"fallbacks", st.Fallbacks, "fallback", st.Fallback, "busy", st.Busy, "viewers", st.Subscribers, "stream", st.Generation, "revision", st.Revision,
		"source", fmt.Sprintf("%dx%d", st.SourceWidth, st.SourceHeight), "shown", fmt.Sprintf("%dx%d", st.Width, st.Height), "replaced", st.Replaced, "late", st.Late,
		"beauty", st.Beauty.Active, "beauty_stage", st.Beauty.Stage, "beauty_reason", st.Beauty.Reason, "beauty_faces", st.Beauty.Faces,
		"beauty_p95_ms", round1(st.Beauty.P95), "beauty_frames", st.Beauty.Frames, "masks_rejected", st.Beauty.Rejected)
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

// liveStream serves /live.mjpg: the camera preview with the current look. Every
// viewer shares one processor; a slow one misses frames. The stream follows a
// reconnected camera. It is allowed in Booth Mode because the request cannot
// choose anything.
func (m *mediaServer) liveStream(w http.ResponseWriter, r *http.Request) {
	const boundary = "frame"
	if m.s.mgr.Camera() == nil {
		http.Error(w, "no live view", http.StatusServiceUnavailable)
		return
	}
	sub, err := m.s.live.engine.Subscribe()
	if err != nil {
		http.Error(w, "closed", http.StatusServiceUnavailable)
		return
	}
	defer sub.Close()
	m.s.applyLive()
	started := time.Now()
	m.s.log.Info("live stream opened", "viewers", m.s.live.engine.Status().Subscribers)
	defer func() { m.s.log.Info("live stream closed", "duration_ms", time.Since(started).Milliseconds()) }()
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	rc := http.NewResponseController(w)
	for {
		out, err := sub.Next(r.Context())
		if err != nil {
			return
		}
		if err := rc.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && err != http.ErrNotSupported {
			return
		}
		if _, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(out.JPEG)); err != nil {
			return
		}
		if _, err := w.Write(out.JPEG); err != nil {
			return
		}
		if _, err := w.Write([]byte("\r\n")); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
