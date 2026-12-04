package vision

import (
	"errors"
	"image"
	"image/color"
	"math"
)

const (
	detectorWidth       = 128
	detectorHeight      = 128
	detectorInputN      = detectorWidth * detectorHeight * 3
	detectorAnchorCount = 896
	detectorBoxValues   = 16
	detectorBoxOutputN  = detectorAnchorCount * detectorBoxValues
	faceScoreThreshold  = 0.5
	faceNMSIoU          = 0.3
)

// LetterboxRGB converts an image into the pinned BlazeFace input tensor. It
// preserves aspect ratio, centers the image, fills padding with normalized 0,
// and returns the source-to-input scale and padding for output mapping.
func LetterboxRGB(src image.Image) ([]float32, float64, float64, float64, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, 0, 0, 0, errors.New("vision: cannot preprocess an empty image")
	}
	bounds := src.Bounds()
	scale := math.Min(float64(detectorWidth)/float64(bounds.Dx()), float64(detectorHeight)/float64(bounds.Dy()))
	w := int(math.Round(float64(bounds.Dx()) * scale))
	h := int(math.Round(float64(bounds.Dy()) * scale))
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	left := (detectorWidth - w) / 2
	top := (detectorHeight - h) / 2
	input := make([]float32, detectorInputN)
	for y := 0; y < h; y++ {
		sy := bounds.Min.Y + min(bounds.Dy()-1, int(float64(y)/scale))
		for x := 0; x < w; x++ {
			sx := bounds.Min.X + min(bounds.Dx()-1, int(float64(x)/scale))
			c := color.NRGBAModel.Convert(src.At(sx, sy)).(color.NRGBA)
			i := ((top+y)*detectorWidth + left + x) * 3
			input[i] = float32(c.R)/127.5 - 1
			input[i+1] = float32(c.G)/127.5 - 1
			input[i+2] = float32(c.B)/127.5 - 1
		}
	}
	return input, scale, float64(left), float64(top), nil
}

// DecodeFaces converts BlazeFace regressions and logits into source-image
// coordinates. Keypoints retain the model order: eyes, nose, mouth, tragions.
func DecodeFaces(boxes, scores []float32, source image.Rectangle, scale, padX, padY float64) ([]Face, error) {
	if len(boxes) != detectorBoxOutputN || len(scores) != detectorAnchorCount || source.Empty() || scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return nil, errors.New("vision: invalid BlazeFace output or transform")
	}
	return decodeFacesWithAnchors(blazeFaceAnchors(), boxes, scores, source, scale, padX, padY)
}

func decodeFacesWithAnchors(anchors []faceAnchor, boxes, scores []float32, source image.Rectangle, scale, padX, padY float64) ([]Face, error) {
	if len(anchors) != detectorAnchorCount {
		return nil, errors.New("vision: invalid BlazeFace anchor table")
	}
	candidates := make([]faceCandidate, 0, 8)
	for i := 0; i < detectorAnchorCount; i++ {
		logit := float64(scores[i])
		if math.IsNaN(logit) || math.IsInf(logit, 0) {
			return nil, errors.New("vision: invalid face detector score")
		}
		probability := 1 / (1 + math.Exp(-max(-100.0, min(100.0, logit))))
		if probability < faceScoreThreshold {
			continue
		}
		r := boxes[i*detectorBoxValues : (i+1)*detectorBoxValues]
		extreme := false
		for _, v := range r {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return nil, errors.New("vision: invalid face detector regression")
			}
			extreme = extreme || math.Abs(float64(v)) > 1000
		}
		if extreme {
			continue // a degenerate regression is not a face; it is not a model failure either
		}
		cx := float64(r[0])/detectorWidth + anchors[i].x
		cy := float64(r[1])/detectorHeight + anchors[i].y
		w := float64(r[2]) / detectorWidth
		h := float64(r[3]) / detectorHeight
		if w <= 0 || h <= 0 || w > 4 || h > 4 {
			continue
		}
		left := (cx - w/2) * detectorWidth
		top := (cy - h/2) * detectorHeight
		right := (cx + w/2) * detectorWidth
		bottom := (cy + h/2) * detectorHeight
		c := faceCandidate{score: probability, box: [4]float64{left - padX, top - padY, right - padX, bottom - padY}}
		for k := 0; k < 6; k++ {
			c.points[k] = [2]float64{(float64(r[4+k*2])/detectorWidth+anchors[i].x)*detectorWidth - padX, (float64(r[5+k*2])/detectorHeight+anchors[i].y)*detectorHeight - padY}
			c.points[k][0] = c.points[k][0]/scale + float64(source.Min.X)
			c.points[k][1] = c.points[k][1]/scale + float64(source.Min.Y)
		}
		for j := range c.box {
			c.box[j] /= scale
			if j == 0 || j == 2 {
				c.box[j] += float64(source.Min.X)
			} else {
				c.box[j] += float64(source.Min.Y)
			}
		}
		candidates = append(candidates, c)
	}
	kept := weightedNMS(candidates, faceNMSIoU)
	faces := make([]Face, 0, len(kept))
	for _, c := range kept {
		left := max(float64(source.Min.X), min(float64(source.Max.X), c.box[0]))
		top := max(float64(source.Min.Y), min(float64(source.Max.Y), c.box[1]))
		right := max(float64(source.Min.X), min(float64(source.Max.X), c.box[2]))
		bottom := max(float64(source.Min.Y), min(float64(source.Max.Y), c.box[3]))
		if right-left < 2 || bottom-top < 2 {
			continue
		}
		face := Face{Bounds: image.Rect(int(math.Floor(left)), int(math.Floor(top)), int(math.Ceil(right)), int(math.Ceil(bottom))), Confidence: float32(c.score)}
		for _, p := range c.points {
			face.Landmarks = append(face.Landmarks, Landmark{X: float32(max(float64(source.Min.X), min(float64(source.Max.X), p[0]))), Y: float32(max(float64(source.Min.Y), min(float64(source.Max.Y), p[1]))), Confidence: float32(c.score)})
		}
		faces = append(faces, face)
	}
	return faces, nil
}

type faceAnchor struct{ x, y float64 }
type faceCandidate struct {
	box    [4]float64
	points [6][2]float64
	score  float64
}

// blazeFaceAnchors reproduces the MediaPipe SSD anchor table for the short
// range model (4 layers, strides 8/16/16/16, one aspect ratio, interpolated
// scale => 2 anchors per layer cell). MediaPipe merges consecutive layers
// that share a stride into one feature map and emits anchors cell by cell:
// the three stride-16 layers therefore contribute 6 anchors per 8x8 cell, with
// all six at the same centre, not three separate 8x8x2 blocks.
func blazeFaceAnchors() []faceAnchor {
	anchors := make([]faceAnchor, 0, detectorAnchorCount)
	appendLayer := func(stride, perCell int) {
		grid := detectorWidth / stride
		for y := 0; y < grid; y++ {
			for x := 0; x < grid; x++ {
				for range perCell {
					anchors = append(anchors, faceAnchor{(float64(x) + 0.5) / float64(grid), (float64(y) + 0.5) / float64(grid)})
				}
			}
		}
	}
	appendLayer(8, 2)
	appendLayer(16, 6)
	return anchors
}

// legacyLayerMajorAnchors is the PE-2 (pre-3.0) ordering, kept only so tests
// can demonstrate that it is wrong.
func legacyLayerMajorAnchors() []faceAnchor {
	anchors := make([]faceAnchor, 0, detectorAnchorCount)
	for _, stride := range []int{8, 16, 16, 16} {
		grid := detectorWidth / stride
		for y := 0; y < grid; y++ {
			for x := 0; x < grid; x++ {
				for range 2 {
					anchors = append(anchors, faceAnchor{(float64(x) + 0.5) / float64(grid), (float64(y) + 0.5) / float64(grid)})
				}
			}
		}
	}
	return anchors
}

func weightedNMS(input []faceCandidate, threshold float64) []faceCandidate {
	remaining := append([]faceCandidate(nil), input...)
	kept := make([]faceCandidate, 0, len(input))
	for len(remaining) > 0 {
		best := 0
		for i := 1; i < len(remaining); i++ {
			if remaining[i].score > remaining[best].score {
				best = i
			}
		}
		anchor := remaining[best]
		remaining = append(remaining[:best], remaining[best+1:]...)
		group := []faceCandidate{anchor}
		next := remaining[:0]
		for _, c := range remaining {
			if boxIoU(anchor.box, c.box) > threshold {
				group = append(group, c)
			} else {
				next = append(next, c)
			}
		}
		remaining = next
		var weight, sum float64
		for _, c := range group {
			weight += c.score
			sum += c.score
		}
		for k := range anchor.box {
			var v float64
			for _, c := range group {
				v += c.box[k] * c.score
			}
			anchor.box[k] = v / weight
		}
		for k := range anchor.points {
			for dim := range 2 {
				var v float64
				for _, c := range group {
					v += c.points[k][dim] * c.score
				}
				anchor.points[k][dim] = v / weight
			}
		}
		anchor.score = sum / float64(len(group))
		kept = append(kept, anchor)
	}
	return kept
}

func boxIoU(a, b [4]float64) float64 {
	l := max(a[0], b[0])
	t := max(a[1], b[1])
	r := min(a[2], b[2])
	bot := min(a[3], b[3])
	intersection := max(0, r-l) * max(0, bot-t)
	union := max(0, a[2]-a[0])*max(0, a[3]-a[1]) + max(0, b[2]-b[0])*max(0, b[3]-b[1]) - intersection
	if union <= 0 {
		return 0
	}
	return intersection / union
}
