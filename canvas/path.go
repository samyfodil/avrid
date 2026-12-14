package canvas

import (
	"math"

	"github.com/samyfodil/avrid/scan"
)

// Matrix is an affine transform a, b, c, d, e, f, mapping (x, y) to
// (ax + cy + e, bx + dy + f), in doubles as Blink's AffineTransform.
type Matrix [6]float64

// Identity is the identity Matrix.
var Identity = Matrix{1, 0, 0, 1, 0, 0}

// Mul is m × n: n applied first.
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		float64(m[0]*n[0]) + float64(m[2]*n[1]), float64(m[1]*n[0]) + float64(m[3]*n[1]),
		float64(m[0]*n[2]) + float64(m[2]*n[3]), float64(m[1]*n[2]) + float64(m[3]*n[3]),
		float64(m[0]*n[4]) + float64(m[2]*n[5]) + m[4], float64(m[1]*n[4]) + float64(m[3]*n[5]) + m[5],
	}
}

// Invertible reports whether m has an inverse.
func (m Matrix) Invertible() bool {
	d := float64(m[0]*m[3]) - float64(m[1]*m[2])
	return d != 0 && finite(d)
}

// Inverse is m's inverse; m must be invertible.
func (m Matrix) Inverse() Matrix {
	d := float64(m[0]*m[3]) - float64(m[1]*m[2])
	return Matrix{
		m[3] / d, -m[1] / d, -m[2] / d, m[0] / d,
		(float64(m[2]*m[5]) - float64(m[3]*m[4])) / d, (float64(m[1]*m[4]) - float64(m[0]*m[5])) / d,
	}
}

// sk is m as the float SkMatrix Blink hands Skia.
func (m Matrix) sk() [6]float32 {
	return [6]float32{float32(m[0]), float32(m[1]), float32(m[2]), float32(m[3]), float32(m[4]), float32(m[5])}
}

// Apply maps (x, y) through m.
func (m Matrix) Apply(x, y float64) (float64, float64) {
	return float64(m[0]*x) + float64(m[2]*y) + m[4], float64(m[1]*x) + float64(m[3]*y) + m[5]
}

func finite(v ...float64) bool {
	for _, f := range v {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return false
		}
	}
	return true
}

// Path is a canvas path in its user space, the one current when it is
// drawn: as Blink's CanvasPath keeps it, a context's path is mapped back
// through each change of the transform.
type Path struct {
	P scan.Path
	// start is where the last subpath started, and closed whether it was
	// closed since, so that what comes next starts a new one there.
	start  scan.Point
	closed bool
	tmp    scan.Path
}

func (p *Path) Reset() {
	p.P.Reset()
	p.closed = false
}

// Copy makes p a copy of q.
func (p *Path) Copy(q *Path) {
	p.P.Verbs = append(p.P.Verbs[:0], q.P.Verbs...)
	p.P.Points = append(p.P.Points[:0], q.P.Points...)
	p.P.Weights = append(p.P.Weights[:0], q.P.Weights...)
	p.start, p.closed = q.start, q.closed
}

// Empty reports whether p has no segments.
func (p *Path) Empty() bool { return len(p.P.Verbs) == 0 }

// Transform maps p through m, as SkPath::transform does with the float
// matrix.
func (p *Path) Transform(m Matrix) {
	if m == Identity {
		return
	}
	p.P.Transform(m.sk())
	if p.closed {
		f := m.sk()
		x, y := p.start.X, p.start.Y
		p.start = scan.Point{X: mul(f[0], x) + mul(f[2], y) + f[4], Y: mul(f[1], x) + mul(f[3], y) + f[5]}
	}
}

func mul(a, b float32) float32 { return float32(a * b) }

// reopen starts a subpath where the closed one started, as Skia does
// before a segment that follows a close.
func (p *Path) reopen() {
	if p.closed {
		p.P.MoveTo(p.start.X, p.start.Y)
		p.closed = false
	}
}

func (p *Path) move(x, y float32) {
	p.P.MoveTo(x, y)
	p.start, p.closed = scan.Point{X: x, Y: y}, false
}

func (p *Path) MoveTo(x, y float64) {
	if finite(x, y) {
		p.move(float32(x), float32(y))
	}
}

// ensure starts a subpath at (x, y) if there is none, reporting whether
// there was one.
func (p *Path) ensure(x, y float32) bool {
	if p.Empty() {
		p.move(x, y)
		return false
	}
	p.reopen()
	return true
}

func (p *Path) LineTo(x, y float64) {
	if finite(x, y) && p.ensure(float32(x), float32(y)) {
		p.P.LineTo(float32(x), float32(y))
	}
}

func (p *Path) QuadTo(cx, cy, x, y float64) {
	if !finite(cx, cy, x, y) {
		return
	}
	p.ensure(float32(cx), float32(cy))
	p.P.QuadTo(float32(cx), float32(cy), float32(x), float32(y))
}

func (p *Path) CubicTo(c0x, c0y, c1x, c1y, x, y float64) {
	if !finite(c0x, c0y, c1x, c1y, x, y) {
		return
	}
	p.ensure(float32(c0x), float32(c0y))
	p.P.CubicTo(float32(c0x), float32(c0y), float32(c1x), float32(c1y), float32(x), float32(y))
}

func (p *Path) Close() {
	if p.Empty() || p.closed {
		return
	}
	p.P.Close()
	p.closed = true
}

// Rect adds a closed rectangle, as SkPath::addRect does.
func (p *Path) Rect(x, y, w, h float64) {
	if !finite(x, y, w, h) {
		return
	}
	l, t, r, b := float32(x), float32(y), float32(x+w), float32(y+h)
	p.move(l, t)
	p.P.LineTo(r, t)
	p.P.LineTo(r, b)
	p.P.LineTo(l, b)
	p.Close()
}

const twoPi = float32(2 * math.Pi)

func canonicalize(start, end float32) (float32, float32) {
	s := float32(math.Mod(float64(start), float64(twoPi)))
	if s < 0 {
		s += twoPi
		if s >= twoPi {
			s -= twoPi
		}
	}
	return s, end + (s - start)
}

func adjustEnd(start, end float32, ccw bool) float32 {
	switch {
	case !ccw && end-start >= twoPi:
		return start + twoPi
	case ccw && start-end >= twoPi:
		return start - twoPi
	case !ccw && start > end:
		return start + (twoPi - float32(math.Mod(float64(start-end), float64(twoPi))))
	case ccw && start < end:
		return start - (twoPi - float32(math.Mod(float64(end-start), float64(twoPi))))
	}
	return end
}

// addEllipse adds the arc of the ellipse at (cx, cy) from start to end
// radians, as Blink's Path::AddEllipse does.
func (p *Path) addEllipse(cx, cy, rx, ry, start, end float32) {
	if p.Empty() {
		// Skia's arcTo starts an empty path with a move.
	} else {
		p.reopen()
	}
	l, t, r, b := cx-rx, cy-ry, cx+rx, cy+ry
	startDeg := start * 180 / float32(math.Pi)
	sweepDeg := (end - start) * 180 / float32(math.Pi)
	near := func(a, b float32) bool { return float32(math.Abs(float64(a-b))) <= 1.0/(1<<12) }
	q := &p.P
	n := len(q.Verbs)
	switch {
	case near(sweepDeg, 360):
		q.ArcTo(l, t, r, b, startDeg, 180, false)
		q.ArcTo(l, t, r, b, startDeg+180, 180, false)
	case near(sweepDeg, -360):
		q.ArcTo(l, t, r, b, startDeg, -180, false)
		q.ArcTo(l, t, r, b, startDeg-180, -180, false)
	default:
		q.ArcTo(l, t, r, b, startDeg, sweepDeg, false)
	}
	if n == 0 && len(q.Verbs) > 0 {
		p.start, p.closed = q.Points[0], false
	}
}

// Arc adds an arc of the circle at (x, y), as CanvasPath::arc does. It
// reports false for a negative radius.
func (p *Path) Arc(x, y, r, start, end float64, ccw bool) bool {
	xf, yf, rf, sf, ef := float32(x), float32(y), float32(r), float32(start), float32(end)
	if !finite(float64(xf), float64(yf), float64(rf), float64(sf), float64(ef)) {
		return true
	}
	if rf < 0 {
		return false
	}
	if rf == 0 || sf == ef {
		p.LineTo(float64(xf+float32(rf*float32(math.Cos(float64(sf))))), float64(yf+float32(rf*float32(math.Sin(float64(sf))))))
		return true
	}
	sf, ef = canonicalize(sf, ef)
	p.addEllipse(xf, yf, rf, rf, sf, adjustEnd(sf, ef, ccw))
	return true
}

// Ellipse adds an arc of an ellipse, as CanvasPath::ellipse does. It
// reports false for a negative radius.
func (p *Path) Ellipse(x, y, rx, ry, rot, start, end float64, ccw bool) bool {
	xf, yf, rxf, ryf := float32(x), float32(y), float32(rx), float32(ry)
	rotf, sf, ef := float32(rot), float32(start), float32(end)
	if !finite(float64(xf), float64(yf), float64(rxf), float64(ryf), float64(rotf), float64(sf), float64(ef)) {
		return true
	}
	if rxf < 0 || ryf < 0 {
		return false
	}
	sf, ef = canonicalize(sf, ef)
	ef = adjustEnd(sf, ef, ccw)
	if rxf == 0 || ryf == 0 || sf == ef {
		p.degenerate(xf, yf, rxf, ryf, rotf, sf, ef, ccw)
		return true
	}
	if rotf == 0 {
		p.addEllipse(xf, yf, rxf, ryf, sf, ef)
		return true
	}
	// As Blink does: the whole path into the ellipse's space and back.
	c, s := math.Cos(float64(rotf)), math.Sin(float64(rotf))
	t := Matrix{c, s, -s, c, float64(xf), float64(yf)}
	p.Transform(t.Inverse())
	p.addEllipse(0, 0, rxf, ryf, sf, ef)
	p.Transform(t)
	return true
}

// degenerate adds the lines an ellipse with a zero radius or no sweep is,
// as Blink's DegenerateEllipse does.
func (p *Path) degenerate(x, y, rx, ry, rot, start, end float32, ccw bool) {
	c, s := math.Cos(float64(rot)), math.Sin(float64(rot))
	t := Matrix{c, s, -s, c, float64(x), float64(y)}
	line := func(a float32) {
		p.LineTo(t.Apply(float64(rx*float32(math.Cos(float64(a)))), float64(ry*float32(math.Sin(float64(a))))))
	}
	line(start)
	if rx == 0 && ry == 0 {
		return
	}
	half := float32(math.Pi / 2)
	if !ccw {
		for a := start - float32(math.Mod(float64(start), float64(half))) + half; a < end; a += half {
			line(a)
		}
	} else {
		for a := start - float32(math.Mod(float64(start), float64(half))); a > end; a -= half {
			line(a)
		}
	}
	line(end)
}

// ArcTo adds an arc tangent to two lines, as CanvasPath::arcTo does. It
// reports false for a negative radius.
func (p *Path) ArcTo(x1, y1, x2, y2, r float64) bool {
	if !finite(x1, y1, x2, y2, r) {
		return true
	}
	if r < 0 {
		return false
	}
	ax, ay, bx, by := float32(x1), float32(y1), float32(x2), float32(y2)
	if p.Empty() {
		p.move(ax, ay)
		return true
	}
	p.reopen()
	last, _ := p.P.LastPt()
	if (last == scan.Point{X: ax, Y: ay}) || (ax == bx && ay == by) || r == 0 {
		p.P.LineTo(ax, ay)
		return true
	}
	p.P.ArcToTangent(ax, ay, bx, by, float32(r))
	return true
}

// RoundRect adds a rectangle with corners of radii, each [rx, ry] for the
// top left, top right, bottom right and bottom left corner, already
// checked, as CanvasPath::roundRect does, then moves to (x, y).
func (p *Path) RoundRect(x, y, w, h float64, radii [4][2]float64) {
	if !finite(x, y, w, h) {
		return
	}
	f := 1.0
	for _, s := range [][3]float64{
		{radii[0][0], radii[1][0], math.Abs(w)}, {radii[1][1], radii[2][1], math.Abs(h)},
		{radii[3][0], radii[2][0], math.Abs(w)}, {radii[0][1], radii[3][1], math.Abs(h)},
	} {
		if sum := s[0] + s[1]; sum > s[2] {
			f = min(f, s[2]/sum)
		}
	}
	for i := range radii {
		radii[i][0] *= f
		radii[i][1] *= f
	}
	if w < 0 {
		x, w = x+w, -w
		radii[0], radii[1], radii[2], radii[3] = radii[1], radii[0], radii[3], radii[2]
	}
	if h < 0 {
		y, h = y+h, -h
		radii[0], radii[1], radii[2], radii[3] = radii[3], radii[2], radii[1], radii[0]
	}
	l, t, r, b := float32(x), float32(y), float32(x+w), float32(y+h)
	var rd [4][2]float32
	round := false
	for i, c := range radii {
		if c[0] > 0 && c[1] > 0 {
			rd[i], round = [2]float32{float32(c[0]), float32(c[1])}, true
		}
	}
	if !round || r <= l || b <= t {
		p.Rect(x, y, w, h)
	} else {
		pts := [8]scan.Point{
			{X: l + rd[0][0], Y: t}, {X: r - rd[1][0], Y: t},
			{X: r, Y: t + rd[1][1]}, {X: r, Y: b - rd[2][1]},
			{X: r - rd[2][0], Y: b}, {X: l + rd[3][0], Y: b},
			{X: l, Y: b - rd[3][1]}, {X: l, Y: t + rd[0][1]},
		}
		corners := [4]scan.Point{{X: l, Y: t}, {X: r, Y: t}, {X: r, Y: b}, {X: l, Y: b}}
		const weight = 0.707106781
		p.move(pts[6].X, pts[6].Y)
		ri, ci := 6, 3
		for range 4 {
			ri = (ri + 1) % 8
			p.P.LineTo(pts[ri].X, pts[ri].Y)
			ci, ri = (ci+1)%4, (ri+1)%8
			p.P.ConicTo(corners[ci].X, corners[ci].Y, pts[ri].X, pts[ri].Y, weight)
		}
		p.Close()
	}
	p.MoveTo(x, y)
}

// AddPath appends q mapped through m, as Path2D's addPath does.
func (p *Path) AddPath(q *Path, m Matrix) {
	if q.Empty() || !m.Invertible() {
		return
	}
	t := &p.tmp
	t.Verbs = append(t.Verbs[:0], q.P.Verbs...)
	t.Points = append(t.Points[:0], q.P.Points...)
	t.Weights = append(t.Weights[:0], q.P.Weights...)
	if m != Identity {
		t.Transform(m.sk())
	}
	k, w := 0, 0
	for _, v := range t.Verbs {
		switch v {
		case scan.Move:
			p.move(t.Points[k].X, t.Points[k].Y)
			k++
		case scan.Line:
			p.P.LineTo(t.Points[k].X, t.Points[k].Y)
			k++
		case scan.Quad:
			p.P.QuadTo(t.Points[k].X, t.Points[k].Y, t.Points[k+1].X, t.Points[k+1].Y)
			k += 2
		case scan.Conic:
			p.P.ConicTo(t.Points[k].X, t.Points[k].Y, t.Points[k+1].X, t.Points[k+1].Y, t.Weights[w])
			k, w = k+2, w+1
		case scan.Cubic:
			p.P.CubicTo(t.Points[k].X, t.Points[k].Y, t.Points[k+1].X, t.Points[k+1].Y, t.Points[k+2].X, t.Points[k+2].Y)
			k += 3
		case scan.Close:
			p.Close()
		}
	}
}
