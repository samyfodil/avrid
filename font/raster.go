package font

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// Raster is a signed-area coverage accumulator: each line segment deposits
// its area and coverage deltas into acc, and a running sum along each row
// (kern.Accumulate) turns them into coverage. Rows have two spare columns
// so deposits right of the last pixel stay in their row. Segments must lie
// within the columns: those right of them are dropped, and the parts left of
// them, where stepping down an edge at x = 0 can round, deposit in the first.
type Raster struct {
	w, h int // w includes the two spare columns
	acc  []float32
}

// Reset starts a w×h raster, w including the spare columns, on acc: at
// least w*h zeros, which Mask leaves zeroed again.
func (r *Raster) Reset(acc []float32, w, h int) {
	r.w, r.h = w, h
	r.acc = acc[:w*h]
}

// Line adds the segment p0-p1. Products are rounded before they are
// added, so fused multiply-add gives the same coverage on every machine.
func (r *Raster) Line(p0, p1 Point) {
	if math.Abs(float64(p0.Y-p1.Y)) <= 1e-6 {
		return
	}
	dir := float32(1)
	if p0.Y > p1.Y {
		dir, p0, p1 = -1, p1, p0
	}
	dxdy := (p1.X - p0.X) / (p1.Y - p0.Y)
	x := p0.X
	y0 := 0
	if p0.Y < 0 {
		x -= float32(p0.Y * dxdy)
	} else {
		y0 = int(p0.Y)
	}
	yEnd := min(r.h, int(math.Ceil(float64(p1.Y))))
	for y := y0; y < yEnd; y++ {
		row := r.acc[y*r.w : (y+1)*r.w]
		dy := min(float32(y+1), p1.Y) - max(float32(y), p0.Y)
		xnext := x + float32(dxdy*dy)
		d := float32(dy * dir)
		xa, xb := max(x, 0), max(xnext, 0)
		x0, x1 := xa, xb
		if x1 < x0 {
			x0, x1 = x1, x0
		}
		x0floor := float32(math.Floor(float64(x0)))
		x0i := int(x0floor)
		x1ceil := float32(math.Ceil(float64(x1)))
		x1i := int(x1ceil)
		if x0i < 0 || x1i >= r.w || x0i+1 >= r.w {
			x = xnext
			continue
		}
		if x1i <= x0i+1 {
			xmf := float32(0.5*(xa+xb)) - x0floor
			row[x0i] += d - float32(d*xmf)
			row[x0i+1] += float32(d * xmf)
		} else {
			s := 1 / (x1 - x0)
			x0f := x0 - x0floor
			a0 := float32(0.5 * s * (1 - x0f) * (1 - x0f))
			x1f := x1 - x1ceil + 1
			am := float32(0.5 * s * x1f * x1f)
			row[x0i] += float32(d * a0)
			if x1i == x0i+2 {
				row[x0i+1] += float32(d * (1 - a0 - am))
			} else {
				a1 := float32(s * (1.5 - x0f))
				row[x0i+1] += float32(d * (a1 - a0))
				for xi := x0i + 2; xi < x1i-1; xi++ {
					row[xi] += float32(d * s)
				}
				a2 := a1 + float32(float32(x1i-x0i-3)*s)
				row[x1i-1] += float32(d * (1 - a2 - am))
			}
			row[x1i] += float32(d * am)
		}
		x = xnext
	}
}

// Quad adds the quadratic Bézier curve from p0 to p1 with control point c.
func (r *Raster) Quad(p0, c, p1 Point) {
	devx, devy := p0.X-float32(2*c.X)+p1.X, p0.Y-float32(2*c.Y)+p1.Y
	devsq := float32(devx*devx) + float32(devy*devy)
	if devsq < 0.333 {
		r.Line(p0, p1)
		return
	}
	n := 1 + int(math.Sqrt(math.Sqrt(float64(3*devsq))))
	prev := p0
	for i := 1; i < n; i++ {
		t := float32(i) / float32(n)
		u := 1 - t
		p := Point{
			float32(u*u*p0.X) + float32(2*u*t*c.X) + float32(t*t*p1.X),
			float32(u*u*p0.Y) + float32(2*u*t*c.Y) + float32(t*t*p1.Y),
		}
		r.Line(prev, p)
		prev = p
	}
	r.Line(prev, p1)
}

// Cubic adds the cubic Bézier curve from p0 to p1 with controls c0 and c1,
// in lines as many as its control polygon's deviation asks.
func (r *Raster) Cubic(p0, c0, c1, p1 Point) {
	d0x, d0y := p0.X-float32(2*c0.X)+c1.X, p0.Y-float32(2*c0.Y)+c1.Y
	d1x, d1y := c0.X-float32(2*c1.X)+p1.X, c0.Y-float32(2*c1.Y)+p1.Y
	devsq := max(float32(d0x*d0x)+float32(d0y*d0y), float32(d1x*d1x)+float32(d1y*d1y))
	if devsq < 0.333 {
		r.Line(p0, p1)
		return
	}
	n := 1 + int(math.Sqrt(math.Sqrt(float64(9*devsq))))
	prev := p0
	for i := 1; i < n; i++ {
		t := float32(i) / float32(n)
		u := 1 - t
		a, b, c, d := float32(u*u)*u, 3*float32(u*u)*t, 3*float32(u*t)*t, float32(t*t)*t
		p := Point{
			float32(a*p0.X) + float32(b*c0.X) + float32(c*c1.X) + float32(d*p1.X),
			float32(a*p0.Y) + float32(b*c0.Y) + float32(c*c1.Y) + float32(d*p1.Y),
		}
		r.Line(prev, p)
		prev = p
	}
	r.Line(prev, p1)
}

// Mask writes 8-bit coverage, w*h bytes, by the nonzero rule.
func (r *Raster) Mask(out []byte) {
	for y := range r.h {
		row := r.acc[y*r.w : (y+1)*r.w]
		kern.Accumulate(row, out[y*r.w:(y+1)*r.w])
		clear(row)
	}
}

// MaskEvenOdd writes 8-bit coverage, w*h bytes, by the even-odd rule.
func (r *Raster) MaskEvenOdd(out []byte) {
	for y := range r.h {
		row := r.acc[y*r.w : (y+1)*r.w]
		o := out[y*r.w : (y+1)*r.w]
		var sum float32
		for i, d := range row {
			sum += d
			v := float32(math.Mod(float64(abs32(sum)), 2))
			if v > 1 {
				v = 2 - v
			}
			o[i] = uint8(float32(v*255) + 0.5)
		}
		clear(row)
	}
}

func abs32(v float32) float32 { return float32(math.Abs(float64(v))) }

// mul is a*b rounded, so it is never fused into an addition.
func mul(a, b float32) float32 { return float32(a * b) }
