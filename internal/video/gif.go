package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// MaxGIFBytes is the most an encode may produce; a larger output is refused
// instead of being held in memory.
const MaxGIFBytes = 32 << 20

// GIFSpec describes the frames that Feed writes: raw RGB24, Width×Height, each
// shown for Delay. Delay should be a whole number of centiseconds (a GIF cannot
// express anything finer).
type GIFSpec struct {
	Width, Height int
	Delay         time.Duration
}

// ErrNotGIF is returned when ffmpeg finished but did not write a GIF.
var ErrNotGIF = errors.New("ffmpeg did not produce a GIF")

// EncodeGIF turns raw RGB24 frames into an endlessly looping GIF with one
// optimised palette for the whole clip (palettegen + paletteuse).
//
// feed writes the frames to the pipe it is given; the picture is read from
// ffmpeg's standard output, so no temporary file exists at any point. One
// ffmpeg process runs on one thread at below-normal priority, and it is always
// waited for: whatever happens (success, failure, ctx cancelled, timeout) the
// process is gone when this function returns.
func EncodeGIF(ctx context.Context, ffmpeg string, spec GIFSpec, timeout time.Duration, feed func(io.Writer) error) ([]byte, error) {
	if spec.Width < 2 || spec.Height < 2 || spec.Delay < 10*time.Millisecond {
		return nil, fmt.Errorf("invalid GIF specification %+v", spec)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := []string{
		"-hide_banner", "-nostdin", "-loglevel", "error",
		"-threads", "1", "-filter_threads", "1", "-filter_complex_threads", "1",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-video_size", fmt.Sprintf("%dx%d", spec.Width, spec.Height),
		"-framerate", fmt.Sprintf("1000/%d", spec.Delay.Milliseconds()), "-i", "pipe:0",
		"-filter_complex", "[0:v]split[a][b];[a]palettegen=stats_mode=full[p];[b][p]paletteuse=dither=bayer:bayer_scale=5:diff_mode=rectangle",
		"-fps_mode", "passthrough", "-loop", "0", "-f", "gif", "pipe:1",
	}
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	hideBackground(cmd)
	cmd.WaitDelay = 3 * time.Second // a pipe held open by something else cannot hold us
	var out bytes.Buffer
	var errText limited
	cmd.Stdout = &capped{w: &out, max: MaxGIFBytes}
	cmd.Stderr = &errText
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}
	fed := make(chan error, 1)
	go func() {
		ferr := feed(stdin)
		if cerr := stdin.Close(); ferr == nil {
			ferr = cerr
		}
		fed <- ferr
	}()
	feedErr := <-fed
	waitErr := cmd.Wait()
	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("ffmpeg stopped: %w", ctx.Err())
	case waitErr != nil:
		return nil, fmt.Errorf("ffmpeg: %v %s", waitErr, strings.TrimSpace(errText.String()))
	case feedErr != nil:
		return nil, fmt.Errorf("feed ffmpeg: %w", feedErr)
	case !bytes.HasPrefix(out.Bytes(), []byte("GIF8")):
		return nil, fmt.Errorf("%w: %s", ErrNotGIF, strings.TrimSpace(errText.String()))
	}
	return out.Bytes(), nil
}

// capped refuses to grow past max.
type capped struct {
	w   *bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if c.w.Len()+len(p) > c.max {
		return 0, errors.New("the output is larger than allowed")
	}
	return c.w.Write(p)
}

// limited keeps the first 2 KiB written to it (ffmpeg's error text).
type limited struct{ b bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if room := 2048 - l.b.Len(); room > 0 {
		l.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (l *limited) String() string { return l.b.String() }

// CheckGIF asks ffmpeg whether it can make the boomerang GIF: the gif encoder and the palettegen and paletteuse
// filters. A build without them returns an error that says which one is missing.
func CheckGIF(ctx context.Context, ffmpeg string) error {
	enc, err := run(ctx, ffmpeg, 10*time.Second, "-encoders")
	if err != nil {
		return fmt.Errorf("ffmpeg -encoders: %w", err)
	}
	flt, err := run(ctx, ffmpeg, 10*time.Second, "-filters")
	if err != nil {
		return fmt.Errorf("ffmpeg -filters: %w", err)
	}
	return checkGIF(enc, flt)
}

func checkGIF(encoders, filters string) error {
	// both listings are "<flags> <name> <description>"; the flags column differs between versions, so only the name is compared
	has := func(listing, name string) bool {
		for _, line := range strings.Split(listing, "\n") {
			f := strings.Fields(line)
			if len(f) >= 3 && f[1] == name {
				return true
			}
		}
		return false
	}
	var missing []string
	if !has(encoders, "gif") {
		missing = append(missing, "the gif encoder")
	}
	for _, name := range []string{"palettegen", "paletteuse"} {
		if !has(filters, name) {
			missing = append(missing, "the "+name+" filter")
		}
	}
	if len(missing) > 0 {
		return errors.New("this ffmpeg build lacks " + strings.Join(missing, ", "))
	}
	return nil
}
