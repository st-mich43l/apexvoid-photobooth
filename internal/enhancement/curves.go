package enhancement

import (
	"errors"
	"math"
)

// Curve is a smooth tone curve through control points. It uses monotone cubic
// Hermite interpolation (Fritsch–Carlson): between monotone points it never
// overshoots, so a monotone curve cannot reverse tones.
//
// Endpoints: below the first point the curve holds the first point's Y, above
// the last it holds the last Y. A curve without points is the identity.
type Curve struct {
	x, y, m []float64
}

const maxCurvePoints = 16

// NewCurve validates control points: 2..16 points, coordinates within 0..1,
// strictly increasing X. A master curve (requireMonotone) must not decrease.
func NewCurve(pts []Point, requireMonotone bool) (*Curve, error) {
	if len(pts) == 0 {
		return nil, nil
	}
	if len(pts) < 2 || len(pts) > maxCurvePoints {
		return nil, errors.New("a curve needs 2 to 16 points")
	}
	c := &Curve{x: make([]float64, len(pts)), y: make([]float64, len(pts)), m: make([]float64, len(pts))}
	for i, p := range pts {
		if math.IsNaN(p.X) || math.IsNaN(p.Y) || p.X < 0 || p.X > 1 || p.Y < 0 || p.Y > 1 {
			return nil, errors.New("curve points must lie within 0..1")
		}
		if i > 0 && p.X <= pts[i-1].X {
			return nil, errors.New("curve points must have strictly increasing x")
		}
		if requireMonotone && i > 0 && p.Y < pts[i-1].Y {
			return nil, errors.New("the master curve must not decrease (it would reverse tones)")
		}
		c.x[i], c.y[i] = p.X, p.Y
	}
	n := len(pts)
	d := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		d[i] = (c.y[i+1] - c.y[i]) / (c.x[i+1] - c.x[i])
	}
	c.m[0], c.m[n-1] = d[0], d[n-2]
	for i := 1; i < n-1; i++ {
		if d[i-1]*d[i] <= 0 {
			c.m[i] = 0
		} else {
			c.m[i] = (d[i-1] + d[i]) / 2
		}
	}
	for i := 0; i < n-1; i++ {
		if d[i] == 0 {
			c.m[i], c.m[i+1] = 0, 0
			continue
		}
		a, b := c.m[i]/d[i], c.m[i+1]/d[i]
		if s := a*a + b*b; s > 9 {
			t := 3 / math.Sqrt(s)
			c.m[i], c.m[i+1] = t*a*d[i], t*b*d[i]
		}
	}
	return c, nil
}

// Eval evaluates the curve at x (a nil curve is the identity).
func (c *Curve) Eval(x float64) float64 {
	if c == nil {
		return x
	}
	n := len(c.x)
	if x <= c.x[0] {
		return c.y[0]
	}
	if x >= c.x[n-1] {
		return c.y[n-1]
	}
	i := 0
	for i < n-2 && x > c.x[i+1] {
		i++
	}
	h := c.x[i+1] - c.x[i]
	t := (x - c.x[i]) / h
	t2, t3 := t*t, t*t*t
	return (2*t3-3*t2+1)*c.y[i] + (t3-2*t2+t)*h*c.m[i] + (-2*t3+3*t2)*c.y[i+1] + (t3-t2)*h*c.m[i+1]
}
