//go:build windows && amd64

package vision

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

const (
	segmenterWidth   = 256
	segmenterHeight  = 256
	segmenterInputN  = segmenterWidth * segmenterHeight * 3
	segmenterOutputN = segmenterWidth * segmenterHeight * 6
	tfLiteOK         = 0
	tfLiteFloat32    = 1
)

type segmenterAPI struct {
	modelCreate       func(uintptr, uintptr) uintptr
	modelDelete       func(uintptr)
	optionsCreate     func() uintptr
	optionsDelete     func(uintptr)
	setNumThreads     func(uintptr, int32)
	enableCancel      func(uintptr, uint8)
	addCustomOp       func(uintptr, uintptr, uintptr, int32, int32)
	interpreterCreate func(uintptr, uintptr) uintptr
	interpreterDelete func(uintptr)
	allocate          func(uintptr) int32
	invoke            func(uintptr) int32
	cancel            func(uintptr) int32
	inputTensor       func(uintptr, int32) uintptr
	outputTensor      func(uintptr, int32) uintptr
	tensorType        func(uintptr) int32
	tensorNumDims     func(uintptr) int32
	tensorDim         func(uintptr, int32) int32
	tensorByteSize    func(uintptr) uintptr
	copyFromBuffer    func(uintptr, uintptr, uintptr) int32
	copyToBuffer      func(uintptr, uintptr, uintptr) int32
	registerCustomOp  func() uintptr
}

// Segmenter runs the official MediaPipe Selfie Multiclass model on CPU. Its
// input is interleaved RGB float32 normalized to [-1,1], row-major at 256².
// Output is the 256²×6 model-score tensor in model label order. Values are
// finite scores; they are not guaranteed to be calibrated probabilities.
type Segmenter struct {
	mu          sync.Mutex
	api         segmenterAPI
	modelBytes  []byte // LiteRT retains this buffer for the model lifetime.
	runtimeDLL  windows.Handle
	customDLL   windows.Handle
	model       uintptr
	options     uintptr
	interpreter uintptr
	closed      bool
}

// NewSegmenter initializes the pinned LiteRT C API with bounded CPU threads
// and MediaPipe's Convolution2DTransposeBias custom operation.
func NewSegmenter(files RuntimeFiles, threads int) (*Segmenter, error) {
	if threads < 1 || threads > 4 {
		return nil, errors.New("vision: runtime thread count must be 1..4")
	}
	for label, file := range map[string]struct{ path, sha string }{
		"LiteRT runtime":            {files.LibraryPath, files.LibrarySHA256},
		"MediaPipe custom operator": {files.CustomOpsPath, files.CustomOpsSHA256},
		"segmenter model":           {files.ModelPath, files.ModelSHA256},
	} {
		if err := verifyLocalAsset(label, file.path, file.sha); err != nil {
			return nil, err
		}
	}

	runtimeDLL, err := loadVerifiedDLL(files.LibraryPath)
	if err != nil {
		return nil, fmt.Errorf("vision: load LiteRT runtime: %w", err)
	}
	customDLL, err := loadVerifiedDLL(files.CustomOpsPath)
	if err != nil {
		windows.FreeLibrary(runtimeDLL)
		return nil, fmt.Errorf("vision: load MediaPipe custom operator: %w", err)
	}

	s := &Segmenter{runtimeDLL: runtimeDLL, customDLL: customDLL}
	if err := bindFunction(&s.api.modelCreate, runtimeDLL, "TfLiteModelCreate"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.modelDelete, runtimeDLL, "TfLiteModelDelete"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.optionsCreate, runtimeDLL, "TfLiteInterpreterOptionsCreate"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.optionsDelete, runtimeDLL, "TfLiteInterpreterOptionsDelete"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.setNumThreads, runtimeDLL, "TfLiteInterpreterOptionsSetNumThreads"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.enableCancel, runtimeDLL, "TfLiteInterpreterOptionsEnableCancellation"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.addCustomOp, runtimeDLL, "TfLiteInterpreterOptionsAddCustomOp"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.interpreterCreate, runtimeDLL, "TfLiteInterpreterCreate"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.interpreterDelete, runtimeDLL, "TfLiteInterpreterDelete"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.allocate, runtimeDLL, "TfLiteInterpreterAllocateTensors"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.invoke, runtimeDLL, "TfLiteInterpreterInvoke"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.cancel, runtimeDLL, "TfLiteInterpreterCancel"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.inputTensor, runtimeDLL, "TfLiteInterpreterGetInputTensor"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.outputTensor, runtimeDLL, "TfLiteInterpreterGetOutputTensor"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.tensorType, runtimeDLL, "TfLiteTensorType"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.tensorNumDims, runtimeDLL, "TfLiteTensorNumDims"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.tensorDim, runtimeDLL, "TfLiteTensorDim"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.tensorByteSize, runtimeDLL, "TfLiteTensorByteSize"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.copyFromBuffer, runtimeDLL, "TfLiteTensorCopyFromBuffer"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.copyToBuffer, runtimeDLL, "TfLiteTensorCopyToBuffer"); err != nil {
		return nil, s.fail(err)
	}
	if err := bindFunction(&s.api.registerCustomOp, customDLL, "TfLiteFlutter_RegisterConvolution2DTransposeBias"); err != nil {
		return nil, s.fail(err)
	}

	modelBytes, err := os.ReadFile(files.ModelPath)
	if err != nil {
		return nil, s.fail(fmt.Errorf("read model: %w", err))
	}
	s.modelBytes = modelBytes
	s.model = s.api.modelCreate(uintptr(unsafe.Pointer(&s.modelBytes[0])), uintptr(len(s.modelBytes)))
	runtime.KeepAlive(s.modelBytes)
	if s.model == 0 {
		return nil, s.fail(errors.New("LiteRT rejected the model file"))
	}
	s.options = s.api.optionsCreate()
	if s.options == 0 {
		return nil, s.fail(errors.New("LiteRT could not allocate interpreter options"))
	}
	s.api.setNumThreads(s.options, int32(threads))
	s.api.enableCancel(s.options, 1)
	registration := s.api.registerCustomOp()
	if registration == 0 {
		return nil, s.fail(errors.New("MediaPipe custom operator registration failed"))
	}
	customName := append([]byte("Convolution2DTransposeBias"), 0)
	s.api.addCustomOp(s.options, uintptr(unsafe.Pointer(&customName[0])), registration, 1, 1)
	runtime.KeepAlive(customName)
	s.interpreter = s.api.interpreterCreate(s.model, s.options)
	if s.interpreter == 0 {
		return nil, s.fail(errors.New("LiteRT could not create the segmenter interpreter"))
	}
	if status := s.api.allocate(s.interpreter); status != tfLiteOK {
		return nil, s.fail(fmt.Errorf("LiteRT tensor allocation failed (status %d)", status))
	}
	if err := s.validateTensors(); err != nil {
		return nil, s.fail(err)
	}
	return s, nil
}

// Run performs one CPU inference. Input is RGB float32 normalized to [-1, 1].
// The result has shape [256,256,6], labels in the pinned Google model order.
// Values are raw model scores and must be converted to confidence weights by
// post-processing before they are used as a mask.
func (s *Segmenter) Run(ctx context.Context, input []float32) ([]float32, error) {
	if len(input) != segmenterInputN {
		return nil, fmt.Errorf("vision: expected %d input floats, got %d", segmenterInputN, len(input))
	}
	for i, v := range input {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < -1.001 || v > 1.001 {
			return nil, fmt.Errorf("vision: input value %d is outside normalized RGB range", i)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.interpreter == 0 {
		return nil, errors.New("vision: segmenter is closed")
	}
	in := s.api.inputTensor(s.interpreter, 0)
	if in == 0 {
		return nil, errors.New("vision: LiteRT input tensor is missing")
	}
	if st := s.api.copyFromBuffer(in, uintptr(unsafe.Pointer(&input[0])), uintptr(len(input))*4); st != tfLiteOK {
		return nil, fmt.Errorf("vision: input tensor copy failed (status %d)", st)
	}
	runtime.KeepAlive(input)

	callbackDone := make(chan struct{})
	stopCancel := context.AfterFunc(ctx, func() {
		s.api.cancel(s.interpreter)
		close(callbackDone)
	})
	status := s.api.invoke(s.interpreter)
	if !stopCancel() {
		<-callbackDone
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if status != tfLiteOK {
		return nil, fmt.Errorf("vision: segmentation inference failed (status %d)", status)
	}
	out := s.api.outputTensor(s.interpreter, 0)
	if out == 0 || s.api.tensorByteSize(out) != uintptr(segmenterOutputN)*4 {
		return nil, errors.New("vision: segmenter returned an invalid output buffer")
	}
	mask := make([]float32, segmenterOutputN)
	if st := s.api.copyToBuffer(out, uintptr(unsafe.Pointer(&mask[0])), uintptr(len(mask))*4); st != tfLiteOK {
		return nil, fmt.Errorf("vision: output tensor copy failed (status %d)", st)
	}
	for i, v := range mask {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || math.Abs(float64(v)) > 1000 {
			return nil, fmt.Errorf("vision: invalid model score at output %d", i)
		}
	}
	return mask, nil
}

// Close releases the interpreter before its model and the DLLs that own its
// custom operator registrations. It is safe to call more than once.
func (s *Segmenter) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.interpreter != 0 {
		s.api.interpreterDelete(s.interpreter)
		s.interpreter = 0
	}
	if s.options != 0 {
		s.api.optionsDelete(s.options)
		s.options = 0
	}
	if s.model != 0 {
		s.api.modelDelete(s.model)
		s.model = 0
	}
	s.modelBytes = nil
	var errs []error
	if s.customDLL != 0 {
		if err := windows.FreeLibrary(s.customDLL); err != nil {
			errs = append(errs, err)
		}
		s.customDLL = 0
	}
	if s.runtimeDLL != 0 {
		if err := windows.FreeLibrary(s.runtimeDLL); err != nil {
			errs = append(errs, err)
		}
		s.runtimeDLL = 0
	}
	return errors.Join(errs...)
}

func (s *Segmenter) fail(err error) error {
	_ = s.Close()
	return fmt.Errorf("vision: initialize segmenter: %w", err)
}

func (s *Segmenter) validateTensors() error {
	in, out := s.api.inputTensor(s.interpreter, 0), s.api.outputTensor(s.interpreter, 0)
	if in == 0 || out == 0 || s.api.tensorType(in) != tfLiteFloat32 || s.api.tensorType(out) != tfLiteFloat32 {
		return errors.New("vision: segmenter tensors must be float32")
	}
	if !hasDims(s.api, in, []int32{1, segmenterHeight, segmenterWidth, 3}) || !hasDims(s.api, out, []int32{1, segmenterHeight, segmenterWidth, 6}) {
		return errors.New("vision: segmenter tensor dimensions do not match the pinned model contract")
	}
	if s.api.tensorByteSize(in) != uintptr(segmenterInputN)*4 || s.api.tensorByteSize(out) != uintptr(segmenterOutputN)*4 {
		return errors.New("vision: segmenter tensor byte sizes do not match its dimensions")
	}
	return nil
}

func hasDims(api segmenterAPI, tensor uintptr, want []int32) bool {
	if api.tensorNumDims(tensor) != int32(len(want)) {
		return false
	}
	for i, n := range want {
		if api.tensorDim(tensor, int32(i)) != n {
			return false
		}
	}
	return true
}

func loadVerifiedDLL(path string) (windows.Handle, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	flags := uintptr(windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	h, err := windows.LoadLibraryEx(full, 0, flags)
	if err != nil {
		return 0, err
	}
	return h, nil
}

func bindFunction(dst any, lib windows.Handle, name string) error {
	p, err := windows.GetProcAddress(lib, name)
	if err != nil {
		return fmt.Errorf("LiteRT export %s is missing: %w", name, err)
	}
	purego.RegisterFunc(dst, p)
	return nil
}
