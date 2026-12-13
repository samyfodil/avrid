package scan

import "math"

// FillRule selects how winding numbers map to coverage.
type FillRule uint8

const (
	NonZero FillRule = iota
	EvenOdd
)

// Filler fills paths with antialiasing exactly as Skia's CPU backend does
// (SkDraw::drawPath with an antialiased, opaque, src-over paint on an A8
// bitmap). It keeps its buffers between calls, so a reused Filler does not
// allocate once they have grown.
type Filler struct {
	// Grid is the tiles FillTiles, FillDevice, FillClipped, FillMasked
	// and HairTiles fill in.
	Grid Grid
	// Layer, if not empty, is a layer x0, y0, x1, y1 in canvas pixels
	// Skia saves in each tile the fills reach: there it fills from the
	// layer's corner, where that is past the tile's, clipped to it.
	Layer [4]int
	// RLE makes Fill blit runs of coverage, never a mask, as Skia does
	// when it builds an antialiased clip or fills a path through one,
	// and keeps a path that is not convex off the real blitter.
	RLE bool

	aliased bool
	lowp    bool
	color   argb
	verbs   []Verb
	pts     []Point
	weights []float32
	norm    normalizer
	iter    edgeIter
	quads   [maxConicQuadPoints]Point

	edges []aedge
	eidx  []int32
	elist []*aedge
	head  aedge
	tail  aedge

	bedges []bedge
	blist  []*bedge
	bhead  bedge
	btail  bedge

	clipper edgeClipper
	add     adder
	real    a8
	// clip is the clip Skia fills within, in the path's pixels: the
	// buffer's, unless fillAt has it larger.
	clip irect
	cut  [4]int

	mask      []uint8
	runs      []int16
	alpha     []uint8
	trapAlpha []uint8
	trapRuns  []int16

	tile     []byte
	tilePath Path
	// starts and tileStarts are where a8's starts go, for dst and for
	// tile.
	starts, tileStarts []byte
	// two and tileTwo are where a8's two goes, for dst and for tile.
	two, tileTwo []byte

	hb      hairBlit
	hairSrc Path
	hairPts [1<<maxCubicSubdivideLevel + 1]Point
}

// Fill blends the coverage of p, in device space, over the w×h A8 buffer
// dst whose rows are stride bytes apart. On a zeroed buffer the result is
// the path's coverage.
func (f *Filler) Fill(p *Path, rule FillRule, dst []byte, w, h, stride int) {
	if bounds, ok := f.prepare(p, dst, w, h, stride); ok {
		f.antiFillPath(bounds, rule == EvenOdd)
	}
}

// FillAliased is Fill without antialiasing, as Skia fills a path with
// antialiasing off: each pixel whose center is inside p is covered whole.
func (f *Filler) FillAliased(p *Path, rule FillRule, dst []byte, w, h, stride int) {
	if bounds, ok := f.prepare(p, dst, w, h, stride); ok {
		f.fillPathBW(bounds, rule == EvenOdd)
	}
}

func (f *Filler) prepare(p *Path, dst []byte, w, h, stride int) (rectF, bool) {
	if w <= 0 || h <= 0 || stride < w || len(dst) < (h-1)*stride+w {
		return rectF{}, false
	}
	bounds, ok := f.prepareSize(p, w, h, stride)
	f.real.buf = dst
	return bounds, ok
}

// prepareSize is prepare for a buffer of w×h pixels, stride apart, that
// f.real does not yet have.
func (f *Filler) prepareSize(p *Path, w, h, stride int) (rectF, bool) {
	if w <= 0 || h <= 0 || stride < w {
		return rectF{}, false
	}
	if w > math.MaxInt32/2 || h > math.MaxInt32/2 || stride > math.MaxInt32/2 || int64(h)*int64(stride) > math.MaxInt32 {
		return rectF{}, false
	}
	f.normalize(p)
	if len(f.pts) == 0 {
		return rectF{}, false
	}
	bounds, ok := f.bounds()
	if !ok {
		return rectF{}, false
	}
	const big = 3.40282346638528859811704183484516925440e+38 * 0.25
	if !(bounds.l >= -big && bounds.t >= -big && bounds.r <= big && bounds.b <= big) {
		return rectF{}, false
	}
	f.real = a8{w: int32(w), h: int32(h), stride: int32(stride), lowp: f.lowp, two: f.two, starts: f.starts}
	f.clip = irect{0, 0, int32(w), int32(h)}
	return bounds, true
}

// normalize makes f.verbs, f.pts and f.weights hold p as SkPathBuilder
// would have built it.
func (f *Filler) normalize(p *Path) {
	f.verbs, f.pts, f.weights = f.norm.normalize(p)
}

// normalizer keeps the buffers normalize builds a path in.
type normalizer struct {
	verbs []Verb
	pts   []Point
	ws    []float32
}

// normalize returns p as SkPathBuilder would have built it: every contour
// starts with a move, moves do not repeat, and closes do not repeat. A
// path that is already so is returned as is.
func (n *normalizer) normalize(p *Path) ([]Verb, []Point, []float32) {
	if canonical(p) {
		return p.Verbs, p.Points, p.Weights
	}
	verbs, pts, ws := n.verbs[:0], n.pts[:0], n.ws[:0]
	lastMove := Point{}
	lastMoveIdx := -1
	src, srcW := p.Points, p.Weights
	ensureMove := func() {
		if len(verbs) == 0 {
			lastMoveIdx = len(pts)
			lastMove = Point{}
			verbs = append(verbs, Move)
			pts = append(pts, lastMove)
		} else if verbs[len(verbs)-1] == Close {
			lastMoveIdx = len(pts)
			verbs = append(verbs, Move)
			pts = append(pts, lastMove)
		}
	}
	for _, v := range p.Verbs {
		k := ptsInVerb(v)
		if k > len(src) || (v == Conic && len(srcW) == 0) {
			break
		}
		switch v {
		case Move:
			if len(verbs) > 0 && verbs[len(verbs)-1] == Move {
				pts[len(pts)-1] = src[0]
			} else {
				lastMoveIdx = len(pts)
				verbs = append(verbs, Move)
				pts = append(pts, src[0])
			}
			lastMove = pts[lastMoveIdx]
		case Line, Quad, Conic, Cubic:
			ensureMove()
			verbs = append(verbs, v)
			pts = append(pts, src[:k]...)
			if v == Conic {
				ws = append(ws, srcW[0])
				srcW = srcW[1:]
			}
		case Close:
			if len(verbs) > 0 && verbs[len(verbs)-1] != Close {
				verbs = append(verbs, Close)
			}
		default:
			k = 0
		}
		src = src[k:]
	}
	n.verbs, n.pts, n.ws = verbs, pts, ws
	return verbs, pts, ws
}

func ptsInVerb(v Verb) int {
	switch v {
	case Move, Line:
		return 1
	case Quad, Conic:
		return 2
	case Cubic:
		return 3
	}
	return 0
}

func canonical(p *Path) bool {
	n, conics := 0, 0
	prev := Close
	for i, v := range p.Verbs {
		switch v {
		case Move:
			if i > 0 && prev == Move {
				return false
			}
		case Line, Quad, Conic, Cubic:
			if i == 0 || prev == Close {
				return false
			}
			if v == Conic {
				conics++
			}
		case Close:
			if i == 0 || prev == Close {
				return false
			}
		default:
			return false
		}
		n += ptsInVerb(v)
		prev = v
	}
	return n == len(p.Points) && conics == len(p.Weights)
}

// bounds matches SkPathPriv::TrimmedBounds; ok is false for non-finite points.
func (f *Filler) bounds() (rectF, bool) {
	pts := f.pts
	for _, p := range pts {
		if !isFinite32(p.X) || !isFinite32(p.Y) {
			return rectF{}, false
		}
	}
	if len(f.verbs) > 1 && f.verbs[len(f.verbs)-1] == Move {
		pts = pts[:len(pts)-1]
	}
	if len(pts) == 0 {
		return rectF{}, true
	}
	r := rectF{pts[0].X, pts[0].Y, pts[0].X, pts[0].Y}
	for _, p := range pts {
		r.l = fminf(p.X, r.l)
		r.t = fminf(p.Y, r.t)
		r.r = fmaxf(p.X, r.r)
		r.b = fmaxf(p.Y, r.b)
	}
	return r, true
}

func roundOut(r rectF) irect {
	return irect{
		floatSat2int(float32(math.Floor(float64(r.l)))),
		floatSat2int(float32(math.Floor(float64(r.t)))),
		floatSat2int(float32(math.Ceil(float64(r.r)))),
		floatSat2int(float32(math.Ceil(float64(r.b)))),
	}
}

func overflowsShortShift(v int32, shift uint) int32 {
	s := 16 + shift
	return (leftShift(v, s) >> s) - v
}

func (f *Filler) antiFillPath(bounds rectF, evenOdd bool) {
	ir := roundOut(bounds)
	const limit = math.MaxInt32 >> 2
	if r, ok := ir.intersect(irect{-limit, -limit, limit, limit}); ok {
		ir = r
	}
	if ir.isEmpty() {
		return
	}
	clip := f.clip
	clippedIR, ok := ir.intersect(clip)
	if !ok {
		return
	}
	if overflowsShortShift(clippedIR.l, 2)|overflowsShortShift(clippedIR.r, 2)|
		overflowsShortShift(clippedIR.t, 2)|overflowsShortShift(clippedIR.b, 2) != 0 {
		f.fillPathBW(bounds, evenOdd)
		return
	}
	if clip.r > 32767 || clip.b > 32767 {
		clip, _ = clip.intersect(irect{0, 0, 32767, 32767})
	}
	if _, ok := clip.intersect(ir); !ok {
		return
	}
	f.aaaFillPath(bounds, ir, clip, evenOdd)
}

func (f *Filler) aaaFillPath(bounds rectF, ir, clip irect, evenOdd bool) {
	contained := clip.contains(ir)
	f.real.wrapped = !contained && (clip.l > ir.l || clip.r < ir.r)
	defer func() { f.real.wrapped = false }()
	convex := f.convex()
	b := &f.add
	*b = adder{real: &f.real, mask: f.mask, ar: alphaRuns{f.runs, f.alpha}}
	if !f.RLE && maskCanHandle(ir) {
		if f.tryBlitFatAntiRect(clip) {
			return
		}
		b.kind = maskKind
		b.ml, b.mt, b.mrb = ir.l, ir.t, ir.r-ir.l
		b.mclip, _ = ir.intersect(clip)
		b.maskRowY = ir.t - 1
		n := int(b.mrb*(ir.b-ir.t)) + 2
		if cap(f.mask) < n {
			f.mask = make([]uint8, n, maskMaxStorage+8)
		}
		b.mask = f.mask[:n]
		clear(b.mask)
		f.aaaFill(bounds, b, clip, ir.t, ir.b, contained, true, convex, evenOdd)
		f.real.blitMask(b.mask, 1, b.ml, b.mt, b.mrb, b.mclip.l, b.mclip.t, b.mclip.r, b.mclip.b)
		return
	}
	if convex {
		b.kind = runKind
	} else {
		b.kind = safeRunKind
	}
	sect, ok := ir.intersect(clip)
	if !ok {
		sect = irect{}
	}
	b.left = sect.l
	b.width = sect.r - sect.l
	b.top = sect.t
	b.currY = b.top - 1
	n := int(b.width) + 1
	if len(f.runs) < n {
		f.runs = make([]int16, n)
		f.alpha = make([]uint8, n)
	}
	b.ar = alphaRuns{f.runs[:n], f.alpha[:n]}
	b.ar.reset(b.width)
	b.offsetX = 0
	f.aaaFill(bounds, b, clip, ir.t, ir.b, contained, false, convex, evenOdd)
	b.flush()
}

func (f *Filler) aaaFill(bounds rectF, b *adder, clip irect, startY, stopY int32, contained, isUsingMask, convex, evenOdd bool) {
	var clipF *rectF
	if !contained {
		clipF = &rectF{float32(clip.l), float32(clip.t), float32(clip.r), float32(clip.b)}
	}
	count := f.buildAAAEdges(clipF, !convex)
	if count == 0 {
		return
	}
	list := f.elist[:count]
	sortAEdges(list)
	for i := 1; i < count; i++ {
		list[i-1].next = list[i]
		list[i].prev = list[i-1]
	}
	head, tail := &f.head, &f.tail
	*head = aedge{next: list[0], upperY: minS32, lowerY: minS32, x: minS32, dx: 0, dy: maxS32, upperX: minS32}
	list[0].prev = head
	*tail = aedge{prev: list[count-1], upperY: maxS32, lowerY: maxS32, x: maxS32, dx: 0, dy: maxS32, upperX: maxS32}
	list[count-1].next = tail

	if !contained && startY < clip.t {
		startY = clip.t
	}
	if !contained && stopY > clip.b {
		stopY = clip.b
	}
	leftBound := intToFixed(clip.l)
	rightBound := intToFixed(clip.r)
	if isUsingMask {
		r := roundOut(bounds)
		leftBound = max32(leftBound, intToFixed(r.l))
		rightBound = min32(rightBound, intToFixed(r.r))
	}
	if convex && count >= 2 {
		f.walkConvexEdges(head, b, startY, stopY, leftBound, rightBound, isUsingMask)
	} else {
		skipIntersect := int64(len(f.pts)) > int64(stopY-startY)*2
		f.walkEdges(head, tail, evenOdd, b, startY, stopY, leftBound, rightBound, isUsingMask, skipIntersect)
	}
}

func compareAEdges(a, b *aedge) bool {
	if a.upperY != b.upperY {
		return a.upperY < b.upperY
	}
	if a.x != b.x {
		return a.x < b.x
	}
	return a.dx < b.dx
}

// edgeIter matches SkPathEdgeIter: the segments of the path with each contour
// closed by a line.
type edgeIter struct {
	verbs      []Verb
	pts        []Point
	ws         []float32
	vi, pi, wi int
	moveTo     int
	needsClose bool
	scratch    [2]Point
	w          float32
}

func (it *edgeIter) init(verbs []Verb, pts []Point, ws []float32) {
	*it = edgeIter{verbs: verbs, pts: pts, ws: ws}
}

func (it *edgeIter) closeLine() (Verb, []Point) {
	it.scratch[0] = it.pts[it.pi-1]
	it.scratch[1] = it.pts[it.moveTo]
	it.needsClose = false
	return Line, it.scratch[:]
}

// next returns the next segment, or Close when done. A conic's weight is
// left in it.w.
func (it *edgeIter) next() (Verb, []Point) {
	for {
		if it.vi == len(it.verbs) {
			if it.needsClose {
				return it.closeLine()
			}
			return Close, nil
		}
		v := it.verbs[it.vi]
		it.vi++
		switch v {
		case Move:
			if it.needsClose {
				vv, p := it.closeLine()
				it.moveTo = it.pi
				it.pi++
				return vv, p
			}
			it.moveTo = it.pi
			it.pi++
		case Close:
			if it.needsClose {
				return it.closeLine()
			}
		default:
			if v == Conic {
				it.w = it.ws[it.wi]
				it.wi++
			}
			n := ptsInVerb(v)
			it.needsClose = true
			it.pi += n
			return v, it.pts[it.pi-n-1 : it.pi]
		}
	}
}

func (f *Filler) newAEdge() *aedge {
	if len(f.edges) == cap(f.edges) {
		f.edges = append(f.edges, aedge{})
	} else {
		f.edges = f.edges[:len(f.edges)+1]
	}
	return &f.edges[len(f.edges)-1]
}

func (f *Filler) dropAEdge() { f.edges = f.edges[:len(f.edges)-1] }

func approxEqual(a, b int32) bool { return abs32(a-b) < 0x100 }

const (
	noCombine = iota
	partialCombine
	totalCombine
)

func combineVerticalA(edge, last *aedge) int {
	if last.edgeType != lineEdge || last.dx != 0 || edge.x != last.x {
		return noCombine
	}
	if edge.winding == last.winding {
		if edge.lowerY == last.upperY {
			last.upperY = edge.upperY
			last.y = last.upperY
			return partialCombine
		}
		if approxEqual(edge.upperY, last.lowerY) {
			last.lowerY = edge.lowerY
			return partialCombine
		}
		return noCombine
	}
	if approxEqual(edge.upperY, last.upperY) {
		if approxEqual(edge.lowerY, last.lowerY) {
			return totalCombine
		}
		if edge.lowerY < last.lowerY {
			last.upperY = edge.lowerY
			last.y = last.upperY
			return partialCombine
		}
		last.upperY = last.lowerY
		last.y = last.upperY
		last.lowerY = edge.lowerY
		last.winding = edge.winding
		return partialCombine
	}
	if approxEqual(edge.lowerY, last.lowerY) {
		if edge.upperY > last.upperY {
			last.lowerY = edge.upperY
			return partialCombine
		}
		last.lowerY = last.upperY
		last.upperY = edge.upperY
		last.y = last.upperY
		last.winding = edge.winding
		return partialCombine
	}
	return noCombine
}

// The edge list holds indices into f.edges while building, since f.edges
// may move as it grows.
func (f *Filler) addALine(p []Point) {
	e := f.newAEdge()
	if !e.setLine(p[0], p[1]) {
		f.dropAEdge()
		return
	}
	combine := noCombine
	if e.dx == 0 && e.edgeType == lineEdge && len(f.eidx) > 0 {
		combine = combineVerticalA(e, &f.edges[f.eidx[len(f.eidx)-1]])
	}
	switch combine {
	case totalCombine:
		f.eidx = f.eidx[:len(f.eidx)-1]
		f.dropAEdge()
	case partialCombine:
		f.dropAEdge()
	default:
		f.eidx = append(f.eidx, int32(len(f.edges)-1))
	}
}

func (f *Filler) addAQuad(p []Point) {
	e := f.newAEdge()
	if e.setQuadratic(p) {
		f.eidx = append(f.eidx, int32(len(f.edges)-1))
	} else {
		f.dropAEdge()
	}
}

func (f *Filler) addACubic(p []Point) {
	e := f.newAEdge()
	if e.setCubic(p) {
		f.eidx = append(f.eidx, int32(len(f.edges)-1))
	} else {
		f.dropAEdge()
	}
}

func (f *Filler) addAMonoQuads(p []Point, mono *[10]Point) {
	n := chopQuadAtYExtrema(p, mono[:])
	for i := 0; i <= n; i++ {
		f.addAQuad(mono[i*2:])
	}
}

// addClippedA adds the edges the clipper made; it is false if one of them
// is not finite.
func (f *Filler) addClippedA() bool {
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
		switch cv {
		case Line:
			f.addALine(q)
		case Quad:
			f.addAQuad(q)
		case Cubic:
			f.addACubic(q)
		}
	}
	return true
}

func allFinite(p []Point) bool {
	for _, q := range p {
		if !isFinite32(q.X) || !isFinite32(q.Y) {
			return false
		}
	}
	return true
}

func (f *Filler) buildAAAEdges(clip *rectF, cull bool) int {
	f.edges = f.edges[:0]
	f.eidx = f.eidx[:0]
	it := &f.iter
	it.init(f.verbs, f.pts, f.weights)
	if clip != nil {
		c := &f.clipper
		c.cull = cull
		for {
			v, p := it.next()
			if v == Close {
				break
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
					if !f.addClippedA() {
						return 0
					}
				}
				continue
			}
			if !f.addClippedA() {
				return 0
			}
		}
	} else {
		var mono [10]Point
		for {
			v, p := it.next()
			if v == Close {
				break
			}
			switch v {
			case Line:
				f.addALine(p)
			case Quad:
				f.addAMonoQuads(p, &mono)
			case Conic:
				n := conicToQuads(p, it.w, &f.quads)
				for i := 0; i < n; i++ {
					f.addAMonoQuads(f.quads[i*2:], &mono)
				}
			case Cubic:
				n := chopCubicAtYExtrema(p, mono[:])
				for i := 0; i <= n; i++ {
					f.addACubic(mono[i*3:])
				}
			}
		}
	}
	f.elist = f.elist[:0]
	for _, i := range f.eidx {
		f.elist = append(f.elist, &f.edges[i])
	}
	return len(f.elist)
}
