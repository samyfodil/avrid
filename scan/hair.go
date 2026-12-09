package scan

import "math"

// Skia draws an anti-aliased stroke no wider than a device pixel as a
// hairline: each segment, curves cut into lines, is stepped in fixed point
// one pixel along its major axis at a time and split between the two
// pixels it falls across (SkScan_Antihair.cpp, SkScan_Hairline.cpp). The
// segments are blitted one by one, so the pixels where they meet are
// covered twice.

const (
	maxCubicSubdivideLevel = 9
	maxQuadSubdivideLevel  = 5
)

// hairBlit puts hairline pixels, given in drawing coordinates, in the
// coverage buffer buf whose pixel (0, 0) is drawing pixel (ox, oy). Only
// pixels in win are written; when clipped, only those in clip are drawn
// at all. Skia blends each segment's pixels with the paint on its own, so
// a pixel two segments cover is blended twice: the first coverage goes in
// buf and the next in over, to be blended after it; more than two are
// kept in over as the coverage one blend at the paint's alpha matches
// them with.
type hairBlit struct {
	// two, if set, marks with 1 each pixel first blitted by px, as Skia's
	// blitAntiH2 and blitAntiV2 blit, and blitted once.
	buf, over, two []byte
	used           bool
	stride         int32
	alpha          uint32
	ox, oy         int32
	win            irect
	clip           irect
	clipped        bool
}

func (b *hairBlit) px(x, y int32, a uint8) { b.put(x, y, a, 1) }

func (b *hairBlit) put(x, y int32, a, two uint8) {
	if a == 0 {
		return
	}
	if b.clipped && (x < b.clip.l || x >= b.clip.r || y < b.clip.t || y >= b.clip.b) {
		return
	}
	if x < b.win.l || x >= b.win.r || y < b.win.t || y >= b.win.b {
		return
	}
	i := (y-b.oy)*b.stride + x - b.ox
	if b.buf[i] == 0 {
		b.buf[i] = a
		if b.two != nil {
			b.two[i] = two
		}
		return
	}
	if b.two != nil {
		b.two[i] = 0
	}
	b.used = true
	m, c := uint32(b.over[i]), uint32(a)
	b.over[i] = uint8(min(m+c-(m*c*b.alpha+65025/2)/65025, 255))
}

func (b *hairBlit) hline(x, y, n int32, a uint8) {
	for i := range n {
		b.put(x+i, y, a, 0)
	}
}

func (b *hairBlit) vline(x, y, n int32, a uint8) {
	for i := range n {
		b.put(x, y+i, a, 0)
	}
}

// Hair puts in the zeroed w×h A8 buffers dst and over, rows stride bytes
// apart, the coverage of the hairline Skia's AntiHairPath draws of p with
// cap c and a paint of the given alpha, for a raster clip of the
// rectangle (l, t, r, b) in p's coordinates: what each pixel is first
// blended with in dst, and in over what it is blended with next, if any
// pixel is, which Hair reports.
func (f *Filler) Hair(p *Path, c Cap, alpha uint8, dst, over []byte, w, h, stride int, l, t, r, b int32) bool {
	if w <= 0 || h <= 0 || stride < w || len(dst) < (h-1)*stride+w || len(over) < len(dst) {
		return false
	}
	f.normalize(p)
	f.hb = hairBlit{buf: dst, over: over, two: f.two, stride: int32(stride), alpha: uint32(alpha), win: irect{0, 0, int32(w), int32(h)}}
	f.hairPath(c, irect{l, t, r, b})
	return f.hb.used
}

// HairTiles is Hair into the buffers dst and over whose first pixel is the canvas
// pixel (x0, y0), as Chrome's tiles draw p, which is in canvas pixels less
// (x0, y0): each tile dst crosses draws the hairline clipped to the tile
// and to the canvas rectangle (l, t, r, b), and supplies its core.
func (f *Filler) HairTiles(p *Path, c Cap, alpha uint8, dst, over []byte, w, h, stride, x0, y0 int, l, t, r, b int32) bool {
	if w <= 0 || h <= 0 || stride < w || len(dst) < (h-1)*stride+w || len(over) < len(dst) {
		return false
	}
	f.normalize(p)
	if len(f.pts) == 0 {
		return false
	}
	used := false
	// The normalized path may be p itself, so the tile copies come from a
	// copy of it.
	src := &f.hairSrc
	src.Verbs = append(src.Verbs[:0], f.verbs...)
	src.Weights = append(src.Weights[:0], f.weights...)
	src.Points = append(src.Points[:0], f.pts...)
	sx, sy := f.Grid.span(0), f.Grid.span(1)
	tx0, tx1 := sx.of(x0), sx.of(x0+w-1)
	ty0, ty1 := sy.of(y0), sy.of(y0+h-1)
	for ty := ty0; ty <= ty1; ty++ {
		for tx := tx0; tx <= tx1; tx++ {
			ox, oy := sx.start(tx), sy.start(ty)
			cx0, cx1 := max(sx.core(tx), x0), min(sx.end(tx), x0+w)
			cy0, cy1 := max(sy.core(ty), y0), min(sy.end(ty), y0+h)
			if cx1 <= cx0 || cy1 <= cy0 {
				continue
			}
			clip := irect{max(l-int32(ox), 0), max(t-int32(oy), 0), min(r-int32(ox), int32(sx.t)), min(b-int32(oy), int32(sy.t))}
			q := &f.tilePath
			q.Verbs = append(q.Verbs[:0], src.Verbs...)
			q.Weights = append(q.Weights[:0], src.Weights...)
			q.Points = append(q.Points[:0], src.Points...)
			q.ScaleTranslate(1, 1, float32(x0-ox), float32(y0-oy))
			f.verbs, f.pts, f.weights = q.Verbs, q.Points, q.Weights
			f.hb = hairBlit{
				buf: dst, over: over, two: f.two, stride: int32(stride), alpha: uint32(alpha),
				ox: int32(x0 - ox), oy: int32(y0 - oy),
				win: irect{int32(cx0 - ox), int32(cy0 - oy), int32(cx1 - ox), int32(cy1 - oy)},
			}
			f.hairPath(c, clip)
			used = used || f.hb.used
		}
	}
	return used
}

func isEmptyI(r irect) bool { return r.l >= r.r || r.t >= r.b }

func intersectsI(a, b irect) bool {
	return max(a.l, b.l) < min(a.r, b.r) && max(a.t, b.t) < min(a.b, b.b)
}

func containsI(outer, inner irect) bool {
	return !isEmptyI(inner) && outer.l <= inner.l && outer.t <= inner.t && outer.r >= inner.r && outer.b >= inner.b
}

// hairPath matches Skia's hair_path over f.verbs, f.pts and f.weights, with a
// rectangular raster clip rc.
func (f *Filler) hairPath(c Cap, rc irect) {
	verbs, pts, ws := f.verbs, f.pts, f.weights
	if len(verbs) == 0 || isEmptyI(rc) {
		return
	}
	bounds := rectF{float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))}
	for _, q := range pts {
		if !isFinite32(q.X) || !isFinite32(q.Y) {
			return
		}
		bounds.l, bounds.r = min(bounds.l, q.X), max(bounds.r, q.X)
		bounds.t, bounds.b = min(bounds.t, q.Y), max(bounds.b, q.Y)
	}
	// SkPathPriv::TooBigForMath.
	const big = 3.40282346638528859811704183484516925440e+38 * 0.25
	if !(bounds.l >= -big && bounds.t >= -big && bounds.r <= big && bounds.b <= big) {
		return
	}
	capOut := int32(1)
	if c != ButtCap {
		capOut = 2
	}
	ib := irect{floatSat2int(float32(math.Floor(float64(bounds.l)))) - capOut, floatSat2int(float32(math.Floor(float64(bounds.t)))) - capOut,
		floatSat2int(float32(math.Ceil(float64(bounds.r)))) + capOut, floatSat2int(float32(math.Ceil(float64(bounds.b)))) + capOut}
	if !intersectsI(rc, ib) {
		return
	}
	var clip *irect
	var inset, outset *rectF
	if !containsI(rc, ib) {
		clip = &rc
		in := rectF{float32(rc.l) + 1, float32(rc.t) + 1, float32(rc.r) - 1, float32(rc.b) - 1}
		if in.l > in.r || in.t > in.b {
			in = rectF{}
		}
		out := rectF{float32(rc.l) - 1, float32(rc.t) - 1, float32(rc.r) + 1, float32(rc.b) + 1}
		inset, outset = &in, &out
	}
	var seg [4]Point
	var firstPt, lastPt Point
	prev := Verb(255)
	pi, wi := 0, 0
	for i, v := range verbs {
		next := Verb(255)
		if i+1 < len(verbs) {
			next = verbs[i+1]
		}
		k := ptsInVerb(v)
		var src []Point
		if v == Close {
			src = nil
		} else {
			src = pts[pi : pi+k]
			pi += k
		}
		switch v {
		case Move:
			firstPt, lastPt = src[0], src[0]
		case Line:
			seg[0], seg[1] = lastPt, src[0]
			if c != ButtCap {
				extendPts(c, prev, next, seg[:2])
			}
			f.hairLines(seg[:2], clip)
			lastPt = seg[1]
		case Quad:
			seg[0], seg[1], seg[2] = lastPt, src[0], src[1]
			if c != ButtCap {
				extendPts(c, prev, next, seg[:3])
			}
			f.hairQuadClipped(seg[:3], clip, inset, outset, computeQuadLevel(seg[:3]))
			lastPt = seg[2]
		case Conic:
			seg[0], seg[1], seg[2] = lastPt, src[0], src[1]
			if c != ButtCap {
				extendPts(c, prev, next, seg[:3])
			}
			n := conicToQuads(seg[:3], ws[wi], &f.quads)
			for j := range n {
				q := f.quads[2*j : 2*j+3]
				f.hairQuadClipped(q, clip, inset, outset, computeQuadLevel(q))
			}
			wi++
			lastPt = seg[2]
		case Cubic:
			seg[0], seg[1], seg[2], seg[3] = lastPt, src[0], src[1], src[2]
			if c != ButtCap {
				extendPts(c, prev, next, seg[:4])
			}
			f.hairCubicClipped(seg[:4], clip, inset, outset)
			lastPt = seg[3]
		case Close:
			seg[0], seg[1] = lastPt, firstPt
			if c != ButtCap && prev == Move {
				extendPts(c, prev, next, seg[:2])
			}
			f.hairLines(seg[:2], clip)
		}
		if c != ButtCap {
			if prev == Move && v != Move && v != Close {
				firstPt = seg[0]
			}
			prev = v
		}
	}
}

// extendPts matches Skia's extend_pts: a contour's first and last points moved
// half a pixel out along their tangents for a square cap, π/8 for a round
// one.
func extendPts(c Cap, prev, next Verb, pts []Point) {
	capOutset := float32(0.5)
	if c == RoundCap {
		capOutset = math.Pi / 8
	}
	n := len(pts)
	if prev == Move {
		ci, controls := 0, n-1
		var tangent Point
		for {
			ci++
			tangent = Point{pts[0].X - pts[ci].X, pts[0].Y - pts[ci].Y}
			if !isZero(tangent) {
				break
			}
			controls--
			if controls <= 0 {
				break
			}
		}
		if isZero(tangent) {
			tangent = Point{1, 0}
			controls = n - 1
		} else {
			tangent = setLength(tangent.X, tangent.Y, 1)
		}
		for k := 0; ; k++ {
			pts[k].X += mul(tangent.X, capOutset)
			pts[k].Y += mul(tangent.Y, capOutset)
			controls++
			if controls >= n {
				break
			}
		}
	}
	if next == 255 || next == Move || next == Close {
		ci, controls := n-1, n-1
		var tangent Point
		for {
			ci--
			tangent = Point{pts[n-1].X - pts[ci].X, pts[n-1].Y - pts[ci].Y}
			if !isZero(tangent) {
				break
			}
			controls--
			if controls <= 0 {
				break
			}
		}
		if isZero(tangent) {
			tangent = Point{-1, 0}
			controls = n - 1
		} else {
			tangent = setLength(tangent.X, tangent.Y, 1)
		}
		for k := n - 1; ; k-- {
			pts[k].X += mul(tangent.X, capOutset)
			pts[k].Y += mul(tangent.Y, capOutset)
			controls++
			if controls >= n {
				break
			}
		}
	}
}

func computeIntQuadDist(p []Point) uint32 {
	dx := abs(mul(p[0].X+p[2].X, 0.5) - p[1].X)
	dy := abs(mul(p[0].Y+p[2].Y, 0.5) - p[1].Y)
	idx := uint32(floatSat2int(float32(math.Ceil(float64(dx)))))
	idy := uint32(floatSat2int(float32(math.Ceil(float64(dy)))))
	if idx > idy {
		return idx + idy>>1
	}
	return idy + idx>>1
}

func computeQuadLevel(p []Point) int {
	level := int(33-clz32(computeIntQuadDist(p))) >> 1
	return min(level, maxQuadSubdivideLevel)
}

func ptsBounds(p []Point) rectF {
	r := rectF{p[0].X, p[0].Y, p[0].X, p[0].Y}
	for _, q := range p[1:] {
		r.l, r.r = min(r.l, q.X), max(r.r, q.X)
		r.t, r.b = min(r.t, q.Y), max(r.b, q.Y)
	}
	return r
}

func geometricOverlap(a, b rectF) bool {
	return a.l < b.r && b.l < a.r && a.t < b.b && b.t < a.b
}

func geometricContains(outer, inner rectF) bool {
	return inner.r <= outer.r && inner.l >= outer.l && inner.b <= outer.b && inner.t >= outer.t
}

// cullSegment is hairquad's and haircubic's test of a segment's bounds:
// skip it, or draw it unclipped when it is well inside.
func cullSegment(p []Point, clip *irect, inset, outset *rectF) (*irect, bool) {
	if inset == nil {
		return clip, true
	}
	b := ptsBounds(p)
	if !geometricOverlap(*outset, b) {
		return clip, false
	}
	if geometricContains(*inset, b) {
		return nil, true
	}
	return clip, true
}

func (f *Filler) hairQuadClipped(p []Point, clip *irect, inset, outset *rectF, level int) {
	clip, ok := cullSegment(p, clip, inset, outset)
	if !ok {
		return
	}
	// SkQuadCoeff, evaluated as (A t + B) t + C.
	ax, ay := p[2].X-(p[1].X+p[1].X)+p[0].X, p[2].Y-(p[1].Y+p[1].Y)+p[0].Y
	bx, by := (p[1].X-p[0].X)+(p[1].X-p[0].X), (p[1].Y-p[0].Y)+(p[1].Y-p[0].Y)
	cx, cy := p[0].X, p[0].Y
	lines := 1 << level
	dt := 1 / float32(lines)
	tmp := f.hairPts[:lines+1]
	tmp[0] = p[0]
	t := float32(0)
	for i := 1; i < lines; i++ {
		t += dt
		tmp[i] = Point{mul(mul(ax, t)+bx, t) + cx, mul(mul(ay, t)+by, t) + cy}
	}
	tmp[lines] = p[2]
	f.hairLines(tmp, clip)
}

func computeCubicSegs(p []Point) int {
	p13x := mul(1.0/3, p[3].X) + mul(2.0/3, p[0].X)
	p13y := mul(1.0/3, p[3].Y) + mul(2.0/3, p[0].Y)
	p23x := mul(1.0/3, p[0].X) + mul(2.0/3, p[3].X)
	p23y := mul(1.0/3, p[0].Y) + mul(2.0/3, p[3].Y)
	diff := max(max(abs(p[1].X-p13x), abs(p[2].X-p23x)), max(abs(p[1].Y-p13y), abs(p[2].Y-p23y)))
	tol := float32(1.0 / 8)
	for i := range maxCubicSubdivideLevel {
		if diff < tol {
			return 1 << i
		}
		tol = mul(tol, 4)
	}
	return 1 << maxCubicSubdivideLevel
}

func lt90(p0, pivot, p2 Point) bool {
	return mul(p0.X-pivot.X, p2.X-pivot.X)+mul(p0.Y-pivot.Y, p2.Y-pivot.Y) >= 0
}

func (f *Filler) hairCubic(p []Point, clip *irect) {
	lines := computeCubicSegs(p)
	if lines == 1 {
		seg := [2]Point{p[0], p[3]}
		f.hairLines(seg[:], clip)
		return
	}
	// SkCubicCoeff, evaluated as ((A t + B) t + C) t + D.
	coeff := func(p0, p1, p2, p3 float32) (a, b, c float32) {
		a = p3 + mul(3, p1-p2) - p0
		b = mul(3, p2-(p1+p1)+p0)
		c = mul(3, p1-p0)
		return
	}
	ax, bx, cx := coeff(p[0].X, p[1].X, p[2].X, p[3].X)
	ay, by, cy := coeff(p[0].Y, p[1].Y, p[2].Y, p[3].Y)
	dt := 1 / float32(lines)
	tmp := f.hairPts[:lines+1]
	tmp[0] = p[0]
	t := float32(0)
	for i := 1; i < lines; i++ {
		t += dt
		q := Point{mul(mul(mul(ax, t)+bx, t)+cx, t) + p[0].X, mul(mul(mul(ay, t)+by, t)+cy, t) + p[0].Y}
		if !isFinite32(q.X) || !isFinite32(q.Y) {
			return
		}
		tmp[i] = q
	}
	tmp[lines] = p[3]
	f.hairLines(tmp, clip)
}

func (f *Filler) hairCubicClipped(p []Point, clip *irect, inset, outset *rectF) {
	clip, ok := cullSegment(p, clip, inset, outset)
	if !ok {
		return
	}
	if lt90(p[1], p[0], p[3]) && lt90(p[2], p[0], p[3]) && lt90(p[1], p[3], p[0]) && lt90(p[2], p[3], p[0]) {
		f.hairCubic(p, clip)
		return
	}
	var tmp [13]Point
	n := chopCubicAtMaxCurvature(p, &tmp)
	for i := range n {
		f.hairCubic(tmp[3*i:3*i+4], clip)
	}
}

// chopCubicAtMaxCurvature matches SkChopCubicAtMaxCurvature: p cut where its
// curvature peaks inside (0, 1), and the count of cubics in dst.
func chopCubicAtMaxCurvature(p []Point, dst *[13]Point) int {
	var roots, ts [3]float32
	n := 0
	for _, r := range roots[:findCubicMaxCurvature(p, &roots)] {
		if 0 < r && r < 1 {
			ts[n] = r
			n++
		}
	}
	if n == 0 {
		copy(dst[:4], p[:4])
		return 1
	}
	// SkChopCubicAt with several t: two at a time, each pair rescaled to
	// what remains of the curve.
	src, out := p, dst[:]
	i := 0
	for ; i < n-1; i += 2 {
		t0, t1 := ts[i], ts[i+1]
		if i != 0 {
			last := ts[i-1]
			t0 = pinf((t0-last)/(1-last), 0, 1)
			t1 = pinf((t1-last)/(1-last), 0, 1)
		}
		chopCubicAt2(src, out, t0, t1)
		src, out = out[6:], out[6:]
	}
	if i < n {
		t := ts[i]
		if i != 0 {
			last := ts[i-1]
			t = pinf((t-last)/(1-last), 0, 1)
		}
		chopCubicAt(src, out, t)
	}
	return n + 1
}

var fixedLineBounds = rectF{-32767, -32767, 32767, 32767}

// intersectLine matches SkLineClipper::IntersectLine.
func intersectLine(src [2]Point, clip rectF) ([2]Point, bool) {
	b := rectF{min(src[0].X, src[1].X), min(src[0].Y, src[1].Y), max(src[0].X, src[1].X), max(src[0].Y, src[1].Y)}
	if clip.l <= b.l && clip.t <= b.t && clip.r >= b.r && clip.b >= b.b {
		return src, true
	}
	nestedLT := func(a, b, dim float32) bool { return a <= b && (a < b || dim > 0) }
	if nestedLT(b.r, clip.l, b.r-b.l) || nestedLT(clip.r, b.l, b.r-b.l) ||
		nestedLT(b.b, clip.t, b.b-b.t) || nestedLT(clip.b, b.t, b.b-b.t) {
		return src, false
	}
	i0, i1 := 0, 1
	if !(src[0].Y < src[1].Y) {
		i0, i1 = 1, 0
	}
	tmp := src
	if tmp[i0].Y < clip.t {
		tmp[i0] = Point{sectWithHorizontal(&src, clip.t), clip.t}
	}
	if tmp[i1].Y > clip.b {
		tmp[i1] = Point{sectWithHorizontal(&src, clip.b), clip.b}
	}
	i0, i1 = 0, 1
	if !(tmp[0].X < tmp[1].X) {
		i0, i1 = 1, 0
	}
	if tmp[i1].X <= clip.l || tmp[i0].X >= clip.r {
		if tmp[0].X != tmp[1].X || tmp[0].X < clip.l || tmp[0].X > clip.r {
			return src, false
		}
	}
	if tmp[i0].X < clip.l {
		tmp[i0] = Point{clip.l, sectWithVertical(&tmp, clip.l)}
	}
	if tmp[i1].X > clip.r {
		tmp[i1] = Point{clip.r, sectWithVertical(&tmp, clip.r)}
	}
	return tmp, true
}

func toFDot6(x float32) int32 { return int32(mul(x, 64)) }

// hairLines matches SkScan::AntiHairLineRgn over the polyline pts, clip a
// rectangular region or nil.
func (f *Filler) hairLines(pts []Point, clip *irect) {
	var cb rectF
	if clip != nil {
		cb = rectF{float32(clip.l) - 1, float32(clip.t) - 1, float32(clip.r) + 1, float32(clip.b) + 1}
	}
	for i := 0; i+1 < len(pts); i++ {
		seg, ok := intersectLine([2]Point{pts[i], pts[i+1]}, fixedLineBounds)
		if !ok {
			continue
		}
		if clip != nil {
			if seg, ok = intersectLine(seg, cb); !ok {
				continue
			}
		}
		x0, y0 := toFDot6(seg[0].X), toFDot6(seg[0].Y)
		x1, y1 := toFDot6(seg[1].X), toFDot6(seg[1].Y)
		if clip != nil {
			ir := irect{min(x0, x1)>>6 - 1, min(y0, y1)>>6 - 1, (max(x0, x1)+63)>>6 + 1, (max(y0, y1)+63)>>6 + 1}
			if !intersectsI(*clip, ir) {
				continue
			}
			if !containsI(*clip, ir) {
				r := irect{max(clip.l, ir.l), max(clip.t, ir.t), min(clip.r, ir.r), min(clip.b, ir.b)}
				f.antiHairline(x0, y0, x1, y1, &r)
				continue
			}
		}
		f.antiHairline(x0, y0, x1, y1, nil)
	}
}

func fd6Frac(x int32) int32 { return x & 63 }

func partialPixelCoverage(pos int32) int32 { return fd6Frac(pos-1) + 1 }

func scaleAlphaByCoverage(v, coverage int32) uint8 { return uint8((v * coverage) >> 6) }

func hairAlpha(f int32) int32 { return (f >> 8) & 0xFF }

// The four hairline blitters of SkScan_Antihair.cpp.
const (
	hairHLine = iota
	hairHorish
	hairVLine
	hairVertish
)

func (f *Filler) hairCap(kind int, x, fy, slope, coverage int32) int32 {
	b := &f.hb
	fy += fixedHalf
	lo := fy >> 16
	a := hairAlpha(fy)
	switch kind {
	case hairHLine:
		b.hline(x, lo, 1, scaleAlphaByCoverage(a, coverage))
		b.hline(x, lo-1, 1, scaleAlphaByCoverage(255-a, coverage))
		return fy - fixedHalf
	case hairHorish:
		b.px(x, lo-1, scaleAlphaByCoverage(255-a, coverage))
		b.px(x, lo, scaleAlphaByCoverage(a, coverage))
		return fy + slope - fixedHalf
	case hairVLine:
		b.vline(lo, x, 1, scaleAlphaByCoverage(a, coverage))
		b.vline(lo-1, x, 1, scaleAlphaByCoverage(255-a, coverage))
		return fy - fixedHalf
	}
	b.px(lo-1, x, scaleAlphaByCoverage(255-a, coverage))
	b.px(lo, x, scaleAlphaByCoverage(a, coverage))
	return fy + slope - fixedHalf
}

func (f *Filler) hairLine(kind int, x, stop, fy, slope int32) int32 {
	b := &f.hb
	fy += fixedHalf
	switch kind {
	case hairHLine, hairVLine:
		lo := fy >> 16
		a := hairAlpha(fy)
		if kind == hairHLine {
			b.hline(x, lo, stop-x, uint8(a))
			b.hline(x, lo-1, stop-x, uint8(255-a))
		} else {
			b.vline(lo, x, stop-x, uint8(a))
			b.vline(lo-1, x, stop-x, uint8(255-a))
		}
		return fy - fixedHalf
	}
	for ; x < stop; x++ {
		lo := fy >> 16
		a := hairAlpha(fy)
		if kind == hairHorish {
			b.px(x, lo-1, uint8(255-a))
			b.px(x, lo, uint8(a))
		} else {
			b.px(lo-1, x, uint8(255-a))
			b.px(lo, x, uint8(a))
		}
		fy += slope
	}
	return fy - fixedHalf
}

func anyBadInts(a, b, c, d int32) bool {
	return (a&-a|b&-b|c&-c|d&-d)>>31 != 0
}

// antiHairline matches Skia's do_anti_hairline, in 26.6 fixed point.
func (f *Filler) antiHairline(x0, y0, x1, y1 int32, clip *irect) {
	if anyBadInts(x0, y0, x1, y1) {
		return
	}
	if abs32(x1-x0) > 511<<6 || abs32(y1-y0) > 511<<6 {
		hx, hy := x0>>1+x1>>1, y0>>1+y1>>1
		f.antiHairline(x0, y0, hx, hy, clip)
		f.antiHairline(hx, hy, x1, y1, clip)
		return
	}
	var startCov, stopCov, istart, istop, fstart, slope int32
	var kind int
	if abs32(x1-x0) > abs32(y1-y0) {
		if x0 > x1 {
			x0, x1, y0, y1 = x1, x0, y1, y0
		}
		istart, istop = x0>>6, (x1+63)>>6
		if y0 == y1 {
			slope, kind, fstart = 0, hairHLine, fdot6ToFixed(y0)
		} else {
			slope = leftShift(y1-y0, 16) / (x1 - x0)
			fstart = fdot6ToFixed(y0) + (slope*(32-fd6Frac(x0))+32)>>6
			kind = hairHorish
		}
		if istop-istart == 1 {
			startCov, stopCov = x1-x0, 0
		} else {
			startCov, stopCov = 64-fd6Frac(x0), fd6Frac(x1)
		}
		if clip != nil {
			if istart >= clip.r || istop <= clip.l {
				return
			}
			if istart < clip.l {
				fstart += slope * (clip.l - istart)
				istart = clip.l
				startCov = 64
				if istop-istart == 1 {
					startCov, stopCov = partialPixelCoverage(x1), 0
				}
			}
			if istop > clip.r {
				istop, stopCov = clip.r, 0
			}
			if istart == istop {
				return
			}
			var top, bottom int32
			if slope >= 0 {
				top = (fstart - fixedHalf) >> 16
				bottom = fixedCeilToInt(fstart + (istop-istart-1)*slope + fixedHalf)
			} else {
				bottom = fixedCeilToInt(fstart + fixedHalf)
				top = (fstart + (istop-istart-1)*slope - fixedHalf) >> 16
			}
			top--
			bottom++
			if top >= clip.b || bottom <= clip.t {
				return
			}
			if clip.t <= top && clip.b >= bottom {
				clip = nil
			}
		}
	} else {
		if y0 > y1 {
			x0, x1, y0, y1 = x1, x0, y1, y0
		}
		istart, istop = y0>>6, (y1+63)>>6
		if x0 == x1 {
			if y0 == y1 {
				return
			}
			slope, kind, fstart = 0, hairVLine, fdot6ToFixed(x0)
		} else {
			slope = leftShift(x1-x0, 16) / (y1 - y0)
			fstart = fdot6ToFixed(x0) + (slope*(32-fd6Frac(y0))+32)>>6
			kind = hairVertish
		}
		if istop-istart == 1 {
			startCov, stopCov = y1-y0, 0
		} else {
			startCov, stopCov = 64-fd6Frac(y0), fd6Frac(y1)
		}
		if clip != nil {
			if istart >= clip.b || istop <= clip.t {
				return
			}
			if istart < clip.t {
				fstart += slope * (clip.t - istart)
				istart = clip.t
				startCov = 64
				if istop-istart == 1 {
					startCov, stopCov = partialPixelCoverage(y1), 0
				}
			}
			if istop > clip.b {
				istop, stopCov = clip.b, 0
			}
			if istart == istop {
				return
			}
			var left, right int32
			if slope >= 0 {
				left = (fstart - fixedHalf) >> 16
				right = fixedCeilToInt(fstart + (istop-istart-1)*slope + fixedHalf)
			} else {
				right = fixedCeilToInt(fstart + fixedHalf)
				left = (fstart + (istop-istart-1)*slope - fixedHalf) >> 16
			}
			left--
			right++
			if left >= clip.r || right <= clip.l {
				return
			}
			if clip.l <= left && clip.r >= right {
				clip = nil
			}
		}
	}
	f.hb.clipped = clip != nil
	if clip != nil {
		f.hb.clip = *clip
	}
	fstart = f.hairCap(kind, istart, fstart, slope, startCov)
	istart++
	full := istop - istart
	if stopCov > 0 {
		full--
	}
	if full > 0 {
		fstart = f.hairLine(kind, istart, istart+full, fstart, slope)
	}
	if stopCov > 0 {
		f.hairCap(kind, istop-1, fstart, slope, stopCov)
	}
}
