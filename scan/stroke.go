package scan

import "math"

// Cap is how a stroke draws the ends of an open contour.
type Cap uint8

const (
	ButtCap Cap = iota
	RoundCap
	SquareCap
)

// Join is how a stroke draws the corner between two segments.
type Join uint8

const (
	MiterJoin Join = iota
	RoundJoin
	BevelJoin
)

const (
	tangentRecursiveLimit = 5 * 3
	cubicRecursiveLimit   = 24
	conicRecursiveLimit   = 16
	quadRecursiveLimit    = 16
	oneOverSqrt2          = 0.707106781
	scalarSqrt2           = 1.41421356
)

type resultType uint8

const (
	splitResult resultType = iota
	degenerateResult
	quadResult
)

type reductionType uint8

const (
	pointReduction reductionType = iota
	lineReduction
	quadReduction
	degenerateReduction
	degenerate2Reduction
	degenerate3Reduction
)

// Stroker turns paths into the outlines Skia's SkStroke::strokePath makes
// of them. It keeps its buffers between calls, so a reused Stroker does
// not allocate once they have grown.
type Stroker struct {
	norm                 normalizer
	inner, outer, cusper builder

	radius, invMiterLimit                     float32
	resScale, invResScale, invResScaleSquared float32
	firstNormal, prevNormal                   Point
	firstUnitNormal, prevUnitNormal           Point
	firstPt, prevPt, firstOuterPt             Point
	firstOuterPtIndexInContour, segmentCount  int
	prevIsLine, foundTangents, joinCompleted  bool
	ignoreCenter                              bool
	strokeType                                float32
	recursionDepth                            int
	cap                                       Cap
	join                                      Join
}

// quadConstruct matches SkQuadConstruct: the quad being fitted to a piece of
// the offset curve.
type quadConstruct struct {
	quad                     [3]Point
	tangentStart, tangentEnd Point
	startT, midT, endT       float32
	startSet, endSet         bool
	oppositeTangents         bool
}

func (q *quadConstruct) init(start, end float32) bool {
	q.startT = start
	q.midT = (start + end) * 0.5
	q.endT = end
	q.startSet, q.endSet = false, false
	return q.startT < q.midT && q.midT < q.endT
}

func (q *quadConstruct) initWithStart(parent *quadConstruct) bool {
	if !q.init(parent.startT, parent.midT) {
		return false
	}
	q.quad[0] = parent.quad[0]
	q.tangentStart = parent.tangentStart
	q.startSet = true
	return true
}

func (q *quadConstruct) initWithEnd(parent *quadConstruct) bool {
	if !q.init(parent.midT, parent.endT) {
		return false
	}
	q.quad[2] = parent.quad[2]
	q.tangentEnd = parent.tangentEnd
	q.endSet = true
	return true
}

// Stroke resets dst and fills it with the outline of src stroked with the
// given width, miter limit, cap and join, as SkStroke::strokePath does;
// dst is meant to be filled with NonZero. resScale is how much the device
// magnifies the path, which sets how closely curves are followed.
func (s *Stroker) Stroke(dst, src *Path, width, miterLimit float32, c Cap, j Join, resScale float32) {
	s.stroke(dst, src, width, miterLimit, c, j, resScale, false)
}

// StrokeAndFill is Stroke for Skia's stroke-and-fill style: the stroke
// and src's own area, as the one path SkStroke makes with fDoFill.
func (s *Stroker) StrokeAndFill(dst, src *Path, width, miterLimit float32, c Cap, j Join, resScale float32) {
	s.stroke(dst, src, width, miterLimit, c, j, resScale, true)
}

func (s *Stroker) stroke(dst, src *Path, width, miterLimit float32, c Cap, j Join, resScale float32, fill bool) {
	dst.Reset()
	radius := width / 2
	if radius <= 0 {
		return
	}
	verbs, pts, ws := s.norm.normalize(src)
	if !allFinite(pts) {
		return
	}
	s.outer.reset()
	if rc, ok := isRectContour(verbs, pts); ok && rc.closed {
		s.strokeRect(rc.r, width, miterLimit, j, !rc.cw, fill)
		s.outer.copyTo(dst)
		return
	}
	s.init(radius, miterLimit, c, j, resScale)
	s.ignoreCenter = fill && lineOnly(verbs) && lastContourClosed(verbs) && pathConvex(verbs, pts)
	it := pathIter{verbs: verbs, src: pts, ws: ws}
	lastSegment := Move
	for {
		v, ok := it.next()
		if !ok {
			break
		}
		switch v {
		case Move:
			s.moveTo(it.pts[0])
		case Line:
			s.lineTo(it.pts[1], &it)
			lastSegment = Line
		case Quad:
			s.quadTo(it.pts[1], it.pts[2])
			lastSegment = Quad
		case Conic:
			s.conicTo(it.pts[1], it.pts[2], it.w)
			lastSegment = Conic
		case Cubic:
			s.cubicTo(it.pts[1], it.pts[2], it.pts[3])
			lastSegment = Cubic
		case Close:
			if c != ButtCap {
				if s.segmentCount == 0 {
					s.lineTo(s.firstPt, nil)
					lastSegment = Line
					break
				}
				if s.isCurrentContourEmpty() {
					lastSegment = Line
					break
				}
			}
			s.finishContour(true, lastSegment == Line)
		}
	}
	s.finishContour(false, lastSegment == Line)
	if fill && !s.ignoreCenter {
		if firstDirection(verbs, pts) == dirCCW {
			s.outer.reverseAddPath(verbs, pts, ws)
		} else {
			s.outer.addPath(&builder{Path: Path{verbs, pts, ws}})
		}
	}
	s.outer.copyTo(dst)
}

func (s *Stroker) init(radius, miterLimit float32, c Cap, j Join, resScale float32) {
	s.radius = radius
	s.resScale = resScale
	s.invMiterLimit = 0
	if j == MiterJoin {
		if miterLimit <= 1 {
			j = BevelJoin
		} else {
			s.invMiterLimit = 1 / miterLimit
		}
	}
	s.cap, s.join = c, j
	s.segmentCount = -1
	s.firstOuterPtIndexInContour = 0
	s.prevIsLine = false
	s.inner.reset()
	s.cusper.reset()
	s.invResScale = 1 / (resScale * 4)
	s.invResScaleSquared = mul(s.invResScale, s.invResScale)
	s.recursionDepth = 0
}

// pathIter matches SkPath::Iter without forced closing: a close that does not
// end where its contour began first yields the closing line.
type pathIter struct {
	verbs          []Verb
	src            []Point
	ws             []float32
	vi, pi, wi     int
	lastPt, moveTo Point
	pts            [4]Point
	w              float32
}

func isNaNPoint(p Point) bool { return p.X != p.X || p.Y != p.Y }

func (it *pathIter) autoClose() Verb {
	if it.lastPt != it.moveTo {
		if isNaNPoint(it.lastPt) || isNaNPoint(it.moveTo) {
			return Close
		}
		it.pts[0] = it.lastPt
		it.pts[1] = it.moveTo
		it.lastPt = it.moveTo
		return Line
	}
	it.pts[0] = it.moveTo
	return Close
}

func (it *pathIter) next() (Verb, bool) {
	if it.vi == len(it.verbs) {
		return 0, false
	}
	v := it.verbs[it.vi]
	it.vi++
	switch v {
	case Move:
		if it.vi == len(it.verbs) {
			return 0, false
		}
		it.moveTo = it.src[it.pi]
		it.pts[0] = it.moveTo
		it.pi++
		it.lastPt = it.moveTo
	case Line:
		it.pts[0] = it.lastPt
		it.pts[1] = it.src[it.pi]
		it.lastPt = it.pts[1]
		it.pi++
	case Quad, Conic:
		if v == Conic {
			it.w = it.ws[it.wi]
			it.wi++
		}
		it.pts[0] = it.lastPt
		it.pts[1], it.pts[2] = it.src[it.pi], it.src[it.pi+1]
		it.lastPt = it.pts[2]
		it.pi += 2
	case Cubic:
		it.pts[0] = it.lastPt
		it.pts[1], it.pts[2], it.pts[3] = it.src[it.pi], it.src[it.pi+1], it.src[it.pi+2]
		it.lastPt = it.pts[3]
		it.pi += 3
	case Close:
		v = it.autoClose()
		if v == Line {
			it.vi--
		}
		it.lastPt = it.moveTo
	}
	return v, true
}

// hasValidTangent is has_valid_tangent: whether a segment with a direction
// follows in the contour.
func hasValidTangent(iter *pathIter) bool {
	it := *iter
	for {
		v, ok := it.next()
		if !ok {
			return false
		}
		p := &it.pts
		switch v {
		case Move, Close:
			return false
		case Line:
			if p[0] == p[1] {
				continue
			}
			return true
		case Quad, Conic:
			if p[0] == p[1] && p[0] == p[2] {
				continue
			}
			return true
		case Cubic:
			if p[0] == p[1] && p[0] == p[2] && p[0] == p[3] {
				continue
			}
			return true
		}
	}
}

func add(a, b Point) Point           { return Point{a.X + b.X, a.Y + b.Y} }
func neg(a Point) Point              { return Point{-a.X, -a.Y} }
func scale(a Point, s float32) Point { return Point{mul(a.X, s), mul(a.Y, s)} }
func rotateCCW(a Point) Point        { return Point{a.Y, -a.X} }
func rotateCW(a Point) Point         { return Point{-a.Y, a.X} }
func isZero(a Point) bool            { return a.X == 0 && a.Y == 0 }
func lengthSqd(a Point) float32      { return dot(a, a) }
func distanceToSqd(a, b Point) float32 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return mul(dx, dx) + mul(dy, dy)
}
func nearlyZero(x float32) bool { return abs(x) <= scalarNearlyZero }

// setLength matches SkPoint::setLength, in double precision; it gives the zero
// vector when (x, y) has no direction.
func setLength(x, y, length float32) Point {
	xx, yy := float64(x), float64(y)
	dmag := math.Sqrt(float64(xx*xx) + float64(yy*yy))
	dscale := float64(length) / dmag
	x = float32(float64(x) * dscale)
	y = float32(float64(y) * dscale)
	if !isFinite32(x) || !isFinite32(y) || (x == 0 && y == 0) {
		return Point{}
	}
	return Point{x, y}
}

func canNormalize(v Point) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && (v.X != 0 || v.Y != 0)
}

func degenerateVector(v Point) bool { return !canNormalize(v) }

func setNormalUnitNormal(v Point, radius float32) (normal, unit Point, ok bool) {
	unit = setLength(v.X, v.Y, 1)
	if isZero(unit) {
		return Point{}, Point{}, false
	}
	unit = rotateCCW(unit)
	return scale(unit, radius), unit, true
}

func (s *Stroker) setNormalUnitNormal(before, after Point) (Point, Point, bool) {
	return setNormalUnitNormal(Point{mul(after.X-before.X, s.resScale), mul(after.Y-before.Y, s.resScale)}, s.radius)
}

func isClockwise(before, after Point) bool {
	return mul(before.X, after.Y) > mul(before.Y, after.X)
}

func (s *Stroker) outerSink() *builder {
	if s.strokeType > 0 {
		return &s.outer
	}
	return &s.inner
}

func (s *Stroker) preJoinTo(currPt Point, currIsLine bool) (Point, Point, bool) {
	normal, unit, ok := s.setNormalUnitNormal(s.prevPt, currPt)
	if !ok {
		if s.cap == ButtCap {
			return Point{}, Point{}, false
		}
		normal = Point{s.radius, 0}
		unit = Point{1, 0}
	}
	if s.segmentCount == 0 {
		s.firstNormal = normal
		s.firstUnitNormal = unit
		s.firstOuterPt = add(s.prevPt, normal)
		s.outer.moveTo(s.firstOuterPt)
		s.inner.moveTo(sub(s.prevPt, normal))
	} else {
		s.joiner(s.prevUnitNormal, s.prevPt, unit, s.prevIsLine, currIsLine)
	}
	s.prevIsLine = currIsLine
	return normal, unit, true
}

func (s *Stroker) postJoinTo(currPt, normal, unit Point) {
	s.joinCompleted = true
	s.prevPt = currPt
	s.prevUnitNormal = unit
	s.prevNormal = normal
	s.segmentCount++
}

func (s *Stroker) finishContour(close, currIsLine bool) {
	if s.segmentCount > 0 {
		if close {
			s.joiner(s.prevUnitNormal, s.prevPt, s.firstUnitNormal, s.prevIsLine, currIsLine)
			s.outer.close()
			if s.ignoreCenter {
				if pathBounds(s.inner.Points).contains(pathBounds(s.outer.Points)) {
					s.outer.copyFrom(&s.inner)
				}
			} else if n := len(s.inner.Points); n > 0 {
				s.outer.moveTo(s.inner.Points[n-1])
				s.outer.reversePathTo(&s.inner)
				s.outer.close()
			}
		} else if n := len(s.inner.Points); n > 0 {
			s.capper(s.prevPt, s.prevNormal, s.inner.Points[n-1], currIsLine)
			s.outer.reversePathTo(&s.inner)
			s.capper(s.firstPt, neg(s.firstNormal), s.firstOuterPt, s.prevIsLine)
			s.outer.close()
		}
		if len(s.cusper.Verbs) > 0 {
			s.outer.addPath(&s.cusper)
			s.cusper.reset()
		}
	}
	s.inner.reset()
	s.segmentCount = -1
	s.firstOuterPtIndexInContour = len(s.outer.Points)
}

func zeroLengthSincePoint(pts []Point, start int) bool {
	if len(pts)-start < 2 {
		return true
	}
	first := pts[start]
	for _, p := range pts[start+1:] {
		if first != p {
			return false
		}
	}
	return true
}

func (s *Stroker) isCurrentContourEmpty() bool {
	return zeroLengthSincePoint(s.inner.Points, 0) &&
		zeroLengthSincePoint(s.outer.Points, s.firstOuterPtIndexInContour)
}

func (s *Stroker) moveTo(p Point) {
	if s.segmentCount > 0 {
		s.finishContour(false, false)
	}
	s.segmentCount = 0
	s.firstPt, s.prevPt = p, p
	s.joinCompleted = false
}

func (s *Stroker) lineTo(currPt Point, iter *pathIter) {
	teeny := equalsWithinTolerance(s.prevPt, currPt, mul(scalarNearlyZero, s.invResScale))
	if s.cap == ButtCap && teeny {
		return
	}
	if teeny && (s.joinCompleted || (iter != nil && hasValidTangent(iter))) {
		return
	}
	normal, unit, ok := s.preJoinTo(currPt, true)
	if !ok {
		return
	}
	s.outer.lineTo(add(currPt, normal))
	s.inner.lineTo(sub(currPt, normal))
	s.postJoinTo(currPt, normal, unit)
}

func (s *Stroker) setQuadEndNormal(quad *[3]Point, normalAB, unitAB Point) (Point, Point) {
	normal, unit, ok := s.setNormalUnitNormal(quad[1], quad[2])
	if !ok {
		return normalAB, unitAB
	}
	return normal, unit
}

func (s *Stroker) setCubicEndNormal(cubic *[4]Point, normalAB, unitAB Point) (Point, Point) {
	ab := sub(cubic[1], cubic[0])
	cd := sub(cubic[3], cubic[2])
	degAB := degenerateVector(ab)
	degCD := degenerateVector(cd)
	if degAB && degCD {
		return normalAB, unitAB
	}
	if degAB {
		ab = sub(cubic[2], cubic[0])
		degAB = degenerateVector(ab)
	}
	if degCD {
		cd = sub(cubic[3], cubic[1])
		degCD = degenerateVector(cd)
	}
	if degAB || degCD {
		return normalAB, unitAB
	}
	normal, unit, ok := setNormalUnitNormal(cd, s.radius)
	if !ok {
		return normalAB, unitAB
	}
	return normal, unit
}

func (s *Stroker) initQuad(outer bool, q *quadConstruct, tStart, tEnd float32) {
	s.strokeType = -1
	if outer {
		s.strokeType = 1
	}
	s.foundTangents = false
	s.recursionDepth = 0
	q.init(tStart, tEnd)
}

func ptToLine(pt, lineStart, lineEnd Point) float32 {
	dxy := sub(lineEnd, lineStart)
	ab0 := sub(pt, lineStart)
	numer := dot(dxy, ab0)
	denom := dot(dxy, dxy)
	t := numer / denom
	if t >= 0 && t <= 1 {
		hit := Point{mul(lineStart.X, 1-t) + mul(lineEnd.X, t), mul(lineStart.Y, 1-t) + mul(lineEnd.Y, t)}
		return distanceToSqd(hit, pt)
	}
	return distanceToSqd(pt, lineStart)
}

func ptToTangentLine(pt, lineStart, tangent Point) float32 {
	ab0 := sub(pt, lineStart)
	numer := dot(tangent, ab0)
	denom := dot(tangent, tangent)
	t := numer / denom
	if t >= 0 && t <= 1 {
		hit := Point{lineStart.X + mul(tangent.X, t), lineStart.Y + mul(tangent.Y, t)}
		return distanceToSqd(hit, pt)
	}
	return distanceToSqd(pt, lineStart)
}

func cubicInLine(cubic *[4]Point) bool {
	ptMax := float32(-1)
	var outer1, outer2 int
	for index := 0; index < 3; index++ {
		for inner := index + 1; inner < 4; inner++ {
			d := sub(cubic[inner], cubic[index])
			testMax := maxf(abs(d.X), abs(d.Y))
			if ptMax < testMax {
				outer1, outer2, ptMax = index, inner, testMax
			}
		}
	}
	mid1 := (1 + (2 >> outer2)) >> outer1
	mid2 := outer1 ^ outer2 ^ mid1
	lineSlop := mul(mul(ptMax, ptMax), 0.00001)
	return ptToLine(cubic[mid1], cubic[outer1], cubic[outer2]) <= lineSlop &&
		ptToLine(cubic[mid2], cubic[outer1], cubic[outer2]) <= lineSlop
}

func quadInLine(quad *[3]Point) bool {
	ptMax := float32(-1)
	var outer1, outer2 int
	for index := 0; index < 2; index++ {
		for inner := index + 1; inner < 3; inner++ {
			d := sub(quad[inner], quad[index])
			testMax := maxf(abs(d.X), abs(d.Y))
			if ptMax < testMax {
				outer1, outer2, ptMax = index, inner, testMax
			}
		}
	}
	mid := outer1 ^ outer2 ^ 3
	lineSlop := mul(mul(ptMax, ptMax), 0.000005)
	return ptToLine(quad[mid], quad[outer1], quad[outer2]) <= lineSlop
}

func checkCubicLinear(cubic *[4]Point, reduction *[3]Point) (reductionType, Point) {
	degAB := degenerateVector(sub(cubic[1], cubic[0]))
	degBC := degenerateVector(sub(cubic[2], cubic[1]))
	degCD := degenerateVector(sub(cubic[3], cubic[2]))
	if degAB && degBC && degCD {
		return pointReduction, Point{}
	}
	if bool2int(degAB)+bool2int(degBC)+bool2int(degCD) == 2 {
		return lineReduction, Point{}
	}
	if !cubicInLine(cubic) {
		if degAB {
			return quadReduction, cubic[2]
		}
		return quadReduction, cubic[1]
	}
	var tValues [3]float32
	count := findCubicMaxCurvature(cubic[:], &tValues)
	rCount := 0
	for _, t := range tValues[:count] {
		if 0 >= t || t >= 1 {
			continue
		}
		reduction[rCount] = evalCubicAt(cubic[:], t)
		if reduction[rCount] != cubic[0] && reduction[rCount] != cubic[3] {
			rCount++
		}
	}
	if rCount == 0 {
		return lineReduction, Point{}
	}
	return quadReduction + reductionType(rCount), Point{}
}

func checkQuadLinear(quad *[3]Point, w float32, isConic bool) (reductionType, Point) {
	degAB := degenerateVector(sub(quad[1], quad[0]))
	degBC := degenerateVector(sub(quad[2], quad[1]))
	if degAB && degBC {
		return pointReduction, Point{}
	}
	if degAB || degBC {
		return lineReduction, Point{}
	}
	if !quadInLine(quad) {
		return quadReduction, Point{}
	}
	t := findQuadMaxCurvature(quad[:])
	if isConic {
		if t == 0 || t != t {
			return lineReduction, Point{}
		}
		return degenerateReduction, conicEvalAt(quad[:], w, t)
	}
	if t == 0 || t == 1 {
		return lineReduction, Point{}
	}
	return degenerateReduction, evalQuadAt(quad[:], t)
}

func (s *Stroker) conicTo(pt1, pt2 Point, w float32) {
	conic := [3]Point{s.prevPt, pt1, pt2}
	rt, reduction := checkQuadLinear(&conic, w, true)
	if rt == pointReduction || rt == lineReduction {
		s.lineTo(pt2, nil)
		return
	}
	if rt == degenerateReduction {
		s.lineTo(reduction, nil)
		saveJoin := s.join
		s.join = RoundJoin
		s.lineTo(pt2, nil)
		s.join = saveJoin
		return
	}
	normalAB, unitAB, ok := s.preJoinTo(pt1, false)
	if !ok {
		s.lineTo(pt2, nil)
		return
	}
	var q quadConstruct
	s.initQuad(true, &q, 0, 1)
	s.conicStroke(&conic, w, &q)
	s.initQuad(false, &q, 0, 1)
	s.conicStroke(&conic, w, &q)
	normalBC, unitBC := s.setQuadEndNormal(&conic, normalAB, unitAB)
	s.postJoinTo(pt2, normalBC, unitBC)
}

func (s *Stroker) quadTo(pt1, pt2 Point) {
	quad := [3]Point{s.prevPt, pt1, pt2}
	rt, reduction := checkQuadLinear(&quad, 0, false)
	if rt == pointReduction || rt == lineReduction {
		s.lineTo(pt2, nil)
		return
	}
	if rt == degenerateReduction {
		s.lineTo(reduction, nil)
		saveJoin := s.join
		s.join = RoundJoin
		s.lineTo(pt2, nil)
		s.join = saveJoin
		return
	}
	normalAB, unitAB, ok := s.preJoinTo(pt1, false)
	if !ok {
		s.lineTo(pt2, nil)
		return
	}
	var q quadConstruct
	s.initQuad(true, &q, 0, 1)
	s.quadStroke(&quad, &q)
	s.initQuad(false, &q, 0, 1)
	s.quadStroke(&quad, &q)
	normalBC, unitBC := s.setQuadEndNormal(&quad, normalAB, unitAB)
	s.postJoinTo(pt2, normalBC, unitBC)
}

// perpRay is a point on the curve, the point a radius away along its
// normal, and the radius long tangent there.
type perpRay struct{ tPt, onPt, tangent Point }

func (s *Stroker) setRayPts(tPt, dxy Point) perpRay {
	d := setLength(dxy.X, dxy.Y, s.radius)
	if isZero(d) {
		d = Point{s.radius, 0}
	}
	axisFlip := s.strokeType
	return perpRay{tPt, Point{tPt.X + mul(axisFlip, d.Y), tPt.Y - mul(axisFlip, d.X)}, d}
}

func (s *Stroker) conicPerpRay(conic *[3]Point, w, t float32) perpRay {
	tPt := conicEvalAt(conic[:], w, t)
	dxy := conicEvalTangentAt(conic[:], w, t)
	if isZero(dxy) {
		dxy = sub(conic[2], conic[0])
	}
	return s.setRayPts(tPt, dxy)
}

func (s *Stroker) conicQuadEnds(conic *[3]Point, w float32, q *quadConstruct) {
	if !q.startSet {
		r := s.conicPerpRay(conic, w, q.startT)
		q.quad[0], q.tangentStart = r.onPt, r.tangent
		q.startSet = true
	}
	if !q.endSet {
		r := s.conicPerpRay(conic, w, q.endT)
		q.quad[2], q.tangentEnd = r.onPt, r.tangent
		q.endSet = true
	}
}

func (s *Stroker) cubicPerpRay(cubic *[4]Point, t float32) perpRay {
	tPt := evalCubicAt(cubic[:], t)
	dxy := evalCubicTangentAt(cubic[:], t)
	if isZero(dxy) {
		var chopped [7]Point
		cPts := cubic[:]
		switch {
		case nearlyZero(t):
			dxy = sub(cubic[2], cubic[0])
		case nearlyZero(1 - t):
			dxy = sub(cubic[3], cubic[1])
		default:
			chopCubicAt(cubic[:], chopped[:], t)
			dxy = sub(chopped[3], chopped[2])
			if isZero(dxy) {
				dxy = sub(chopped[3], chopped[1])
				cPts = chopped[:]
			}
		}
		if isZero(dxy) {
			dxy = sub(cPts[3], cPts[0])
		}
	}
	return s.setRayPts(tPt, dxy)
}

func (s *Stroker) cubicQuadEnds(cubic *[4]Point, q *quadConstruct) {
	if !q.startSet {
		r := s.cubicPerpRay(cubic, q.startT)
		q.quad[0], q.tangentStart = r.onPt, r.tangent
		q.startSet = true
	}
	if !q.endSet {
		r := s.cubicPerpRay(cubic, q.endT)
		q.quad[2], q.tangentEnd = r.onPt, r.tangent
		q.endSet = true
	}
}

func (s *Stroker) quadPerpRay(quad *[3]Point, t float32) perpRay {
	tPt := evalQuadAt(quad[:], t)
	dxy := evalQuadTangentAt(quad[:], t)
	if isZero(dxy) {
		dxy = sub(quad[2], quad[0])
	}
	return s.setRayPts(tPt, dxy)
}

func (s *Stroker) intersectRay(q *quadConstruct, ctrlPt bool) resultType {
	start, end := q.quad[0], q.quad[2]
	aLen, bLen := q.tangentStart, q.tangentEnd
	denom := cross(aLen, bLen)
	if denom == 0 || !isFinite32(denom) {
		q.oppositeTangents = dot(aLen, bLen) < 0
		return degenerateResult
	}
	q.oppositeTangents = false
	ab0 := sub(start, end)
	numerA := cross(bLen, ab0)
	numerB := cross(aLen, ab0)
	if (numerA >= 0) == (numerB >= 0) {
		dist1 := ptToTangentLine(start, end, q.tangentEnd)
		dist2 := ptToTangentLine(end, start, q.tangentStart)
		if maxf(dist1, dist2) <= s.invResScaleSquared {
			return degenerateResult
		}
		return splitResult
	}
	numerA /= denom
	if numerA > numerA-1 {
		if ctrlPt {
			q.quad[1] = Point{start.X + mul(q.tangentStart.X, numerA), start.Y + mul(q.tangentStart.Y, numerA)}
		}
		return quadResult
	}
	q.oppositeTangents = dot(aLen, bLen) < 0
	return degenerateResult
}

func (s *Stroker) tangentsMeet(cubic *[4]Point, q *quadConstruct) resultType {
	s.cubicQuadEnds(cubic, q)
	return s.intersectRay(q, false)
}

func intersectQuadRay(line *[2]Point, quad *[3]Point, roots *[2]float32) int {
	vec := sub(line[1], line[0])
	var r [3]float32
	for n := range r {
		r[n] = cross(vec, sub(quad[n], line[0]))
	}
	a, b, c := r[2], r[1], r[0]
	a += c - 2*b
	b -= c
	return findUnitQuadRoots(a, 2*b, c, roots)
}

func min3(a, b, c float32) float32 {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

func max3(a, b, c float32) float32 {
	m := a
	if m < b {
		m = b
	}
	if m < c {
		m = c
	}
	return m
}

func (s *Stroker) ptInQuadBounds(quad *[3]Point, pt Point) bool {
	if pt.X+s.invResScale < min3(quad[0].X, quad[1].X, quad[2].X) {
		return false
	}
	if pt.X-s.invResScale > max3(quad[0].X, quad[1].X, quad[2].X) {
		return false
	}
	if pt.Y+s.invResScale < min3(quad[0].Y, quad[1].Y, quad[2].Y) {
		return false
	}
	return !(pt.Y-s.invResScale > max3(quad[0].Y, quad[1].Y, quad[2].Y))
}

func pointsWithinDist(near, far Point, limit float32) bool {
	return distanceToSqd(near, far) <= mul(limit, limit)
}

func sharpAngle(quad *[3]Point) bool {
	smaller := sub(quad[1], quad[0])
	larger := sub(quad[1], quad[2])
	smallerLen := lengthSqd(smaller)
	largerLen := lengthSqd(larger)
	if smallerLen > largerLen {
		smaller, larger = larger, smaller
		largerLen = smallerLen
	}
	smaller = setLength(smaller.X, smaller.Y, largerLen)
	if isZero(smaller) {
		return false
	}
	return dot(smaller, larger) > 0
}

func (s *Stroker) strokeCloseEnough(stroke *[3]Point, ray *[2]Point, q *quadConstruct) resultType {
	strokeMid := evalQuadAt(stroke[:], 0.5)
	if pointsWithinDist(ray[0], strokeMid, s.invResScale) {
		if sharpAngle(&q.quad) {
			return splitResult
		}
		return quadResult
	}
	if !s.ptInQuadBounds(stroke, ray[0]) {
		return splitResult
	}
	var roots [2]float32
	if intersectQuadRay(ray, stroke, &roots) != 1 {
		return splitResult
	}
	quadPt := evalQuadAt(stroke[:], roots[0])
	err := mul(s.invResScale, 1-mul(abs(roots[0]-0.5), 2))
	if pointsWithinDist(ray[0], quadPt, err) {
		if sharpAngle(&q.quad) {
			return splitResult
		}
		return quadResult
	}
	return splitResult
}

func (s *Stroker) compareQuadCubic(cubic *[4]Point, q *quadConstruct) resultType {
	s.cubicQuadEnds(cubic, q)
	if r := s.intersectRay(q, true); r != quadResult {
		return r
	}
	r := s.cubicPerpRay(cubic, q.midT)
	ray := [2]Point{r.onPt, r.tPt}
	return s.strokeCloseEnough(&q.quad, &ray, q)
}

func (s *Stroker) compareQuadConic(conic *[3]Point, w float32, q *quadConstruct) resultType {
	s.conicQuadEnds(conic, w, q)
	if r := s.intersectRay(q, true); r != quadResult {
		return r
	}
	r := s.conicPerpRay(conic, w, q.midT)
	ray := [2]Point{r.onPt, r.tPt}
	return s.strokeCloseEnough(&q.quad, &ray, q)
}

func (s *Stroker) compareQuadQuad(quad *[3]Point, q *quadConstruct) resultType {
	if !q.startSet {
		r := s.quadPerpRay(quad, q.startT)
		q.quad[0], q.tangentStart = r.onPt, r.tangent
		q.startSet = true
	}
	if !q.endSet {
		r := s.quadPerpRay(quad, q.endT)
		q.quad[2], q.tangentEnd = r.onPt, r.tangent
		q.endSet = true
	}
	if r := s.intersectRay(q, true); r != quadResult {
		return r
	}
	r := s.quadPerpRay(quad, q.midT)
	ray := [2]Point{r.onPt, r.tPt}
	return s.strokeCloseEnough(&q.quad, &ray, q)
}

func (s *Stroker) addDegenerateLine(q *quadConstruct) {
	s.outerSink().lineTo(q.quad[2])
}

func (s *Stroker) cubicMidOnLine(cubic *[4]Point, q *quadConstruct) bool {
	strokeMid := s.cubicPerpRay(cubic, q.midT).onPt
	return ptToLine(strokeMid, q.quad[0], q.quad[2]) < s.invResScaleSquared
}

func (s *Stroker) cubicStroke(cubic *[4]Point, q *quadConstruct) bool {
	if !s.foundTangents {
		r := s.tangentsMeet(cubic, q)
		if r != quadResult {
			if (r == degenerateResult || pointsWithinDist(q.quad[0], q.quad[2], s.invResScale)) &&
				s.cubicMidOnLine(cubic, q) {
				s.addDegenerateLine(q)
				return true
			}
		} else {
			s.foundTangents = true
		}
	}
	if s.foundTangents {
		r := s.compareQuadCubic(cubic, q)
		if r == quadResult {
			s.outerSink().quadTo(q.quad[1], q.quad[2])
			return true
		}
		if r == degenerateResult && !q.oppositeTangents {
			s.addDegenerateLine(q)
			return true
		}
	}
	if !isFinite32(q.quad[2].X) || !isFinite32(q.quad[2].Y) {
		return false
	}
	limit := tangentRecursiveLimit
	if s.foundTangents {
		limit = cubicRecursiveLimit
	}
	s.recursionDepth++
	if s.recursionDepth > limit {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	var half quadConstruct
	if !half.initWithStart(q) {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	if !s.cubicStroke(cubic, &half) {
		return false
	}
	if !half.initWithEnd(q) {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	if !s.cubicStroke(cubic, &half) {
		return false
	}
	s.recursionDepth--
	return true
}

func (s *Stroker) conicStroke(conic *[3]Point, w float32, q *quadConstruct) bool {
	r := s.compareQuadConic(conic, w, q)
	if r == quadResult {
		s.outerSink().quadTo(q.quad[1], q.quad[2])
		return true
	}
	if r == degenerateResult {
		s.addDegenerateLine(q)
		return true
	}
	if !isFinite32(q.quad[2].X) || !isFinite32(q.quad[2].Y) {
		return false
	}
	s.recursionDepth++
	if s.recursionDepth > conicRecursiveLimit {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	var half quadConstruct
	if !half.initWithStart(q) {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	if !s.conicStroke(conic, w, &half) {
		return false
	}
	if !half.initWithEnd(q) {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	if !s.conicStroke(conic, w, &half) {
		return false
	}
	s.recursionDepth--
	return true
}

func (s *Stroker) quadStroke(quad *[3]Point, q *quadConstruct) bool {
	r := s.compareQuadQuad(quad, q)
	if r == quadResult {
		s.outerSink().quadTo(q.quad[1], q.quad[2])
		return true
	}
	if r == degenerateResult {
		s.addDegenerateLine(q)
		return true
	}
	if !isFinite32(q.quad[2].X) || !isFinite32(q.quad[2].Y) {
		return false
	}
	s.recursionDepth++
	if s.recursionDepth > quadRecursiveLimit {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	var half quadConstruct
	if !half.initWithStart(q) {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	if !s.quadStroke(quad, &half) {
		return false
	}
	if !half.initWithEnd(q) {
		s.addDegenerateLine(q)
		s.recursionDepth--
		return true
	}
	if !s.quadStroke(quad, &half) {
		return false
	}
	s.recursionDepth--
	return true
}

func (s *Stroker) cubicTo(pt1, pt2, pt3 Point) {
	cubic := [4]Point{s.prevPt, pt1, pt2, pt3}
	var reduction [3]Point
	rt, tangentPt := checkCubicLinear(&cubic, &reduction)
	if rt == pointReduction || rt == lineReduction {
		s.lineTo(pt3, nil)
		return
	}
	if rt >= degenerateReduction {
		s.lineTo(reduction[0], nil)
		saveJoin := s.join
		s.join = RoundJoin
		if rt >= degenerate2Reduction {
			s.lineTo(reduction[1], nil)
		}
		if rt == degenerate3Reduction {
			s.lineTo(reduction[2], nil)
		}
		s.lineTo(pt3, nil)
		s.join = saveJoin
		return
	}
	normalAB, unitAB, ok := s.preJoinTo(tangentPt, false)
	if !ok {
		s.lineTo(pt3, nil)
		return
	}
	var tValues [2]float32
	count := findCubicInflections(cubic[:], &tValues)
	lastT := float32(0)
	for index := 0; index <= count; index++ {
		nextT := float32(1)
		if index < count {
			nextT = tValues[index]
		}
		var q quadConstruct
		s.initQuad(true, &q, lastT, nextT)
		s.cubicStroke(&cubic, &q)
		s.initQuad(false, &q, lastT, nextT)
		s.cubicStroke(&cubic, &q)
		lastT = nextT
	}
	if cusp := findCubicCusp(cubic[:]); cusp > 0 {
		s.cusper.addCircle(evalCubicAt(cubic[:], cusp), s.radius)
	}
	normalCD, unitCD := s.setCubicEndNormal(&cubic, normalAB, unitAB)
	s.postJoinTo(pt3, normalCD, unitCD)
}

func (s *Stroker) capper(pivot, normal, stop Point, extendLastPt bool) {
	sink := &s.outer
	switch s.cap {
	case ButtCap:
		sink.lineTo(stop)
	case RoundCap:
		parallel := rotateCW(normal)
		projectedCenter := add(pivot, parallel)
		sink.conicTo(add(projectedCenter, normal), projectedCenter, root2Over2)
		sink.conicTo(sub(projectedCenter, normal), stop, root2Over2)
	case SquareCap:
		parallel := rotateCW(normal)
		if extendLastPt {
			sink.setLastPoint(add(add(pivot, normal), parallel))
			sink.lineTo(add(sub(pivot, normal), parallel))
		} else {
			sink.lineTo(add(add(pivot, normal), parallel))
			sink.lineTo(add(sub(pivot, normal), parallel))
			sink.lineTo(stop)
		}
	}
}

const (
	nearly180Angle = iota
	sharpAngleType
	shallowAngle
	nearlyLineAngle
)

func dot2AngleType(d float32) int {
	if d >= 0 {
		if nearlyZero(1 - d) {
			return nearlyLineAngle
		}
		return shallowAngle
	}
	if nearlyZero(1 + d) {
		return nearly180Angle
	}
	return sharpAngleType
}

func handleInnerJoin(inner *builder, pivot, after Point) {
	inner.lineTo(pivot)
	inner.lineTo(sub(pivot, after))
}

// joiner matches SkStrokerPriv's joiner for s.join between the segment ending
// at pivot with unit normal before and the one starting there with unit
// normal after.
func (s *Stroker) joiner(before, pivot, after Point, prevIsLine, currIsLine bool) {
	outer, inner := &s.outer, &s.inner
	radius := s.radius
	switch s.join {
	case BevelJoin:
		a := scale(after, radius)
		if !isClockwise(before, after) {
			outer, inner = inner, outer
			a = neg(a)
		}
		outer.lineTo(add(pivot, a))
		handleInnerJoin(inner, pivot, a)
	case RoundJoin:
		dotProd := dot(before, after)
		if dot2AngleType(dotProd) == nearlyLineAngle {
			return
		}
		ccw := false
		if !isClockwise(before, after) {
			outer, inner = inner, outer
			before, after = neg(before), neg(after)
			ccw = true
		}
		var conics [5]conic
		n := buildUnitArc(before, after, ccw, radius, pivot, &conics)
		if n > 0 {
			for _, c := range conics[:n] {
				outer.conicTo(c.pts[1], c.pts[2], c.w)
			}
			handleInnerJoin(inner, pivot, scale(after, radius))
		}
	case MiterJoin:
		s.miterJoiner(outer, inner, before, pivot, after, radius, prevIsLine, currIsLine)
	}
}

func (s *Stroker) miterJoiner(outer, inner *builder, before, pivot, after Point, radius float32, prevIsLine, currIsLine bool) {
	dotProd := dot(before, after)
	angleType := dot2AngleType(dotProd)
	if angleType == nearlyLineAngle {
		return
	}
	var mid Point
	miter := false
	if angleType == nearly180Angle {
		currIsLine = false
	} else {
		ccw := !isClockwise(before, after)
		if ccw {
			outer, inner = inner, outer
			before, after = neg(before), neg(after)
		}
		if dotProd == 0 && s.invMiterLimit <= oneOverSqrt2 {
			mid = scale(add(before, after), radius)
			miter = true
		} else {
			sinHalfAngle := float32(math.Sqrt(float64((1 + dotProd) / 2)))
			if sinHalfAngle < s.invMiterLimit {
				currIsLine = false
			} else {
				if angleType == sharpAngleType {
					mid = Point{after.Y - before.Y, before.X - after.X}
					if ccw {
						mid = neg(mid)
					}
				} else {
					mid = add(before, after)
				}
				mid = setLength(mid.X, mid.Y, radius/sinHalfAngle)
				miter = true
			}
		}
	}
	if miter {
		if prevIsLine {
			outer.setLastPoint(add(pivot, mid))
		} else {
			outer.lineTo(add(pivot, mid))
		}
	}
	a := scale(after, radius)
	if !currIsLine {
		outer.lineTo(add(pivot, a))
	}
	handleInnerJoin(inner, pivot, a)
}

// strokeRect matches SkStroke::strokeRect for a sorted rectangle, into s.outer.
func (s *Stroker) strokeRect(rect rectF, width, miterLimit float32, j Join, ccw, fill bool) {
	radius := width / 2
	rw, rh := rect.r-rect.l, rect.b-rect.t
	if (rw < 0) != (rh < 0) {
		ccw = !ccw
	}
	rect = sortedRect(Point{rect.l, rect.t}, Point{rect.r, rect.b})
	rw, rh = rect.r-rect.l, rect.b-rect.t
	r := rectF{rect.l - radius, rect.t - radius, rect.r + radius, rect.b + radius}
	if j == MiterJoin && miterLimit < scalarSqrt2 {
		j = BevelJoin
	}
	switch j {
	case MiterJoin:
		s.outer.addRect(r, ccw, 0)
	case BevelJoin:
		var pts [8]Point
		ring := [8]Point{
			{rect.l, r.t}, {rect.r, r.t}, {r.r, rect.t}, {r.r, rect.b},
			{rect.r, r.b}, {rect.l, r.b}, {r.l, rect.b}, {r.l, rect.t},
		}
		for i := range pts {
			if ccw {
				pts[7-i] = ring[i]
			} else {
				pts[i] = ring[i]
			}
		}
		s.outer.addPolygon(pts[:], true)
	case RoundJoin:
		s.outer.addRoundRect(r, radius, ccw)
	}
	if width < minf(rw, rh) && !fill {
		s.outer.addRect(rectF{rect.l + radius, rect.t + radius, rect.r - radius, rect.b - radius}, !ccw, 0)
	}
}
