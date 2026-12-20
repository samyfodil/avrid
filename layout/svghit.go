package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// HitSVG is the element of outer <svg> root's content at point (x, y) of
// its content box, w by h, as Blink's SVG hit test finds it: the last in
// paint order with the point in its fill or stroke, those it paints, as
// pointer-events: visiblePainted has it, in a glyph cell of its text, or
// in its image; 0 for none. A clip-path or mask does not cut the area
// that hits.
func (s *SVGMeasure) HitSVG(root dom.Ref, w, h, x, y float32) dom.Ref {
	e := &s.e
	e.svgReady()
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
		if k := s.hitElement(n, c, e.svgTransform(c, t), vw, vh, x, y, depth); k != 0 {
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
	switch name := d.Name(c); {
	case string(name) == "g", string(name) == "a", string(name) == "switch":
		return s.hitChildren(c, ct, vw, vh, x, y, depth+1)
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
		if !e.hittable(e.svgStyle(c)) {
			return 0
		}
		ix, iy, iw, ih := num("x", vw), num("y", vh), num("width", vw), num("height", vh)
		if ux >= ix && uy >= iy && ux < ix+iw && uy < iy+ih {
			return c
		}
		return 0
	default:
		if !e.hittable(e.svgStyle(c)) {
			return 0
		}
		p := e.svgPaintOf(c, 1)
		if string(name) != "line" && (p.fill != 0 || p.fillServer != 0) && s.Hit(c, vw, vh, ux, uy, false) {
			return c
		}
		if (p.stroke != 0 || p.strokeServer != 0) && s.Hit(c, vw, vh, ux, uy, true) {
			return c
		}
		return 0
	}
}

// hitText is the element of <text> root whose glyph cell user-space
// point (x, y) is in, the last of them; 0 for none.
func (s *SVGMeasure) hitText(root dom.Ref, vw, vh, x, y float32) dom.Ref {
	e := &s.e
	s.scope(root)
	var hit dom.Ref
	for _, g := range s.layText(root, vw, vh) {
		st := e.svgStyle(g.el)
		if !e.hittable(st) {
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
