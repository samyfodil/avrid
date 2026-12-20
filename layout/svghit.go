package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// HitSVG is the element of outer <svg> root's content at point (x, y) of
// its content box, w by h, as Blink's SVG hit test finds it: the last in
// paint order with the point in its fill or stroke, those it paints, as
// pointer-events: visiblePainted has it, in a glyph cell of its text, or
// in its image, and in the clipPath its clip-path names, as
// SVGLayoutSupport::IntersectsClipPath has it; 0 for none. A mask does
// not cut the area that hits.
func (s *SVGMeasure) HitSVG(root dom.Ref, w, h, x, y float32) dom.Ref {
	e := &s.e
	e.svgReady()
	s.scope(root)
	t := e.svgViewport(root, 0, 0, w, h)
	vw, vh := w, h
	if vb, ok := e.svgViewBox(root); ok {
		vw, vh = vb[2], vb[3]
	}
	return s.hitChildren(root, t, vw, vh, x, y, 0)
}

func (s *SVGMeasure) hitChildren(n dom.Ref, t svgXform, vw, vh, x, y float32, depth int) dom.Ref {
	if depth > 32 {
		return 0
	}
	e := &s.e
	d := e.doc
	var hit dom.Ref
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if d.Kind(c) != dom.KindElement || d.NS(c) != dom.NSSVG || e.svgStyle(c).Display == style.DisplayNone {
			continue
		}
		if k := s.hitElement(n, c, e.svgTransform(c, t, vw, vh), vw, vh, x, y, depth); k != 0 {
			hit = k
		}
	}
	return hit
}

// hitElement is hitChildren for child c of n, in space ct, as
// svgElement draws it.
func (s *SVGMeasure) hitElement(n, c dom.Ref, ct svgXform, vw, vh, x, y float32, depth int) dom.Ref {
	e := &s.e
	d := e.doc
	num := func(name string, base float32) float32 { return e.svgLen(c, name, base) }
	inv, ok := ct.invert()
	if !ok {
		return 0
	}
	ux, uy := inv.x(x)+mul(inv.c, y), mul(inv.b, x)+inv.y(y)
	if !s.inClip(c, ct, vw, vh, x, y) {
		return 0
	}
	switch name := d.Name(c); {
	case string(name) == "g", string(name) == "a", string(name) == "switch":
		if k := s.hitChildren(c, ct, vw, vh, x, y, depth+1); k != 0 {
			return k
		}
		// LayoutSVGContainer::NodeAtPoint: a container with
		// pointer-events: bounding-box hits in its box.
		if e.svgHitRules(e.svgStyle(c), false).box {
			if b, ok := s.BBox(c, vw, vh); ok && ux >= b[0] && uy >= b[1] && ux <= b[0]+b[2] && uy <= b[1]+b[3] {
				return c
			}
		}
		return 0
	case string(name) == "use":
		return s.hitChildren(c, ct.then(svgXform{a: 1, d: 1, e: num("x", vw), f: num("y", vh)}), vw, vh, x, y, depth+1)
	case string(name) == "svg", string(name) == "symbol" && string(d.Name(n)) == "use":
		vx, vy := num("x", vw), num("y", vh)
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
			return 0
		}
		if e.svgStyle(c).OverflowX() != style.OverflowVisible && (ux < vx || uy < vy || ux >= vx+w || uy >= vy+h) {
			return 0
		}
		vt := ct.then(e.svgViewport(c, vx, vy, w, h))
		if vb, ok := e.svgViewBox(c); ok {
			w, h = vb[2], vb[3]
		}
		return s.hitChildren(c, vt, w, h, x, y, depth+1)
	case string(name) == "text":
		return s.hitText(c, vw, vh, ux, uy)
	case string(name) == "image":
		if r := e.svgHitRules(e.svgStyle(c), true); !r.fill && !r.stroke && !r.box {
			return 0
		}
		ix, iy, iw, ih := num("x", vw), num("y", vh), num("width", vw), num("height", vh)
		if ux >= ix && uy >= iy && ux < ix+iw && uy < iy+ih {
			return c
		}
		return 0
	default:
		r := e.svgHitRules(e.svgStyle(c), false)
		if r.box {
			if b, ok := s.BBox(c, vw, vh); ok && ux >= b[0] && uy >= b[1] && ux <= b[0]+b[2] && uy <= b[1]+b[3] {
				return c
			}
			return 0
		}
		if r.fill && string(name) != "line" && s.Hit(c, vw, vh, ux, uy, false) {
			return c
		}
		if r.stroke && s.Hit(c, vw, vh, ux, uy, true) {
			return c
		}
		return 0
	}
}

// inClip reports whether point (x, y), outside the space ct of element c,
// is in the clipPath c's clip-path names: in one of its shapes, under the
// clipPath's units and transform, by their clip-rule. A clip-path naming
// no clipPath, or one in a box not computed, cuts nothing. A basic shape
// cuts as svgClipBasic draws it.
func (s *SVGMeasure) inClip(c dom.Ref, ct svgXform, vw, vh, x, y float32) bool {
	e := &s.e
	d := e.doc
	paint := &e.svgStyle(c).X(e.mem).Paint
	ref := paint.ClipPath
	if ref == 0 {
		if paint.ClipShape == 0 {
			return true
		}
		inv, ok := ct.invert()
		if !ok {
			return false
		}
		p, rule, ok := e.svgBasicPath(c, paint.ClipShape, vw, vh)
		in := !ok || scan.Contains(p, rule, inv.x(x)+mul(inv.c, y), mul(inv.b, x)+inv.y(y))
		e.releaseRaster()
		return in
	}
	cp := e.svgByID(style.Server(e.mem, ref))
	if cp == 0 || d.NS(cp) != dom.NSSVG || string(d.Name(cp)) != "clipPath" {
		return true
	}
	t := e.svgTransform(cp, ct, vw, vh)
	if v, _ := d.Attr(cp, "clipPathUnits"); string(trimSpaces(v)) == "objectBoundingBox" {
		b, ok := s.BBox(c, vw, vh)
		if !ok {
			return true
		}
		t = t.then(svgXform{a: b[2], d: b[3], e: b[0], f: b[1]})
	}
	for k := d.FirstChild(cp); k != 0; k = d.Next(k) {
		if s.inClipShape(k, t, vw, vh, x, y, 0) {
			return true
		}
	}
	return false
}

// inClipShape reports whether point (x, y) is in clipPath child k, under
// t, as svgClipShape draws it.
func (s *SVGMeasure) inClipShape(k dom.Ref, t svgXform, vw, vh, x, y float32, depth int) bool {
	e := &s.e
	d := e.doc
	if d.Kind(k) != dom.KindElement || d.NS(k) != dom.NSSVG || depth > 8 {
		return false
	}
	st := e.svgStyle(k)
	if st.Display == style.DisplayNone || st.Flags&style.Hidden != 0 {
		return false
	}
	kt := e.svgTransform(k, t, vw, vh)
	name := d.Name(k)
	if string(name) == "use" {
		ut := kt.then(svgXform{a: 1, d: 1, e: e.svgLen(k, "x", vw), f: e.svgLen(k, "y", vh)})
		for g := d.FirstChild(k); g != 0; g = d.Next(g) {
			if s.inClipShape(g, ut, vw, vh, x, y, depth+1) {
				return true
			}
		}
		return false
	}
	inv, ok := kt.invert()
	if string(name) == "line" || !ok || !s.shape(k, vw, vh) {
		return false
	}
	rule := scan.NonZero
	if st.X(e.mem).Paint.Flags&style.ClipEvenOdd != 0 {
		rule = scan.EvenOdd
	}
	return scan.Contains(&s.path, rule, inv.x(x)+mul(inv.c, y), mul(inv.b, x)+inv.y(y))
}

// hitText is the element of <text> root whose glyph cell user-space
// point (x, y) is in, the last of them; 0 for none.
func (s *SVGMeasure) hitText(root dom.Ref, vw, vh, x, y float32) dom.Ref {
	e := &s.e
	s.scope(root)
	var hit dom.Ref
	for _, g := range s.layText(root, vw, vh) {
		st := e.svgStyle(g.el)
		if r := e.svgHitRules(st, false); !r.fill && !r.stroke && !r.box {
			continue
		}
		asc, desc, _ := e.vmetrics(st)
		cx, adv := g.cell()
		dx, dy := x-cx, y-g.y
		if g.rot {
			dx, dy = dx*g.cos+dy*g.sin, dy*g.cos-dx*g.sin
		}
		if dx >= 0 && dx < adv && dy >= -asc && dy < desc {
			hit = g.el
		}
	}
	return hit
}

// svgHitRules is what of an SVG element styled st hits, as Blink's
// PointerEventsHitRules has it for its pointer-events: its fill, its
// stroke, or its bounding box, each only if painted where the value
// requires it, and only if visible where it requires that. An image
// counts as painted.
type svgHitRules struct{ fill, stroke, box bool }

func (e *engine) svgHitRules(st *style.Style, image bool) svgHitRules {
	x := st.X(e.mem).Paint
	if x.Flags&style.Inert != 0 {
		return svgHitRules{}
	}
	visible := st.Flags&style.Hidden == 0
	fill, stroke := image || x.Flags&style.FillNone == 0, image || x.Flags&style.StrokePainted != 0
	switch style.PointerEvents[int(x.Flags&style.PointerMask)>>style.PointerShift] {
	case "auto", "visiblepainted":
		return svgHitRules{fill: visible && fill, stroke: visible && stroke}
	case "visiblefill":
		return svgHitRules{fill: visible}
	case "visiblestroke":
		return svgHitRules{stroke: visible}
	case "visible":
		return svgHitRules{fill: visible, stroke: visible}
	case "painted":
		return svgHitRules{fill: fill, stroke: stroke}
	case "fill":
		return svgHitRules{fill: true}
	case "stroke":
		return svgHitRules{stroke: true}
	case "all":
		return svgHitRules{fill: true, stroke: true}
	case "bounding-box":
		return svgHitRules{box: true}
	}
	return svgHitRules{}
}
