package enhancement

import (
	"context"
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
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
	return applyBeauty(ctx, src, mask, regions, cfg, min(runtime.GOMAXPROCS(0), 4))
}

// applyBeauty runs the pass on up to workers goroutines. Every output row
// depends only on the source and the mask, so the number of workers never
// changes the pixels.
func applyBeauty(ctx context.Context, src image.Image, mask *image.Gray, regions []image.Rectangle, cfg BeautyConfig, workers int) (*image.NRGBA, error) {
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
	pass := &beautyPass{
		bounds: b, dst: dst, read: rowReader(src), mask: mask, cfg: cfg, regions: makeBeautyRegions(b, regions),
		spatialWeights: beautySpatialWeights(), rangeWeights: beautyRangeWeights(),
	}
	chunks := (b.Dy() + rowsPerChunk - 1) / rowsPerChunk
	var next atomic.Int64
	var wg sync.WaitGroup
	for range max(1, min(workers, chunks)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			window := pass.newWindow()
			for ctx.Err() == nil {
				c := int(next.Add(1) - 1)
				if c >= chunks {
					return
				}
				pass.run(ctx, window, c*rowsPerChunk, min(b.Dy(), (c+1)*rowsPerChunk))
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return dst, nil
}

type beautyPass struct {
	bounds         image.Rectangle
	dst            *image.NRGBA
	read           func([]uint8, int)
	mask           *image.Gray
	cfg            BeautyConfig
	regions        []beautyRegion
	spatialWeights [maxBeautyRadius + 1][(2*maxBeautyRadius + 1) * (2*maxBeautyRadius + 1)]float64
	rangeWeights   [256]float64
}

// beautyWindow is one worker's ring of decoded rows around the row it writes.
type beautyWindow struct {
	rows    [][]uint8
	yccRows [][]float64
	loaded  []int
}

func (p *beautyPass) newWindow() *beautyWindow {
	w := &beautyWindow{rows: make([][]uint8, 2*maxBeautyRadius+1)}
	w.yccRows = make([][]float64, len(w.rows))
	w.loaded = make([]int, len(w.rows))
	for i := range w.rows {
		w.rows[i] = make([]uint8, 4*p.bounds.Dx())
		w.yccRows[i] = make([]float64, 3*p.bounds.Dx())
		w.loaded[i] = -1
	}
	return w
}

// rowHasSkin reports whether any pixel of output row y may change.
func (p *beautyPass) rowHasSkin(y int) bool {
	i := p.mask.PixOffset(p.mask.Bounds().Min.X, p.mask.Bounds().Min.Y+y)
	for _, alpha := range p.mask.Pix[i : i+p.bounds.Dx()] {
		if alpha != 0 {
			return true
		}
	}
	return false
}

func (p *beautyPass) run(ctx context.Context, w *beautyWindow, from, to int) {
	b, dst, read, mask, cfg := p.bounds, p.dst, p.read, p.mask, p.cfg
	rows, yccRows, loadedRows := w.rows, w.yccRows, w.loaded
	radiusRegions, spatialWeights, rangeWeights := p.regions, &p.spatialWeights, &p.rangeWeights
	for y := from; y < to; y++ {
		if ctx.Err() != nil {
			return
		}
		if !p.rowHasSkin(y) {
			read(dst.Pix[y*dst.Stride:y*dst.Stride+4*b.Dx()], b.Min.Y+y)
			continue
		}
		for sy := max(0, y-maxBeautyRadius); sy <= min(b.Dy()-1, y+maxBeautyRadius); sy++ {
			slot := sy % len(rows)
			if loadedRows[slot] != sy {
				read(rows[slot], b.Min.Y+sy)
				row := rows[slot]
				converted := yccRows[slot]
				for x := 0; x < b.Dx(); x++ {
					i := x * 4
					j := x * 3
					converted[j], converted[j+1], converted[j+2] = ycc(float64(row[i])/255, float64(row[i+1])/255, float64(row[i+2])/255)
				}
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
			centerYCC := yccRows[y%len(rows)][3*x : 3*x+3]
			y0, cb0, cr0 := centerYCC[0], centerYCC[1], centerYCC[2]
			radius := beautyRadiusAt(x+b.Min.X, y+b.Min.Y, radiusRegions)
			var sw, sy, scb, scr, fineW, fineY float64
			for oy := -radius; oy <= radius; oy++ {
				yy := y + oy
				if yy < 0 || yy >= b.Dy() {
					continue
				}
				converted := yccRows[yy%len(rows)]
				for ox := -radius; ox <= radius; ox++ {
					xx := x + ox
					if xx < 0 || xx >= b.Dx() {
						continue
					}
					neighborMask := float64(mask.GrayAt(mask.Bounds().Min.X+xx, mask.Bounds().Min.Y+yy).Y) / 255
					if neighborMask == 0 {
						continue
					}
					j := xx * 3
					y1, cb1, cr1 := converted[j], converted[j+1], converted[j+2]
					difference := int(math.Round(math.Abs(y1-y0) * 255))
					weight := neighborMask * spatialWeights[radius][(oy+maxBeautyRadius)*(2*maxBeautyRadius+1)+ox+maxBeautyRadius] * rangeWeights[difference]
					sw += weight
					sy += y1 * weight
					scb += cb1 * weight
					scr += cr1 * weight
					if absInt(ox) <= 1 && absInt(oy) <= 1 {
						fineWeight := neighborMask * spatialWeights[1][(oy+maxBeautyRadius)*(2*maxBeautyRadius+1)+ox+maxBeautyRadius] * rangeWeights[difference]
						fineW += fineWeight
						fineY += y1 * fineWeight
					}
				}
			}
			if sw == 0 {
				copy(dst.Pix[di:di+3], center[:3])
				continue
			}
			meanY, meanCB, meanCR := sy/sw, scb/sw, scr/sw
			maskWeight := alpha
			// Smooth the broader bilateral base, then restore a separately
			// controlled edge-aware fine residual from a 3x3 neighborhood.
			// This keeps TexturePreservation distinct from smoothing strength.
			fineMean := y0
			if fineW > 0 {
				fineMean = fineY / fineW
			}
			fineDetail := y0 - fineMean
			yOut := y0 + (meanY-y0)*cfg.Smoothing*maskWeight
			yOut += fineDetail * cfg.TexturePreservation * 0.5 * cfg.Smoothing * maskWeight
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
