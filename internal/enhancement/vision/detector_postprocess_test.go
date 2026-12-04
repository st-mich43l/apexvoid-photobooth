package vision

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestBlazeFaceAnchors(t *testing.T) {
	anchors := blazeFaceAnchors()
	if len(anchors) != detectorAnchorCount {
		t.Fatalf("got %d anchors", len(anchors))
	}
	if anchors[0] != (faceAnchor{1.0 / 32, 1.0 / 32}) || anchors[511] != (faceAnchor{31.0 / 32, 31.0 / 32}) {
		t.Fatalf("unexpected stride-8 anchor endpoints: %#v %#v", anchors[0], anchors[511])
	}
	// MediaPipe merges the three stride-16 layers into one 8x8 map and emits
	// six anchors per cell, cell-major (row, column, then anchor).
	for i := 512; i < detectorAnchorCount; i++ {
		cell := (i - 512) / 6
		want := faceAnchor{(float64(cell%8) + 0.5) / 8, (float64(cell/8) + 0.5) / 8}
		if anchors[i] != want {
			t.Fatalf("stride-16 anchor %d = %#v, want %#v", i, anchors[i], want)
		}
	}
}

// The PE-2 table emitted three separate 8x8x2 blocks. Real BlazeFace output
// decoded through it produced translated duplicate faces, so the two tables
// must differ exactly where the stride-16 layers are laid out.
func TestBlazeFaceAnchorsDifferFromLegacyLayerMajorOrder(t *testing.T) {
	current, legacy := blazeFaceAnchors(), legacyLayerMajorAnchors()
	for i := 0; i < 512; i++ {
		if current[i] != legacy[i] {
			t.Fatalf("stride-8 anchor %d must not change", i)
		}
	}
	if current[512+2] == legacy[512+2] {
		t.Fatal("cell-major order must differ from layer-major order at the second stride-16 cell")
	}
}

func TestDecodeFacesUsesCellMajorStride16Anchors(t *testing.T) {
	boxes := make([]float32, detectorBoxOutputN)
	scores := make([]float32, detectorAnchorCount)
	// Cell (x=3, y=4) of the 8x8 grid, fifth of its six anchors.
	index := 512 + (4*8+3)*6 + 4
	reg := boxes[index*detectorBoxValues:]
	reg[2], reg[3] = 32, 32
	scores[index] = 10
	faces, err := DecodeFaces(boxes, scores, image.Rect(0, 0, 128, 128), 1, 0, 0)
	if err != nil || len(faces) != 1 {
		t.Fatalf("faces=%d err=%v", len(faces), err)
	}
	// Centre (3.5/8, 4.5/8)*128 = (56, 72); half-size 16.
	if faces[0].Bounds != image.Rect(40, 56, 72, 88) {
		t.Fatalf("bounds = %v", faces[0].Bounds)
	}
}

func TestLetterboxRGBPreservesAspectAndOffsets(t *testing.T) {
	src := image.NewNRGBA(image.Rect(11, 7, 211, 107))
	for y := 7; y < 107; y++ {
		for x := 11; x < 211; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	input, scale, padX, padY, err := LetterboxRGB(src)
	if err != nil {
		t.Fatal(err)
	}
	if scale != 0.64 || padX != 0 || padY != 32 {
		t.Fatalf("transform = scale %v pad (%v,%v)", scale, padX, padY)
	}
	if input[(0*detectorWidth)*3] != 0 || input[(32*detectorWidth)*3] != 1 {
		t.Fatal("expected zero padding and red source pixels")
	}
}

func TestDecodeFacesMapsBoxAndSixLandmarks(t *testing.T) {
	boxes := make([]float32, detectorBoxOutputN)
	scores := make([]float32, detectorAnchorCount)
	anchorIndex := 2 * (7*16 + 7) // center grid position at (7.5/16, 7.5/16)
	reg := boxes[anchorIndex*detectorBoxValues:]
	reg[0], reg[1] = 4, 4
	reg[2], reg[3] = 32, 32
	for i := 4; i < detectorBoxValues; i += 2 {
		reg[i], reg[i+1] = 0, 0
	}
	scores[anchorIndex] = 10
	source := image.Rect(100, 50, 300, 250)
	faces, err := DecodeFaces(boxes, scores, source, 0.64, 0, 32)
	if err != nil {
		t.Fatal(err)
	}
	if len(faces) != 1 {
		t.Fatalf("got %d faces", len(faces))
	}
	f := faces[0]
	if f.Bounds != image.Rect(175, 75, 225, 125) {
		t.Fatalf("bounds = %v", f.Bounds)
	}
	if len(f.Landmarks) != 6 || f.Confidence < 0.99 {
		t.Fatalf("landmarks/confidence: %d %v", len(f.Landmarks), f.Confidence)
	}
}

func TestDecodeFacesSuppressesOverlappingAnchors(t *testing.T) {
	boxes := make([]float32, detectorBoxOutputN)
	scores := make([]float32, detectorAnchorCount)
	for _, i := range []int{2*16 + 2, 2*16 + 3} {
		r := boxes[i*detectorBoxValues:]
		r[2], r[3] = 32, 32
		scores[i] = 9
	}
	faces, err := DecodeFaces(boxes, scores, image.Rect(0, 0, 128, 128), 1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(faces) != 1 {
		t.Fatalf("expected NMS to merge overlapping candidates, got %d", len(faces))
	}
}

func TestDecodeFacesRejectsInvalidOutputs(t *testing.T) {
	if _, err := DecodeFaces(nil, nil, image.Rect(0, 0, 10, 10), 1, 0, 0); err == nil {
		t.Fatal("accepted missing outputs")
	}
	boxes := make([]float32, detectorBoxOutputN)
	scores := make([]float32, detectorAnchorCount)
	scores[0] = float32(math.Inf(1))
	if _, err := DecodeFaces(boxes, scores, image.Rect(0, 0, 10, 10), 1, 0, 0); err == nil {
		t.Fatal("accepted an infinite model score")
	}
	scores[0] = float32(math.NaN())
	if _, err := DecodeFaces(boxes, scores, image.Rect(0, 0, 10, 10), 1, 0, 0); err == nil {
		t.Fatal("accepted a NaN model score")
	}
}

// Anchors that are not faces may carry extreme but finite values (observed on a
// flat/dark frame). They must not fail the whole analysis, and must not become faces.
func TestDecodeFacesToleratesExtremeFiniteValuesOnRejectedAnchors(t *testing.T) {
	boxes := make([]float32, detectorBoxOutputN)
	scores := make([]float32, detectorAnchorCount)
	for i := range scores {
		scores[i] = -5000 // far below any threshold, beyond the old +-1000 limit
	}
	boxes[798*detectorBoxValues+2] = 4096
	faces, err := DecodeFaces(boxes, scores, image.Rect(0, 0, 128, 128), 1, 0, 0)
	if err != nil || len(faces) != 0 {
		t.Fatalf("faces=%d err=%v", len(faces), err)
	}
	// a kept anchor with an out-of-range regression is skipped, not fatal
	scores[10] = 10
	boxes[10*detectorBoxValues+2] = 99999
	if faces, err = DecodeFaces(boxes, scores, image.Rect(0, 0, 128, 128), 1, 0, 0); err != nil || len(faces) != 0 {
		t.Fatalf("faces=%d err=%v", len(faces), err)
	}
}

func TestComposeFaceSkinMaskRestrictsFacesAndProtectsFeatures(t *testing.T) {
	frame := image.Rect(0, 0, 128, 128)
	face := Face{Bounds: image.Rect(16, 16, 112, 112), Landmarks: []Landmark{
		{X: 48, Y: 48}, {X: 80, Y: 48}, {X: 64, Y: 65},
		{X: 64, Y: 82}, {X: 24, Y: 64}, {X: 104, Y: 64},
	}}
	confidence := make([]float32, segmenterWidth*segmenterHeight)
	for i := range confidence {
		confidence[i] = 0.8
	}
	mask, err := ComposeFaceSkinMask(frame, []Face{face}, confidence)
	if err != nil {
		t.Fatal(err)
	}
	if got := mask.GrayAt(10, 10).Y; got != 0 {
		t.Fatalf("background mask alpha = %d", got)
	}
	if got := mask.GrayAt(48, 48).Y; got != 0 {
		t.Fatalf("eye protection alpha = %d", got)
	}
	if got := mask.GrayAt(64, 82).Y; got != 0 {
		t.Fatalf("mouth protection alpha = %d", got)
	}
	if got := mask.GrayAt(64, 100).Y; got < 200 {
		t.Fatalf("face skin confidence alpha = %d", got)
	}
}

func TestComposeFaceSkinMaskBilinearlyUpsamplesConfidence(t *testing.T) {
	frame := image.Rect(0, 0, 1024, 512)
	face := Face{Bounds: frame, Landmarks: []Landmark{
		{X: -1000, Y: -1000}, {X: -1000, Y: -1000}, {X: -1000, Y: -1000},
		{X: -1000, Y: -1000}, {X: -1000, Y: -1000}, {X: -1000, Y: -1000},
	}}
	confidence := make([]float32, segmenterWidth*segmenterHeight)
	for y := 0; y < segmenterHeight; y++ {
		for x := 0; x < segmenterWidth; x++ {
			if x >= 1 {
				confidence[y*segmenterWidth+x] = 1
			}
		}
	}
	mask, err := ComposeFaceSkinMask(frame, []Face{face}, confidence)
	if err != nil {
		t.Fatal(err)
	}
	if got := mask.GrayAt(3, 256).Y; got != 96 {
		t.Fatalf("bilinearly interpolated mask alpha at x=3 = %d, want 96", got)
	}
}

func TestSegmenterRGBRejectsEmptyAndReturnsNormalizedTensor(t *testing.T) {
	if _, err := SegmenterRGB(nil); err == nil {
		t.Fatal("accepted nil image")
	}
	src := image.NewNRGBA(image.Rect(2, 3, 4, 5))
	src.SetNRGBA(2, 3, color.NRGBA{R: 255, G: 128, B: 0, A: 255})
	input, err := SegmenterRGB(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(input) != segmenterInputN || input[0] != 1 || input[1] < 0 || input[1] > 0.01 || input[2] != -1 {
		t.Fatalf("unexpected normalized input: %v", input[:3])
	}
}

func TestSegmenterRGBUsesBilinearResize(t *testing.T) {
	src := image.NewNRGBA(image.Rect(7, 11, 9, 12))
	src.SetNRGBA(7, 11, color.NRGBA{A: 255})
	src.SetNRGBA(8, 11, color.NRGBA{R: 255, A: 255})
	input, err := SegmenterRGB(src)
	if err != nil {
		t.Fatal(err)
	}
	red := input[127*3]
	if red < -0.02 || red > 0.02 {
		t.Fatalf("midpoint red channel after bilinear resize = %v, want near zero", red)
	}
}
