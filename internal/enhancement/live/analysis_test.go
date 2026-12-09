package live

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"
	"time"
)

// Synthetic scenes: textured warm discs ("faces") on a textured cool
// background. They check the machinery against exact ground truth; they say
// nothing about accuracy on people.

type disc struct {
	x, y, r float64
	tex     int // which texture: two faces do not look alike
}

// noiseAt is smooth value noise, fixed per seed.
func noiseAt(x, y float64, seed int) float64 {
	h := func(i, j int) float64 {
		n := uint32(i*374761393 + j*668265263 + seed*2246822519)
		n = (n ^ n>>13) * 1274126177
		return float64((n^n>>16)&0xff) / 255
	}
	i, j := int(math.Floor(x)), int(math.Floor(y))
	fx, fy := x-float64(i), y-float64(j)
	top := h(i, j) + (h(i+1, j)-h(i, j))*fx
	bottom := h(i, j+1) + (h(i+1, j+1)-h(i, j+1))*fx
	return top + (bottom-top)*fy
}

// synth makes a w×h scene. shift moves the background (a camera moving).
func synth(w, h int, shift Point, faces ...disc) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	unit := float64(max(w, h)) / 320
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := noiseAt((float64(x)+shift.X)/(9*unit), (float64(y)+shift.Y)/(9*unit), 1)
			c := color.NRGBA{uint8(40 + 60*v), uint8(60 + 90*v), uint8(90 + 120*v), 255}
			for _, f := range faces {
				dx, dy := (float64(x)-f.x)/f.r, (float64(y)-f.y)/f.r
				if dx*dx+dy*dy <= 1 {
					t := noiseAt(dx*5+9, dy*5+9, 7+f.tex)
					c = color.NRGBA{uint8(150 + 100*t), uint8(80 + 100*t), uint8(55 + 80*t), 255}
				}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func yuv(img *image.NRGBA) *image.YCbCr {
	out := image.NewYCbCr(img.Rect, image.YCbCrSubsampleRatio444)
	for y := 0; y < img.Rect.Dy(); y++ {
		for x := 0; x < img.Rect.Dx(); x++ {
			c := img.NRGBAAt(x, y)
			yy, cb, cr := color.RGBToYCbCr(c.R, c.G, c.B)
			out.Y[y*out.YStride+x], out.Cb[y*out.CStride+x], out.Cr[y*out.CStride+x] = yy, cb, cr
		}
	}
	return out
}

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// sequence feeds a tracker 320×180 frames at 30 fps.
type sequence struct {
	t    *testing.T
	tr   tracker
	seq  uint64
	last *trackedFrame
}

func (s *sequence) frame(shift Point, faces ...disc) *trackedFrame {
	s.seq++
	y, _, _, _ := planesOf(yuv(synth(320, 180, shift, faces...)))
	s.last = newTrackedFrame(s.seq, epoch.Add(time.Duration(s.seq)*33*time.Millisecond), y, 1)
	s.tr.advance(s.last)
	return s.last
}

func detectionOf(f disc) detection {
	d := detection{box: Box{f.x - f.r, f.y - f.r, 2 * f.r, 2 * f.r}, score: 0.9}
	for i := range d.marks {
		d.marks[i] = Point{f.x, f.y}
	}
	return d
}

func (s *sequence) detect(ref *trackedFrame, faces ...disc) map[int]sighting {
	var d []detection
	for _, f := range faces {
		d = append(d, detectionOf(f))
	}
	return s.tr.apply(ref, d)
}

// nearest is the track closest to a face, and how far off its centre is.
func (s *sequence) nearest(f disc) (*track, float64) {
	var best *track
	err := math.Inf(1)
	for _, t := range s.tr.tracks {
		c := t.box.Center()
		if d := math.Hypot(c.X-f.x, c.Y-f.y); d < err {
			best, err = t, d
		}
	}
	return best, err
}

func TestFollowingMeasuresTheMotionInThePicture(t *testing.T) {
	a := disc{x: 100, y: 90, r: 30}
	for _, c := range []struct{ dx, dy, scale float64 }{{0, 0, 1}, {3, -2, 1}, {11, 7, 1}, {-14, 3, 1}, {0, 0, 1.08}, {6, 6, 0.93}} {
		b := disc{x: a.x + c.dx, y: a.y + c.dy, r: a.r * c.scale}
		s := &sequence{t: t}
		s.frame(Point{}, a)
		s.detect(s.last, a)
		s.frame(Point{}, b)
		tr, err := s.nearest(b)
		if tr == nil || tr.state != TrackTracked || err > 1.5 {
			t.Errorf("moved (%v,%v)x%v: centre off by %.2f px", c.dx, c.dy, c.scale, err)
			continue
		}
		if r := tr.box.W / (2 * b.r); r < 0.95 || r > 1.05 {
			t.Errorf("moved x%v: size ratio %.3f", c.scale, r)
		}
	}
}

func TestAJumpTooFarIsLostNotGuessed(t *testing.T) {
	for _, dx := range []float64{45, 90, -70} {
		s := &sequence{t: t}
		a := disc{x: 150, y: 90, r: 30}
		s.frame(Point{}, a)
		s.detect(s.last, a)
		s.frame(Point{}, disc{x: 150 + dx, y: 90, r: 30})
		for _, f := range s.tr.faces(defaultMaskLimits) {
			if f.State == TrackTracked {
				t.Errorf("jumped %v px: still reported tracked at %+v", dx, f.Box)
			}
		}
	}
}

func TestACoveredFaceIsLostNotMoved(t *testing.T) {
	s := &sequence{t: t}
	a := disc{x: 100, y: 90, r: 30}
	s.frame(Point{}, a)
	s.detect(s.last, a)
	s.frame(Point{}, a, disc{x: 100, y: 90, r: 34, tex: 40}) // something else, in front
	if tr := s.tr.tracks[0]; tr.state != TrackLost {
		t.Fatalf("covered face is %s, quality %.2f, likeness %.2f", tr.state, tr.quality, likeness(&tr.look, &tr.seenLook))
	}
	if f := s.tr.faces(defaultMaskLimits)[0]; f.Hold != HoldLost || f.Confidence != 0 {
		t.Errorf("a lost face reports %+v", f)
	}
	for i := 0; i < 30; i++ {
		s.frame(Point{}, disc{x: 100, y: 90, r: 34, tex: 40})
	}
	if len(s.tr.tracks) != 0 {
		t.Errorf("a face lost for a second is still tracked")
	}
}

func TestAFaceNobodyConfirmsExpires(t *testing.T) {
	s := &sequence{t: t}
	a := disc{x: 100, y: 90, r: 30}
	s.frame(Point{}, a)
	s.detect(s.last, a)
	for i := 0; i < 34; i++ {
		s.frame(Point{}, a)
	}
	if len(s.tr.tracks) != 1 {
		t.Fatalf("expired after %v", 34*33*time.Millisecond)
	}
	for i := 0; i < 5; i++ {
		s.frame(Point{}, a)
	}
	if len(s.tr.tracks) != 0 {
		t.Error("followed for over expireUnseen without the detector seeing it")
	}
}

func TestDetectorMissesLoseAndThenDropAFace(t *testing.T) {
	s := &sequence{t: t}
	a := disc{x: 100, y: 90, r: 30}
	s.frame(Point{}, a)
	s.detect(s.last, a)
	var states []string
	for i := 0; i < missGone; i++ {
		s.frame(Point{}, a)
		s.detect(s.last)
		if len(s.tr.tracks) == 0 {
			states = append(states, "gone")
		} else {
			states = append(states, s.tr.tracks[0].state)
		}
	}
	want := []string{TrackTracked, TrackLost, TrackLost, "gone"}
	for i := range want {
		if states[i] != want[i] {
			t.Fatalf("after misses: %v, want %v", states, want)
		}
	}
}

func TestLateDetectionsAreBroughtToTheCurrentFrame(t *testing.T) {
	s := &sequence{t: t}
	at := func(i int) disc { return disc{x: 80 + 3*float64(i), y: 90, r: 28} }
	ref := s.frame(Point{}, at(0))
	for i := 1; i <= 6; i++ { // the models took 200 ms
		s.frame(Point{}, at(i))
	}
	seen := s.detect(ref, at(0))
	if len(seen) != 1 {
		t.Fatalf("sightings %v", seen)
	}
	if _, err := s.nearest(at(6)); err > 2.5 {
		t.Errorf("a new face is placed %.1f px from where it is now (it was 18 px behind in the detector's frame)", err)
	}
	// and a correction for a known face, from an old frame, does not drag it back
	ref = s.frame(Point{}, at(7))
	for i := 8; i <= 12; i++ {
		s.frame(Point{}, at(i))
	}
	s.detect(ref, at(7))
	if _, err := s.nearest(at(12)); err > 2.5 {
		t.Errorf("after a late correction the face is off by %.1f px", err)
	}
}

func TestSeveralMovingFacesKeepTheirTracks(t *testing.T) {
	s := &sequence{t: t}
	at := func(i int) []disc {
		return []disc{
			{x: 50 + 2*float64(i), y: 60, r: 22, tex: 1},
			{x: 160, y: 50 + 1.5*float64(i), r: 20, tex: 2},
			{x: 270 - 2*float64(i), y: 120, r: 24, tex: 3},
		}
	}
	s.frame(Point{}, at(0)...)
	s.detect(s.last, at(0)...)
	ids := []int{}
	for _, f := range at(0) {
		tr, _ := s.nearest(f)
		ids = append(ids, tr.id)
	}
	for i := 1; i <= 30; i++ {
		s.frame(Point{}, at(i)...)
		if i%6 == 0 {
			s.detect(s.last, at(i)...)
		}
		for k, f := range at(i) {
			tr, err := s.nearest(f)
			if tr == nil || tr.id != ids[k] || err > 3 || tr.state != TrackTracked {
				t.Fatalf("frame %d face %d: track %+v off by %.1f", i, k, tr, err)
			}
		}
	}
}

func TestCrossingFacesNeverKeepAMask(t *testing.T) {
	s := &sequence{t: t}
	at := func(i int) (disc, disc) {
		return disc{x: 70 + 5*float64(i), y: 90, r: 24, tex: 1}, disc{x: 250 - 5*float64(i), y: 96, r: 24, tex: 2}
	}
	a, b := at(0)
	s.frame(Point{}, a, b)
	s.detect(s.last, a, b)
	mask := func() {
		for _, tr := range s.tr.tracks {
			if tr.state == TrackTracked && !tr.overlap && tr.mask == nil {
				tr.mask = &faceMask{alpha: image.NewGray(image.Rect(0, 0, 4, 4)), place: tr.box, face: tr.box,
					look: tr.look, capturedAt: s.last.at}
			}
		}
	}
	mask()
	sawOverlap := false
	for i := 1; i <= 36; i++ {
		a, b = at(i)
		s.frame(Point{}, b, a) // a passes in front of b
		if i%4 == 0 {
			s.detect(s.last, a, b)
		}
		apart := math.Abs(a.x - b.x)
		for _, f := range s.tr.faces(defaultMaskLimits) {
			if f.Skin == nil {
				continue
			}
			// whatever carries a mask must be on a face, and not while they cover each other
			c := f.Box.Center()
			x, y := c.X*320, c.Y*180
			onFace := math.Min(math.Hypot(x-a.x, y-a.y), math.Hypot(x-b.x, y-b.y))
			if apart < 30 || onFace > 8 {
				t.Errorf("frame %d: mask on track %d while faces are %.0f px apart, %.1f px off a face", i, f.Track, apart, onFace)
			}
		}
		sawOverlap = sawOverlap || (len(s.tr.tracks) > 1 && s.tr.tracks[0].overlap)
		mask()
	}
	if !sawOverlap {
		t.Error("the faces crossed without ever being reported as overlapping")
	}
}

func TestSceneChangeAndGapsDropEverything(t *testing.T) {
	a := disc{x: 100, y: 90, r: 30}
	s := &sequence{t: t}
	s.frame(Point{}, a)
	s.detect(s.last, a)
	s.seq += 30 // a second without frames
	s.frame(Point{}, a)
	if len(s.tr.tracks) != 0 || s.tr.cuts != 1 {
		t.Errorf("after a gap: %d tracks, %d cuts", len(s.tr.tracks), s.tr.cuts)
	}
	s.detect(s.last, a)
	s.seq++
	other := image.NewGray(image.Rect(0, 0, 320, 180))
	for i := range other.Pix {
		other.Pix[i] = 240
	}
	y, _, _, _ := planesOf(other)
	s.tr.advance(newTrackedFrame(s.seq, s.last.at.Add(33*time.Millisecond), y, 1))
	if len(s.tr.tracks) != 0 || s.tr.cuts != 2 {
		t.Errorf("after a scene change: %d tracks, %d cuts", len(s.tr.tracks), s.tr.cuts)
	}
}

func TestACameraPanIsFollowed(t *testing.T) {
	s := &sequence{t: t}
	at := func(i int) (Point, disc) { return Point{6 * float64(i), 0}, disc{x: 200 - 6*float64(i), y: 90, r: 28} }
	shift, a := at(0)
	s.frame(shift, a)
	s.detect(s.last, a)
	for i := 1; i <= 15; i++ {
		shift, a = at(i)
		s.frame(shift, a)
		if i%6 == 0 {
			s.detect(s.last, a)
		}
		if tr, err := s.nearest(a); tr == nil || tr.state != TrackTracked || err > 3 {
			t.Fatalf("frame %d: %+v off by %.1f px", i, tr, err)
		}
	}
}

func TestAmbiguousDetectionsAreNotAssigned(t *testing.T) {
	a, b := Box{100, 100, 40, 40}, Box{116, 100, 40, 40}
	m := associate([]Box{a, b}, []Box{{108, 100, 40, 40}})
	if len(m.pairs) != 0 || len(m.ambiguous) != 2 {
		t.Errorf("a detection between two tracks: %+v", m)
	}
	m = associate([]Box{a}, []Box{{96, 100, 40, 40}, {104, 100, 40, 40}})
	if len(m.pairs) != 0 || len(m.ambiguous) != 1 {
		t.Errorf("two detections on one track: %+v", m)
	}
	m = associate([]Box{a, {300, 100, 40, 40}}, []Box{{302, 101, 40, 40}, {102, 101, 41, 41}})
	if m.pairs[0] != 1 || m.pairs[1] != 0 || len(m.ambiguous) != 0 {
		t.Errorf("two separate faces: %+v", m)
	}
	if affinity(a, Box{100, 100, 90, 90}) != 0 {
		t.Error("a face twice the size is the same face")
	}
}

func TestAMaskIsCarriedOnlyWithinItsLimits(t *testing.T) {
	var look patch
	look[0], look[1] = 0.7071, -0.7071
	m := &faceMask{alpha: image.NewGray(image.Rect(0, 0, 8, 8)), face: Box{100, 100, 40, 40}, place: Box{96, 90, 48, 52}, look: look, capturedAt: epoch}
	l := defaultMaskLimits
	at := epoch.Add(100 * time.Millisecond)

	place, age, hold := m.carried(Box{110, 100, 44, 44}, &look, at, l)
	want := Box{105.6 + 0, 89, 52.8, 57.2}
	if hold != HoldNone || age != 100*time.Millisecond || math.Abs(place.W-want.W) > 1e-9 || math.Abs(place.H-want.H) > 1e-9 {
		t.Errorf("carried to %+v, %v, %q", place, age, hold)
	}
	// the centre keeps its offset from the face, scaled
	if c, f := place.Center(), (Box{110, 100, 44, 44}).Center(); math.Abs(c.X-f.X) > 1e-9 || math.Abs(c.Y-(f.Y-4*1.1)) > 1e-9 {
		t.Errorf("centre %v for a face at %v", c, f)
	}
	for _, c := range []struct {
		now  Box
		at   time.Time
		like patch
		want string
	}{
		{Box{100, 100, 40, 40}, epoch.Add(l.Age + time.Millisecond), look, HoldAge},
		{Box{140, 100, 40, 40}, at, look, HoldMoved},
		{Box{100, 100, 55, 55}, at, look, HoldMoved},
		{Box{100, 100, 28, 28}, at, look, HoldMoved},
		{Box{100, 100, 40, 40}, at, patch{}, HoldChanged},
	} {
		if _, _, hold := m.carried(c.now, &c.like, c.at, l); hold != c.want {
			t.Errorf("%+v at +%v: %q, want %q", c.now, c.at.Sub(epoch), hold, c.want)
		}
	}
	m.alpha = nil
	if _, _, hold := m.carried(m.face, &look, at, l); hold != HoldNotSkin {
		t.Errorf("a box without skin: %q", hold)
	}
}

func TestOrientationMapsBothWays(t *testing.T) {
	for _, o := range []int{1, 3, 6, 8} {
		for _, p := range []Point{{0, 0}, {0.25, 0.5}, {1, 0.1}} {
			q := uprightFromStored(o, storedFromUpright(o, p))
			if math.Abs(q.X-p.X) > 1e-12 || math.Abs(q.Y-p.Y) > 1e-12 {
				t.Errorf("orientation %d: %v became %v", o, p, q)
			}
		}
		// a bright mark in the stored picture lands where the mapping says, in
		// both of the reduced images
		src := image.NewGray(image.Rect(0, 0, 960, 540))
		for y := 60; y < 90; y++ {
			for x := 120; x < 150; x++ {
				src.Pix[y*src.Stride+x] = 255
			}
		}
		want := uprightFromStored(o, Point{135.0 / 960, 75.0 / 540})
		centroid := func(w, h int, at func(x, y int) int) Point {
			var sx, sy, n float64
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					if v := float64(at(x, y)); v > 0 {
						sx, sy, n = sx+v*(float64(x)+0.5), sy+v*(float64(y)+0.5), n+v
					}
				}
			}
			return Point{sx / n / float64(w), sy / n / float64(h)}
		}
		yp, _, _, _ := planesOf(src)
		g := shrinkLuma(yp, o)
		got := centroid(g.w, g.h, func(x, y int) int { return int(g.pix[y*g.w+x]) })
		if math.Hypot(got.X-want.X, got.Y-want.Y) > 0.006 {
			t.Errorf("orientation %d, tracking image: mark at %v, want %v", o, got, want)
		}
		var s scaler
		rgb, err := workingImage(&s, src, o, 640)
		if err != nil {
			t.Fatal(err)
		}
		got = centroid(rgb.Rect.Dx(), rgb.Rect.Dy(), func(x, y int) int { return int(rgb.NRGBAAt(x, y).R) })
		if math.Hypot(got.X-want.X, got.Y-want.Y) > 0.004 {
			t.Errorf("orientation %d, model image: mark at %v, want %v", o, got, want)
		}
		wantW, wantH := uprightSize(o, 640, 360)
		if rgb.Rect.Dx() != wantW || rgb.Rect.Dy() != wantH || g.w != wantW/2 || g.h != wantH/2 {
			t.Errorf("orientation %d: sizes %v and %d×%d", o, rgb.Rect, g.w, g.h)
		}
	}
}

func TestExifOrientationIsRead(t *testing.T) {
	jpg := func(big bool, v byte) []byte {
		tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, v, 0, 0, 0}
		if big {
			tiff = []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, v, 0, 0}
		}
		body := append([]byte("Exif\x00\x00"), tiff...)
		return append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(body) + 2)}, body...)
	}
	for _, big := range []bool{false, true} {
		if got := orientationOf(jpg(big, 6)); got != 6 {
			t.Errorf("big endian %v: %d", big, got)
		}
	}
	for _, b := range [][]byte{nil, {0xff, 0xd8}, jpg(false, 99), jpg(false, 6)[:20]} {
		if got := orientationOf(b); got != 1 {
			t.Errorf("%v: %d", b, got)
		}
	}
}

func TestSkinAlphaIsPlacedInStoredOrientation(t *testing.T) {
	alpha := image.NewGray(image.Rect(0, 0, 10, 10))
	for i := range alpha.Pix {
		alpha.Pix[i] = 200
	}
	place := Box{0.1, 0.2, 0.2, 0.1} // upright
	for _, o := range []int{1, 3, 6, 8} {
		f := &Faces{Orientation: o, List: []Face{{Skin: &Skin{Alpha: alpha, Place: place}}, {Hold: HoldLost}}}
		dst := image.NewGray(image.Rect(0, 0, 200, 100))
		dst.Pix[0] = 77 // is cleared
		f.SkinAlpha(dst)
		inside := storedFromUpright(o, place.Center())
		if v := dst.GrayAt(int(inside.X*200), int(inside.Y*100)).Y; v != 200 {
			t.Errorf("orientation %d: %d at the middle of the region", o, v)
		}
		n := 0
		for _, v := range dst.Pix {
			if v != 0 {
				n++
			}
		}
		if want := int(0.2 * 0.1 * 200 * 100); n < want*8/10 || n > want*13/10 {
			t.Errorf("orientation %d: %d pixels set, region is %d", o, n, want)
		}
	}
	var none *Faces
	dst := image.NewGray(image.Rect(0, 0, 4, 4))
	dst.Pix[5] = 1
	none.SkinAlpha(dst)
	if dst.Pix[5] != 0 || none.Skinned() != 0 {
		t.Error("no analysis must give an empty mask")
	}
}

func TestARetouchOnlyRecipeIsNotABypass(t *testing.T) {
	only := Recipe{Enabled: true}
	only.Beauty.Enabled, only.Beauty.Smoothing = true, 0.4
	if only.bypass() || only.colour() || only.key() == "raw" {
		t.Errorf("retouch with the Original colour: bypass %v colour %v key %s", only.bypass(), only.colour(), only.key())
	}
	off := only
	off.Enabled = false
	if !off.bypass() {
		t.Error("a disabled recipe")
	}
	// a colour recipe is keyed as before, whatever its Config.Beauty says
	colour := warm(1)
	with := colour
	with.Config.Beauty.Enabled, with.Config.Beauty.Smoothing = true, 0.4
	if colour.key() != with.key() || with.retouch() {
		t.Error("Config.Beauty changed what the live preview does")
	}
}

func TestAnnotateDrawsOnTheUprightFrame(t *testing.T) {
	var b bytes.Buffer
	src := image.NewGray(image.Rect(0, 0, 640, 360))
	for i := range src.Pix {
		src.Pix[i] = 100
	}
	if err := jpeg.Encode(&b, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	alpha := image.NewGray(image.Rect(0, 0, 8, 8))
	for i := range alpha.Pix {
		alpha.Pix[i] = 255
	}
	face := Face{Track: 2, State: TrackTracked, Box: Box{0.25, 0.25, 0.25, 0.5}, Skin: &Skin{Alpha: alpha, Place: Box{0.6, 0.4, 0.1, 0.2}}}
	for i := range face.Landmarks {
		face.Landmarks[i] = Point{0.375, 0.5}
	}
	out, err := Annotate(b.Bytes(), &Faces{Orientation: 1, List: []Face{face}}, Layers{true, true, true, true, true}, 640)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	at := func(x, y int) (int, int, int) {
		r, g, bl, _ := img.At(x, y).RGBA()
		return int(r >> 8), int(g >> 8), int(bl >> 8)
	}
	if r, g, bl := at(160, 200); !(r < 80 && g > 180 && bl > 200) {
		t.Errorf("box edge is %d,%d,%d, want the second track colour", r, g, bl)
	}
	if r, g, _ := at(416, 180); !(g > r+60) {
		t.Errorf("skin region is not tinted: %d,%d", r, g)
	}
	if r, g, bl := at(600, 330); abs(r-100) > 6 || abs(g-100) > 6 || abs(bl-100) > 6 {
		t.Errorf("elsewhere changed to %d,%d,%d", r, g, bl)
	}
	// without analysis it is just the frame, and rubbish is an error
	if _, err := Annotate(b.Bytes(), nil, Layers{}, 320); err != nil {
		t.Error(err)
	}
	if _, err := Annotate([]byte("not a jpeg"), nil, Layers{}, 320); err == nil {
		t.Error("annotated rubbish")
	}
}

func abs(v int) int { return max(v, -v) }

// BenchmarkFollow is the per-frame cost of keeping faces: reducing a 960×540
// frame and following several faces that move 6 px a frame into it.
func BenchmarkFollow(b *testing.B) {
	for _, n := range []int{1, 3, 6} {
		b.Run(fmt.Sprint(n, "faces"), func(b *testing.B) {
			faces := func(i int) []disc {
				var d []disc
				for k := 0; k < n; k++ {
					d = append(d, disc{x: 130 + float64(k)*140 + 6*math.Sin(float64(i)/4)*4, y: 270 + float64(k%2)*30, r: 55, tex: k})
				}
				return d
			}
			planes := make([]plane, 24)
			for i := range planes {
				planes[i], _, _, _ = planesOf(yuv(synth(960, 540, Point{float64(i) * 2, 0}, faces(i)...)))
			}
			s := &sequence{}
			first := newTrackedFrame(1, epoch, planes[0], 1)
			s.tr.advance(first)
			w, _ := first.size()
			k := w / 960 // the tracker works on a reduced picture
			var d []detection
			for _, f := range faces(0) {
				d = append(d, detectionOf(disc{x: f.x * k, y: f.y * k, r: f.r * k}))
			}
			s.tr.apply(first, d)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				fr := newTrackedFrame(uint64(i+2), epoch.Add(time.Duration(i+1)*33*time.Millisecond), planes[(i+1)%len(planes)], 1)
				s.tr.advance(fr)
				if i%4 == 0 { // a search result about every 130 ms
					var d []detection
					for _, f := range faces((i + 1) % len(planes)) {
						d = append(d, detectionOf(disc{x: f.x * k, y: f.y * k, r: f.r * k}))
					}
					s.tr.apply(fr, d)
				}
			}
			b.ReportMetric(float64(len(s.tr.tracks)), "tracks")
		})
	}
}
