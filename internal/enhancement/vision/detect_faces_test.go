package vision

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
)

// fixedRunner reports one confident face at the centre of whatever frame it is
// shown: the anchor at the middle of the 8x8 stride-16 grid, 64x64 model pixels.
type fixedRunner struct {
	calls int
	score float32
	err   error
}

func (f *fixedRunner) Run(_ context.Context, input []float32) ([]float32, []float32, error) {
	f.calls++
	if f.err != nil {
		return nil, nil, f.err
	}
	boxes := make([]float32, detectorBoxOutputN)
	scores := make([]float32, detectorAnchorCount)
	for i := range scores {
		scores[i] = -20
	}
	index := 512 + (4*8+4)*6
	boxes[index*detectorBoxValues+2], boxes[index*detectorBoxValues+3] = 64, 64
	for k := 0; k < 6; k++ {
		boxes[index*detectorBoxValues+4+k*2] = float32(k)
	}
	scores[index] = f.score
	return boxes, scores, nil
}

func TestTileGridCoversTheImageWithHalfOverlapAndEndsOnTheBorder(t *testing.T) {
	b := image.Rect(0, 0, 1000, 600)
	tiles := tileGrid(b, 300)
	var covered image.Rectangle
	for _, r := range tiles {
		if r.Dx() != 300 || r.Dy() != 300 || !r.In(b) {
			t.Fatalf("tile %v is not a 300 px square inside %v", r, b)
		}
		covered = covered.Union(r)
	}
	if covered != b {
		t.Fatalf("tiles cover %v, want %v", covered, b)
	}
	if want := 6 * 3; len(tiles) != want { // x: 0,150,300,450,600,700 (the last is shifted back to the border); y: 0,150,300
		t.Fatalf("%d tiles, want %d", len(tiles), want)
	}
	for _, r := range tileGrid(image.Rect(0, 0, 200, 100), 500) { // larger than the short side: shrinks to it
		if r.Dx() != 100 || r.Dy() != 100 {
			t.Fatalf("a tile larger than the image must shrink to its short side: %v", r)
		}
	}
}

func TestClippedByTileDropsOnlyBoxesCutByAnInteriorBorder(t *testing.T) {
	frame := image.Rect(0, 0, 1000, 600)
	tile := image.Rect(300, 0, 600, 300)
	if !clippedByTile(image.Rect(296, 100, 420, 220), tile, frame, 12) {
		t.Fatal("a face touching the tile's interior left edge is cut off")
	}
	if clippedByTile(image.Rect(320, 100, 420, 220), tile, frame, 12) {
		t.Fatal("a face well inside the tile is complete")
	}
	if clippedByTile(image.Rect(320, 2, 420, 100), tile, frame, 12) {
		t.Fatal("touching the image's own top edge is not a cut")
	}
}

func TestDetectFacesScansTilesOnlyForLargePhotos(t *testing.T) {
	small := &fixedRunner{score: 5}
	faces, err := DetectFaces(context.Background(), small, image.NewNRGBA(image.Rect(0, 0, 300, 300)))
	if err != nil || len(faces) != 1 || small.calls != 1 {
		t.Fatalf("a small photo needs just the full frame: faces=%d calls=%d err=%v", len(faces), small.calls, err)
	}
	big := &fixedRunner{score: 5}
	img := image.NewNRGBA(image.Rect(0, 0, 1280, 853))
	if _, err := DetectFaces(context.Background(), big, img); err != nil {
		t.Fatal(err)
	}
	want := 1
	for _, f := range tileFractions {
		want += len(tileGrid(img.Bounds(), int(float64(853)*f)))
	}
	if big.calls != want {
		t.Fatalf("%d detector passes, want %d (full frame + tiles)", big.calls, want)
	}
}

func TestDetectFacesPropagatesRunnerErrors(t *testing.T) {
	boom := errors.New("runtime failed")
	if _, err := DetectFaces(context.Background(), &fixedRunner{err: boom}, image.NewNRGBA(image.Rect(0, 0, 800, 800))); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if _, err := DetectFaces(context.Background(), nil, image.NewNRGBA(image.Rect(0, 0, 8, 8))); err == nil {
		t.Fatal("a nil runner must be refused")
	}
}

func face(x0, y0, x1, y1 int, conf float32) Face {
	return Face{Bounds: image.Rect(x0, y0, x1, y1), Confidence: conf}
}

func TestTileClustersNeedRepeatedAndConfidentDetections(t *testing.T) {
	tiles := []Face{
		// a real small face: found by three overlapping tiles
		face(100, 100, 160, 160, 0.70), face(102, 101, 161, 160, 0.66), face(99, 99, 158, 159, 0.60),
		// textured background: one weak detection
		face(400, 100, 460, 160, 0.55),
		// textured background: repeated but never confident
		face(600, 300, 660, 360, 0.55), face(601, 301, 661, 361, 0.54), face(599, 299, 659, 359, 0.53),
		// a lone, very confident detection
		face(800, 100, 860, 160, 0.90),
	}
	got := acceptTileClusters(tiles)
	if len(got) != 2 {
		t.Fatalf("accepted %d tile faces, want 2: %+v", len(got), got)
	}
	for _, f := range got {
		if f.Bounds.Min.X != 100 && f.Bounds.Min.X != 800 {
			t.Fatalf("accepted the wrong tile face: %+v", f)
		}
	}
	// the representative is the strongest member, not a blend
	for _, f := range got {
		if f.Bounds.Min.X < 500 && f.Bounds != image.Rect(100, 100, 160, 160) {
			t.Fatalf("representative box was blended: %v", f.Bounds)
		}
	}
}

func TestMergeFacesDropsDuplicatesButKeepsNeighbours(t *testing.T) {
	full := []Face{face(100, 100, 200, 200, 0.7)}
	tiles := []Face{
		face(105, 102, 205, 203, 0.8), // the same face, better scored
		face(210, 100, 310, 200, 0.7), // an adjacent face (heads touching, small overlap)
		face(120, 120, 180, 180, 0.6), // inside the first face
	}
	got := mergeFaces(full, tiles)
	if len(got) != 2 {
		t.Fatalf("merged to %d faces, want 2: %+v", len(got), got)
	}
	if got[0].Confidence != 0.8 {
		t.Fatalf("the more confident box must win: %+v", got)
	}
}

// fakeSegmenter labels the centre of every crop as face skin unless told not to.
type fakeSegmenter struct {
	calls int
	skin  func(call int) bool
}

func (f *fakeSegmenter) Run(_ context.Context, _ []float32) ([]float32, error) {
	f.calls++
	skin := f.skin == nil || f.skin(f.calls)
	out := make([]float32, segmenterOutputN)
	for p := 0; p < segmenterPixels; p++ {
		class := 0 // background
		x, y := p%segmenterWidth, p/segmenterWidth
		if skin && x > 40 && x < 216 && y > 40 && y < 216 {
			class = faceSkinClass
		}
		out[p*segmenterClasses+class] = 10
	}
	return out, nil
}

func TestAnalyzeRejectsDetectionsWithoutFaceSkin(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 300, 300))
	for i := range img.Pix {
		img.Pix[i] = 128
	}
	// face skin present: a face with a mask
	a, err := analyzeWith(context.Background(), img, &fixedRunner{score: 5}, &fakeSegmenter{})
	if err != nil || len(a.Faces) != 1 || a.SkinMask == nil || a.Faces[0].SkinSupport < 0.9 {
		t.Fatalf("faces=%d support=%v err=%v", len(a.Faces), a.Faces, err)
	}
	if a.SkinMask.Bounds() != img.Bounds() || !hasAnyPixel(a.SkinMask) {
		t.Fatal("mask must cover the photograph and be non-empty")
	}
	// the same detection over a region the segmenter calls background is rejected
	none, err := analyzeWith(context.Background(), img, &fixedRunner{score: 5}, &fakeSegmenter{skin: func(int) bool { return false }})
	if err != nil || len(none.Faces) != 0 || none.SkinMask != nil {
		t.Fatalf("a detection with no skin support must not become a face: %+v %v", none, err)
	}
}

func hasAnyPixel(m *image.Gray) bool {
	for _, v := range m.Pix {
		if v != 0 {
			return true
		}
	}
	return false
}

func TestFaceCropIsASquareAroundTheFaceClippedToThePhotograph(t *testing.T) {
	b := image.Rect(0, 0, 1000, 800)
	c := faceCrop(image.Rect(400, 300, 500, 420), b)
	if c.Dx() != c.Dy() || c.Dx() < 200 || !c.Overlaps(image.Rect(400, 300, 500, 420)) || !c.In(b) {
		t.Fatalf("crop = %v", c)
	}
	edge := faceCrop(image.Rect(0, 0, 100, 100), b)
	if !edge.In(b) || edge.Min != (image.Point{}) {
		t.Fatalf("a crop at the corner must be clipped, got %v", edge)
	}
}

func TestFaceSkinSupportMeasuresTheCentralRegion(t *testing.T) {
	crop := image.Rect(0, 0, 256, 256)
	conf := make([]float32, segmenterPixels)
	for i := range conf {
		conf[i] = 1
	}
	face := image.Rect(64, 64, 192, 192)
	if got := faceSkinSupport(conf, crop, face); got != 1 {
		t.Fatalf("full skin = %v", got)
	}
	for i := range conf {
		conf[i] = 0
	}
	if got := faceSkinSupport(conf, crop, face); got != 0 {
		t.Fatalf("no skin = %v", got)
	}
	// skin only in the corners of the box (hair/background there) must not count
	for y := 64; y < 192; y++ {
		for x := 64; x < 192; x++ {
			if x < 64+128*10/100 || x > 192-128*10/100 {
				conf[y*256+x] = 1
			}
		}
	}
	if got := faceSkinSupport(conf, crop, face); got > 0.05 {
		t.Fatalf("border skin leaked into the central region: %v", got)
	}
}

func TestAnalyzeAnalysesAtMostTheLargestFaces(t *testing.T) {
	var _ color.Color
	r := &fixedRunner{score: 5}
	seg := &fakeSegmenter{}
	img := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	if _, err := analyzeWith(context.Background(), img, r, seg); err != nil {
		t.Fatal(err)
	}
	if seg.calls > maxAnalyzedFaces {
		t.Fatalf("%d segmentations exceed the bound of %d", seg.calls, maxAnalyzedFaces)
	}
}
