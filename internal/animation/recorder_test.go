package animation

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/camera"
	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
)

// fakeCamera keeps every frame it is given (unlike the real latest-frame buffer), so a test can
// publish faster than the recorder reads and still know exactly what the recorder was offered.
type fakeCamera struct {
	mu       sync.Mutex
	frames   []camera.Frame
	gen      uint64
	since    time.Time
	changed  chan struct{}
	wake     chan struct{}
	noCamera bool
}

func newFakeCamera() *fakeCamera {
	return &fakeCamera{gen: 1, changed: make(chan struct{}), wake: make(chan struct{})}
}

func (c *fakeCamera) Stream() (uint64, <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen, c.changed
}

func (c *fakeCamera) StreamSince() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.since
}

// NewStream is a reconnected camera: a new stream that began at since.
func (c *fakeCamera) NewStream(since time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	c.since = since
	close(c.changed)
	c.changed = make(chan struct{})
	c.frames = nil
	old := c.wake
	c.wake = make(chan struct{})
	close(old)
}

func (c *fakeCamera) Push(at time.Time, size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.frames = append(c.frames, camera.Frame{Seq: uint64(len(c.frames) + 1), At: at, JPEG: make([]byte, size)})
	old := c.wake
	c.wake = make(chan struct{})
	close(old)
}

func (c *fakeCamera) WaitFrame(ctx context.Context, after uint64) (camera.Frame, error) {
	for {
		c.mu.Lock()
		if c.noCamera {
			c.mu.Unlock()
			return camera.Frame{}, errors.New("no camera")
		}
		for _, f := range c.frames {
			if f.Seq > after {
				c.mu.Unlock()
				return f, nil
			}
		}
		wake := c.wake
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return camera.Frame{}, ctx.Err()
		case <-wake:
		}
	}
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) Set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

const frameBytes = 100

type rig struct {
	t   *testing.T
	cam *fakeCamera
	clk *clock
	rec *Recorder
	on  bool
}

func newRig(t *testing.T, cap int64) *rig {
	t.Helper()
	r := &rig{t: t, cam: newFakeCamera(), clk: &clock{now: t0}, on: true}
	r.rec = New(r.cam, Options{Enabled: func() bool { return r.on }, MemoryCap: cap, Now: r.clk.Now})
	t.Cleanup(r.rec.Close)
	return r
}

func snap(state capture.State, session string, slot, remaining int) capture.Snapshot {
	return capture.Snapshot{State: state, SessionID: session, Slot: slot, Remaining: remaining, Shots: 4}
}

// countdown shows the frames of a countdown that ends at end: one every 40 ms over the last `span`.
func (r *rig) countdown(session string, slot int, end time.Time, span time.Duration) {
	r.t.Helper()
	base := r.rec.Held() // clips of earlier slots
	r.rec.Follow(snap(capture.Countdown, session, slot, 3))
	n := 0
	for at := end.Add(-span); !at.After(end); at = at.Add(40 * time.Millisecond) {
		r.cam.Push(at, frameBytes)
		n++
	}
	// the recording keeps a bounded ring: nothing older than the window and one allowed gap
	r.waitHeld(base + int64(min(n, int((Window+MaxGap)/(40*time.Millisecond))+1))*frameBytes)
}

func (r *rig) waitHeld(want int64) {
	r.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for r.rec.Held() != want {
		if time.Now().After(deadline) {
			r.t.Fatalf("the recorder holds %d bytes, want %d", r.rec.Held(), want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// shoot freezes the clip of the slot at the shutter and stores its photograph.
func (r *rig) shoot(session string, slot int, end time.Time, photo string) {
	r.t.Helper()
	r.clk.Set(end)
	r.rec.Follow(snap(capture.Capturing, session, slot, 0))
	r.rec.Stored(sessions.Media{ID: photo, SessionID: session, Kind: "photo", Slot: slot})
}

func TestTheFramesOfEachCountdownBecomeTheClipOfItsPhoto(t *testing.T) {
	r := newRig(t, 0)
	end := t0.Add(5 * time.Second)
	r.countdown("S1", 0, end, 3*time.Second)
	r.shoot("S1", 0, end, "M1")
	r.rec.Follow(snap(capture.Review, "S1", 0, 0))

	clips := r.rec.Take("S1", []string{"M1"})
	if len(clips) != 1 || clips[0].PhotoID != "M1" || clips[0].Slot != 0 {
		t.Fatalf("%+v", clips)
	}
	if n := len(clips[0].Frames); n != MaxFrames {
		t.Fatalf("%d frames", n)
	}
	if last := clips[0].Frames[MaxFrames-1].At; end.Sub(last) > 40*time.Millisecond {
		t.Fatalf("the clip does not end at the shutter: %v", end.Sub(last))
	}
	if r.rec.Held() != 0 {
		t.Fatalf("the clip was handed over but %d bytes are still held", r.rec.Held())
	}
}

func TestNothingIsRecordedAfterTheShutter(t *testing.T) {
	r := newRig(t, 0)
	end := t0.Add(2 * time.Second)
	r.countdown("S1", 0, end, 1800*time.Millisecond)
	r.shoot("S1", 0, end, "M1")
	held := r.rec.Held()
	for i := 1; i <= 10; i++ {
		r.cam.Push(end.Add(time.Duration(i)*40*time.Millisecond), frameBytes)
	}
	time.Sleep(60 * time.Millisecond)
	if r.rec.Held() != held {
		t.Fatalf("the clip grew after the shutter: %d -> %d", held, r.rec.Held())
	}
}

func TestACountdownOfZeroSecondsRecordsNothing(t *testing.T) {
	r := newRig(t, 0)
	before := runtime.NumGoroutine()
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 0))
	r.rec.Follow(snap(capture.Capturing, "S1", 0, 0))
	r.rec.Stored(sessions.Media{ID: "M1", SessionID: "S1", Kind: "photo", Slot: 0})
	if r.rec.Held() != 0 || len(r.rec.Take("S1", []string{"M1"})) != 0 || runtime.NumGoroutine() > before {
		t.Fatal("a clip of the preview was made without a countdown")
	}
}

func TestAClipWithTooFewFramesIsNotKept(t *testing.T) {
	r := newRig(t, 0)
	end := t0.Add(time.Second)
	r.countdown("S1", 0, end, 400*time.Millisecond) // 400 ms: six steps
	r.shoot("S1", 0, end, "M1")
	if r.rec.Held() != 0 || len(r.rec.Take("S1", []string{"M1"})) != 0 {
		t.Fatal("a clip that is too short was kept")
	}
}

func TestARetakeReplacesTheClipOfItsSlot(t *testing.T) {
	r := newRig(t, 0)
	e1 := t0.Add(3 * time.Second)
	r.countdown("S1", 0, e1, 2*time.Second)
	r.shoot("S1", 0, e1, "M1")
	r.rec.Follow(snap(capture.Review, "S1", 0, 0))
	first := r.rec.Held()

	e2 := t0.Add(9 * time.Second)
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 3))
	for at := e2.Add(-2 * time.Second); !at.After(e2); at = at.Add(40 * time.Millisecond) {
		r.cam.Push(at, frameBytes)
	}
	time.Sleep(50 * time.Millisecond)
	r.shoot("S1", 0, e2, "M2")
	r.rec.Follow(snap(capture.Review, "S1", 0, 0))

	if r.rec.Held() != first {
		t.Fatalf("the old clip was not freed: %d held, one clip is %d", r.rec.Held(), first)
	}
	if got := r.rec.Take("S1", []string{"M1", "M2"}); len(got) != 1 || got[0].PhotoID != "M2" {
		t.Fatalf("%+v", got)
	}
}

func TestAFailedRetakeKeepsTheOldClip(t *testing.T) {
	r := newRig(t, 0)
	e1 := t0.Add(3 * time.Second)
	r.countdown("S1", 0, e1, 2*time.Second)
	r.shoot("S1", 0, e1, "M1")
	r.rec.Follow(snap(capture.Review, "S1", 0, 0))
	first := r.rec.Held()

	// the retake counts down and freezes, but the camera fails: no photograph is stored, the engine goes back to review
	e2 := t0.Add(9 * time.Second)
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 3))
	for at := e2.Add(-2 * time.Second); !at.After(e2); at = at.Add(40 * time.Millisecond) {
		r.cam.Push(at, frameBytes)
	}
	time.Sleep(50 * time.Millisecond)
	r.clk.Set(e2)
	r.rec.Follow(snap(capture.Capturing, "S1", 0, 0))
	r.rec.Follow(snap(capture.Review, "S1", 0, 0))

	if r.rec.Held() != first {
		t.Fatalf("held %d bytes, the old clip alone is %d", r.rec.Held(), first)
	}
	if got := r.rec.Take("S1", []string{"M1"}); len(got) != 1 || got[0].PhotoID != "M1" {
		t.Fatalf("the old clip is gone: %+v", got)
	}
}

func TestTheClipOfTheCameraThatCameBackIsTheOneThatIsKept(t *testing.T) {
	r := newRig(t, 0)
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 3))
	for at := t0; at.Before(t0.Add(900 * time.Millisecond)); at = at.Add(40 * time.Millisecond) {
		r.cam.Push(at, frameBytes)
	}
	time.Sleep(60 * time.Millisecond)
	// the USB cable is pulled: the shot fails with a lost camera, the engine waits, then counts down again
	r.clk.Set(t0.Add(time.Second))
	r.rec.Follow(snap(capture.Capturing, "S1", 0, 0))
	if r.rec.Held() == 0 {
		t.Fatal("the first attempt was frozen as a clip")
	}
	r.cam.NewStream(t0.Add(5 * time.Second))
	end := t0.Add(8 * time.Second)
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 3))
	if r.rec.Held() != 0 {
		t.Fatalf("the clip of the failed attempt was kept: %d bytes", r.rec.Held())
	}
	for at := end.Add(-1500 * time.Millisecond); !at.After(end); at = at.Add(40 * time.Millisecond) {
		r.cam.Push(at, frameBytes)
	}
	time.Sleep(60 * time.Millisecond)
	r.shoot("S1", 0, end, "M1")
	got := r.rec.Take("S1", []string{"M1"})
	if len(got) != 1 {
		t.Fatal("no clip")
	}
	for _, f := range got[0].Frames {
		if f.At.Before(t0.Add(5 * time.Second)) {
			t.Fatalf("a frame of the lost camera is in the clip: %v", f.At.Sub(t0))
		}
	}
}

func TestAFrameLeftOverFromTheEarlierStreamIsDiscarded(t *testing.T) {
	r := newRig(t, 0)
	r.cam.NewStream(t0.Add(time.Second)) // the stream began at 1 s
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 3))
	r.cam.Push(t0.Add(500*time.Millisecond), frameBytes) // published before it: still in the camera's buffer
	r.cam.Push(t0.Add(1200*time.Millisecond), frameBytes)
	r.waitHeld(frameBytes)
}

func TestTheMemoryCapSkipsNewClipsWithoutBlocking(t *testing.T) {
	// room for one clip of ~20 frames, not for two
	r := newRig(t, 25*frameBytes)
	e1 := t0.Add(3 * time.Second)
	r.countdown("S1", 0, e1, 2*time.Second)
	r.shoot("S1", 0, e1, "M1")
	r.rec.Follow(snap(capture.Review, "S1", 0, 0))
	held := r.rec.Held()
	if held == 0 || held > 25*frameBytes {
		t.Fatalf("held %d", held)
	}

	e2 := t0.Add(8 * time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.rec.Follow(snap(capture.Countdown, "S1", 1, 3))
		for at := e2.Add(-2 * time.Second); !at.After(e2); at = at.Add(40 * time.Millisecond) {
			r.cam.Push(at, frameBytes)
		}
		time.Sleep(50 * time.Millisecond)
		r.shoot("S1", 1, e2, "M2")
		r.rec.Follow(snap(capture.Review, "S1", 1, 0))
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the recorder blocked at its memory cap")
	}
	if r.rec.Held() > 25*frameBytes {
		t.Fatalf("held %d bytes, over the cap", r.rec.Held())
	}
	if r.rec.Skipped() == 0 {
		t.Fatal("the skipped clip was not counted")
	}
	got := r.rec.Take("S1", []string{"M1", "M2"})
	if len(got) != 1 || got[0].PhotoID != "M1" {
		t.Fatalf("the first clip must survive the second being skipped: %+v", got)
	}
}

func TestWithTheSettingOffNothingRunsAndNothingIsHeld(t *testing.T) {
	r := newRig(t, 0)
	r.on = false
	before := runtime.NumGoroutine()
	end := t0.Add(3 * time.Second)
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 3))
	r.cam.Push(end, frameBytes)
	r.shoot("S1", 0, end, "M1")
	r.rec.Follow(snap(capture.Review, "S1", 0, 0))
	time.Sleep(30 * time.Millisecond)
	if r.rec.Held() != 0 || r.rec.rec != nil || len(r.rec.Take("S1", []string{"M1"})) != 0 || runtime.NumGoroutine() > before {
		t.Fatal("the recorder ran with the setting off")
	}
}

func TestSwitchingTheSettingOffMidSessionFreesWhatWasHeld(t *testing.T) {
	r := newRig(t, 0)
	end := t0.Add(3 * time.Second)
	r.countdown("S1", 0, end, 2*time.Second)
	r.shoot("S1", 0, end, "M1")
	if r.rec.Held() == 0 {
		t.Fatal("no clip")
	}
	r.on = false
	r.rec.Follow(snap(capture.Review, "S1", 0, 0))
	if r.rec.Held() != 0 {
		t.Fatalf("%d bytes are still held", r.rec.Held())
	}
}

func TestEverywayASessionEndsFreesTheClips(t *testing.T) {
	for _, end := range []capture.State{capture.Cancelled, capture.Error, capture.Idle, capture.Preview} {
		t.Run(string(end), func(t *testing.T) {
			r := newRig(t, 0)
			e := t0.Add(3 * time.Second)
			r.countdown("S1", 0, e, 2*time.Second)
			r.shoot("S1", 0, e, "M1")
			r.countdown("S1", 1, e.Add(5*time.Second), time.Second) // and a second one still being recorded
			r.rec.Follow(snap(end, "S1", 1, 0))
			if r.rec.Held() != 0 || r.rec.rec != nil || len(r.rec.Take("S1", []string{"M1"})) != 0 {
				t.Fatalf("%d bytes held after %s", r.rec.Held(), end)
			}
		})
	}
}

func TestTheNextSessionStartsFromNothing(t *testing.T) {
	r := newRig(t, 0)
	e := t0.Add(3 * time.Second)
	r.countdown("S1", 0, e, 2*time.Second)
	r.shoot("S1", 0, e, "M1")
	r.rec.Follow(snap(capture.Countdown, "S2", 0, 3)) // a new session, though S1 was never ended explicitly
	if got := r.rec.Take("S1", []string{"M1"}); len(got) != 0 {
		t.Fatal("a clip of the previous session survived")
	}
}

func TestTakeGivesTheChosenClipsInTheOrderTheyWereChosenAndFreesTheRest(t *testing.T) {
	r := newRig(t, 0)
	for i, id := range []string{"M1", "M2", "M3"} {
		e := t0.Add(time.Duration(4+i*5) * time.Second)
		r.countdown("S1", i, e, 2*time.Second)
		r.shoot("S1", i, e, id)
	}
	r.rec.Follow(snap(capture.Review, "S1", 2, 0))
	got := r.rec.Take("S1", []string{"M3", "M1"})
	if len(got) != 2 || got[0].PhotoID != "M3" || got[1].PhotoID != "M1" {
		t.Fatalf("%+v", got)
	}
	if r.rec.Held() != 0 {
		t.Fatalf("%d bytes held after the job took its clips", r.rec.Held())
	}
	if again := r.rec.Take("S1", []string{"M2"}); len(again) != 0 {
		t.Fatal("a clip that was not chosen was kept")
	}
}

func TestACameraThatIsGoneDoesNotSpinTheRecorder(t *testing.T) {
	r := newRig(t, 0)
	r.cam.noCamera = true
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 3))
	time.Sleep(120 * time.Millisecond)
	r.rec.Follow(snap(capture.Cancelled, "S1", 0, 0))
}

func TestCloseStopsEveryReader(t *testing.T) {
	before := runtime.NumGoroutine()
	r := newRig(t, 0)
	r.rec.Follow(snap(capture.Countdown, "S1", 0, 3))
	r.rec.Close()
	r.rec.Follow(snap(capture.Countdown, "S2", 0, 3)) // after Close nothing starts
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines before, %d after Close", before, runtime.NumGoroutine())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestThirtySessionsInARowLeaveNothingBehind(t *testing.T) {
	r := newRig(t, 0)
	runtime.GC()
	before := runtime.NumGoroutine()
	for i := 0; i < 30; i++ {
		sid := "S" + string(rune('A'+i%26)) + string(rune('a'+i/26))
		e := t0.Add(time.Duration(i+1) * 10 * time.Second)
		r.countdown(sid, 0, e, 2*time.Second)
		r.shoot(sid, 0, e, "M"+sid)
		r.rec.Follow(snap(capture.Review, sid, 0, 0))
		r.rec.Follow(snap(capture.Saving, sid, 0, 0))
		r.rec.Follow(snap(capture.Completed, sid, 0, 0))
		for _, c := range r.rec.Take(sid, []string{"M" + sid}) {
			c.Release()
		}
		r.rec.Follow(snap(capture.Idle, "", 0, 0))
		if r.rec.Held() != 0 {
			t.Fatalf("session %d: %d bytes held", i, r.rec.Held())
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines before, %d after 30 sessions", before, runtime.NumGoroutine())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
