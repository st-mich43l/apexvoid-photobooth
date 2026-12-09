package vision

import (
	"context"
	"image"
	"math/rand"
	"slices"
	"testing"
)

func noise(w, h int) *image.NRGBA {
	r := rand.New(rand.NewSource(1))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.Intn(256))
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	return img
}

// The live path reads pixels directly; the models must still get exactly what
// the still path would give them.
func TestLivePreprocessingMatchesTheStillPipeline(t *testing.T) {
	img := noise(211, 157)
	for _, r := range []image.Rectangle{img.Rect, image.Rect(13, 7, 150, 150), image.Rect(100, 40, 131, 152), image.Rect(0, 0, 3, 3)} {
		want, scale, padX, padY, err := LetterboxRGB(img.SubImage(r))
		if err != nil {
			t.Fatal(err)
		}
		got, s, px, py := letterboxNRGBA(img, r)
		if !slices.Equal(got, want) || s != scale || px != padX || py != padY {
			t.Errorf("letterbox of %v differs from the still pipeline", r)
		}
		still, err := SegmenterRGB(img.SubImage(r))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(segmenterNRGBA(img, r), still) {
			t.Errorf("segmenter input of %v differs from the still pipeline", r)
		}
	}
}

type fixedSegmenter struct{ class int }

func (f fixedSegmenter) Run(context.Context, []float32) ([]float32, error) {
	out := make([]float32, segmenterPixels*segmenterClasses)
	for p := range segmenterPixels {
		out[p*segmenterClasses+f.class] = 20
	}
	return out, nil
}

func TestLiveSkinRefusesABoxWithoutSkin(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	for i := range img.Pix {
		img.Pix[i] = 180
	}
	face := Face{Bounds: image.Rect(60, 60, 140, 140)}
	for _, p := range [][2]float32{{80, 85}, {120, 85}, {100, 105}, {100, 122}, {65, 95}, {135, 95}} {
		face.Landmarks = append(face.Landmarks, Landmark{X: p[0], Y: p[1]})
	}
	m := &LiveModel{segment: fixedSegmenter{class: 0}} // background
	region, err := m.Skin(context.Background(), img, face)
	if err != nil || region.Alpha != nil || region.Support != 0 {
		t.Fatalf("background gave %+v, %v", region, err)
	}
	m = &LiveModel{segment: fixedSegmenter{class: faceSkinClass}}
	region, err = m.Skin(context.Background(), img, face)
	if err != nil || region.Alpha == nil || region.Support < 0.99 {
		t.Fatalf("skin gave %+v, %v", region, err)
	}
	if !region.Alpha.Rect.In(img.Rect) || region.Alpha.GrayAt(100, 70).Y < 200 {
		t.Errorf("forehead alpha %d in %v", region.Alpha.GrayAt(100, 70).Y, region.Alpha.Rect)
	}
	if v := region.Alpha.GrayAt(80, 85).Y; v > 40 {
		t.Errorf("the eye is not protected: alpha %d", v)
	}
}
