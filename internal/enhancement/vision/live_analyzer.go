package vision

import (
	"context"
	"errors"
	"image"
	"math"
)

// The moving-preview use of the pinned models (PE-5.2).
//
// A photograph is searched at several scales and all its faces are segmented in
// one go. A preview frame cannot afford that, so a live caller asks for one
// detector pass over one region, and for the skin of one face at a time, and
// decides for itself how often. The models, the decoding and the feature
// protection are the still pipeline's; only the pixel reads are direct.

// LivePreprocessVersion identifies this recipe in live analysis results.
const LivePreprocessVersion = "live-single-pass+selfie-face-crop-v3+feature-protect-v1"

// LiveModelName names the pinned models a live result came from.
func LiveModelName() string {
	id := BundledModelIdentity()
	return id.Detector + " " + id.DetectorVersion + " + " + id.Segmenter + " " + id.SegmenterVersion
}

// SkinRegion is the soft skin alpha of one face, in the coordinates of the image
// it was computed from: Alpha.Rect says where it sits.
type SkinRegion struct {
	Alpha *image.Gray // nil when the box does not hold enough skin to be a face
	// Support is the part of the middle of the box the segmenter calls face skin.
	Support float64
	// Tone is the colour of the face's skin when the mask was computed.
	Tone SkinTone
}

// LiveModel holds one detector and one segmenter. It is not safe for concurrent
// use: the live analysis calls it from a single goroutine.
type LiveModel struct {
	detect  faceRunner
	segment segmentRunner
	close   func() error
}

// NewBundledLiveModel opens its own interpreters from the bundled assets, so a
// still photograph being analysed never waits for the preview. The segmenter
// runs on XNNPACK with threads; if that cannot be set up it runs on the plain
// kernels, slower. The detector is small enough for one thread.
func NewBundledLiveModel(threads int) (*LiveModel, error) {
	detector, err := NewBundledDetector(1)
	if err != nil {
		return nil, err
	}
	files, err := bundledFiles()
	var segmenter *Segmenter
	if err == nil {
		if segmenter, err = NewAcceleratedSegmenter(files, threads); err != nil {
			segmenter, err = NewSegmenter(files, threads)
		}
	}
	if err != nil {
		_ = detector.Close()
		return nil, err
	}
	return &LiveModel{detect: detector, segment: segmenter, close: func() error {
		return errors.Join(detector.Close(), segmenter.Close())
	}}, nil
}

// Close releases the interpreters.
func (m *LiveModel) Close() error {
	if m == nil || m.close == nil {
		return nil
	}
	return m.close()
}

// Faces runs the detector once over region of img. Boxes and landmarks are in
// img coordinates. When region is only part of img, a box cut off by the
// region's edge is dropped: it is half a face.
func (m *LiveModel) Faces(ctx context.Context, img *image.NRGBA, region image.Rectangle) ([]Face, error) {
	if m == nil || m.detect == nil || img == nil {
		return nil, errors.New("vision: live detection is not ready")
	}
	region = region.Intersect(img.Rect)
	if region.Empty() {
		return nil, nil
	}
	input, scale, padX, padY := letterboxNRGBA(img, region)
	boxes, scores, err := m.detect.Run(ctx, input)
	if err != nil {
		return nil, err
	}
	faces, err := DecodeFaces(boxes, scores, region, scale, padX, padY)
	if err != nil || region == img.Rect {
		return faces, err
	}
	margin := int(float64(min(region.Dx(), region.Dy())) * tileEdgeMargin)
	kept := faces[:0]
	for _, f := range faces {
		if !clippedByTile(f.Bounds, region, img.Rect, margin) {
			kept = append(kept, f)
		}
	}
	return kept, nil
}

// Skin segments the crop around one face and returns its protected skin alpha.
func (m *LiveModel) Skin(ctx context.Context, img *image.NRGBA, face Face) (SkinRegion, error) {
	if m == nil || m.segment == nil || img == nil {
		return SkinRegion{}, errors.New("vision: live segmentation is not ready")
	}
	crop := faceCrop(face.Bounds, img.Rect)
	if crop.Empty() || len(face.Landmarks) != 6 {
		return SkinRegion{}, nil
	}
	raw, err := m.segment.Run(ctx, segmenterNRGBA(img, crop))
	if err != nil {
		return SkinRegion{}, err
	}
	confidence, err := FaceSkinConfidence(raw)
	if err != nil {
		return SkinRegion{}, err
	}
	out := SkinRegion{Support: faceSkinSupport(confidence, crop, face.Bounds)}
	if out.Support < minFaceSkinSupport {
		return out, nil
	}
	roi := faceROI(face.Bounds, crop)
	if roi.Empty() {
		return out, nil
	}
	mask := image.NewGray(roi)
	tone, err := refineFaceMaskTone(mask, img, crop, face, confidence)
	if err != nil {
		return SkinRegion{}, err
	}
	out.Tone = tone
	out.Alpha = mask
	return out, nil
}

// letterboxNRGBA is LetterboxRGB of img.SubImage(r), reading pixels directly.
func letterboxNRGBA(img *image.NRGBA, r image.Rectangle) (input []float32, scale, padX, padY float64) {
	scale = math.Min(float64(detectorWidth)/float64(r.Dx()), float64(detectorHeight)/float64(r.Dy()))
	w := max(1, int(math.Round(float64(r.Dx())*scale)))
	h := max(1, int(math.Round(float64(r.Dy())*scale)))
	left, top := (detectorWidth-w)/2, (detectorHeight-h)/2
	input = make([]float32, detectorInputN)
	for y := 0; y < h; y++ {
		sy := r.Min.Y + min(r.Dy()-1, int(float64(y)/scale))
		for x := 0; x < w; x++ {
			sx := r.Min.X + min(r.Dx()-1, int(float64(x)/scale))
			p := img.Pix[img.PixOffset(sx, sy):]
			i := ((top+y)*detectorWidth + left + x) * 3
			input[i] = float32(p[0])/127.5 - 1
			input[i+1] = float32(p[1])/127.5 - 1
			input[i+2] = float32(p[2])/127.5 - 1
		}
	}
	return input, scale, float64(left), float64(top)
}

// segmenterNRGBA is SegmenterRGB of img.SubImage(r), reading pixels directly.
func segmenterNRGBA(img *image.NRGBA, r image.Rectangle) []float32 {
	input := make([]float32, segmenterInputN)
	for y := 0; y < segmenterHeight; y++ {
		fy := (float64(y)+0.5)*float64(r.Dy())/segmenterHeight - 0.5 + float64(r.Min.Y)
		fy = max(float64(r.Min.Y), min(float64(r.Max.Y-1), fy))
		y0 := int(math.Floor(fy))
		y1 := min(r.Max.Y-1, y0+1)
		ty := fy - float64(y0)
		for x := 0; x < segmenterWidth; x++ {
			fx := (float64(x)+0.5)*float64(r.Dx())/segmenterWidth - 0.5 + float64(r.Min.X)
			fx = max(float64(r.Min.X), min(float64(r.Max.X-1), fx))
			x0 := int(math.Floor(fx))
			x1 := min(r.Max.X-1, x0+1)
			tx := fx - float64(x0)
			a, b := img.Pix[img.PixOffset(x0, y0):], img.Pix[img.PixOffset(x1, y0):]
			c, d := img.Pix[img.PixOffset(x0, y1):], img.Pix[img.PixOffset(x1, y1):]
			i := (y*segmenterWidth + x) * 3
			for k := 0; k < 3; k++ {
				top := float64(a[k]) + (float64(b[k])-float64(a[k]))*tx
				bottom := float64(c[k]) + (float64(d[k])-float64(c[k]))*tx
				input[i+k] = float32(uint8(math.Round(top+(bottom-top)*ty)))/127.5 - 1
			}
		}
	}
	return input
}
