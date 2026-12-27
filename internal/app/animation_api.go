package app

import (
	"context"
	"errors"
	"runtime"
	"sync"

	"github.com/st-mich43l/apexvoid-photobooth/internal/animation"
	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
	"github.com/st-mich43l/apexvoid-photobooth/internal/video"
)

// The boomerang GIF (GIF-1).
//
//	COUNTDOWN  the Recorder keeps the camera's own live-view frames (animation.Recorder; the camera manager, never the live engine)
//	CAPTURING  the last 1.6 s are frozen as the clip of that slot
//	COMPLETED  the clip of the first chosen photo is handed to ONE background worker, which colours it with the look the
//	           session ended with, has ffmpeg make the GIF and stores it as media of kind "animation"
//
// Nothing here is on the path of a photograph: the capture engine, the stored photos, the finished picture and the print
// never read or wait for any of it. A GIF that cannot be made is a log line, not a message to the guest.

// States of a session's GIF.
const (
	AnimationOff         = "off"         // the setting is off
	AnimationMaking      = "making"      // being made, in the background
	AnimationReady       = "ready"       // stored in the library
	AnimationUnavailable = "unavailable" // there will be none (no clip, no ffmpeg, an error): the guest is told nothing
)

// AnimationState is the GIF of one session, as the screens see it.
type AnimationState struct {
	SessionID  string `json:"sessionId"`
	State      string `json:"state"`
	MediaID    string `json:"mediaId,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// AnimationSupport tells Studio whether GIFs can be made on this computer.
type AnimationSupport struct {
	Enabled bool `json:"enabled"`
	// Available is false when FFmpeg cannot be found; Reason then says why, in plain words.
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

const (
	animationQueue   = 4 // sessions waiting for the worker; more are dropped (and logged), never waited for
	animationHistory = 16
)

type animationJob struct {
	sessionID string
	simulated bool
	clips     []*animation.Clip
}

type animationHub struct {
	s   *Service
	rec *animation.Recorder

	mu     sync.Mutex
	states map[string]AnimationState
	order  []string
	closed bool

	jobs   chan animationJob
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	encode func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) // tests replace it
	locate func(configured string) (string, error)                                                              // tests replace it
}

func (s *Service) newAnimation() *animationHub {
	ctx, cancel := context.WithCancel(context.Background())
	a := &animationHub{
		s: s, states: map[string]AnimationState{}, jobs: make(chan animationJob, animationQueue),
		ctx: ctx, cancel: cancel, done: make(chan struct{}), encode: animation.Encode, locate: video.Locate,
	}
	a.rec = animation.New(s.mgr, animation.Options{
		Enabled: func() bool { return s.settings.Get().Animation.Enabled },
		Log:     s.log,
	})
	go a.work()
	return a
}

// close stops the worker (killing an ffmpeg that is running), and frees every frame.
func (a *animationHub) close() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	a.mu.Unlock()
	a.cancel()
	<-a.done
	a.rec.Close()
}

// follow is called with every snapshot of the capture engine. It is quick and never waits.
func (a *animationHub) follow(sn capture.Snapshot) {
	a.rec.Follow(sn)
	if sn.State == capture.Completed {
		a.completed(sn)
	}
}

// completed starts the GIF of a session that has just been completed, once.
func (a *animationHub) completed(sn capture.Snapshot) {
	a.mu.Lock()
	if _, seen := a.states[sn.SessionID]; seen || a.closed {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	log := a.s.log.With("session_id", sn.SessionID)
	switch {
	case !a.s.settings.Get().Animation.Enabled:
		a.rec.Drop()
		a.set(AnimationState{SessionID: sn.SessionID, State: AnimationOff})
		return
	case sn.ResultID == "":
		a.rec.Drop()
		log.Info("boomerang: none, the finished picture was not saved")
		a.set(AnimationState{SessionID: sn.SessionID, State: AnimationUnavailable})
		return
	}
	ids := make([]string, 0, len(sn.Taken))
	for _, shot := range sn.Taken { // in the order the guest chose them
		ids = append(ids, shot.MediaID)
	}
	clips := a.rec.Take(sn.SessionID, ids)
	if len(clips) == 0 {
		log.Info("boomerang: none, no photo of the session has a clip")
		a.set(AnimationState{SessionID: sn.SessionID, State: AnimationUnavailable})
		return
	}
	a.set(AnimationState{SessionID: sn.SessionID, State: AnimationMaking})
	select {
	case a.jobs <- animationJob{sessionID: sn.SessionID, simulated: sn.Simulated, clips: clips}:
	default:
		for _, c := range clips {
			c.Release()
		}
		log.Warn("boomerang: none, the encoder is still busy with earlier sessions")
		a.set(AnimationState{SessionID: sn.SessionID, State: AnimationUnavailable})
	}
}

// set records and publishes the state of a session's GIF.
func (a *animationHub) set(st AnimationState) {
	a.mu.Lock()
	if _, known := a.states[st.SessionID]; !known {
		a.order = append(a.order, st.SessionID)
		if len(a.order) > animationHistory {
			delete(a.states, a.order[0])
			a.order = a.order[1:]
		}
	}
	a.states[st.SessionID] = st
	a.mu.Unlock()
	a.s.emit("animation:state", st)
}

func (a *animationHub) state(sessionID string) AnimationState {
	a.mu.Lock()
	defer a.mu.Unlock()
	if st, ok := a.states[sessionID]; ok {
		return st
	}
	return AnimationState{SessionID: sessionID, State: AnimationOff}
}

// work makes the GIFs, one at a time.
func (a *animationHub) work() {
	defer close(a.done)
	for {
		select {
		case <-a.ctx.Done():
			a.drain()
			return
		case job := <-a.jobs:
			a.make(job)
		}
	}
}

// drain frees what is still queued when the application ends.
func (a *animationHub) drain() {
	for {
		select {
		case job := <-a.jobs:
			for _, c := range job.clips {
				c.Release()
			}
		default:
			return
		}
	}
}

// make encodes and stores the GIF of one session. Whatever goes wrong, the session's state ends as unavailable and the frames are freed.
func (a *animationHub) make(job animationJob) {
	log := a.s.log.With("session_id", job.sessionID)
	defer func() {
		for _, c := range job.clips {
			c.Release()
		}
	}()
	fail := func(why string, err error) {
		attrs := []any{"reason", why}
		if err != nil {
			attrs = append(attrs, "error", err.Error())
		}
		log.Warn("boomerang: none", attrs...)
		a.set(AnimationState{SessionID: job.sessionID, State: AnimationUnavailable})
	}
	ffmpeg, err := a.locate(a.s.settings.Get().FFmpegPath)
	if err != nil {
		fail("ffmpeg is not available", err)
		return
	}
	look, err := a.s.animationLook(job.sessionID)
	if err != nil {
		fail("the look of the session cannot be applied", err)
		return
	}
	var res animation.Result
	var lastErr error
	for _, clip := range job.clips { // the first photo's clip; the next one only when it cannot be used
		res, lastErr = a.encode(a.ctx, clip, animation.EncodeOptions{FFmpeg: ffmpeg, Look: look, Log: log})
		if lastErr == nil || !errors.Is(lastErr, animation.ErrTooFewFrames) {
			break
		}
	}
	if lastErr != nil {
		fail("the GIF could not be encoded", lastErr)
		return
	}
	m, err := a.s.store.AddAnimation(job.sessionID, sessions.AnimationInput{GIF: res.GIF, Thumb: res.Thumb, Width: res.Width, Height: res.Height,
		DurationMs: res.Duration.Milliseconds(), Simulated: job.simulated, Source: "boomerang"})
	if err != nil {
		fail("the GIF could not be saved", err)
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	log.Info("boomerang ready", "media_id", m.ID, "encode_ms", res.Took.Milliseconds(), "size_bytes", len(res.GIF), "frames", res.Frames,
		"width", res.Width, "height", res.Height, "retried_360", res.Retried, "over_target", res.Larger, "heap_mb", ms.HeapAlloc>>20, "sys_mb", ms.Sys>>20)
	a.set(AnimationState{SessionID: job.sessionID, State: AnimationReady, MediaID: m.ID, Width: m.Width, Height: m.Height, DurationMs: m.DurationMs})
}

// animationLook is the colour of the look the session ended with, as the engine's own compiled transform
// (nil: the camera's colours as they are). It is read when the GIF is made, after the session was completed, so a
// look the guest changed during review is the one that counts. Skin retouch and film grain are not part of it.
func (s *Service) animationLook(sessionID string) (*enhancement.ColorTransform, error) {
	snap, err := s.sessionSnapshot(sessionID)
	if err != nil {
		return nil, err
	}
	cfg, ok, lutErr := s.colourConfig(snap)
	if lutErr != nil {
		return nil, lutErr
	}
	if !ok {
		return nil, nil
	}
	return enhancement.NewColorTransform(cfg)
}

// AnimationStatus is the state of a session's GIF. In Booth Mode it answers only for the session on screen.
func (s *Service) AnimationStatus(sessionID string) (AnimationState, error) {
	if err := s.guestSessionOnly(sessionID); err != nil {
		return AnimationState{}, err
	}
	return s.anim.state(sessionID), nil
}

// AnimationSupport tells whether a GIF can be made here: Studio shows the setting disabled, with the reason, when not.
func (s *Service) AnimationSupport() (AnimationSupport, error) {
	if err := s.operatorOnly(); err != nil {
		return AnimationSupport{}, err
	}
	out := AnimationSupport{Enabled: s.settings.Get().Animation.Enabled, Available: true}
	if _, err := video.Locate(s.settings.Get().FFmpegPath); err != nil {
		out.Available, out.Reason = false, "ffmpeg"
	}
	return out, nil
}

// animationMemory is for tests and measurements: what the recorder holds.
func (s *Service) animationMemory() int64 { return s.anim.rec.Held() }
