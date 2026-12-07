// Package enhancement is the native photographic colour-grading engine (PE-1).
//
// It is pure Go and CPU only: no cgo, GPU, network, Wails, SQLite or camera
// code. The engine never modifies its input image; every call returns a new
// image, or the input itself when the configuration is an identity (Original
// mode, intensity 0, or a neutral recipe), which is an exact bypass.
//
// See docs/PHOTO_ENHANCEMENT.md for the processing order and colour-space
// assumptions.
package enhancement

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

var (
	ErrInvalidImage    = errors.New("enhancement: the image has no pixels")
	ErrTooLarge        = errors.New("enhancement: the image exceeds the pixel limit")
	ErrSkinMaskMissing = errors.New("enhancement: skin enhancement requires a facial skin mask")
	ErrLUTMissing      = errors.New("enhancement: the LUT of this style is not available")
)

// Limits.
const (
	DefaultMaxPixels = 64_000_000 // larger than any supported camera (Canon R100: 24 MP)
	MaxSide          = 16384
	rowsPerChunk     = 16
)

// Options configure an Engine.
type Options struct {
	Workers       int // goroutines per image (0 = min(CPUs, 4))
	MaxConcurrent int // images processed at once (0 = 2); further requests wait
	MaxPixels     int // 0 = DefaultMaxPixels
}

// Engine is safe for concurrent use. Its goroutine use is bounded by
// MaxConcurrent × Workers.
type Engine struct {
	workers   int
	maxPixels int
	sem       chan struct{}
}

// New creates an engine.
func New(o Options) *Engine {
	if o.Workers <= 0 {
		o.Workers = min(runtime.NumCPU(), 4)
	}
	if o.MaxConcurrent <= 0 {
		o.MaxConcurrent = 2
	}
	if o.MaxPixels <= 0 {
		o.MaxPixels = DefaultMaxPixels
	}
	return &Engine{workers: o.Workers, maxPixels: o.MaxPixels, sem: make(chan struct{}, o.MaxConcurrent)}
}

// Process applies cfg to src. The result is an *image.NRGBA with the same size
// (origin at 0,0), or src itself when cfg is an identity. It honours ctx while
// waiting for a slot and between row bands.
func (e *Engine) Process(ctx context.Context, src image.Image, cfg Config) (image.Image, error) {
	return e.ProcessWithSkin(ctx, src, cfg, nil)
}

// ProcessWithSkin applies skin enhancement before the established PE-1 grade.
// The mask is ephemeral output from vision.Analyzer and is never persisted.
func (e *Engine) ProcessWithSkin(ctx context.Context, src image.Image, cfg Config, skinMask *image.Gray) (image.Image, error) {
	return e.ProcessWithSkinRegions(ctx, src, cfg, skinMask, nil)
}

// ProcessWithSkinRegions applies skin enhancement using face regions in src's
// coordinate space to scale smoothing. A nil region list preserves the
// minimum-radius behavior of ProcessWithSkin.
func (e *Engine) ProcessWithSkinRegions(ctx context.Context, src image.Image, cfg Config, skinMask *image.Gray, faceRegions []image.Rectangle) (image.Image, error) {
	if src == nil {
		return nil, ErrInvalidImage
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, ErrInvalidImage
	}
	if b.Dx() > MaxSide || b.Dy() > MaxSide || b.Dx()*b.Dy() > e.maxPixels {
		return nil, ErrTooLarge
	}
	if cfg.IsIdentity() {
		return src, nil
	}
	if cfg.Beauty.Enabled {
		if skinMask == nil {
			return nil, ErrSkinMaskMissing
		}
		if skinMask.Bounds().Dx() != b.Dx() || skinMask.Bounds().Dy() != b.Dy() {
			return nil, errors.New("enhancement: skin mask dimensions do not match the source")
		}
		// The skin pass takes a processing slot like the colour pass, so previews
		// and printing together stay within the engine's concurrency limit.
		select {
		case e.sem <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		beautified, err := applyBeauty(ctx, src, skinMask, faceRegions, cfg.Beauty, e.workers)
		<-e.sem
		if err != nil {
			return nil, err
		}
		// Do not run the PE-1 pixel pipeline for a neutral recipe. Even its
		// identity transform round-trips through floating-point color math and
		// can change unmasked pixels by a channel value, violating PE-2's mask
		// confinement when the selected style is Original.
		if cfg.Intensity <= 0 || (cfg.Adjustments.IsZero() && (cfg.LUT == nil || cfg.LUT.Amount <= 0)) {
			return beautified, nil
		}
		src = beautified
		b = src.Bounds()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := compile(cfg)
	if err != nil {
		return nil, err
	}
	select {
	case e.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-e.sem }()

	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	cell := math.Max(1, p.grainSize*float64(min(w, h))/1600)
	read := rowReader(src)
	var next atomic.Int64
	var failed atomic.Bool
	var wg sync.WaitGroup
	chunks := (h + rowsPerChunk - 1) / rowsPerChunk
	workers := min(e.workers, chunks)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			row := make([]uint8, 4*w)
			for {
				c := int(next.Add(1) - 1)
				if c >= chunks || failed.Load() {
					return
				}
				if ctx.Err() != nil {
					failed.Store(true)
					return
				}
				for y := c * rowsPerChunk; y < min(h, (c+1)*rowsPerChunk); y++ {
					read(row, b.Min.Y+y)
					out := dst.Pix[y*dst.Stride : y*dst.Stride+4*w]
					for x := 0; x < w; x++ {
						i := 4 * x
						r, g, bl := p.pixel(row[i], row[i+1], row[i+2], x, y, cell)
						if p.protectSkin && skinMask != nil {
							alpha := float64(skinMask.GrayAt(skinMask.Bounds().Min.X+x, skinMask.Bounds().Min.Y+y).Y) / 255 * 0.35
							r = uint8(float64(r)*(1-alpha) + float64(row[i])*alpha + 0.5)
							g = uint8(float64(g)*(1-alpha) + float64(row[i+1])*alpha + 0.5)
							bl = uint8(float64(bl)*(1-alpha) + float64(row[i+2])*alpha + 0.5)
						}
						out[i], out[i+1], out[i+2] = r, g, bl
						out[i+3] = row[i+3]
					}
				}
			}
		}()
	}
	wg.Wait()
	if failed.Load() {
		return nil, ctx.Err()
	}
	return dst, nil
}

// rowReader returns a function that fills buf (4*width bytes, non-premultiplied
// RGBA) with row y of src. JPEG (YCbCr), NRGBA, RGBA and Gray are read directly.
func rowReader(src image.Image) func(buf []uint8, y int) {
	b := src.Bounds()
	switch s := src.(type) {
	case *image.YCbCr:
		return func(buf []uint8, y int) {
			for x := b.Min.X; x < b.Max.X; x++ {
				yi, ci := s.YOffset(x, y), s.COffset(x, y)
				r, g, bl := color.YCbCrToRGB(s.Y[yi], s.Cb[ci], s.Cr[ci])
				i := 4 * (x - b.Min.X)
				buf[i], buf[i+1], buf[i+2], buf[i+3] = r, g, bl, 255
			}
		}
	case *image.NRGBA:
		return func(buf []uint8, y int) {
			o := s.PixOffset(b.Min.X, y)
			copy(buf, s.Pix[o:o+len(buf)])
		}
	case *image.RGBA:
		return func(buf []uint8, y int) {
			o := s.PixOffset(b.Min.X, y)
			for i := 0; i < len(buf); i += 4 {
				r, g, bl, a := s.Pix[o+i], s.Pix[o+i+1], s.Pix[o+i+2], s.Pix[o+i+3]
				if a != 255 && a != 0 { // un-premultiply
					r, g, bl = uint8(uint32(r)*255/uint32(a)), uint8(uint32(g)*255/uint32(a)), uint8(uint32(bl)*255/uint32(a))
				}
				buf[i], buf[i+1], buf[i+2], buf[i+3] = r, g, bl, a
			}
		}
	case *image.Gray:
		return func(buf []uint8, y int) {
			o := s.PixOffset(b.Min.X, y)
			for x := 0; x < b.Dx(); x++ {
				v := s.Pix[o+x]
				buf[4*x], buf[4*x+1], buf[4*x+2], buf[4*x+3] = v, v, v, 255
			}
		}
	}
	return func(buf []uint8, y int) {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			i := 4 * (x - b.Min.X)
			buf[i], buf[i+1], buf[i+2], buf[i+3] = c.R, c.G, c.B, c.A
		}
	}
}
