package app

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image/gif"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/animation"
	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
	"github.com/st-mich43l/apexvoid-photobooth/internal/video"
)

// animEvents keeps every animation event, in order.
type animEvents struct {
	mu     sync.Mutex
	states []AnimationState
}

func (e *animEvents) emit(name string, v any) {
	if st, ok := v.(AnimationState); ok && name == "animation:state" {
		e.mu.Lock()
		e.states = append(e.states, st)
		e.mu.Unlock()
	}
}

func (e *animEvents) of(session string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, st := range e.states {
		if st.SessionID == session {
			out = append(out, st.State)
		}
	}
	return out
}

// wait returns the first event of the session that has the state.
func (e *animEvents) wait(t *testing.T, session, state string) AnimationState {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		for _, st := range e.states {
			if st.SessionID == session && st.State == state {
				e.mu.Unlock()
				return st
			}
		}
		e.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %q event for %s; events: %v", state, session, e.of(session))
	return AnimationState{}
}

// boomerangTick makes a countdown of three seconds last 1.2 s: about fifteen live-view frames from the simulated camera.
// A shorter one gave too few frames (the minimum is eight, 80 ms apart) on a hosted Windows runner, whose timers are coarser.
const boomerangTick = 400 * time.Millisecond

type boomerangRig struct {
	*Service
	root string
	ev   *animEvents
}

// newBoomerangApp is an application with the simulated camera connected and live view on, showing the calibration
// grid so that photographs are the same from one run to the next.
func newBoomerangApp(t *testing.T, enabled bool) *boomerangRig {
	t.Helper()
	ev := &animEvents{}
	s, root := newTestAppWith(t, boomerangTick, ev.emit)
	s.mock.Grid = true
	// small pictures: drawing the grid for every live frame is slow under the race detector, and a slow camera is not what these tests are about
	s.mock.Width, s.mock.Height, s.mock.LiveWidth, s.mock.LiveHeight = 600, 400, 320, 214
	if _, err := s.PatchSettings(map[string]any{"countdownSeconds": 3, "animation": map[string]any{"enabled": enabled}}); err != nil {
		t.Fatal(err)
	}
	connectMock(t, s)
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	// a failed test shows why the boomerang was made or not: the log lines about it
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		entries, _ := os.ReadDir(s.db.Layout.LogsDir())
		for _, e := range entries {
			b, _ := os.ReadFile(filepath.Join(s.db.Layout.LogsDir(), e.Name()))
			for _, line := range strings.Split(string(b), "\n") {
				if strings.Contains(line, "boomerang") {
					t.Log("app log: " + line)
				}
			}
		}
	})
	return &boomerangRig{Service: s, root: root, ev: ev}
}

// stubFFmpeg lets a test that replaces the encoder run on a machine without FFmpeg (the hosted Windows runner has none).
func stubFFmpeg(string) (string, error) { return "ffmpeg-is-replaced-in-this-test", nil }

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := video.Locate(""); err != nil {
		t.Skipf("no ffmpeg on this machine: %v", err)
	}
}

// session shoots `count` candidates for a frame of `photos` photos and accepts the given slots.
func (r *boomerangRig) session(t *testing.T, photos, count int, slots ...int) capture.Snapshot {
	t.Helper()
	if err := r.StartShootingWithCount(frameFor(photos), "", "", count); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, r.Service, capture.Review)
	if err := r.AcceptSelectedPhotos(slots); err != nil {
		t.Fatal(err)
	}
	return waitShoot(t, r.Service, capture.Completed)
}

// finish is what Finish and Home do.
func (r *boomerangRig) finish(t *testing.T) {
	t.Helper()
	if err := r.RecoverShooting(); err != nil {
		t.Fatal(err)
	}
	if err := r.StartPreview(); err != nil {
		t.Fatal(err)
	}
}

func (r *boomerangRig) animations(t *testing.T, session string) []sessions.Media {
	t.Helper()
	ms, err := r.store.ListMedia(session, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []sessions.Media
	for _, m := range ms {
		if m.Kind == sessions.KindAnimation {
			out = append(out, m)
		}
	}
	return out
}

func readFile(t *testing.T, s *Service, id, kind string) []byte {
	t.Helper()
	p, err := s.store.FilePath(id, kind)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ---- the setting ----

func TestBoomerangIsOffByDefault(t *testing.T) {
	s, _, _ := newTestApp(t)
	if s.GetSettings().Animation.Enabled {
		t.Fatal("the boomerang GIF must be off until the operator switches it on")
	}
}

func TestWithTheSettingOffNothingIsRecordedAndGuestsSeeNoChange(t *testing.T) {
	off := newBoomerangApp(t, false)
	sn := off.session(t, 2, 3, 2, 0)
	if held := off.animationMemory(); held != 0 {
		t.Fatalf("%d bytes held with the setting off", held)
	}
	if st := off.ev.wait(t, sn.SessionID, AnimationOff); st.MediaID != "" {
		t.Fatalf("%+v", st)
	}
	if len(off.animations(t, sn.SessionID)) != 0 {
		t.Fatal("a GIF was made with the setting off")
	}
	if st, err := off.AnimationStatus(sn.SessionID); err != nil || st.State != AnimationOff {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestPhotosAndTheFinishedPictureAreByteForByteTheSameWithTheSettingOn(t *testing.T) {
	needFFmpeg(t)
	run := func(enabled bool) (photos [][]byte, strip []byte, sn capture.Snapshot) {
		r := newBoomerangApp(t, enabled)
		sn = r.session(t, 2, 3, 2, 0)
		ms, _ := r.store.ListMedia(sn.SessionID, 100, 0)
		for _, m := range ms {
			if m.Kind == "photo" {
				photos = append(photos, readFile(t, r.Service, m.ID, "original"))
			}
		}
		strip = readFile(t, r.Service, sn.ResultID, "original")
		if enabled {
			r.ev.wait(t, sn.SessionID, AnimationReady)
		}
		return
	}
	offPhotos, offStrip, _ := run(false)
	onPhotos, onStrip, _ := run(true)
	if len(offPhotos) != 2 || len(onPhotos) != 2 {
		t.Fatalf("%d / %d photos", len(offPhotos), len(onPhotos))
	}
	for i := range offPhotos {
		if !bytes.Equal(offPhotos[i], onPhotos[i]) {
			t.Fatalf("photo %d differs with the GIF on", i)
		}
	}
	if !bytes.Equal(offStrip, onStrip) {
		t.Fatal("the finished picture differs with the GIF on")
	}
}

// ---- the GIF ----

func TestACompletedSessionGetsItsGIFInTheLibrary(t *testing.T) {
	needFFmpeg(t)
	r := newBoomerangApp(t, true)
	sn := r.session(t, 2, 3, 2, 0)
	if got := r.ev.of(sn.SessionID); len(got) == 0 || got[0] != AnimationMaking {
		t.Fatalf("the first event must be 'making': %v", got)
	}
	st := r.ev.wait(t, sn.SessionID, AnimationReady)
	// the simulated camera shows about fifteen pictures a second, so a 1.2 s countdown gives 8 to 19 of them
	frames := int(st.DurationMs / 80)
	if st.MediaID == "" || st.Width == 0 || st.DurationMs%80 != 0 || frames < 2*animation.MinFrames-2 || frames > 38 {
		t.Fatalf("%+v", st)
	}
	as := r.animations(t, sn.SessionID)
	if len(as) != 1 || as[0].ID != st.MediaID {
		t.Fatalf("%+v", as)
	}
	m := as[0]
	if m.Kind != "animation" || m.Status != sessions.MediaActive || !m.Simulated || m.SHA256 == "" || m.DurationMs != st.DurationMs || m.Width != st.Width || m.Height != st.Height {
		t.Fatalf("%+v", m)
	}
	if !strings.HasPrefix(m.RelPath, "sessions/"+sn.SessionID+"/exports/GIF_") || !strings.HasSuffix(m.RelPath, ".gif") || m.ThumbRel == "" {
		t.Fatalf("%+v", m)
	}
	data := readFile(t, r.Service, m.ID, "original")
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Image) != frames || g.LoopCount != 0 || g.Delay[0] != 8 || g.Config.Width != m.Width || int64(len(data)) != m.SizeBytes {
		t.Fatalf("%d frames, loop %d, delay %d, %dx%d", len(g.Image), g.LoopCount, g.Delay[0], g.Config.Width, g.Config.Height)
	}
	if r.animationMemory() != 0 {
		t.Fatalf("%d bytes of raw frames are still held", r.animationMemory())
	}
	// no temporary file is left in the session
	if left, _ := filepath.Glob(filepath.Join(r.root, "sessions", sn.SessionID, "*", ".tmp-*")); len(left) != 0 {
		t.Fatalf("%v", left)
	}
	// it is in the session ZIP, under animations/, and nowhere else
	zipPath, err := r.ExportSession(sn.SessionID, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var inAnimations, gifsElsewhere int
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, ".gif") {
			if strings.HasPrefix(f.Name, "animations/") {
				inAnimations++
			} else {
				gifsElsewhere++
			}
		}
	}
	if inAnimations != 1 || gifsElsewhere != 0 {
		t.Fatalf("%d in animations/, %d elsewhere", inAnimations, gifsElsewhere)
	}
	// the library keeps working with it: verify (deep), trash, restore, empty trash
	if rep, err := r.VerifyLibrary(true); err != nil || len(rep.Corrupt) != 0 || len(rep.Missing) != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	if err := r.TrashMedia(m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.root, filepath.FromSlash(m.RelPath))); !os.IsNotExist(err) {
		t.Fatalf("the trashed GIF is still in the session: %v", err)
	}
	if err := r.RestoreMedia(m.ID); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, r.Service, m.ID, "original"); !bytes.Equal(got, data) {
		t.Fatal("the restored GIF differs")
	}
	if err := r.TrashMedia(m.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := r.EmptyTrash(); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
}

func TestAGIFIsNotAPhotoItCannotBePrintedEditedOrUsedAsASource(t *testing.T) {
	needFFmpeg(t)
	r := newBoomerangApp(t, true)
	sn := r.session(t, 1, 2, 1)
	id := r.ev.wait(t, sn.SessionID, AnimationReady).MediaID
	if _, err := r.printSource(id, "", "", false, false); err == nil || !strings.Contains(err.Error(), "GIF") {
		t.Fatalf("a GIF was accepted for printing: %v", err)
	}
	if _, err := r.PrintResult(id, "req-1"); err == nil {
		t.Fatal("a GIF was printed as the finished picture")
	}
	if _, err := r.store.SaveEdits(id, media.Edits{Rotate: 90}); err == nil || !strings.Contains(err.Error(), "GIF") {
		t.Fatalf("a GIF was edited: %v", err)
	}
	if _, err := r.store.Media(id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.photoForSource(id); err == nil {
		t.Fatal("a GIF was offered to the enhancement studio as a photograph")
	}
	// the session's photos and strip are still what they were: the GIF is not among them
	ms, _ := r.store.ListMedia(sn.SessionID, 100, 0)
	kinds := map[string]int{}
	for _, m := range ms {
		kinds[m.Kind]++
	}
	if kinds["photo"] != 1 || kinds["strip"] != 1 || kinds["animation"] != 1 {
		t.Fatalf("%v", kinds)
	}
	// and the session's cover in the library is its finished picture
	page, err := r.store.QuerySessions(sessions.SessionQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range page.Items {
		if it.ID == sn.SessionID && it.ThumbnailID != sn.ResultID {
			t.Fatalf("the cover of the session is %s, not its finished picture %s", it.ThumbnailID, sn.ResultID)
		}
	}
}

func TestTheGIFComesFromTheFirstChosenPhotosCountdown(t *testing.T) {
	r := newBoomerangApp(t, true)
	var mu sync.Mutex
	var seen []*animation.Clip
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		mu.Lock()
		seen = append(seen, clip)
		mu.Unlock()
		return animation.Result{}, errors.New("stop here")
	}
	if err := r.StartShootingWithCount(frameFor(2), "", "", 4); err != nil {
		t.Fatal(err)
	}
	rv := waitShoot(t, r.Service, capture.Review)
	bySlot := map[int]string{}
	for _, sh := range rv.Taken {
		bySlot[sh.Slot] = sh.MediaID
	}
	if err := r.AcceptSelectedPhotos([]int{3, 1}); err != nil {
		t.Fatal(err)
	}
	sn := waitShoot(t, r.Service, capture.Completed)
	r.ev.wait(t, sn.SessionID, AnimationUnavailable)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0].PhotoID != bySlot[3] || seen[0].Slot != 3 {
		t.Fatalf("the clip of the first chosen photo (slot 3, %s) was not the one encoded: %+v", bySlot[3], seen)
	}
}

func TestIfTheFirstClipCannotBeUsedTheNextChosenPhotosClipIsTried(t *testing.T) {
	r := newBoomerangApp(t, true)
	var tried []int
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		tried = append(tried, clip.Slot)
		if len(tried) == 1 {
			return animation.Result{}, animation.ErrTooFewFrames
		}
		return animation.Result{GIF: []byte("GIF89a"), Width: 4, Height: 4, Frames: 38, Duration: 3040 * time.Millisecond}, nil
	}
	sn := r.session(t, 2, 4, 2, 0)
	r.ev.wait(t, sn.SessionID, AnimationReady)
	if len(tried) != 2 || tried[0] != 2 || tried[1] != 0 {
		t.Fatalf("clips tried, by slot: %v", tried)
	}
}

func TestTheGIFHasTheLookTheSessionEndedWith(t *testing.T) {
	r := newBoomerangApp(t, true)
	var look *enhancement.ColorTransform
	var mu sync.Mutex
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		mu.Lock()
		look = o.Look
		mu.Unlock()
		return animation.Result{}, errors.New("stop here")
	}
	if err := r.StartShootingWithCount(frameFor(1), "", "", 2); err != nil {
		t.Fatal(err)
	}
	rv := waitShoot(t, r.Service, capture.Review)
	// the look is changed during review (what SetSessionLook does)
	snap, err := r.sessionSnapshot(rv.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	snap.Enabled, snap.Intensity, snap.PresetID = true, 1, "mono-test"
	snap.Adjustments = &enhancement.Adjustments{Mono: enhancement.Monochrome{Enabled: true, Red: 1, Green: 1, Blue: 1}}
	if err := r.store.SetEnhancement(rv.SessionID, snap.String()); err != nil {
		t.Fatal(err)
	}
	if err := r.AcceptSelectedPhotos([]int{0}); err != nil {
		t.Fatal(err)
	}
	sn := waitShoot(t, r.Service, capture.Completed)
	r.ev.wait(t, sn.SessionID, AnimationUnavailable)
	mu.Lock()
	defer mu.Unlock()
	if look == nil {
		t.Fatal("the look the guest ended with was not applied to the GIF")
	}
	if rr, g, b := look.RGB(200, 60, 30); absf(rr-g) > 0.01 || absf(g-b) > 0.01 {
		t.Fatalf("the GIF's look is not the final (monochrome) one: %.3f %.3f %.3f", rr, g, b)
	}
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestTheLooksSkinRetouchAndFilmGrainAreNotPartOfTheGIF(t *testing.T) {
	s, _, _ := newTestApp(t)
	snap := enhancement.Disabled()
	snap.Enabled, snap.Intensity, snap.PresetID = true, 1, "x"
	snap.Adjustments = &enhancement.Adjustments{Contrast: 0.3, Grain: enhancement.Grain{Amount: 0.8, Size: 1}}
	snap.Beauty = enhancement.BeautyConfig{Enabled: true, Smoothing: 0.9}
	cfg, ok, err := s.colourConfig(snap)
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if cfg.Adjustments.Grain.Amount != 0 || cfg.Beauty.Enabled || cfg.Adjustments.Contrast != 0.3 {
		t.Fatalf("%+v", cfg)
	}
	if _, ok, _ := s.colourConfig(enhancement.Disabled()); ok {
		t.Fatal("Original has no colour change")
	}
}

// ---- failures never touch the session ----

func TestWithoutFFmpegPhotosAndThePictureAreUntouchedAndNoGIFIsMade(t *testing.T) {
	r := newBoomerangApp(t, true)
	t.Setenv("PATH", "")
	if _, err := video.Locate(""); err == nil {
		t.Skip("an ffmpeg is built in or beside this test")
	}
	sn := r.session(t, 2, 3, 0, 1)
	r.ev.wait(t, sn.SessionID, AnimationUnavailable)
	if sn.ResultID == "" || sn.Warning != "" || len(r.animations(t, sn.SessionID)) != 0 {
		t.Fatalf("%+v", sn)
	}
	if r.animationMemory() != 0 {
		t.Fatal("frames held after a failed GIF")
	}
	if sup, err := r.AnimationSupport(); err != nil || sup.Available || sup.Reason != "ffmpeg" {
		t.Fatalf("%+v %v", sup, err)
	}
	// the next session is not held up by any of it
	r.finish(t)
	next := r.session(t, 1, 1, 0)
	if next.ResultID == "" {
		t.Fatal("the next session did not finish")
	}
}

func TestAnFFmpegThatDiesLosesNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-in for ffmpeg")
	}
	r := newBoomerangApp(t, true)
	fake := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nkill -9 $$\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PatchSettings(map[string]any{"ffmpegPath": fake}); err != nil {
		t.Fatal(err)
	}
	sn := r.session(t, 2, 3, 0, 2)
	r.ev.wait(t, sn.SessionID, AnimationUnavailable)
	ms, _ := r.store.ListMedia(sn.SessionID, 100, 0)
	photos := 0
	for _, m := range ms {
		if m.Kind == "photo" && m.Status == sessions.MediaActive {
			photos++
		}
	}
	if photos != 2 || sn.ResultID == "" || len(r.animations(t, sn.SessionID)) != 0 {
		t.Fatalf("%d photos, result %q", photos, sn.ResultID)
	}
}

func TestAFullDiskLosesNothingAndEndsAsUnavailable(t *testing.T) {
	r := newBoomerangApp(t, true)
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		// the library's exports folder becomes unwritable before the GIF is stored
		_ = os.RemoveAll(filepath.Join(r.root, "sessions", clip.SessionID, "exports"))
		if err := os.WriteFile(filepath.Join(r.root, "sessions", clip.SessionID, "exports"), []byte("a file where a folder was"), 0o644); err != nil {
			t.Error(err)
		}
		return animation.Result{GIF: []byte("GIF89a....."), Width: 4, Height: 4, Frames: 38, Duration: 3040 * time.Millisecond}, nil
	}
	sn := r.session(t, 1, 2, 1)
	r.ev.wait(t, sn.SessionID, AnimationUnavailable)
	if len(r.animations(t, sn.SessionID)) != 0 {
		t.Fatal("a GIF is listed although it could not be written")
	}
	if sn.ResultID == "" {
		t.Fatal("the finished picture was lost")
	}
}

func TestEveryWayOutOfASessionFreesTheRecording(t *testing.T) {
	r := newBoomerangApp(t, true)
	cases := map[string]func(){
		"cancel while counting down": func() {
			until(t, "a recording", func() bool { return r.animationMemory() > 0 })
			if err := r.CancelShooting(); err != nil {
				t.Fatal(err)
			}
		},
		"cancel in review": func() {
			waitShoot(t, r.Service, capture.Review)
			if err := r.CancelShooting(); err != nil {
				t.Fatal(err)
			}
		},
		"recover in review": func() {
			waitShoot(t, r.Service, capture.Review)
			if err := r.RecoverShooting(); err != nil {
				t.Fatal(err)
			}
		},
		"recover while counting down": func() {
			until(t, "a recording", func() bool { return r.animationMemory() > 0 })
			if err := r.RecoverShooting(); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, leave := range cases {
		t.Run(name, func(t *testing.T) {
			if err := r.StartShootingWithCount(frameFor(1), "", "", 2); err != nil {
				t.Fatal(err)
			}
			leave()
			if err := r.RecoverShooting(); err != nil {
				t.Fatal(err)
			}
			until(t, "the recording to be freed", func() bool { return r.animationMemory() == 0 })
			if err := r.StartPreview(); err != nil {
				t.Fatal(err)
			}
		})
	}
	r.RecoverShooting()
}

func TestTheNextSessionNeverWaitsForAGIFStillBeingMade(t *testing.T) {
	r := newBoomerangApp(t, true)
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return animation.Result{}, ctx.Err()
		}
		return animation.Result{GIF: []byte("GIF89a....."), Thumb: nil, Width: 4, Height: 4, Frames: 38, Duration: 3040 * time.Millisecond}, nil
	}
	first := r.session(t, 1, 2, 0)
	r.ev.wait(t, first.SessionID, AnimationMaking)
	started := time.Now()
	r.finish(t)
	second := r.session(t, 1, 2, 1)
	if time.Since(started) > 20*time.Second {
		t.Fatalf("the next session took %v", time.Since(started))
	}
	if st, _ := r.AnimationStatus(second.SessionID); st.State != AnimationMaking {
		t.Fatalf("the second session's GIF should be queued: %+v", st)
	}
	once.Do(func() { close(release) })
	// a late event for the first session names the first session and leaves the second one alone
	a := r.ev.wait(t, first.SessionID, AnimationReady)
	b := r.ev.wait(t, second.SessionID, AnimationReady)
	if a.SessionID == b.SessionID || a.MediaID == b.MediaID || a.MediaID == "" {
		t.Fatalf("%+v %+v", a, b)
	}
	// still saved to the library although the guest of the first session had long left
	if len(r.animations(t, first.SessionID)) != 1 || len(r.animations(t, second.SessionID)) != 1 {
		t.Fatal("a GIF was not saved")
	}
}

func TestMakingANewDesignAfterwardsDoesNotMakeASecondGIF(t *testing.T) {
	r := newBoomerangApp(t, true)
	var n int
	var mu sync.Mutex
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		mu.Lock()
		n++
		mu.Unlock()
		return animation.Result{GIF: []byte("GIF89a....."), Width: 4, Height: 4, Frames: 38, Duration: 3040 * time.Millisecond}, nil
	}
	sn := r.session(t, 2, 3, 0, 1)
	r.ev.wait(t, sn.SessionID, AnimationReady)
	if _, err := r.ComposeSession(sn.SessionID, frameFor(2), "", "", false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if n != 1 || len(r.animations(t, sn.SessionID)) != 1 {
		t.Fatalf("%d encodes, %d GIFs", n, len(r.animations(t, sn.SessionID)))
	}
	// the store itself refuses a second one, whoever asks
	if _, err := r.store.AddAnimation(sn.SessionID, sessions.AnimationInput{GIF: []byte("GIF89a")}); !errors.Is(err, sessions.ErrAnimationExists) {
		t.Fatalf("%v", err)
	}
}

func TestShuttingDownWhileAGIFIsBeingMadeStopsItAtOnce(t *testing.T) {
	r := newBoomerangApp(t, true)
	entered := make(chan struct{})
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		close(entered)
		<-ctx.Done()
		return animation.Result{}, ctx.Err()
	}
	r.session(t, 1, 2, 0)
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the encoder never started")
	}
	started := time.Now()
	if err := r.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatalf("shutdown took %v", time.Since(started))
	}
	if r.animationMemory() != 0 {
		t.Fatal("frames held after shutdown")
	}
}

// ---- Booth Mode ----

func boothGet(t *testing.T, s *Service, path string) int {
	t.Helper()
	b := s.Bootstrap()
	q := url.Values{}
	q.Set("t", b.MediaToken)
	res, err := http.Get(b.MediaBase + path + "?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func TestAGuestSeesTheGIFOfTheSessionOnScreenOnlyAndOnlyAsPreviewAndThumb(t *testing.T) {
	r := newBoomerangApp(t, true)
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		return animation.Result{GIF: []byte("GIF89a....."), Thumb: []byte("\xff\xd8\xff\xd9"), Width: 4, Height: 4, Frames: 38, Duration: 3040 * time.Millisecond}, nil
	}
	if _, err := r.PatchSettings(map[string]any{"shots": 2}); err != nil {
		t.Fatal(err)
	}
	r.EnterBooth()
	guest := func() capture.Snapshot { // what a guest can do: start, choose, continue
		if err := r.StartShooting(frameFor(1), "", ""); err != nil {
			t.Fatal(err)
		}
		waitShoot(t, r.Service, capture.Review)
		if err := r.AcceptSelectedPhotos([]int{0}); err != nil {
			t.Fatal(err)
		}
		return waitShoot(t, r.Service, capture.Completed)
	}
	first := guest()
	g1 := r.ev.wait(t, first.SessionID, AnimationReady).MediaID
	// the session on screen: its GIF as preview and thumb, never as the original or the edited file
	if code := boothGet(t, r.Service, "/media/"+g1+"/preview"); code != 200 {
		t.Fatalf("preview: %d", code)
	}
	if code := boothGet(t, r.Service, "/media/"+g1+"/thumb"); code != 200 {
		t.Fatalf("thumb: %d", code)
	}
	for _, kind := range []string{"original", "edited", "basepreview"} {
		if code := boothGet(t, r.Service, "/media/"+g1+"/"+kind); code != 403 {
			t.Fatalf("%s: %d", kind, code)
		}
	}
	if st, err := r.AnimationStatus(first.SessionID); err != nil || st.State != AnimationReady || st.MediaID != g1 {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := r.AnimationStatus(""); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("no session: %v", err)
	}
	if _, err := r.AnimationSupport(); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("Studio's question must be refused in Booth Mode: %v", err)
	}
	// the guest leaves; the next one starts a session of their own
	if err := r.RecoverShooting(); err != nil {
		t.Fatal(err)
	}
	if err := r.StartPreview(); err != nil {
		t.Fatal(err)
	}
	second := guest()
	r.ev.wait(t, second.SessionID, AnimationReady)
	if code := boothGet(t, r.Service, "/media/"+g1+"/preview"); code != 403 {
		t.Fatalf("a guest fetched the GIF of an earlier guest: %d", code)
	}
	if code := boothGet(t, r.Service, "/media/"+g1+"/thumb"); code != 403 {
		t.Fatalf("thumb of an earlier guest's GIF: %d", code)
	}
	if _, err := r.AnimationStatus(first.SessionID); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("the status of another session was answered: %v", err)
	}
	if _, err := r.GetMedia(g1); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("the record of another session's GIF was answered: %v", err)
	}
}

// ---- 30 sessions ----

func TestThirtySimulatedSessionsReturnMemoryAndGoroutinesToTheStart(t *testing.T) {
	if testing.Short() {
		t.Skip("about a minute")
	}
	r := newBoomerangApp(t, true)
	r.anim.locate = stubFFmpeg
	r.anim.encode = func(ctx context.Context, clip *animation.Clip, o animation.EncodeOptions) (animation.Result, error) {
		return animation.Result{GIF: []byte("GIF89a....."), Thumb: []byte("\xff\xd8\xff\xd9"), Width: 4, Height: 4, Frames: 38, Duration: 3040 * time.Millisecond}, nil
	}
	settle := func() (goroutines int, heapMB uint64) {
		for i := 0; i < 3; i++ {
			runtime.GC()
			time.Sleep(50 * time.Millisecond)
		}
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return runtime.NumGoroutine(), ms.HeapAlloc >> 20
	}
	// the first session warms every cache; the level is measured after it
	first := r.session(t, 1, 1, 0)
	r.ev.wait(t, first.SessionID, AnimationReady)
	r.finish(t)
	g0, h0 := settle()
	var peak int64
	for i := 0; i < 30; i++ {
		sn := r.session(t, 1, 1, 0)
		r.ev.wait(t, sn.SessionID, AnimationReady)
		if held := r.animationMemory(); held > peak {
			peak = held
		}
		r.finish(t)
		if held := r.animationMemory(); held != 0 {
			t.Fatalf("session %d: %d bytes still held", i, held)
		}
	}
	g1, h1 := settle()
	if g1 > g0+3 {
		t.Errorf("goroutines: %d at the start, %d after 30 sessions", g0, g1)
	}
	if h1 > h0+16 {
		t.Errorf("heap: %d MB at the start, %d MB after 30 sessions", h0, h1)
	}
	t.Logf("30 sessions: goroutines %d -> %d, heap %d -> %d MB, recorder peak %d KB", g0, g1, h0, h1, peak>>10)
}
