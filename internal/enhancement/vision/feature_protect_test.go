package vision

import (
	"image"
	"image/color"
	"testing"
)

func skinImage() (*image.NRGBA, Face, []float32) {
	img := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	bg := color.NRGBA{R: 40, G: 90, B: 50, A: 255}
	skin := color.NRGBA{R: 224, G: 172, B: 150, A: 255}
	for y := 0; y < 400; y++ {
		for x := 0; x < 400; x++ {
			if x >= 70 && x < 330 && y >= 60 && y < 340 {
				img.SetNRGBA(x, y, skin)
			} else {
				img.SetNRGBA(x, y, bg)
			}
		}
	}
	paint := func(r image.Rectangle, c color.NRGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	paint(image.Rect(120, 128, 190, 142), color.NRGBA{R: 45, G: 32, B: 28, A: 255})    // eyebrow
	paint(image.Rect(110, 296, 290, 326), color.NRGBA{R: 60, G: 40, B: 34, A: 255})    // beard
	paint(image.Rect(86, 210, 112, 236), color.NRGBA{R: 196, G: 70, B: 84, A: 255})    // lipstick-red makeup
	paint(image.Rect(262, 210, 288, 236), color.NRGBA{R: 252, G: 252, B: 250, A: 255}) // specular / teeth
	paint(image.Rect(120, 160, 280, 168), color.NRGBA{R: 20, G: 20, B: 20, A: 255})    // glasses frame bar
	face := Face{Bounds: image.Rect(90, 90, 310, 330), Confidence: 0.9, Landmarks: []Landmark{
		{X: 150, Y: 190}, {X: 250, Y: 190}, {X: 200, Y: 235}, {X: 200, Y: 285}, {X: 96, Y: 215}, {X: 304, Y: 215},
	}}
	conf := make([]float32, segmenterPixels)
	for i := range conf {
		conf[i] = 1
	}
	return img, face, conf
}

func TestFeatureProtectionRemovesBrowsBeardFramesMakeupAndGlare(t *testing.T) {
	img, face, conf := skinImage()
	mask := image.NewGray(img.Bounds())
	if err := refineFaceMask(mask, img, img.Bounds(), face, conf); err != nil {
		t.Fatal(err)
	}
	at := func(x, y int) uint8 { return mask.GrayAt(x, y).Y }
	if got := at(130, 255); got < 235 {
		t.Fatalf("plain cheek skin must be fully retouched, alpha=%d", got)
	}
	for name, p := range map[string]image.Point{
		"eyebrow": {155, 135}, "beard": {200, 311}, "red makeup": {99, 223}, "glare/teeth": {275, 223}, "glasses frame": {200, 164},
	} {
		if got := at(p.X, p.Y); got > 40 {
			t.Errorf("%s at %v must be protected, alpha=%d", name, p, got)
		}
	}
	if got := at(10, 10); got != 0 {
		t.Fatalf("background alpha = %d", got)
	}
	// keypoint safeguards still hold, softly: pupils / mouth centre
	if got := at(150, 190); got > 30 {
		t.Fatalf("eye region alpha = %d", got)
	}
	if got := at(200, 285); got > 30 {
		t.Fatalf("mouth region alpha = %d", got)
	}
}

func TestFeatureMaskHasNoHardSeamsOrDiscEdges(t *testing.T) {
	img, face, conf := skinImage()
	mask := image.NewGray(img.Bounds())
	if err := refineFaceMask(mask, img, img.Bounds(), face, conf); err != nil {
		t.Fatal(err)
	}
	// Walk every row and column: the alpha may not jump by more than a quarter of
	// its range between neighbours (the detector box and the keypoint discs used
	// to produce 255 -> 0 steps).
	worst := 0
	for y := 0; y < 400; y++ {
		for x := 1; x < 400; x++ {
			worst = max(worst, abs(int(mask.GrayAt(x, y).Y)-int(mask.GrayAt(x-1, y).Y)))
		}
	}
	for x := 0; x < 400; x++ {
		for y := 1; y < 400; y++ {
			worst = max(worst, abs(int(mask.GrayAt(x, y).Y)-int(mask.GrayAt(x, y-1).Y)))
		}
	}
	// The synthetic features themselves are hard edges in the source, so a modest
	// step at those is expected; a step of more than 90/255 anywhere is a seam.
	if worst > 90 {
		t.Fatalf("mask has a hard edge: largest neighbour step = %d", worst)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestFeatureProtectionUsesTheFaceOwnSkinTone(t *testing.T) {
	// The same relative features on a dark complexion: skin is plain luminance 70,
	// the brow is much darker; a fixed absolute threshold would protect all of it.
	img, face, conf := skinImage()
	dark := color.NRGBA{R: 96, G: 62, B: 48, A: 255}
	for y := 60; y < 340; y++ {
		for x := 70; x < 330; x++ {
			if img.NRGBAAt(x, y).R > 150 {
				img.SetNRGBA(x, y, dark)
			}
		}
	}
	for y := 128; y < 142; y++ {
		for x := 120; x < 190; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 14, B: 12, A: 255})
		}
	}
	mask := image.NewGray(img.Bounds())
	if err := refineFaceMask(mask, img, img.Bounds(), face, conf); err != nil {
		t.Fatal(err)
	}
	if got := mask.GrayAt(130, 255).Y; got < 235 {
		t.Fatalf("dark skin must still be retouched, alpha=%d", got)
	}
	if got := mask.GrayAt(155, 135).Y; got > 40 {
		t.Fatalf("the brow on dark skin must be protected, alpha=%d", got)
	}
}

func TestFeatureProtectionFallsBackToConfidenceWithoutASkinModel(t *testing.T) {
	img, face, conf := skinImage()
	for i := range conf { // the segmenter is nowhere confident enough to model skin
		conf[i] = 0.6
	}
	mask := image.NewGray(img.Bounds())
	if err := refineFaceMask(mask, img, img.Bounds(), face, conf); err != nil {
		t.Fatal(err)
	}
	if got := mask.GrayAt(130, 255).Y; got < 130 || got > 175 {
		t.Fatalf("unmodelled skin should follow the confidence (~153), alpha=%d", got)
	}
}

func TestFaceMasksAcrossFacesKeepTheLargestAlpha(t *testing.T) {
	img, face, conf := skinImage()
	mask := image.NewGray(img.Bounds())
	_ = refineFaceMask(mask, img, img.Bounds(), face, conf)
	before := mask.GrayAt(150, 215).Y
	other := face
	other.Landmarks = []Landmark{{X: 150, Y: 215}, {X: 250, Y: 215}, {X: 200, Y: 235}, {X: 200, Y: 285}, {X: 96, Y: 215}, {X: 304, Y: 215}}
	_ = refineFaceMask(mask, img, img.Bounds(), other, conf) // its eye hole is at (150,215)
	if mask.GrayAt(150, 215).Y != before {
		t.Fatal("a later face must never reduce what an earlier face already allowed")
	}
}

func TestRefineRejectsInvalidInputs(t *testing.T) {
	img, face, _ := skinImage()
	mask := image.NewGray(img.Bounds())
	if err := refineFaceMask(mask, img, img.Bounds(), face, make([]float32, 5)); err == nil {
		t.Fatal("accepted a confidence grid of the wrong size")
	}
	if err := refineFaceMask(mask, img, img.Bounds(), Face{}, nil); err != nil {
		t.Fatalf("an empty face is ignored, got %v", err)
	}
}
