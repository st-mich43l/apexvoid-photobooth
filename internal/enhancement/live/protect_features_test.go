package live

import (
	"image"
	"testing"
)

func fullAlpha(w, h int) *image.Gray {
	a := image.NewGray(image.Rect(0, 0, w, h))
	for i := range a.Pix {
		a.Pix[i] = 255
	}
	return a
}

// A face whose landmarks are where the tracker has them now.
func landmarked(box Box) Face {
	f := Face{Track: 1, State: TrackTracked, Box: box}
	// left eye, right eye, nose, mouth, tragions (upright, normalised)
	f.Landmarks = [6]Point{
		{box.X + 0.3*box.W, box.Y + 0.35*box.H}, {box.X + 0.7*box.W, box.Y + 0.35*box.H},
		{box.X + 0.5*box.W, box.Y + 0.55*box.H}, {box.X + 0.5*box.W, box.Y + 0.75*box.H},
		{box.X + 0.02*box.W, box.Y + 0.5*box.H}, {box.X + 0.98*box.W, box.Y + 0.5*box.H},
	}
	return f
}

func TestTheRetouchStaysOffTheFeaturesWhereTheyAreNow(t *testing.T) {
	const w, h = 400, 300
	for _, orient := range []int{1, 3, 6, 8} {
		sw, sh := w, h
		if orient == 6 || orient == 8 {
			sw, sh = h, w
		}
		face := landmarked(Box{0.25, 0.2, 0.4, 0.5})
		a := fullAlpha(sw, sh)
		protectFeatures(a, orient, face, sw, sh)
		for i, lm := range face.Landmarks {
			c := storedFromUpright(orient, lm)
			x, y := int(c.X*float64(sw)), int(c.Y*float64(sh))
			if v := a.GrayAt(x, y).Y; v != 0 {
				t.Errorf("orientation %d, landmark %d: alpha %d at its centre", orient, i, v)
			}
		}
		// far from every feature nothing changed: a corner of the picture, and a cheek
		for _, p := range []Point{{0.02, 0.02}, {0.98, 0.98}, {0.3, 0.55}} {
			s := storedFromUpright(orient, p)
			if v := a.GrayAt(int(s.X*float64(sw)), int(s.Y*float64(sh))).Y; v != 255 {
				t.Errorf("orientation %d: alpha %d away from the features at %v", orient, v, p)
			}
		}
		// the hole is the same size whichever way the frame is stored: count it in upright pixels
		holes := 0
		for _, v := range a.Pix {
			if v < 128 {
				holes++
			}
		}
		if orient == 1 {
			t.Logf("protected area at orientation 1: %d of %d pixels", holes, len(a.Pix))
		}
	}
	// the same face in the four orientations loses the same share of the picture
	count := func(orient int) float64 {
		sw, sh := w, h
		if orient == 6 || orient == 8 {
			sw, sh = h, w
		}
		a := fullAlpha(sw, sh)
		protectFeatures(a, orient, landmarked(Box{0.25, 0.2, 0.4, 0.5}), sw, sh)
		n := 0
		for _, v := range a.Pix {
			n += 255 - int(v)
		}
		return float64(n) / 255 / float64(len(a.Pix))
	}
	base := count(1)
	for _, o := range []int{3, 6, 8} {
		if g := count(o); g < base*0.9 || g > base*1.1 {
			t.Errorf("orientation %d protects %.4f of the picture, orientation 1 %.4f", o, g, base)
		}
	}
}

func TestFeaturesOnlyLowerTheAlphaAndOnlyForTrackedFaces(t *testing.T) {
	face := landmarked(Box{0.25, 0.2, 0.4, 0.5})
	half := image.NewGray(image.Rect(0, 0, 200, 150))
	for i := range half.Pix {
		half.Pix[i] = 100
	}
	protectFeatures(half, 1, face, 200, 150)
	for _, v := range half.Pix {
		if v > 100 {
			t.Fatal("the alpha went up")
		}
	}
	face.State = TrackTentative
	a := fullAlpha(200, 150)
	protectFeatures(a, 1, face, 200, 150)
	for _, v := range a.Pix {
		if v != 255 {
			t.Fatal("a face that is not tracked changed the alpha")
		}
	}
}
