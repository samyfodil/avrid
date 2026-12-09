package scan

import "math"

// Conics as the SkConic routines the edge builder and the stroker use give them.

const (
	root2Over2         = 0.707106781
	maxConicToQuadPow2 = 5
	conicTolerance     = 0.25
	maxConicQuadPoints = 1 + 2<<maxConicToQuadPow2
)

func badConicW(w float32) bool { return w < 0 || !isFinite32(w) }

// conicPow2 matches SkConic::computeQuadPOW2: how many times the conic is cut in
// two before each piece is within tol of a quad.
func conicPow2(p []Point, w, tol float32) int {
	if tol < 0 || !isFinite32(tol) || !allFinite(p[:3]) || badConicW(w) {
		return 0
	}
	a := w - 1
	k := a / (4 * (2 + a))
	x := mul(k, p[0].X-2*p[1].X+p[2].X)
	y := mul(k, p[0].Y-2*p[1].Y+p[2].Y)
	err := float32(math.Sqrt(float64(mul(x, x) + mul(y, y))))
	n := 0
	for ; n < maxConicToQuadPow2; n++ {
		if err <= tol {
			break
		}
		err *= 0.25
	}
	return n
}

func subdivideConicW(w float32) float32 {
	return float32(math.Sqrt(float64(0.5 + mul(w, 0.5))))
}

// chopConic matches SkConic::chop: the conic cut at its middle into dst[0:3]
// and dst[2:5], both with the returned weight.
func chopConic(p []Point, w float32, dst *[5]Point) float32 {
	scale := 1 / (1 + w)
	newW := subdivideConicW(w)
	wp1 := Point{mul(w, p[1].X), mul(w, p[1].Y)}
	m := Point{
		mul(mul(p[0].X+2*wp1.X+p[2].X, scale), 0.5),
		mul(mul(p[0].Y+2*wp1.Y+p[2].Y, scale), 0.5),
	}
	if !isFinite32(m.X) || !isFinite32(m.Y) {
		wd := float64(w)
		w2 := wd * 2
		scaleHalf := 1 / (1 + wd) * 0.5
		m.X = float32((float64(p[0].X) + float64(w2*float64(p[1].X)) + float64(p[2].X)) * scaleHalf)
		m.Y = float32((float64(p[0].Y) + float64(w2*float64(p[1].Y)) + float64(p[2].Y)) * scaleHalf)
	}
	dst[0] = p[0]
	dst[1] = Point{mul(p[0].X+wp1.X, scale), mul(p[0].Y+wp1.Y, scale)}
	dst[2] = m
	dst[3] = Point{mul(wp1.X+p[2].X, scale), mul(wp1.Y+p[2].Y, scale)}
	dst[4] = p[2]
	return newW
}

func between(a, b, c float32) bool { return mul(a-b, c-b) <= 0 }

// subdivideConic matches Skia's subdivide: it writes the control and end points
// of the 2^level quads approximating the conic and returns how many points
// it wrote.
func subdivideConic(p []Point, w float32, dst []Point, level int) int {
	if level == 0 {
		dst[0], dst[1] = p[1], p[2]
		return 2
	}
	var c [5]Point
	nw := chopConic(p, w, &c)
	startY, endY := p[0].Y, p[2].Y
	if between(startY, p[1].Y, endY) {
		midY := c[2].Y
		if !between(startY, midY, endY) {
			closerY := endY
			if abs(midY-startY) < abs(midY-endY) {
				closerY = startY
			}
			c[2].Y = closerY
		}
		if !between(startY, c[1].Y, c[2].Y) {
			c[1].Y = startY
		}
		if !between(c[2].Y, c[3].Y, endY) {
			c[3].Y = endY
		}
	}
	level--
	n := subdivideConic(c[0:3], nw, dst, level)
	return n + subdivideConic(c[2:5], nw, dst[n:], level)
}

// conicToQuads matches SkAutoConicToQuads::computeQuads with Skia's fill
// tolerance: the conic as quads sharing end points in dst, and their count.
func conicToQuads(p []Point, w float32, dst *[maxConicQuadPoints]Point) int {
	pow2 := conicPow2(p, w, conicTolerance)
	if badConicW(w) {
		pow2 = 0
	}
	dst[0] = p[0]
	done := false
	if pow2 == maxConicToQuadPow2 {
		var c [5]Point
		chopConic(p, w, &c)
		if equalsWithinTolerance(c[1], c[2], scalarNearlyZero) && equalsWithinTolerance(c[2], c[3], scalarNearlyZero) {
			dst[1], dst[2], dst[3] = c[1], c[1], c[1]
			dst[4] = c[4]
			pow2 = 1
			done = true
		}
	}
	if !done {
		subdivideConic(p, w, dst[1:], pow2)
	}
	quads := 1 << pow2
	n := 2*quads + 1
	if !allFinite(dst[:n]) {
		for i := 1; i < n-1; i++ {
			dst[i] = p[1]
		}
	}
	return quads
}

func equalsWithinTolerance(a, b Point, tol float32) bool {
	return abs(a.X-b.X) <= tol && abs(a.Y-b.Y) <= tol
}

// conicEvalAt matches SkConic::evalAt through SkConicCoeff.
func conicEvalAt(p []Point, w, t float32) Point {
	p1w := Point{mul(p[1].X, w), mul(p[1].Y, w)}
	ax, ay := p[2].X-(p1w.X+p1w.X)+p[0].X, p[2].Y-(p1w.Y+p1w.Y)+p[0].Y
	bx, by := (p1w.X-p[0].X)+(p1w.X-p[0].X), (p1w.Y-p[0].Y)+(p1w.Y-p[0].Y)
	db := (w - 1) + (w - 1)
	da := 0 - db
	nx := mul(mul(ax, t)+bx, t) + p[0].X
	ny := mul(mul(ay, t)+by, t) + p[0].Y
	d := mul(mul(da, t)+db, t) + 1
	return Point{nx / d, ny / d}
}

// conicEvalTangentAt matches SkConic::evalTangentAt.
func conicEvalTangentAt(p []Point, w, t float32) Point {
	if (t == 0 && p[0] == p[1]) || (t == 1 && p[1] == p[2]) {
		return sub(p[2], p[0])
	}
	p20 := sub(p[2], p[0])
	p10 := sub(p[1], p[0])
	c := Point{mul(w, p10.X), mul(w, p10.Y)}
	a := Point{mul(w, p20.X) - p20.X, mul(w, p20.Y) - p20.Y}
	b := Point{p20.X - c.X - c.X, p20.Y - c.Y - c.Y}
	return Point{mul(mul(a.X, t)+b.X, t) + c.X, mul(mul(a.Y, t)+b.Y, t) + c.Y}
}

type conic struct {
	pts [3]Point
	w   float32
}

var quadrantPts = [8]Point{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}

// muladdmul matches SkMatrix's double precision a*b + c*d.
func muladdmul(a, b, c, d float32) float32 {
	return float32(float64(float64(a)*float64(b)) + float64(float64(c)*float64(d)))
}

// buildUnitArc matches SkConic::BuildUnitArc with the matrix scale(r, r) then
// translate(pivot): the conics, at most five, of the arc from uStart to
// uStop.
func buildUnitArc(uStart, uStop Point, ccw bool, r float32, pivot Point, dst *[5]conic) int {
	return buildOvalArc(uStart, uStop, ccw, r, r, pivot, dst)
}

// buildOvalArc matches SkConic::BuildUnitArc with the matrix scale(rx, ry)
// then translate(pivot).
func buildOvalArc(uStart, uStop Point, ccw bool, rx, ry float32, pivot Point, dst *[5]conic) int {
	x := dot(uStart, uStop)
	y := cross(uStart, uStop)
	absY := abs(y)
	if absY <= scalarNearlyZero && x > 0 && ((y >= 0 && !ccw) || (y <= 0 && ccw)) {
		return 0
	}
	if ccw {
		y = -y
	}
	quadrant := 0
	switch {
	case y == 0:
		quadrant = 2
	case x == 0:
		if y > 0 {
			quadrant = 1
		} else {
			quadrant = 3
		}
	default:
		if y < 0 {
			quadrant += 2
		}
		if (x < 0) != (y < 0) {
			quadrant++
		}
	}
	n := quadrant
	for i := 0; i < n; i++ {
		dst[i] = conic{[3]Point{quadrantPts[i*2], quadrantPts[i*2+1], quadrantPts[i*2+2]}, root2Over2}
	}
	finalP := Point{x, y}
	lastQ := quadrantPts[quadrant*2]
	d := dot(lastQ, finalP)
	if d != d {
		return 0
	}
	if d < 1 {
		cosThetaOver2 := float32(math.Sqrt(float64((1 + d) / 2)))
		offCurve := setLength(lastQ.X+x, lastQ.Y+y, 1/cosThetaOver2)
		if !equalsWithinTolerance(lastQ, offCurve, scalarNearlyZero) {
			dst[n] = conic{[3]Point{lastQ, offCurve, finalP}, cosThetaOver2}
			n++
		}
	}
	sx, kx, ky, sy := uStart.X, -uStart.Y, uStart.Y, uStart.X
	if ccw {
		kx, sy = -kx, -sy
	}
	msx := muladdmul(rx, sx, 0, ky)
	mkx := muladdmul(rx, kx, 0, sy)
	mtx := muladdmul(rx, 0, 0, 0) + pivot.X
	mky := muladdmul(0, sx, ry, ky)
	msy := muladdmul(0, kx, ry, sy)
	mty := muladdmul(0, 0, ry, 0) + pivot.Y
	for i := 0; i < n; i++ {
		for j, q := range dst[i].pts {
			dst[i].pts[j] = Point{mul(q.X, msx) + mul(q.Y, mkx) + mtx, mul(q.Y, msy) + mul(q.X, mky) + mty}
		}
	}
	return n
}
