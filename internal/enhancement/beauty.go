package enhancement

import (
	"context"
	"image"
	"math"
)

// ApplyBeauty is a deterministic, mask-confined CPU pass. It uses a small
// edge-aware neighborhood, retains high-frequency source detail independently,
// balances only local chroma deviations, and lifts only underexposed masked
// regions. Pixels outside the supplied soft mask are copied exactly.
func ApplyBeauty(ctx context.Context, src image.Image, mask *image.Gray, cfg BeautyConfig) (*image.NRGBA, error) {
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
	rows := make([][]uint8, 3)
	for i := range rows {
		rows[i] = make([]uint8, 4*b.Dx())
	}
	read(rows[0], b.Min.Y)
	if b.Dy() > 1 {
		read(rows[1], b.Min.Y+1)
	}
	for y := 0; y < b.Dy(); y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if y+1 < b.Dy() {
			read(rows[(y+1)%3], b.Min.Y+y+1)
		}
		for x := 0; x < b.Dx(); x++ {
			di := dst.PixOffset(x, y)
			center := rows[y%3][4*x : 4*x+4]
			dst.Pix[di+3] = center[3]
			alpha := float64(mask.GrayAt(mask.Bounds().Min.X+x, mask.Bounds().Min.Y+y).Y) / 255
			if alpha <= 0 {
				copy(dst.Pix[di:di+3], center[:3])
				continue
			}
			r0, g0, b0 := float64(center[0])/255, float64(center[1])/255, float64(center[2])/255
			y0, cb0, cr0 := ycc(r0, g0, b0)
			var sw, sy, scb, scr float64
			for oy := -1; oy <= 1; oy++ {
				yy := y + oy
				if yy < 0 || yy >= b.Dy() {
					continue
				}
				row := rows[yy%3]
				for ox := -1; ox <= 1; ox++ {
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
					d := y1 - y0
					weight := neighborMask * float64(2-absInt(ox)) * float64(2-absInt(oy)) * math.Exp(-(d*d)/0.012)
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
