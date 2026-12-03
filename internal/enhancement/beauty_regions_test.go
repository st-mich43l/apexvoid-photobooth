package enhancement

import (
	"context"
	"image"
	"image/color"
	"testing"
)

func TestFaceBeautyRadiusTracksRenderedFaceHeight(t *testing.T) {
	tests := []struct {
		name string
		face image.Rectangle
		want int
	}{
		{name: "empty", face: image.Rectangle{}, want: 1},
		{name: "small face", face: image.Rect(0, 0, 80, 80), want: 1},
		{name: "medium face", face: image.Rect(0, 0, 300, 300), want: 3},
		{name: "large face clamps", face: image.Rect(0, 0, 1200, 1200), want: maxBeautyRadius},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := faceBeautyRadius(tc.face); got != tc.want {
				t.Fatalf("faceBeautyRadius(%v) = %d, want %d", tc.face, got, tc.want)
			}
		})
	}
}

func TestBeautyRadiusMapUsesSmallerRadiusForOverlappingFaces(t *testing.T) {
	bounds := image.Rect(10, 20, 510, 520)
	got := makeBeautyRegions(bounds, []image.Rectangle{
		image.Rect(10, 20, 310, 320),   // radius 3
		image.Rect(100, 100, 180, 180), // radius 1
	})
	if got := beautyRadiusAt(20, 30, got); got != 3 {
		t.Fatalf("large-face radius = %d, want 3", got)
	}
	if got := beautyRadiusAt(120, 120, got); got != 1 {
		t.Fatalf("overlapping smaller-face radius = %d, want 1", got)
	}
	if got := beautyRadiusAt(400, 400, got); got != 1 {
		t.Fatalf("outside-face radius = %d, want minimum 1", got)
	}
}

func TestApplyBeautyWithRegionsKeepsChangesInsideSkinMask(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			v := uint8(120)
			if (x+y)%2 == 0 {
				v = 130
			}
			src.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	mask := image.NewGray(src.Bounds())
	for y := 12; y < 36; y++ {
		for x := 12; x < 36; x++ {
			mask.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	cfg, ok := BeautyProfile("natural")
	if !ok {
		t.Fatal("natural profile unavailable")
	}
	got, err := ApplyBeautyWithRegions(context.Background(), src, mask, []image.Rectangle{image.Rect(8, 8, 40, 40)}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			if mask.GrayAt(x, y).Y == 0 && got.NRGBAAt(x, y) != src.NRGBAAt(x, y) {
				t.Fatalf("pixel outside skin mask changed at (%d,%d)", x, y)
			}
		}
	}
}

func TestApplyBeautyScalesSmoothingWithRenderedFaceSize(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			v := uint8(100 + (x*17+y*13)%21)
			src.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	mask := image.NewGray(src.Bounds())
	for i := range mask.Pix {
		mask.Pix[i] = 255
	}
	cfg := BeautyConfig{Enabled: true, Smoothing: 1}
	small, err := ApplyBeautyWithRegions(context.Background(), src, mask, []image.Rectangle{image.Rect(0, 0, 80, 80)}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	large, err := ApplyBeautyWithRegions(context.Background(), src, mask, []image.Rectangle{image.Rect(-130, -130, 170, 170)}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(small.Pix) == string(large.Pix) {
		t.Fatal("large rendered face did not change the smoothing neighborhood")
	}
}

func TestTexturePreservationRestoresFineDetailIndependently(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			v := uint8(120)
			if x%2 == 0 {
				v = 150
			}
			src.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	mask := image.NewGray(src.Bounds())
	for i := range mask.Pix {
		mask.Pix[i] = 255
	}
	base := BeautyConfig{Enabled: true, Smoothing: 0.8}
	withoutTexture, err := ApplyBeauty(context.Background(), src, mask, base)
	if err != nil {
		t.Fatal(err)
	}
	base.TexturePreservation = 1
	withTexture, err := ApplyBeauty(context.Background(), src, mask, base)
	if err != nil {
		t.Fatal(err)
	}
	if meanHorizontalDetail(withTexture, 8, 40) <= meanHorizontalDetail(withoutTexture, 8, 40) {
		t.Fatal("texture preservation did not restore fine detail independently of smoothing")
	}
}

func meanHorizontalDetail(img *image.NRGBA, minX, maxX int) float64 {
	var total float64
	var count int
	for y := 8; y < img.Bounds().Dy()-8; y++ {
		for x := minX; x < maxX; x++ {
			a := int(img.NRGBAAt(x, y).R)
			b := int(img.NRGBAAt(x+1, y).R)
			if b < a {
				a, b = b, a
			}
			total += float64(b - a)
			count++
		}
	}
	return total / float64(count)
}
