package vision

import (
	"errors"
	"image"
	"image/color"
	"math"
	"sort"
)

// Feature protection (PE-3.0).
//
// The semantic "face skin" class also covers eyebrows, lashes, beards, the frames
// of glasses and the lips, and PE-2 clipped the mask to the detector's rectangular
// box (flat seams at the forehead and chin) and carved only six round holes. The
// retouch then smoothed beards and glasses frames and left hard edges.
//
// This stage turns the segmenter's confidence into the final per-face alpha:
//
//  1. region of interest: the detector box, grown to take in forehead, ears and
//     jaw, instead of the box itself;
//  2. a per-face skin model: median luminance and chroma of the pixels the
//     segmenter is sure about (cheeks, forehead, nose bridge);
//  3. outlier protection relative to that model: much darker pixels (brows, lashes,
//     beard, hair, glasses frames, pupils, shadow edges), much brighter low-chroma
//     pixels (teeth, specular glare, glasses reflections) and pixels whose chroma
//     is far from the skin's (lips, lipstick, eye shadow) are removed;
//  4. the six keypoint ellipses (eyes, nose, mouth, ears) stay as a second
//     safeguard but are applied with a soft falloff;
//  5. the result is feathered so no seam or disc edge reaches the retouch.
//
// It uses only the models already bundled; it adds no inference.

const (
	roiGrowSides  = 0.10 // each side, relative to the face width
	roiGrowTop    = 0.22 // forehead, relative to the face height
	roiGrowBottom = 0.08 // jaw line
	// A pixel is protected progressively as its luminance falls from darkStart to
	// darkEnd times the face's skin luminance.
	darkStart = 0.80
	darkEnd   = 0.58
	// ... or rises from brightStart to brightEnd times it while staying low-chroma.
	brightStart = 1.28
	brightEnd   = 1.55
	// chromaStart/chromaEnd are CbCr distances (8-bit units) from the skin median.
	chromaStart = 14.0
	chromaEnd   = 30.0
	// minCorePixels is the least number of confident pixels needed to model skin.
	minCorePixels = 64
)

type skinModel struct {
	y, cb, cr float64
}

// rgbToYCbCr returns BT.601 full-range components in 0..255.
func rgbToYCbCr(r, g, b uint8) (float64, float64, float64) {
	fr, fg, fb := float64(r), float64(g), float64(b)
	return 0.299*fr + 0.587*fg + 0.114*fb,
		128 - 0.168736*fr - 0.331264*fg + 0.5*fb,
		128 + 0.5*fr - 0.418688*fg - 0.081312*fb
}

func ramp(v, start, end float64) float64 {
	if start == end {
		return 0
	}
	t := (v - start) / (end - start)
	return math.Max(0, math.Min(1, t))
}

func median(v []float64) float64 {
	sort.Float64s(v)
	return v[len(v)/2]
}

// modelSkin estimates the face's own skin colour from the pixels the segmenter
// is confident about in the central part of the face. ok is false when there are
// too few of them to trust.
func modelSkin(img *image.NRGBA, crop, face image.Rectangle, confidence []float32) (skinModel, bool) {
	inner := image.Rect(
		face.Min.X+face.Dx()*20/100, face.Min.Y+face.Dy()*15/100,
		face.Max.X-face.Dx()*20/100, face.Max.Y-face.Dy()*15/100,
	).Intersect(crop).Intersect(img.Bounds())
	if inner.Empty() {
		return skinModel{}, false
	}
	step := max(1, int(math.Sqrt(float64(inner.Dx()*inner.Dy())/4000)))
	var ys, cbs, crs []float64
	for y := inner.Min.Y; y < inner.Max.Y; y += step {
		for x := inner.Min.X; x < inner.Max.X; x += step {
			if confidenceAt(confidence, crop, x, y) < 0.85 {
				continue
			}
			c := img.NRGBAAt(x, y)
			yy, cb, cr := rgbToYCbCr(c.R, c.G, c.B)
			ys, cbs, crs = append(ys, yy), append(cbs, cb), append(crs, cr)
		}
	}
	if len(ys) < minCorePixels {
		return skinModel{}, false
	}
	return skinModel{y: median(ys), cb: median(cbs), cr: median(crs)}, true
}

func confidenceAt(confidence []float32, crop image.Rectangle, x, y int) float32 {
	fx := int(float64(x-crop.Min.X) * segmenterWidth / float64(crop.Dx()))
	fy := int(float64(y-crop.Min.Y) * segmenterHeight / float64(crop.Dy()))
	fx, fy = max(0, min(segmenterWidth-1, fx)), max(0, min(segmenterHeight-1, fy))
	return confidence[fy*segmenterWidth+fx]
}

// protection is how strongly a pixel should be excluded from retouching, 0..1.
func (m skinModel) protection(y, cb, cr float64) float64 {
	rel := y / math.Max(m.y, 30)
	dark := ramp(1-rel, 1-darkStart, 1-darkEnd)
	dc := math.Hypot(cb-m.cb, cr-m.cr)
	chroma := ramp(dc, chromaStart, chromaEnd)
	bright := ramp(rel, brightStart, brightEnd)
	if dc > chromaStart*1.5 { // a bright but strongly coloured pixel is skin in highlight or makeup, handled by chroma
		bright = 0
	}
	return math.Max(dark, math.Max(chroma, bright))
}

// softEllipse is 1 outside the ellipse's outer edge and 0 inside its inner edge,
// with a smooth ramp in between (the PE-2 holes were binary).
func softEllipse(dx, dy float64) float64 {
	return ProtectedKeep(math.Hypot(dx, dy))
}

// ProtectedKeep is how much of an effect may reach a point that is d away from a
// landmark, in units of that landmark's ProtectedRadii ellipse: none inside it,
// all of it from a quarter beyond, a linear ramp in between. It is the same edge
// refineFaceMask gives the still pipeline's mask.
func ProtectedKeep(d float64) float64 { return ramp(d, 0.75, 1.25) }

// ProtectedRadii is the ellipse kept out of the skin mask around landmark i, as
// fractions of the face box. Landmark order: left eye, right eye, nose, mouth,
// left tragion, right tragion.
func ProtectedRadii(i int) (rx, ry float64) {
	switch i {
	case 2:
		return 0.07, 0.06 // the nose is skin; only its tip and nostrils are shadowed
	case 3:
		return 0.18, 0.10
	case 4, 5:
		return 0.06, 0.075
	}
	return 0.095, 0.085
}

func softProtectedFeature(x, y float64, face Face) float64 {
	w, h := float64(face.Bounds.Dx()), float64(face.Bounds.Dy())
	keep := 1.0
	for i, p := range face.Landmarks {
		rx, ry := ProtectedRadii(i)
		keep = math.Min(keep, softEllipse((x-float64(p.X))/(w*rx), (y-float64(p.Y))/(h*ry)))
	}
	return keep
}

// ProtectionMap marks, for diagnostics, the keypoint areas (eyes, nose, mouth,
// ears) that refineFaceMask keeps out of the skin mask: 255 is fully protected.
// The colour- and luminance-based protection has no separate map; it shows as
// gaps in the skin mask itself.
func ProtectionMap(bounds image.Rectangle, faces []Face) *image.Gray {
	out := image.NewGray(bounds)
	for _, f := range faces {
		if f.Bounds.Empty() || len(f.Landmarks) != 6 {
			continue
		}
		roi := faceROI(f.Bounds, bounds)
		for y := roi.Min.Y; y < roi.Max.Y; y++ {
			for x := roi.Min.X; x < roi.Max.X; x++ {
				if v := grayFromUnit(1 - softProtectedFeature(float64(x)+0.5, float64(y)+0.5, f)); v.Y > out.GrayAt(x, y).Y {
					out.SetGray(x, y, v)
				}
			}
		}
	}
	return out
}

// faceROI grows the detector box to include forehead, ears and jaw, clipped to
// the segmented crop.
func faceROI(face, crop image.Rectangle) image.Rectangle {
	w, h := float64(face.Dx()), float64(face.Dy())
	return image.Rect(
		face.Min.X-int(w*roiGrowSides), face.Min.Y-int(h*roiGrowTop),
		face.Max.X+int(w*roiGrowSides), face.Max.Y+int(h*roiGrowBottom),
	).Intersect(crop)
}

// refineFaceMask writes one face's final alpha into mask (the largest value wins
// where faces overlap). img is the photograph the confidence was computed for.
func refineFaceMask(mask *image.Gray, img *image.NRGBA, crop image.Rectangle, f Face, confidence []float32) error {
	_, err := refineFaceMaskTone(mask, img, crop, f, confidence)
	return err
}

// SkinTone is a face's own skin colour: the median 8-bit Y, Cb and Cr of the
// pixels the segmenter is sure about. A live retouch checks the current frame
// against it, with the same limits that kept the mask off dark, bright and
// differently coloured pixels. OK is false when too few pixels could say.
type SkinTone struct {
	Y, Cb, Cr float64
	OK        bool
}

// refineFaceMaskTone is refineFaceMask that also returns the skin colour it used.
func refineFaceMaskTone(mask *image.Gray, img *image.NRGBA, crop image.Rectangle, f Face, confidence []float32) (SkinTone, error) {
	if f.Bounds.Empty() || len(f.Landmarks) != 6 || crop.Empty() {
		return SkinTone{}, nil
	}
	if len(confidence) != segmenterWidth*segmenterHeight {
		return SkinTone{}, errors.New("vision: invalid skin confidence")
	}
	roi := faceROI(f.Bounds, crop).Intersect(mask.Bounds())
	if roi.Empty() {
		return SkinTone{}, nil
	}
	model, haveModel := modelSkin(img, crop, f.Bounds, confidence)
	tone := SkinTone{Y: model.y, Cb: model.cb, Cr: model.cr, OK: haveModel}
	// Fade the alpha over a band at every ROI side that is not the edge of the
	// segmented crop, so skin that continues past the ROI (a bald forehead) does not
	// end in a straight seam.
	band := math.Max(2, 0.06*float64(max(f.Bounds.Dx(), f.Bounds.Dy())))
	local := image.NewGray(roi)
	for y := roi.Min.Y; y < roi.Max.Y; y++ {
		for x := roi.Min.X; x < roi.Max.X; x++ {
			c, ok := bilinearConfidence(confidence,
				(float64(x-crop.Min.X)+0.5)*segmenterWidth/float64(crop.Dx())-0.5,
				(float64(y-crop.Min.Y)+0.5)*segmenterHeight/float64(crop.Dy())-0.5)
			if !ok {
				return SkinTone{}, errors.New("vision: invalid skin confidence")
			}
			alpha := c * softProtectedFeature(float64(x)+0.5, float64(y)+0.5, f) * roiFade(x, y, roi, crop, band)
			if haveModel && alpha > 0 {
				p := img.NRGBAAt(x, y)
				yy, cb, cr := rgbToYCbCr(p.R, p.G, p.B)
				alpha *= 1 - model.protection(yy, cb, cr)
			}
			local.SetGray(x, y, grayFromUnit(alpha))
		}
	}
	feather(local, max(1, int(math.Round(float64(f.Bounds.Dx())/90))))
	for y := roi.Min.Y; y < roi.Max.Y; y++ {
		for x := roi.Min.X; x < roi.Max.X; x++ {
			if v := local.GrayAt(x, y).Y; v > mask.GrayAt(x, y).Y {
				mask.SetGray(x, y, local.GrayAt(x, y))
			}
		}
	}
	return tone, nil
}

// roiFade is 1 inside the ROI and falls to 0 at a side of the ROI that is not also
// a side of the segmented crop.
func roiFade(x, y int, roi, crop image.Rectangle, band float64) float64 {
	fade := 1.0
	edge := func(dist int, interior bool) {
		if interior {
			fade = math.Min(fade, ramp(float64(dist)+0.5, 0, band))
		}
	}
	edge(x-roi.Min.X, roi.Min.X > crop.Min.X)
	edge(roi.Max.X-1-x, roi.Max.X < crop.Max.X)
	edge(y-roi.Min.Y, roi.Min.Y > crop.Min.Y)
	edge(roi.Max.Y-1-y, roi.Max.Y < crop.Max.Y)
	return fade
}

func grayFromUnit(v float64) color.Gray {
	return color.Gray{Y: uint8(math.Round(math.Max(0, math.Min(1, v)) * 255))}
}

// feather softens a mask with three box-blur passes (an approximation of a
// Gaussian) of the given radius, so no seam, disc or feature edge is hard.
func feather(m *image.Gray, radius int) {
	b := m.Bounds()
	if radius < 1 || b.Dx() < 3 || b.Dy() < 3 {
		return
	}
	tmp := make([]float32, b.Dx()*b.Dy())
	cur := make([]float32, b.Dx()*b.Dy())
	for i := range cur {
		cur[i] = float32(m.Pix[(i/b.Dx())*m.Stride+i%b.Dx()])
	}
	for pass := 0; pass < 3; pass++ {
		boxBlurH(cur, tmp, b.Dx(), b.Dy(), radius)
		boxBlurV(tmp, cur, b.Dx(), b.Dy(), radius)
	}
	for i, v := range cur {
		m.Pix[(i/b.Dx())*m.Stride+i%b.Dx()] = uint8(math.Round(float64(v)))
	}
}

func boxBlurH(src, dst []float32, w, h, r int) {
	for y := 0; y < h; y++ {
		row := src[y*w : (y+1)*w]
		var sum float32
		n := 0
		for x := 0; x < min(r, w); x++ {
			sum += row[x]
			n++
		}
		for x := 0; x < w; x++ {
			if x+r < w {
				sum += row[x+r]
				n++
			}
			if x-r-1 >= 0 {
				sum -= row[x-r-1]
				n--
			}
			dst[y*w+x] = sum / float32(n)
		}
	}
}

func boxBlurV(src, dst []float32, w, h, r int) {
	for x := 0; x < w; x++ {
		var sum float32
		n := 0
		for y := 0; y < min(r, h); y++ {
			sum += src[y*w+x]
			n++
		}
		for y := 0; y < h; y++ {
			if y+r < h {
				sum += src[(y+r)*w+x]
				n++
			}
			if y-r-1 >= 0 {
				sum -= src[(y-r-1)*w+x]
				n--
			}
			dst[y*w+x] = sum / float32(n)
		}
	}
}
