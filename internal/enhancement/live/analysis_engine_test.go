package live

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"math"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// colourModel "detects" the warm discs of the synthetic scenes in whatever image
// it is given, so its answers describe that image and not the present one.
type colourModel struct {
	mu            sync.Mutex
	delay         time.Duration
	err           error
	panics        bool
	faces, skins  int
	running, most int
	closed        int
	cancelled     int
}

func (m *colourModel) enter(ctx context.Context) (func(), error) {
	m.mu.Lock()
	m.running++
	m.most = max(m.most, m.running)
	delay, err, panics := m.delay, m.err, m.panics
	m.mu.Unlock()
	leave := func() {
		m.mu.Lock()
		m.running--
		m.mu.Unlock()
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			m.mu.Lock()
			m.cancelled++
			m.mu.Unlock()
			leave()
			return nil, ctx.Err()
		}
	}
	if panics {
		leave()
		panic("malformed model output")
	}
	if err != nil {
		leave()
		return nil, err
	}
	return leave, nil
}

func (m *colourModel) Faces(ctx context.Context, img *image.NRGBA, region image.Rectangle) ([]vision.Face, error) {
	leave, err := m.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	m.mu.Lock()
	m.faces++
	m.mu.Unlock()
	region = region.Intersect(img.Rect)
	warm := func(p image.Point) bool {
		c := img.NRGBAAt(p.X, p.Y)
		return int(c.R) > int(c.B)+40
	}
	seen := map[image.Point]bool{}
	var out []vision.Face
	for y := region.Min.Y; y < region.Max.Y; y += 2 {
		for x := region.Min.X; x < region.Max.X; x += 2 {
			start := image.Pt(x, y)
			if seen[start] || !warm(start) {
				continue
			}
			r, todo, n := image.Rectangle{start, start}, []image.Point{start}, 0
			seen[start] = true
			for len(todo) > 0 {
				p := todo[len(todo)-1]
				todo = todo[:len(todo)-1]
				n++
				r.Min.X, r.Min.Y = min(r.Min.X, p.X), min(r.Min.Y, p.Y)
				r.Max.X, r.Max.Y = max(r.Max.X, p.X+2), max(r.Max.Y, p.Y+2)
				for _, d := range []image.Point{{2, 0}, {-2, 0}, {0, 2}, {0, -2}} {
					q := p.Add(d)
					if q.In(region) && !seen[q] && warm(q) {
						seen[q] = true
						todo = append(todo, q)
					}
				}
			}
			cut := r.Min.X <= region.Min.X+1 && region.Min.X > img.Rect.Min.X || r.Max.X >= region.Max.X-1 && region.Max.X < img.Rect.Max.X ||
				r.Min.Y <= region.Min.Y+1 && region.Min.Y > img.Rect.Min.Y || r.Max.Y >= region.Max.Y-1 && region.Max.Y < img.Rect.Max.Y
			if n < 20 || cut {
				continue
			}
			f := vision.Face{Bounds: r, Confidence: 0.9}
			for _, p := range [][2]float32{{.3, .4}, {.7, .4}, {.5, .55}, {.5, .72}, {.05, .5}, {.95, .5}} {
				f.Landmarks = append(f.Landmarks, vision.Landmark{X: float32(r.Min.X) + p[0]*float32(r.Dx()), Y: float32(r.Min.Y) + p[1]*float32(r.Dy())})
			}
			out = append(out, f)
		}
	}
	return out, nil
}

func (m *colourModel) Skin(ctx context.Context, img *image.NRGBA, f vision.Face) (vision.SkinRegion, error) {
	leave, err := m.enter(ctx)
	if err != nil {
		return vision.SkinRegion{}, err
	}
	defer leave()
	m.mu.Lock()
	m.skins++
	m.mu.Unlock()
	a := image.NewGray(f.Bounds.Intersect(img.Rect))
	for i := range a.Pix {
		a.Pix[i] = 255
	}
	return vision.SkinRegion{Alpha: a, Support: 1}, nil
}

func (m *colourModel) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed++
	return nil
}

func (m *colourModel) count() (faces, skins, most, closed, cancelled int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.faces, m.skins, m.most, m.closed, m.cancelled
}

func (f *fakeSource) pushNow(jpg []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.latest = Frame{Seq: f.latest.Seq + 1, At: time.Now(), JPEG: jpg}
	close(f.wake)
	f.wake = make(chan struct{})
}

// movingDisc is a camera showing a face that sways from side to side.
type movingDisc struct {
	src    *fakeSource
	frames [][]byte
	at     []disc
}

func newMovingDisc(t *testing.T, src *fakeSource) *movingDisc {
	t.Helper()
	c := &movingDisc{src: src}
	for i := 0; i < 60; i++ {
		d := disc{x: 320 + 70*math.Sin(2*math.Pi*float64(i)/60), y: 180, r: 60}
		var b bytes.Buffer
		if err := jpeg.Encode(&b, yuv420(synth(640, 360, Point{}, d)), &jpeg.Options{Quality: 90}); err != nil {
			t.Fatal(err)
		}
		c.frames, c.at = append(c.frames, b.Bytes()), append(c.at, d)
	}
	return c
}

// run delivers frames at 30 a second until stopped.
func (c *movingDisc) run(t *testing.T) (stop func()) {
	t.Helper()
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(33 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			c.src.pushNow(c.frames[i%len(c.frames)])
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	}()
	var once sync.Once
	stop = func() { once.Do(func() { close(done); wg.Wait() }) }
	t.Cleanup(stop)
	return stop
}

// truth is where the face is in the frame an output was made from. Sequence
// numbers start at 1 with the first frame of the loop.
func (c *movingDisc) truth(seq uint64) disc { return c.at[int(seq-1)%len(c.at)] }

func yuv420(img *image.NRGBA) *image.YCbCr {
	full := yuv(img)
	out := image.NewYCbCr(img.Rect, image.YCbCrSubsampleRatio420)
	copy(out.Y, full.Y)
	for y := 0; y < img.Rect.Dy()/2; y++ {
		for x := 0; x < img.Rect.Dx()/2; x++ {
			out.Cb[y*out.CStride+x] = full.Cb[2*y*full.CStride+2*x]
			out.Cr[y*out.CStride+x] = full.Cr[2*y*full.CStride+2*x]
		}
	}
	return out
}

func faceEngine(t *testing.T, m *colourModel) (*Engine, *fakeSource, *int) {
	t.Helper()
	src := newFakeSource()
	opened := new(int)
	e := New(src, Options{keepFaces: true, Faces: func() (FaceModel, error) { *opened++; return m, nil }})
	t.Cleanup(e.Close)
	return e, src, opened
}

func watchFaces(t *testing.T, e *Engine) *Subscription {
	t.Helper()
	s, err := e.SubscribeFaces()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// until reads outputs until one satisfies ok.
func until(t *testing.T, s *Subscription, what string, ok func(Output) bool) Output {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if o := next(t, s); ok(o) {
			return o
		}
	}
	t.Fatalf("never: %s", what)
	return Output{}
}

func masked(o Output) bool { return o.Faces.Skinned() > 0 }

func TestFacesDescribeTheFrameThatIsShown(t *testing.T) {
	for name, recipe := range map[string]Recipe{"camera as it is": {}, "with a colour look": warm(1)} {
		t.Run(name, func(t *testing.T) {
			m := &colourModel{delay: 30 * time.Millisecond}
			e, src, _ := faceEngine(t, m)
			e.SetRecipe(recipe)
			cam := newMovingDisc(t, src)
			s := watchFaces(t, e)
			cam.run(t)
			until(t, s, "a masked face", masked)
			var worst, sum float64
			n, with := 0, 0
			for i := 0; i < 60; i++ {
				o := next(t, s)
				f := o.Faces
				if f == nil || f.Frame != o.Source || f.Generation != o.Generation {
					t.Fatalf("output %d carries %+v", o.Source, f)
				}
				if recipe.Enabled == o.Raw {
					t.Fatalf("raw = %v with recipe enabled = %v", o.Raw, recipe.Enabled)
				}
				if !recipe.Enabled && !bytes.Equal(o.JPEG, cam.frames[int(o.Source-1)%len(cam.frames)]) {
					t.Fatal("watching faces changed the camera's frame")
				}
				d := cam.truth(o.Source)
				for _, face := range f.List {
					c := face.Box.Center()
					off := math.Hypot(c.X*640-d.x, c.Y*360-d.y)
					if face.Skin != nil {
						mc := face.Skin.Place.Center()
						off = math.Hypot(mc.X*640-d.x, mc.Y*360-d.y)
						worst, sum, n = max(worst, off), sum+off, n+1
					}
				}
				if f.Skinned() > 0 {
					with++
				}
			}
			t.Logf("mask centre error over %d frames: mean %.1f px, worst %.1f px (face 120 px, moving up to 7 px a frame)", n, sum/float64(max(1, n)), worst)
			// how often a mask is current depends on how fast this machine is (it
			// expires rather than lags); where it is must not
			if with < 15 || worst > 18 {
				t.Errorf("mask on %d of 60 frames, worst error %.1f px", with, worst)
			}
		})
	}
}

func TestNoAnalysisUnlessSomeoneAsks(t *testing.T) {
	m := &colourModel{}
	e, src, opened := faceEngine(t, m)
	s := watch(t, e)
	src.push('a')
	if o := next(t, s); o.Faces != nil || string(o.JPEG) != "a" || !o.Raw {
		t.Fatalf("%+v", o)
	}
	if *opened != 0 || e.FaceStatus().State != FacesOff {
		t.Errorf("opened %d, state %s", *opened, e.FaceStatus().State)
	}
	if _, err := New(newFakeSource(), Options{}).SubscribeFaces(); !errors.Is(err, ErrNoFaces) {
		t.Errorf("an engine without models: %v", err)
	}
}

func TestOneModelAndOneRequestAtATime(t *testing.T) {
	m := &colourModel{delay: 60 * time.Millisecond}
	e, src, opened := faceEngine(t, m)
	cam := newMovingDisc(t, src)
	a, b := watchFaces(t, e), watchFaces(t, e)
	cam.run(t)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		for {
			if _, err := b.Next(ctx); err != nil {
				return
			}
		}
	}()
	start := time.Now()
	for time.Since(start) < 1500*time.Millisecond {
		next(t, a)
	}
	faces, _, most, _, _ := m.count()
	if *opened != 1 || most != 1 {
		t.Errorf("models opened %d times, %d calls at once", *opened, most)
	}
	// 1.5 s at 60 ms a call: far fewer requests than the 45 frames that arrived
	if faces > 30 {
		t.Errorf("%d detector calls in 1.5 s: requests are queueing", faces)
	}
	if st := e.FaceStatus(); st.State != FacesRunning || st.Tracked != 1 {
		t.Errorf("%+v", st)
	}
}

func TestSlowModelsNeverHoldUpThePreview(t *testing.T) {
	m := &colourModel{delay: time.Hour}
	e, src, _ := faceEngine(t, m)
	cam := newMovingDisc(t, src)
	s := watchFaces(t, e)
	cam.run(t)
	start, n := time.Now(), 0
	for time.Since(start) < time.Second {
		next(t, s)
		n++
	}
	if n < 18 {
		t.Errorf("%d frames in a second while the models hang", n)
	}
	s.Close()
	eventually(t, "the hanging call is cancelled when the viewer leaves", func() bool { _, _, _, _, c := m.count(); return c > 0 })
}

func TestResultsOfAnotherStreamAreDropped(t *testing.T) {
	m := &colourModel{}
	e, src, _ := faceEngine(t, m)
	cam := newMovingDisc(t, src)
	s := watchFaces(t, e)
	stop := cam.run(t)
	first := until(t, s, "a face", masked)
	stop()
	m.mu.Lock()
	m.delay = time.Hour // nothing new is learned on the next stream
	m.mu.Unlock()
	src.restart()
	cam.run(t)
	o := until(t, s, "a frame of the new stream", func(o Output) bool { return o.Generation != first.Generation })
	for i := 0; i < 10; i++ {
		if o.Faces == nil || len(o.Faces.List) != 0 {
			t.Fatalf("the new stream shows faces of the old one: %+v", o.Faces)
		}
		o = next(t, s)
	}
}

func TestBrokenModelsLeaveThePreviewRunning(t *testing.T) {
	for name, c := range map[string]struct {
		model *colourModel
		open  error
		state string
	}{
		"cannot open": {&colourModel{}, vision.ErrUnavailable, FacesUnavailable},
		"errors":      {&colourModel{err: errors.New("inference failed")}, nil, FacesFailing},
		"panics":      {&colourModel{panics: true}, nil, FacesFailing},
	} {
		t.Run(name, func(t *testing.T) {
			src := newFakeSource()
			e := New(src, Options{Faces: func() (FaceModel, error) {
				if c.open != nil {
					return nil, c.open
				}
				return c.model, nil
			}})
			t.Cleanup(e.Close)
			e.SetRecipe(warm(1))
			cam := newMovingDisc(t, src)
			s := watchFaces(t, e)
			cam.run(t)
			o := until(t, s, c.state, func(o Output) bool { return o.Faces != nil && o.Faces.State == c.state })
			if o.Raw || len(o.Faces.List) != 0 {
				t.Errorf("raw %v, %d faces", o.Raw, len(o.Faces.List))
			}
			if next(t, s).Raw {
				t.Error("the colour preview stopped")
			}
		})
	}
}

func TestOverloadGivesUpTheAnalysisBeforeTheColour(t *testing.T) {
	src, r := newFakeSource(), &fakeRender{}
	e := New(src, Options{Workers: 1, Faces: func() (FaceModel, error) { return &colourModel{}, nil }, render: r.render})
	t.Cleanup(e.Close)
	e.SetRecipe(warm(1))
	watchFaces(t, e)
	for i := 0; i < minSamples; i++ {
		e.mu.Lock()
		e.recent.add(frameSample{total: 2 * budgetP95})
		e.mu.Unlock()
	}
	e.mu.Lock()
	e.changedAt = time.Now().Add(-time.Minute)
	level := e.ctl.level
	e.mu.Unlock()
	e.adapt()
	if st := e.FaceStatus(); st.State != FacesOverloaded {
		t.Errorf("analysis is %s", st.State)
	}
	if st := e.Status(); st.Level != ladder[level] || st.Fallback != "" {
		t.Errorf("the colour preview was reduced first: %+v %s", st.Level, st.Fallback)
	}
}

func TestYieldHoldsBackTheModels(t *testing.T) {
	m := &colourModel{}
	e, src, _ := faceEngine(t, m)
	cam := newMovingDisc(t, src)
	s := watchFaces(t, e)
	cam.run(t)
	until(t, s, "a face", masked)
	resume := e.Yield()
	until(t, s, "paused", func(o Output) bool { return o.Faces.State == FacesPaused })
	time.Sleep(50 * time.Millisecond)
	before, skins, _, _, _ := m.count()
	until(t, s, "the mask to expire", func(o Output) bool { return o.Faces.Skinned() == 0 })
	if after, k, _, _, _ := m.count(); after != before || k != skins {
		t.Errorf("the models ran %d times while yielding", after-before+k-skins)
	}
	resume()
	until(t, s, "analysis resumes", masked)
}

func TestLeavingForgetsEverythingAndCloseClosesTheModel(t *testing.T) {
	base := runtime.NumGoroutine()
	m := &colourModel{}
	src := newFakeSource()
	e := New(src, Options{Faces: func() (FaceModel, error) { return m, nil }})
	cam := newMovingDisc(t, src)
	plain := watch(t, e)
	s := watchFaces(t, e)
	stop := cam.run(t)
	until(t, s, "a face", masked)
	e.DropFaceViewers()
	if _, err := s.Next(context.Background()); !errors.Is(err, ErrClosed) {
		t.Errorf("a dropped viewer reads %v", err)
	}
	if st := e.FaceStatus(); st.State != FacesOff || len(st.Tracks) != 0 || st.Detected != 0 {
		t.Errorf("after leaving: %+v", st)
	}
	for i := 0; i < 5; i++ {
		if o := next(t, plain); o.Faces != nil {
			t.Fatalf("facial data after leaving: %+v", o.Faces)
		}
	}
	// asking again starts from nothing, with the same model
	again := watchFaces(t, e)
	o := until(t, again, "a face again", masked)
	if o.Faces.List[0].Track != 1 {
		t.Errorf("track numbers continued: %d", o.Faces.List[0].Track)
	}
	stop()
	e.Close()
	e.Close()
	if _, _, _, closed, _ := m.count(); closed != 1 {
		t.Errorf("model closed %d times", closed)
	}
	eventually(t, "goroutines end", func() bool { return runtime.NumGoroutine() <= base+1 })
}
