package vision

import (
	"errors"
	"math"
)

const (
	faceSkinClass   = 3
	segmenterPixels = segmenterWidth * segmenterHeight
)

// FaceSkinConfidence converts the pinned model's interleaved per-class scores
// to stable softmax confidence for the face-skin class. The model card's
// probability tensor describes MediaPipe's post-processed result; the bare
// TFLite model returns scores, so callers must not use them as mask alpha
// directly. Output is row-major at 256×256 and in [0,1].
func FaceSkinConfidence(scores []float32) ([]float32, error) {
	if len(scores) != segmenterPixels*segmenterClasses {
		return nil, errors.New("vision: invalid segmentation score tensor length")
	}
	confidence := make([]float32, segmenterPixels)
	for pixel := range segmenterPixels {
		start := pixel * segmenterClasses
		maximum := float64(scores[start])
		if !finite(maximum) {
			return nil, errors.New("vision: invalid segmentation score")
		}
		for class := 1; class < segmenterClasses; class++ {
			score := float64(scores[start+class])
			if !finite(score) {
				return nil, errors.New("vision: invalid segmentation score")
			}
			maximum = math.Max(maximum, score)
		}
		var denominator float64
		for class := 0; class < segmenterClasses; class++ {
			denominator += math.Exp(float64(scores[start+class]) - maximum)
		}
		confidence[pixel] = float32(math.Exp(float64(scores[start+faceSkinClass])-maximum) / denominator)
	}
	return confidence, nil
}

// finite reports a usable model value. Large finite logits are legitimate (the
// softmax is computed stably); only NaN and infinities mean a broken run.
func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func validScore(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && math.Abs(value) <= 1000
}
