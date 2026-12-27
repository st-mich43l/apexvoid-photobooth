package live

import (
	"math"
	"testing"
	"time"
)

// PE-5.4: the retouch comes and goes without blinking. Synthetic scenes and
// clocks: these check the rules, not how it looks on people.

// Two workers finish out of order. The older frame reaches the tracker after a
// newer one, so nothing is known about its faces; it must not be shown without
// its retouch between two frames that have it.
func TestAFrameTheTrackerRefusedIsNotShownWithoutItsRetouch(t *testing.T) {
	src := newFakeSource()
	entered := make(chan byte, 4)
	tapGate := map[byte]chan struct{}{'1': make(chan struct{}), '2': make(chan struct{})}
	outGate := map[byte]chan struct{}{'1': make(chan struct{}), '2': make(chan struct{})}
	tapped := make(chan byte, 4)
	img := yuv(synth(320, 180, Point{}, disc{x: 160, y: 90, r: 40}))
	render := func(j renderJob) ([]byte, timings, error) {
		id := j.src[0]
		entered <- id
		<-tapGate[id]
		j.tap(img)
		tapped <- id
		<-outGate[id]
		return append([]byte("P"), j.src...), timings{}, nil
	}
	e := New(src, Options{Workers: 2, render: render, Faces: func() (FaceModel, error) { return &colourModel{}, nil }})
	t.Cleanup(e.Close)
	e.SetRecipe(Recipe{Enabled: true, Beauty: softBeauty(t)})
	s := watch(t, e)

	src.push('1')
	<-entered
	src.push('2')
	<-entered
	close(tapGate['2']) // the newer frame is followed first
	<-tapped
	close(tapGate['1'])
	<-tapped
	close(outGate['1']) // but the older one is finished first
	eventually(t, "the older frame to be dropped or shown", func() bool {
		st := e.Status()
		return st.Late > 0 || st.Processed > 0
	})
	close(outGate['2'])
	if o := next(t, s); o.Source != 2 {
		t.Fatalf("frame %d was shown without its retouch, ahead of frame 2 which has it", o.Source)
	}
	if st := e.Status(); st.Late != 1 {
		t.Errorf("late frames: %d, want 1", st.Late)
	}
}

// adaptingEngine is an engine with a retouch, a clock and no pipeline: adapt()
// is called by hand on measurements the test makes up.
func adaptingEngine(t *testing.T, stage, level int) (e *Engine, run func(d time.Duration, total time.Duration)) {
	t.Helper()
	now := epoch
	e = New(newFakeSource(), Options{now: func() time.Time { return now }, Faces: func() (FaceModel, error) { return &colourModel{}, nil }})
	t.Cleanup(e.Close)
	r := warm(1)
	r.Beauty = softBeauty(t)
	e.SetRecipe(r)
	e.mu.Lock()
	e.subs = 1
	e.setStage(stage)
	e.ctl.level = level
	e.mu.Unlock()
	return e, func(d, total time.Duration) {
		for end := now.Add(d); now.Before(end); {
			now = now.Add(40 * time.Millisecond)
			e.mu.Lock()
			e.in.add(now)
			e.out.add(now)
			tm := timings{}
			if e.beautyOn() {
				tm.beauty, tm.enhanced = 2*time.Millisecond, 1
			}
			e.recent.add(frameSample{total: total, timings: tm})
			e.mu.Unlock()
			if now.Sub(epoch)%(480*time.Millisecond) == 0 {
				e.adapt()
			}
		}
	}
}

// Colour quality is given up last, so it comes back first.
func TestColourQualityComesBackBeforeTheRetouch(t *testing.T) {
	e, run := adaptingEngine(t, stageOff, levelIndex(Balanced)+1)
	for i := 0; i < 200 && e.stage != stageFull; i++ {
		run(time.Second, 10*time.Millisecond)
		if e.stage != stageOff && e.ctl.level != e.ctl.ceiling {
			t.Fatalf("after %d s the retouch is back (stage %d) while the colour is still at %q", i+1, e.stage, ladder[e.ctl.level].Name)
		}
	}
	if e.stage != stageFull || e.ctl.level != e.ctl.ceiling {
		t.Fatalf("a calm preview settled at stage %d and %q", e.stage, ladder[e.ctl.level].Name)
	}
}

// A guest picks another look while the colour is reduced: the new look starts
// with its retouch, and the picture must still get its size back.
func TestReducedColourRecoversWhileTheRetouchIsOn(t *testing.T) {
	e, run := adaptingEngine(t, stageFull, levelIndex(Balanced)+1)
	run(30*time.Second, 10*time.Millisecond)
	if e.ctl.level != e.ctl.ceiling {
		t.Fatalf("30 calm seconds with the retouch on left the colour at %q", ladder[e.ctl.level].Name)
	}
}

func TestTheRetouchIsStillGivenUpBeforeTheColour(t *testing.T) {
	e, run := adaptingEngine(t, stageFull, levelIndex(Balanced))
	for i := 0; i < 60 && e.stage != stageOff; i++ {
		run(time.Second, 150*time.Millisecond)
		if e.stage != stageOff && e.ctl.level != e.ctl.ceiling {
			t.Fatalf("the colour went to %q while the retouch was at stage %d", ladder[e.ctl.level].Name, e.stage)
		}
	}
	if e.stage != stageOff {
		t.Fatalf("stage %d after a minute of overload", e.stage)
	}
}

// A face that had turned before it was lost is found again: a mask made from the
// frame it was found in describes it as it is.
func TestAFaceFoundAgainKeepsItsRotation(t *testing.T) {
	s := &sequence{t: t}
	f := disc{x: 160, y: 90, r: 40}
	s.detect(s.frame(Point{}, f), f)
	tr := s.tr.tracks[0]
	tr.rot = 0.4 // it has turned 23° since the track began
	s.tr.lose(tr, s.last.at)
	ref := s.frame(Point{}, f)
	s.frame(Point{}, f)
	if seen := s.detect(ref, f); len(seen) != 1 || tr.state != TrackTracked {
		t.Fatalf("not found again: %v, %s", seen, tr.state)
	}
	rot, ok := tr.rotAt(ref.seq)
	if !ok {
		t.Fatal("no pose for the detector's frame")
	}
	if m := (&faceMask{rot: rot}); m.tilted(tr, defaultMaskLimits) {
		t.Fatalf("a face that has not moved is held as tilted: %.1f° then, %.1f° now", rot*180/math.Pi, tr.rot*180/math.Pi)
	}
}

// ---- easing in

// strengthsOver runs the guard over frames 40 ms apart; valid says whether the
// face has its mask in frame i.
func strengthsOver(n int, valid func(i int) bool) []float64 {
	g := newSkinGuard(func() uint64 { return 7 })
	out := make([]float64, n)
	for i := range out {
		at := epoch.Add(time.Duration(i) * 40 * time.Millisecond)
		face := okFace(1, 0.3)
		face.Skin.CapturedAt = at
		if !valid(i) {
			face.Hold, face.Skin = HoldNoMask, nil
		}
		f := okFaces(face)
		f.Frame = uint64(40 + i)
		if got := g.choose(f, frameFacts{generation: 3, seq: f.Frame, at: at, width: 640, height: 360, orient: 1}, 2); len(got) == 1 {
			out[i] = got[0].strength
		}
	}
	return out
}

func TestAMaskThatBecomesValidIsEasedInAndAnInvalidOneIsGoneAtOnce(t *testing.T) {
	const lost, back = 20, 30 // 400 ms without a mask
	s := strengthsOver(50, func(i int) bool { return i < lost || i >= back })
	check := func(from int) {
		if s[from] != easeFirst {
			t.Errorf("frame %d: starts at %.2f, want %.3f", from, s[from], easeFirst)
		}
		for i := from + 1; i < from+8; i++ {
			if d := s[i] - s[i-1]; d < 0 || d > 0.13 {
				t.Errorf("frame %d: a step of %.2f", i, d)
			}
		}
		if s[from+8] != 1 { // 320 ms
			t.Errorf("frame %d: still at %.2f after 320 ms", from+8, s[from+8])
		}
	}
	check(0)
	if s[lost-1] != 1 || s[lost] != 0 || s[lost+1] != 0 {
		t.Errorf("around the loss: %.2f, then %.2f, %.2f: an invalid mask must be gone in that frame", s[lost-1], s[lost], s[lost+1])
	}
	check(back)
}

// A gap of a frame or two must not cost a third of a second of retouch: masks
// that come and go in fast movement would otherwise never reach full strength.
func TestAShortGapCostsNoMoreThanItsLength(t *testing.T) {
	s := strengthsOver(40, func(i int) bool { return i != 20 })
	if s[19] != 1 || s[20] != 0 {
		t.Fatalf("around the gap: %.2f, %.2f", s[19], s[20])
	}
	if want := 1 - 80.0/300; math.Abs(s[21]-want) > 1e-9 {
		t.Errorf("after one missing frame: %.2f, want %.2f", s[21], want)
	}
	if s[24] != 1 {
		t.Errorf("120 ms later still at %.2f", s[24])
	}
	// gaps do not add up to more than the time a face really has its mask
	for i, v := range strengthsOver(60, func(i int) bool { return i%5 != 4 })[40:] {
		if (40+i)%5 != 4 && v < 0.5 {
			t.Errorf("frame %d of a mask missing every fifth frame: %.2f", 40+i, v)
		}
	}
}

func TestEachFaceEasesInOnItsOwnAndAnOlderFrameChangesNothing(t *testing.T) {
	g := newSkinGuard(func() uint64 { return 7 })
	at := func(seq uint64) frameFacts {
		return frameFacts{generation: 3, seq: seq, at: epoch.Add(time.Duration(seq) * 40 * time.Millisecond), width: 640, height: 360, orient: 1}
	}
	frame := func(seq uint64, faces ...Face) map[int]float64 {
		fr := at(seq)
		for _, f := range faces {
			f.Skin.Source, f.Skin.CapturedAt = seq, fr.at
		}
		f := okFaces(faces...)
		f.Frame = seq
		out := map[int]float64{}
		for _, p := range g.choose(f, fr, 2) {
			out[p.Track] = p.strength
		}
		return out
	}
	for seq := uint64(1); seq <= 10; seq++ {
		frame(seq, okFace(1, 0.3))
	}
	if got := frame(11, okFace(1, 0.3), okFace(2, 0.3)); got[1] != 1 || got[2] != easeFirst {
		t.Fatalf("a second person arriving: %v", got)
	}
	before := frame(14, okFace(1, 0.3), okFace(2, 0.3))
	frame(13) // finished by the other worker after 14: no faces in it
	if got := frame(15, okFace(1, 0.3), okFace(2, 0.3)); got[1] != 1 || got[2] <= before[2] {
		t.Errorf("an older frame restarted the easing: %v after %v", got, before)
	}
	late := okFaces()
	late.Late = true
	if g.choose(late, at(16), 2) != nil || g.rejected != 0 || len(g.eased) != 2 {
		t.Error("a late frame is not a statement about the faces")
	}
}

// Easing scales the change the full retouch makes and moves nothing else.
func TestAnEasedRetouchIsAShareOfTheWholeOne(t *testing.T) {
	f := newTestFace(240, 300, 5)
	make := func(held float32) [3]plane {
		dst, g := f.clone(), f.region()
		g.held = held
		var rt retoucher
		rt.retouch(dst, f.src, f.alpha, []skinRegion{g}, fullBeauty)
		return dst
	}
	full, half, none := make(0), make(0.5), make(1)
	for p := range full {
		changed := 0
		for i, src := range f.src[p].pix {
			whole, part := float64(int(full[p].pix[i])-int(src)), float64(int(half[p].pix[i])-int(src))
			if whole != 0 {
				changed++
			}
			// each side is rounded once; chroma's bound is reached by the whole one first
			if math.Abs(part-whole/2) > 1 && !(p > 0 && math.Abs(whole) >= maxToneShift) {
				t.Fatalf("plane %d: the whole retouch changes a sample by %.0f, half of it by %.0f", p, whole, part)
			}
			if none[p].pix[i] != src {
				t.Fatalf("plane %d: a retouch held back completely changed a sample", p)
			}
		}
		if changed == 0 {
			t.Fatalf("plane %d: nothing was retouched", p)
		}
	}
}
