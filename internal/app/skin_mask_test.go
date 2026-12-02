package app

import (
	"image"
	"image/color"
	"testing"
)

func TestResizeSkinMaskPreservesBoundsAndSoftConfidence(t *testing.T) {
	src := image.NewGray(image.Rect(10, 20, 12, 22))
	src.SetGray(10, 20, color.Gray{Y: 0})
	src.SetGray(11, 20, color.Gray{Y: 255})
	src.SetGray(10, 21, color.Gray{Y: 0})
	src.SetGray(11, 21, color.Gray{Y: 255})

	got := resizeSkinMask(src, 4, 4)
	if got.Bounds() != image.Rect(0, 0, 4, 4) {
		t.Fatalf("bounds = %v, want (0,0)-(4,4)", got.Bounds())
	}
	if got.GrayAt(0, 1).Y != 0 || got.GrayAt(3, 1).Y != 255 {
		t.Fatalf("resized mask lost its endpoints: left=%d right=%d", got.GrayAt(0, 1).Y, got.GrayAt(3, 1).Y)
	}
	if mid := got.GrayAt(1, 1).Y; mid == 0 || mid == 255 {
		t.Fatalf("soft boundary confidence = %d, want an intermediate value", mid)
	}
}
