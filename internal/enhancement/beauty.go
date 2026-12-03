package enhancement

import (
	"context"
	"image"
	"math"
)

const maxBeautyRadius = 5

type beautyRegion struct {
	bounds image.Rectangle
	radius int
}

// ApplyBeauty is a deterministic, mask-confined CPU pass. Without face
// geometry it uses the minimum one-pixel smoothing radius for compatibility.
func ApplyBeauty(ctx context.Context, src image.Image, mask *image.Gray, cfg BeautyConfig) (*image.NRGBA, error) {
	return ApplyBeautyWithRegions(ctx, src, mask, nil, cfg)
}

// ApplyBeautyWithRegions scales the bilateral smoothing radius to each face's
// rendered size. The semantic skin mask remains the authority for which pixels
// may change; face rectangles only control smoothing scale. Pixels outside the
// soft mask are copied exactly. Regions must use src's coordinate space.
func ApplyBeautyWithRegions(ctx context.Context, src image.Image, mask *image.Gray, regions []image.Rectangle, cfg BeautyConfig) (*image.NRGBA, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, ErrInvalidImage
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if mask == nil || mask.Bounds().Dx() != src.Bounds().Dx() || mask.Bounds().Dy() != src.Bounds().Dy() {
		return nil, ErrSkinMaskMissing
	}
	if cfg.Smoothing == 0 && cfg.ToneBalance == 0 && cfg.Illumination == 0 && cfg.RednessCorrection == 0 {
		return copyNRGBA(src), nil
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	read := rowReader(src)
	rows := make([][]uint8, 2*maxBeautyRadius+1)
	loadedRows := make([]int, len(rows))
	for i := range rows {
		rows[i] = make([]uint8, 4*b.Dx())
		loadedRows[i] = -1
	}
	radiusRegions := makeBeautyRegions(b, regions)
	spatialWeights := beautySpatialWeights()
	rangeWeights := beautyRangeWeights()
	for y := 0; y < b.Dy(); y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for sy := max(0, y-maxBeautyRadius); sy <= min(b.Dy()-1, y+maxBeautyRadius); sy++ {
			slot := sy % len(rows)
			if loadedRows[slot] != sy {
				read(rows[slot], b.Min.Y+sy)
				loadedRows[slot] = sy
			}
		}
		for x := 0; x < b.Dx(); x++ {
			di := dst.PixOffset(x, y)
			center := rows[y%len(rows)][4*x : 4*x+4]
			dst.Pix[di+3] = center[3]
			alpha := float64(mask.GrayAt(mask.Bounds().Min.X+x, mask.Bounds().Min.Y+y).Y) / 255
			if alpha <= 0 {
				copy(dst.Pix[di:di+3], center[:3])
				continue
			}
			r0, g0, b0 := float64(center[0])/255, float64(center[1])/255, float64(center[2])/255
			y0, cb0, cr0 := ycc(r0, g0, b0)
			radius := beautyRadiusAt(x+b.Min.X, y+b.Min.Y, radiusRegions)
			var sw, sy, scb, scr float64
			for oy := -radius; oy <= radius; oy++ {
				yy := y + oy
				if yy < 0 || yy >= b.Dy() {
					continue
				}
				row := rows[yy%len(rows)]
				for ox := -radius; ox <= radius; ox++ {
					xx := x + ox
					if xx < 0 || xx >= b.Dx() {
						continue
					}
					neighborMask := float64(mask.GrayAt(mask.Bounds().Min.X+xx, mask.Bounds().Min.Y+yy).Y) / 255
					if neighborMask == 0 {
						continue
					}
					j := xx * 4
					y1, cb1, cr1 := ycc(float64(row[j])/255, float64(row[j+1])/255, float64(row[j+2])/255)
					difference := int(math.Round(math.Abs(y1-y0) * 255))
					weight := neighborMask * spatialWeights[radius][(oy+maxBeautyRadius)*(2*maxBeautyRadius+1)+ox+maxBeautyRadius] * rangeWeights[difference]
					sw += weight
					sy += y1 * weight
					scb += cb1 * weight
					scr += cr1 * weight
				}
			}
			if sw == 0 {
				copy(dst.Pix[di:di+3], center[:3])
				continue
			}
			meanY, meanCB, meanCR := sy/sw, scb/sw, scr/sw
			maskWeight := alpha
			// Bilateral low/mid-frequency reduction with independent texture recovery.
			yOut := y0 + (meanY-y0)*cfg.Smoothing*(1-0.82*cfg.TexturePreservation)*maskWeight
			cbOut := cb0 + (meanCB-cb0)*cfg.ToneBalance*maskWeight
			crOut := cr0 + (meanCR-cr0)*cfg.ToneBalance*maskWeight
			// Correct only local red excess; normal warm undertones remain unchanged.
			redExcess := math.Max(0, cr0-meanCR-0.025)
			crOut -= redExcess * cfg.RednessCorrection * maskWeight
			// Gentle adaptive exposure lift applies only below a conservative luma level.
			under := math.Max(0, 0.48-y0) / 0.48
			yOut += under * cfg.Illumination * 0.12 * maskWeight
			r, g, bl := yccToRGB(yOut, cbOut, crOut)
			dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2] = byte(clampBeauty(r)*255+0.5), byte(clampBeauty(g)*255+0.5), byte(clampBeauty(bl)*255+0.5)
		}
	}
	return dst, nil
}

func makeBeautyRegions(bounds image.Rectangle, regions []image.Rectangle) []beautyRegion {
	result := make([]beautyRegion, 0, len(regions))
	for _, region := range regions {
		radius := faceBeautyRadius(region)
		region = region.Intersect(bounds)
		if region.Empty() {
			continue
		}
		result = append(result, beautyRegion{bounds: region, radius: radius})
	}
	return result
}

func beautyRadiusAt(x, y int, regions []beautyRegion) int {
	radius := 1
	found := false
	for _, region := range regions {
		if image.Pt(x, y).In(region.bounds) && (!found || region.radius < radius) {
			radius = region.radius
			found = true
		}
	}
	return radius
}

func faceBeautyRadius(face image.Rectangle) int {
	if face.Empty() {
		return 1
	}
	// A radius near 0.9% of face height scales with capture and render size;
	// clamping keeps small group faces crisp and caps CPU cost on close-ups.
	radius := int(math.Round(float64(face.Dy()) * 0.009))
	return min(maxBeautyRadius, max(1, radius))
}

func beautySpatialWeights() [maxBeautyRadius + 1][(2*maxBeautyRadius + 1) * (2*maxBeautyRadius + 1)]float64 {
	var weights [maxBeautyRadius + 1][(2*maxBeautyRadius + 1) * (2*maxBeautyRadius + 1)]float64
	for radius := 1; radius <= maxBeautyRadius; radius++ {
		sigma := max(0.75, float64(radius)/1.5)
		for oy := -radius; oy <= radius; oy++ {
			for ox := -radius; ox <= radius; ox++ {
				distance := float64(ox*ox + oy*oy)
				weights[radius][(oy+maxBeautyRadius)*(2*maxBeautyRadius+1)+ox+maxBeautyRadius] = math.Exp(-distance / (2 * sigma * sigma))
			}
		}
	}
	return weights
}

func beautyRangeWeights() [256]float64 {
	var weights [256]float64
	for i := range weights {
		difference := float64(i) / 255
		weights[i] = math.Exp(-(difference * difference) / 0.012)
	}
	return weights
}

func ycc(r, g, b float64) (float64, float64, float64) {
	y := 0.299*r + 0.587*g + 0.114*b
	return y, b - y, r - y
}
func yccToRGB(y, cb, cr float64) (float64, float64, float64) {
	return y + cr, y - 0.344136*cb - 0.714136*cr, y + cb
}
func clampBeauty(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func copyNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	read := rowReader(src)
	row := make([]uint8, 4*b.Dx())
	for y := 0; y < b.Dy(); y++ {
		read(row, b.Min.Y+y)
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+len(row)], row)
	}
	return dst
}
