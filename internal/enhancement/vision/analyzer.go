package vision

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"sort"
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
		for x := 0; x < segmenterWidth; x++ {
			c := bilinearNRGBA(src, b, (float64(x)+0.5)*float64(b.Dx())/segmenterWidth-0.5, (float64(y)+0.5)*float64(b.Dy())/segmenterHeight-0.5)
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
// protection regions around BlazeFace's six sparse keypoints. The confidence
// grid covers the whole of src.
func ComposeFaceSkinMask(src image.Rectangle, faces []Face, confidence []float32) (*image.Gray, error) {
	if src.Empty() || len(confidence) != segmenterWidth*segmenterHeight {
		return nil, errors.New("vision: invalid mask composition inputs")
	}
	mask := image.NewGray(src)
	for _, f := range faces {
		if err := composeFaceInto(mask, src, f, confidence); err != nil {
			return nil, err
		}
	}
	return mask, nil
}

// composeFaceInto writes one face's skin confidence into mask. The 256x256
// confidence grid covers crop (the region that was segmented), so a face is
// resolved from a crop around it rather than from a downscaled whole photograph.
func composeFaceInto(mask *image.Gray, crop image.Rectangle, f Face, confidence []float32) error {
	if f.Bounds.Empty() || len(f.Landmarks) != 6 || crop.Empty() {
		return nil
	}
	area := f.Bounds.Intersect(crop).Intersect(mask.Bounds())
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if protectedFeature(float64(x)+0.5, float64(y)+0.5, f) {
				continue
			}
			fx := (float64(x-crop.Min.X)+0.5)*segmenterWidth/float64(crop.Dx()) - 0.5
			fy := (float64(y-crop.Min.Y)+0.5)*segmenterHeight/float64(crop.Dy()) - 0.5
			v, ok := bilinearConfidence(confidence, fx, fy)
			if !ok {
				return errors.New("vision: invalid skin confidence")
			}
			alpha := uint8(math.Round(v * 255))
			if p := mask.PixOffset(x, y); alpha > mask.Pix[p] {
				mask.Pix[p] = alpha
			}
		}
	}
	return nil
}

func bilinearConfidence(confidence []float32, x, y float64) (float64, bool) {
	x = max(0, min(float64(segmenterWidth-1), x))
	y = max(0, min(float64(segmenterHeight-1), y))
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	x1, y1 := min(segmenterWidth-1, x0+1), min(segmenterHeight-1, y0+1)
	tx, ty := x-float64(x0), y-float64(y0)
	values := [4]float64{
		float64(confidence[y0*segmenterWidth+x0]),
		float64(confidence[y0*segmenterWidth+x1]),
		float64(confidence[y1*segmenterWidth+x0]),
		float64(confidence[y1*segmenterWidth+x1]),
	}
	for _, value := range values {
		if !validScore(value) || value < 0 || value > 1 {
			return 0, false
		}
	}
	top := values[0] + (values[1]-values[0])*tx
	bottom := values[2] + (values[3]-values[2])*tx
	return top + (bottom-top)*ty, true
}

func bilinearNRGBA(src image.Image, bounds image.Rectangle, x, y float64) color.NRGBA {
	x += float64(bounds.Min.X)
	y += float64(bounds.Min.Y)
	x = max(float64(bounds.Min.X), min(float64(bounds.Max.X-1), x))
	y = max(float64(bounds.Min.Y), min(float64(bounds.Max.Y-1), y))
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	x1, y1 := min(bounds.Max.X-1, x0+1), min(bounds.Max.Y-1, y0+1)
	tx, ty := x-float64(x0), y-float64(y0)
	c00 := color.NRGBAModel.Convert(src.At(x0, y0)).(color.NRGBA)
	c10 := color.NRGBAModel.Convert(src.At(x1, y0)).(color.NRGBA)
	c01 := color.NRGBAModel.Convert(src.At(x0, y1)).(color.NRGBA)
	c11 := color.NRGBAModel.Convert(src.At(x1, y1)).(color.NRGBA)
	channel := func(a, b, c, d uint8) uint8 {
		top := float64(a) + (float64(b)-float64(a))*tx
		bottom := float64(c) + (float64(d)-float64(c))*tx
		return uint8(math.Round(top + (bottom-top)*ty))
	}
	return color.NRGBA{R: channel(c00.R, c10.R, c01.R, c11.R), G: channel(c00.G, c10.G, c01.G, c11.G), B: channel(c00.B, c10.B, c01.B, c11.B), A: channel(c00.A, c10.A, c01.A, c11.A)}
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
	return analyzeWith(ctx, src, detector, segmenter)
}

func analyzeWith(ctx context.Context, src image.Image, detector faceRunner, segmenter segmentRunner) (Analysis, error) {
	img := asNRGBA(src)
	candidates, err := DetectFaces(ctx, detector, img)
	if err != nil {
		return Analysis{}, err
	}
	// largest faces first: they are the subjects, and the per-face cost is bounded
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].Bounds.Dx()*candidates[i].Bounds.Dy() > candidates[j].Bounds.Dx()*candidates[j].Bounds.Dy()
	})
	if len(candidates) > maxAnalyzedFaces {
		candidates = candidates[:maxAnalyzedFaces]
	}
	mask := image.NewGray(img.Bounds())
	var faces []Face
	for _, f := range candidates {
		crop := faceCrop(f.Bounds, img.Bounds())
		confidence, err := segmentCrop(ctx, segmenter, img, crop)
		if err != nil {
			return Analysis{}, err
		}
		f.SkinSupport = float32(faceSkinSupport(confidence, crop, f.Bounds))
		if f.SkinSupport < minFaceSkinSupport {
			continue // the detector fired on something that is not a face (a dark doorway, a shirt)
		}
		if err := composeFaceInto(mask, crop, f, confidence); err != nil {
			return Analysis{}, err
		}
		faces = append(faces, f)
	}
	if len(faces) == 0 {
		return Analysis{}, nil
	}
	return Analysis{Faces: faces, SkinMask: mask}, nil
}
