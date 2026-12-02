//go:build !windows || !amd64

package vision

import (
	"context"
	"image"
)

type RuntimeAnalyzer struct{}

func NewBundledAnalyzer(int) (*RuntimeAnalyzer, error) { return nil, ErrUnavailable }
func (*RuntimeAnalyzer) Analyze(context.Context, image.Image) (Analysis, error) {
	return Analysis{}, ErrUnavailable
}
func (*RuntimeAnalyzer) Close() error { return nil }
