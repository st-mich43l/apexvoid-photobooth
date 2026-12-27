package animation

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/video"
)

// How big a GIF is made.
const (
	// ShortSide is the longest the short side of the picture may be. A smaller camera picture is never enlarged.
	ShortSide = 480
	// SmallShortSide is the size of the one second try when the first GIF is over TargetBytes.
	SmallShortSide = 360
	// TargetBytes is the size the GIF should not exceed.
	TargetBytes = 5 << 20
	// Timeout is the longest the whole encode may take.
	Timeout = 20 * time.Second
	// thumbSide is the long side of the still picture shown for the GIF.
	thumbSide = 420
)

// ErrTooFewFrames is returned when fewer than MinFrames of the clip can be used.
var ErrTooFewFrames = errors.New("too few usable frames for a GIF")

// EncodeOptions configure Encode.
type EncodeOptions struct {
	// FFmpeg is the executable (video.Locate).
	FFmpeg string
	// Look is the colour of the session's look, as the live preview applies it: the engine's own
	// compiled transform. Nil leaves the camera's colours as they are. Skin retouch and film grain are
	// not part of it.
	Look *enhancement.ColorTransform
	// Timeout (0 = the package Timeout) bounds decode, colour and both ffmpeg runs together.
	Timeout time.Duration
	Log     *slog.Logger
}

// Result is a finished GIF and what the library records about it.
type Result struct {
	GIF       []byte
	Thumb     []byte // JPEG of the frame closest to the photograph
	Width     int
	Height    int
	Frames    int           // frames in the GIF (forward and back)
	Duration  time.Duration // one loop
	ShortSide int           // 480, or 360 when the first GIF was too large
	Took      time.Duration
	Retried   bool // the 360 px try was made
	Larger    bool // the GIF is over TargetBytes even so
}

// Encode makes the boomerang GIF of a clip.
//
// The frames are decoded (EXIF orientation applied), made at most ShortSide
// pixels on the short side, given the look's colour in Go and piped to ffmpeg,
// which builds one palette for the whole clip. The clip is shown forward then
// backward, without repeating either end frame, and loops forever. A GIF over
// TargetBytes is made once more at SmallShortSide and that one is kept.
//
// A frame that cannot be decoded (or whose size differs from the others) is left
// out: nothing is padded or invented, and fewer than MinFrames left means no GIF.
func Encode(ctx context.Context, clip *Clip, o EncodeOptions) (Result, error) {
	started := time.Now()
	if o.Timeout <= 0 {
		o.Timeout = Timeout
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()

	frames, err := prepare(ctx, clip, ShortSide, o.Look)
	if err != nil {
		return Result{}, err
	}
	res, err := encode(ctx, frames, o)
	if err != nil {
		return Result{}, err
	}
	res.ShortSide = shortSide(frames[0])
	if int64(len(res.GIF)) > TargetBytes && shortSide(frames[0]) > SmallShortSide {
		smaller := make([]*image.NRGBA, len(frames))
		for i, f := range frames {
			if i > 0 && f == frames[i-1] {
				smaller[i] = smaller[i-1]
				continue
			}
			smaller[i] = toNRGBA(fitShort(f, SmallShortSide))
		}
		if again, err := encode(ctx, smaller, o); err == nil {
			again.Thumb, again.Retried, again.ShortSide = res.Thumb, true, SmallShortSide
			res = again
		} else {
			o.Log.Warn("boomerang: the 360 px try failed, the first GIF is kept", "error", err.Error())
			res.Retried = true
		}
	}
	res.Larger = int64(len(res.GIF)) > TargetBytes
	res.Took = time.Since(started)
	return res, nil
}

func encode(ctx context.Context, frames []*image.NRGBA, o EncodeOptions) (Result, error) {
	w, h := frames[0].Bounds().Dx(), frames[0].Bounds().Dy()
	order := Sequence(len(frames))
	gif, err := video.EncodeGIF(ctx, o.FFmpeg, video.GIFSpec{Width: w, Height: h, Delay: Step}, o.Timeout, func(out io.Writer) error {
		buf := make([]byte, w*h*3)
		for _, i := range order {
			packRGB(buf, frames[i])
			if _, err := out.Write(buf); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	thumb, terr := media.EncodeJPEG(media.Fit(frames[len(frames)-1], thumbSide, thumbSide), 80)
	if terr != nil {
		return Result{}, terr
	}
	return Result{GIF: gif, Thumb: thumb, Width: w, Height: h, Frames: len(order), Duration: time.Duration(len(order)) * Step}, nil
}

// prepare decodes the clip's frames, sizes them and gives them the look's colour.
// The camera's JPEGs are released as they are used.
func prepare(ctx context.Context, clip *Clip, side int, look *enhancement.ColorTransform) ([]*image.NRGBA, error) {
	out := make([]*image.NRGBA, 0, len(clip.Frames))
	var prev *image.NRGBA
	var prevAt time.Time
	var prevGen uint64
	for i, f := range clip.Frames {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if prev != nil && f.At.Equal(prevAt) && f.Gen == prevGen { // the same camera frame shown twice
			out = append(out, prev)
			continue
		}
		img, err := media.Decode(f.JPEG)
		clip.Frames[i].JPEG = nil
		if err != nil || img.Bounds().Dx() < 2 || img.Bounds().Dy() < 2 {
			continue
		}
		small := toNRGBA(fitShort(img, side))
		if len(out) > 0 && (small.Bounds().Dx() != out[0].Bounds().Dx() || small.Bounds().Dy() != out[0].Bounds().Dy()) {
			continue // a different size (another camera mode): not part of this clip
		}
		if look != nil {
			grade(small, look)
		}
		out = append(out, small)
		prev, prevAt, prevGen = small, f.At, f.Gen
	}
	if len(out) < MinFrames {
		return nil, fmt.Errorf("%w: %d of %d frames", ErrTooFewFrames, len(out), len(clip.Frames))
	}
	return out, nil
}

// fitShort scales the picture so that its short side is `side`; a picture that is smaller is not enlarged.
func fitShort(img image.Image, side int) image.Image {
	if b := img.Bounds(); b.Dx() <= b.Dy() {
		return media.Fit(img, side, 1<<20)
	}
	return media.Fit(img, 1<<20, side)
}

func shortSide(img *image.NRGBA) int { return min(img.Bounds().Dx(), img.Bounds().Dy()) }

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		return n
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(r>>8), uint8(g>>8), uint8(bl>>8), 255
		}
	}
	return out
}

// grade applies the look's colour in place.
func grade(img *image.NRGBA, t *enhancement.ColorTransform) {
	pix := img.Pix
	for y := 0; y < img.Rect.Dy(); y++ {
		row := pix[y*img.Stride : y*img.Stride+img.Rect.Dx()*4]
		for x := 0; x+3 < len(row); x += 4 {
			r, g, b := t.RGB(row[x], row[x+1], row[x+2])
			row[x], row[x+1], row[x+2] = to8(r), to8(g), to8(b)
		}
	}
}

func to8(v float64) uint8 {
	switch {
	case v <= 0:
		return 0
	case v >= 1:
		return 255
	}
	return uint8(v*255 + 0.5)
}

// packRGB copies the picture as raw RGB24.
func packRGB(dst []byte, img *image.NRGBA) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	o := 0
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < len(row); x += 4 {
			dst[o], dst[o+1], dst[o+2] = row[x], row[x+1], row[x+2]
			o += 3
		}
	}
}
