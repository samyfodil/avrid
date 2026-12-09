package scan

// builder matches the part of SkPathBuilder the stroker uses: it adds verbs
// exactly as SkPathBuilder does, so the outline has the same points.
type builder struct {
	Path
	lastMove int
}

func (b *builder) reset() {
	b.Path.Reset()
	b.lastMove = -1
}

func (b *builder) lastVerb() (Verb, bool) {
	if len(b.Verbs) == 0 {
		return 0, false
	}
	return b.Verbs[len(b.Verbs)-1], true
}

func (b *builder) moveTo(p Point) {
	if v, ok := b.lastVerb(); ok && v == Move {
		b.Points[len(b.Points)-1] = p
		return
	}
	b.lastMove = len(b.Points)
	b.Verbs = append(b.Verbs, Move)
	b.Points = append(b.Points, p)
}

func (b *builder) ensureMove() {
	if v, ok := b.lastVerb(); !ok {
		b.moveTo(Point{})
	} else if v == Close {
		b.moveTo(b.Points[b.lastMove])
	}
}

func (b *builder) lineTo(p Point) {
	b.ensureMove()
	b.Verbs = append(b.Verbs, Line)
	b.Points = append(b.Points, p)
}

func (b *builder) quadTo(p1, p2 Point) {
	b.ensureMove()
	b.Verbs = append(b.Verbs, Quad)
	b.Points = append(b.Points, p1, p2)
}

func (b *builder) conicTo(p1, p2 Point, w float32) {
	b.ensureMove()
	if w <= 0 {
		b.lineTo(p2)
		return
	}
	b.Points = append(b.Points, p1, p2)
	switch {
	case w == 1:
		b.Verbs = append(b.Verbs, Quad)
	case isFinite32(w):
		b.Verbs = append(b.Verbs, Conic)
		b.Weights = append(b.Weights, w)
	default:
		b.Verbs = append(b.Verbs, Line, Line)
	}
}

func (b *builder) cubicTo(p1, p2, p3 Point) {
	b.ensureMove()
	b.Verbs = append(b.Verbs, Cubic)
	b.Points = append(b.Points, p1, p2, p3)
}

func (b *builder) close() {
	if v, ok := b.lastVerb(); ok && v != Close {
		b.ensureMove()
		b.Verbs = append(b.Verbs, Close)
	}
}

func (b *builder) setLastPoint(p Point) { b.Points[len(b.Points)-1] = p }

// reversePathTo matches SkPathBuilder::privateReversePathTo: the last contour
// of src, backwards, without its last point.
func (b *builder) reversePathTo(src *builder) {
	pts := src.Points
	pi := len(pts) - 1
	wi := len(src.Weights)
	for vi := len(src.Verbs) - 1; vi >= 0; vi-- {
		v := src.Verbs[vi]
		pi -= ptsInVerb(v)
		switch v {
		case Move:
			return
		case Line:
			b.lineTo(pts[pi])
		case Quad:
			b.quadTo(pts[pi+1], pts[pi])
		case Conic:
			wi--
			b.conicTo(pts[pi+1], pts[pi], src.Weights[wi])
		case Cubic:
			b.cubicTo(pts[pi+2], pts[pi+1], pts[pi])
		}
	}
}

// addPath matches SkPathBuilder::addPath in append mode, untransformed.
func (b *builder) addPath(src *builder) {
	if len(src.Verbs) == 0 {
		return
	}
	if len(b.Verbs) <= 1 {
		b.Verbs = append(b.Verbs[:0], src.Verbs...)
		b.Points = append(b.Points[:0], src.Points...)
		b.Weights = append(b.Weights[:0], src.Weights...)
		b.lastMove = lastMoveIndex(src.Verbs, len(src.Points))
		return
	}
	if n := len(b.Verbs); n > 0 && b.Verbs[n-1] == Move {
		b.Verbs = b.Verbs[:len(b.Verbs)-1]
		b.Points = b.Points[:len(b.Points)-1]
	}
	b.lastMove = lastMoveIndex(src.Verbs, len(src.Points)) + len(b.Points)
	b.Verbs = append(b.Verbs, src.Verbs...)
	b.Points = append(b.Points, src.Points...)
	b.Weights = append(b.Weights, src.Weights...)
}

// lastMoveIndex matches SkPathPriv::FindLastMoveToIndex.
func lastMoveIndex(verbs []Verb, npts int) int {
	pi := npts
	for i := len(verbs) - 1; i >= 0; i-- {
		pi -= ptsInVerb(verbs[i])
		if verbs[i] == Move {
			return pi
		}
	}
	return -1
}

func (b *builder) addPolygon(pts []Point, closed bool) {
	if len(pts) == 0 {
		return
	}
	b.moveTo(pts[0])
	if len(pts) > 1 {
		b.ensureMove()
		for _, p := range pts[1:] {
			b.Verbs = append(b.Verbs, Line)
			b.Points = append(b.Points, p)
		}
	}
	if closed {
		b.close()
	}
}

// rectPoint matches SkPath_RectPointIterator's point i.
func rectPoint(r rectF, i int) Point {
	switch i & 3 {
	case 0:
		return Point{r.l, r.t}
	case 1:
		return Point{r.r, r.t}
	case 2:
		return Point{r.r, r.b}
	}
	return Point{r.l, r.b}
}

func advance(i int, ccw bool, n int) int {
	if ccw {
		return (i + n - 1) % n
	}
	return (i + 1) % n
}

// addRect matches SkPathBuilder::addRect starting at corner index.
func (b *builder) addRect(r rectF, ccw bool, index int) {
	i := index % 4
	b.moveTo(rectPoint(r, i))
	for k := 0; k < 3; k++ {
		i = advance(i, ccw, 4)
		b.lineTo(rectPoint(r, i))
	}
	b.close()
}

// addOval matches SkPathBuilder::addOval starting at point index.
func (b *builder) addOval(r rectF, ccw bool, index int) {
	cx, cy := floatMidpoint(r.l, r.r), floatMidpoint(r.t, r.b)
	oval := [4]Point{{cx, r.t}, {r.r, cy}, {cx, r.b}, {r.l, cy}}
	oi := index % 4
	ri := index
	if ccw {
		ri++
	}
	ri %= 4
	b.moveTo(oval[oi])
	for k := 0; k < 4; k++ {
		ri = advance(ri, ccw, 4)
		oi = advance(oi, ccw, 4)
		b.conicTo(rectPoint(r, ri), oval[oi], root2Over2)
	}
	b.close()
}

// addCircle matches SkPathBuilder::addCircle, clockwise.
func (b *builder) addCircle(c Point, r float32) {
	if r >= 0 {
		b.addOval(rectF{c.X - r, c.Y - r, c.X + r, c.Y + r}, false, 1)
	}
}

// addRoundRect matches SkPathBuilder::addRRect of SkRRect::MakeRectXY(r, rad,
// rad) with the default start index.
func (b *builder) addRoundRect(r rectF, rad float32, ccw bool) {
	index := 6
	if ccw {
		index = 7
	}
	if !isFinite32(r.l) || !isFinite32(r.t) || !isFinite32(r.r) || !isFinite32(r.b) {
		b.addRect(rectF{}, ccw, (index+1)/2)
		return
	}
	if r.l > r.r {
		r.l, r.r = r.r, r.l
	}
	if r.t > r.b {
		r.t, r.b = r.b, r.t
	}
	if !(r.l < r.r && r.t < r.b) {
		b.addRect(r, ccw, (index+1)/2)
		return
	}
	xr, yr := rad, rad
	if !isFinite32(xr) || !isFinite32(yr) {
		xr, yr = 0, 0
	}
	circular := xr == yr
	w, h := r.r-r.l, r.b-r.t
	halfW, halfH := floatMidpoint(-r.l, r.r), floatMidpoint(-r.t, r.b)
	if w < xr+xr || h < yr+yr {
		scale := minf(w/(xr+xr), h/(yr+yr))
		xr = mul(xr, scale)
		yr = mul(yr, scale)
		xr = minf(xr, halfW)
		yr = minf(yr, halfH)
		if circular {
			xr = minf(xr, yr)
			yr = xr
		}
	}
	if xr <= 0 || yr <= 0 {
		b.addRect(r, ccw, (index+1)/2)
		return
	}
	if xr >= halfW && yr >= halfH {
		b.addOval(r, ccw, index/2)
		return
	}
	rr := [8]Point{
		{r.l + xr, r.t}, {r.r - xr, r.t}, {r.r, r.t + yr}, {r.r, r.b - yr},
		{r.r - xr, r.b}, {r.l + xr, r.b}, {r.l, r.b - yr}, {r.l, r.t + yr},
	}
	ri := index % 8
	ci := index / 2
	if ccw {
		ci++
	}
	ci %= 4
	b.moveTo(rr[ri])
	for k := 0; k < 4; k++ {
		ri = advance(ri, ccw, 8)
		b.lineTo(rr[ri])
		ci = advance(ci, ccw, 4)
		ri = advance(ri, ccw, 8)
		b.conicTo(rectPoint(r, ci), rr[ri], root2Over2)
	}
	b.close()
}

// copyTo makes dst a copy of b, reusing dst's slices.
func (b *builder) copyTo(dst *Path) {
	dst.Verbs = append(dst.Verbs[:0], b.Verbs...)
	dst.Points = append(dst.Points[:0], b.Points...)
	dst.Weights = append(dst.Weights[:0], b.Weights...)
}

// copyFrom makes b a copy of src.
func (b *builder) copyFrom(src *builder) {
	src.copyTo(&b.Path)
	b.lastMove = src.lastMove
}

// reverseAddPath matches SkPathBuilder::privateReverseAddPath: each contour of
// a path, last first, backwards.
func (b *builder) reverseAddPath(verbs []Verb, pts []Point, ws []float32) {
	pi, wi := len(pts), len(ws)
	needMove, needClose := true, false
	for vi := len(verbs) - 1; vi >= 0; vi-- {
		v := verbs[vi]
		if needMove {
			pi--
			b.moveTo(pts[pi])
			needMove = false
		}
		pi -= ptsInVerb(v)
		switch v {
		case Move:
			if needClose {
				b.close()
				needClose = false
			}
			needMove = true
			pi++
		case Line:
			b.lineTo(pts[pi])
		case Quad:
			b.quadTo(pts[pi+1], pts[pi])
		case Conic:
			wi--
			b.conicTo(pts[pi+1], pts[pi], ws[wi])
		case Cubic:
			b.cubicTo(pts[pi+2], pts[pi+1], pts[pi])
		case Close:
			needClose = true
		}
	}
}
