package live

import (
	"math"
	"slices"
)

// Faces are followed between detector results by looking at the picture, not by
// guessing from where they were: a grid of points inside the face box is found
// again in the next frame with pyramidal Lucas-Kanade, then followed back, and
// only points that return to where they started count (Median Flow, Kalal et
// al. 2010). When too few do, the face is reported lost rather than moved.

const (
	planeLong   = 320 // longer side of the image faces are followed in
	flowLevels  = 3
	flowRadius  = 4 // the matching window is 9×9
	flowIter    = 8
	flowGrid    = 7    // points per side inside the face box
	flowBackMax = 1.0  // a point that returns further than this (plane px) is wrong
	flowMinGood = 0.35 // of the points; fewer and the face is lost
	patchSide   = 16
)

type gray struct {
	pix  []uint8
	w, h int
}

type pyramid [flowLevels]gray

// shrinkLuma is the luma plane turned upright with its longer side reduced to
// planeLong, each pixel the average of nine samples of its block.
func shrinkLuma(y plane, o int) gray {
	w, h := y.w, y.h
	if m := max(w, h); m > planeLong {
		w, h = max(1, (w*planeLong+m/2)/m), max(1, (h*planeLong+m/2)/m)
	}
	var xs, ys []int
	sample := func(dst, src int) []int {
		at := make([]int, 3*dst)
		for i := 0; i < dst; i++ {
			for k := 0; k < 3; k++ {
				at[3*i+k] = min(src-1, int((float64(i)+(float64(k)+0.5)/3)*float64(src)/float64(dst)))
			}
		}
		return at
	}
	xs, ys = sample(w, y.w), sample(h, y.h)
	uw, uh := uprightSize(o, w, h)
	out := gray{make([]uint8, uw*uh), uw, uh}
	for oy := 0; oy < uh; oy++ {
		for ox := 0; ox < uw; ox++ {
			sx, sy := storedPixel(o, ox, oy, uw, uh)
			sum := 0
			for j := 0; j < 3; j++ {
				row := y.pix[ys[3*sy+j]*y.stride:]
				sum += int(row[xs[3*sx]]) + int(row[xs[3*sx+1]]) + int(row[xs[3*sx+2]])
			}
			out.pix[oy*uw+ox] = uint8((sum + 4) / 9)
		}
	}
	return out
}

func buildPyramid(base gray) pyramid {
	p := pyramid{base}
	for l := 1; l < flowLevels; l++ {
		src := p[l-1]
		w, h := max(1, src.w/2), max(1, src.h/2)
		dst := gray{make([]uint8, w*h), w, h}
		for y := 0; y < h; y++ {
			a, b := src.pix[min(2*y, src.h-1)*src.w:], src.pix[min(2*y+1, src.h-1)*src.w:]
			for x := 0; x < w; x++ {
				x0, x1 := min(2*x, src.w-1), min(2*x+1, src.w-1)
				dst.pix[y*w+x] = uint8((int(a[x0]) + int(a[x1]) + int(b[x0]) + int(b[x1]) + 2) / 4)
			}
		}
		p[l] = dst
	}
	return p
}

// at samples between pixels, clamping at the edges.
func (g gray) at(x, y float32) float32 {
	if x < 0 {
		x = 0
	} else if x > float32(g.w-1) {
		x = float32(g.w - 1)
	}
	if y < 0 {
		y = 0
	} else if y > float32(g.h-1) {
		y = float32(g.h - 1)
	}
	x0, y0 := int(x), int(y)
	x1, y1 := x0+1, y0+1
	if x1 >= g.w {
		x1 = x0
	}
	if y1 >= g.h {
		y1 = y0
	}
	fx, fy := x-float32(x0), y-float32(y0)
	r0, r1 := g.pix[y0*g.w:], g.pix[y1*g.w:]
	top := float32(r0[x0]) + (float32(r0[x1])-float32(r0[x0]))*fx
	bottom := float32(r1[x0]) + (float32(r1[x1])-float32(r1[x0]))*fx
	return top + (bottom-top)*fy
}

// patch fills dst with the side×side samples of g whose first sample is at
// (x, y), one pixel apart. Every sample has the same fraction, so inside the
// picture the weights are computed once.
func (g gray) patch(x, y float32, side int, dst []float32) {
	x0f, y0f := float32(math.Floor(float64(x))), float32(math.Floor(float64(y)))
	x0, y0 := int(x0f), int(y0f)
	if x0 < 0 || y0 < 0 || x0+side >= g.w || y0+side >= g.h {
		for j := 0; j < side; j++ {
			for i := 0; i < side; i++ {
				dst[j*side+i] = g.at(x+float32(i), y+float32(j))
			}
		}
		return
	}
	fx, fy := x-x0f, y-y0f
	w00, w01, w10, w11 := (1-fx)*(1-fy), fx*(1-fy), (1-fx)*fy, fx*fy
	for j := 0; j < side; j++ {
		r0 := g.pix[(y0+j)*g.w+x0:]
		r1 := g.pix[(y0+j+1)*g.w+x0:]
		out := dst[j*side : j*side+side]
		for i := range out {
			out[i] = w00*float32(r0[i]) + w01*float32(r0[i+1]) + w10*float32(r1[i]) + w11*float32(r1[i+1])
		}
	}
}

// follow finds where the point of from is in to. ok is false when the
// neighbourhood has no texture to match or the point leaves the picture.
func follow(from, to *pyramid, p Point) (Point, bool) {
	const side = 2*flowRadius + 1
	const n = side * side
	const wide = side + 2 // one more pixel all round, for the gradients
	var tmpl, ix, iy [n]float32
	var around [wide * wide]float32
	var cur [n]float32
	var gx, gy float32 // displacement carried down the pyramid
	textured := false
	for l := flowLevels - 1; l >= 0; l-- {
		a, b := from[l], to[l]
		scale := float32(int(1) << l)
		px, py := (float32(p.X)+0.5)/scale-0.5, (float32(p.Y)+0.5)/scale-0.5
		a.patch(px-flowRadius-1, py-flowRadius-1, wide, around[:])
		var xx, xy, yy float32
		i := 0
		for j := 1; j <= side; j++ {
			for k := 1; k <= side; k++ {
				c := j*wide + k
				tmpl[i] = around[c]
				ix[i] = (around[c+1] - around[c-1]) / 2
				iy[i] = (around[c+wide] - around[c-wide]) / 2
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
				b.patch(px+gx+dxl-flowRadius, py+gy+dyl-flowRadius, side, cur[:])
				var bx, by float32
				for i := range cur {
					diff := tmpl[i] - cur[i]
					bx += diff * ix[i]
					by += diff * iy[i]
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

// motion of a face between two frames.
type motion struct {
	box     Box     // where the face is now
	quality float64 // fraction of the points that could be followed there and back
	rot     float64 // in-plane rotation of the face since the previous frame, radians
}

// medianFlow moves box from one frame to the next. ok is false when the picture
// does not support any motion: the face is covered, gone, or moved too far.
func medianFlow(from, to *pyramid, box Box) (motion, bool) {
	var start, end []Point
	var back []float64
	total := 0
	inner := centred(box.Center(), box.W*0.8, box.H*0.8)
	for j := 0; j < flowGrid; j++ {
		for i := 0; i < flowGrid; i++ {
			p := Point{inner.X + (float64(i)+0.5)*inner.W/flowGrid, inner.Y + (float64(j)+0.5)*inner.H/flowGrid}
			if p.X < 0 || p.Y < 0 || p.X > float64(from[0].w-1) || p.Y > float64(from[0].h-1) {
				continue
			}
			total++
			q, ok := follow(from, to, p)
			if !ok {
				continue
			}
			r, ok := follow(to, from, q)
			if !ok {
				continue
			}
			if d := math.Hypot(r.X-p.X, r.Y-p.Y); d <= flowBackMax {
				start, end, back = append(start, p), append(end, q), append(back, d)
			}
		}
	}
	m := motion{box: box}
	if total == 0 {
		return m, false
	}
	m.quality = float64(len(start)) / float64(total)
	if m.quality < flowMinGood || len(start) < 6 {
		return m, false
	}
	// the better half of the points decides
	limit := median(slices.Clone(back))
	var dx, dy []float64
	var a, b []Point
	for i := range start {
		if back[i] <= limit+1e-9 {
			dx, dy = append(dx, end[i].X-start[i].X), append(dy, end[i].Y-start[i].Y)
			a, b = append(a, start[i]), append(b, end[i])
		}
	}
	m.rot = rotation(a, b)
	var ratios []float64
	for i := range a {
		for j := i + 1; j < len(a); j++ {
			if d := math.Hypot(a[i].X-a[j].X, a[i].Y-a[j].Y); d > box.Size()/4 {
				ratios = append(ratios, math.Hypot(b[i].X-b[j].X, b[i].Y-b[j].Y)/d)
			}
		}
	}
	s := 1.0
	if len(ratios) > 0 {
		s = min(1.25, max(0.8, median(ratios)))
	}
	c := box.Center()
	m.box = centred(Point{c.X + median(dx), c.Y + median(dy)}, box.W*s, box.H*s)
	return m, true
}

// rotation is the turn, in radians, that best takes the points a to the points b
// about their centres (least squares over the points). The picture is upright, so
// it is a turn of the head towards a shoulder, which moves the face but does not
// move the mask with it.
func rotation(a, b []Point) float64 {
	if len(a) < 6 || len(a) != len(b) {
		return 0
	}
	var ca, cb Point
	for i := range a {
		ca.X, ca.Y, cb.X, cb.Y = ca.X+a[i].X, ca.Y+a[i].Y, cb.X+b[i].X, cb.Y+b[i].Y
	}
	n := float64(len(a))
	ca, cb = Point{ca.X / n, ca.Y / n}, Point{cb.X / n, cb.Y / n}
	var cross, dot float64
	for i := range a {
		ax, ay, bx, by := a[i].X-ca.X, a[i].Y-ca.Y, b[i].X-cb.X, b[i].Y-cb.Y
		cross += ax*by - ay*bx
		dot += ax*bx + ay*by
	}
	if cross == 0 && dot == 0 {
		return 0
	}
	return math.Atan2(cross, dot)
}

// rollOf is the angle of the line through the eyes of a face, in radians: the
// detector's own, independent evidence of how the head is tilted.
func rollOf(box Box, marks [6]Point) (float64, bool) {
	dx, dy := (marks[1].X-marks[0].X)*box.W, (marks[1].Y-marks[0].Y)*box.H
	if math.Hypot(dx, dy) < 0.15*box.Size() {
		return 0, false
	}
	return math.Atan2(dy, dx), true
}

// angleDiff is the smallest difference between two angles.
func angleDiff(a, b float64) float64 {
	d := math.Mod(a-b, 2*math.Pi)
	if d > math.Pi {
		d -= 2 * math.Pi
	} else if d < -math.Pi {
		d += 2 * math.Pi
	}
	return d
}

func median(v []float64) float64 {
	slices.Sort(v)
	if len(v)%2 == 1 {
		return v[len(v)/2]
	}
	return (v[len(v)/2-1] + v[len(v)/2]) / 2
}

// patch is what a face looks like, reduced to patchSide² and normalised so that
// brightness and contrast changes do not count.
type patch [patchSide * patchSide]float32

func patchOf(g gray, box Box) patch {
	var p patch
	var sum float32
	for j := 0; j < patchSide; j++ {
		for i := 0; i < patchSide; i++ {
			v := g.at(float32(box.X+(float64(i)+0.5)*box.W/patchSide), float32(box.Y+(float64(j)+0.5)*box.H/patchSide))
			p[j*patchSide+i] = v
			sum += v
		}
	}
	mean := sum / float32(len(p))
	var sq float32
	for i := range p {
		p[i] -= mean
		sq += p[i] * p[i]
	}
	if norm := float32(math.Sqrt(float64(sq))); norm > 1 {
		for i := range p {
			p[i] /= norm
		}
	} else {
		p = patch{}
	}
	return p
}

// likeness is the normalised cross-correlation of two patches, -1..1.
func likeness(a, b *patch) float64 {
	var s float32
	for i := range a {
		s += a[i] * b[i]
	}
	return float64(s)
}

// thumb is a coarse picture of the whole frame, for noticing that the scene is
// not the one of a moment ago.
type thumb [16 * 12]float32

func thumbOf(g gray) thumb {
	var t thumb
	for j := 0; j < 12; j++ {
		for i := 0; i < 16; i++ {
			sum, n := 0, 0
			for y := j * g.h / 12; y < (j+1)*g.h/12; y += 2 {
				for x := i * g.w / 16; x < (i+1)*g.w/16; x += 2 {
					sum += int(g.pix[y*g.w+x])
					n++
				}
			}
			if n > 0 {
				t[j*16+i] = float32(sum) / float32(n)
			}
		}
	}
	return t
}

// sceneChanged reports a cut: most of the picture's blocks differ a lot.
func sceneChanged(a, b *thumb) bool {
	different := 0
	for i := range a {
		if d := a[i] - b[i]; d > 28 || d < -28 {
			different++
		}
	}
	return different > len(a)*3/5
}

// oneEuro smooths a value strongly while it rests and hardly at all while it
// moves (Casiez et al. 2012), so boxes do not shimmer and do not trail.
type oneEuro struct {
	set    bool
	x, dx  float64
	cutoff float64 // Hz at rest
	beta   float64 // cutoff added per unit of speed
}

func (f *oneEuro) filter(x, dt float64) float64 {
	if !f.set {
		f.set, f.x, f.dx = true, x, 0
		return x
	}
	alpha := func(cutoff float64) float64 { return 1 / (1 + 1/(2*math.Pi*cutoff*dt)) }
	d := (x - f.x) / dt
	f.dx += alpha(1) * (d - f.dx)
	f.x += alpha(f.cutoff+f.beta*math.Abs(f.dx)) * (x - f.x)
	return f.x
}
