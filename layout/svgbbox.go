package layout

import (
	"math"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// BBox is the bounding box of SVG element n in its user space, as
// getBBox gives it: a shape's geometry without its stroke, text's glyph
// cells, an image's or foreignObject's box, and for a container the union
// of its children's boxes in its space. It is not ok for an element with
// none.
func (s *SVGMeasure) BBox(n dom.Ref, vw, vh float32) (box [4]float32, ok bool) {
	e := &s.e
	if !e.doc.IsElement(n) || e.doc.NS(n) != dom.NSSVG || e.svgStyle(n).Display == style.DisplayNone {
		return box, false
	}
	e.svgReady()
	s.scope(n)
	return s.bbox(n, vw, vh, 0)
}

// scope makes the elements of n's tree the ones references find.
func (s *SVGMeasure) scope(n dom.Ref) {
	e := &s.e
	top := n
	for p := e.doc.Parent(top); p != 0; p = e.doc.Parent(top) {
		top = p
	}
	if top != e.svgScope {
		e.svgScope, e.svgIDsMade = top, false
	}
}

func (s *SVGMeasure) bbox(n dom.Ref, vw, vh float32, depth int) (box [4]float32, ok bool) {
	e := &s.e
	d := e.doc
	num := func(name string, base float32) float32 { return e.svgLen(n, name, base) }
	switch name := d.Name(n); string(name) {
	case "rect", "circle", "ellipse":
		b, _, _ := e.svgBoxOf(n, name, vw, vh)
		return [4]float32{b[0], b[1], max(b[2], 0), max(b[3], 0)}, true
	case "line", "polyline", "polygon", "path":
		if !s.shape(n, vw, vh) {
			return box, false
		}
		x0, y0, x1, y1, ok := s.path.TightBounds()
		return [4]float32{x0, y0, x1 - x0, y1 - y0}, ok
	case "image", "foreignObject":
		return [4]float32{num("x", vw), num("y", vh), max(num("width", vw), 0), max(num("height", vh), 0)}, true
	case "text", "tspan", "textPath":
		root := n
		for root != 0 && string(d.Name(root)) != "text" {
			root = d.Parent(root)
		}
		if root == 0 || d.NS(root) != dom.NSSVG {
			return box, false
		}
		return s.textBox(root, n, vw, vh)
	case "a":
		for p := d.Parent(n); p != 0 && d.NS(p) == dom.NSSVG; p = d.Parent(p) {
			if pn := d.Name(p); string(pn) == "text" || string(pn) == "tspan" || string(pn) == "textPath" {
				return s.bbox(p, vw, vh, depth)
			}
		}
		return s.children(n, vw, vh, depth)
	case "svg", "symbol":
		if vb, ok := e.svgViewBox(n); ok {
			vw, vh = vb[2], vb[3]
		} else if d.Parent(n) != 0 && d.NS(d.Parent(n)) == dom.NSSVG {
			vw, vh = s.size(n, vw, vh)
		}
		return s.children(n, vw, vh, depth)
	case "use":
		b, ok := s.children(n, vw, vh, depth)
		b[0] += num("x", vw)
		b[1] += num("y", vh)
		return b, ok
	case "g", "switch":
		return s.children(n, vw, vh, depth)
	}
	return box, false
}

// size is the width and height of nested viewport element n in a
// viewport vw by vh.
func (s *SVGMeasure) size(n dom.Ref, vw, vh float32) (w, h float32) {
	e := &s.e
	w, h = vw, vh
	if _, has := e.doc.Attr(n, "width"); has {
		w = e.svgLen(n, "width", vw)
	}
	if _, has := e.doc.Attr(n, "height"); has {
		h = e.svgLen(n, "height", vh)
	}
	return w, h
}

// svgGraphics are the elements a container's bounding box takes in.
var svgGraphics = map[string]bool{"rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true,
	"path": true, "text": true, "image": true, "foreignObject": true, "g": true, "a": true, "switch": true, "svg": true, "use": true}

// children is the union of the boxes of n's rendered children, each in
// n's user space.
func (s *SVGMeasure) children(n dom.Ref, vw, vh float32, depth int) (box [4]float32, ok bool) {
	e := &s.e
	d := e.doc
	if depth > 32 {
		return box, false
	}
	var x0, y0, x1, y1 float32
	use := string(d.Name(n)) == "use"
	first, next := d.FirstChild(n), d.Next
	if use && first == 0 {
		// A <use> made by script has no copy of what it references, which
		// it is measured by.
		if r := e.svgRef(n); r != 0 && !s.within(n, r) {
			first, next = r, func(dom.Ref) dom.Ref { return 0 }
		}
	}
	for c := first; c != 0; c = next(c) {
		if d.Kind(c) != dom.KindElement || d.NS(c) != dom.NSSVG || e.svgStyle(c).Display == style.DisplayNone {
			continue
		}
		name := string(d.Name(c))
		if !svgGraphics[name] && !(name == "symbol" && use) {
			continue
		}
		if svgEmpty(e, c, name, vw, vh) {
			continue
		}
		t := e.svgTransform(c, svgXform{a: 1, d: 1}, vw, vh)
		cw, ch := vw, vh
		switch name {
		case "svg", "symbol":
			sized := c
			if name == "symbol" {
				sized = n
			}
			w, h := s.size(sized, vw, vh)
			t = t.then(e.svgViewport(c, e.svgLen(c, "x", vw), e.svgLen(c, "y", vh), w, h))
			cw, ch = w, h
		}
		b, k := s.bbox(c, cw, ch, depth+1)
		if !k {
			continue
		}
		bx0, by0, bx1, by1 := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))
		for _, p := range [4]font.Point{{X: b[0], Y: b[1]}, {X: b[0] + b[2], Y: b[1]}, {X: b[0], Y: b[1] + b[3]}, {X: b[0] + b[2], Y: b[1] + b[3]}} {
			q := t.apply(p)
			bx0, by0, bx1, by1 = min(bx0, q.X), min(by0, q.Y), max(bx1, q.X), max(by1, q.Y)
		}
		if !ok {
			x0, y0, x1, y1, ok = bx0, by0, bx1, by1, true
			continue
		}
		x0, y0, x1, y1 = min(x0, bx0), min(y0, by0), max(x1, bx1), max(y1, by1)
	}
	return [4]float32{x0, y0, x1 - x0, y1 - y0}, ok
}

// svgEmpty reports whether shape c, named name, has no area to add to
// its container's box: a rect, circle or ellipse with none.
func svgEmpty(e *engine, c dom.Ref, name string, vw, vh float32) bool {
	switch name {
	case "rect", "circle", "ellipse":
		b, _, _ := e.svgBoxOf(c, []byte(name), vw, vh)
		return !(b[2] > 0 && b[3] > 0)
	}
	return false
}

// SVGChar is a character of SVG text, as getStartPositionOfChar and the
// other SVGTextContentElement methods see it: where its glyph's origin is
// on the baseline, how far it advances, the angle in degrees it is turned
// by, the ascent and descent of its font, and how many UTF-16 code units
// it is.
type SVGChar struct {
	X, Y, Advance, Angle, Ascent, Descent float32
	Units                                 int
	// Item counts the text items before the character's, the runs Blink
	// lays out at once.
	Item int
}

// cell is glyph g's character as Blink places it in its text item, in
// 64ths of a pixel: from its start rounded down to its end rounded up.
func (g *svgGlyph) cell() (x, w float32) {
	from := math.Floor(float64(g.off)*64) / 64
	to := math.Ceil(float64(g.off+g.adv)*64) / 64
	return g.x - g.off + float32(from), float32(to - from)
}

// Chars appends to dst the characters of text content element n, a
// <text> or an element in one.
func (s *SVGMeasure) Chars(dst []SVGChar, n dom.Ref, vw, vh float32) []SVGChar {
	e := &s.e
	d := e.doc
	root := n
	for root != 0 && (d.NS(root) != dom.NSSVG || string(d.Name(root)) != "text") {
		root = d.Parent(root)
	}
	if root == 0 || e.svgStyle(n).Display == style.DisplayNone {
		return dst
	}
	e.svgReady()
	s.scope(root)
	for _, g := range s.layText(root, vw, vh) {
		if !s.within(g.el, n) {
			continue
		}
		st := e.svgStyle(g.el)
		asc, desc, _ := e.vmetrics(st)
		angle := float32(0)
		if g.rot {
			angle = float32(math.Atan2(float64(g.sin), float64(g.cos)) * 180 / math.Pi)
		}
		g.x, g.adv = g.cell()
		dst = append(dst, SVGChar{X: g.x, Y: g.y, Advance: g.adv, Angle: angle, Ascent: asc, Descent: desc, Units: int(g.units), Item: int(g.item)})
	}
	return dst
}

// layText lays out <text> root with its spaces, and returns its glyphs.
func (s *SVGMeasure) layText(root dom.Ref, vw, vh float32) []svgGlyph {
	e := &s.e
	e.svgGlyphs.Truncate(0)
	e.svgNums.Truncate(0)
	e.svgFrames.Truncate(0)
	e.svgSpaces = true
	st := svgTextState{vw: vw, vh: vh, prevFace: -1, prevChar: ' '}
	e.svgTextNode(root, &st, 0)
	e.svgEndChunk(&st)
	e.svgSpaces = false
	return e.svgGlyphs.Slice()
}

// within reports whether el is n or inside it.
func (s *SVGMeasure) within(el, n dom.Ref) bool {
	for ; el != 0; el = s.e.doc.Parent(el) {
		if el == n {
			return true
		}
	}
	return false
}

// textBox is the union of the glyph cells of the characters of n in
// <text> root: each its advance wide, from its font's ascent to its
// descent, as Blink bounds text.
func (s *SVGMeasure) textBox(root, n dom.Ref, vw, vh float32) (box [4]float32, ok bool) {
	e := &s.e
	x0, y0, x1, y1 := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, g := range s.layText(root, vw, vh) {
		if !s.within(g.el, n) {
			continue
		}
		asc, desc, _ := e.vmetrics(e.svgStyle(g.el))
		g.x, g.adv = g.cell()
		for _, q := range [4]font.Point{g.at(0, -asc), g.at(g.adv, -asc), g.at(0, desc), g.at(g.adv, desc)} {
			x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
		}
		ok = true
	}
	if !ok {
		return box, false
	}
	return [4]float32{x0, y0, x1 - x0, y1 - y0}, true
}

// Hit reports whether point (x, y) of geometry element n's user space is
// in its fill, as isPointInFill finds it, or with stroke, in its stroke,
// as isPointInStroke does, whether or not either is painted.
func (s *SVGMeasure) Hit(n dom.Ref, vw, vh, x, y float32, stroke bool) bool {
	e := &s.e
	if !e.doc.IsElement(n) || e.doc.NS(n) != dom.NSSVG {
		return false
	}
	if !s.shape(n, vw, vh) {
		// A rect without area is still the outline a stroke follows.
		b, _, ok := e.svgBoxOf(n, e.doc.Name(n), vw, vh)
		if !ok || string(e.doc.Name(n)) != "rect" || !stroke || b[2] < 0 || b[3] < 0 {
			return false
		}
		s.path.Reset()
		s.path.MoveTo(b[0], b[1])
		s.path.LineTo(b[0]+b[2], b[1])
		s.path.LineTo(b[0]+b[2], b[1]+b[3])
		s.path.LineTo(b[0], b[1]+b[3])
		s.path.Close()
	}
	p := e.svgPaintOf(n, 1)
	if !stroke {
		rule := scan.NonZero
		if p.flags&style.EvenOdd != 0 {
			rule = scan.EvenOdd
		}
		return scan.Contains(&s.path, rule, x, y)
	}
	if !(p.width > 0) {
		return false
	}
	c, j := svgCapJoin(p.flags)
	var st scan.Stroker
	var out scan.Path
	st.Stroke(&out, &s.path, p.width, p.miter, c, j, 1)
	return scan.Contains(&out, scan.NonZero, x, y)
}
