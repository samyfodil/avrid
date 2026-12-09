package scan

// Contains reports whether p filled by rule contains (x, y), as Blink
// hit tests a canvas path: false outside p's bounds, counting their right
// and bottom edges, and otherwise SkPath::contains, under which a point on
// the outline is inside. Curves are taken as fine polylines, which only
// matters for points within a hair of one.
func Contains(p *Path, rule FillRule, x, y float32) bool {
	if !isFinite32(x) || !isFinite32(y) || len(p.Points) == 0 {
		return false
	}
	l, t := p.Points[0].X, p.Points[0].Y
	r, b := l, t
	for _, q := range p.Points {
		if !isFinite32(q.X) || !isFinite32(q.Y) {
			return false
		}
		l, t, r, b = min(l, q.X), min(t, q.Y), max(r, q.X), max(b, q.Y)
	}
	if x < l || x > r || y < t || y > b {
		return false
	}
	w, on := 0, 0
	p.segments(func(a, c Point) { w += windingLine(a, c, x, y, &on) })
	evenOdd := rule == EvenOdd
	if evenOdd {
		w &= 1
	}
	if w != 0 {
		return true
	}
	if on <= 1 || on&1 != 0 || evenOdd {
		return on&1 != 0
	}
	var buf [8]Point
	tangents := buf[:0]
	p.segments(func(a, c Point) {
		if !between(a.Y, y, c.Y) || !between(a.X, x, c.X) {
			return
		}
		dx, dy := c.X-a.X, c.Y-a.Y
		if !nearlyEqual32(mul(x-a.X, dy), mul(dx, y-a.Y)) {
			return
		}
		v := Point{dx, dy}
		for i, u := range tangents {
			if nearlyZero(mul(u.X, v.Y)-mul(u.Y, v.X)) && sign(mul(v.X, u.X)) <= 0 && sign(mul(v.Y, u.Y)) <= 0 {
				tangents[i] = tangents[len(tangents)-1]
				tangents = tangents[:len(tangents)-1]
				return
			}
		}
		tangents = append(tangents, v)
	})
	return len(tangents) != 0
}

// windingLine matches Skia's winding_line: the winding of line a→c at (x, y),
// counting in on where (x, y) lies on it.
func windingLine(a, c Point, x, y float32, on *int) int {
	y0, y1 := a.Y, c.Y
	dir := 1
	if y0 > y1 {
		y0, y1 = y1, y0
		dir = -1
	}
	if y < y0 || y > y1 {
		return 0
	}
	if a.Y == c.Y {
		if between(a.X, x, c.X) && x != c.X {
			*on++
		}
		return 0
	}
	if x == a.X && y == a.Y {
		*on++
		return 0
	}
	if y == y1 {
		return 0
	}
	cross := mul(c.X-a.X, y-a.Y) - mul(c.Y-a.Y, x-a.X)
	switch {
	case cross == 0:
		if x != c.X || y != c.Y {
			*on++
		}
		return 0
	case sign(cross) == dir:
		return 0
	}
	return dir
}

func sign(v float32) int {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

// containsSteps is how many lines a curve is taken as.
const containsSteps = 32

// segments calls fn with each line of p, its curves as polylines and
// every contour closed.
func (p *Path) segments(fn func(a, b Point)) {
	var start, cur Point
	open := false
	pi, wi := 0, 0
	closeContour := func() {
		if open && cur != start {
			fn(cur, start)
		}
		open = false
	}
	curve := func(n int, at func(t float32) Point) {
		for k := 1; k <= containsSteps; k++ {
			q := at(float32(k) / containsSteps)
			if k == containsSteps {
				q = p.Points[pi+n-1]
			}
			fn(cur, q)
			cur = q
		}
	}
	for _, v := range p.Verbs {
		switch v {
		case Move:
			closeContour()
			start, cur, open = p.Points[pi], p.Points[pi], true
			pi++
		case Line:
			fn(cur, p.Points[pi])
			cur = p.Points[pi]
			pi++
		case Quad:
			q := [3]Point{cur, p.Points[pi], p.Points[pi+1]}
			curve(2, func(t float32) Point { return evalQuadAt(q[:], t) })
			pi += 2
		case Conic:
			q := [3]Point{cur, p.Points[pi], p.Points[pi+1]}
			w := p.Weights[wi]
			curve(2, func(t float32) Point { return conicEvalAt(q[:], w, t) })
			pi += 2
			wi++
		case Cubic:
			q := [4]Point{cur, p.Points[pi], p.Points[pi+1], p.Points[pi+2]}
			curve(3, func(t float32) Point { return evalCubicAt(q[:], t) })
			pi += 3
		case Close:
			closeContour()
			cur, open = start, true
		}
	}
	closeContour()
}
