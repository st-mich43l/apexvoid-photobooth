//go:build embedffmpeg

package animation

import (
	"context"
	"fmt"
	"image/color"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/video"
)

// TestEmbeddedFFmpegMakesTheGIF runs the encoder against the FFmpeg that is built into the release executable
// (CI: Windows, -tags embedffmpeg). It proves that this FFmpeg has the gif encoder and the palettegen/paletteuse
// filters, and records what a GIF costs there. The numbers are measurements of a CI runner, not of the booth computer.
func TestEmbeddedFFmpegMakesTheGIF(t *testing.T) {
	path, err := video.Locate("")
	if err != nil {
		t.Fatalf("the built-in FFmpeg was not found: %v", err)
	}
	if !video.IsBuiltIn(path) {
		t.Fatalf("expected the FFmpeg built into this build, got %s", path)
	}
	// a 1280×960 clip with a moving picture, the size of a webcam preview
	clip := clipOf(t, MaxFrames, 1280, 960, func(i, x, y int) color.RGBA {
		if dx, dy := x-100-i*40, y-300; dx >= 0 && dx < 300 && dy >= 0 && dy < 300 {
			return color.RGBA{255, 220, 40, 255}
		}
		return color.RGBA{uint8(x * 255 / 1280), uint8(y * 255 / 960), uint8(100 + i*5), 255}
	})
	res, err := testEncode(context.Background(), clip, EncodeOptions{FFmpeg: path})
	if err != nil {
		t.Fatal(err)
	}
	g := decodeGIF(t, res.GIF)
	if len(g.Image) != 38 || g.LoopCount != 0 || g.Config.Width != 640 || g.Config.Height != 480 {
		t.Fatalf("frames %d loop %d size %dx%d", len(g.Image), g.LoopCount, g.Config.Width, g.Config.Height)
	}
	for i, d := range g.Delay {
		if d != 8 {
			t.Fatalf("frame %d delay %d, want 8 (80 ms)", i, d)
		}
	}
	t.Log(fmt.Sprintf("GIF1 built-in FFmpeg encode: %d frames %dx%d, %.2f MB, took %s (retry at 360 px: %v)",
		len(g.Image), g.Config.Width, g.Config.Height, float64(len(res.GIF))/(1<<20), res.Took.Round(10_000_000), res.Retried))
}
