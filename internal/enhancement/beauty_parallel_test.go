package enhancement

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"testing"
)

// beautyFixture is a deterministic textured picture with a soft elliptical skin
// mask over two "faces" of different size, plus rows with no skin at all.
func beautyFixture(w, h int) (*image.NRGBA, *image.Gray, []image.Rectangle) {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	state := uint32(12345)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			state = state*1664525 + 1013904223
			n := int(state>>24) - 128
			clamp := func(v int) uint8 { return uint8(max(0, min(255, v))) }
			img.SetNRGBA(x, y, color.NRGBA{R: clamp(150 + x*80/w + n/6), G: clamp(110 + y*60/h + n/7), B: clamp(95 + n/8), A: 255})
		}
	}
	faces := []image.Rectangle{image.Rect(w/10, h/8, w/2, h*6/10), image.Rect(w*6/10, h/4, w*8/10, h/2)}
	mask := image.NewGray(img.Bounds())
	for _, f := range faces {
		cx, cy := float64(f.Min.X+f.Max.X)/2, float64(f.Min.Y+f.Max.Y)/2
		for y := f.Min.Y; y < f.Max.Y; y++ {
			for x := f.Min.X; x < f.Max.X; x++ {
				dx, dy := (float64(x)-cx)/(float64(f.Dx())/2), (float64(y)-cy)/(float64(f.Dy())/2)
				if d := dx*dx + dy*dy; d < 1 {
					mask.SetGray(x, y, color.Gray{Y: uint8(min(255, (1-d)*400))})
				}
			}
		}
	}
	return img, mask, faces
}

// The expected value was produced by the single-threaded pass before it was
// split across workers. A change here is a change of the printed pixels and
// needs a new ProcessingVersion.
const beautyFixtureSHA256 = "866c2ded00dd0e8c0bfbd636a7e34cfc51cdd90f49a2f03f0ca582c4f428e21e"

func TestBeautyPixelsAreUnchanged(t *testing.T) {
	img, mask, faces := beautyFixture(640, 800)
	cfg, _ := BeautyProfile("soft")
	cfg.Illumination = 0.4
	out, err := ApplyBeautyWithRegions(context.Background(), img, mask, faces, cfg)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out.Pix)
	if got := hex.EncodeToString(sum[:]); got != beautyFixtureSHA256 {
		t.Fatalf("beauty pixels changed: %s", got)
	}
}

func TestBeautyWorkersDoNotChangePixelsAndStopWhenCancelled(t *testing.T) {
	img, mask, faces := beautyFixture(311, 457)
	cfg, _ := BeautyProfile("studio")
	one, err := applyBeauty(context.Background(), img, mask, faces, cfg, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, workers := range []int{2, 3, 7, 64} {
		many, err := applyBeauty(context.Background(), img, mask, faces, cfg, workers)
		if err != nil || !bytes.Equal(one.Pix, many.Pix) {
			t.Fatalf("%d workers: err=%v, pixels differ=%v", workers, err, err == nil)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out, err := applyBeauty(ctx, img, mask, faces, cfg, 4); !errors.Is(err, context.Canceled) || out != nil {
		t.Fatalf("cancelled pass returned %v, %v", out != nil, err)
	}
}
