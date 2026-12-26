package live

import (
	"bytes"
	"errors"
	"image"
	"math"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

func softBeauty(t testing.TB) enhancement.BeautyConfig {
	t.Helper()
	b, ok := enhancement.BeautyProfile("soft")
	if !ok {
		t.Fatal("no soft profile")
	}
	return b
}

// ---- which faces may be retouched

func guardFrame() frameFacts {
	return frameFacts{generation: 3, seq: 40, at: epoch.Add(2 * time.Second), width: 640, height: 360, orient: 1}
}

func okFace(track int, size float64) Face {
	return Face{Track: track, State: TrackTracked, Confidence: 0.9, Box: Box{0.3, 0.3, size, size},
		Skin: &Skin{Alpha: image.NewGray(image.Rect(0, 0, 4, 4)), Place: Box{0.3, 0.3, size, size}, Source: 38,
			CapturedAt: epoch.Add(2*time.Second - 100*time.Millisecond)}}
}

func okFaces(list ...Face) *Faces {
	return &Faces{Generation: 3, Frame: 40, Revision: 7, SourceWidth: 640, SourceHeight: 360, Orientation: 1, State: FacesRunning, List: list}
}

func TestAMaskIsUsedOnlyForTheFrameItDescribes(t *testing.T) {
	g := newSkinGuard(func() uint64 { return 7 })
	if got := g.choose(okFaces(okFace(1, 0.3)), guardFrame(), 2); len(got) != 1 {
		t.Fatalf("a good face was refused: %v", g.reasons)
	}
	cases := []struct {
		name   string
		change func(*Faces, *frameFacts)
		why    string
	}{
		{"another camera stream", func(f *Faces, _ *frameFacts) { f.Generation = 2 }, "generation"},
		{"an analysis that was reset", func(f *Faces, _ *frameFacts) { f.Revision = 6 }, "revision"},
		{"another frame", func(f *Faces, _ *frameFacts) { f.Frame = 39 }, "frame"},
		{"another picture size", func(_ *Faces, fr *frameFacts) { fr.width = 1280 }, "geometry"},
		{"another orientation", func(_ *Faces, fr *frameFacts) { fr.orient = 6 }, "geometry"},
		{"models paused", func(f *Faces, _ *frameFacts) { f.State = FacesPaused }, "analysis_paused"},
		{"a lost face", func(f *Faces, _ *frameFacts) { f.List[0].Hold, f.List[0].Skin = HoldLost, nil }, "hold_lost"},
		{"a tilted head", func(f *Faces, _ *frameFacts) { f.List[0].Hold, f.List[0].Skin = HoldTilt, nil }, "hold_tilted"},
		{"an overlap", func(f *Faces, _ *frameFacts) { f.List[0].Hold, f.List[0].Skin = HoldOverlap, nil }, "hold_overlap"},
		{"no mask", func(f *Faces, _ *frameFacts) { f.List[0].Skin = nil }, "no_skin"},
		{"a tentative track", func(f *Faces, _ *frameFacts) { f.List[0].State = TrackTentative }, "track_tentative"},
		{"doubtful confidence", func(f *Faces, _ *frameFacts) { f.List[0].Confidence = 0.3 }, "confidence"},
		{"a mask older than 500 ms", func(f *Faces, _ *frameFacts) {
			f.List[0].Skin.CapturedAt = epoch.Add(2*time.Second - 501*time.Millisecond)
		}, "age"},
		{"a mask from the future", func(f *Faces, _ *frameFacts) { f.List[0].Skin.Source = 41 }, "age"},
		{"a region outside the picture", func(f *Faces, _ *frameFacts) { f.List[0].Skin.Place = Box{2, 2, 0.2, 0.2} }, "geometry"},
		{"an empty region", func(f *Faces, _ *frameFacts) { f.List[0].Skin.Place.W = 0 }, "geometry"},
	}
	for _, c := range cases {
		g := newSkinGuard(func() uint64 { return 7 })
		f, fr := okFaces(okFace(1, 0.3)), guardFrame()
		c.change(f, &fr)
		if got := g.choose(f, fr, 2); len(got) != 0 {
			t.Errorf("%s: the face was used", c.name)
		}
		if g.reasons[c.why] != 1 {
			t.Errorf("%s: reasons %v, want %q", c.name, g.reasons, c.why)
		}
	}
}

func TestTheAgeLimitStaysAt500Milliseconds(t *testing.T) {
	if defaultMaskLimits.Age != 500*time.Millisecond {
		t.Fatalf("the mask age limit is %v", defaultMaskLimits.Age)
	}
}

func TestTheSameFacesAreChosenFromFrameToFrame(t *testing.T) {
	g := newSkinGuard(func() uint64 { return 7 })
	// three faces; the two bigger ones are nearly the same size and swap places
	// in size from frame to frame
	var first []int
	for i := 0; i < 40; i++ {
		a, b := 0.30, 0.29
		if i%2 == 1 {
			a, b = 0.29, 0.30
		}
		chosen := g.choose(okFaces(okFace(1, a), okFace(2, b), okFace(3, 0.1)), guardFrame(), 2)
		ids := []int{}
		for _, f := range chosen {
			ids = append(ids, f.Track)
		}
		if len(ids) != 2 {
			t.Fatalf("frame %d: %v", i, ids)
		}
		if i == 0 {
			first = ids
		}
		for _, id := range ids {
			if id == 3 {
				t.Fatalf("frame %d: the small face was chosen: %v", i, ids)
			}
		}
		if (ids[0] != first[0] && ids[0] != first[1]) || (ids[1] != first[0] && ids[1] != first[1]) {
			t.Fatalf("frame %d chose %v after %v", i, ids, first)
		}
	}
	// but a clearly larger face does take over
	chosen := g.choose(okFaces(okFace(1, 0.3), okFace(2, 0.29), okFace(3, 0.6)), guardFrame(), 2)
	if len(chosen) != 2 || (chosen[0].Track != 3 && chosen[1].Track != 3) {
		t.Fatalf("a face twice as large was not chosen: %v", chosen)
	}
	// one slot: the larger of the two
	g2 := newSkinGuard(func() uint64 { return 7 })
	if got := g2.choose(okFaces(okFace(1, 0.2), okFace(2, 0.3)), guardFrame(), 1); len(got) != 1 || got[0].Track != 2 {
		t.Fatalf("one slot: %v", got)
	}
}

func TestOneFaceLosingItsMaskDoesNotStopTheOther(t *testing.T) {
	g := newSkinGuard(func() uint64 { return 7 })
	good, bad := okFace(1, 0.3), okFace(2, 0.28)
	bad.Hold, bad.Skin = HoldChanged, nil
	got := g.choose(okFaces(good, bad), guardFrame(), 2)
	if len(got) != 1 || got[0].Track != 1 {
		t.Fatalf("chosen: %v", got)
	}
	if g.reasons["hold_changed"] != 1 || g.rejected != 1 {
		t.Fatalf("reasons: %v", g.reasons)
	}
}

func TestNoFacesIsNotARejection(t *testing.T) {
	g := newSkinGuard(func() uint64 { return 7 })
	if g.choose(nil, guardFrame(), 2) != nil || g.choose(okFaces(), guardFrame(), 2) != nil || g.rejected != 0 {
		t.Fatal("an empty description is not a refused mask")
	}
}

// ---- the engine

// discFrames is a face swaying in front of a camera, as JPEG frames.
func beautyEngine(t *testing.T, r Recipe, m *colourModel) (*Engine, *Subscription, *movingDisc) {
	t.Helper()
	e, src, _ := faceEngine(t, m)
	e.SetRecipe(r)
	cam := newMovingDisc(t, src)
	s := watch(t, e)
	cam.run(t)
	return e, s, cam
}

func enhanced(e *Engine) bool { return e.Status().Beauty.Faces > 0 }

func TestBeautyChangesTheFaceAndNothingAroundIt(t *testing.T) {
	m := &colourModel{}
	e, s, cam := beautyEngine(t, Recipe{Enabled: true, Beauty: softBeauty(t), Name: "beauty"}, m)
	deadline := time.Now().Add(15 * time.Second)
	changed, checked := 0, 0
	for time.Now().Before(deadline) && changed < 5 {
		o := next(t, s)
		if o.Raw || o.Faces != nil {
			if o.Faces != nil {
				t.Fatal("a viewer of the preview got facial data")
			}
			continue
		}
		src := cam.frames[int(o.Source-1)%len(cam.frames)]
		base, _, err := newRenderer().render(renderJob{src: src, maxShort: 720}) // the same pass without a retouch
		if err != nil {
			t.Fatal(err)
		}
		a, b := decode(t, o.JPEG), decode(t, base)
		d := cam.truth(o.Source)
		// the fake model's mask is the face's bounding box, carried with the face: a
		// few pixels off while it moves (the tolerance of the PE-5.2 tracking test)
		box := image.Rect(int(d.x-d.r)-18, int(d.y-d.r)-18, int(d.x+d.r)+18, int(d.y+d.r)+18)
		in, out := 0, 0
		for y := 0; y < 360; y++ {
			for x := 0; x < 640; x++ {
				ra, ga, ba, _ := a.At(x, y).RGBA()
				rb, gb, bb, _ := b.At(x, y).RGBA()
				diff := max(abs(int(ra>>8)-int(rb>>8)), abs(int(ga>>8)-int(gb>>8)), abs(int(ba>>8)-int(bb>>8)))
				if image.Pt(x, y).In(box) {
					if diff > 3 {
						in++
					}
				} else if diff > 3 {
					out++
				}
			}
		}
		checked++
		if out != 0 {
			t.Fatalf("frame %d: %d pixels away from the face differ from the colour-only frame", o.Source, out)
		}
		if in > 0 {
			changed++
		}
	}
	if changed < 5 {
		t.Fatalf("only %d of %d frames were retouched (status %+v)", changed, checked, e.Status().Beauty)
	}
	st := e.Status()
	if !st.Beauty.Requested || !st.Beauty.Active || st.Beauty.Frames == 0 || st.Beauty.P95 <= 0 {
		t.Errorf("status: %+v", st.Beauty)
	}
}

func TestBeautyAndColourCombine(t *testing.T) {
	r := warm(1)
	r.Beauty = softBeauty(t)
	m := &colourModel{}
	e, s, cam := beautyEngine(t, r, m)
	until(t, s, "a retouched frame", func(o Output) bool { return !o.Raw && enhanced(e) })
	_ = cam
	if st := e.Status(); !st.Processing || st.Beauty.Stage != stageFull {
		t.Errorf("status %+v", st)
	}
	// the colour only look, same pictures: nothing is ever retouched
	r.Beauty = enhancement.BeautyConfig{}
	e.SetRecipe(r)
	for i := 0; i < 20; i++ {
		next(t, s)
	}
	if st := e.Status(); st.Beauty.Requested || st.Beauty.Active || st.Beauty.Faces != 0 && st.Beauty.Frames == 0 {
		t.Errorf("colour only: %+v", st.Beauty)
	}
}

func TestBeautyShowsTheOriginalWhenTheModelsAreMissing(t *testing.T) {
	src := newFakeSource()
	e := New(src, Options{Faces: func() (FaceModel, error) { return nil, errors.New("no runtime") }})
	t.Cleanup(e.Close)
	e.SetRecipe(Recipe{Enabled: true, Beauty: softBeauty(t)})
	cam := newMovingDisc(t, src)
	s := watch(t, e)
	cam.run(t)
	var o Output
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		o = next(t, s)
		if e.Status().Beauty.Reason == "models_unavailable" {
			break
		}
	}
	st := e.Status().Beauty
	if st.Reason != "models_unavailable" || st.Active || st.Available {
		t.Fatalf("status %+v", st)
	}
	for i := 0; i < 5; i++ {
		o = next(t, s)
		if !o.Raw || !bytes.Equal(o.JPEG, cam.frames[int(o.Source-1)%len(cam.frames)]) {
			t.Fatal("without models the camera's own frames are shown")
		}
	}
}

func TestClosingTheDiagnosticsDoesNotStopTheBeauty(t *testing.T) {
	m := &colourModel{}
	e, s, _ := beautyEngine(t, Recipe{Enabled: true, Beauty: softBeauty(t)}, m)
	diag := watchFaces(t, e)
	until(t, diag, "a masked face", masked)
	if _, _, most, _, _ := m.count(); most > 1 {
		t.Fatalf("%d model runs at once", most)
	}
	diag.Close()
	before, _, _, _, _ := m.count()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		next(t, s)
		if f, _, _, _, _ := m.count(); f > before+2 {
			break
		}
	}
	if f, _, _, _, _ := m.count(); f <= before+2 {
		t.Fatal("the analysis stopped with the diagnostics")
	}
	if !e.Status().Beauty.Active {
		t.Fatalf("beauty stopped: %+v", e.Status().Beauty)
	}
	until(t, s, "a retouched frame after the diagnostics closed", func(o Output) bool { return enhanced(e) })
	if o := next(t, s); o.Faces != nil {
		t.Fatal("facial data went to a preview viewer")
	}
}

func TestTheLastViewerLeavingStopsTheAnalysisAndForgetsTheFaces(t *testing.T) {
	m := &colourModel{}
	e, s, _ := beautyEngine(t, Recipe{Enabled: true, Beauty: softBeauty(t)}, m)
	until(t, s, "a retouched frame", func(o Output) bool { return enhanced(e) })
	s.Close()
	if st := e.FaceStatus(); st.State != FacesOff || len(st.Tracks) != 0 {
		t.Fatalf("after the last viewer left: %+v", st)
	}
}

func TestBeautyGivesWayToCapture(t *testing.T) {
	m := &colourModel{}
	e, s, _ := beautyEngine(t, Recipe{Enabled: true, Beauty: softBeauty(t)}, m)
	until(t, s, "a retouched frame", func(o Output) bool { return enhanced(e) })
	resume := e.Yield()
	st := e.Status().Beauty
	if st.Active || st.Reason != "capture_priority" {
		t.Fatalf("while a capture runs: %+v", st)
	}
	resume()
	until(t, s, "beauty again", func(o Output) bool { return enhanced(e) })
}

// slowBeauty reports a retouch that costs a lot, without making the machine slow.
func slowBeauty(r *renderer, cost time.Duration) renderFunc {
	return func(j renderJob) ([]byte, timings, error) {
		out, tm, err := r.render(j)
		if j.beauty != nil {
			time.Sleep(cost)
			tm.beauty, tm.enhanced = cost, max(1, tm.enhanced)
		}
		return out, tm, err
	}
}

func TestAnExpensiveRetouchIsGivenUpInOrderAndColourIsKept(t *testing.T) {
	if testing.Short() {
		t.Skip("takes about ten seconds: the ladder steps are 2 s apart")
	}
	src := newFakeSource()
	m := &colourModel{}
	e := New(src, Options{Workers: 1, Faces: func() (FaceModel, error) { return m, nil }, render: slowBeauty(newRenderer(), 30*time.Millisecond)})
	t.Cleanup(e.Close)
	r := warm(1)
	r.Beauty = softBeauty(t)
	e.SetRecipe(r)
	cam := newMovingDisc(t, src)
	s := watch(t, e)
	cam.run(t)
	seen := []int{}
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		next(t, s)
		st := e.Status()
		if len(seen) == 0 || seen[len(seen)-1] != st.Beauty.Stage {
			seen = append(seen, st.Beauty.Stage)
		}
		if st.Beauty.Stage == stageOff {
			break
		}
	}
	want := []int{stageFull, stageOne, stageLite, stageEconomy, stageOff}
	if len(seen) != len(want) {
		t.Fatalf("stages %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("stages %v, want %v", seen, want)
		}
	}
	st := e.Status()
	if st.Beauty.Reason != "overload" || st.Beauty.Active || !st.Processing || st.Level.Name != Balanced {
		t.Errorf("with the retouch given up: reason %q, processing %v, level %q", st.Beauty.Reason, st.Processing, st.Level.Name)
	}
	if o := next(t, s); o.Raw {
		t.Error("colour must stay when only the retouch is given up")
	}
}

func TestANewLookStartsTheRetouchAtItsBest(t *testing.T) {
	e := New(newFakeSource(), Options{})
	t.Cleanup(e.Close)
	e.mu.Lock()
	e.stage = stageOff
	e.mu.Unlock()
	r := Recipe{Enabled: true, Beauty: softBeauty(t)}
	e.SetRecipe(r)
	if e.Status().Beauty.Stage != stageFull {
		t.Fatal("a new look did not reset the stage")
	}
	if k1, k2 := r.key(), (Recipe{Enabled: true, Beauty: softBeauty(t), MaxFaces: 1}).key(); k1 == k2 {
		t.Fatal("the number of faces is part of the look")
	}
	if (Recipe{Enabled: true, Beauty: softBeauty(t), MaxFaces: 9}).maxFaces() != 2 {
		t.Fatal("more than two faces are never retouched")
	}
	_ = math.Pi
}
