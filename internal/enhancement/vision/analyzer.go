package vision

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
)

// SegmenterRGB resizes a source photograph to the fixed semantic-model input.
// The analysis result is subsequently mapped to source dimensions and gated by
// detected face geometry, so background classes cannot become skin masks.
func SegmenterRGB(src image.Image) ([]float32, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("vision: cannot preprocess an empty image")
	}
	b := src.Bounds()
	input := make([]float32, segmenterInputN)
	for y := 0; y < segmenterHeight; y++ {
		sy := b.Min.Y + min(b.Dy()-1, y*b.Dy()/segmenterHeight)
		for x := 0; x < segmenterWidth; x++ {
			sx := b.Min.X + min(b.Dx()-1, x*b.Dx()/segmenterWidth)
			c := color.NRGBAModel.Convert(src.At(sx, sy)).(color.NRGBA)
			i := (y*segmenterWidth + x) * 3
			input[i] = float32(c.R)/127.5 - 1
			input[i+1] = float32(c.G)/127.5 - 1
			input[i+2] = float32(c.B)/127.5 - 1
		}
	}
	return input, nil
}

// ComposeFaceSkinMask upsamples semantic face-skin confidence to source
// pixels, restricts it to detected face boxes, and removes soft eye/mouth
// protection regions around BlazeFace's six sparse keypoints.
func ComposeFaceSkinMask(src image.Rectangle, faces []Face, confidence []float32) (*image.Gray, error) {
	if src.Empty() || len(confidence) != segmenterWidth*segmenterHeight {
		return nil, errors.New("vision: invalid mask composition inputs")
	}
	mask := image.NewGray(src)
	if len(faces) == 0 {
		return mask, nil
	}
	for _, f := range faces {
		if f.Bounds.Empty() || len(f.Landmarks) != 6 {
			continue
		}
		for y := max(src.Min.Y, f.Bounds.Min.Y); y < min(src.Max.Y, f.Bounds.Max.Y); y++ {
			for x := max(src.Min.X, f.Bounds.Min.X); x < min(src.Max.X, f.Bounds.Max.X); x++ {
				if protectedFeature(float64(x)+0.5, float64(y)+0.5, f) {
					continue
				}
				sx := min(segmenterWidth-1, max(0, (x-src.Min.X)*segmenterWidth/src.Dx()))
				sy := min(segmenterHeight-1, max(0, (y-src.Min.Y)*segmenterHeight/src.Dy()))
				v := confidence[sy*segmenterWidth+sx]
				if !validScore(float64(v)) || v < 0 || v > 1 {
					return nil, errors.New("vision: invalid skin confidence")
				}
				alpha := uint8(math.Round(float64(v) * 255))
				p := mask.PixOffset(x, y)
				if alpha > mask.Pix[p] {
					mask.Pix[p] = alpha
				}
			}
		}
	}
	return mask, nil
}

func protectedFeature(x, y float64, face Face) bool {
	w, h := float64(face.Bounds.Dx()), float64(face.Bounds.Dy())
	// Landmark order: left eye, right eye, nose, mouth, left tragion, right tragion.
	for i, p := range face.Landmarks {
		rx, ry := w*0.095, h*0.085
		switch i {
		case 2:
			rx, ry = w*0.105, h*0.09
		case 3:
			rx, ry = w*0.18, h*0.10
		case 4, 5:
			rx, ry = w*0.06, h*0.075
		}
		dx, dy := (x-float64(p.X))/rx, (y-float64(p.Y))/ry
		if dx*dx+dy*dy <= 1 {
			return true
		}
	}
	return false
}

// AnalyzeImage is shared by runtime analyzers and keeps the no-face case an
// ordinary empty result rather than an initialization failure.
func AnalyzeImage(ctx context.Context, src image.Image, detector *Detector, segmenter *Segmenter) (Analysis, error) {
	if src == nil || src.Bounds().Empty() || detector == nil || segmenter == nil {
		return Analysis{}, errors.New("vision: analyzer is not ready")
	}
	detectorInput, scale, padX, padY, err := LetterboxRGB(src)
	if err != nil {
		return Analysis{}, err
	}
	boxes, scores, err := detector.Run(ctx, detectorInput)
	if err != nil {
		return Analysis{}, err
	}
	faces, err := DecodeFaces(boxes, scores, src.Bounds(), scale, padX, padY)
	if err != nil {
		return Analysis{}, err
	}
	analysis := Analysis{Faces: faces}
	if len(faces) == 0 {
		return analysis, nil
	}
	input, err := SegmenterRGB(src)
	if err != nil {
		return Analysis{}, err
	}
	raw, err := segmenter.Run(ctx, input)
	if err != nil {
		return Analysis{}, err
	}
	confidence, err := FaceSkinConfidence(raw)
	if err != nil {
		return Analysis{}, err
	}
	analysis.SkinMask, err = ComposeFaceSkinMask(src.Bounds(), faces, confidence)
	return analysis, err
}
