package app

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

type visionSelfTestReport struct {
	OK                   bool   `json:"ok"`
	Model                string `json:"model"`
	Initialization       int64  `json:"initializationMs,omitempty"`
	InferenceCold        int64  `json:"inferenceColdMs,omitempty"`
	InferenceWarm        int64  `json:"inferenceWarmMs,omitempty"`
	OutputValues         int    `json:"outputValues,omitempty"`
	DetectorOutputValues int    `json:"detectorOutputValues,omitempty"`
	SyntheticInput       bool   `json:"syntheticInput"`
	Failure              string `json:"failure,omitempty"`
}

// SkinRuntimeSelfTest unpacks the runtime and executes the real pinned model
// from this executable. Its synthetic input proves inference and packaging,
// not photographic quality.
func SkinRuntimeSelfTest(args []string) int {
	report := visionSelfTestReport{Model: "mediapipe-selfie-multiclass-256-float32-v1", SyntheticInput: true}
	finish := func(code int) int {
		if len(args) > 0 {
			b, _ := json.MarshalIndent(report, "", "  ")
			_ = os.WriteFile(args[0], b, 0o644)
		}
		return code
	}
	started := time.Now()
	segmenter, err := vision.NewBundledSegmenter(2)
	report.Initialization = time.Since(started).Milliseconds()
	if err != nil {
		report.Failure = err.Error()
		return finish(1)
	}
	defer segmenter.Close()
	input := make([]float32, 256*256*3)
	for y := range 256 {
		for x := range 256 {
			i := (y*256 + x) * 3
			input[i] = float32(x)/127.5 - 1
			input[i+1] = float32(y)/127.5 - 1
			input[i+2] = float32((x+y)%256)/127.5 - 1
		}
	}
	run := func() (int, time.Duration, error) {
		start := time.Now()
		out, err := segmenter.Run(context.Background(), input)
		return len(out), time.Since(start), err
	}
	count, cold, err := run()
	if err != nil {
		report.Failure = err.Error()
		return finish(1)
	}
	countWarm, warm, err := run()
	if err != nil {
		report.Failure = err.Error()
		return finish(1)
	}
	if count != 256*256*6 || countWarm != count {
		report.Failure = "the segmentation model returned an unexpected output size"
		return finish(1)
	}
	detector, err := vision.NewBundledDetector(2)
	if err != nil {
		report.Failure = err.Error()
		return finish(1)
	}
	defer detector.Close()
	detectorInput := make([]float32, 128*128*3)
	for y := range 128 {
		for x := range 128 {
			i := (y*128 + x) * 3
			detectorInput[i] = float32(x)/63.5 - 1
			detectorInput[i+1] = float32(y)/63.5 - 1
			detectorInput[i+2] = float32((x+y)%128)/63.5 - 1
		}
	}
	boxes, scores, err := detector.Run(context.Background(), detectorInput)
	if err != nil {
		report.Failure = err.Error()
		return finish(1)
	}
	if len(boxes) != 896*16 || len(scores) != 896 {
		report.Failure = "the face detector returned unexpected output sizes"
		return finish(1)
	}
	report.DetectorOutputValues = len(boxes) + len(scores)
	report.InferenceCold, report.InferenceWarm = cold.Milliseconds(), warm.Milliseconds()
	report.OutputValues, report.OK = count, true
	return finish(0)
}
