//go:build embedvision && windows && amd64

package vision

import (
	"context"
	"math"
	"testing"
	"time"
)

// This exercises the packaged native runtime and the real pinned model. It is
// intentionally run only by the Windows CI job that embeds verified assets.
func TestBundledSegmenterRunsPinnedModel(t *testing.T) {
	started := time.Now()
	segmenter, err := NewBundledSegmenter(2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := segmenter.Close(); err != nil {
			t.Errorf("close segmenter: %v", err)
		}
	}()
	initDuration := time.Since(started)

	input := make([]float32, segmenterInputN)
	// A deterministic, non-uniform chart exercises RGB layout and the full
	// model path without committing a person's photograph as a test fixture.
	for y := range segmenterHeight {
		for x := range segmenterWidth {
			i := (y*segmenterWidth + x) * 3
			input[i] = float32(x)/127.5 - 1
			input[i+1] = float32(y)/127.5 - 1
			input[i+2] = float32((x+y)%256)/127.5 - 1
		}
	}
	firstStart := time.Now()
	first, err := segmenter.Run(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	firstDuration := time.Since(firstStart)
	secondStart := time.Now()
	second, err := segmenter.Run(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	secondDuration := time.Since(secondStart)
	if len(first) != segmenterOutputN || len(second) != segmenterOutputN {
		t.Fatalf("unexpected output lengths: %d and %d", len(first), len(second))
	}
	nonzero := false
	minimum, maximum := float32(math.Inf(1)), float32(math.Inf(-1))
	for i := range first {
		minimum = min(minimum, first[i])
		maximum = max(maximum, first[i])
		if first[i] != 0 {
			nonzero = true
		}
		if first[i] != second[i] {
			t.Fatalf("inference is not deterministic at output %d: %g != %g", i, first[i], second[i])
		}
	}
	if !nonzero {
		t.Fatal("model returned an entirely empty result")
	}
	t.Logf("LiteRT init %s; synthetic input inference cold %s, warm %s; raw model score range [%g, %g]", initDuration, firstDuration, secondDuration, minimum, maximum)
}

func TestBundledSegmenterRejectsInvalidInputs(t *testing.T) {
	segmenter, err := NewBundledSegmenter(1)
	if err != nil {
		t.Fatal(err)
	}
	defer segmenter.Close()
	if _, err := segmenter.Run(context.Background(), make([]float32, segmenterInputN-1)); err == nil {
		t.Fatal("accepted input with an incorrect length")
	}
	input := make([]float32, segmenterInputN)
	input[42] = 2
	if _, err := segmenter.Run(context.Background(), input); err == nil {
		t.Fatal("accepted unnormalized input")
	}
	if _, err := segmenter.Run(canceledContext(), make([]float32, segmenterInputN)); err == nil {
		t.Fatal("accepted a canceled request")
	}
}

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}
