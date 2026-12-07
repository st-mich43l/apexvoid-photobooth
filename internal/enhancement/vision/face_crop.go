package vision

import (
	"context"
	"image"
	"math"
)

// segmentRunner is the part of the semantic segmenter the per-face analysis needs.
type segmentRunner interface {
	Run(ctx context.Context, input []float32) ([]float32, error)
}

const (
	// faceCropScale is the side of the segmented crop relative to the face box.
	// The crop gives the model context (hair, ears, neck) while presenting a small
	// face at usable resolution: a face that is 5 % of a photograph is ~13 px in a
	// whole-photograph 256x256 input but ~150 px in its own crop.
	faceCropScale = 1.7
	// minFaceSkinSupport is the least fraction of a face box's central region that
	// must be labelled face skin for a detection to count as a face. Measured on
	// the PE-3.0 evaluation set: every true face scored >= 0.64; detector false
	// positives on non-skin (a dark doorway, a shirt, textured background) scored
	// <= 0.37 (a hand scored 0.87, which the tile confidence gate rejects instead).
	minFaceSkinSupport = 0.5
	// maxAnalyzedFaces bounds the per-face segmentation cost (about 0.2 s each on a
	// development PC). The largest faces are analysed first.
	maxAnalyzedFaces = 8
)

// faceCrop is the square region (clipped to the photograph) that is segmented
// for one face.
func faceCrop(face, bounds image.Rectangle) image.Rectangle {
	side := int(math.Ceil(faceCropScale * float64(max(face.Dx(), face.Dy()))))
	cx, cy := (face.Min.X+face.Max.X)/2, (face.Min.Y+face.Max.Y)/2
	return image.Rect(cx-side/2, cy-side/2, cx-side/2+side, cy-side/2+side).Intersect(bounds)
}

func segmentCrop(ctx context.Context, seg segmentRunner, img *image.NRGBA, crop image.Rectangle) ([]float32, error) {
	input, err := SegmenterRGB(img.SubImage(crop))
	if err != nil {
		return nil, err
	}
	raw, err := seg.Run(ctx, input)
	if err != nil {
		return nil, err
	}
	return FaceSkinConfidence(raw)
}

// faceSkinSupport is the fraction of the central part of a face box (the middle
// 60 % by 70 %, which holds eyes, nose and mouth and excludes hair and
// background at the corners) that the segmenter labels face skin.
func faceSkinSupport(confidence []float32, crop, face image.Rectangle) float64 {
	inner := image.Rect(
		face.Min.X+face.Dx()*20/100, face.Min.Y+face.Dy()*15/100,
		face.Max.X-face.Dx()*20/100, face.Max.Y-face.Dy()*15/100,
	).Intersect(crop)
	if inner.Empty() || len(confidence) != segmenterWidth*segmenterHeight {
		return 0
	}
	var hit, total int
	for y := inner.Min.Y; y < inner.Max.Y; y++ {
		for x := inner.Min.X; x < inner.Max.X; x++ {
			fx := int(float64(x-crop.Min.X) * segmenterWidth / float64(crop.Dx()))
			fy := int(float64(y-crop.Min.Y) * segmenterHeight / float64(crop.Dy()))
			fx, fy = max(0, min(segmenterWidth-1, fx)), max(0, min(segmenterHeight-1, fy))
			total++
			if confidence[fy*segmenterWidth+fx] >= 0.5 {
				hit++
			}
		}
	}
	return float64(hit) / float64(total)
}
