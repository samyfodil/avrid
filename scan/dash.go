package scan

import "math"

const maxDashCount = 1000000

// Rect is a rectangle in the path's coordinates.
type Rect struct{ Left, Top, Right, Bottom float32 }

// Dasher cuts paths into dashes as Skia's SkDashPathEffect does. It keeps
// its buffers between calls, so a reused Dasher does not allocate once
// they have grown.
type Dasher struct {
	norm normalizer
	meas ContourMeasure
	cull Path
}

func isEven(x int) bool { return x&1 == 0 }

// validDashPath matches SkDashPath::ValidDashPath.
func validDashPath(phase float32, intervals []float32) bool {
	if len(intervals) < 2 || len(intervals)&1 != 0 {
		return false
	}
	var length float32
	for _, iv := range intervals {
		if iv < 0 {
			return false
		}
		length += iv
	}
	return length > 0 && isFinite32(phase) && isFinite32(length)
}

func scalarMod(x, y float32) float32 {
	return float32(math.Mod(float64(x), float64(y)))
}

func findFirstInterval(intervals []float32, phase float32) (float32, int) {
	for i, gap := range intervals {
		if phase > gap || (phase == gap && gap != 0) {
			phase -= gap
		} else {
			return gap - phase, i
		}
	}
	return intervals[0], 0
}

// calcDashParameters matches SkDashPath::CalcDashParameters with an adjusted
// phase: the phase brought into [0, interval length), the length left in
// the dash it falls in, that dash's index and the interval length.
func calcDashParameters(phase float32, intervals []float32) (initialDashLength float32, initialDashIndex int, intervalLength, adjustedPhase float32) {
	var length float32
	for _, iv := range intervals {
		length += iv
	}
	if phase < 0 {
		phase = -phase
		if phase > length {
			phase = scalarMod(phase, length)
		}
		phase = length - phase
		if phase == length {
			phase = 0
		}
	} else if phase >= length {
		phase = scalarMod(phase, length)
	}
	initialDashLength, initialDashIndex = findFirstInterval(intervals, phase)
	return initialDashLength, initialDashIndex, length, phase
}

func adjustZeroLengthLine(pts *[2]Point) {
	pts[1].X += mul(maxf(1.001, pts[1].X), scalarNearlyZero)
}

func clipDashLine(pts *[2]Point, bounds Rect, intervalLength, priorPhase float32) bool {
	dxy := sub(pts[1], pts[0])
	if dxy.X != 0 && dxy.Y != 0 {
		return false
	}
	vertical := dxy.Y != 0
	minXY, maxXY := pts[0].X, pts[1].X
	leftTop, rightBottom := bounds.Left, bounds.Right
	if vertical {
		minXY, maxXY = pts[0].Y, pts[1].Y
		leftTop, rightBottom = bounds.Top, bounds.Bottom
	}
	swapped := maxXY < minXY
	if swapped {
		minXY, maxXY = maxXY, minXY
	}
	if maxXY < leftTop || minXY > rightBottom {
		return false
	}
	if minXY < leftTop {
		minXY = leftTop - scalarMod(leftTop-minXY, intervalLength)
		if !swapped {
			minXY -= priorPhase
		}
	}
	if maxXY > rightBottom {
		maxXY = rightBottom + scalarMod(maxXY-rightBottom, intervalLength)
		if swapped {
			maxXY += priorPhase
		}
	}
	if swapped {
		minXY, maxXY = maxXY, minXY
	}
	if vertical {
		pts[0].Y, pts[1].Y = minXY, maxXY
	} else {
		pts[0].X, pts[1].X = minXY, maxXY
	}
	if minXY == maxXY {
		adjustZeroLengthLine(pts)
	}
	return true
}

func isLine(verbs []Verb, pts []Point) (line [2]Point, ok bool) {
	if len(verbs) == 2 && verbs[1] == Line {
		return [2]Point{pts[0], pts[1]}, true
	}
	return line, false
}

// cullPath is cull_path: for a zero-length line, or a line or rectangle
// with a cull rect, it builds the smaller path to dash in d.cull.
func (d *Dasher) cullPath(verbs []Verb, pts []Point, width, miterLimit float32, j Join, cull *Rect, intervalLength float32) bool {
	b := &d.cull
	b.Reset()
	if cull == nil {
		if l, ok := isLine(verbs, pts); ok && l[0] == l[1] {
			adjustZeroLengthLine(&l)
			b.MoveTo(l[0].X, l[0].Y)
			b.LineTo(l[1].X, l[1].Y)
			return true
		}
		return false
	}
	radius := width / 2
	if radius == 0 {
		radius = 1
	}
	if j == MiterJoin {
		radius = mul(radius, miterLimit)
	}
	bounds := Rect{cull.Left - radius, cull.Top - radius, cull.Right + radius, cull.Bottom + radius}
	if l, ok := isLine(verbs, pts); ok {
		if clipDashLine(&l, bounds, intervalLength, 0) {
			b.MoveTo(l[0].X, l[0].Y)
			b.LineTo(l[1].X, l[1].Y)
			return true
		}
		return false
	}
	if _, ok := isRectContour(verbs, pts); !ok {
		return false
	}
	it := pathIter{verbs: verbs, src: pts}
	it.next()
	var accum float64
	for {
		v, ok := it.next()
		if !ok || v != Line {
			break
		}
		vec := sub(it.pts[1], it.pts[0])
		l := [2]Point{it.pts[0], it.pts[1]}
		if clipDashLine(&l, bounds, intervalLength, float32(math.Mod(accum, float64(intervalLength)))) {
			if n := len(b.Points); n == 0 || b.Points[n-1] != l[0] {
				moveTo(b, l[0])
			}
			b.LineTo(l[1].X, l[1].Y)
		}
		accum += float64(abs(vec.X + vec.Y))
	}
	return len(b.Verbs) > 0
}

// specialLine is SpecialLineRec: a single line with butt caps, whose
// dashes are added as filled quads instead of being stroked.
type specialLine struct {
	pts             [2]Point
	tangent, normal Point
	pathLength      float32
}

func (s *specialLine) init(verbs []Verb, pts []Point, width float32, c Cap, intervalCount int, intervalLength float32) bool {
	l, ok := isLine(verbs, pts)
	if width == 0 || !ok || c != ButtCap {
		return false
	}
	s.pts = l
	pathLength := pointDistance(l[0], l[1])
	s.tangent = sub(l[1], l[0])
	if isZero(s.tangent) {
		return false
	}
	s.pathLength = pathLength
	s.tangent = scale(s.tangent, 1/pathLength)
	if !isFinite32(s.tangent.X) || !isFinite32(s.tangent.Y) {
		return false
	}
	s.normal = scale(rotateCCW(s.tangent), width/2)
	ptCount := mul(pathLength, float32(intervalCount)) / intervalLength
	ptCount = minf(ptCount, maxDashCount)
	return ptCount == ptCount
}

func (s *specialLine) addSegment(d0, d1 float32, dst *Path) {
	if d1 > s.pathLength {
		d1 = s.pathLength
	}
	x0 := s.pts[0].X + mul(s.tangent.X, d0)
	x1 := s.pts[0].X + mul(s.tangent.X, d1)
	y0 := s.pts[0].Y + mul(s.tangent.Y, d0)
	y1 := s.pts[0].Y + mul(s.tangent.Y, d1)
	moveTo(dst, Point{x0 + s.normal.X, y0 + s.normal.Y})
	dst.LineTo(x1+s.normal.X, y1+s.normal.Y)
	dst.LineTo(x1-s.normal.X, y1-s.normal.Y)
	dst.LineTo(x0-s.normal.X, y0-s.normal.Y)
}

// Dash resets dst and fills it with the dashes of src, as Skia's
// SkDashPathEffect does for a stroke of the given width (0 for a
// hairline), miter limit, cap and join. intervals alternate on and off
// lengths, starting phase into them. cull is the clip in the path's
// coordinates that Skia's SkDraw passes, outset by one device pixel, or
// nil. It returns dashed false when Skia applies no dashes, and src is to
// be stroked as is; fill true when dst is already the stroke outline, a
// single butt-capped line, and is to be filled.
func (d *Dasher) Dash(dst, src *Path, intervals []float32, phase, width, miterLimit float32, c Cap, j Join, cull *Rect, resScale float32) (dashed, fill bool) {
	dst.Reset()
	if !validDashPath(phase, intervals) {
		return false, false
	}
	initialDashLength, initialDashIndex, intervalLength, startPhase := calcDashParameters(phase, intervals)
	verbs, pts, _ := d.norm.normalize(src)
	if len(pts) == 0 {
		return true, false
	}
	count := len(intervals)
	path := src
	if d.cullPath(verbs, pts, width, miterLimit, j, cull, intervalLength) {
		if _, ok := isRectContour(verbs, pts); ok && verbs[len(verbs)-1] == Close && isEven(initialDashIndex) {
			d.meas.Reset(src, false, resScale)
			d.meas.Next()
			pathLength := d.meas.Length()
			endPhase := scalarMod(pathLength+startPhase, intervalLength)
			index := 0
			for endPhase > intervals[index] {
				endPhase -= intervals[index]
				index++
				if index == count {
					endPhase = 0
					break
				}
			}
			if isEven(index) == (endPhase > 0) {
				midPoint := pts[0]
				last := len(pts) - 1
				for midPoint == pts[last] {
					last--
				}
				next := 1
				for midPoint == pts[next] {
					next++
				}
				const tinyOffset = scalarNearlyZero
				v := scale(sub(midPoint, pts[last]), tinyOffset)
				moveTo(&d.cull, sub(midPoint, v))
				d.cull.LineTo(midPoint.X, midPoint.Y)
				v = scale(sub(midPoint, pts[next]), tinyOffset)
				d.cull.LineTo(midPoint.X-v.X, midPoint.Y-v.Y)
			}
		}
		path = &d.cull
		verbs, pts = d.cull.Verbs, d.cull.Points
	}
	var line specialLine
	special := line.init(verbs, pts, width, c, count>>1, intervalLength)

	meas := &d.meas
	meas.Reset(path, false, resScale)
	meas.Next()
	var dashCount float32
	for {
		skipFirstSegment := meas.IsClosed()
		addedSegment := false
		length := meas.Length()
		index := initialDashIndex
		dashCount += mul(length, float32(count>>1)) / intervalLength
		if dashCount > maxDashCount {
			dst.Reset()
			return false, false
		}
		distance := float64(0)
		dlen := float64(initialDashLength)
		for distance < float64(length) {
			addedSegment = false
			if isEven(index) && !skipFirstSegment {
				addedSegment = true
				if special {
					line.addSegment(float32(distance), float32(distance+dlen), dst)
				} else {
					meas.Segment(float32(distance), float32(distance+dlen), dst, true)
				}
			}
			distance += dlen
			skipFirstSegment = false
			index++
			if index == count {
				index = 0
			}
			dlen = float64(intervals[index])
		}
		if meas.IsClosed() && isEven(initialDashIndex) && initialDashLength >= 0 {
			meas.Segment(0, initialDashLength, dst, !addedSegment)
		}
		if !meas.Next() {
			break
		}
	}
	return true, special
}
