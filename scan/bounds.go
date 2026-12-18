package scan

// TightBounds is the smallest rectangle holding p's curves, as
// SkPath::computeTightBounds finds it: its points on the curves, with
// each curve's extremes, rather than its control points. It is not ok
// for a path without points.
func (p *Path) TightBounds() (x0, y0, x1, y1 float32, ok bool) {
	if len(p.Points) == 0 {
		return 0, 0, 0, 0, false
	}
	x0, y0 = p.Points[0].X, p.Points[0].Y
	x1, y1 = x0, y0
	add := func(q Point) {
		x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
	}
	pi, wi := 0, 0
	last := Point{}
	for _, v := range p.Verbs {
		switch v {
		case Move, Line:
			last = p.Points[pi]
			add(last)
			pi++
		case Quad:
			q := []Point{last, p.Points[pi], p.Points[pi+1]}
			var t float32
			if isNotMonotonic(q[0].X, q[1].X, q[2].X) && validUnitDivide(q[0].X-q[1].X, q[0].X-q[1].X-q[1].X+q[2].X, &t) != 0 {
				add(evalQuadAt(q, t))
			}
			if isNotMonotonic(q[0].Y, q[1].Y, q[2].Y) && validUnitDivide(q[0].Y-q[1].Y, q[0].Y-q[1].Y-q[1].Y+q[2].Y, &t) != 0 {
				add(evalQuadAt(q, t))
			}
			last = q[2]
			add(last)
			pi += 2
		case Conic:
			q, w := []Point{last, p.Points[pi], p.Points[pi+1]}, p.Weights[wi]
			for _, ax := range [2][3]float32{{q[0].X, q[1].X, q[2].X}, {q[0].Y, q[1].Y, q[2].Y}} {
				p20, p10 := ax[2]-ax[0], ax[1]-ax[0]
				wp10 := mul(w, p10)
				var ts [2]float32
				if findUnitQuadRoots(mul(w, p20)-p20, p20-2*wp10, wp10, &ts) == 1 {
					add(conicEvalAt(q, w, ts[0]))
				}
			}
			last = q[2]
			add(last)
			pi += 2
			wi++
		case Cubic:
			q := []Point{last, p.Points[pi], p.Points[pi+1], p.Points[pi+2]}
			var ts [2]float32
			for k, n := 0, findCubicExtrema(q[0].X, q[1].X, q[2].X, q[3].X, &ts); k < n; k++ {
				add(evalCubicAt(q, ts[k]))
			}
			for k, n := 0, findCubicExtrema(q[0].Y, q[1].Y, q[2].Y, q[3].Y, &ts); k < n; k++ {
				add(evalCubicAt(q, ts[k]))
			}
			last = q[3]
			add(last)
			pi += 3
		}
	}
	return x0, y0, x1, y1, true
}
