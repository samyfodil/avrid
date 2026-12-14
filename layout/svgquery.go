package layout

import (
	"math"

	"github.com/samyfodil/avrid/font"
)

// svgQuery measures path data as Blink's SVGPathQuery does for a <path>'s
// getTotalLength and getPointAtLength: the data normalized as
// SVGPathNormalizer normalizes it, quadratic curves and arcs made cubic,
// and walked as PathTraversalState walks it.
type svgQuery struct {
	point   bool    // finding the point at desired, not the length
	desired float32 // the distance whose point is wanted
	total   float32
	// cur is the pen, and once done the point found; prev is where the
	// last segment measured began.
	cur, start, prev font.Point
	done, any        bool
}

func lineDistance(a, b font.Point) float32 {
	dx, dy := float64(b.X-a.X), float64(b.Y-a.Y)
	return float32(math.Sqrt(float64(dx*dx) + float64(dy*dy)))
}

func dotSelf(p font.Point) float64 {
	return float64(float64(p.X)*float64(p.X)) + float64(float64(p.Y)*float64(p.Y))
}

// midPoint rounds the coordinates on their own, so that no caller's
// product is fused into the sums.
func midPoint(a, b font.Point) font.Point {
	return font.Point{X: (float32(a.X) + float32(b.X)) / 2, Y: (float32(a.Y) + float32(b.Y)) / 2}
}

// process ends a segment of length l, as ProcessSegment does: once past
// the distance wanted, the pen steps back along the segment's last chord.
func (q *svgQuery) process(l float32) {
	q.any = true
	q.total += l
	if q.point && q.total >= q.desired {
		slope := float32(math.Atan2(float64(q.cur.Y-q.prev.Y), float64(q.cur.X-q.prev.X)))
		off := q.desired - q.total
		q.cur.X += mul(off, float32(math.Cos(float64(slope))))
		q.cur.Y += mul(off, float32(math.Sin(float64(slope))))
		q.done = true
	}
	q.prev = q.cur
}

func (q *svgQuery) move(p font.Point) {
	q.cur, q.start = p, p
	q.process(0)
}

func (q *svgQuery) line(p font.Point) {
	d := lineDistance(q.cur, p)
	q.cur = p
	q.process(d)
}

func (q *svgQuery) close() {
	d := lineDistance(q.cur, q.start)
	q.cur = q.start
	q.process(d)
}

// quad adds the quadratic curve from p0 through c to p1 as the cubic
// SVGPathNormalizer makes it.
func (q *svgQuery) quad(p0, c, p1 font.Point) {
	const third = float32(1.0 / 3)
	blend := func(a, b font.Point) font.Point {
		return font.Point{X: mul(a.X+2*b.X, third), Y: mul(a.Y+2*b.Y, third)}
	}
	q.cubic(blend(p0, c), blend(p1, c), p1)
}

// cubic adds the cubic curve from the pen through c1 and c2 to p3, its
// length CurveLength's: halved until its control polygon is as long as its
// chord, within a tolerance scaled by the curve's size, or 20 halvings deep.
func (q *svgQuery) cubic(c1, c2, p3 font.Point) {
	type curve struct {
		p0, c1, c2, p3 font.Point
		depth          int
	}
	c := curve{p0: q.cur, c1: c1, c2: c2, p3: p3}
	scale := (dotSelf(c.p0) + dotSelf(c.c1) + dotSelf(c.c2) + dotSelf(c.p3)) / 16
	const tolerance, limit = 1e-16, 20
	var total float32
	var stack [limit]curve
	n := 0
	for scale >= tolerance {
		l := lineDistance(c.p0, c.c1) + lineDistance(c.c1, c.c2) + lineDistance(c.c2, c.p3)
		d := float64(l - lineDistance(c.p0, c.p3))
		if d*d/scale > tolerance && c.depth < limit {
			m := midPoint(c.c1, c.c2)
			var left, right curve
			left.p0, left.c1 = c.p0, midPoint(c.p0, c.c1)
			left.c2 = midPoint(left.c1, m)
			right.c2 = midPoint(c.c2, c.p3)
			right.c1 = midPoint(right.c2, m)
			right.p3 = c.p3
			left.p3 = midPoint(left.c2, right.c1)
			right.p0 = left.p3
			left.depth, right.depth = c.depth+1, c.depth+1
			c = left
			stack[n] = right
			n++
			continue
		}
		total += l
		if q.point {
			q.prev, q.cur = c.p0, c.p3
			if q.total+total > q.desired {
				break
			}
		}
		if n == 0 {
			break
		}
		n--
		c = stack[n]
	}
	if !q.point {
		q.cur = p3
	}
	q.process(total)
}

// affine matches Blink's AffineTransform: a, b, c, d, e, f in doubles.
type affine [6]float64

func (m *affine) rotate(deg float64) {
	r := deg * math.Pi / 180
	cos, sin := math.Cos(r), math.Sin(r)
	m.mul(affine{cos, sin, -sin, cos, 0, 0})
}

func (m *affine) mul(o affine) {
	*m = affine{
		float64(o[0]*m[0]) + float64(o[1]*m[2]), float64(o[0]*m[1]) + float64(o[1]*m[3]),
		float64(o[2]*m[0]) + float64(o[3]*m[2]), float64(o[2]*m[1]) + float64(o[3]*m[3]),
		float64(o[4]*m[0]) + float64(o[5]*m[2]) + m[4], float64(o[4]*m[1]) + float64(o[5]*m[3]) + m[5],
	}
}

func (m *affine) scale(sx, sy float64) {
	m[0], m[1], m[2], m[3] = m[0]*sx, m[1]*sx, m[2]*sy, m[3]*sy
}

func (m *affine) apply(p font.Point) font.Point {
	x, y := float64(p.X), float64(p.Y)
	return font.Point{X: float32(float64(m[0]*x) + float64(m[2]*y) + m[4]), Y: float32(float64(m[1]*x) + float64(m[3]*y) + m[5])}
}

// arc adds the arc from p0 to p1 as the cubics DecomposeArcToCubic makes
// of it, or a line where it makes none.
func (q *svgQuery) arc(p0 font.Point, rx, ry, angle float32, large, sweep bool, p1 font.Point) {
	rx, ry = abs32(rx), abs32(ry)
	if rx == 0 || ry == 0 || p0 == p1 {
		q.line(p1)
		return
	}
	m := affine{1, 0, 0, 1, 0, 0}
	m.rotate(-float64(angle))
	mid := m.apply(font.Point{X: mul(p0.X-p1.X, 0.5), Y: mul(p0.Y-p1.Y, 0.5)})
	if s := mul(mid.X, mid.X)/mul(rx, rx) + mul(mid.Y, mid.Y)/mul(ry, ry); s > 1 {
		r := float32(math.Sqrt(float64(s)))
		rx, ry = mul(rx, r), mul(ry, r)
	}
	m = affine{1, 0, 0, 1, 0, 0}
	m.scale(float64(1/rx), float64(1/ry))
	m.rotate(-float64(angle))
	a, b := m.apply(p0), m.apply(p1)
	dx, dy := b.X-a.X, b.Y-a.Y
	d := float64(float64(dx)*float64(dx)) + float64(float64(dy)*float64(dy))
	k := float32(math.Sqrt(max(1/d-0.25, 0)))
	if sweep == large {
		k = -k
	}
	dx, dy = mul(dx, k), mul(dy, k)
	c := font.Point{X: mul(a.X+b.X, 0.5), Y: mul(a.Y+b.Y, 0.5)}
	c.X, c.Y = c.X-dy, c.Y+dx
	theta1 := float32(math.Atan2(float64(a.Y-c.Y), float64(a.X-c.X)))
	theta2 := float32(math.Atan2(float64(b.Y-c.Y), float64(b.X-c.X)))
	arc := theta2 - theta1
	const twoPi, halfPi = float32(2 * math.Pi), float32(math.Pi / 2)
	if arc < 0 && sweep {
		arc += twoPi
	} else if arc > 0 && !sweep {
		arc -= twoPi
	}
	m = affine{1, 0, 0, 1, 0, 0}
	m.rotate(float64(angle))
	m.scale(float64(rx), float64(ry))
	segs := int(float32(math.Ceil(float64(abs32(arc / (halfPi + 0.001))))))
	f32 := func(f func(float64) float64, v float32) float32 { return float32(f(float64(v))) }
	for i := 0; i < segs && !q.done; i++ {
		t0 := theta1 + mul(float32(i), arc)/float32(segs)
		t1 := theta1 + mul(float32(i+1), arc)/float32(segs)
		t := mul(8/6.0, f32(math.Tan, mul(0.25, t1-t0)))
		if math.IsInf(float64(t), 0) || t != t {
			q.line(p1)
			return
		}
		s0, c0, s1, c1 := f32(math.Sin, t0), f32(math.Cos, t0), f32(math.Sin, t1), f32(math.Cos, t1)
		k1 := font.Point{X: c0 - mul(t, s0) + c.X, Y: s0 + mul(t, c0) + c.Y}
		end := font.Point{X: c1 + c.X, Y: s1 + c.Y}
		k2 := font.Point{X: end.X + mul(t, s1), Y: end.Y - mul(t, c1)}
		q.cubic(m.apply(k1), m.apply(k2), m.apply(end))
	}
}
