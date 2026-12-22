package layout

import (
	"cmp"
	"encoding/binary"
	"math"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// SVG geometry is kept in user units twice: as Skia's path holds it, in
// e.svgCurve, which is filled and stroked as Skia fills and strokes it,
// and flattened to polylines, in e.svgPts with one svgSub per subpath, for
// bounds, dashes and markers.

// svgSub is the subpath e.svgPts[lo:hi].
type svgSub struct {
	lo, hi int32
	closed bool
}

// Limits on one shape: the points it is flattened to, a curve's segments,
// the mask it rasterizes into in pixels, and the rasterizer's work.
const (
	svgMaxPoints   = 1 << 16
	svgMaxSegments = 128
	svgMaxArea     = 1 << 22
	svgMaxWork     = 1 << 24
	// A mask painted in a color from svgBandArea pixels is kept in bands
	// of about svgBandRows rows, each cut to the rows and columns it
	// covers.
	svgBandArea = 1 << 14
	svgBandRows = 16
	svgMaxBands = 1024
)

// svgPathStart starts a shape, its curves flattened to within tol user
// units.
// svgSeg is a segment of a shape as Skia's path keeps it, which Skia's
// rasterizer fills: a move, a line, a quadratic, cubic or conic of weight
// w (the points it takes after the pen's), or a close.
type svgSeg struct {
	kind uint8
	p    [3]font.Point
	w    float32
}

const (
	segMove = iota
	segLine
	segQuad
	segCubic
	segConic
	segClose
)

func (e *engine) svgPathStart(tol float32) {
	e.svgPts.Truncate(0)
	e.svgSubs.Truncate(0)
	e.svgCurve.Truncate(0)
	e.svgCurveOK = true
	e.svgTol = tol
}

// svgRecord adds a segment to e.svgCurve, first, if the shape's last
// subpath is closed, a move to its start, where the segment begins.
func (e *engine) svgRecord(s svgSeg) {
	if !e.svgCurveOK {
		return
	}
	if s.kind != segMove && s.kind != segClose && e.svgSubs.Len() > 0 && e.svgSubs.Last().closed {
		e.svgRecord(svgSeg{kind: segMove, p: [3]font.Point{*e.svgPts.At(int(e.svgSubs.Last().lo))}})
	}
	if e.svgCurve.Len() >= svgMaxPoints {
		e.svgCurveOK = false
		return
	}
	e.svgCurve.Push(s)
}

func (e *engine) svgMove(p font.Point) {
	e.svgMark(segMove, p, font.Point{}, font.Point{})
	e.svgRecord(svgSeg{kind: segMove, p: [3]font.Point{p}})
	e.svgMoveFlat(p)
}

func (e *engine) svgMoveFlat(p font.Point) {
	if e.svgPts.Len() >= svgMaxPoints {
		return
	}
	n := int32(e.svgPts.Len())
	e.svgSubs.Push(svgSub{lo: n, hi: n + 1})
	e.svgPts.Push(p)
}

func (e *engine) svgLine(p font.Point) {
	if e.svgSubs.Len() == 0 {
		e.svgMove(p)
		return
	}
	e.svgMark(segLine, p, font.Point{}, font.Point{})
	e.svgRecord(svgSeg{kind: segLine, p: [3]font.Point{p}})
	e.svgLineFlat(p)
}

// svgLineFlat adds a point to the flattened shape alone.
func (e *engine) svgLineFlat(p font.Point) {
	if e.svgSubs.Len() == 0 {
		e.svgMoveFlat(p)
		return
	}
	if s := e.svgSubs.Last(); s.closed {
		e.svgMoveFlat(*e.svgPts.At(int(s.lo)))
	}
	if e.svgPts.Len() >= svgMaxPoints {
		return
	}
	e.svgPts.Push(p)
	e.svgSubs.Last().hi++
}

func (e *engine) svgClose() {
	if e.svgSubs.Len() > 0 {
		e.svgMark(segClose, font.Point{}, font.Point{}, font.Point{})
		e.svgRecord(svgSeg{kind: segClose})
		e.svgSubs.Last().closed = true
	}
}

// svgStartAt makes sure the shape has a subpath, starting at p if not.
func (e *engine) svgStartAt(p font.Point) {
	if e.svgSubs.Len() == 0 {
		e.svgMove(p)
	}
}

// svgCubic adds the cubic Bézier curve from p0 through controls c1 and c2
// to p3.
func (e *engine) svgCubic(p0, c1, c2, p3 font.Point) {
	e.svgStartAt(p0)
	e.svgCurveMark(p0, c1, c2, p3)
	e.svgRecord(svgSeg{kind: segCubic, p: [3]font.Point{c1, c2, p3}})
	e.svgCubicFlat(p0, c1, c2, p3)
}

func (e *engine) svgCubicFlat(p0, c1, c2, p3 font.Point) {
	ax, ay := p0.X-2*c1.X+c2.X, p0.Y-2*c1.Y+c2.Y
	bx, by := c1.X-2*c2.X+p3.X, c1.Y-2*c2.Y+p3.Y
	dd := math.Sqrt(float64(max(mul(ax, ax)+mul(ay, ay), mul(bx, bx)+mul(by, by))))
	n := svgSegments(math.Sqrt(0.75 * dd / float64(e.svgTol)))
	for i := 1; i < n; i++ {
		t := float32(i) / float32(n)
		u := 1 - t
		k0, k1, k2, k3 := mul(mul(u, u), u), mul(mul(3*u, u), t), mul(mul(3*u, t), t), mul(mul(t, t), t)
		e.svgLineFlat(font.Point{
			X: mul(k0, p0.X) + mul(k1, c1.X) + mul(k2, c2.X) + mul(k3, p3.X),
			Y: mul(k0, p0.Y) + mul(k1, c1.Y) + mul(k2, c2.Y) + mul(k3, p3.Y),
		})
	}
	e.svgLineFlat(p3)
}

// svgQuad adds the quadratic Bézier curve from p0 through control c to p1.
func (e *engine) svgQuad(p0, c, p1 font.Point) {
	e.svgStartAt(p0)
	e.svgCurveMark(p0, c, c, p1)
	e.svgRecord(svgSeg{kind: segQuad, p: [3]font.Point{c, p1}})
	e.svgCubicFlat(p0, font.Point{X: p0.X + 2*(c.X-p0.X)/3, Y: p0.Y + 2*(c.Y-p0.Y)/3},
		font.Point{X: p1.X + 2*(c.X-p1.X)/3, Y: p1.Y + 2*(c.Y-p1.Y)/3}, p1)
}

// svgConicSeg records the conic from the pen through control c to p1 of
// weight w; the caller flattens it.
func (e *engine) svgConicSeg(c, p1 font.Point, w float32) {
	e.svgRecord(svgSeg{kind: segConic, p: [3]font.Point{c, p1}, w: w})
}

// svgSegments is n segments rounded up, within limits; 1 for NaN.
func svgSegments(n float64) int {
	if !(n >= 1) {
		return 1
	}
	return int(min(math.Ceil(n), svgMaxSegments))
}

// svgArc adds an elliptical arc from p0 to p1 as the path data A command
// gives it (SVG 2 appendix B.2.4).
func (e *engine) svgArc(p0 font.Point, rx, ry, rot float32, large, sweep bool, p1 font.Point) {
	if p0 == p1 {
		return
	}
	if rx == 0 || ry == 0 {
		e.svgLine(p1)
		return
	}
	e.svgStartAt(p0)
	e.svgArcConics(p0, rx, ry, rot, large, sweep, p1)
	x1, y1, x2, y2 := float64(p0.X), float64(p0.Y), float64(p1.X), float64(p1.Y)
	a, b := math.Abs(float64(rx)), math.Abs(float64(ry))
	sin, cos := math.Sincos(float64(rot) * math.Pi / 180)
	dx, dy := (x1-x2)/2, (y1-y2)/2
	xp, yp := mul64(cos, dx)+mul64(sin, dy), mul64(-sin, dx)+mul64(cos, dy)
	if l := mul64(xp, xp)/mul64(a, a) + mul64(yp, yp)/mul64(b, b); l > 1 {
		a, b = a*math.Sqrt(l), b*math.Sqrt(l)
	}
	a2, b2, x2p, y2p := mul64(a, a), mul64(b, b), mul64(xp, xp), mul64(yp, yp)
	num := mul64(a2, b2) - mul64(a2, y2p) - mul64(b2, x2p)
	den := mul64(a2, y2p) + mul64(b2, x2p)
	k := math.Sqrt(max(num/den, 0))
	if large == sweep {
		k = -k
	}
	cxp, cyp := k*a*yp/b, -k*b*xp/a
	cx, cy := mul64(cos, cxp)-mul64(sin, cyp)+(x1+x2)/2, mul64(sin, cxp)+mul64(cos, cyp)+(y1+y2)/2
	angle := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(mul64(ux, vy)-mul64(uy, vx), mul64(ux, vx)+mul64(uy, vy))
	}
	t0 := angle(1, 0, (xp-cxp)/a, (yp-cyp)/b)
	dt := angle((xp-cxp)/a, (yp-cyp)/b, (-xp-cxp)/a, (-yp-cyp)/b)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	if e.svgMarking {
		tan := func(t float64) font.Point {
			s, c := math.Sincos(t)
			dx, dy := -mul64(mul64(a, cos), s)-mul64(mul64(b, sin), c), mul64(mul64(b, cos), c)-mul64(mul64(a, sin), s)
			if dt < 0 {
				dx, dy = -dx, -dy
			}
			return font.Point{X: float32(dx), Y: float32(dy)}
		}
		e.svgMark(segCubic, p1, tan(t0), tan(t0+dt))
	}
	r := max(a, b)
	step := 2 * math.Acos(max(1-float64(e.svgTol)/r, -1))
	n := svgSegments(math.Abs(dt) / step)
	for i := 1; i < n; i++ {
		s, c := math.Sincos(t0 + mul64(dt, float64(i))/float64(n))
		e.svgLineFlat(font.Point{X: float32(cx + mul64(mul64(a, cos), c) - mul64(mul64(b, sin), s)),
			Y: float32(cy + mul64(mul64(a, sin), c) + mul64(mul64(b, cos), s))})
	}
	e.svgLineFlat(p1)
}

// svgRoundRect adds the rectangle (x, y, w, h) with corners rx by ry as a
// closed subpath.
func (e *engine) svgRoundRect(x, y, w, h, rx, ry float32) {
	if rx <= 0 || ry <= 0 {
		e.svgMove(font.Point{X: x, Y: y})
		e.svgLine(font.Point{X: x + w, Y: y})
		e.svgLine(font.Point{X: x + w, Y: y + h})
		e.svgLine(font.Point{X: x, Y: y + h})
		e.svgClose()
		return
	}
	// Skia adds the corners as conics, which the flattened shape takes as
	// cubics.
	const k = 0.5522847
	kx, ky := mul(rx, k), mul(ry, k)
	pt := func(px, py float32) font.Point { return font.Point{X: px, Y: py} }
	e.svgMove(pt(x+rx, y))
	e.svgLine(pt(x+w-rx, y))
	e.svgConicSeg(pt(x+w, y), pt(x+w, y+ry), conicWeight)
	e.svgCubicFlat(pt(x+w-rx, y), pt(x+w-rx+kx, y), pt(x+w, y+ry-ky), pt(x+w, y+ry))
	e.svgLine(pt(x+w, y+h-ry))
	e.svgConicSeg(pt(x+w, y+h), pt(x+w-rx, y+h), conicWeight)
	e.svgCubicFlat(pt(x+w, y+h-ry), pt(x+w, y+h-ry+ky), pt(x+w-rx+kx, y+h), pt(x+w-rx, y+h))
	e.svgLine(pt(x+rx, y+h))
	e.svgConicSeg(pt(x, y+h), pt(x, y+h-ry), conicWeight)
	e.svgCubicFlat(pt(x+rx, y+h), pt(x+rx-kx, y+h), pt(x, y+h-ry+ky), pt(x, y+h-ry))
	e.svgLine(pt(x, y+ry))
	e.svgConicSeg(pt(x, y), pt(x+rx, y), conicWeight)
	e.svgCubicFlat(pt(x, y+ry), pt(x, y+ry-ky), pt(x+rx-kx, y), pt(x+rx, y))
	e.svgClose()
}

// svgEllipse adds the ellipse around (cx, cy) with radii rx and ry as a
// closed subpath from its rightmost point, clockwise.
func (e *engine) svgEllipse(cx, cy, rx, ry float32) {
	const k = 0.5522847
	kx, ky := mul(rx, k), mul(ry, k)
	pt := func(px, py float32) font.Point { return font.Point{X: px, Y: py} }
	e.svgMove(pt(cx+rx, cy))
	e.svgConicSeg(pt(cx+rx, cy+ry), pt(cx, cy+ry), conicWeight)
	e.svgCubicFlat(pt(cx+rx, cy), pt(cx+rx, cy+ky), pt(cx+kx, cy+ry), pt(cx, cy+ry))
	e.svgConicSeg(pt(cx-rx, cy+ry), pt(cx-rx, cy), conicWeight)
	e.svgCubicFlat(pt(cx, cy+ry), pt(cx-kx, cy+ry), pt(cx-rx, cy+ky), pt(cx-rx, cy))
	e.svgConicSeg(pt(cx-rx, cy-ry), pt(cx, cy-ry), conicWeight)
	e.svgCubicFlat(pt(cx-rx, cy), pt(cx-rx, cy-ky), pt(cx-kx, cy-ry), pt(cx, cy-ry))
	e.svgConicSeg(pt(cx+rx, cy-ry), pt(cx+rx, cy), conicWeight)
	e.svgCubicFlat(pt(cx, cy-ry), pt(cx+kx, cy-ry), pt(cx+rx, cy-ky), pt(cx+rx, cy))
	e.svgClose()
}

// svgPoints adds a polyline's points attribute: pairs of numbers, an odd
// one out ignored, up to the first error.
func (e *engine) svgPoints(v []byte) {
	k := 0
	for first := true; ; first = false {
		k = svgSkip(v, k)
		x, m, ok := style.Number(v[k:])
		if !ok {
			return
		}
		k = svgSkip(v, k+m)
		y, m, ok := style.Number(v[k:])
		if !ok {
			return
		}
		k += m
		p := font.Point{X: svgClamp(x), Y: svgClamp(y)}
		if first {
			e.svgMove(p)
		} else {
			e.svgLine(p)
		}
	}
}

func svgClamp(f float64) float32 { return float32(max(min(f, 1e7), -1e7)) }

// svgPathData adds path data, up to its first error.
func (e *engine) svgPathData(v []byte) {
	var cur, start, ctrl font.Point
	var cmd, prev byte
	k := 0
	num := func() (float32, bool) {
		k = svgSkip(v, k)
		f, m, ok := style.Number(v[k:])
		k += m
		return svgClamp(f), ok
	}
	flag := func() (bool, bool) {
		k = svgSkip(v, k)
		if k < len(v) && (v[k] == '0' || v[k] == '1') {
			k++
			return v[k-1] == '1', true
		}
		return false, false
	}
	q := e.svgQuery
	for {
		k = svgSkip(v, k)
		if k == len(v) || q != nil && q.done {
			return
		}
		if c := v[k]; c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			cmd = c
			k++
		} else if cmd == 0 {
			return
		}
		lower := cmd | 0x20
		if lower != 'm' && e.svgSubs.Len() == 0 {
			return
		}
		rel := cmd >= 'a'
		at := func(x, y float32) font.Point {
			if rel {
				return font.Point{X: cur.X + x, Y: cur.Y + y}
			}
			return font.Point{X: x, Y: y}
		}
		reflect := func(kinds string) font.Point {
			for i := range len(kinds) {
				if prev == kinds[i] {
					return font.Point{X: 2*cur.X - ctrl.X, Y: 2*cur.Y - ctrl.Y}
				}
			}
			return cur
		}
		var ok bool
		switch lower {
		case 'z':
			e.svgClose()
			if q != nil {
				q.close()
			}
			cur, cmd = start, 0
		case 'm':
			var x, y float32
			if x, ok = num(); ok {
				if y, ok = num(); ok {
					cur = at(x, y)
					start = cur
					e.svgMove(cur)
					if q != nil {
						q.move(cur)
					}
					cmd = cmd - 'm' + 'l'
				}
			}
		case 'l':
			var x, y float32
			if x, ok = num(); ok {
				if y, ok = num(); ok {
					cur = at(x, y)
					e.svgLine(cur)
					if q != nil {
						q.line(cur)
					}
				}
			}
		case 'h':
			var x float32
			if x, ok = num(); ok {
				if rel {
					x += cur.X
				}
				cur.X = x
				e.svgLine(cur)
				if q != nil {
					q.line(cur)
				}
			}
		case 'v':
			var y float32
			if y, ok = num(); ok {
				if rel {
					y += cur.Y
				}
				cur.Y = y
				e.svgLine(cur)
				if q != nil {
					q.line(cur)
				}
			}
		case 'c', 's', 'q', 't':
			var a [6]float32
			n := 4
			switch lower {
			case 'c':
				n = 6
			case 't':
				n = 2
			}
			ok = true
			for i := 0; i < n && ok; i++ {
				a[i], ok = num()
			}
			if !ok {
				break
			}
			var p, c1, c2 font.Point
			switch lower {
			case 'c':
				c1, c2, p = at(a[0], a[1]), at(a[2], a[3]), at(a[4], a[5])
			case 's':
				c1, c2, p = reflect("cs"), at(a[0], a[1]), at(a[2], a[3])
			case 'q':
				c1, p = at(a[0], a[1]), at(a[2], a[3])
			case 't':
				c1, p = reflect("qt"), at(a[0], a[1])
			}
			if lower == 'q' || lower == 't' {
				e.svgQuad(cur, c1, p)
				if q != nil {
					q.quad(cur, c1, p)
				}
				ctrl = c1
			} else {
				e.svgCubic(cur, c1, c2, p)
				if q != nil {
					q.cubic(c1, c2, p)
				}
				ctrl = c2
			}
			cur = p
		case 'a':
			var rx, ry, rot, x, y float32
			var large, sweep bool
			if rx, ok = num(); !ok {
				break
			}
			if ry, ok = num(); !ok {
				break
			}
			if rot, ok = num(); !ok {
				break
			}
			if large, ok = flag(); !ok {
				break
			}
			if sweep, ok = flag(); !ok {
				break
			}
			if x, ok = num(); !ok {
				break
			}
			if y, ok = num(); !ok {
				break
			}
			p := at(x, y)
			e.svgArc(cur, rx, ry, rot, large, sweep, p)
			if q != nil {
				q.arc(cur, rx, ry, rot, large, sweep, p)
			}
			cur = p
		default:
			return
		}
		if lower != 'z' && !ok {
			return
		}
		prev = lower
	}
}

// svgDraw fills and strokes the shape built since svgPathStart under
// transform t, in a viewport vw by vh user units.
func (e *engine) svgDraw(t svgXform, p svgPaint, vw, vh float32) {
	if e.svgGeom.on {
		for _, q := range e.svgPts.Slice() {
			q = t.apply(q)
			e.svgGeom.point(q.X, q.Y)
		}
	}
	fill := p.fill != 0 || p.fillServer != 0
	stroke := (p.stroke != 0 || p.strokeServer != 0) && p.width > 0
	if p.alpha <= 0 {
		if fill && e.svgHolds() {
			e.svgPaintMask(e.svgNone(), t, 0, 0, 0, 0, vw, vh, 256)
		}
		if stroke && e.svgHolds() {
			e.svgPaintMask(e.svgNone(), t, 0, 0, 0, 0, vw, vh, 256)
		}
		return
	}
	// Both masks are made before either is painted, as painting with a
	// pattern draws other shapes.
	e.shapeBox, e.shapeBoxOK = e.svgBBox()
	tmp := e.svgTmpArena()
	mark, r0 := tmp.Mark(), e.svgRefills.Len()
	defer e.svgTmpDone(mark, r0)
	var fm, sm svgMask
	e.svgBand = p.fillServer == 0
	if fill {
		if r, ok := e.svgPixelRect(t); ok && p.fillServer != 0 {
			fm = r
		} else if r, ok := e.svgAntiRect(t); ok {
			fm = r
		} else if fm = e.svgRaster(t, e.svgPts.Slice(), e.svgSubs.Slice(), p.flags&style.EvenOdd != 0); !fm.ok && e.svgHolds() {
			fm = e.svgNone()
		}
	}
	var so svgMask
	hair := uint32(256)
	e.svgBand = p.strokeServer == 0
	if stroke {
		sm, so, hair = e.svgStroke(p, t)
	}
	e.svgBand = false
	box, boxOK := e.shapeBox, e.shapeBoxOK
	if fill {
		e.svgPaintMask(fm, t, p.fill, p.fillServer, p.alpha, p.fillOpacity, vw, vh, 256)
	}
	if stroke {
		e.shapeBox, e.shapeBoxOK = box, boxOK
		e.svgPaintMask(sm, t, p.stroke, p.strokeServer, p.alpha, p.strokeOpacity, vw, vh, hair)
		e.svgPaintMask(so, t, p.stroke, p.strokeServer, p.alpha, p.strokeOpacity, vw, vh, hair)
	}
}

// svgMask is a coverage mask at (x, y), w×h with w its stride; ok if
// there is one.
type svgMask struct {
	ref        pagemem.Ref
	x, y, w, h int32
	ok         bool
	region     bool  // a clip without antialiasing, which Skia keeps as a region
	two        bool  // marks after the mask the pixels blitAntiH2 drew
	none       bool  // stands for one that covers nothing, as svgNone makes
	band       bool  // filled into svgTmp, for svgMaskColor to keep in bands
	lazy       bool  // a band one left unfilled, for lowering to fill
	rec        int32 // a lazy one's refill record's index, plus one
}

// svgHolds reports whether a fill or stroke of a shape that covers nothing
// keeps its place in the commands, as svgNone does: in an inline SVG,
// outside patterns and filters.
func (e *engine) svgHolds() bool {
	return e.svgRoot != 0 && e.svgPatterns == 0 && e.svgFilters == 0
}

// svgNone is the mask of a fill or stroke that covers nothing, as one cut
// into dashes of no length or drawn with no opacity: painted, it adds a
// command, and it keeps a record for retile where svgRasterPath would
// keep its mask, that draw nothing, so that the shape adds as many of
// each as when it covers pixels, for Flow.Redraw to draw it again in
// their place.
func (e *engine) svgNone() svgMask {
	if e.svgKeepsMask() {
		e.svgRefills.Push(svgRefill{})
	}
	return svgMask{ok: true, none: true, two: e.svgTwo()}
}

// svgTwo reports whether the masks svgRasterPath fills are followed by
// the marks of the pixels Skia's filler draws with blitAntiH2: it blends
// them as it alone does, but through a clip, whose blitter draws them as
// the others, as it does in a filter's region.
func (e *engine) svgTwo() bool {
	return !e.svgAliased && !e.svgClip.ok && e.svgFilters == 0
}

// svgKeepsMask reports whether svgRasterPath keeps the masks it fills for
// retile: those it fills for the page's tiles, or in a transformed box for
// lowering to fill again.
func (e *engine) svgKeepsMask() bool {
	c, plain := e.svgClip, e.tileOrigin(0, 0).plain
	return e.svgArena == e.frame && (!c.ok || c.region && !e.svgAliased && !plain) && !e.svgAliased &&
		(!plain || e.xformRec != 0 && e.svgPatterns == 0 && e.svgFilters == 0)
}

// svgPaintMask paints mask m with the paint server named by server, or
// else color c, at opacity alpha, and for a hairline the alpha scaled by
// hair/256.
func (e *engine) svgPaintMask(m svgMask, t svgXform, c uint32, server pagemem.Ref, alpha, op, vw, vh float32, hair uint32) {
	if !m.ok {
		return
	}
	if m.none {
		e.svgPaintNone(m)
		return
	}
	if hair < 256 {
		op = mul(op, float32(hair)/256)
	}
	if server != 0 {
		if n := e.svgServer(server); n != 0 && e.svgIsPattern(n) {
			e.svgPattern(n, t, alpha*op, m, vw, vh, false)
			return
		} else if n != 0 {
			g, solid := e.svgGradient(n, t, alpha*op, vw, vh, float32(m.x), float32(m.y))
			if g != 0 {
				f := e.frame.Alloc(uint32(unsafe.Sizeof(MaskFill{})), 4)
				*(*MaskFill)(e.mem.Ptr(f)) = MaskFill{Cov: m.ref, Grad: g}
				e.svgPainted(m, e.list.add(CmdMaskFill, m.x, m.y, m.w, m.h, 0, f))
				return
			}
			if solid != 0 {
				e.svgMaskColor(m, solid)
			}
			return
		}
	}
	if c = hairAlpha(svgAlpha(c, alpha), hair); c != 0 {
		e.svgMaskColor(m, c)
	} else if (m.ref != 0 || m.lazy) && e.svgHolds() {
		m.w, m.h = 0, 0
		e.svgPaintNone(m)
	}
}

// svgPaintNone adds the command that paints mask m, which covers nothing,
// in its place.
func (e *engine) svgPaintNone(m svgMask) {
	kind := CmdMask
	if m.two {
		kind = CmdMaskTwo
	}
	e.svgPainted(m, e.list.add(kind, m.x, m.y, 0, 0, 0, 0))
}

// hairAlpha is color c with its alpha scaled by hair/256 as Skia's
// modifyPaintForHairlines scales a thin stroke's.
func hairAlpha(c, hair uint32) uint32 {
	if hair >= 256 || c>>24 == 0 {
		return c
	}
	if a := (c >> 24) * hair >> 8; a != 0 {
		return c&0xffffff | a<<24
	}
	return 0
}

// svgHairline matches SkDraw's DrawTreatAAStrokeAsHairline: whether an
// anti-aliased stroke width wide under t is drawn as a hairline, and the
// scale, out of 256, of the alpha it is drawn with.
func svgHairline(width float32, t svgXform) (bool, uint32) {
	return Hairline(width, [4]float32{t.a, t.b, t.c, t.d})
}

// Hairline matches SkDraw's DrawTreatAAStrokeAsHairline for an anti-aliased
// stroke width wide under the linear part m (a, b, c, d) of a matrix:
// whether it is drawn as a hairline, and the scale, out of 256, of the
// alpha it is drawn with.
func Hairline(width float32, m [4]float32) (bool, uint32) {
	fastLen := func(x, y float32) float32 {
		x, y = abs32(x), abs32(y)
		if x < y {
			x, y = y, x
		}
		return x + y/2
	}
	l0 := fastLen(mul(width, m[0]), mul(width, m[1]))
	l1 := fastLen(mul(width, m[2]), mul(width, m[3]))
	if !(l0 <= 1 && l1 <= 1) {
		return false, 256
	}
	cov := float32(0.5 * (float64(l0) + float64(l1)))
	if cov == 1 {
		return true, 256
	}
	return true, uint32(int32(mul(cov, 256)))
}

// svgMaskColor paints mask m in color c.
func (e *engine) svgMaskColor(m svgMask, c uint32) {
	if m.ref == 0 && !m.lazy {
		e.rect(float32(m.x), float32(m.y), float32(m.w), float32(m.h), c)
		return
	}
	kind := CmdMask
	if m.two {
		kind = CmdMaskTwo
	}
	if m.band {
		e.svgBands(m, kind, c)
		return
	}
	e.svgPainted(m, e.list.add(kind, m.x, m.y, m.w, m.h, c, m.ref))
}

// svgTmpArena is the arena svgRasterPath fills masks into that
// svgMaskColor keeps in bands, which each shape gives back once painted:
// empty between shapes, so a copy of the engine may hold it.
func (e *engine) svgTmpArena() *pagemem.Arena {
	if e.svgTmp.Memory() == nil {
		e.svgTmp.Init(e.mem)
	}
	return &e.svgTmp
}

// svgTmpDone gives back what svgTmp took since mark, and drops the
// records of refills r0 on kept for masks in it that no command keeps.
func (e *engine) svgTmpDone(mark pagemem.Mark, r0 int) {
	rs := e.svgRefills.Slice()
	for i := r0; i < len(rs); i++ {
		if rs[i].tmp {
			rs[i] = svgRefill{}
		}
		if rs[i].overTmp {
			rs[i].over, rs[i].overTmp = 0, false
		}
	}
	e.svgTmp.Release(mark)
}

// svgBands paints mask m, in svgTmp, in color c as commands of kind: an
// empty one at its corner that the others move with, then as many as
// bands of svgBandRows rows of the viewport, or of the mask if larger,
// need, cut by cutBands and kept in the frame: mostly empty, as a thin
// line's box is, the mask would take far more. A band that covers nothing
// is an empty command, so that the shape, drawn again whatever its
// bounds, adds as many commands. A lazy mask's bands are left empty.
func (e *engine) svgBands(m svgMask, kind CmdKind, c uint32) {
	first := e.list.Cmds.Len()
	e.list.add(kind, m.x, m.y, 0, 0, c, 0)
	vy0, vy1 := m.y, m.y+m.h
	if cl := e.svgClipRect(); cl[1] <= vy0 && cl[3] >= vy1 && (cl[3]-cl[1])/svgBandRows <= svgMaxBands {
		vy0, vy1 = cl[1], cl[3]
	}
	for by := vy0; by < vy1; by += svgBandRows {
		e.list.add(kind, m.x, m.y, 0, 0, c, 0)
	}
	hi := e.list.Cmds.Len()
	if !m.lazy {
		n := m.w * m.h
		var marks []byte
		if m.two {
			marks = e.mem.Slice(m.ref+uint32(n), uint32(n))
		}
		e.cutBands(e.frame, e.list.Cmds.Slice()[first+1:hi], e.mem.Slice(m.ref, uint32(n)), marks, m.x, m.y, m.w, m.h)
	}
	br := e.addBandRun(uint32(first), uint32(hi), m)
	at := func(i int) {
		if br != nil {
			br.rec = int32(i + 1)
		}
	}
	if m.rec != 0 {
		r := e.svgRefills.At(int(m.rec - 1))
		r.tmp, r.cmd, r.bands = false, int32(first+1), int32(hi-first)
		at(int(m.rec - 1))
		return
	}
	for i := e.svgRefills.Len() - 1; i >= max(e.svgRefills.Len()-2, 0); i-- {
		r := e.svgRefills.At(i)
		if r.mask == m.ref && r.cmd == 0 && r.tmp {
			r.mask, r.tmp = 0, false
			r.cmd, r.bands = int32(first+1), int32(hi-first)
			at(i)
			return
		}
		if r.over == m.ref && r.overTmp {
			r.over, r.overTmp, r.overCmd = 0, false, int32(first+1)
			at(i)
			return
		}
	}
}

// cutBands cuts mask src, w×h at (x, y) with its marks if any, into the
// bands that paint it: each takes the next bandRows of the mask's rows,
// and is cut to the rows it covers and the columns they cover and a pixel
// either side and copied into frame, or emptied if it covers nothing.
func (e *engine) cutBands(frame *pagemem.Arena, bands []Cmd, src, marks []byte, x, y, w, h int32) {
	rows := bandRows(h, int32(len(bands)))
	for i := range bands {
		b := &bands[i]
		y0 := min(y+int32(i)*rows, y+h)
		y1 := min(y0+rows, y+h)
		t, u := y1, y0
		l, r := w, int32(0)
		for row := y0; row < y1; row++ {
			line := src[(row-y)*w : (row-y+1)*w]
			lo := int32(0)
			for lo+8 <= w && binary.LittleEndian.Uint64(line[lo:]) == 0 {
				lo += 8
			}
			for lo < w && line[lo] == 0 {
				lo++
			}
			if lo == w {
				continue
			}
			hi := w
			for hi-8 >= lo && binary.LittleEndian.Uint64(line[hi-8:]) == 0 {
				hi -= 8
			}
			for line[hi-1] == 0 {
				hi--
			}
			l, r = min(l, lo), max(r, hi)
			t, u = min(t, row), row+1
		}
		if l >= r {
			b.X, b.Y, b.W, b.H, b.Mask = x, y0, 0, 0, 0
			continue
		}
		l, r = max(l-1, 0), min(r+1, w)
		bw, bh := r-l, u-t
		k := bw * bh
		size := k
		if marks != nil {
			size = 2 * k
		}
		ref := frame.Alloc(uint32(size), 16)
		dst := e.mem.Slice(ref, uint32(size))
		for row := t; row < u; row++ {
			at, to := (row-y)*w+l, (row-t)*bw
			copy(dst[to:to+bw], src[at:at+bw])
			if marks != nil {
				copy(dst[k+to:k+to+bw], marks[at:at+bw])
			}
		}
		b.X, b.Y, b.W, b.H, b.Mask = x+l, t, bw, bh, ref
	}
}

// bandRows is how many of h rows each of k bands takes: svgBandRows, or
// more if the bands need more to take them all.
func bandRows(h, k int32) int32 {
	if k <= 0 {
		return h
	}
	return max((h+k-1)/k, svgBandRows)
}

// bandRun is commands [lo, hi), which paint one mask in bands: one draw
// for Skia, over box, from the corner of command lo, as the whole mask
// was, through clip raw. Ordering cuts the whole to its clip as the
// commands are put: to clip, or to nothing if gone.
type bandRun struct {
	lo, hi    uint32
	box       [4]int32
	raw, clip uint32
	gone      bool
	lazy      bool  // its bands are empty until fillBands or lowering fills them
	rec       int32 // the record of the path its mask was filled from, plus one, if kept
}

// addBandRun notes that commands [lo, hi) paint mask m in bands, dropping
// the runs of commands a layout measuring boxes drew and took back.
func (e *engine) addBandRun(lo, hi uint32, m svgMask) *bandRun {
	if e.dry || hi <= lo {
		return nil
	}
	if e.svgBandRuns.Cap() == 0 {
		e.svgBandRuns = pagemem.NewVec[bandRun](e.frame, 8)
	}
	n := e.svgBandRuns.Len()
	for n > 0 && e.svgBandRuns.At(n-1).lo >= lo {
		n--
	}
	e.svgBandRuns.Truncate(n)
	c := e.list.Cmds.At(int(lo))
	e.svgBandRuns.Push(bandRun{lo: lo, hi: hi, box: [4]int32{m.x - c.X, m.y - c.Y, m.x + m.w - c.X, m.y + m.h - c.Y}, raw: c.Clip, lazy: m.lazy})
	return e.svgBandRuns.At(e.svgBandRuns.Len() - 1)
}

// bandRunAt is the run of bands that starts at command i of src, if
// there is one: commands of one kind and color.
func (e *engine) bandRunAt(src []Cmd, i uint32) *bandRun {
	rs := e.svgBandRuns.Slice()
	k, ok := slices.BinarySearchFunc(rs, i, func(r bandRun, i uint32) int { return cmp.Compare(r.lo, i) })
	if !ok || int(rs[k].hi) > len(src) {
		return nil
	}
	c := &src[i]
	for j := i + 1; j < rs[k].hi; j++ {
		if d := &src[j]; d.Kind != c.Kind || d.Color != c.Color {
			return nil
		}
	}
	return &rs[k]
}

// bandAt is, where a run of bands starts at command i of src and ends by
// hi, a command like its first over the whole mask they cut, and the
// run's last command.
func (e *engine) bandAt(src []Cmd, i, hi uint32) (whole Cmd, last uint32, ok bool) {
	r := e.bandRunAt(src, i)
	if r == nil || r.hi > hi {
		return Cmd{}, i, false
	}
	whole = src[i]
	whole.X, whole.Y, whole.W, whole.H, whole.Clip = whole.X+r.box[0], whole.Y+r.box[1], r.box[2]-r.box[0], r.box[3]-r.box[1], r.clip
	if r.gone {
		whole.W, whole.H = 0, 0
	}
	return whole, r.hi - 1, true
}

// svgRefill is an SVG mask filled before its SVG was placed, with the
// path it was filled from, for retile to fill again where it is placed:
// Chrome's tiles fill it there, which changes where they cut it and the
// float arithmetic of its curves.
type svgRefill struct {
	mask                   pagemem.Ref
	x, y, w, h             int32
	clip                   [4]int32
	verbs, points, weights pagemem.Ref
	nv, np, nw             uint32
	evenOdd                bool
	two                    bool        // its pixels' marks follow it, as svgMask's
	cmd                    int32       // the command painting it, plus one; 0 if none
	region                 pagemem.Ref // the clip region it is filled through, its size, if not 0
	// plain is set for a mask filled in a transformed box, without
	// Chrome's tiles, which lowering it fills again in place.
	plain bool
	// rect is set for a rectangle Skia fills by its area where its matrix
	// keeps it upright.
	rect bool
	// hair is set for a hairline with cap and alpha, over the mask of its
	// pixels' second blends, if it has one.
	hair       bool
	cap, alpha uint8
	over       pagemem.Ref
	// at is where its command was when its mask was last filled for the
	// page's tiles; cut the clips around it then, from where it was first
	// filled (see deviceClip), and drawn the clip it was filled through,
	// cut to the canvas's edges.
	at         [2]int32
	cut, drawn [4]int32
	// bands, if not 0, is how many commands from cmd paint the mask in
	// bands (see svgBands), the first at the mask's corner; its mask is
	// then 0. tmp is set while the mask is in svgTmp. overCmd and overTmp
	// are cmd and tmp of a hairline's over, if banded.
	bands   int32
	tmp     bool
	overCmd int32
	overTmp bool
}

// svgClipRect is e.svgBounds, the clip of the viewport SVG shapes are
// drawn in, on the pixels.
func (e *engine) svgClipRect() [4]int32 {
	b := e.svgBounds
	const far = 1 << 30
	r := func(v float64) int32 { return int32(min(max(v, -far), far)) }
	return [4]int32{r(math.Floor(float64(b[0]))), r(math.Floor(float64(b[1]))), r(math.Ceil(float64(b[2]))), r(math.Ceil(float64(b[3])))}
}

// svgKeep keeps the path p mask m was just filled from.
func (e *engine) svgKeep(m svgMask, p *scan.Path, evenOdd bool, reg []byte) {
	keep := func(n, size uint32, src unsafe.Pointer) pagemem.Ref {
		if n == 0 {
			return 0
		}
		r := e.frame.AllocUninit(n*size, 4)
		copy(e.mem.Slice(r, n*size), unsafe.Slice((*byte)(src), n*size))
		return r
	}
	rec := svgRefill{mask: m.ref, x: m.x, y: m.y, at: [2]int32{m.x, m.y}, w: m.w, h: m.h, clip: e.svgClipRect(), cut: e.svgClipRect(), drawn: e.svgClipRect(), evenOdd: evenOdd, two: m.two,
		nv: uint32(len(p.Verbs)), np: uint32(len(p.Points)), nw: uint32(len(p.Weights)), plain: e.tileOrigin(0, 0).plain, tmp: m.band}
	rec.verbs = keep(rec.nv, uint32(unsafe.Sizeof(scan.Verb(0))), unsafe.Pointer(unsafe.SliceData(p.Verbs)))
	rec.points = keep(rec.np, uint32(unsafe.Sizeof(scan.Point{})), unsafe.Pointer(unsafe.SliceData(p.Points)))
	rec.weights = keep(rec.nw, 4, unsafe.Pointer(unsafe.SliceData(p.Weights)))
	if reg != nil {
		rec.region = keep(uint32(len(reg)), 1, unsafe.Pointer(unsafe.SliceData(reg)))
	}
	e.svgRefills.Push(rec)
}

// svgPainted notes that command cmd paints mask m, if it is one kept for
// retile: the fill and stroke of a shape are kept before either is
// painted.
func (e *engine) svgPainted(m svgMask, cmd int) {
	if m.rec != 0 {
		if r := e.svgRefills.At(int(m.rec - 1)); r.cmd == 0 {
			r.cmd = int32(cmd + 1)
		}
		return
	}
	if m.ref == 0 {
		return
	}
	for i := e.svgRefills.Len() - 1; i >= max(e.svgRefills.Len()-2, 0); i-- {
		if r := e.svgRefills.At(i); r.mask == m.ref && r.cmd == 0 {
			r.cmd = int32(cmd + 1)
			return
		}
	}
}

// svgRefill fills again kept SVG mask r if its command moved, or if
// force.
func (e *engine) svgRefill(r *svgRefill, force bool) {
	if r.cmd == 0 || r.w <= 0 || r.h <= 0 || r.plain {
		return
	}
	c := e.list.Cmds.At(int(r.cmd - 1))
	dx, dy := c.X-r.x, c.Y-r.y
	cut := r.cut
	if !force {
		cut = e.deviceClip(r.clip, c.Clip, dx, dy)
	}
	cl := e.edgeCut([4]int32{cut[0] + dx, cut[1] + dy, cut[2] + dx, cut[3] + dy})
	if !force {
		if c.X == r.at[0] && c.Y == r.at[1] && cl == r.drawn {
			return
		}
		r.at, r.cut, r.drawn = [2]int32{c.X, c.Y}, cut, cl
	}
	p, rule := e.refillPath(r)
	p.ScaleTranslate(1, 1, float32(dx), float32(dy))
	if r.bands > 0 {
		e.svgRefillBands(r, p, rule, dx, dy, cl)
		return
	}
	dst := e.mem.Slice(r.mask, uint32(r.w*r.h))
	clear(dst)
	if r.region != 0 {
		reg := e.mem.Slice(r.region, uint32(r.w*r.h))
		e.rast().fill.FillMasked(p, rule, dst, int(r.w), int(r.h), int(r.w), int(c.X), int(c.Y), reg, int(r.w))
		for i, v := range reg {
			dst[i] = uint8((uint32(dst[i])*uint32(v) + 127) / 255)
		}
		return
	}
	f := &e.rast().fill
	if r.two {
		two := e.mem.Slice(r.mask+uint32(r.w*r.h), uint32(r.w*r.h))
		clear(two)
		f.Mark(two)
	}
	e.fillClipped(p, rule, dst, r.w, r.h, c.X, c.Y, cl)
	f.Mark(nil)
}

// deviceClip is clip, the viewport's an SVG mask was filled in, from
// where the mask was filled, cut to the clips around clip index k of the
// mask's command, dx, dy from there: with edgeCut, the clip Skia chops a
// path's edges to, as their drift along them starts there. It is known
// once the boxes are placed, before ordering takes the clips out.
func (e *engine) deviceClip(clip [4]int32, k uint32, dx, dy int32) [4]int32 {
	r := [4]int32{clip[0] + dx, clip[1] + dy, clip[2] + dx, clip[3] + dy}
	cmds := e.list.Cmds.Slice()
	for k != 0 && int(k) <= len(cmds) {
		c := &cmds[k-1]
		if c.Kind != cmdClip {
			break
		}
		r = [4]int32{max(r[0], c.X), max(r[1], c.Y), min(r[2], c.X+c.W), min(r[3], c.Y+c.H)}
		if c.Color >= k {
			break
		}
		k = c.Color
	}
	return [4]int32{r[0] - dx, r[1] - dy, r[2] - dx, r[3] - dy}
}

// edgeCut is clip r cut to the top and left edges of the canvas drawn
// now: the page's, or a layer's whose commands are moved to its origin.
func (e *engine) edgeCut(r [4]int32) [4]int32 {
	r[0], r[1] = max(r[0], int32(e.grid.X)), max(r[1], int32(e.grid.Y))
	return r
}

// svgRefillBands fills p, the path of kept mask r moved by dx, dy, into
// svgTmp as svgRefill fills a mask, and cuts it again into the bands its
// commands paint it in.
func (e *engine) svgRefillBands(r *svgRefill, p *scan.Path, rule scan.FillRule, dx, dy int32, cl [4]int32) {
	tmp := e.svgTmpArena()
	mark := tmp.Mark()
	defer tmp.Release(mark)
	n := r.w * r.h
	size := n
	if r.two {
		size = 2 * n
	}
	ref := tmp.Alloc(uint32(size), 16)
	src := e.mem.Slice(ref, uint32(n))
	var marks []byte
	f := &e.rast().fill
	if r.two {
		marks = e.mem.Slice(ref+uint32(n), uint32(n))
		f.Mark(marks)
	}
	x0, y0 := r.x+dx, r.y+dy
	e.fillClipped(p, rule, src, r.w, r.h, x0, y0, cl)
	f.Mark(nil)
	e.cutBands(e.frame, e.list.Cmds.Slice()[r.cmd:r.cmd-1+r.bands], src, marks, x0, y0, r.w, r.h)
}

// refillPath loads the path r was filled from into e.rast().path.
func (e *engine) refillPath(r *svgRefill) (*scan.Path, scan.FillRule) {
	p := &e.rast().path
	p.Verbs = append(p.Verbs[:0], unsafe.Slice((*scan.Verb)(e.mem.Ptr(r.verbs)), r.nv)...)
	p.Points = append(p.Points[:0], unsafe.Slice((*scan.Point)(e.mem.Ptr(r.points)), r.np)...)
	p.Weights = append(p.Weights[:0], unsafe.Slice((*float32)(e.mem.Ptr(r.weights)), r.nw)...)
	if r.evenOdd {
		return p, scan.EvenOdd
	}
	return p, scan.NonZero
}

// refillOf is the kept path of mask command c, if there is one.
func (e *engine) refillOf(c *Cmd) *svgRefill {
	for k := e.svgRefills.Len() - 1; k >= 0; k-- {
		if r := e.svgRefills.At(k); r.mask == c.Mask || r.over != 0 && r.over == c.Mask {
			return r
		}
	}
	return nil
}

// svgPixelRect is the shape built since svgPathStart as a mask with no
// coverage, which covers it all, if it is a rectangle on whole pixels
// under t and drawn without a clip mask.
func (e *engine) svgPixelRect(t svgXform) (svgMask, bool) {
	subs, pts := e.svgSubs.Slice(), e.svgPts.Slice()
	if len(subs) != 1 || e.svgClip.ok || !t.axes() {
		return svgMask{}, false
	}
	q := pts[subs[0].lo:subs[0].hi]
	if len(q) == 5 && q[4] == q[0] {
		q = q[:4]
	}
	if len(q) != 4 {
		return svgMask{}, false
	}
	var xs, ys [4]float32
	for i, p := range q {
		p = t.apply(p)
		xs[i], ys[i] = p.X, p.Y
	}
	// The corners go round the rectangle, each edge along an axis.
	for i := range 4 {
		j := (i + 1) % 4
		if xs[i] != xs[j] && ys[i] != ys[j] {
			return svgMask{}, false
		}
	}
	x0, x1 := min(xs[0], xs[1], xs[2], xs[3]), max(xs[0], xs[1], xs[2], xs[3])
	y0, y1 := min(ys[0], ys[1], ys[2], ys[3]), max(ys[0], ys[1], ys[2], ys[3])
	whole := func(v float32) bool { return abs32(v-float32(math.Round(float64(v)))) < 1e-3 }
	if !whole(x0) || !whole(y0) || !whole(x1) || !whole(y1) {
		return svgMask{}, false
	}
	b := e.svgBounds
	x0, y0 = max(x0, float32(math.Floor(float64(b[0])))), max(y0, float32(math.Floor(float64(b[1]))))
	x1, y1 = min(x1, float32(math.Ceil(float64(b[2])))), min(y1, float32(math.Ceil(float64(b[3]))))
	if !(x1 > x0 && y1 > y0 && x1-x0 < 1<<24 && y1-y0 < 1<<24) {
		return svgMask{}, true
	}
	r := func(v float32) int32 { return int32(math.Round(float64(v))) }
	return svgMask{0, r(x0), r(y0), r(x1) - r(x0), r(y1) - r(y0), true, false, false, false, false, false, 0}, true
}

// svgAntiRect is the coverage of the <rect> being drawn under t as Skia's
// drawRect fills it with antialiasing (SkScan::AntiFillRect), clipped to
// e.svgBounds; ok if it is drawn so.
func (e *engine) svgAntiRect(t svgXform) (svgMask, bool) {
	if !e.svgFillRect || e.svgAliased || e.svgClip.ok || e.svgArena != e.frame {
		return svgMask{}, false
	}
	pts := e.svgPts.Slice()
	if len(pts) == 0 {
		return svgMask{}, false
	}
	r := [4]float32{float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))}
	for _, q := range pts {
		q = t.apply(q)
		r = [4]float32{min(r[0], q.X), min(r[1], q.Y), max(r[2], q.X), max(r[3], q.Y)}
	}
	b := e.svgBounds
	if !(r[0] > -farAway && r[1] > -farAway && r[2] < farAway && r[3] < farAway) {
		return svgMask{}, false
	}
	x0, y0 := int32(max(math.Floor(float64(r[0])), float64(b[0]))), int32(max(math.Floor(float64(r[1])), float64(b[1])))
	x1, y1 := int32(min(math.Ceil(float64(r[2])), float64(b[2]))), int32(min(math.Ceil(float64(r[3])), float64(b[3])))
	m := e.antiRect(r, x0, y0, x1, y1)
	if m.ok && e.tileOrigin(0, 0).plain && e.svgKeepsMask() {
		// Lowering fills it again under the transform.
		p := &e.rast().path
		p.Reset()
		p.MoveTo(r[0], r[1])
		p.LineTo(r[2], r[1])
		p.LineTo(r[2], r[3])
		p.LineTo(r[0], r[3])
		p.Close()
		e.svgKeep(m, p, false, nil)
		e.svgRefills.At(e.svgRefills.Len() - 1).rect = true
	}
	return m, true
}

// svgRaster rasterizes the closed polygons pts[s.lo:s.hi] of subs under
// t, clipped to e.svgBounds, as Skia fills them: the shape's own curves
// when pts is the shape being drawn (see svgSkiaPath).
func (e *engine) svgRaster(t svgXform, pts []font.Point, subs []svgSub, evenOdd bool) svgMask {
	e.svgSkiaPath(t, pts, subs)
	return e.svgRasterPath(evenOdd)
}

// svgRasterPath fills e.rast().path, in canvas pixels, clipped to
// e.svgBounds.
func (e *engine) svgRasterPath(evenOdd bool) (m svgMask) {
	p := &e.rast().path
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		minX, maxX = min(minX, q.X), max(maxX, q.X)
		minY, maxY = min(minY, q.Y), max(maxY, q.Y)
	}
	b := e.svgBounds
	// Also rejects NaN, which fails every comparison.
	if !(minX <= maxX && minY <= maxY) {
		return m
	}
	// Skia's analytic edges drift up to a pixel across, as far as the
	// clip, which is the viewport's, not the shape's.
	x0 := float32(math.Floor(float64(max(minX-1, b[0]))))
	y0 := float32(math.Floor(float64(max(minY, b[1]))))
	x1 := float32(math.Ceil(float64(min(maxX+1, b[2]))))
	y1 := float32(math.Ceil(float64(min(maxY, b[3]))))
	if !(x1 > x0 && y1 > y0) {
		return m
	}
	w, h := int(x1-x0), int(y1-y0)
	n := w * h
	band := e.svgBand && n >= svgBandArea && e.svgArena == e.frame && !e.svgAliased && !e.svgClip.ok &&
		e.svgPatterns == 0 && e.svgFilters == 0
	// In a transformed box, lowering fills the shape again under the
	// transform, which it can whole if the viewport cuts nothing of it:
	// its bands wait for that.
	cl := e.svgClipRect()
	lazy := band && e.xformRec != 0 && e.svgKeepsMask() && h <= svgBandRows*svgMaxBands && w*svgBandRows <= svgMaxArea &&
		cl[0] <= int32(x0)-1 && cl[1] <= int32(y0)-1 && cl[2] >= int32(x1)+1 && cl[3] >= int32(y1)+1
	if n > svgMaxArea && !lazy {
		return m
	}
	work := 0
	for i := 1; i < len(p.Points); i++ {
		p0, p1 := p.Points[i-1], p.Points[i]
		work += 1 + min(int(abs32(p1.Y-p0.Y)), h) + min(int(abs32(p1.X-p0.X)), w)
	}
	if work > svgMaxWork {
		return m
	}
	two := e.svgTwo()
	if lazy {
		m = svgMask{0, int32(x0), int32(y0), int32(w), int32(h), true, false, two, false, true, true, 0}
		e.svgKeep(m, p, evenOdd, nil)
		m.rec = int32(e.svgRefills.Len())
		return m
	}
	size := n
	if two {
		size = 2 * n
	}
	arena := e.svgArena
	if band {
		arena = e.svgTmpArena()
	}
	ref := arena.Alloc(uint32(size), 16)
	out := e.mem.Slice(ref, uint32(n))
	rule := scan.NonZero
	if evenOdd {
		rule = scan.EvenOdd
	}
	m = svgMask{ref, int32(x0), int32(y0), int32(w), int32(h), true, false, two, false, band, false, 0}
	// Through a clip region, each tile cuts the shape's edges to the
	// bounds of the region's part in it.
	var reg []byte
	if c := e.svgClip; c.ok && c.region && !e.svgAliased && !e.tileOrigin(0, 0).plain {
		e.svgRegion.Resize(n)
		reg = e.svgRegion.Slice()
		clear(reg)
		src := e.mem.Slice(c.ref, uint32(c.w*c.h))
		ix0, iy0 := int32(x0), int32(y0)
		for r := max(c.y, iy0); r < min(c.y+c.h, iy0+int32(h)); r++ {
			lo, hi := max(c.x, ix0), min(c.x+c.w, ix0+int32(w))
			if lo < hi {
				copy(reg[(r-iy0)*int32(w)+lo-ix0:], src[(r-c.y)*c.w+lo-c.x:(r-c.y)*c.w+hi-c.x])
			}
		}
	}
	if e.svgKeepsMask() {
		e.svgKeep(m, p, evenOdd, reg)
	}
	clear(out)
	if e.svgAliased {
		p.ScaleTranslate(1, 1, -x0, -y0)
		e.rast().fill.FillAliased(p, rule, out, w, h, w)
	} else if reg != nil {
		e.rast().fill.FillMasked(p, rule, out, w, h, w, int(x0), int(y0), reg, w)
	} else {
		f := &e.rast().fill
		if two {
			marks := e.mem.Slice(ref+uint32(n), uint32(n))
			clear(marks)
			f.Mark(marks)
		}
		e.fillClipped(p, rule, out, int32(w), int32(h), int32(x0), int32(y0), e.svgClipRect())
		f.Mark(nil)
	}
	if e.svgClip.ok {
		e.svgApplyClip(m, e.svgClip)
	}
	return m
}

// svgStroke is the mask of the stroke of the shape built since
// svgPathStart, drawn under t: the outline Skia's stroker draws around
// the shape's segments, cut into dashes first as Skia's dash path effect
// cuts them, or for a stroke no wider than a pixel the hairline Skia
// draws instead, with the scale out of 256 of the alpha it is drawn with
// and the mask of where it blends again, if anywhere.
func (e *engine) svgStroke(p svgPaint, t svgXform) (m, over svgMask, hair uint32) {
	r := e.rast()
	src := &r.strokeSrc
	src.Reset()
	// A non-scaling stroke is drawn around the shape mapped to the root's
	// box (LayoutSVGShape::ComputeNonScalingStrokeTransform).
	host := svgXform{a: 1, d: 1}
	if p.flags&style.NonScalingStroke != 0 {
		if inv, ok := e.svgHost.invert(); ok {
			host, t = inv.then(t), e.svgHost
		}
	}
	if e.svgCurveOK {
		e.svgCurvePath(src, host)
	} else {
		pts := e.svgPts.Slice()
		for _, s := range e.svgSubs.Slice() {
			for i, q := range pts[s.lo:s.hi] {
				q = host.apply(q)
				if i == 0 {
					src.MoveTo(q.X, q.Y)
				} else {
					src.LineTo(q.X, q.Y)
				}
			}
			if s.closed {
				src.Close()
			}
		}
	}
	c, j := svgCapJoin(p.flags)
	thin, scale := svgHairline(p.width, t)
	thin = thin && !e.svgFrame
	// A box transformed other than by a move is drawn untransformed and
	// then mapped, so t is not the matrix Skia decides with.
	if e.xformRec != 0 {
		if x := e.xformS.X(e.mem); x.Transform != 0 && !x.Moves() {
			thin = false
		}
	}
	width := p.width
	if thin {
		width = 0
	}
	// SkMatrixPriv::ComputeResScaleForStroking.
	res := float32(1)
	sx := float32(math.Sqrt(float64(mul(t.a, t.a) + mul(t.b, t.b))))
	sy := float32(math.Sqrt(float64(mul(t.c, t.c) + mul(t.d, t.d))))
	if sc := max(sx, sy); sc > 0 && !math.IsInf(float64(sc), 0) {
		res = sc
	}
	fill := false
	if p.dash != nil {
		cull, ok := e.svgCull(t)
		var cp *scan.Rect
		if ok {
			cp = &cull
		}
		var dashed bool
		if dashed, fill = r.dasher.Dash(&r.dashed, src, p.dash, p.dashOff, width, p.miter, c, j, cp, res); dashed {
			src = &r.dashed
		}
	}
	if thin {
		dst := &r.path
		dst.Verbs = append(dst.Verbs[:0], src.Verbs...)
		dst.Weights = append(dst.Weights[:0], src.Weights...)
		dst.Points = dst.Points[:0]
		for _, q := range src.Points {
			q2 := t.apply(font.Point{X: q.X, Y: q.Y})
			dst.Points = append(dst.Points, scan.Point{X: q2.X, Y: q2.Y})
		}
		a := svgAlpha(p.stroke, p.alpha) >> 24
		if p.strokeServer != 0 {
			a = uint32(min(max(mul(mul(p.alpha, p.strokeOpacity), 255)+0.5, 0), 255))
		}
		m, over = e.svgRasterHair(c, uint8(hairAlpha(a<<24, scale)>>24))
		return m, over, scale
	}
	if fill {
		r.strokeOut.Verbs = append(r.strokeOut.Verbs[:0], src.Verbs...)
		r.strokeOut.Weights = append(r.strokeOut.Weights[:0], src.Weights...)
		r.strokeOut.Points = append(r.strokeOut.Points[:0], src.Points...)
	} else {
		r.stroker.Stroke(&r.strokeOut, src, p.width, p.miter, c, j, res)
	}
	dst := &r.path
	dst.Verbs = append(dst.Verbs[:0], r.strokeOut.Verbs...)
	dst.Weights = append(dst.Weights[:0], r.strokeOut.Weights...)
	dst.Points = dst.Points[:0]
	for _, q := range r.strokeOut.Points {
		q2 := t.apply(font.Point{X: q.X, Y: q.Y})
		dst.Points = append(dst.Points, scan.Point{X: q2.X, Y: q2.Y})
	}
	if m = e.svgRasterPath(false); !m.ok && e.svgHolds() {
		m = e.svgNone()
	}
	return m, over, 256
}

// svgRasterHair draws e.rast().path, in canvas pixels, as Skia's hairline
// with cap c and a paint of the given alpha, clipped to e.svgBounds: the
// mask of each pixel's first blend, and of its next if it has one.
func (e *engine) svgRasterHair(c scan.Cap, alpha uint8) (m, over svgMask) {
	r := e.rast()
	p := &r.path
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		minX, maxX = min(minX, q.X), max(maxX, q.X)
		minY, maxY = min(minY, q.Y), max(maxY, q.Y)
	}
	b := e.svgBounds
	if !(minX <= maxX && minY <= maxY) {
		return m, over
	}
	// A hairline covers up to a pixel past its points, and a cap moves
	// them half a pixel more.
	x0 := float32(math.Floor(float64(max(minX-2, b[0]))))
	y0 := float32(math.Floor(float64(max(minY-2, b[1]))))
	x1 := float32(math.Ceil(float64(min(maxX+2, b[2]))))
	y1 := float32(math.Ceil(float64(min(maxY+2, b[3]))))
	if !(x1 > x0 && y1 > y0) {
		return m, over
	}
	w, h := int(x1-x0), int(y1-y0)
	if w*h > svgMaxArea {
		return m, over
	}
	work := 0
	for i := 1; i < len(p.Points); i++ {
		p0, p1 := p.Points[i-1], p.Points[i]
		work += 1 + min(int(max(abs32(p1.Y-p0.Y), abs32(p1.X-p0.X))), w+h)
	}
	if work > svgMaxWork {
		return m, over
	}
	n := w * h
	band := e.svgBand && n >= svgBandArea && e.svgArena == e.frame && !e.svgAliased && !e.svgClip.ok && e.svgPatterns == 0 && e.svgFilters == 0
	arena := e.svgArena
	if band {
		arena = e.svgTmpArena()
	}
	ref := arena.Alloc(uint32(n), 16)
	out := e.mem.Slice(ref, uint32(n))
	clear(out)
	if cap(r.over) < n {
		r.over = make([]byte, n)
	}
	again := r.over[:n]
	clear(again)
	cl := [4]int32{-1 << 20, -1 << 20, 1 << 20, 1 << 20}
	for i, v := range b {
		cl[i] = int32(max(min(v, 1<<20), -1<<20))
	}
	kept := e.svgArena == e.frame && !e.svgClip.ok && e.xformRec != 0 && e.svgPatterns == 0 && e.svgFilters == 0
	if kept {
		e.svgKeep(svgMask{ref: ref, x: int32(x0), y: int32(y0), w: int32(w), h: int32(h), band: band}, p, false, nil)
		k := e.svgRefills.At(e.svgRefills.Len() - 1)
		k.clip, k.hair, k.cap, k.alpha = cl, true, uint8(c), alpha
	}
	p.ScaleTranslate(1, 1, -x0, -y0)
	var used bool
	if e.svgPatterns > 0 || e.svgFilters > 0 || e.xformRec != 0 {
		used = r.fill.Hair(p, c, alpha, out, again, w, h, w, cl[0]-int32(x0), cl[1]-int32(y0), cl[2]-int32(x0), cl[3]-int32(y0))
	} else {
		used = r.fill.HairTiles(p, c, alpha, out, again, w, h, w, int(x0), int(y0), cl[0], cl[1], cl[2], cl[3])
	}
	m = svgMask{ref, int32(x0), int32(y0), int32(w), int32(h), true, false, false, false, band, false, 0}
	if used {
		ref2 := arena.Alloc(uint32(n), 16)
		copy(e.mem.Slice(ref2, uint32(n)), again)
		over = svgMask{ref2, int32(x0), int32(y0), int32(w), int32(h), true, false, false, false, band, false, 0}
		if kept {
			k := e.svgRefills.At(e.svgRefills.Len() - 1)
			k.over, k.overTmp = ref2, band
		}
	}
	if e.svgClip.ok {
		e.svgApplyClip(m, e.svgClip)
		if over.ok {
			e.svgApplyClip(over, e.svgClip)
		}
	}
	return m, over
}

// mul and mul64 are a product rounded on its own: the conversion keeps the
// compiler from fusing it with an addition, which would round differently
// on machines with fused multiply-add and change the rasterized pixels.
func mul(a, b float32) float32 { return float32(a * b) }

func mul64(a, b float64) float64 { return float64(a * b) }

// svgArcConics records the arc from p0 to p1 as Skia's SkPath::arcTo adds
// an SVG arc: conics of at most a third of a turn each.
func (e *engine) svgArcConics(p0 font.Point, rx, ry, rot float32, large, sweep bool, p1 font.Point) {
	rx, ry = abs32(rx), abs32(ry)
	rotate := func(deg float32) [4]float32 {
		s, c := math.Sincos(float64(deg) * math.Pi / 180)
		return [4]float32{float32(c), float32(s), float32(-s), float32(c)}
	}
	mapPt := func(m [4]float32, p font.Point) font.Point {
		return font.Point{X: mul(m[0], p.X) + mul(m[2], p.Y), Y: mul(m[1], p.X) + mul(m[3], p.Y)}
	}
	mid := font.Point{X: mul(p0.X-p1.X, 0.5), Y: mul(p0.Y-p1.Y, 0.5)}
	tm := mapPt(rotate(-rot), mid)
	scale := (mul(tm.X, tm.X))/(mul(rx, rx)) + (mul(tm.Y, tm.Y))/(mul(ry, ry))
	if scale > 1 {
		scale = float32(math.Sqrt(float64(scale)))
		rx, ry = mul(rx, scale), mul(ry, scale)
	}
	// Into the unit circle: scale(1/rx, 1/ry) after rotate(-rot).
	r := rotate(-rot)
	toUnit := [4]float32{r[0] / rx, r[1] / ry, r[2] / rx, r[3] / ry}
	u0, u1 := mapPt(toUnit, p0), mapPt(toUnit, p1)
	d := font.Point{X: u1.X - u0.X, Y: u1.Y - u0.Y}
	dd := mul(d.X, d.X) + mul(d.Y, d.Y)
	f := float32(math.Sqrt(float64(max(1/dd-0.25, 0))))
	if sweep == large {
		f = -f
	}
	d = font.Point{X: mul(d.X, f), Y: mul(d.Y, f)}
	c := font.Point{X: mul(u0.X+u1.X, 0.5) - d.Y, Y: mul(u0.Y+u1.Y, 0.5) + d.X}
	u0 = font.Point{X: u0.X - c.X, Y: u0.Y - c.Y}
	u1 = font.Point{X: u1.X - c.X, Y: u1.Y - c.Y}
	t1 := float32(math.Atan2(float64(u0.Y), float64(u0.X)))
	t2 := float32(math.Atan2(float64(u1.Y), float64(u1.X)))
	arc := t2 - t1
	if arc < 0 && sweep {
		arc += 2 * math.Pi
	} else if arc > 0 && !sweep {
		arc -= 2 * math.Pi
	}
	if abs32(arc) < math.Pi/1e6 {
		e.svgRecord(svgSeg{kind: segLine, p: [3]font.Point{p1}})
		return
	}
	r = rotate(rot)
	fromUnit := [4]float32{mul(r[0], rx), mul(r[1], rx), mul(r[2], ry), mul(r[3], ry)}
	n := int(math.Ceil(float64(abs32(arc / (2 * math.Pi / 3)))))
	width := arc / float32(n)
	t := float32(math.Tan(float64(0.5 * width)))
	if t != t || t > 1e30 || t < -1e30 {
		return
	}
	w := float32(math.Sqrt(float64(0.5 + mul(float32(math.Cos(float64(width))), 0.5))))
	integer := func(v float32) bool { return v == float32(math.Floor(float64(v))) }
	exact := abs32(math.Pi/2-abs32(width)) <= 1.0/4096 && integer(rx) && integer(ry) && integer(p1.X) && integer(p1.Y)
	start := t1
	snap := func(v float64) float32 {
		if math.Abs(v) <= 1.0/4096 {
			return 0
		}
		return float32(v)
	}
	for i := range n {
		end := start + width
		se, ce := snap(math.Sin(float64(end))), snap(math.Cos(float64(end)))
		q1 := font.Point{X: ce + c.X, Y: se + c.Y}
		q0 := font.Point{X: q1.X + mul(t, se), Y: q1.Y - mul(t, ce)}
		m0, m1 := mapPt(fromUnit, q0), mapPt(fromUnit, q1)
		if exact {
			m0 = font.Point{X: float32(math.Round(float64(m0.X))), Y: float32(math.Round(float64(m0.Y)))}
			m1 = font.Point{X: float32(math.Round(float64(m1.X))), Y: float32(math.Round(float64(m1.Y)))}
		}
		if i == n-1 {
			m1 = p1
		}
		e.svgRecord(svgSeg{kind: segConic, p: [3]font.Point{m0, m1}, w: w})
		start = end
	}
}

// svgSkiaPath puts in e.rast().path the shape to fill under t: its
// segments as Skia keeps them if pts is the shape being drawn and they
// were all kept, or else the polygons pts and subs.
func (e *engine) svgSkiaPath(t svgXform, pts []font.Point, subs []svgSub) {
	p := &e.rast().path
	p.Reset()
	if e.svgCurveOK && len(pts) > 0 && e.svgPts.Len() > 0 && &pts[0] == e.svgPts.At(0) {
		e.svgCurvePath(p, t)
		return
	}
	for _, s := range subs {
		if s.hi-s.lo < 2 {
			continue
		}
		for i, q := range pts[s.lo:s.hi] {
			q = t.apply(q)
			if i == 0 {
				p.MoveTo(q.X, q.Y)
			} else {
				p.LineTo(q.X, q.Y)
			}
		}
		p.Close()
	}
}

// svgCurvePath adds to p the segments of the shape being drawn, under t.
func (e *engine) svgCurvePath(p *scan.Path, t svgXform) {
	for _, s := range e.svgCurve.Slice() {
		a, b, c := t.apply(s.p[0]), t.apply(s.p[1]), t.apply(s.p[2])
		switch s.kind {
		case segMove:
			p.MoveTo(a.X, a.Y)
		case segLine:
			p.LineTo(a.X, a.Y)
		case segQuad:
			p.QuadTo(a.X, a.Y, b.X, b.Y)
		case segCubic:
			p.CubicTo(a.X, a.Y, b.X, b.Y, c.X, c.Y)
		case segConic:
			p.ConicTo(a.X, a.Y, b.X, b.Y, s.w)
		case segClose:
			p.Close()
		}
	}
}

// svgCapJoin is the stroke's cap and join for paint flags.
func svgCapJoin(flags uint32) (c scan.Cap, j scan.Join) {
	switch {
	case flags&style.CapRound != 0:
		c = scan.RoundCap
	case flags&style.CapSquare != 0:
		c = scan.SquareCap
	}
	switch {
	case flags&style.JoinRound != 0:
		j = scan.RoundJoin
	case flags&style.JoinBevel != 0:
		j = scan.BevelJoin
	}
	return c, j
}

// svgCull is the clip Skia's SkDraw passes a path effect, in user space
// under t: the viewport's clip outset by a pixel, mapped back.
func (e *engine) svgCull(t svgXform) (scan.Rect, bool) {
	inv, ok := t.invert()
	if !ok {
		return scan.Rect{}, false
	}
	b := e.svgBounds
	r := scan.Rect{Left: float32(math.Inf(1)), Top: float32(math.Inf(1)), Right: float32(math.Inf(-1)), Bottom: float32(math.Inf(-1))}
	for _, q := range [4]font.Point{{X: b[0] - 1, Y: b[1] - 1}, {X: b[2] + 1, Y: b[1] - 1}, {X: b[0] - 1, Y: b[3] + 1}, {X: b[2] + 1, Y: b[3] + 1}} {
		q = inv.apply(q)
		r = scan.Rect{Left: min(r.Left, q.X), Top: min(r.Top, q.Y), Right: max(r.Right, q.X), Bottom: max(r.Bottom, q.Y)}
	}
	return r, true
}

// bandRunsIn are the runs of bands among commands [lo, hi).
func (e *engine) bandRunsIn(lo, hi uint32) []bandRun {
	rs := e.svgBandRuns.Slice()
	a, _ := slices.BinarySearchFunc(rs, lo, func(r bandRun, i uint32) int { return cmp.Compare(r.lo, i) })
	b := a
	for b < len(rs) && rs[b].hi <= hi {
		b++
	}
	return rs[a:b]
}
