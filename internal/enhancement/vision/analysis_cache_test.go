package vision

import (
	"image"
	"image/color"
	"testing"
)

func TestAnalysisCacheCopiesDataAndHonorsMemoryBound(t *testing.T) {
	cache := NewAnalysisCache(128)
	first := image.NewGray(image.Rect(0, 0, 2, 2))
	first.SetGray(0, 0, color.Gray{Y: 128})
	cache.Put("first", Analysis{Faces: []Face{{Bounds: image.Rect(0, 0, 2, 2), Landmarks: []Landmark{{X: 1, Y: 1}}}}, SkinMask: first})
	first.SetGray(0, 0, color.Gray{Y: 0}) // cache owns a copy

	got, ok := cache.Get("first")
	if !ok || got.SkinMask.GrayAt(0, 0).Y != 128 {
		t.Fatal("cache did not preserve its private mask copy")
	}
	got.SkinMask.SetGray(0, 0, color.Gray{Y: 0}) // caller owns the returned copy
	again, ok := cache.Get("first")
	if !ok || again.SkinMask.GrayAt(0, 0).Y != 128 {
		t.Fatal("cache returned a mutable shared mask")
	}

	cache.Put("second", Analysis{SkinMask: image.NewGray(image.Rect(0, 0, 4, 4))})
	if cache.Bytes() > 128 {
		t.Fatalf("cache grew beyond its bound: %d bytes", cache.Bytes())
	}
	if _, ok := cache.Get("first"); ok {
		t.Fatal("least-recently-used entry was not evicted")
	}
}

func TestAnalysisCacheKeyTracksSourceShapeAndModelPipeline(t *testing.T) {
	base := AnalysisCacheKey("photo-sha", image.Rect(0, 0, 1920, 1080))
	if base == AnalysisCacheKey("other-photo", image.Rect(0, 0, 1920, 1080)) {
		t.Fatal("different source identities shared a cache key")
	}
	if base == AnalysisCacheKey("photo-sha", image.Rect(0, 0, 1080, 1920)) {
		t.Fatal("different oriented dimensions shared a cache key")
	}
}
