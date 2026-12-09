//go:build !windows || !amd64

package vision

import (
	"context"
	"image"
)

// Segmenter is unavailable on platforms without the packaged PE-2 inference
// runtime. PE-1 remains available independently.
type Segmenter struct{}

func NewSegmenter(RuntimeFiles, int) (*Segmenter, error) { return nil, ErrUnavailable }

func (*Segmenter) Run(context.Context, []float32) ([]float32, error) {
	return nil, ErrUnavailable
}

func (*Segmenter) Close() error { return nil }

// Analyze is not implemented on unsupported runtime platforms.
func (*Segmenter) Analyze(context.Context, image.Image) (Analysis, error) {
	return Analysis{}, ErrUnavailable
}

type Detector struct{}

func NewDetector(RuntimeFiles, int) (*Detector, error) { return nil, ErrUnavailable }

func (*Detector) Run(context.Context, []float32) ([]float32, []float32, error) {
	return nil, nil, ErrUnavailable
}

func (*Detector) Close() error { return nil }

func NewAcceleratedSegmenter(RuntimeFiles, int) (*Segmenter, error) { return nil, ErrUnavailable }
