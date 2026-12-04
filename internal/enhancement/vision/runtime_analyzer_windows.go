//go:build windows && amd64

package vision

import (
	"context"
	"errors"
	"image"
)

// RuntimeAnalyzer combines local face detection and semantic face-skin masks.
type RuntimeAnalyzer struct {
	detector  *Detector
	segmenter *Segmenter
}

func NewBundledAnalyzer(threads int) (*RuntimeAnalyzer, error) {
	detector, err := NewBundledDetector(threads)
	if err != nil {
		return nil, err
	}
	segmenter, err := NewBundledSegmenter(threads)
	if err != nil {
		_ = detector.Close()
		return nil, err
	}
	return &RuntimeAnalyzer{detector: detector, segmenter: segmenter}, nil
}

func (a *RuntimeAnalyzer) Analyze(ctx context.Context, src image.Image) (Analysis, error) {
	if a == nil || a.detector == nil || a.segmenter == nil {
		return Analysis{}, ErrUnavailable
	}
	return AnalyzeImage(ctx, src, a.detector, a.segmenter)
}

func (a *RuntimeAnalyzer) Close() error {
	if a == nil {
		return nil
	}
	var errs []error
	if a.segmenter != nil {
		errs = append(errs, a.segmenter.Close())
		a.segmenter = nil
	}
	if a.detector != nil {
		errs = append(errs, a.detector.Close())
		a.detector = nil
	}
	return errors.Join(errs...)
}
