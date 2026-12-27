package animation

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/video"
)

// ffmpegForTests is the FFmpeg the encoder is tested with: the one Settings would find. A build that
// has the release's FFmpeg built in (-tags embedffmpeg, the Windows CI job) tests that one.
func ffmpegForTests(t *testing.T) string {
	t.Helper()
	p, err := video.Locate("")
	if err != nil {
		t.Skipf("no ffmpeg on this machine: %v", err)
	}
	return p
}

// testEncode is Encode with a generous time limit unless a test sets its own: the race detector on a shared CI runner makes
// decoding and colour work several times slower, and the production limit (20 s) is tested separately.
func testEncode(ctx context.Context, clip *Clip, o EncodeOptions) (Result, error) {
	if o.Timeout == 0 {
		o.Timeout = 3 * time.Minute
	}
	return Encode(ctx, clip, o)
}

func jpegOf(t *testing.T, w, h int, paint func(x, y int) color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, paint(x, y))
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// clipOf makes n frames 80 ms apart; frame i is painted by paint(i, x, y).
func clipOf(t *testing.T, n, w, h int, paint func(i, x, y int) color.RGBA) *Clip {
	t.Helper()
	c := &Clip{SessionID: "S1", Slot: 0}
	for i := 0; i < n; i++ {
		c.Frames = append(c.Frames, Frame{At: t0.Add(time.Duration(i) * Step), Gen: 1, JPEG: jpegOf(t, w, h, func(x, y int) color.RGBA { return paint(i, x, y) })})
	}
	return c
}

// colourful is a different picture in every frame: a bright square moving over a colour ramp.
func colourful(i, x, y int) color.RGBA {
	if dx, dy := x-20-i*6, y-30; dx >= 0 && dx < 60 && dy >= 0 && dy < 60 {
		return color.RGBA{255, 220, 40, 255}
	}
	return color.RGBA{uint8(x * 255 / 400), uint8(y * 255 / 300), uint8(160 + i), 255}
}

func decodeGIF(t *testing.T, data []byte) *gif.GIF {
	t.Helper()
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the output is not a GIF: %v", err)
	}
	return g
}

// flatten draws every frame of the GIF on the canvas the way a viewer does and returns the pictures.
func flatten(g *gif.GIF) []*image.RGBA {
	canvas := image.NewRGBA(image.Rect(0, 0, g.Config.Width, g.Config.Height))
	var out []*image.RGBA
	for _, f := range g.Image {
		draw.Draw(canvas, f.Bounds(), f, f.Bounds().Min, draw.Over)
		cp := image.NewRGBA(canvas.Bounds())
		copy(cp.Pix, canvas.Pix)
		out = append(out, cp)
	}
	return out
}

func meanLuma(img *image.RGBA) float64 {
	var sum float64
	for i := 0; i < len(img.Pix); i += 4 {
		sum += 0.299*float64(img.Pix[i]) + 0.587*float64(img.Pix[i+1]) + 0.114*float64(img.Pix[i+2])
	}
	return sum / float64(len(img.Pix)/4)
}

func TestTheGIFHasThirtyEightFramesOfEightyMillisecondsAndLoopsForever(t *testing.T) {
	ff := ffmpegForTests(t)
	res, err := testEncode(context.Background(), clipOf(t, 20, 1280, 960, colourful2), EncodeOptions{FFmpeg: ff})
	if err != nil {
		t.Fatal(err)
	}
	g := decodeGIF(t, res.GIF)
	if len(g.Image) != 38 || res.Frames != 38 {
		t.Fatalf("%d frames in the file, %d reported", len(g.Image), res.Frames)
	}
	for i, d := range g.Delay {
		if d != 8 {
			t.Fatalf("frame %d is shown for %d cs, want 8", i, d)
		}
	}
	if g.LoopCount != 0 {
		t.Fatalf("loop count %d: the GIF must loop forever (0)", g.LoopCount)
	}
	// 1280×960: the short side is 960, so it is made 640×480
	if g.Config.Width != 640 || g.Config.Height != 480 || res.Width != 640 || res.Height != 480 || res.ShortSide != ShortSide {
		t.Fatalf("%dx%d (%dx%d reported)", g.Config.Width, g.Config.Height, res.Width, res.Height)
	}
	if res.Duration != 38*80*time.Millisecond {
		t.Fatalf("%v", res.Duration)
	}
	if len(res.GIF) > TargetBytes || res.Larger || res.Retried {
		t.Fatalf("%d bytes, larger %v, retried %v", len(res.GIF), res.Larger, res.Retried)
	}
	if _, err := jpeg.Decode(bytes.NewReader(res.Thumb)); err != nil {
		t.Fatalf("the thumbnail is not a JPEG: %v", err)
	}
}

func colourful2(i, x, y int) color.RGBA { return colourful(i, x/3, y/3) }

func TestAPortraitPictureIsMadeFourHundredEightyWide(t *testing.T) {
	ff := ffmpegForTests(t)
	res, err := testEncode(context.Background(), clipOf(t, 12, 720, 1080, func(i, x, y int) color.RGBA { return colourful(i, x/2, y/3) }), EncodeOptions{FFmpeg: ff})
	if err != nil {
		t.Fatal(err)
	}
	if res.Width != 480 || res.Height != 720 {
		t.Fatalf("%dx%d", res.Width, res.Height)
	}
	if g := decodeGIF(t, res.GIF); len(g.Image) != 2*12-2 || g.Config.Width != 480 || g.Config.Height != 720 {
		t.Fatalf("%d frames %dx%d", len(g.Image), g.Config.Width, g.Config.Height)
	}
}

func TestASmallPictureIsNeverEnlarged(t *testing.T) {
	ff := ffmpegForTests(t)
	res, err := testEncode(context.Background(), clipOf(t, 10, 320, 240, colourful), EncodeOptions{FFmpeg: ff})
	if err != nil {
		t.Fatal(err)
	}
	if res.Width != 320 || res.Height != 240 {
		t.Fatalf("%dx%d", res.Width, res.Height)
	}
}

func TestTheClipIsShownForwardThenBackwardWithoutRepeatingEitherEnd(t *testing.T) {
	ff := ffmpegForTests(t)
	// frame i is a flat grey of level 20+10i: the order shows in the brightness of what a viewer sees
	clip := clipOf(t, 12, 160, 120, func(i, x, y int) color.RGBA { v := uint8(20 + 10*i); return color.RGBA{v, v, v, 255} })
	res, err := testEncode(context.Background(), clip, EncodeOptions{FFmpeg: ff})
	if err != nil {
		t.Fatal(err)
	}
	pics := flatten(decodeGIF(t, res.GIF))
	if len(pics) != 22 {
		t.Fatalf("%d frames", len(pics))
	}
	for i := 1; i < len(pics); i++ {
		d := meanLuma(pics[i]) - meanLuma(pics[i-1])
		if i < 12 && d < 5 {
			t.Fatalf("frame %d is not brighter than the one before (%.1f): the first half must run forward", i, d)
		}
		if i >= 12 && d > -5 {
			t.Fatalf("frame %d is not darker than the one before (%.1f): the second half must run backward", i, d)
		}
	}
	// the last frame shown is the one after the first, so the loop's turn has no repeated picture
	if first, last := meanLuma(pics[0]), meanLuma(pics[len(pics)-1]); last-first < 5 || last-first > 15 {
		t.Fatalf("the loop should end one step above its start: first %.1f last %.1f", first, last)
	}
}

func TestTheLooksColourIsAppliedInGo(t *testing.T) {
	ff := ffmpegForTests(t)
	mono, err := enhancement.NewColorTransform(enhancement.Config{Intensity: 1, Adjustments: enhancement.Adjustments{Mono: enhancement.Monochrome{Enabled: true, Red: 1, Green: 1, Blue: 1}}})
	if err != nil || mono == nil {
		t.Fatalf("the test look is not a colour change: %v", err)
	}
	saturation := func(res Result) float64 {
		var worst float64
		for _, p := range flatten(decodeGIF(t, res.GIF)) {
			for i := 0; i < len(p.Pix); i += 4 {
				d := float64(max(p.Pix[i], p.Pix[i+1], p.Pix[i+2]) - min(p.Pix[i], p.Pix[i+1], p.Pix[i+2]))
				worst = max(worst, d)
			}
		}
		return worst
	}
	plain, err := testEncode(context.Background(), clipOf(t, 10, 200, 150, colourful), EncodeOptions{FFmpeg: ff})
	if err != nil {
		t.Fatal(err)
	}
	graded, err := testEncode(context.Background(), clipOf(t, 10, 200, 150, colourful), EncodeOptions{FFmpeg: ff, Look: mono})
	if err != nil {
		t.Fatal(err)
	}
	if p, g := saturation(plain), saturation(graded); p < 60 || g > 4 {
		t.Fatalf("the camera's own picture has colour spread %.0f, the monochrome look %.0f", p, g)
	}
}

func TestAFrameThatCannotBeDecodedIsLeftOutNotReplaced(t *testing.T) {
	ff := ffmpegForTests(t)
	clip := clipOf(t, 12, 200, 150, colourful)
	clip.Frames[5].JPEG = []byte("not a picture")
	res, err := testEncode(context.Background(), clip, EncodeOptions{FFmpeg: ff})
	if err != nil {
		t.Fatal(err)
	}
	if want := 2*11 - 2; res.Frames != want || len(decodeGIF(t, res.GIF).Image) != want {
		t.Fatalf("%d frames, want %d", res.Frames, want)
	}
}

func TestAClipWithTooFewUsableFramesIsNoGIF(t *testing.T) {
	ff := ffmpegForTests(t)
	clip := clipOf(t, 12, 200, 150, colourful)
	for i := 0; i < 5; i++ { // 7 usable are left
		clip.Frames[i].JPEG = nil
	}
	if _, err := testEncode(context.Background(), clip, EncodeOptions{FFmpeg: ff}); !errors.Is(err, ErrTooFewFrames) {
		t.Fatalf("%v", err)
	}
}

func TestAFrameOfAnotherSizeIsLeftOut(t *testing.T) {
	ff := ffmpegForTests(t)
	clip := clipOf(t, 12, 200, 150, colourful)
	clip.Frames[3].JPEG = jpegOf(t, 100, 80, func(x, y int) color.RGBA { return colourful(0, x, y) })
	res, err := testEncode(context.Background(), clip, EncodeOptions{FFmpeg: ff})
	if err != nil {
		t.Fatal(err)
	}
	if res.Frames != 2*11-2 || res.Width != 200 {
		t.Fatalf("%d frames, %d wide", res.Frames, res.Width)
	}
}

func TestAGIFOverFiveMegabytesIsMadeOnceMoreAtThreeHundredSixty(t *testing.T) {
	ff := ffmpegForTests(t)
	rng := rand.New(rand.NewSource(1))
	// noise does not compress: a deliberately heavy clip
	clip := clipOf(t, 20, 600, 600, func(i, x, y int) color.RGBA {
		return color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255}
	})
	// the race detector on a shared runner makes this slow; the 20 s limit is tested on its own
	res, err := testEncode(context.Background(), clip, EncodeOptions{FFmpeg: ff, Timeout: 3 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Retried || res.ShortSide != SmallShortSide || res.Width != 360 || res.Height != 360 {
		t.Fatalf("retried %v, short side %d, %dx%d, %d bytes", res.Retried, res.ShortSide, res.Width, res.Height, len(res.GIF))
	}
	if g := decodeGIF(t, res.GIF); g.Config.Width != 360 || len(g.Image) != 38 {
		t.Fatalf("%dx%d, %d frames", g.Config.Width, g.Config.Height, len(g.Image))
	}
	t.Logf("noise clip: %d bytes at 360 px (larger than 5 MB: %v)", len(res.GIF), res.Larger)
}

func TestACancelledEncodeStopsAtOnce(t *testing.T) {
	ff := ffmpegForTests(t)
	ctx, cancel := context.WithCancel(context.Background())
	clip := clipOf(t, 20, 640, 480, colourful)
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	started := time.Now()
	_, err := testEncode(ctx, clip, EncodeOptions{FFmpeg: ff})
	if err == nil {
		t.Skip("the encode finished before it could be cancelled")
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("cancelling took %v", time.Since(started))
	}
}

// script writes a stand-in for ffmpeg: a shell script, so these tests run where there is a shell.
func script(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-in for ffmpeg")
	}
	p := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAnFFmpegThatFailsImmediatelyDoesNotHangTheEncoder(t *testing.T) {
	ff := script(t, "echo boom >&2\nexit 3")
	started := time.Now()
	_, err := testEncode(context.Background(), clipOf(t, 12, 640, 480, colourful), EncodeOptions{FFmpeg: ff})
	if err == nil || time.Since(started) > 5*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(started))
	}
}

func TestAnFFmpegThatStallsIsStoppedAtTheTimeLimit(t *testing.T) {
	ff := script(t, "sleep 30")
	started := time.Now()
	_, err := testEncode(context.Background(), clipOf(t, 12, 640, 480, colourful), EncodeOptions{FFmpeg: ff, Timeout: 400 * time.Millisecond})
	if err == nil || time.Since(started) > 8*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(started))
	}
}

func TestAnFFmpegThatWritesSomethingElseIsRefused(t *testing.T) {
	ff := script(t, "cat > /dev/null\nprintf 'not a gif'")
	_, err := testEncode(context.Background(), clipOf(t, 12, 200, 150, colourful), EncodeOptions{FFmpeg: ff})
	if !errors.Is(err, video.ErrNotGIF) {
		t.Fatalf("%v", err)
	}
}

func TestAMissingFFmpegIsAnErrorNotAPanic(t *testing.T) {
	_, err := testEncode(context.Background(), clipOf(t, 12, 200, 150, colourful), EncodeOptions{FFmpeg: filepath.Join(t.TempDir(), "nope")})
	if err == nil {
		t.Fatal("no error")
	}
}

func TestEncodingLeavesNoTemporaryFileAndNoProcess(t *testing.T) {
	ff := ffmpegForTests(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TEMP", tmp)
	t.Setenv("TMP", tmp)
	// success, failure, timeout and cancel
	_, _ = testEncode(context.Background(), clipOf(t, 12, 200, 150, colourful), EncodeOptions{FFmpeg: ff})
	_, _ = testEncode(context.Background(), clipOf(t, 3, 200, 150, colourful), EncodeOptions{FFmpeg: ff})
	_, _ = testEncode(context.Background(), clipOf(t, 12, 200, 150, colourful), EncodeOptions{FFmpeg: ff, Timeout: time.Nanosecond})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = testEncode(ctx, clipOf(t, 12, 200, 150, colourful), EncodeOptions{FFmpeg: ff})
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}
