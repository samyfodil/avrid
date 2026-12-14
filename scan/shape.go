package scan

import "math"

// Path properties Skia's scan converter looks at: convexity
// (SkPathPriv::ComputeConvexity) and rectangles (SkPathPriv::IsRectContour).

func cross(a, b Point) float32 { return mul(a.X, b.Y) - mul(a.Y, b.X) }
func dot(a, b Point) float32   { return mul(a.X, b.X) + mul(a.Y, b.Y) }
func sub(a, b Point) Point     { return Point{a.X - b.X, a.Y - b.Y} }

const (
	dirUnknown = iota
	dirLeft
	dirRight
	dirStraight
	dirBackwards
	dirInvalid
)

type convexicator struct {
	firstPt, firstVec, lastPt, lastVec Point
	expectedDir                        int
	firstDirKnown                      bool
	reversals                          int
}

func (c *convexicator) setMovePt(p Point) {
	c.firstPt, c.lastPt = p, p
	c.expectedDir = dirInvalid
}

func (c *convexicator) addPt(p Point) bool {
	if c.lastPt == p {
		return true
	}
	if c.firstPt == c.lastPt && c.expectedDir == dirInvalid && c.lastVec.X == 0 && c.lastVec.Y == 0 {
		c.lastVec = sub(p, c.lastPt)
		c.firstVec = c.lastVec
	} else if !c.addVec(sub(p, c.lastPt)) {
		return false
	}
	c.lastPt = p
	return true
}

func (c *convexicator) close() bool {
	return c.addPt(c.firstPt) && c.addVec(c.firstVec)
}

func (c *convexicator) addVec(v Point) bool {
	dir := dirUnknown
	cr := cross(c.lastVec, v)
	if isFinite32(cr) {
		if cr == 0 {
			if dot(c.lastVec, v) < 0 {
				dir = dirBackwards
			} else {
				dir = dirStraight
			}
		} else if cr > 0 {
			dir = dirRight
		} else {
			dir = dirLeft
		}
	}
	switch dir {
	case dirLeft, dirRight:
		if c.expectedDir == dirInvalid {
			c.expectedDir = dir
			c.firstDirKnown = true
		} else if dir != c.expectedDir {
			c.firstDirKnown = false
			return false
		}
		c.lastVec = v
	case dirStraight:
	case dirBackwards:
		c.lastVec = v
		c.reversals++
		return c.reversals < 3
	default:
		return false
	}
	return true
}

func isConcaveBySign(pts []Point) bool {
	if len(pts) <= 3 {
		return false
	}
	curr := pts[0]
	first := curr
	dxes, dyes := 0, 0
	lastSx, lastSy := 2, 2
	visit := func(p Point) int {
		v := sub(p, curr)
		if !(v.X == 0 && v.Y == 0) {
			if !isFinite32(v.X) || !isFinite32(v.Y) {
				return 1
			}
			sx, sy := 0, 0
			if v.X < 0 {
				sx = 1
			}
			if v.Y < 0 {
				sy = 1
			}
			if sx != lastSx {
				dxes++
			}
			if sy != lastSy {
				dyes++
			}
			if dxes > 3 || dyes > 3 {
				return 1
			}
			lastSx, lastSy = sx, sy
		}
		curr = p
		return 0
	}
	for _, p := range pts[1:] {
		if visit(p) != 0 {
			return true
		}
	}
	return visit(first) != 0
}

func (f *Filler) convex() bool { return pathConvex(f.verbs, f.pts) }

// pathConvex matches SkPath::isConvex: SkPathPriv::ComputeConvexity.
func pathConvex(verbs []Verb, pts []Point) bool {
	for len(verbs) > 0 && verbs[len(verbs)-1] == Move {
		verbs = verbs[:len(verbs)-1]
		pts = pts[:len(pts)-1]
	}
	if len(verbs) == 0 {
		return true
	}
	if isConcaveBySign(pts) {
		return false
	}
	contours := 0
	needsClose := false
	var st convexicator
	st.expectedDir = dirInvalid
	pi := 0
	for _, v := range verbs {
		n := ptsInVerb(v)
		if contours == 0 {
			if v == Move {
				st.setMovePt(pts[pi])
			} else {
				contours++
				needsClose = true
			}
		}
		if contours == 1 {
			if v == Close || v == Move {
				if !st.close() {
					return false
				}
				needsClose = false
				contours++
			} else {
				for i := 0; i < n; i++ {
					if !st.addPt(pts[pi+i]) {
						return false
					}
				}
			}
		} else if v != Move {
			return false
		}
		pi += n
	}
	if needsClose && !st.close() {
		return false
	}
	if !st.firstDirKnown && st.reversals >= 3 {
		return false
	}
	return true
}

func rectMakeDir(dx, dy float32) int {
	d := 0
	if dx != 0 {
		d = 1
	}
	if dx > 0 || dy > 0 {
		d |= 2
	}
	return d
}

func bool2int(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (f *Filler) isRect() (rectF, bool) {
	rc, ok := isRectContour(f.verbs, f.pts)
	return rc.r, ok
}

// rectContour is the rectangle a path draws, whether its contour is
// closed and whether it winds clockwise.
type rectContour struct {
	r          rectF
	closed, cw bool
}

// isRectContour matches SkPathPriv::IsRectContour without partial rectangles.
func isRectContour(verbs []Verb, pts []Point) (rc rectContour, ok bool) {
	if len(pts) < 4 || len(verbs) < 4 {
		return
	}
	for _, v := range verbs {
		if v == Quad || v == Conic || v == Cubic {
			return
		}
	}
	hasLine := false
	for _, v := range verbs {
		if v == Line {
			hasLine = true
			break
		}
	}
	if !hasLine {
		return
	}
	if len(pts) == 4 && len(verbs) == 5 && verbs[0] == Move && verbs[1] == Line &&
		verbs[2] == Line && verbs[3] == Line && verbs[4] == Close {
		v0, v1, v2, v3 := sub(pts[1], pts[0]), sub(pts[2], pts[1]), sub(pts[3], pts[2]), sub(pts[0], pts[3])
		aao := func(a, b Point) int {
			return (bool2int(a.X == 0) ^ bool2int(b.X == 0)) & (bool2int(a.Y == 0) ^ bool2int(b.Y == 0))
		}
		if (bool2int(v0.X == 0)^bool2int(v0.Y == 0))&aao(v0, v1)&aao(v1, v2)&aao(v2, v3) == 0 {
			return
		}
		return rectContour{sortedRect(pts[0], pts[2]), true, cross(v0, v1) > 0}, true
	}

	corners := 0
	var closeXY, lineStart, firstCorner, thirdCorner Point
	firstPt, lastPt := -1, -1
	directions := [5]int{-1, -1, -1, -1, -1}
	closedOrMoved := false
	autoClose := false
	pi := 0
	for _, verb := range verbs {
		switch verb {
		case Close, Line:
			if verb == Close {
				autoClose = true
			} else {
				lastPt = pi
			}
			var lineEnd Point
			if verb == Close {
				if firstPt < 0 {
					return
				}
				lineEnd = pts[firstPt]
			} else {
				lineEnd = pts[pi]
				pi++
			}
			d := sub(lineEnd, lineStart)
			if d.X != 0 && d.Y != 0 {
				return
			}
			if !isFinite32(d.X) || !isFinite32(d.Y) {
				return
			}
			if lineStart == lineEnd {
				break
			}
			next := rectMakeDir(d.X, d.Y)
			if corners == 0 {
				directions[0] = next
				corners = 1
				closedOrMoved = false
				lineStart = lineEnd
				break
			}
			if closedOrMoved {
				return
			}
			if autoClose && next == directions[0] {
				break
			}
			closedOrMoved = autoClose
			if directions[corners-1] == next {
				if corners == 3 && verb == Line {
					thirdCorner = lineEnd
				}
				lineStart = lineEnd
				break
			}
			directions[corners] = next
			corners++
			switch corners {
			case 2:
				firstCorner = lineStart
			case 3:
				if directions[0]^directions[2] != 2 {
					return
				}
				thirdCorner = lineEnd
			case 4:
				if directions[1]^directions[3] != 2 {
					return
				}
			default:
				return
			}
			lineStart = lineEnd
		case Move:
			if corners == 0 {
				firstPt = pi
			} else {
				if firstPt < 0 || lastPt < 0 {
					return
				}
				closeXY = sub(pts[firstPt], pts[lastPt])
				if closeXY.X != 0 && closeXY.Y != 0 {
					return
				}
			}
			lineStart = pts[pi]
			pi++
			closedOrMoved = true
		}
	}
	if corners < 3 || corners > 4 {
		return
	}
	if firstPt < 0 || lastPt < 0 {
		return
	}
	closeXY = sub(pts[firstPt], pts[lastPt])
	if closeXY.X != 0 && closeXY.Y != 0 {
		return
	}
	return rectContour{sortedRect(firstCorner, thirdCorner), autoClose, directions[0] == (directions[1]+1)&3}, true
}

func sortedRect(a, b Point) rectF {
	r := rectF{a.X, a.Y, b.X, b.Y}
	if r.l > r.r {
		r.l, r.r = r.r, r.l
	}
	if r.t > r.b {
		r.t, r.b = r.b, r.t
	}
	return r
}

func scalarToAlpha(a float32) uint8 {
	alpha := uint8(f2i(mul(a, 255)))
	if alpha > 247 {
		return 0xFF
	}
	if alpha < 8 {
		return 0
	}
	return alpha
}

func (f *Filler) tryBlitFatAntiRect(clip irect) bool {
	r, ok := f.isRect()
	if !ok {
		return false
	}
	c := rectF{float32(clip.l), float32(clip.t), float32(clip.r), float32(clip.b)}
	l, rr := maxf(c.l, r.l), minf(c.r, r.r)
	t, b := maxf(c.t, r.t), minf(c.b, r.b)
	if !(l < rr && t < b) {
		return true
	}
	r = rectF{l, t, rr, b}
	bounds := roundOut(r)
	if int64(bounds.r)-int64(bounds.l) < 3 {
		return false
	}
	f.blitFatAntiRect(r, bounds)
	return true
}

func maxf(a, b float32) float32 {
	if a < b {
		return b
	}
	return a
}

func minf(a, b float32) float32 {
	if b < a {
		return b
	}
	return a
}

func (f *Filler) blitFatAntiRect(r rectF, bounds irect) {
	h := bounds.b - bounds.t
	if h == 0 {
		return
	}
	w := bounds.r - bounds.l
	n := int(w) + 1
	if len(f.runs) < n {
		f.runs = make([]int16, n)
		f.alpha = make([]uint8, n)
	}
	runs, alphas := f.runs[:n], f.alpha[:n]
	runs[0] = 1
	runs[1] = int16(w - 2)
	runs[w-1] = 1
	runs[w] = 0
	partialL := float32(bounds.l+1) - r.l
	partialR := r.r - float32(bounds.r-1)
	partialT := float32(bounds.t+1) - r.t
	partialB := r.b - float32(bounds.b-1)
	if h == 1 {
		partialT = r.b - r.t
	}
	alphas[0] = scalarToAlpha(mul(partialL, partialT))
	alphas[1] = scalarToAlpha(partialT)
	alphas[w-1] = scalarToAlpha(mul(partialR, partialT))
	f.real.blitAntiH(bounds.l, bounds.t, alphas, runs)
	if h > 2 {
		f.real.blitAntiRect(bounds.l, bounds.t+1, w-2, h-2, scalarToAlpha(partialL), scalarToAlpha(partialR))
	}
	if h > 1 {
		alphas[0] = scalarToAlpha(mul(partialL, partialB))
		alphas[1] = scalarToAlpha(partialB)
		alphas[w-1] = scalarToAlpha(mul(partialR, partialB))
		f.real.blitAntiH(bounds.l, bounds.b-1, alphas, runs)
	}
}

// tqsort matches SkTQSort, an introsort whose order of equal elements the edge
// walkers depend on.
func tqsort[T any](a []T, less func(a, b T) bool) {
	n := len(a)
	if n <= 1 {
		return
	}
	depth := 2 * int(32-clz32(uint32(n-2)))
	introSort(depth, a, less)
}

func introSort[T any](depth int, a []T, less func(a, b T) bool) {
	for {
		count := len(a)
		if count <= 32 {
			insertionSort(a, less)
			return
		}
		if depth == 0 {
			heapSort(a, less)
			return
		}
		depth--
		middle := (count - 1) >> 1
		pivot := partition(a, middle, less)
		introSort(depth, a[:pivot], less)
		a = a[pivot+1:]
	}
}

func insertionSort[T any](a []T, less func(a, b T) bool) {
	for next := 1; next < len(a); next++ {
		if !less(a[next], a[next-1]) {
			continue
		}
		insert := a[next]
		hole := next
		for {
			a[hole] = a[hole-1]
			hole--
			if !(0 < hole && less(insert, a[hole-1])) {
				break
			}
		}
		a[hole] = insert
	}
}

func partition[T any](a []T, pivot int, less func(a, b T) bool) int {
	right := len(a) - 1
	pv := a[pivot]
	a[pivot], a[right] = a[right], a[pivot]
	np := 0
	for left := 0; left < right; left++ {
		if less(a[left], pv) {
			a[left], a[np] = a[np], a[left]
			np++
		}
	}
	a[np], a[right] = a[right], a[np]
	return np
}

func heapSort[T any](a []T, less func(a, b T) bool) {
	count := len(a)
	for i := count >> 1; i > 0; i-- {
		siftDown(a, i, count, less)
	}
	for i := count - 1; i > 0; i-- {
		a[0], a[i] = a[i], a[0]
		siftUp(a, 1, i, less)
	}
}

func siftUp[T any](a []T, root, bottom int, less func(a, b T) bool) {
	x := a[root-1]
	start := root
	j := root << 1
	for j <= bottom {
		if j < bottom && less(a[j-1], a[j]) {
			j++
		}
		a[root-1] = a[j-1]
		root = j
		j = root << 1
	}
	j = root >> 1
	for j >= start {
		if less(a[j-1], x) {
			a[root-1] = a[j-1]
			root = j
			j = root >> 1
		} else {
			break
		}
	}
	a[root-1] = x
}

func siftDown[T any](a []T, root, bottom int, less func(a, b T) bool) {
	x := a[root-1]
	child := root << 1
	for child <= bottom {
		if child < bottom && less(a[child-1], a[child]) {
			child++
		}
		if less(x, a[child-1]) {
			a[root-1] = a[child-1]
			root = child
			child = root << 1
		} else {
			break
		}
	}
	a[root-1] = x
}

func sortAEdges(a []*aedge) { tqsort(a, compareAEdges) }

func compareBEdges(a, b *bedge) bool {
	if a.firstY != b.firstY {
		return a.firstY < b.firstY
	}
	return a.x < b.x
}

const conservativeRoundBias = 0.5 + 1.5/64

func (f *Filler) fillPathBW(bounds rectF, evenOdd bool) {
	clip := f.clip
	const lim = 32767 >> 1
	limitR := irect{-lim, -lim, lim, lim}
	if !limitR.contains(clip) {
		var ok bool
		if clip, ok = clip.intersect(limitR); !ok {
			return
		}
	}
	const large = 1 << 29
	irPreClipped := false
	if !(bounds.l < bounds.r && bounds.t < bounds.b && -large <= bounds.l && -large <= bounds.t && large >= bounds.r && large >= bounds.b) {
		l, r := maxf(-large, bounds.l), minf(large, bounds.r)
		t, b := maxf(-large, bounds.t), minf(large, bounds.b)
		if l < r && t < b {
			bounds = rectF{l, t, r, b}
		} else {
			bounds = rectF{}
		}
		irPreClipped = true
	}
	ir := irect{
		doubleSat2int(math.Ceil(float64(bounds.l) - conservativeRoundBias)),
		doubleSat2int(math.Ceil(float64(bounds.t) - conservativeRoundBias)),
		doubleSat2int(math.Floor(float64(bounds.r) + conservativeRoundBias)),
		doubleSat2int(math.Floor(float64(bounds.b) + conservativeRoundBias)),
	}
	if ir.isEmpty() {
		return
	}
	if _, ok := clip.intersect(ir); !ok {
		return
	}
	contained := !irPreClipped && clip.contains(ir)
	startY, stopY := ir.t, ir.b

	var clipF *rectF
	if !contained {
		clipF = &rectF{float32(clip.l), float32(clip.t), float32(clip.r), float32(clip.b)}
	}
	convex := f.convex()
	count := f.buildBWEdges(clipF, !convex)
	if count == 0 {
		return
	}
	list := f.blist[:count]
	tqsort(list, compareBEdges)
	for i := 1; i < count; i++ {
		list[i-1].next = list[i]
		list[i].prev = list[i-1]
	}
	head, tail := &f.bhead, &f.btail
	*head = bedge{next: list[0], firstY: minS32, x: minS32}
	list[0].prev = head
	*tail = bedge{prev: list[count-1], firstY: maxS32}
	list[count-1].next = tail
	if !contained && startY < clip.t {
		startY = clip.t
	}
	if !contained && stopY > clip.b {
		stopY = clip.b
	}
	if convex && count >= 2 {
		bwalkSimpleEdges(head, &f.real, startY, stopY)
	} else {
		bwalkEdges(head, evenOdd, &f.real, startY, stopY, clip.r)
	}
}

func combineVerticalB(edge, last *bedge) int {
	if last.edgeType != lineEdge || last.dxdy != 0 || edge.x != last.x {
		return noCombine
	}
	if edge.winding == last.winding {
		if edge.lastY+1 == last.firstY {
			last.firstY = edge.firstY
			return partialCombine
		}
		if edge.firstY == last.lastY+1 {
			last.lastY = edge.lastY
			return partialCombine
		}
		return noCombine
	}
	if edge.firstY == last.firstY {
		if edge.lastY == last.lastY {
			return totalCombine
		}
		if edge.lastY < last.lastY {
			last.firstY = edge.lastY + 1
			return partialCombine
		}
		last.firstY = last.lastY + 1
		last.lastY = edge.lastY
		last.winding = edge.winding
		return partialCombine
	}
	if edge.lastY == last.lastY {
		if edge.firstY > last.firstY {
			last.lastY = edge.firstY - 1
			return partialCombine
		}
		last.lastY = last.firstY - 1
		last.firstY = edge.firstY
		last.winding = edge.winding
		return partialCombine
	}
	return noCombine
}

func (f *Filler) newBEdge() *bedge {
	if len(f.bedges) == cap(f.bedges) {
		f.bedges = append(f.bedges, bedge{})
	} else {
		f.bedges = f.bedges[:len(f.bedges)+1]
	}
	return &f.bedges[len(f.bedges)-1]
}

func (f *Filler) addBEdge(v Verb, p []Point) {
	e := f.newBEdge()
	var ok bool
	switch v {
	case Line:
		ok = e.setLine(p[0], p[1])
	case Quad:
		ok = e.setQuadratic(p)
	default:
		ok = e.setCubic(p)
	}
	if !ok {
		f.bedges = f.bedges[:len(f.bedges)-1]
		return
	}
	combine := noCombine
	if v == Line && e.dxdy == 0 && len(f.eidx) > 0 {
		combine = combineVerticalB(e, &f.bedges[f.eidx[len(f.eidx)-1]])
	}
	switch combine {
	case totalCombine:
		f.eidx = f.eidx[:len(f.eidx)-1]
		f.bedges = f.bedges[:len(f.bedges)-1]
	case partialCombine:
		f.bedges = f.bedges[:len(f.bedges)-1]
	default:
		f.eidx = append(f.eidx, int32(len(f.bedges)-1))
	}
}

func (f *Filler) buildBWEdges(clip *rectF, cull bool) int {
	f.bedges = f.bedges[:0]
	f.eidx = f.eidx[:0]
	it := &f.iter
	it.init(f.verbs, f.pts, f.weights)
	var mono [10]Point
	c := &f.clipper
	c.cull = cull
	for {
		v, p := it.next()
		if v == Close {
			break
		}
		if clip == nil {
			switch v {
			case Line:
				f.addBEdge(Line, p)
			case Quad:
				f.addBMonoQuads(p, &mono)
			case Conic:
				n := conicToQuads(p, it.w, &f.quads)
				for i := 0; i < n; i++ {
					f.addBMonoQuads(f.quads[i*2:], &mono)
				}
			case Cubic:
				n := chopCubicAtYExtrema(p, mono[:])
				for i := 0; i <= n; i++ {
					f.addBEdge(Cubic, mono[i*3:])
				}
			}
			continue
		}
		switch v {
		case Line:
			c.clipLine(p[0], p[1], clip)
		case Quad:
			c.clipQuad(p, clip)
		case Cubic:
			c.clipCubic(p, clip)
		case Conic:
			n := conicToQuads(p, it.w, &f.quads)
			for i := 0; i < n; i++ {
				c.clipQuad(f.quads[i*2:], clip)
				if !f.addClippedB() {
					return 0
				}
			}
			continue
		}
		if !f.addClippedB() {
			return 0
		}
	}
	f.blist = f.blist[:0]
	for _, i := range f.eidx {
		f.blist = append(f.blist, &f.bedges[i])
	}
	return len(f.blist)
}

func (f *Filler) addBMonoQuads(p []Point, mono *[10]Point) {
	n := chopQuadAtYExtrema(p, mono[:])
	for i := 0; i <= n; i++ {
		f.addBEdge(Quad, mono[i*2:])
	}
}

func (f *Filler) addClippedB() bool {
	c := &f.clipper
	pi := 0
	for i := 0; i < c.nv; i++ {
		cv := c.verbs[i]
		n := ptsInVerb(cv) + 1
		q := c.pts[pi : pi+n]
		pi += n
		if !allFinite(q) {
			return false
		}
		f.addBEdge(cv, q)
	}
	return true
}

// lineOnly is whether a path's segments, of which it has at least one,
// are all lines: SkPath::getSegmentMasks() == kLine_SegmentMask.
func lineOnly(verbs []Verb) bool {
	line := false
	for _, v := range verbs {
		switch v {
		case Line:
			line = true
		case Quad, Conic, Cubic:
			return false
		}
	}
	return line
}

// lastContourClosed matches SkPath::isLastContourClosed.
func lastContourClosed(verbs []Verb) bool {
	return len(verbs) > 0 && verbs[len(verbs)-1] == Close
}

// pathBounds is the bounds of pts, empty if there are none.
func pathBounds(pts []Point) rectF {
	if len(pts) == 0 {
		return rectF{}
	}
	r := rectF{pts[0].X, pts[0].Y, pts[0].X, pts[0].Y}
	for _, p := range pts[1:] {
		r.l, r.t = min(r.l, p.X), min(r.t, p.Y)
		r.r, r.b = max(r.r, p.X), max(r.b, p.Y)
	}
	return r
}

func (r rectF) empty() bool { return !(r.l < r.r && r.t < r.b) }

// contains matches SkRect::contains for a rectangle.
func (r rectF) contains(o rectF) bool {
	return !o.empty() && !r.empty() && r.l <= o.l && r.t <= o.t && r.r >= o.r && r.b >= o.b
}

const (
	dirCW = 1 + iota
	dirCCW
)

// firstDirection matches SkPathPriv::ComputeFirstDirection: the winding of the
// contour holding the path's lowest point, dirCW, dirCCW or 0 if unknown.
func firstDirection(verbs []Verb, pts []Point) int {
	ymax := pathBounds(pts).t
	var ymaxCross float32
	pi := 0
	for vi := 0; vi < len(verbs); {
		start := pi
		n := 1
		pi++
		for vi++; vi < len(verbs) && verbs[vi] != Move; vi++ {
			n += ptsInVerb(verbs[vi])
			pi += ptsInVerb(verbs[vi])
		}
		if n < 3 || start+n > len(pts) {
			continue
		}
		c := pts[start : start+n]
		index := 0
		for i := 1; i < n; i++ {
			if c[i].Y > c[index].Y {
				index = i
			}
		}
		if c[index].Y < ymax {
			continue
		}
		var cr float32
		crossProd := true
		if c[(index+1)%n].Y == c[index].Y {
			lo, hi := index, index
			for i := index + 1; i < n && c[i].Y == c[index].Y; i++ {
				if c[i].X < c[lo].X {
					lo = i
				} else if c[i].X > c[hi].X {
					hi = i
				}
			}
			if lo != hi {
				cr, crossProd = float32(lo-hi), false
			}
		}
		if crossProd {
			prev := diffPt(c, index, n-1)
			if prev == index {
				continue
			}
			next := diffPt(c, index, 1)
			cr = crossProduct(c[prev], c[index], c[next])
			if cr == 0 && c[prev].Y == c[index].Y && c[next].Y == c[index].Y {
				cr = c[index].X - c[next].X
			}
		}
		if cr != 0 {
			ymax, ymaxCross = c[index].Y, cr
		}
	}
	switch {
	case ymaxCross > 0:
		return dirCW
	case ymaxCross < 0:
		return dirCCW
	}
	return 0
}

// diffPt is the first point of c from index on, stepping by inc around
// the contour, that differs from c[index], or index if there is none.
func diffPt(c []Point, index, inc int) int {
	i := index
	for {
		i = (i + inc) % len(c)
		if i == index || c[i] != c[index] {
			return i
		}
	}
}

// crossProduct is (p1-p0)x(p2-p0), in doubles where floats lose it to 0.
func crossProduct(p0, p1, p2 Point) float32 {
	if c := cross(sub(p1, p0), sub(p2, p0)); c != 0 {
		return c
	}
	return float32(float64((float64(p1.X)-float64(p0.X))*(float64(p2.Y)-float64(p0.Y))) -
		float64((float64(p1.Y)-float64(p0.Y))*(float64(p2.X)-float64(p0.X))))
}
