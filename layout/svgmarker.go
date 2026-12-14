package layout

import (
	"math"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/style"
)

// svgMarkSeg is a segment of a shape as Blink's marker data builder sees
// it: a move, a line, a curve ending at p with tangents t0 and t1 at its
// ends, or a close.
type svgMarkSeg struct {
	kind   uint8
	p      font.Point
	t0, t1 font.Point
}

// svgMarkPos is where a marker goes: its vertex, its angle in degrees and
// which marker property draws it, 0 start, 1 mid, 2 end.
type svgMarkPos struct {
	p     font.Point
	angle float32
	kind  uint8
}

// svgMark records a segment for markers, while a markable shape is built.
func (e *engine) svgMark(kind uint8, p, t0, t1 font.Point) {
	if e.svgMarking && e.svgMarkSegs.Len() < svgMaxPoints {
		e.svgMarkSegs.Push(svgMarkSeg{kind: kind, p: p, t0: t0, t1: t1})
	}
}

// svgCurveMark records a curve from p0 through controls c1 and c2 to p3,
// its tangents as SVGMarkerDataBuilder takes them: towards the nearest
// control point that differs from the end.
func (e *engine) svgCurveMark(p0, c1, c2, p3 font.Point) {
	if !e.svgMarking {
		return
	}
	sub := func(a, b font.Point) font.Point { return font.Point{X: a.X - b.X, Y: a.Y - b.Y} }
	zero := func(v font.Point) bool { return v.X == 0 && v.Y == 0 }
	quad := func(a, c, b font.Point) (font.Point, font.Point) {
		s, t := sub(c, a), sub(b, c)
		if zero(s) {
			s = t
		} else if zero(t) {
			t = s
		}
		return s, t
	}
	t0, t1 := sub(c1, p0), sub(p3, c2)
	if zero(t0) {
		t0, t1 = quad(c1, c2, p3)
	} else if zero(t1) {
		t0, t1 = quad(p0, c1, c2)
	}
	e.svgMark(segCubic, p3, t0, t1)
}

// svgMarkPositions turns the recorded segments into marker positions
// from e.svgMarkPos's end on, as SVGMarkerDataBuilder places them.
func (e *engine) svgMarkPositions() {
	segs := e.svgMarkSegs.Slice()
	if len(segs) == 0 {
		return
	}
	var origin, start, in, out, moveOut font.Point
	last, moveIdx := uint8(segMove), -1
	slope := func(v font.Point) float64 { return math.Atan2(float64(v.Y), float64(v.X)) * 180 / math.Pi }
	update := func(ends bool) {
		if last == segClose {
			out = moveOut
		}
		ia, oa := slope(in), slope(out)
		bisect := func() float64 {
			if math.Abs(ia-oa) > 180 {
				ia += 360
			}
			return (ia + oa) / 2
		}
		var a float64
		switch {
		case last == segClose:
			a = bisect()
		case ends:
			a = ia
		case last == segMove:
			a = oa
		default:
			a = bisect()
		}
		if last == segClose && moveIdx >= 0 {
			e.svgMarkPos.At(moveIdx).angle = float32(a)
		}
		e.svgMarkPos.Last().angle = float32(a)
	}
	for i, s := range segs {
		p, t0, t1 := s.p, s.t0, s.t1
		switch s.kind {
		case segMove, segLine, segClose:
			if s.kind == segClose {
				p = start
			}
			t0 = font.Point{X: p.X - origin.X, Y: p.Y - origin.Y}
			t1 = t0
		}
		out = t0
		if i > 0 {
			kind := uint8(1)
			if i == 1 {
				kind = 0
			}
			e.svgMarkPos.Push(svgMarkPos{p: origin, kind: kind})
			if last == segMove {
				moveIdx, moveOut = e.svgMarkPos.Len()-1, out
			}
			update(s.kind == segMove)
		}
		in, origin = t1, p
		if s.kind == segMove {
			start = p
		} else if s.kind == segClose {
			start = origin
		}
		last = s.kind
	}
	e.svgMarkPos.Push(svgMarkPos{p: origin, kind: 2})
	update(true)
}

// svgMarkers draws the markers of shape c, drawn under ct at group
// opacity alpha, at the positions from e.svgMarkPos[from:].
func (e *engine) svgMarkers(c dom.Ref, ct svgXform, alpha, vw, vh float32, depth, from int) {
	x := e.svgStyle(c).X(e.mem).Paint
	if e.svgMarkerDepth >= 4 || alpha <= 0 {
		return
	}
	var ms [3]dom.Ref
	for i, ref := range x.Markers {
		if ref == 0 {
			continue
		}
		if m := e.svgByID(style.Server(e.mem, ref)); m != 0 && e.doc.NS(m) == dom.NSSVG && string(e.doc.Name(m)) == "marker" {
			ms[i] = m
		}
	}
	if ms == [3]dom.Ref{} {
		return
	}
	geom := e.svgGeom.on
	e.svgGeom.on = false
	e.svgMarkerDepth++
	for i := from; i < e.svgMarkPos.Len(); i++ {
		mp := *e.svgMarkPos.At(i)
		if m := ms[mp.kind]; m != 0 {
			e.svgMarker(m, mp, ct, x.StrokeWidth, alpha, vw, vh, depth)
		}
	}
	e.svgMarkerDepth--
	e.svgGeom.on = geom
}

// svgMarker draws marker m at position mp of a shape drawn under ct with
// stroke width sw (LayoutSVGResourceMarker::MarkerTransformation).
func (e *engine) svgMarker(m dom.Ref, mp svgMarkPos, ct svgXform, sw, alpha, vw, vh float32, depth int) {
	d := e.doc
	mw, mh := float32(3), float32(3)
	if v, ok := e.svgLenOK(m, "markerWidth", vw); ok {
		mw = v
	}
	if v, ok := e.svgLenOK(m, "markerHeight", vh); ok {
		mh = v
	}
	if !(mw > 0 && mh > 0) {
		return
	}
	angle := float64(mp.angle)
	switch v, _ := d.Attr(m, "orient"); string(trimSpaces(v)) {
	case "auto":
	case "auto-start-reverse":
		if mp.kind == 0 {
			angle += 180
		}
	default:
		angle = svgAngle(trimSpaces(v))
	}
	scale := 1.0
	if v, _ := d.Attr(m, "markerUnits"); string(trimSpaces(v)) != "userSpaceOnUse" {
		scale = float64(sw)
	}
	view := e.svgViewport(m, 0, 0, mw, mh)
	rx, ry := view.x(e.svgNumber(m, "refX", 0)), view.y(e.svgNumber(m, "refY", 0))
	sin, cos := math.Sincos(angle * math.Pi / 180)
	ox, oy := float64(mp.p.X), float64(mp.p.Y)
	a, b, cc, dd := cos*scale, sin*scale, -sin*scale, cos*scale
	t := svgXform{a: float32(a), b: float32(b), c: float32(cc), d: float32(dd),
		e: float32(ox - (float64(a*float64(rx)) + float64(cc*float64(ry)))), f: float32(oy - (float64(b*float64(rx)) + float64(dd*float64(ry))))}
	mt := ct.then(t)
	bounds, clip, listClip := e.svgBounds, e.svgClip, e.list.clip
	ok := true
	if v, _ := d.Attr(m, "overflow"); string(trimSpaces(v)) != "visible" && string(trimSpaces(v)) != "auto" {
		ok = e.svgClipBox(mt, 0, 0, mw, mh)
	}
	if ok {
		e.svgChildren(m, mt.then(view), alpha, vw, vh, depth+1)
	}
	e.svgBounds, e.svgClip, e.list.clip = bounds, clip, listClip
}

// svgAngle is an SVG angle: a number of degrees, or with a unit; 0 if
// invalid.
func svgAngle(v []byte) float64 {
	f, n, ok := style.Number(v)
	if !ok {
		return 0
	}
	switch string(v[n:]) {
	case "", "deg":
		return f
	case "rad":
		return f * 180 / math.Pi
	case "grad":
		return f * 0.9
	case "turn":
		return f * 360
	}
	return 0
}

// svgClipBox clips what is drawn next to the box (x, y, w, h) under t,
// without antialiasing, as Chrome clips to a marker's viewport or a
// mask's region.
// It reports false if nothing is left to draw. The caller restores
// e.svgBounds, e.svgClip and e.list.clip.
func (e *engine) svgClipBox(t svgXform, x, y, w, h float32) bool {
	bounds := e.svgBounds
	x0, x1 := t.x(x), t.x(x+w)
	y0, y1 := t.y(y), t.y(y+h)
	if t.axes() && !e.svgClip.ok {
		k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
		k.X, k.Y = snap(min(x0, x1)), snap(min(y0, y1))
		k.W, k.H = max(snap(max(x0, x1))-k.X, 0), max(snap(max(y0, y1))-k.Y, 0)
		e.svgBounds = [4]float32{max(bounds[0], float32(k.X)), max(bounds[1], float32(k.Y)),
			min(bounds[2], float32(k.X+k.W)), min(bounds[3], float32(k.Y+k.H))}
		b := e.svgBounds
		return b[2] > b[0] && b[3] > b[1]
	}
	outer := e.svgClip
	e.svgPathStart(0.2 / max(t.scale(), 1e-6))
	e.svgMove(font.Point{X: x, Y: y})
	e.svgLine(font.Point{X: x + w, Y: y})
	e.svgLine(font.Point{X: x + w, Y: y + h})
	e.svgLine(font.Point{X: x, Y: y + h})
	e.svgClose()
	arena := e.svgArena
	e.svgArena = e.scratch
	e.svgAliased = true
	m := e.svgRaster(t, e.svgPts.Slice(), e.svgSubs.Slice(), false)
	e.svgArena, e.svgAliased = arena, false
	if !m.ok {
		return false
	}
	if outer.ok {
		e.svgApplyClip(m, outer)
	}
	m.region = true
	e.svgClip = m
	// The region's bounds clip the edges of what is drawn through it, as
	// Skia clips them to a complex clip's bounds.
	cov := e.mem.Slice(m.ref, uint32(m.w*m.h))
	rx0, ry0, rx1, ry1 := m.w, m.h, int32(0), int32(0)
	for r := range m.h {
		for i, v := range cov[r*m.w : (r+1)*m.w] {
			if v != 0 {
				rx0, rx1 = min(rx0, int32(i)), max(rx1, int32(i)+1)
				ry0, ry1 = min(ry0, r), max(ry1, r+1)
			}
		}
	}
	b := &e.svgBounds
	b[0], b[1] = max(b[0], float32(m.x+rx0)), max(b[1], float32(m.y+ry0))
	b[2], b[3] = min(b[2], float32(m.x+rx1)), min(b[3], float32(m.y+ry1))
	return b[2] > b[0] && b[3] > b[1]
}
