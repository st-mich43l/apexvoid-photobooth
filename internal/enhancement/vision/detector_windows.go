//go:build windows && amd64

package vision

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Detector runs the pinned MediaPipe BlazeFace short-range model. It returns
// raw box/keypoint regressions and raw confidence logits for CPU postprocessing.
type Detector struct {
	mu          sync.Mutex
	api         segmenterAPI
	runtimeDLL  windows.Handle
	modelBytes  []byte
	model       uintptr
	options     uintptr
	interpreter uintptr
	boxOutput   int32
	scoreOutput int32
	closed      bool
}

func NewDetector(files RuntimeFiles, threads int) (*Detector, error) {
	if threads < 1 || threads > 4 {
		return nil, errors.New("vision: runtime thread count must be 1..4")
	}
	if err := verifyLocalAsset("LiteRT runtime", files.LibraryPath, files.LibrarySHA256); err != nil {
		return nil, err
	}
	if err := verifyLocalAsset("BlazeFace detector model", files.DetectorPath, files.DetectorSHA256); err != nil {
		return nil, err
	}
	dll, err := loadVerifiedDLL(files.LibraryPath)
	if err != nil {
		return nil, fmt.Errorf("vision: load LiteRT runtime: %w", err)
	}
	d := &Detector{runtimeDLL: dll}
	if err := bindRuntimeAPI(&d.api, dll); err != nil {
		return nil, d.fail(err)
	}
	d.modelBytes, err = os.ReadFile(files.DetectorPath)
	if err != nil {
		return nil, d.fail(fmt.Errorf("read BlazeFace model: %w", err))
	}
	d.model = d.api.modelCreate(uintptr(unsafe.Pointer(&d.modelBytes[0])), uintptr(len(d.modelBytes)))
	runtime.KeepAlive(d.modelBytes)
	if d.model == 0 {
		return nil, d.fail(errors.New("LiteRT rejected the BlazeFace model"))
	}
	d.options = d.api.optionsCreate()
	if d.options == 0 {
		return nil, d.fail(errors.New("LiteRT could not allocate detector options"))
	}
	d.api.setNumThreads(d.options, int32(threads))
	d.api.enableCancel(d.options, 1)
	d.interpreter = d.api.interpreterCreate(d.model, d.options)
	if d.interpreter == 0 {
		return nil, d.fail(errors.New("LiteRT could not create the BlazeFace interpreter"))
	}
	if status := d.api.allocate(d.interpreter); status != tfLiteOK {
		return nil, d.fail(fmt.Errorf("LiteRT detector tensor allocation failed (status %d)", status))
	}
	if err := d.validateTensors(); err != nil {
		return nil, d.fail(err)
	}
	return d, nil
}

// Run expects interleaved RGB float32 normalized to [-1,1], row-major at
// 128×128. Output regressions have shape [896,16] and scores [896,1].
func (d *Detector) Run(ctx context.Context, input []float32) ([]float32, []float32, error) {
	if len(input) != detectorInputN {
		return nil, nil, fmt.Errorf("vision: expected %d detector input floats, got %d", detectorInputN, len(input))
	}
	for i, v := range input {
		if !validScore(float64(v)) || v < -1.001 || v > 1.001 {
			return nil, nil, fmt.Errorf("vision: detector input value %d is outside normalized RGB range", i)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.interpreter == 0 {
		return nil, nil, errors.New("vision: detector is closed")
	}
	in := d.api.inputTensor(d.interpreter, 0)
	if in == 0 {
		return nil, nil, errors.New("vision: LiteRT detector input tensor is missing")
	}
	if status := d.api.copyFromBuffer(in, uintptr(unsafe.Pointer(&input[0])), uintptr(len(input))*4); status != tfLiteOK {
		return nil, nil, fmt.Errorf("vision: detector input copy failed (status %d)", status)
	}
	runtime.KeepAlive(input)

	callbackDone := make(chan struct{})
	stopCancel := context.AfterFunc(ctx, func() {
		d.api.cancel(d.interpreter)
		close(callbackDone)
	})
	status := d.api.invoke(d.interpreter)
	if !stopCancel() {
		<-callbackDone
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if status != tfLiteOK {
		return nil, nil, fmt.Errorf("vision: face detection inference failed (status %d)", status)
	}
	boxes, err := d.readOutput(d.boxOutput, detectorBoxOutputN)
	if err != nil {
		return nil, nil, fmt.Errorf("vision: read face detector boxes: %w", err)
	}
	scores, err := d.readOutput(d.scoreOutput, detectorAnchorCount)
	if err != nil {
		return nil, nil, fmt.Errorf("vision: read face detector scores: %w", err)
	}
	return boxes, scores, nil
}

func (d *Detector) readOutput(index int32, count int) ([]float32, error) {
	tensor := d.api.outputTensor(d.interpreter, index)
	if tensor == 0 || d.api.tensorByteSize(tensor) != uintptr(count)*4 {
		return nil, errors.New("invalid detector output buffer")
	}
	values := make([]float32, count)
	if status := d.api.copyToBuffer(tensor, uintptr(unsafe.Pointer(&values[0])), uintptr(count)*4); status != tfLiteOK {
		return nil, fmt.Errorf("tensor copy failed (status %d)", status)
	}
	// Only non-finite values mean a broken model run. Large finite values are
	// legitimate: anchors that do not contain a face can regress to extreme
	// boxes or have very negative logits (a flat or fully dark frame produced
	// |value| > 1000 and the whole analysis failed). DecodeFaces bounds-checks
	// every anchor it actually keeps.
	for i, value := range values {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return nil, fmt.Errorf("invalid model score at output %d", i)
		}
	}
	return values, nil
}

func (d *Detector) validateTensors() error {
	if d.api.outputCount(d.interpreter) != 2 {
		return errors.New("vision: BlazeFace must return two output tensors")
	}
	in := d.api.inputTensor(d.interpreter, 0)
	if in == 0 || d.api.tensorType(in) != tfLiteFloat32 || !hasDims(d.api, in, []int32{1, detectorHeight, detectorWidth, 3}) || d.api.tensorByteSize(in) != detectorInputN*4 {
		return errors.New("vision: BlazeFace input tensor does not match the pinned model contract")
	}
	for index := int32(0); index < 2; index++ {
		out := d.api.outputTensor(d.interpreter, index)
		if out == 0 || d.api.tensorType(out) != tfLiteFloat32 {
			return errors.New("vision: BlazeFace outputs must be float32")
		}
		if hasDims(d.api, out, []int32{1, detectorAnchorCount, detectorBoxValues}) && d.api.tensorByteSize(out) == detectorBoxOutputN*4 {
			d.boxOutput = index
			continue
		}
		if hasDims(d.api, out, []int32{1, detectorAnchorCount, 1}) && d.api.tensorByteSize(out) == detectorAnchorCount*4 {
			d.scoreOutput = index
			continue
		}
		return errors.New("vision: BlazeFace output tensor dimensions do not match the pinned model contract")
	}
	if d.boxOutput == d.scoreOutput {
		return errors.New("vision: BlazeFace box and score tensors were not distinguished")
	}
	return nil
}

func (d *Detector) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	if d.interpreter != 0 {
		d.api.interpreterDelete(d.interpreter)
		d.interpreter = 0
	}
	if d.options != 0 {
		d.api.optionsDelete(d.options)
		d.options = 0
	}
	if d.model != 0 {
		d.api.modelDelete(d.model)
		d.model = 0
	}
	d.modelBytes = nil
	if d.runtimeDLL != 0 {
		err := windows.FreeLibrary(d.runtimeDLL)
		d.runtimeDLL = 0
		return err
	}
	return nil
}

func (d *Detector) fail(err error) error {
	_ = d.Close()
	return fmt.Errorf("vision: initialize face detector: %w", err)
}
