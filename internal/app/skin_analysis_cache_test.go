package app

import (
	"context"
	"image"
	"image/color"
	"sync/atomic"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

type countingSkinAnalyzer struct{ calls atomic.Int32 }

func (a *countingSkinAnalyzer) Analyze(_ context.Context, src image.Image) (vision.Analysis, error) {
	a.calls.Add(1)
	mask := image.NewGray(src.Bounds())
	mask.SetGray(src.Bounds().Min.X, src.Bounds().Min.Y, color.Gray{Y: 255})
	return vision.Analysis{SkinMask: mask}, nil
}

func TestAnalyzeSkinCacheUsesSourceContentAndDimensions(t *testing.T) {
	service := &Service{visionCache: vision.NewAnalysisCache(1024)}
	analyzer := &countingSkinAnalyzer{}
	ctx := context.Background()

	first := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	if _, err := service.analyzeSkin(ctx, analyzer, "media:original-sha", first); err != nil {
		t.Fatal(err)
	}
	if _, err := service.analyzeSkin(ctx, analyzer, "media:original-sha", first); err != nil {
		t.Fatal(err)
	}
	if got := analyzer.calls.Load(); got != 1 {
		t.Fatalf("identical source analysis ran %d times; want 1", got)
	}

	// Edited-media hashes and oriented dimensions both participate in the key.
	if _, err := service.analyzeSkin(ctx, analyzer, "media:edited-sha", first); err != nil {
		t.Fatal(err)
	}
	if _, err := service.analyzeSkin(ctx, analyzer, "media:edited-sha", image.NewNRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	if got := analyzer.calls.Load(); got != 3 {
		t.Fatalf("edited or resized source reused stale analysis; analyzer ran %d times, want 3", got)
	}
}
