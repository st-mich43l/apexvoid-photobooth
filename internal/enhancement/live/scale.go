package live

// plane is one 8-bit channel.
type plane struct {
	pix          []byte
	stride, w, h int
}

// axis holds the area-averaging weights from one length to another. Weights of
// a destination sample add up to 256.
type axis struct {
	src, dst int
	start    []int
	count    []int
	weight   []uint32 // taps per destination sample
	taps     int
}

func newAxis(src, dst int) *axis {
	taps := src/dst + 2
	a := &axis{src: src, dst: dst, start: make([]int, dst), count: make([]int, dst), weight: make([]uint32, dst*taps), taps: taps}
	scale := float64(src) / float64(dst)
	for i := 0; i < dst; i++ {
		lo, hi := float64(i)*scale, float64(i+1)*scale
		first := int(lo)
		w := a.weight[i*taps : (i+1)*taps]
		sum, n, biggest := uint32(0), 0, 0
		for j := first; j < src && float64(j) < hi && n < taps; j++ {
			overlap := min(hi, float64(j+1)) - max(lo, float64(j))
			w[n] = uint32(overlap/scale*256 + 0.5)
			sum += w[n]
			if w[n] > w[biggest] {
				biggest = n
			}
			n++
		}
		w[biggest] += 256 - sum // rounding must not brighten or darken
		a.start[i], a.count[i] = first, n
	}
	return a
}

// scaler resizes planes and remembers the weights it has built.
type scaler struct {
	axes []*axis
	tmp  []uint16
}

func (s *scaler) axis(src, dst int) *axis {
	for _, a := range s.axes {
		if a.src == src && a.dst == dst {
			return a
		}
	}
	if len(s.axes) >= 8 {
		s.axes = s.axes[:0]
	}
	a := newAxis(src, dst)
	s.axes = append(s.axes, a)
	return a
}

// resize returns src at w×h. A plane that already has that size is returned as
// it is; otherwise the result lives in *buf.
func (s *scaler) resize(src plane, w, h int, buf *[]byte) plane {
	if src.w == w && src.h == h {
		return src
	}
	ax, ay := s.axis(src.w, w), s.axis(src.h, h)
	if cap(s.tmp) < w*src.h {
		s.tmp = make([]uint16, w*src.h)
	}
	tmp := s.tmp[:w*src.h]
	for y := 0; y < src.h; y++ {
		row := src.pix[y*src.stride : y*src.stride+src.w]
		out := tmp[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			at, sum := ax.start[x], uint32(0)
			for k, wt := range ax.weight[x*ax.taps : x*ax.taps+ax.count[x]] {
				sum += uint32(row[at+k]) * wt
			}
			out[x] = uint16(sum)
		}
	}
	if cap(*buf) < w*h {
		*buf = make([]byte, w*h)
	}
	dst := (*buf)[:w*h]
	for y := 0; y < h; y++ {
		at := ay.start[y]
		weights := ay.weight[y*ay.taps : y*ay.taps+ay.count[y]]
		out := dst[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			sum := uint32(1 << 15)
			for k, wt := range weights {
				sum += uint32(tmp[(at+k)*w+x]) * wt
			}
			out[x] = uint8(sum >> 16)
		}
	}
	return plane{dst, w, w, h}
}
