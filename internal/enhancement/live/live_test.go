package live

import (
	"context"
	"errors"
	"image"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

// fakeSource is a camera stream under test control.
type fakeSource struct {
	mu      sync.Mutex
	gen     uint64
	changed chan struct{}
	wake    chan struct{}
	latest  Frame
	base    time.Time
}

func newFakeSource() *fakeSource {
	return &fakeSource{gen: 1, changed: make(chan struct{}), wake: make(chan struct{}), base: time.Now()}
}

func (f *fakeSource) Generation() (uint64, <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gen, f.changed
}

func (f *fakeSource) Wait(ctx context.Context, after uint64) (Frame, error) {
	for {
		f.mu.Lock()
		fr, wake := f.latest, f.wake
		f.mu.Unlock()
		if fr.Seq > after && fr.JPEG != nil {
			return fr, nil
		}
		select {
		case <-ctx.Done():
			return Frame{}, ctx.Err()
		case <-wake:
		}
	}
}

// push publishes a frame; frames are 100 ms apart on the camera's clock, so the
// pacer lets every one through.
func (f *fakeSource) push(b ...byte) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	seq := f.latest.Seq + 1
	f.latest = Frame{Seq: seq, At: f.base.Add(time.Duration(seq) * 100 * time.Millisecond), JPEG: b}
	close(f.wake)
	f.wake = make(chan struct{})
	return seq
}

// restart is a new camera stream: sequence numbers start again.
func (f *fakeSource) restart() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gen++
	f.latest = Frame{}
	close(f.changed)
	f.changed = make(chan struct{})
}

// fakeRender "processes" a frame by prefixing P, once its gate opens.
type fakeRender struct {
	mu    sync.Mutex
	gates map[byte]chan struct{}
	seen  []byte
	fail  bool
}

func (r *fakeRender) hold(id byte) (release func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gates == nil {
		r.gates = map[byte]chan struct{}{}
	}
	ch := make(chan struct{})
	r.gates[id] = ch
	return func() { close(ch) }
}

func (r *fakeRender) render(src []byte, _ *cube, _ int, _ func(image.Image)) ([]byte, timings, error) {
	r.mu.Lock()
	r.seen = append(r.seen, src[0])
	gate, fail := r.gates[src[0]], r.fail
	r.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if fail {
		return nil, timings{}, errors.New("boom")
	}
	return append([]byte{'P'}, src...), timings{}, nil
}

func (r *fakeRender) processed() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]byte(nil), r.seen...)
}

func warm(intensity float64) Recipe {
	return Recipe{Enabled: true, Name: "warm", Config: enhancement.Config{Intensity: intensity, Adjustments: enhancement.Adjustments{Temperature: 0.4}}}
}

func testEngine(t *testing.T, workers int) (*Engine, *fakeSource, *fakeRender) {
	t.Helper()
	src, r := newFakeSource(), &fakeRender{}
	e := New(src, Options{Workers: workers, render: r.render})
	t.Cleanup(e.Close)
	return e, src, r
}

func watch(t *testing.T, e *Engine) *Subscription {
	t.Helper()
	s, err := e.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func next(t *testing.T, s *Subscription) Output {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	o, err := s.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func nothingMore(t *testing.T, s *Subscription) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if o, err := s.Next(ctx); err == nil {
		t.Fatalf("unexpected frame %q (source %d, revision %d)", o.JPEG, o.Source, o.Revision)
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 5000; i++ {
		if f() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

// received waits until the engine has taken in n camera frames.
func received(t *testing.T, e *Engine, n uint64) {
	t.Helper()
	eventually(t, "frame received", func() bool { return e.Status().Received >= n })
}

func TestOnlyTheNewestWaitingFrameIsProcessed(t *testing.T) {
	e, src, r := testEngine(t, 1)
	e.SetRecipe(warm(1))
	release := r.hold(1)
	s := watch(t, e)
	src.push(1)
	eventually(t, "first frame taken", func() bool { return len(r.processed()) == 1 })
	for i := byte(2); i <= 20; i++ {
		src.push(i)
		received(t, e, uint64(i))
		e.mu.Lock()
		waiting := e.box.pending
		e.mu.Unlock()
		if waiting == nil || waiting.frame.JPEG[0] != i {
			t.Fatalf("frame %d is not the one waiting: %+v", i, waiting)
		}
	}
	release()
	eventually(t, "newest processed", func() bool { return len(r.processed()) == 2 })
	if got := r.processed(); got[1] != 20 {
		t.Fatalf("processed %v, want 1 then 20", got)
	}
	eventually(t, "published", func() bool { return e.Status().Processed == 2 })
	if o := next(t, s); o.Source != 20 {
		t.Fatalf("shown source %d", o.Source)
	}
	if d := e.Status().Dropped; d != 18 {
		t.Fatalf("dropped %d, want 18", d)
	}
}

func TestAResultThatArrivesLateIsNotShown(t *testing.T) {
	e, src, r := testEngine(t, 2)
	e.SetRecipe(warm(1))
	release := r.hold(1)
	s := watch(t, e)
	src.push(1)
	eventually(t, "first taken", func() bool { return len(r.processed()) == 1 })
	src.push(2)
	if o := next(t, s); o.Source != 2 {
		t.Fatalf("shown %d", o.Source)
	}
	release()
	eventually(t, "slow worker done", func() bool { return e.Status().Busy == 0 })
	nothingMore(t, s)
}

func TestAChangeOfLookDiscardsWorkInProgress(t *testing.T) {
	e, src, r := testEngine(t, 1)
	e.SetRecipe(warm(1))
	release := r.hold(1)
	s := watch(t, e)
	src.push(1)
	eventually(t, "taken", func() bool { return len(r.processed()) == 1 })
	before := e.Status().Revision
	e.SetRecipe(warm(0.5))
	release()
	eventually(t, "done", func() bool { return e.Status().Busy == 0 })
	nothingMore(t, s)
	src.push(2)
	if o := next(t, s); o.Source != 2 || o.Revision != before+1 {
		t.Fatalf("%+v", o)
	}
	// the same look again is not a new revision
	e.SetRecipe(warm(0.5))
	if e.Status().Revision != before+1 {
		t.Fatal("unchanged recipe made a new revision")
	}
}

func TestFramesOfAReplacedCameraAreNeverShown(t *testing.T) {
	e, src, r := testEngine(t, 2)
	e.SetRecipe(warm(1))
	s := watch(t, e)
	src.push(1)
	first := next(t, s)
	release := r.hold(2)
	src.push(2)
	eventually(t, "taken", func() bool { return len(r.processed()) == 2 })

	src.restart() // unplugged and back
	late := watch(t, e)
	nothingMore(t, late) // not even the last good frame of the old stream
	release()
	eventually(t, "done", func() bool { return e.Status().Busy == 0 })
	nothingMore(t, s)

	src.push(9) // sequence 1 of the new stream
	o := next(t, s)
	if o.Generation != first.Generation+1 || o.Source != 1 || o.JPEG[1] != 9 {
		t.Fatalf("%+v %q", o, o.JPEG)
	}
}

func TestOriginalAndZeroIntensityPassTheCameraBytesThrough(t *testing.T) {
	for name, recipe := range map[string]Recipe{
		"switched off":   {Enabled: false, Config: warm(1).Config},
		"zero intensity": warm(0),
		"original":       {Enabled: true, Config: enhancement.Config{Intensity: 1}},
		"beauty only":    {Enabled: true, Config: enhancement.Config{Beauty: enhancement.BeautyConfig{Enabled: true, Smoothing: .4}}},
	} {
		t.Run(name, func(t *testing.T) {
			e, src, r := testEngine(t, 2)
			e.SetRecipe(recipe)
			s := watch(t, e)
			frame := []byte{7, 7, 7}
			src.push(frame...)
			o := next(t, s)
			if !o.Raw || &o.JPEG[0] != &src.latest.JPEG[0] || len(r.processed()) != 0 {
				t.Fatalf("not a bypass: %+v, rendered %v", o, r.processed())
			}
			if st := e.Status(); st.Processing || st.Fallback != "" {
				t.Fatalf("%+v", st)
			}
		})
	}
}

func TestViewersShareOneProcessorAndASlowOneHoldsNobodyUp(t *testing.T) {
	e, src, r := testEngine(t, 2)
	e.SetRecipe(warm(1))
	fast := []*Subscription{watch(t, e), watch(t, e), watch(t, e)}
	slow := watch(t, e) // never reads
	for i := byte(1); i <= 10; i++ {
		src.push(i)
		for _, s := range fast {
			if o := next(t, s); o.Source != uint64(i) {
				t.Fatalf("source %d want %d", o.Source, i)
			}
		}
	}
	if got := r.processed(); len(got) != 10 {
		t.Fatalf("%d renders for 10 frames and 4 viewers", len(got))
	}
	if o := next(t, slow); o.Source != 10 {
		t.Fatalf("a late reader gets the newest frame, not %d", o.Source)
	}
}

func TestRepeatedFailureShowsTheCameraAndRecovers(t *testing.T) {
	e, src, r := testEngine(t, 1)
	e.SetRecipe(warm(1))
	r.fail = true
	s := watch(t, e)
	good := encode(t, scene(64, 48))
	for i := 1; i <= 3; i++ {
		src.push(good...)
		eventually(t, "failure", func() bool { return e.Status().Errors == uint64(i) })
	}
	if o := next(t, s); !o.Raw || o.Source != 3 {
		t.Fatalf("expected the camera frame: %+v", o)
	}
	if st := e.Status(); st.Fallback != "error" || st.Fallbacks != 1 || st.Processing {
		t.Fatalf("%+v", st)
	}
	r.mu.Lock()
	r.fail = false
	r.mu.Unlock()
	src.push(good...)
	if o := next(t, s); o.Raw {
		t.Fatalf("did not recover: %+v", o)
	}
	if st := e.Status(); st.Fallback != "" || !st.Processing {
		t.Fatalf("%+v", st)
	}
}

// A frame that is not a picture is not passed on, even as a fallback.
func TestCorruptFramesAreSkipped(t *testing.T) {
	src := newFakeSource()
	e := New(src, Options{Workers: 1})
	defer e.Close()
	e.SetRecipe(warm(1))
	s := watch(t, e)
	for i := 1; i <= 5; i++ {
		src.push(0xff, 0xd8, 0x00, 0x01)
		eventually(t, "failure", func() bool { return e.Status().Errors == uint64(i) })
	}
	nothingMore(t, s)
	src.push(encode(t, scene(64, 48))...)
	if o := next(t, s); o.Raw {
		t.Fatalf("%+v", o)
	}
}

func TestAPanicWhileProcessingIsContained(t *testing.T) {
	src := newFakeSource()
	e := New(src, Options{Workers: 1, render: func([]byte, *cube, int, func(image.Image)) ([]byte, timings, error) { panic("decoder bug") }})
	defer e.Close()
	e.SetRecipe(warm(1))
	watch(t, e)
	src.push(1)
	eventually(t, "counted", func() bool { return e.Status().Errors == 1 })
}

func TestYieldingSlowsProcessing(t *testing.T) {
	e, src, r := testEngine(t, 2)
	e.SetRecipe(warm(1))
	watch(t, e)
	resume := e.Yield()
	if !e.Status().Yielding {
		t.Fatal("not yielding")
	}
	// one second of a 30 fps camera
	for i := 1; i <= 30; i++ {
		src.mu.Lock()
		src.latest = Frame{Seq: uint64(i), At: src.base.Add(time.Duration(i) * time.Second / 30), JPEG: []byte{byte(i)}}
		close(src.wake)
		src.wake = make(chan struct{})
		src.mu.Unlock()
		received(t, e, uint64(i))
		eventually(t, "idle", func() bool { st := e.Status(); return st.Busy == 0 })
		time.Sleep(time.Millisecond)
	}
	if n := len(r.processed()); n < 7 || n > 10 {
		t.Fatalf("%d frames processed in a second while yielding, want about 8", n)
	}
	resume()
	resume() // harmless twice
	if e.Status().Yielding {
		t.Fatal("still yielding")
	}
}

func TestNothingRunsWithoutViewersAndNothingIsLeftBehind(t *testing.T) {
	base := runtime.NumGoroutine()
	src := newFakeSource()
	r := &fakeRender{}
	e := New(src, Options{Workers: 2, render: r.render})
	e.SetRecipe(warm(1))
	src.push(1)
	if st := e.Status(); st.Running || st.Received != 0 {
		t.Fatalf("ran without a viewer: %+v", st)
	}
	for i := 0; i < 200; i++ {
		s, err := e.Subscribe()
		if err != nil {
			t.Fatal(err)
		}
		src.push(byte(i))
		if i%3 == 0 {
			src.restart()
		}
		if i%5 == 0 {
			e.SetRecipe(warm(float64(1+i%4) / 4))
		}
		s.Close()
		s.Close()
	}
	eventually(t, "goroutines ended", func() bool { return runtime.NumGoroutine() <= base })
	if st := e.Status(); st.Running || st.Subscribers != 0 {
		t.Fatalf("%+v", st)
	}
	e.Close()
}

func TestCloseReleasesWaitingViewers(t *testing.T) {
	e, _, _ := testEngine(t, 2)
	s := watch(t, e)
	other := watch(t, e)
	errs := make(chan error, 2)
	go func() { _, err := s.Next(context.Background()); errs <- err }()
	go func() { _, err := other.Next(context.Background()); errs <- err }()
	time.Sleep(10 * time.Millisecond)
	other.Close()
	e.Close()
	for i := 0; i < 2; i++ {
		select {
		case err := <-errs:
			if !errors.Is(err, ErrClosed) {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a viewer is stuck")
		}
	}
	if _, err := e.Subscribe(); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestPacerHoldsTheTargetRate(t *testing.T) {
	for _, c := range []struct{ source, limit, want float64 }{{30, 24, 24}, {60, 24, 24}, {15, 24, 15}, {30, 15, 15}, {30, 30, 30}, {30, 8, 8}} {
		var p pacer
		base, n := time.Unix(100, 0), 0
		for i := 0; i < int(c.source)*10; i++ {
			// the camera's timing wobbles by a couple of milliseconds
			jitter := time.Duration(i%5-2) * time.Millisecond
			if p.admit(base.Add(time.Duration(float64(i)/c.source*float64(time.Second))+jitter), c.limit) {
				n++
			}
		}
		if got := float64(n) / 10; got < c.want*0.93 || got > c.want*1.05 {
			t.Errorf("%g fps source, %g limit: %g fps admitted, want %g", c.source, c.limit, got, c.want)
		}
	}
}

func TestControllerStepsDownQuicklyAndUpSlowly(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newController(Balanced, true, now)
	slow := observation{samples: 40, p95: 160 * time.Millisecond, in: 30, out: 12}
	fine := observation{samples: 40, p95: 20 * time.Millisecond, in: 30, out: 24}
	step := func(o observation, after time.Duration) bool { now = now.Add(after); return c.decide(o, now) }

	if step(slow, time.Second) {
		t.Fatal("changed before the minimum dwell")
	}
	if !step(slow, 2*time.Second) || ladder[c.level].Name != Performance {
		t.Fatalf("level %v", ladder[c.level])
	}
	if !step(slow, 3*time.Second) || ladder[c.level].Name != "reduced" {
		t.Fatalf("level %v", ladder[c.level])
	}
	if step(fine, 5*time.Second) {
		t.Fatal("climbed too soon")
	}
	if !step(fine, 6*time.Second) || ladder[c.level].Name != Performance {
		t.Fatalf("level %v", ladder[c.level])
	}
	// that step has to be undone: wait twice as long next time
	if !step(slow, 3*time.Second) || c.upDwell != 2*minDwellUp {
		t.Fatalf("level %v dwell %v", ladder[c.level], c.upDwell)
	}
	if step(fine, minDwellUp+time.Second) {
		t.Fatal("did not back off")
	}
	if !step(fine, minDwellUp) {
		t.Fatal("never climbed again")
	}
	for i := 0; i < 10; i++ {
		step(fine, 5*time.Minute)
	}
	if c.level != c.ceiling {
		t.Fatalf("level %v is not the configured one", ladder[c.level])
	}
	// in between the two thresholds nothing moves
	if step(observation{samples: 40, p95: 70 * time.Millisecond, in: 30, out: 24}, time.Hour) {
		t.Fatal("oscillates")
	}
}

func TestControllerIsNotFooledByASlowCamera(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newController(Quality, true, now)
	for _, fps := range []float64{5, 10, 15, 24} {
		now = now.Add(time.Minute)
		if c.decide(observation{samples: 40, p95: 30 * time.Millisecond, in: fps, out: min(fps, 24)}, now) {
			t.Fatalf("%g fps camera made it change level", fps)
		}
	}
}

func TestControllerGivesUpOnlyWhenHopeless(t *testing.T) {
	for _, adaptive := range []bool{true, false} {
		now := time.Unix(1000, 0)
		c := newController(Performance, adaptive, now)
		o := observation{samples: 30, p95: 400 * time.Millisecond, in: 30, out: 3}
		for i := 0; i < 3 && c.rawUntil.IsZero(); i++ {
			now = now.Add(3 * time.Second)
			c.decide(o, now)
		}
		if c.rawUntil.IsZero() {
			t.Fatalf("adaptive=%v: never fell back", adaptive)
		}
		if !adaptive && c.level != c.ceiling {
			t.Fatal("changed level although adapting is off")
		}
		if c.decide(o, now.Add(time.Second)) {
			t.Fatal("decided during the cooldown")
		}
	}
}

func TestOverloadShowsTheCameraThenTriesAgain(t *testing.T) {
	now := time.Unix(1000, 0)
	src := newFakeSource()
	e := New(src, Options{Workers: 1, now: func() time.Time { return now }})
	defer e.Close()
	e.SetQuality(Performance, false)
	e.SetRecipe(warm(1))
	for i := 0; i < 90; i++ { // a 30 fps camera against three very slow results
		e.in.add(now.Add(time.Duration(i) * time.Second / 30))
	}
	now = now.Add(3 * time.Second)
	for i := 0; i < 3; i++ {
		e.recent.add(frameSample{total: time.Second})
	}
	e.adapt()
	st := e.Status()
	if st.Fallback != "overload" || st.Fallbacks != 1 || st.Processing {
		t.Fatalf("%+v", st)
	}
	now = now.Add(rawCooldown + time.Second)
	e.adapt()
	if st := e.Status(); st.Fallback != "" {
		t.Fatalf("never tried again: %+v", st)
	}
}
