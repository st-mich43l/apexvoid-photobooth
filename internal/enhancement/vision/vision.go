// Package vision hosts local facial-analysis runtimes used by PE-2. It has no
// application, storage, camera, or UI dependencies.
package vision

import (
	"context"
	"errors"
	"image"
)

const (
	segmenterWidth   = 256
	segmenterHeight  = 256
	segmenterClasses = 6
	segmenterInputN  = segmenterWidth * segmenterHeight * 3
	segmenterOutputN = segmenterWidth * segmenterHeight * segmenterClasses
)

var ErrUnavailable = errors.New("skin analysis runtime is unavailable")

// State is the operator-visible availability of the local inference runtime.
type State string

const (
	StateDisabled     State = "disabled"
	StateInitializing State = "initializing"
	StateReady        State = "ready"
	StateUnavailable  State = "unavailable"
	StateError        State = "error"
)

// Status describes the runtime, not whether a particular image contains a
// detectable face. No-face is a normal analysis result, not an error state.
type Status struct {
	State   State  `json:"state"`
	Version string `json:"version,omitempty"`
	Message string `json:"message,omitempty"`
}

// RuntimeFiles references the SHA-256-pinned assets used by the local CPU
// segmenter. Paths are supplied by the application after asset extraction.
type RuntimeFiles struct {
	LibraryPath     string
	CustomOpsPath   string
	ModelPath       string
	DetectorPath    string
	LibrarySHA256   string
	CustomOpsSHA256 string
	ModelSHA256     string
	DetectorSHA256  string
}

// Face contains only non-identifying geometry from one image analysis.
type Face struct {
	Bounds     image.Rectangle
	Confidence float32
	Landmarks  []Landmark
	// SkinSupport is the fraction of the face box's central region that the
	// semantic segmenter labels face skin (0..1). It corroborates a detection:
	// a black doorway or a shirt that the detector scored as a face has none.
	SkinSupport float32
}

// Landmark uses source-image pixel coordinates. Z is reserved for models that
// provide depth; it is relative and must not be interpreted as metric depth.
type Landmark struct {
	X, Y, Z    float32
	Confidence float32
}

// Analysis is ephemeral output for one photograph. The soft skin mask is
// confidence-weighted and has the same dimensions and pixel bounds as Source.
type Analysis struct {
	Faces    []Face
	SkinMask *image.Gray
}

// Analyzer is the replaceable local vision boundary. Implementations must not
// retain source images, persist landmarks, or perform network requests.
type Analyzer interface {
	Analyze(context.Context, image.Image) (Analysis, error)
}
