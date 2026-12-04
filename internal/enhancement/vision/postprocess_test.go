package vision

import (
	"math"
	"testing"
)

func TestFaceSkinConfidenceUsesStableSoftmax(t *testing.T) {
	scores := make([]float32, segmenterOutputN)
	for pixel := range segmenterPixels {
		scores[pixel*segmenterClasses+faceSkinClass] = 3
	}
	scores[0] = -1000
	confidence, err := FaceSkinConfidence(scores)
	if err != nil {
		t.Fatal(err)
	}
	want := float32(math.Exp(3) / (math.Exp(3) + 4))
	if math.Abs(float64(confidence[0]-want)) > 1e-6 {
		t.Fatalf("softmax confidence = %g, want %g", confidence[0], want)
	}
	if confidence[1] < 0 || confidence[1] > 1 {
		t.Fatalf("confidence outside [0,1]: %g", confidence[1])
	}
}

func TestFaceSkinConfidenceRejectsInvalidScores(t *testing.T) {
	if _, err := FaceSkinConfidence(nil); err == nil {
		t.Fatal("accepted wrong tensor size")
	}
	scores := make([]float32, segmenterOutputN)
	scores[7] = float32(math.NaN())
	if _, err := FaceSkinConfidence(scores); err == nil {
		t.Fatal("accepted NaN score")
	}
	scores[7] = float32(math.Inf(-1))
	if _, err := FaceSkinConfidence(scores); err == nil {
		t.Fatal("accepted an infinite score")
	}
	// large finite logits are legitimate and the softmax stays stable
	scores[7] = 5000
	got, err := FaceSkinConfidence(scores)
	if err != nil {
		t.Fatalf("rejected a large finite logit: %v", err)
	}
	for _, v := range got {
		if math.IsNaN(float64(v)) || v < 0 || v > 1 {
			t.Fatalf("unstable confidence %v", v)
		}
	}
}
