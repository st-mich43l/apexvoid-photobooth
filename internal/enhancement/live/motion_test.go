package live

import (
	"math"
	"math/rand"
	"testing"
)

// followByPixel is the first, slower version of follow: every sample is a clamped
// bilinear lookup. The test below holds the faster one to it. ok is false when the
// neighbourhood has no texture to match or the point leaves the picture.
func followByPixel(from, to *pyramid, p Point) (Point, bool) {
	const n = (2*flowRadius + 1) * (2*flowRadius + 1)
	var tmpl, ix, iy [n]float32
	var gx, gy float32 // displacement carried down the pyramid
	textured := false
	for l := flowLevels - 1; l >= 0; l-- {
		a, b := from[l], to[l]
		scale := float32(int(1) << l)
		px, py := (float32(p.X)+0.5)/scale-0.5, (float32(p.Y)+0.5)/scale-0.5
		var xx, xy, yy float32
		i := 0
		for dy := -flowRadius; dy <= flowRadius; dy++ {
			for dx := -flowRadius; dx <= flowRadius; dx++ {
				x, y := px+float32(dx), py+float32(dy)
				tmpl[i] = a.at(x, y)
				ix[i] = (a.at(x+1, y) - a.at(x-1, y)) / 2
				iy[i] = (a.at(x, y+1) - a.at(x, y-1)) / 2
				xx += ix[i] * ix[i]
				xy += ix[i] * iy[i]
				yy += iy[i] * iy[i]
				i++
			}
		}
		det := xx*yy - xy*xy
		var dxl, dyl float32
		// the smaller eigenvalue per pixel says whether both directions are fixed
		minEig := (xx + yy - float32(math.Sqrt(float64((xx-yy)*(xx-yy)+4*xy*xy)))) / (2 * n)
		if det > 1e-3 && minEig > 1 {
			textured = true
			for it := 0; it < flowIter; it++ {
				var bx, by float32
				i := 0
				for dy := -flowRadius; dy <= flowRadius; dy++ {
					for dx := -flowRadius; dx <= flowRadius; dx++ {
						diff := tmpl[i] - b.at(px+gx+dxl+float32(dx), py+gy+dyl+float32(dy))
						bx += diff * ix[i]
						by += diff * iy[i]
						i++
					}
				}
				sx, sy := (yy*bx-xy*by)/det, (xx*by-xy*bx)/det
				dxl, dyl = dxl+sx, dyl+sy
				if sx*sx+sy*sy < 0.001 {
					break
				}
			}
		}
		gx, gy = gx+dxl, gy+dyl
		if l > 0 {
			gx, gy = gx*2, gy*2
		}
	}
	q := Point{p.X + float64(gx), p.Y + float64(gy)}
	ok := textured && q.X >= 0 && q.Y >= 0 && q.X <= float64(to[0].w-1) && q.Y <= float64(to[0].h-1)
	return q, ok
}


// The patch-wise follow must give the flow of the per-pixel one, everywhere in
// the picture, including its edges and for large and small movements.
func TestFollowMatchesPerPixelSampling(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	worst, n, differing := 0.0, 0, 0
	for _, shift := range []Point{{0, 0}, {1.5, -0.5}, {6, 3}, {-11, 7}, {20, -15}} {
		a, _, _, _ := planesOf(yuv(synth(320, 180, Point{}, disc{x: 140, y: 90, r: 40}, disc{x: 230, y: 60, r: 25, tex: 1})))
		b, _, _, _ := planesOf(yuv(synth(320, 180, shift, disc{x: 140 + shift.X, y: 90 + shift.Y, r: 40}, disc{x: 230 + shift.X, y: 60 + shift.Y, r: 25, tex: 1})))
		from, to := buildPyramid(shrinkLuma(a, 1)), buildPyramid(shrinkLuma(b, 1))
		for i := 0; i < 300; i++ {
			p := Point{r.Float64() * 319, r.Float64() * 179} // including the border
			q1, ok1 := follow(&from, &to, p)
			q2, ok2 := followByPixel(&from, &to, p)
			n++
			if ok1 != ok2 {
				differing++
				continue
			}
			if d := math.Hypot(q1.X-q2.X, q1.Y-q2.Y); d > worst {
				worst = d
			}
		}
	}
	t.Logf("%d points: worst difference %.5f px, %d disagreed on whether the point could be followed", n, worst, differing)
	if worst > 0.05 || differing > n/200 {
		t.Errorf("the faster follow differs from per-pixel sampling: %.4f px, %d of %d", worst, differing, n)
	}
}
