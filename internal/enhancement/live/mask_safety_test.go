package live

import (
	"errors"
	"image"
	"math"
	"testing"
	"time"
)

// PE-5.3 mask safety: turning, partly covered faces and frames out of order.
// Synthetic scenes, so these check the machinery against exact truth, not how
// well it does on people.

func TestRotationIsMeasuredFromThePoints(t *testing.T) {
	var a []Point
	for j := 0; j < 7; j++ {
		for i := 0; i < 7; i++ {
			a = append(a, Point{100 + float64(i)*8, 100 + float64(j)*8})
		}
	}
	for _, deg := range []float64{0, 3, -6, 10, 25} {
		rad := deg * math.Pi / 180
		var b []Point
		for _, p := range a {
			dx, dy := p.X-124, p.Y-124
			b = append(b, Point{130 + dx*math.Cos(rad) - dy*math.Sin(rad), 90 + dx*math.Sin(rad) + dy*math.Cos(rad)}) // turned and moved
		}
		if got := rotation(a, b); math.Abs(got-rad) > 0.2*math.Pi/180 {
			t.Errorf("turned by %.0f°: measured %.2f°", deg, got*180/math.Pi)
		}
	}
	if rotation(a[:3], a[:3]) != 0 {
		t.Error("three points say nothing about a turn")
	}
}

func TestAnglesWrapAround(t *testing.T) {
	for _, c := range []struct{ a, b, want float64 }{{0.1, -0.1, 0.2}, {math.Pi - 0.05, -math.Pi + 0.05, -0.1}, {3, -3, 6 - 2*math.Pi}} {
		if got := angleDiff(c.a, c.b); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("angleDiff(%v,%v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestATurnedHeadLosesItsMask(t *testing.T) {
	eyes := func(deg float64) [6]Point {
		r := deg * math.Pi / 180
		var m [6]Point
		m[0] = Point{0.5 - 0.2*math.Cos(r), 0.4 - 0.2*math.Sin(r)}
		m[1] = Point{0.5 + 0.2*math.Cos(r), 0.4 + 0.2*math.Sin(r)}
		return m
	}
	box := Box{100, 100, 80, 80}
	m := &faceMask{}
	m.roll, m.rolled = rollOf(box, eyes(0))
	if !m.rolled {
		t.Fatal("eyes were not read")
	}
	l := defaultMaskLimits
	for _, c := range []struct {
		name string
		rot  float64 // accumulated by the following
		roll float64 // degrees, from the detector
		want bool
	}{
		{"still", 0, 0, false},
		{"small turn", 5 * math.Pi / 180, 4, false},
		{"followed turn", 9 * math.Pi / 180, 0, true},
		{"followed turn the other way", -9 * math.Pi / 180, 0, true},
		{"detector sees a tilt the following missed", 0, 15, true},
		{"detector and following disagree a little", 2 * math.Pi / 180, 8, false},
	} {
		tr := &track{box: box, marks: eyes(c.roll), rot: c.rot}
		if got := m.tilted(tr, l); got != c.want {
			t.Errorf("%s: tilted = %v", c.name, got)
		}
	}
	// the track's rotation when the mask was made is what counts, not zero
	m.rot = 0.3
	if m.tilted(&track{box: box, marks: eyes(0), rot: 0.32}, l) {
		t.Error("a face that turned before the mask was made is not tilted by it")
	}
}

func TestATrackFollowsATurningFace(t *testing.T) {
	// a textured disc turning 2° a frame
	n := uint64(0)
	render := func(deg float64) *trackedFrame {
		img := synthTurned(320, 180, Point{160, 90}, 60, deg)
		y, _, _, _ := planesOf(yuv(img))
		n++
		return newTrackedFrame(n, epoch.Add(time.Duration(n)*33*time.Millisecond), y, 1)
	}
	var tr tracker
	tr.advance(render(0))
	tr.apply(tr.prev, []detection{detectionOf(disc{x: 160, y: 90, r: 60})})
	if len(tr.tracks) != 1 {
		t.Fatalf("%d tracks", len(tr.tracks))
	}
	for deg := 2.0; deg <= 14; deg += 2 {
		tr.advance(render(deg))
	}
	if len(tr.tracks) != 1 || tr.tracks[0].state == TrackLost {
		t.Fatalf("the turning face was lost: %d tracks", len(tr.tracks))
	}
	got := math.Abs(tr.tracks[0].rot) * 180 / math.Pi
	if math.Abs(got-14) > 5 {
		t.Errorf("followed a 14° turn as %.1f°", got)
	}
	if !(&faceMask{}).tilted(tr.tracks[0], defaultMaskLimits) {
		t.Errorf("a 14° turn (%.1f° measured) did not hold the mask", got)
	}
}

// synthTurned is a textured warm disc on the textured cool background, with the
// disc's texture turned by deg degrees.
func synthTurned(w, h int, c Point, r, deg float64) *image.NRGBA {
	img := synth(w, h, Point{}, disc{x: -1000, y: -1000, r: 1})
	s, co := math.Sin(deg*math.Pi/180), math.Cos(deg*math.Pi/180)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := (float64(x)-c.X)/r, (float64(y)-c.Y)/r
			if dx*dx+dy*dy > 1 {
				continue
			}
			u, v := dx*co-dy*s, dx*s+dy*co
			tt := noiseAt(u*5+9, v*5+9, 7)
			img.Pix[y*img.Stride+4*x] = uint8(150 + 100*tt)
			img.Pix[y*img.Stride+4*x+1] = uint8(80 + 100*tt)
			img.Pix[y*img.Stride+4*x+2] = uint8(55 + 80*tt)
		}
	}
	return img
}

func TestAHandOverPartOfTheFaceTakesThatPartOfTheMaskAway(t *testing.T) {
	face := func(cover bool, brighter bool, shift float64) patch {
		g := gray{make([]uint8, 200*200), 200, 200}
		for y := 0; y < 200; y++ {
			for x := 0; x < 200; x++ {
				v := 60 + 120*noiseAt((float64(x)+shift)/9, float64(y)/9, 3)
				if brighter {
					v = 20 + v*1.3
				}
				if cover && x > 100 && y > 100 {
					v = 230 - 150*noiseAt(float64(x)/6, float64(y)/6, 11) // another texture
				}
				g.pix[y*200+x] = uint8(min(255.0, v))
			}
		}
		return patchOf(g, Box{20, 20, 160, 160})
	}
	then := face(false, false, 0)
	m := &faceMask{look: then}
	l := defaultMaskLimits
	box := Box{0.1, 0.1, 0.8, 0.8}

	for name, now := range map[string]patch{"same": face(false, false, 0), "brighter": face(false, true, 0), "moved 1.5 px": face(false, false, 1.5)} {
		if _, at := m.keep(&now, box, l); at.W != 0 {
			t.Errorf("%s: the face did not change but a part was taken away", name)
		}
	}
	covered := face(true, false, 0)
	if like := likeness(&then, &covered); like < l.Like {
		t.Logf("whole-face likeness of the covered face is %.2f, below the limit %.2f: the old check catches this one anyway", like, l.Like)
	}
	cells, at := m.keep(&covered, box, l)
	if at.W == 0 {
		t.Fatal("a hand over a quarter of the face took nothing away")
	}
	// the covered quarter is the lower right: cells (2,2), (3,2), (2,3), (3,3)
	for cy := 0; cy < 4; cy++ {
		for cx := 0; cx < 4; cx++ {
			covered := cx >= 2 && cy >= 2
			if gone := cells[cy*4+cx] == 0; covered && !gone {
				t.Errorf("cell %d,%d is under the hand but kept", cx, cy)
			} else if !covered && gone && cx < 1 && cy < 1 {
				t.Errorf("cell %d,%d is far from the hand but removed", cx, cy)
			}
		}
	}

	// and the mask loses exactly those pixels
	alpha := image.NewGray(image.Rect(0, 0, 100, 100))
	for i := range alpha.Pix {
		alpha.Pix[i] = 255
	}
	s := &Skin{Alpha: alpha, Place: Box{0, 0, 1, 1}, Keep: cells, KeepBox: at}
	dst := image.NewGray(image.Rect(0, 0, 200, 200))
	(&Faces{Orientation: 1}).writeSkin(dst, s)
	if dst.GrayAt(150, 150).Y != 0 {
		t.Error("the covered corner still has skin")
	}
	if dst.GrayAt(60, 60).Y != 255 {
		t.Error("the clear corner lost its skin")
	}
	if dst.GrayAt(5, 5).Y != 255 {
		t.Error("outside the face box nothing may be removed")
	}
}

func TestAFrameThatArrivesLateDoesNotMoveTheTracks(t *testing.T) {
	a := newAnalysis(func() (FaceModel, error) { return nil, errors.New("no models in this test") }, time.Now)
	a.setActive(true)
	defer a.close()
	img := yuv(synth(320, 180, Point{}, disc{x: 160, y: 90, r: 40}))
	at := epoch
	first := a.observe(1, 5, at, img, 1)
	if first == nil || first.Frame != 5 {
		t.Fatalf("first frame: %+v", first)
	}
	late := a.observe(1, 4, at.Add(-33*time.Millisecond), img, 1)
	if late == nil || len(late.List) != 0 || late.Frame != 4 {
		t.Fatalf("the late frame is described as %+v", late)
	}
	a.mu.Lock()
	seq, nLate, prev := a.lastSeq, a.late, a.faces.prev
	a.mu.Unlock()
	if seq != 5 || nLate != 1 || prev == nil || prev.seq != 5 {
		t.Fatalf("tracker at frame %d after a late one (late %d)", seq, nLate)
	}
	if next := a.observe(1, 6, at.Add(33*time.Millisecond), img, 1); next == nil || next.Frame != 6 {
		t.Fatalf("the next frame is refused: %+v", next)
	}
	if a.observe(2, 1, at, img, 1) == nil {
		t.Fatal("another camera stream starts again from frame 1")
	}
}
