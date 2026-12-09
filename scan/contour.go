package scan

import "math"

const (
	maxTValue         = 0x3FFFFFFF
	cheapDistLimit    = 0.5
	maxRecursionDepth = 8
)

const (
	lineSeg uint8 = iota
	quadSeg
	cubicSeg
	conicSeg
)

// segment matches SkContourMeasure::Segment: the distance along the contour to
// the end of a piece of one of its curves, the index of the curve's first
// point and the curve's t at that end.
type segment struct {
	distance float32
	ptIndex  int32
	tValue   int32
	typ      uint8
}

func tValue2Scalar(t int32) float32 {
	const maxTReciprocal = float32(1) / float32(maxTValue)
	return mul(float32(t), maxTReciprocal)
}

func (s *segment) scalarT() float32 { return tValue2Scalar(s.tValue) }

// ContourMeasure walks the contours of a path and measures them as Skia's
// SkContourMeasureIter and SkContourMeasure do. It keeps its buffers
// between paths, so a reused ContourMeasure does not allocate once they
// have grown.
type ContourMeasure struct {
	norm        normalizer
	verbs       []Verb
	src         []Point
	ws          []float32
	vi, pi, wi  int
	tolerance   float32
	forceClosed bool

	segs   []segment
	pts    []Point
	length float32
	closed bool
	valid  bool
}

// Reset starts measuring p, as SkContourMeasureIter::reset does: a path
// with a point that is not finite has no contours. Next must be called to
// reach the first contour.
func (m *ContourMeasure) Reset(p *Path, forceClosed bool, resScale float32) {
	m.verbs, m.src, m.ws = m.norm.normalize(p)
	m.vi, m.pi, m.wi = 0, 0, 0
	m.valid = false
	if !allFinite(m.src) {
		m.verbs = m.verbs[:0]
	}
	m.tolerance = cheapDistLimit * (1 / resScale)
	m.forceClosed = forceClosed
}

// Next moves to the next contour with a length, as
// SkContourMeasureIter::next does, and reports whether there was one.
func (m *ContourMeasure) Next() bool {
	for m.vi < len(m.verbs) {
		if m.buildSegments() {
			m.valid = true
			return true
		}
	}
	m.valid = false
	return false
}

// Length is the length of the current contour, or 0 when there is none.
func (m *ContourMeasure) Length() float32 {
	if !m.valid {
		return 0
	}
	return m.length
}

// IsClosed reports whether the current contour is closed.
func (m *ContourMeasure) IsClosed() bool { return m.valid && m.closed }

func tspanBigEnough(tspan int32) bool { return tspan>>10 != 0 }

func quadTooCurvy(pts *[3]Point, tolerance float32) bool {
	dx := pts[1].X/2 - ((pts[0].X+pts[2].X)/2)/2
	dy := pts[1].Y/2 - ((pts[0].Y+pts[2].Y)/2)/2
	return maxf(abs(dx), abs(dy)) > tolerance
}

func conicTooCurvy(firstPt, midTPt, lastPt Point, tolerance float32) bool {
	midEnds := add(firstPt, lastPt)
	midEnds = Point{mul(midEnds.X, 0.5), mul(midEnds.Y, 0.5)}
	dxy := sub(midTPt, midEnds)
	return maxf(abs(dxy.X), abs(dxy.Y)) > tolerance
}

func cheapDistExceedsLimit(pt Point, x, y, tolerance float32) bool {
	return maxf(abs(x-pt.X), abs(y-pt.Y)) > tolerance
}

func cubicTooCurvy(pts *[4]Point, tolerance float32) bool {
	const third, twoThirds = float32(1) / 3, float32(2) / 3
	return cheapDistExceedsLimit(pts[1], interp(pts[0].X, pts[3].X, third), interp(pts[0].Y, pts[3].Y, third), tolerance) ||
		cheapDistExceedsLimit(pts[2], interp(pts[0].X, pts[3].X, twoThirds), interp(pts[0].Y, pts[3].Y, twoThirds), tolerance)
}

// pointDistance matches SkPoint::Distance.
func pointDistance(a, b Point) float32 {
	dx, dy := a.X-b.X, a.Y-b.Y
	mag2 := mul(dx, dx) + mul(dy, dy)
	if isFinite32(mag2) {
		return float32(math.Sqrt(float64(mag2)))
	}
	xx, yy := float64(dx), float64(dy)
	return float32(math.Sqrt(float64(xx*xx) + float64(yy*yy)))
}

func (m *ContourMeasure) appendSeg(distance, prevD float32, ptIndex, tValue int32, typ uint8) {
	if distance > prevD {
		m.segs = append(m.segs, segment{distance, ptIndex, tValue, typ})
	}
}

func (m *ContourMeasure) quadSegs(pts [3]Point, distance float32, mint, maxt, ptIndex int32, depth int) float32 {
	if depth < maxRecursionDepth && tspanBigEnough(maxt-mint) && quadTooCurvy(&pts, m.tolerance) {
		var tmp [5]Point
		halft := (mint + maxt) >> 1
		chopQuadAt(pts[:], tmp[:], 0.5)
		depth++
		distance = m.quadSegs([3]Point{tmp[0], tmp[1], tmp[2]}, distance, mint, halft, ptIndex, depth)
		distance = m.quadSegs([3]Point{tmp[2], tmp[3], tmp[4]}, distance, halft, maxt, ptIndex, depth)
	} else {
		prevD := distance
		distance += pointDistance(pts[0], pts[2])
		m.appendSeg(distance, prevD, ptIndex, maxt, quadSeg)
	}
	return distance
}

func (m *ContourMeasure) conicSegs(c *conic, distance float32, mint int32, minPt Point, maxt int32, maxPt Point, ptIndex int32, depth int) float32 {
	halft := (mint + maxt) >> 1
	halfPt := conicEvalAt(c.pts[:], c.w, tValue2Scalar(halft))
	if !isFinite32(halfPt.X) || !isFinite32(halfPt.Y) {
		return distance
	}
	if depth < maxRecursionDepth && tspanBigEnough(maxt-mint) && conicTooCurvy(minPt, halfPt, maxPt, m.tolerance) {
		depth++
		distance = m.conicSegs(c, distance, mint, minPt, halft, halfPt, ptIndex, depth)
		distance = m.conicSegs(c, distance, halft, halfPt, maxt, maxPt, ptIndex, depth)
	} else {
		prevD := distance
		distance += pointDistance(minPt, maxPt)
		m.appendSeg(distance, prevD, ptIndex, maxt, conicSeg)
	}
	return distance
}

func (m *ContourMeasure) cubicSegs(pts [4]Point, distance float32, mint, maxt, ptIndex int32, depth int) float32 {
	if depth < maxRecursionDepth && tspanBigEnough(maxt-mint) && cubicTooCurvy(&pts, m.tolerance) {
		var tmp [7]Point
		halft := (mint + maxt) >> 1
		chopCubicAt(pts[:], tmp[:], 0.5)
		depth++
		distance = m.cubicSegs([4]Point{tmp[0], tmp[1], tmp[2], tmp[3]}, distance, mint, halft, ptIndex, depth)
		distance = m.cubicSegs([4]Point{tmp[3], tmp[4], tmp[5], tmp[6]}, distance, halft, maxt, ptIndex, depth)
	} else {
		prevD := distance
		distance += pointDistance(pts[0], pts[3])
		m.appendSeg(distance, prevD, ptIndex, maxt, cubicSeg)
	}
	return distance
}

func (m *ContourMeasure) lineSeg(p0, p1 Point, distance float32, ptIndex int32) float32 {
	prevD := distance
	distance += pointDistance(p0, p1)
	m.appendSeg(distance, prevD, ptIndex, maxTValue, lineSeg)
	return distance
}

// buildSegments matches SkContourMeasureIter::Impl::buildSegments: it measures
// the next contour and reports whether it has a finite, non-zero length.
func (m *ContourMeasure) buildSegments() bool {
	ptIndex := int32(-1)
	var distance float32
	haveSeenClose := m.forceClosed
	haveSeenMoveTo := false
	m.segs = m.segs[:0]
	m.pts = m.pts[:0]
	src := m.src
loop:
	for ; m.vi < len(m.verbs); m.vi++ {
		v := m.verbs[m.vi]
		if haveSeenMoveTo && v == Move {
			break
		}
		switch v {
		case Move:
			ptIndex++
			m.pts = append(m.pts, src[m.pi])
			m.pi++
			haveSeenMoveTo = true
		case Line:
			prevD := distance
			distance = m.lineSeg(src[m.pi-1], src[m.pi], distance, ptIndex)
			if distance > prevD {
				m.pts = append(m.pts, src[m.pi])
				ptIndex++
			}
			m.pi++
		case Quad:
			prevD := distance
			distance = m.quadSegs([3]Point{src[m.pi-1], src[m.pi], src[m.pi+1]}, distance, 0, maxTValue, ptIndex, 0)
			if distance > prevD {
				m.pts = append(m.pts, src[m.pi], src[m.pi+1])
				ptIndex += 2
			}
			m.pi += 2
		case Conic:
			c := conic{pts: [3]Point{src[m.pi-1], src[m.pi], src[m.pi+1]}, w: m.ws[m.wi]}
			prevD := distance
			distance = m.conicSegs(&c, distance, 0, c.pts[0], maxTValue, c.pts[2], ptIndex, 0)
			if distance > prevD {
				m.pts = append(m.pts, Point{c.w, 0}, src[m.pi], src[m.pi+1])
				ptIndex += 3
			}
			m.pi += 2
			m.wi++
		case Cubic:
			prevD := distance
			distance = m.cubicSegs([4]Point{src[m.pi-1], src[m.pi], src[m.pi+1], src[m.pi+2]}, distance, 0, maxTValue, ptIndex, 0)
			if distance > prevD {
				m.pts = append(m.pts, src[m.pi], src[m.pi+1], src[m.pi+2])
				ptIndex += 3
			}
			m.pi += 3
		case Close:
			haveSeenClose = true
		default:
			break loop
		}
	}
	if !isFinite32(distance) || len(m.segs) == 0 {
		return false
	}
	if haveSeenClose {
		prevD := distance
		firstPt := m.pts[0]
		distance = m.lineSeg(m.pts[ptIndex], firstPt, distance, ptIndex)
		if distance > prevD {
			m.pts = append(m.pts, firstPt)
		}
	}
	m.length = distance
	m.closed = haveSeenClose
	return true
}

// distanceToSegment matches SkContourMeasure::distanceToSegment: the segment
// holding distance and the curve's t there.
func (m *ContourMeasure) distanceToSegment(distance float32) (int, float32) {
	segs := m.segs
	index := tkSearch(segs, distance)
	index ^= index >> 31
	seg := &segs[index]
	var startT, startD float32
	if index > 0 {
		startD = segs[index-1].distance
		if segs[index-1].ptIndex == seg.ptIndex {
			startT = segs[index-1].scalarT()
		}
	}
	t := startT + mul(seg.scalarT()-startT, distance-startD)/(seg.distance-startD)
	return index, t
}

// tkSearch matches SkTKSearch over the segments' distances: the index of key,
// or the complement of where it would go.
func tkSearch(base []segment, key float32) int {
	if len(base) == 0 {
		return ^0
	}
	lo, hi := uint32(0), uint32(len(base)-1)
	for lo < hi {
		mid := (hi + lo) >> 1
		if base[mid].distance < key {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	h := int(int32(hi))
	if base[hi].distance < key {
		h = ^(h + 1)
	} else if key < base[hi].distance {
		h = ^h
	}
	return h
}

// computePosTan is compute_pos_tan: the point and unit tangent at t on a
// stored curve.
func computePosTan(pts []Point, typ uint8, t float32) (pos, tan Point) {
	switch typ {
	case lineSeg:
		pos = Point{interp(pts[0].X, pts[1].X, t), interp(pts[0].Y, pts[1].Y, t)}
		tan = setLength(pts[1].X-pts[0].X, pts[1].Y-pts[0].Y, 1)
	case quadSeg:
		pos = evalQuadAt(pts, t)
		tan = evalQuadTangentAt(pts, t)
		tan = setLength(tan.X, tan.Y, 1)
	case conicSeg:
		cp := [3]Point{pts[0], pts[2], pts[3]}
		pos = conicEvalAt(cp[:], pts[1].X, t)
		tan = conicEvalTangentAt(cp[:], pts[1].X, t)
		tan = setLength(tan.X, tan.Y, 1)
	case cubicSeg:
		pos = evalCubicAt(pts, t)
		tan = evalCubicTangentAt(pts, t)
		tan = setLength(tan.X, tan.Y, 1)
	}
	return pos, tan
}

// PosTan matches SkContourMeasure::getPosTan: the point and unit tangent at a
// distance along the current contour, pinned to its ends.
func (m *ContourMeasure) PosTan(distance float32) (pos, tan Point, ok bool) {
	if distance != distance || !m.valid {
		return Point{}, Point{}, false
	}
	if distance < 0 {
		distance = 0
	} else if distance > m.length {
		distance = m.length
	}
	i, t := m.distanceToSegment(distance)
	if t != t {
		return Point{}, Point{}, false
	}
	seg := &m.segs[i]
	pos, tan = computePosTan(m.pts[seg.ptIndex:], seg.typ, t)
	return pos, tan, true
}

// Segment matches SkContourMeasure::getSegment: it appends to dst the piece of
// the current contour between two distances, starting with a move when
// startWithMoveTo is set, and reports whether there was a piece.
func (m *ContourMeasure) Segment(startD, stopD float32, dst *Path, startWithMoveTo bool) bool {
	if !m.valid {
		return false
	}
	if startD < 0 {
		startD = 0
	}
	if stopD > m.length {
		stopD = m.length
	}
	if !(startD <= stopD) || len(m.segs) == 0 {
		return false
	}
	si, startT := m.distanceToSegment(startD)
	if !isFinite32(startT) {
		return false
	}
	stopI, stopT := m.distanceToSegment(stopD)
	if !isFinite32(stopT) {
		return false
	}
	seg, stopSeg := &m.segs[si], &m.segs[stopI]
	if startWithMoveTo {
		p, _ := computePosTan(m.pts[seg.ptIndex:], seg.typ, startT)
		moveTo(dst, p)
	}
	if seg.ptIndex == stopSeg.ptIndex {
		segTo(m.pts[seg.ptIndex:], seg.typ, startT, stopT, dst)
	} else {
		for {
			segTo(m.pts[seg.ptIndex:], seg.typ, startT, 1, dst)
			pi := seg.ptIndex
			for m.segs[si].ptIndex == pi {
				si++
			}
			seg = &m.segs[si]
			startT = 0
			if seg.ptIndex >= stopSeg.ptIndex {
				break
			}
		}
		segTo(m.pts[seg.ptIndex:], seg.typ, 0, stopT, dst)
	}
	return true
}

// moveTo matches SkPathBuilder::moveTo: a move right after a move replaces it.
func moveTo(dst *Path, p Point) {
	if n := len(dst.Verbs); n > 0 && dst.Verbs[n-1] == Move {
		dst.Points[len(dst.Points)-1] = p
		return
	}
	dst.MoveTo(p.X, p.Y)
}

// segTo matches SkContourMeasure_segTo: it appends the part of a stored curve
// between two ts. Equal ts append a zero-length line, so that the stroker
// draws caps for a zero-length dash.
func segTo(pts []Point, typ uint8, startT, stopT float32, dst *Path) {
	if startT == stopT {
		if n := len(dst.Points); n > 0 {
			last := dst.Points[n-1]
			dst.LineTo(last.X, last.Y)
		}
		return
	}
	var tmp0, tmp1 [7]Point
	switch typ {
	case lineSeg:
		if stopT == 1 {
			dst.LineTo(pts[1].X, pts[1].Y)
		} else {
			dst.LineTo(interp(pts[0].X, pts[1].X, stopT), interp(pts[0].Y, pts[1].Y, stopT))
		}
	case quadSeg:
		if startT == 0 {
			if stopT == 1 {
				dst.QuadTo(pts[1].X, pts[1].Y, pts[2].X, pts[2].Y)
			} else {
				chopQuadAt(pts, tmp0[:], stopT)
				dst.QuadTo(tmp0[1].X, tmp0[1].Y, tmp0[2].X, tmp0[2].Y)
			}
		} else {
			chopQuadAt(pts, tmp0[:], startT)
			if stopT == 1 {
				dst.QuadTo(tmp0[3].X, tmp0[3].Y, tmp0[4].X, tmp0[4].Y)
			} else {
				chopQuadAt(tmp0[2:], tmp1[:], (stopT-startT)/(1-startT))
				dst.QuadTo(tmp1[1].X, tmp1[1].Y, tmp1[2].X, tmp1[2].Y)
			}
		}
	case conicSeg:
		c := conic{pts: [3]Point{pts[0], pts[2], pts[3]}, w: pts[1].X}
		if startT == 0 {
			if stopT == 1 {
				dst.ConicTo(c.pts[1].X, c.pts[1].Y, c.pts[2].X, c.pts[2].Y, c.w)
			} else {
				var tmp [2]conic
				if conicChopAt(&c, stopT, &tmp) {
					dst.ConicTo(tmp[0].pts[1].X, tmp[0].pts[1].Y, tmp[0].pts[2].X, tmp[0].pts[2].Y, tmp[0].w)
				}
			}
		} else if stopT == 1 {
			var tmp [2]conic
			if conicChopAt(&c, startT, &tmp) {
				dst.ConicTo(tmp[1].pts[1].X, tmp[1].pts[1].Y, tmp[1].pts[2].X, tmp[1].pts[2].Y, tmp[1].w)
			}
		} else {
			tmp := conicChopAt2(&c, startT, stopT)
			dst.ConicTo(tmp.pts[1].X, tmp.pts[1].Y, tmp.pts[2].X, tmp.pts[2].Y, tmp.w)
		}
	case cubicSeg:
		if startT == 0 {
			if stopT == 1 {
				dst.CubicTo(pts[1].X, pts[1].Y, pts[2].X, pts[2].Y, pts[3].X, pts[3].Y)
			} else {
				chopCubicAt(pts, tmp0[:], stopT)
				dst.CubicTo(tmp0[1].X, tmp0[1].Y, tmp0[2].X, tmp0[2].Y, tmp0[3].X, tmp0[3].Y)
			}
		} else {
			chopCubicAt(pts, tmp0[:], startT)
			if stopT == 1 {
				dst.CubicTo(tmp0[4].X, tmp0[4].Y, tmp0[5].X, tmp0[5].Y, tmp0[6].X, tmp0[6].Y)
			} else {
				chopCubicAt(tmp0[3:], tmp1[:], (stopT-startT)/(1-startT))
				dst.CubicTo(tmp1[1].X, tmp1[1].Y, tmp1[2].X, tmp1[2].Y, tmp1[3].X, tmp1[3].Y)
			}
		}
	}
}

// conicChopAt matches SkConic::chopAt(t, dst[2]): the conic cut at t through
// homogeneous coordinates; false when a result is not finite.
func conicChopAt(c *conic, t float32, dst *[2]conic) bool {
	w := c.w
	x := [3]float32{c.pts[0].X, mul(c.pts[1].X, w), c.pts[2].X}
	y := [3]float32{c.pts[0].Y, mul(c.pts[1].Y, w), c.pts[2].Y}
	z := [3]float32{1, w, 1}
	interp3 := func(s [3]float32) [3]float32 {
		ab := interp(s[0], s[1], t)
		bc := interp(s[1], s[2], t)
		return [3]float32{ab, interp(ab, bc, t), bc}
	}
	x, y, z = interp3(x), interp3(y), interp3(z)
	down := func(i int) Point { return Point{x[i] / z[i], y[i] / z[i]} }
	dst[0].pts[0] = c.pts[0]
	dst[0].pts[1] = down(0)
	dst[0].pts[2] = down(1)
	dst[1].pts[0] = dst[0].pts[2]
	dst[1].pts[1] = down(2)
	dst[1].pts[2] = c.pts[2]
	root := float32(math.Sqrt(float64(z[1])))
	dst[0].w = z[0] / root
	dst[1].w = z[2] / root
	for i := range dst {
		if !allFinite(dst[i].pts[:]) || !isFinite32(dst[i].w) {
			return false
		}
	}
	return true
}

// conicChopAt2 matches SkConic::chopAt(t1, t2, dst): the part of the conic
// between two ts.
func conicChopAt2(c *conic, t1, t2 float32) conic {
	if t1 == 0 || t2 == 1 {
		if t1 == 0 && t2 == 1 {
			return *c
		}
		var pair [2]conic
		t, i := t2, 0
		if t1 != 0 {
			t, i = t1, 1
		}
		if conicChopAt(c, t, &pair) {
			return pair[i]
		}
	}
	p0, p1, p2 := c.pts[0], c.pts[1], c.pts[2]
	p1w := Point{mul(p1.X, c.w), mul(p1.Y, c.w)}
	na := Point{p2.X - (p1w.X + p1w.X) + p0.X, p2.Y - (p1w.Y + p1w.Y) + p0.Y}
	nb := Point{(p1w.X - p0.X) + (p1w.X - p0.X), (p1w.Y - p0.Y) + (p1w.Y - p0.Y)}
	db := (c.w - 1) + (c.w - 1)
	da := 0 - db
	numer := func(t float32) Point {
		return Point{mul(mul(na.X, t)+nb.X, t) + p0.X, mul(mul(na.Y, t)+nb.Y, t) + p0.Y}
	}
	denom := func(t float32) float32 { return mul(mul(da, t)+db, t) + 1 }
	aXY, aZ := numer(t1), denom(t1)
	mid := (t1 + t2) / 2
	dXY, dZ := numer(mid), denom(mid)
	cXY, cZ := numer(t2), denom(t2)
	bXY := Point{(dXY.X + dXY.X) - mul(aXY.X+cXY.X, 0.5), (dXY.Y + dXY.Y) - mul(aXY.Y+cXY.Y, 0.5)}
	bZ := (dZ + dZ) - mul(aZ+cZ, 0.5)
	return conic{
		pts: [3]Point{
			{aXY.X / aZ, aXY.Y / aZ},
			{bXY.X / bZ, bXY.Y / bZ},
			{cXY.X / cZ, cXY.Y / cZ},
		},
		w: bZ / float32(math.Sqrt(float64(mul(aZ, cZ)))),
	}
}
