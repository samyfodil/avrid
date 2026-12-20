package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// An outer <svg> element is a replaced element: its width and height
// attributes are presentational hints for the properties, its viewBox
// gives it a natural aspect ratio, and its content is drawn in its content
// box: rect, circle, ellipse, line, polyline, polygon and path, in g, a,
// switch, use (whose content page.svgUses copies in) and nested svg and
// symbol, filled and stroked with solid colors. Rectangles with square
// corners that keep to the axes become rectangle and shape commands;
// everything else is flattened to polygons and rasterized into a coverage
// mask.

// isSVGRoot reports whether n is an outer <svg> element.
func (e *engine) isSVGRoot(n dom.Ref) bool {
	d := e.doc
	if d.NS(n) != dom.NSSVG || d.Tag(n) != dom.TagSvg {
		return false
	}
	p := d.Parent(n)
	return p == 0 || d.NS(p) != dom.NSSVG
}

// svgViewBox is n's viewBox: its origin and size, ok if the size is
// positive.
func (e *engine) svgViewBox(n dom.Ref) (vb [4]float32, ok bool) {
	v, has := e.doc.Attr(n, "viewBox")
	if !has {
		return vb, false
	}
	k := 0
	for i := range vb {
		k = svgSkip(v, k)
		f, m, ok := style.Number(v[k:])
		if !ok {
			return vb, false
		}
		vb[i], k = float32(f), k+m
	}
	return vb, vb[2] > 0 && vb[3] > 0 && svgSkip(v, k) == len(v)
}

// svgRatio is the natural aspect ratio of outer <svg> n, 0 if none.
func (e *engine) svgRatio(n dom.Ref) float32 {
	if vb, ok := e.svgViewBox(n); ok {
		return vb[2] / vb[3]
	}
	return 0
}

// svgSkip skips whitespace and a comma in v from k.
func svgSkip(v []byte, k int) int {
	comma := false
	for k < len(v) && (isSpace(v[k]) || v[k] == ',' && !comma) {
		comma = comma || v[k] == ','
		k++
	}
	return k
}

// svgXform maps user units to the page: (x, y) to (a*x + c*y + e,
// b*x + d*y + f).
type svgXform struct{ a, b, c, d, e, f float32 }

func (t svgXform) x(v float32) float32 { return mul(v, t.a) + t.e }
func (t svgXform) y(v float32) float32 { return mul(v, t.d) + t.f }

func (t svgXform) apply(p font.Point) font.Point {
	return font.Point{X: mul(t.a, p.X) + mul(t.c, p.Y) + t.e, Y: mul(t.b, p.X) + mul(t.d, p.Y) + t.f}
}

// then is t applied after u.
func (t svgXform) then(u svgXform) svgXform {
	return svgXform{
		a: mul(t.a, u.a) + mul(t.c, u.b), b: mul(t.b, u.a) + mul(t.d, u.b),
		c: mul(t.a, u.c) + mul(t.c, u.d), d: mul(t.b, u.c) + mul(t.d, u.d),
		e: mul(t.a, u.e) + mul(t.c, u.f) + t.e, f: mul(t.b, u.e) + mul(t.d, u.f) + t.f,
	}
}

// axes reports whether t keeps lines parallel to the axes.
func (t svgXform) axes() bool { return t.b == 0 && t.c == 0 }

// scale is how much t scales lengths, on average.
func (t svgXform) scale() float32 {
	return float32(math.Sqrt(math.Abs(float64(mul(t.a, t.d) - mul(t.b, t.c)))))
}

// svgPaint is what an SVG shape is drawn with.
type svgPaint struct {
	fill, stroke uint32 // 0: none
	width        float32
	alpha        float32 // its opacity and that of the groups around
	flags        uint32  // style.Paint.Flags
	miter        float32
	dash         []float32 // style.Paint.Dash, in page memory
	dashOff      float32
	// The paint servers fill and stroke name, if any; fill and stroke
	// are then their fallbacks.
	fillServer, strokeServer pagemem.Ref
	// fill-opacity and stroke-opacity, which fill and stroke include,
	// for the paint servers.
	fillOpacity, strokeOpacity float32
}

// svg draws the content of outer <svg> n into its content box (x, y, w,
// h), clipped to it. A document's root, as an SVG image's, is scaled to
// the box snapped to pixels; an inline root is only moved to its
// snapped corner.
func (e *engine) svg(n dom.Ref, x, y, w, h float32, document bool) {
	e.svgAt(n, x, y, w, h, w, h, document)
}

// svgAt is svg for a document's root laid out at vw×vh, scaled to the
// box's pixels, or to the box itself if e.svgExact.
func (e *engine) svgAt(n dom.Ref, x, y, w, h, vw, vh float32, document bool) {
	if e.dry {
		return
	}
	e.svgReady()
	e.svgClip.ok = false
	// The ids an SVG references are those of its own document: the
	// page's, or an SVG image's.
	top := n
	for p := e.doc.Parent(top); p != 0; p = e.doc.Parent(top) {
		top = p
	}
	if top != e.svgScope {
		e.svgScope, e.svgIDsMade = top, false
	}
	clip := e.list.clip
	c := Cmd{X: snap(x), Y: snap(y)}
	c.W, c.H = max(snap(x+w)-c.X, 0), max(snap(y+h)-c.Y, 0)
	e.svgBounds = [4]float32{float32(c.X), float32(c.Y), float32(c.X + c.W), float32(c.Y + c.H)}
	// SVGRootPainter::TransformToPixelSnappedBorderBox, ImagePainter.
	t := e.svgViewport(n, x, y, vw, vh)
	host := e.svgHost
	e.svgHost = svgXform{a: 1, d: 1, e: float32(c.X), f: float32(c.Y)}
	if !document {
		t.e += float32(c.X) - x
		t.f += float32(c.Y) - y
	} else if vw > 0 && vh > 0 {
		sx, sy := float32(c.W)/vw, float32(c.H)/vh
		if e.svgExact {
			sx, sy = w/vw, h/vh
		}
		t = svgXform{a: sx, d: sy, e: float32(float32(c.X) - mul(x, sx)), f: float32(float32(c.Y) - mul(y, sy))}.then(t)
		e.svgHost.a, e.svgHost.d = sx, sy
	}
	if vb, ok := e.svgViewBox(n); ok {
		vw, vh = vb[2], vb[3]
	}
	// LayoutSVGRoot::ShouldApplyViewportClip. Unclipped, its content is
	// still drawn in a transform of its own, which keeps cc from folding
	// an opacity around it as a clip does; but where the transform does
	// nothing, at the very corner of the space it is drawn in, which an
	// inline root, drawn before it is placed, cannot tell.
	k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
	if s := e.styleOf(n); document || s.OverflowX() != style.OverflowVisible {
		k.X, k.Y, k.W, k.H = c.X, c.Y, c.W, c.H
	} else {
		e.svgBounds = [4]float32{-svgOpen, -svgOpen, svgOpen, svgOpen}
		k.X, k.Y, k.W, k.H = -svgOpen, -svgOpen, 2*svgOpen, 2*svgOpen
	}
	e.svgChildren(n, t, 1, vw, vh, 0)
	e.list.clip = clip
	e.svgHost = host
}

// svgOpen is how far the clip of an SVG root whose overflow shows reaches
// each way.
const svgOpen = 1 << 29

// svgViewport is the transform that fits viewport element n's viewBox
// into (x, y, w, h) as its preserveAspectRatio says.
func (e *engine) svgViewport(n dom.Ref, x, y, w, h float32) svgXform {
	vb, ok := e.svgViewBox(n)
	if !ok {
		return svgXform{a: 1, d: 1, e: x, f: y}
	}
	sx, sy := w/vb[2], h/vb[3]
	ax, ay, slice := e.svgAspect(n)
	if ax >= 0 {
		s := min(sx, sy)
		if slice {
			s = max(sx, sy)
		}
		sx, sy = s, s
	}
	t := svgXform{a: sx, d: sy, e: x - mul(vb[0], sx), f: y - mul(vb[1], sy)}
	if ax > 0 {
		t.e += mul(w-mul(vb[2], sx), float32(ax)) / 2
	}
	if ay > 0 {
		t.f += mul(h-mul(vb[3], sy), float32(ay)) / 2
	}
	return t
}

// svgAspect is n's preserveAspectRatio: the alignment across and down,
// 0 min, 1 mid, 2 max, ax -1 for none; and whether it slices.
func (e *engine) svgAspect(n dom.Ref) (ax, ay int, slice bool) {
	ax, ay = 1, 1
	if v, has := e.doc.Attr(n, "preserveAspectRatio"); has {
		v = trimSpaces(v)
		if len(v) >= 4 && string(v[:4]) == "none" {
			ax = -1
		} else if len(v) >= 8 && v[0] == 'x' && v[4] == 'Y' {
			ax, ay = svgAlign(v[1:4]), svgAlign(v[5:8])
			if ax < 0 || ay < 0 {
				ax, ay = 1, 1
			}
			rest := trimSpaces(v[8:])
			slice = string(rest) == "slice"
		}
	}
	return ax, ay, slice
}

func svgAlign(v []byte) int {
	switch {
	case string(v) == "Min":
		return 0
	case string(v) == "Mid":
		return 1
	case string(v) == "Max":
		return 2
	}
	return -1
}

// svgChildren draws the children of SVG element n under transform t and
// group opacity alpha, in a viewport vw by vh user units for percentages.
func (e *engine) svgChildren(n dom.Ref, t svgXform, alpha float32, vw, vh float32, depth int) {
	if depth > 32 {
		return
	}
	d := e.doc
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if d.Kind(c) != dom.KindElement || d.NS(c) != dom.NSSVG || e.svgStyle(c).Display == style.DisplayNone {
			continue
		}
		ct := e.svgTransform(c, t, vw, vh)
		clip, bounds, listClip := e.svgClip, e.svgBounds, e.list.clip
		if e.svgClipFor(c, ct, vw, vh) {
			bkey := e.svgBlendStart(c)
			m := e.svgMaskOf(c)
			var mrec int
			var mkey uint32
			mgeom := e.svgGeom
			if m != 0 {
				mrec, mkey = e.svgLayerStart()
				e.svgGeom = svgGeom{on: true}
			}
			rec, key := e.svgFilterStart(c)
			outer := e.svgGeom
			if rec >= 0 {
				e.svgGeom = svgGeom{on: true}
				e.svgFilters++
			}
			e.svgElement(n, c, ct, alpha, vw, vh, depth)
			if rec >= 0 {
				e.svgFilters--
				e.svgFilterEnd(c, rec, key, ct)
				outer.add(e.svgGeom)
				e.svgGeom = outer
			}
			if m != 0 {
				g := e.svgGeom
				mt := ct
				if string(d.Name(c)) == "use" {
					// A use's x and y move its own user space.
					mt = ct.then(svgXform{a: 1, d: 1, e: e.svgLen(c, "x", vw), f: e.svgLen(c, "y", vh)})
				}
				e.svgMaskEnd(c, m, mrec, mkey, mt, g, vw, vh, depth)
				mgeom.add(g)
				e.svgGeom = mgeom
			}
			e.list.setKey(bkey)
		}
		e.svgClip, e.svgBounds, e.list.clip = clip, bounds, listClip
	}
}

// svgBlendStart opens a paint group for element c if it has a blend
// mode, which blends into what the stacking context around the SVG root
// draws, as Blink isolates it, and returns the key to go back to.
func (e *engine) svgBlendStart(c dom.Ref) uint32 {
	key := e.list.key
	s := e.svgStyle(c)
	if s.Ext == 0 || s.X(e.mem).Blend == 0 || e.svgPatterns > 0 {
		return key
	}
	g := e.newGroup(key/nPhases, uint8(key%nPhases), 0, 255, false)
	e.groups.At(int(g)).blend = s.X(e.mem).Blend
	e.groups.At(int(e.sc)).isolate = true
	e.list.setKey(g*nPhases + phaseInline)
	return key
}

// svgFilterStart opens a paint group for element c if it is filtered,
// painted in its place among the commands around it, and returns the
// stream index of its layer record, or -1, and the key to go back to.
func (e *engine) svgFilterStart(c dom.Ref) (rec int, key uint32) {
	s := e.svgStyle(c)
	key = e.list.key
	if s.Ext == 0 || len(style.Filters(e.mem, s.X(e.mem).Filter)) == 0 {
		return -1, key
	}
	g := e.newGroup(key/nPhases, uint8(key%nPhases), 0, 255, false)
	e.list.setKey(g*nPhases + phaseInline)
	rec = e.list.add(cmdXform, 0, 0, 0, 0, 0, 0)
	e.groups.At(int(g)).xform = uint32(rec + 1)
	return rec, key
}

// svgGeom is the bounds, on the canvas, of the shapes drawn while on,
// without their strokes: the bounding box of the element being drawn.
type svgGeom struct {
	on, ok         bool
	x0, y0, x1, y1 float32
}

func (g *svgGeom) point(x, y float32) {
	if !g.ok {
		g.x0, g.y0, g.x1, g.y1, g.ok = x, y, x, y, true
		return
	}
	g.x0, g.y0, g.x1, g.y1 = min(g.x0, x), min(g.y0, y), max(g.x1, x), max(g.y1, y)
}

// add takes in the bounds of h, if g is on.
func (g *svgGeom) add(h svgGeom) {
	if g.on && h.ok {
		g.point(h.x0, h.y0)
		g.point(h.x1, h.y1)
	}
}

// svgFilterEnd closes the group of filtered element c. Its filters are
// measured from its bounding box, without strokes, in c's user space,
// which ct maps to the canvas; its layer takes in all it draws.
func (e *engine) svgFilterEnd(c dom.Ref, rec int, key uint32, ct svgXform) {
	e.list.setKey(key)
	x0, y0, x1, y1 := int32(math.MaxInt32), int32(math.MaxInt32), int32(math.MinInt32), int32(math.MinInt32)
	cmds := e.list.Cmds.Slice()[rec+1:]
	for i := range cmds {
		if k := &cmds[i]; k.Draws() {
			x0, y0, x1, y1 = min(x0, k.X), min(y0, k.Y), max(x1, k.X+k.W), max(y1, k.Y+k.H)
		}
	}
	if x1 <= x0 || y1 <= y0 {
		return
	}
	g := e.svgGeom
	if !g.ok || g.x1 <= g.x0 || g.y1 <= g.y0 {
		g = svgGeom{ok: true, x0: float32(x0), y0: float32(y0), x1: float32(x1), y1: float32(y1)}
	}
	x0, y0 = int32(math.Floor(float64(g.x0))), int32(math.Floor(float64(g.y0)))
	x1, y1 = int32(math.Ceil(float64(g.x1))), int32(math.Ceil(float64(g.y1)))
	r := e.list.Cmds.At(rec)
	r.X, r.Y, r.W, r.H = x0, y0, x1-x0, y1-y0
	r.Mask = e.frame.Alloc(uint32(unsafe.Sizeof(Xform{})), 4)
	xf := (*Xform)(e.mem.Ptr(r.Mask))
	s := ct.scale()
	if !(s > 1e-6) {
		s = 1
	}
	drawing := e.svgDrawing
	e.svgDrawing = true
	e.filterOrigin = [2]float32{(ct.e - float32(x0)) / s, (ct.f - float32(y0)) / s}
	e.filterBox = [2]float32{(g.x0 - float32(x0)) / s, (g.y0 - float32(y0)) / s}
	xf.M = [6]float32{1, 0, 0, 1, 0, 0}
	xf.Filter = e.filterList(e.svgStyle(c).X(e.mem).Filter, (g.x1-g.x0)/s, (g.y1-g.y0)/s)
	if s != 1 {
		xf.Filter = e.scaleFilters(xf.Filter, s)
	}
	e.svgDrawing, e.filterOrigin, e.filterBox = drawing, [2]float32{}, [2]float32{}
}

// svgElement draws element c, a child of n, under transform ct.
func (e *engine) svgElement(n, c dom.Ref, ct svgXform, alpha, vw, vh float32, depth int) {
	d := e.doc
	p := e.svgPaintOf(c, alpha)
	num := func(name string, base float32) float32 { return e.svgLen(c, name, base) }
	switch name := d.Name(c); {
	case string(name) == "g", string(name) == "a", string(name) == "switch":
		e.svgChildren(c, ct, p.alpha, vw, vh, depth+1)
	case string(name) == "use":
		e.svgChildren(c, ct.then(svgXform{a: 1, d: 1, e: num("x", vw), f: num("y", vh)}), p.alpha, vw, vh, depth+1)
	case string(name) == "svg", string(name) == "symbol" && string(d.Name(n)) == "use":
		// A symbol is drawn as the content of a <use>, which sizes it.
		x, y := num("x", vw), num("y", vh)
		w, h := vw, vh
		sized := c
		if string(name) == "symbol" {
			sized = n
		}
		if _, has := d.Attr(sized, "width"); has {
			w = e.svgLen(sized, "width", vw)
		}
		if _, has := d.Attr(sized, "height"); has {
			h = e.svgLen(sized, "height", vh)
		}
		if w <= 0 || h <= 0 {
			return
		}
		bounds, clip := e.svgBounds, e.list.clip
		if ct.axes() {
			x0, x1 := ct.x(x), ct.x(x+w)
			y0, y1 := ct.y(y), ct.y(y+h)
			k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
			k.X, k.Y = snap(min(x0, x1)), snap(min(y0, y1))
			k.W, k.H = max(snap(max(x0, x1))-k.X, 0), max(snap(max(y0, y1))-k.Y, 0)
			e.svgBounds = [4]float32{max(bounds[0], float32(k.X)), max(bounds[1], float32(k.Y)),
				min(bounds[2], float32(k.X+k.W)), min(bounds[3], float32(k.Y+k.H))}
		}
		vt := ct.then(e.svgViewport(c, x, y, w, h))
		if vb, ok := e.svgViewBox(c); ok {
			w, h = vb[2], vb[3]
		}
		e.svgChildren(c, vt, p.alpha, w, h, depth+1)
		e.svgBounds, e.list.clip = bounds, clip
	case string(name) == "text":
		e.svgText(c, ct, p.alpha, vw, vh)
	case string(name) == "image":
		if e.svgStyle(c).Flags&style.Hidden == 0 {
			e.svgImageEl(c, ct, p.alpha, vw, vh)
		}
	default:
		fast := ct.axes() && p.dash == nil && p.fillServer == 0 && p.strokeServer == 0 && !e.svgClip.ok
		box, round, ok := e.svgBoxOf(c, name, vw, vh)
		if ok && fast && svgFastJoins(p, round) && svgOnPixels(ct, p, box) {
			e.svgEllipseRect(ct, p, box[0], box[1], box[2], box[3], round[0], round[1])
		} else if e.svgMarkable(c, name) {
			e.svgMarking = true
			e.svgMarkSegs.Truncate(0)
			ok := e.svgShape(c, name, ct, vw, vh)
			e.svgMarking = false
			from := e.svgMarkPos.Len()
			if ok {
				e.svgMarkPositions()
				if string(name) == "line" {
					p.fill, p.fillServer = 0, 0
				}
				e.svgDraw(ct, p, vw, vh)
				e.svgMarkers(c, ct, p.alpha, vw, vh, depth, from)
			}
			e.svgMarkPos.Truncate(from)
		} else if e.svgShape(c, name, ct, vw, vh) {
			if string(name) == "line" {
				p.fill, p.fillServer = 0, 0
			}
			// LayoutSVGRect::DefinitelyHasSimpleStroke.
			e.svgFrame = string(name) == "rect" && round[0] <= 0 && round[1] <= 0 && ct.axes() &&
				p.dash == nil && p.flags&(style.JoinRound|style.JoinBevel|style.NonScalingStroke) == 0 && p.miter >= 1.5
			e.svgFillRect = string(name) == "rect" && round[0] <= 0 && round[1] <= 0 && ct.axes()
			e.svgDraw(ct, p, vw, vh)
			e.svgFrame, e.svgFillRect = false, false
		}
	}
}

// svgMarkable reports whether c is a path, line, polyline or polygon
// with a marker property.
func (e *engine) svgMarkable(c dom.Ref, name []byte) bool {
	switch string(name) {
	case "path", "line", "polyline", "polygon":
		return e.svgStyle(c).X(e.mem).Paint.Markers != [3]pagemem.Ref{}
	}
	return false
}

// svgBoxOf is the box (x, y, width, height) and corner radii of a
// <rect>, <circle> or <ellipse>, ok if c is one.
func (e *engine) svgBoxOf(c dom.Ref, name []byte, vw, vh float32) (box [4]float32, round [2]float32, ok bool) {
	num := func(name string, base float32) float32 { return e.svgLen(c, name, base) }
	switch string(name) {
	case "rect":
		x, y := num("x", vw), num("y", vh)
		w, h := num("width", vw), num("height", vh)
		rx, hasX := e.svgLenOK(c, "rx", vw)
		ry, hasY := e.svgLenOK(c, "ry", vh)
		if !hasX {
			rx = ry
		}
		if !hasY {
			ry = rx
		}
		rx, ry = min(max(rx, 0), w/2), min(max(ry, 0), h/2)
		return [4]float32{x, y, w, h}, [2]float32{rx, ry}, true
	case "circle":
		r := num("r", svgDiag(vw, vh))
		cx, cy := num("cx", vw), num("cy", vh)
		return [4]float32{cx - r, cy - r, 2 * r, 2 * r}, [2]float32{r, r}, true
	case "ellipse":
		rx, ry := num("rx", vw), num("ry", vh)
		cx, cy := num("cx", vw), num("cy", vh)
		return [4]float32{cx - rx, cy - ry, 2 * rx, 2 * ry}, [2]float32{rx, ry}, true
	}
	return box, round, false
}

// svgDiag is the length percentages of a diagonal measure resolve
// against in a viewport vw by vh.
func svgDiag(vw, vh float32) float32 {
	return float32(math.Sqrt(float64(mul(vw, vw)+mul(vh, vh)) / 2))
}

// svgShape starts a shape and builds the geometry of basic shape or path
// c, to be drawn under t; ok if c is one with any.
func (e *engine) svgShape(c dom.Ref, name []byte, t svgXform, vw, vh float32) bool {
	d := e.doc
	num := func(name string, base float32) float32 { return e.svgLen(c, name, base) }
	e.svgPathStart(0.2 / max(t.scale(), 1e-6))
	switch string(name) {
	case "rect", "circle", "ellipse":
		box, round, _ := e.svgBoxOf(c, name, vw, vh)
		if !(box[2] > 0 && box[3] > 0) {
			return false
		}
		if string(name) == "rect" {
			e.svgRoundRect(box[0], box[1], box[2], box[3], round[0], round[1])
		} else {
			e.svgEllipse(box[0]+round[0], box[1]+round[1], round[0], round[1])
		}
	case "line":
		e.svgMove(font.Point{X: num("x1", vw), Y: num("y1", vh)})
		e.svgLine(font.Point{X: num("x2", vw), Y: num("y2", vh)})
	case "polyline", "polygon":
		v, _ := d.Attr(c, "points")
		e.svgPoints(v)
		if string(name) == "polygon" {
			e.svgClose()
		}
	case "path":
		v, _ := d.Attr(c, "d")
		e.svgPathData(v)
	default:
		return false
	}
	return true
}

// svgEllipseRect fills and strokes the rectangle (x, y, w, h) with
// corners rounded rx by ry in user units.
func (e *engine) svgEllipseRect(t svgXform, p svgPaint, x, y, w, h, rx, ry float32) {
	if w <= 0 || h <= 0 {
		return
	}
	x0, y0, x1, y1 := t.x(x), t.y(y), t.x(x+w), t.y(y+h)
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	if e.svgGeom.on {
		e.svgGeom.point(x0, y0)
		e.svgGeom.point(x1, y1)
	}
	rx, ry = mul(rx, abs32(t.a)), mul(ry, abs32(t.d))
	if c := svgAlpha(p.fill, p.alpha); c != 0 {
		e.svgBox(x0, y0, x1, y1, rx, ry, c, 0)
	}
	if c := svgAlpha(p.stroke, p.alpha); c != 0 && p.width > 0 {
		sw := p.width * (abs32(t.a) + abs32(t.d)) / 2
		// A rectangle's corners, mitred, stay square outside.
		orx, ory := rx+sw/2, ry+sw/2
		if (rx <= 0 || ry <= 0) && p.flags&style.JoinRound == 0 {
			orx, ory = 0, 0
		}
		e.svgBox(x0-sw/2, y0-sw/2, x1+sw/2, y1+sw/2, orx, ory, c, sw)
	}
}

// svgOnPixels reports whether box x, y, w, h, and its stroke, under t,
// have their edges on whole pixels, where svgEllipseRect, which snaps
// them, draws what the rasterizer would; or whether it is too big for
// the rasterizer, snapping being better than nothing.
func svgOnPixels(t svgXform, p svgPaint, b [4]float32) bool {
	sw := p.width * (abs32(t.a) + abs32(t.d)) / 2
	if mul(abs32(mul(b[2], t.a))+sw+3, abs32(mul(b[3], t.d))+sw+1) > svgMaxArea {
		return true
	}
	whole := func(v float32) bool { return abs32(float32(v)-float32(math.Round(float64(v)))) < 1e-3 }
	if !whole(t.x(b[0])) || !whole(t.y(b[1])) || !whole(t.x(b[0]+b[2])) || !whole(t.y(b[1]+b[3])) {
		return false
	}
	return p.stroke == 0 || p.width <= 0 || whole(sw/2)
}

// svgFastJoins reports whether svgEllipseRect draws a box with radii
// round as Skia draws it: a box with square corners, its stroke's joins
// round or mitred within the miter limit at a right angle. Skia fills and
// strokes a rounded box's path whole, which the corner tiles of a shape
// and a band between two rounded boxes do not cover alike.
func svgFastJoins(p svgPaint, round [2]float32) bool {
	if round[0] > 0 && round[1] > 0 {
		return false
	}
	if p.stroke == 0 || p.width <= 0 {
		return true
	}
	return p.flags&style.JoinRound != 0 || p.flags&style.JoinBevel == 0 && p.miter >= math.Sqrt2
}

// svgBox draws the box (x0, y0)-(x1, y1) with corners rx by ry in color c,
// or, with ring > 0, only its outer band ring wide.
func (e *engine) svgBox(x0, y0, x1, y1, rx, ry float32, c uint32, ring float32) {
	ix0, iy0, ix1, iy1 := snap(x0), snap(y0), snap(x1), snap(y1)
	if ix1 <= ix0 || iy1 <= iy0 {
		return
	}
	if rx <= 0 || ry <= 0 {
		if ring <= 0 || 2*ring >= x1-x0 || 2*ring >= y1-y0 {
			e.rect(x0, y0, x1-x0, y1-y0, c)
			return
		}
		e.rect(x0, y0, x1-x0, ring, c)
		e.rect(x0, y1-ring, x1-x0, ring, c)
		e.rect(x0, y0+ring, ring, y1-y0-2*ring, c)
		e.rect(x1-ring, y0+ring, ring, y1-y0-2*ring, c)
		return
	}
	r := [4][2]float32{{rx, ry}, {rx, ry}, {rx, ry}, {rx, ry}}
	if ring <= 0 || 2*ring >= x1-x0 || 2*ring >= y1-y0 {
		e.shape(ix0, iy0, ix1, iy1, &r, c, nil, 0)
		return
	}
	k := snap(ring)
	hole := [4]int32{k, k, k, k}
	e.shape(ix0, iy0, ix1, iy1, &r, c, &hole, 0)
}

// svgAlpha is color c with its alpha scaled by a.
func svgAlpha(c uint32, a float32) uint32 {
	if c>>24 == 0 || a <= 0 {
		return 0
	}
	if a >= 1 {
		return c
	}
	return c&0xffffff | uint32(mul(float32(c>>24), a)+0.5)<<24
}

// svgPaintOf is the paint SVG element c draws with, inside groups of
// opacity alpha.
func (e *engine) svgPaintOf(c dom.Ref, alpha float32) svgPaint {
	s := e.svgStyle(c)
	x := s.X(e.mem).Paint
	p := svgPaint{fill: svgAlpha(x.Fill, x.FillOpacity), stroke: svgAlpha(x.Stroke, x.StrokeOpacity),
		width: x.StrokeWidth, alpha: alpha * s.Opacity, flags: x.Flags, miter: x.MiterLimit,
		dash: style.Dashes(e.mem, x.Dash), dashOff: x.DashOffset, fillServer: x.FillServer, strokeServer: x.StrokeServer,
		fillOpacity: x.FillOpacity, strokeOpacity: x.StrokeOpacity}
	if s.Flags&style.Hidden != 0 {
		p.fill, p.stroke, p.fillServer, p.strokeServer = 0, 0, 0, 0
	}
	return p
}

// svgLen is SVG element c's length attribute name, in user units, with
// percentages of base; 0 if missing or invalid.
func (e *engine) svgLen(c dom.Ref, name string, base float32) float32 {
	f, _ := e.svgLenOK(c, name, base)
	return f
}

func (e *engine) svgLenOK(c dom.Ref, name string, base float32) (float32, bool) {
	v, ok := e.doc.Attr(c, name)
	if !ok {
		return 0, false
	}
	v = trimSpaces(v)
	f, n, ok := style.Number(v)
	if !ok {
		return 0, false
	}
	switch u := v[n:]; string(u) {
	case "", "px":
	case "%":
		f *= float64(base) / 100
	case "em":
		f *= float64(e.svgStyle(c).Size)
	case "ex":
		f *= float64(e.svgStyle(c).Size) / 2
	default:
		k, ok := absUnit(u)
		if !ok {
			return 0, false
		}
		f *= k
	}
	return float32(max(min(f, 1e7), -1e7)), true
}

// absUnit is the size in pixels of absolute length unit u.
func absUnit(u []byte) (float64, bool) {
	switch string(u) {
	case "in":
		return 96, true
	case "cm":
		return 96 / 2.54, true
	case "mm":
		return 96 / 25.4, true
	case "q":
		return 96 / 101.6, true
	case "pt":
		return 96.0 / 72, true
	case "pc":
		return 16, true
	}
	return 0, false
}

// svgNatural is the natural size of SVG image root, each 0 if it has
// none, and its natural ratio, 0 if none.
func (e *engine) svgNatural(root dom.Ref) (w, h, ratio float32) {
	size := func(name string) float32 {
		v, ok := e.doc.Attr(root, name)
		if v = trimSpaces(v); !ok || len(v) == 0 || v[len(v)-1] == '%' {
			return 0
		}
		f, _ := e.svgLenOK(root, name, 0)
		return max(f, 0)
	}
	w, h, ratio = size("width"), size("height"), e.svgRatio(root)
	switch {
	case w > 0 && h > 0:
		ratio = w / h
	case w > 0 && ratio > 0:
		h = w / ratio
	case h > 0 && ratio > 0:
		w = h * ratio
	}
	return w, h, ratio
}

// svgTransform is t with SVG element c's transform attribute applied
// inside it; an invalid one is ignored.
func (e *engine) svgTransform(c dom.Ref, t svgXform, vw, vh float32) svgXform {
	x := e.svgStyle(c).X(e.mem)
	styled := e.doc.Aux(c) != 0
	var am svgXform
	attr := false
	if !styled || x.Space&style.TransformAttr != 0 {
		if v, has := e.doc.Attr(c, "transform"); has {
			am, attr = svgParseTransform(v)
		}
	}
	if !styled {
		if attr {
			return t.then(am)
		}
		return t
	}
	css := x.Transform&(style.TransformFn|style.TransformMove|style.TransformRotate|style.TransformScale) != 0
	origin := x.Origin != [2]float32{} || x.OriginPct != [2]float32{}
	if !css && (!attr || !origin) {
		if attr {
			return t.then(am)
		}
		return t
	}
	// SVGElement::CalculateTransform: translate, rotate, scale and the
	// transform, which the attribute is a presentation attribute of,
	// about the origin in the reference box transform-box names.
	box := e.svgRefBox(c, x, vw, vh)
	m := svgXform{a: 1, d: 1}
	if css {
		a := x.Affine(e.mem, box[2], box[3])
		m = svgXform{a: a[0], b: a[1], c: a[2], d: a[3], e: a[4], f: a[5]}
		if box[0] != 0 || box[1] != 0 {
			m = svgXform{a: 1, d: 1, e: box[0], f: box[1]}.then(m).then(svgXform{a: 1, d: 1, e: -box[0], f: -box[1]})
		}
	}
	if attr {
		ox, oy := box[0]+x.Origin[0]+x.OriginPct[0]*box[2]/100, box[1]+x.Origin[1]+x.OriginPct[1]*box[3]/100
		if ox != 0 || oy != 0 {
			am = svgXform{a: 1, d: 1, e: ox, f: oy}.then(am).then(svgXform{a: 1, d: 1, e: -ox, f: -oy})
		}
		m = m.then(am)
	}
	return t.then(m)
}

// svgRefBox is the reference box of element c's transform, extended x,
// as TransformHelper::ComputeReferenceBox finds it: its fill box (for a
// content or fill box, and as its stroke box for a border or stroke box)
// or its viewport's size, vw by vh, at the origin.
func (e *engine) svgRefBox(c dom.Ref, x *style.Ext, vw, vh float32) [4]float32 {
	switch style.TransformBoxes[int(x.Space&style.TransformBoxMask)>>style.TransformBoxShift] {
	case "view-box":
		return [4]float32{0, 0, vw, vh}
	}
	if b, _, ok := e.svgBoxOf(c, e.doc.Name(c), vw, vh); ok {
		return b
	}
	m := NewSVGMeasure(e.doc, e.fc, e.res, e.scratch)
	b, _ := m.BBox(c, vw, vh)
	return b
}

// SVGTransformAttr is the matrix transform list v comes to, a, b, c, d,
// e and f; not ok if v is invalid.
func SVGTransformAttr(v []byte) ([6]float32, bool) {
	t, ok := svgParseTransform(v)
	return [6]float32{t.a, t.b, t.c, t.d, t.e, t.f}, ok
}

// svgParseTransform reads a transform list.
func svgParseTransform(v []byte) (svgXform, bool) {
	m := svgXform{a: 1, d: 1}
	k := 0
	for {
		k = svgSkip(v, k)
		if k == len(v) {
			return m, true
		}
		j := k
		for j < len(v) && v[j] != '(' && !isSpace(v[j]) {
			j++
		}
		fn := v[k:j]
		for j < len(v) && isSpace(v[j]) {
			j++
		}
		if j == len(v) || v[j] != '(' {
			return m, false
		}
		var args [6]float32
		na := 0
		j++
		for {
			j = svgSkip(v, j)
			if j < len(v) && v[j] == ')' {
				j++
				break
			}
			f, n, ok := style.Number(v[j:])
			if !ok || na == len(args) {
				return m, false
			}
			args[na], na, j = float32(f), na+1, j+n
		}
		k = j
		var u svgXform
		switch {
		case string(fn) == "translate" && (na == 1 || na == 2):
			u = svgXform{a: 1, d: 1, e: args[0], f: args[1]}
		case string(fn) == "scale" && (na == 1 || na == 2):
			if na == 1 {
				args[1] = args[0]
			}
			u = svgXform{a: args[0], d: args[1]}
		case string(fn) == "matrix" && na == 6:
			u = svgXform{args[0], args[1], args[2], args[3], args[4], args[5]}
		case string(fn) == "rotate" && (na == 1 || na == 3):
			sin, cos := style.SinCosDegrees(float64(args[0]))
			r := svgXform{a: float32(cos), b: float32(sin), c: float32(-sin), d: float32(cos)}
			if na == 3 {
				cx, cy := args[1], args[2]
				r = svgXform{a: 1, d: 1, e: cx, f: cy}.then(r).then(svgXform{a: 1, d: 1, e: -cx, f: -cy})
			}
			u = r
		case string(fn) == "skewX" && na == 1:
			u = svgXform{a: 1, d: 1, c: float32(math.Tan(float64(args[0]) * math.Pi / 180))}
		case string(fn) == "skewY" && na == 1:
			u = svgXform{a: 1, d: 1, b: float32(math.Tan(float64(args[0]) * math.Pi / 180))}
		default:
			return m, false
		}
		m = m.then(u)
	}
}

func trimSpaces(v []byte) []byte {
	for len(v) > 0 && isSpace(v[0]) {
		v = v[1:]
	}
	for len(v) > 0 && isSpace(v[len(v)-1]) {
		v = v[:len(v)-1]
	}
	return v
}

// svgNoStyle stands in for the style of an element the cascade left
// unstyled.
var svgNoStyle = func() style.Style {
	s := style.Root()
	s.Display = style.DisplayNone
	return s
}()

// svgStyle is the style of SVG element n, or svgNoStyle if it has none.
func (e *engine) svgStyle(n dom.Ref) *style.Style {
	if e.doc.Aux(n) == 0 {
		return &svgNoStyle
	}
	return e.styleOf(n)
}

// svgReady makes the buffers SVG shapes are built and drawn in.
func (e *engine) svgReady() {
	if e.svgPts.Cap() != 0 {
		return
	}
	e.svgPts = pagemem.NewVec[font.Point](e.scratch, 256)
	e.svgSubs = pagemem.NewVec[svgSub](e.scratch, 16)
	e.svgCurve = pagemem.NewVec[svgSeg](e.scratch, 64)
	e.svgGlyphs = pagemem.NewVec[svgGlyph](e.scratch, 64)
	e.svgNums = pagemem.NewVec[float32](e.scratch, 16)
	e.svgFrames = pagemem.NewVec[svgPosFrame](e.scratch, 4)
	e.svgOut = font.NewOutliner(e.scratch)
	e.svgClipMasks = pagemem.NewVec[svgMask](e.scratch, 8)
	e.svgMarkSegs = pagemem.NewVec[svgMarkSeg](e.scratch, 16)
	e.svgMarkPos = pagemem.NewVec[svgMarkPos](e.scratch, 16)
	e.svgRegion = pagemem.NewVec[byte](e.scratch, 256)
	e.svgArena = e.frame
	e.svgRefills = pagemem.NewVec[svgRefill](e.frame, 8)
}
