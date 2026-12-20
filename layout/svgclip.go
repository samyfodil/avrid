package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

// svgClipFor sets the clip that element c, drawn under transform ct,
// draws its masks through: the shapes of the clipPath its clip-path names,
// inside the clip around it. It reports false if that leaves nothing to
// draw. A clip-path naming no clipPath is ignored; a basic shape is
// clipped to as svgClipBasic has it.
func (e *engine) svgClipFor(c dom.Ref, ct svgXform, vw, vh float32) bool {
	paint := &e.svgStyle(c).X(e.mem).Paint
	ref := paint.ClipPath
	if ref == 0 {
		if paint.ClipShape != 0 {
			return e.svgClipBasic(c, paint.ClipShape, ct, vw, vh)
		}
		return true
	}
	d := e.doc
	cp := e.svgByID(style.Server(e.mem, ref))
	if cp == 0 || d.NS(cp) != dom.NSSVG || string(d.Name(cp)) != "clipPath" || e.svgClipDepth >= 4 {
		return true
	}
	t := e.svgTransform(cp, ct, vw, vh)
	if v, _ := d.Attr(cp, "clipPathUnits"); string(trimSpaces(v)) == "objectBoundingBox" {
		name := d.Name(c)
		if _, _, ok := e.svgBoxOf(c, name, vw, vh); !ok && string(name) != "path" &&
			string(name) != "polygon" && string(name) != "polyline" {
			return true // the bounding box of a group or text is not computed
		}
		if !e.svgShape(c, name, ct, vw, vh) {
			return false
		}
		b, ok := e.svgBBox()
		if !ok {
			return false
		}
		t = t.then(svgXform{a: b[2], d: b[3], e: b[0], f: b[1]})
	}

	// Rasterize the clip's shapes, then take their union.
	outer := e.svgClip
	e.svgClip.ok = false
	e.svgClipDepth++
	arena := e.svgArena
	e.svgArena = e.scratch
	masks := e.svgClipMasks.Len()
	for k := d.FirstChild(cp); k != 0; k = d.Next(k) {
		e.svgClipShape(k, t, vw, vh, 0)
	}
	e.svgArena = arena
	e.svgClipDepth--
	ms := e.svgClipMasks.Slice()[masks:]
	defer e.svgClipMasks.Truncate(masks)
	if len(ms) == 0 {
		return false
	}
	x0, y0, x1, y1 := ms[0].x, ms[0].y, ms[0].x+ms[0].w, ms[0].y+ms[0].h
	for _, m := range ms[1:] {
		x0, y0 = min(x0, m.x), min(y0, m.y)
		x1, y1 = max(x1, m.x+m.w), max(y1, m.y+m.h)
	}
	if outer.ok {
		x0, y0 = max(x0, outer.x), max(y0, outer.y)
		x1, y1 = min(x1, outer.x+outer.w), min(y1, outer.y+outer.h)
	}
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 {
		return false
	}
	u := svgMask{ref: e.scratch.Alloc(uint32(w*h), 16), x: x0, y: y0, w: w, h: h, ok: true}
	cov := e.mem.Slice(u.ref, uint32(w*h))
	for _, m := range ms {
		src := e.mem.Slice(m.ref, uint32(m.w*m.h))
		for r := max(m.y, y0); r < min(m.y+m.h, y1); r++ {
			for x := max(m.x, x0); x < min(m.x+m.w, x1); x++ {
				i := (r-y0)*w + x - x0
				cov[i] = max(cov[i], src[(r-m.y)*m.w+x-m.x])
			}
		}
	}
	if outer.ok {
		e.svgApplyClip(u, outer)
	}
	e.svgClip = u
	b := &e.svgBounds
	b[0], b[1] = max(b[0], float32(x0)), max(b[1], float32(y0))
	b[2], b[3] = min(b[2], float32(x1)), min(b[3], float32(y1))
	return b[2] > b[0] && b[3] > b[1]
}

// svgClipShape adds the mask of clipPath child k, under t, to
// svgClipMasks.
func (e *engine) svgClipShape(k dom.Ref, t svgXform, vw, vh float32, depth int) {
	d := e.doc
	if d.Kind(k) != dom.KindElement || d.NS(k) != dom.NSSVG || depth > 8 {
		return
	}
	s := e.svgStyle(k)
	if s.Display == style.DisplayNone || s.Flags&style.Hidden != 0 {
		return
	}
	kt := e.svgTransform(k, t, vw, vh)
	name := d.Name(k)
	if string(name) == "use" {
		num := func(name string, base float32) float32 { return e.svgLen(k, name, base) }
		ut := kt.then(svgXform{a: 1, d: 1, e: num("x", vw), f: num("y", vh)})
		for g := d.FirstChild(k); g != 0; g = d.Next(g) {
			e.svgClipShape(g, ut, vw, vh, depth+1)
		}
		return
	}
	if string(name) == "line" || !e.svgShape(k, name, kt, vw, vh) {
		return
	}
	m := e.svgRaster(kt, e.svgPts.Slice(), e.svgSubs.Slice(), s.X(e.mem).Paint.Flags&style.ClipEvenOdd != 0)
	if m.ok {
		e.svgClipMasks.Push(m)
	}
}

// svgApplyClip scales mask m's coverage by that of clip c, where they
// meet, and clears it elsewhere.
func (e *engine) svgApplyClip(m, c svgMask) {
	cov := e.mem.Slice(m.ref, uint32(m.w*m.h))
	clip := e.mem.Slice(c.ref, uint32(c.w*c.h))
	for r := int32(0); r < m.h; r++ {
		row := cov[r*m.w : (r+1)*m.w]
		y := m.y + r - c.y
		if y < 0 || y >= c.h {
			clear(row)
			continue
		}
		crow := clip[y*c.w : (y+1)*c.w]
		for i := range row {
			x := m.x + int32(i) - c.x
			if x < 0 || x >= c.w {
				row[i] = 0
				continue
			}
			row[i] = uint8((uint32(row[i])*uint32(crow[x]) + 127) / 255)
		}
	}
}

// svgClipBasic sets the clip that element c, drawn under transform ct,
// draws its masks through to its clip-path basic shape sh, in its
// reference box, inside the clip around it, as Blink's
// ClipPathClipper::PathBasedClip has it. It reports false if that leaves
// nothing to draw.
func (e *engine) svgClipBasic(c dom.Ref, sh pagemem.Ref, ct svgXform, vw, vh float32) bool {
	p, rule, ok := e.svgBasicPath(c, sh, vw, vh)
	if !ok {
		return true
	}
	if cs, vals, _ := style.Shape(e.mem, sh); ct.axes() && plainRect(cs, vals) && len(p.Points) > 0 {
		x0, y0, x1, y1 := p.Points[0].X, p.Points[0].Y, p.Points[0].X, p.Points[0].Y
		for _, q := range p.Points {
			x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
		}
		if nearlyIntegral(ct.x(x0)) && nearlyIntegral(ct.x(x1)) && nearlyIntegral(ct.y(y0)) && nearlyIntegral(ct.y(y1)) {
			// Skia keeps a rectangle on whole pixels as a region.
			return e.svgClipBox(ct, x0, y0, x1-x0, y1-y0)
		}
	}
	for i, q := range p.Points {
		r := ct.apply(font.Point{X: q.X, Y: q.Y})
		p.Points[i] = scan.Point{X: r.X, Y: r.Y}
	}
	outer := e.svgClip
	e.svgClip.ok = false
	arena := e.svgArena
	e.svgArena = e.scratch
	m := e.svgRasterPath(rule == scan.EvenOdd)
	e.svgArena = arena
	if !m.ok {
		return false
	}
	m.two = false
	if outer.ok {
		e.svgApplyClip(m, outer)
	}
	e.svgClip = m
	b := &e.svgBounds
	b[0], b[1] = max(b[0], float32(m.x)), max(b[1], float32(m.y))
	b[2], b[3] = min(b[2], float32(m.x+m.w)), min(b[3], float32(m.y+m.h))
	return b[2] > b[0] && b[3] > b[1]
}

// svgBasicPath sets e.rast().path to the path of element c's clip-path
// basic shape sh in its user space, and gives its fill rule; not ok if
// its reference box is not computed.
func (e *engine) svgBasicPath(c dom.Ref, sh pagemem.Ref, vw, vh float32) (*scan.Path, scan.FillRule, bool) {
	e.svgReady()
	cs, vals, data := style.Shape(e.mem, sh)
	b, ok := e.svgShapeBox(c, cs.Box, vw, vh)
	if !ok {
		return nil, 0, false
	}
	p := &e.rast().path
	var rr [4][2]float32
	e.shapePath(p, cs, vals, data, [4]float32{b[0], b[1], b[0] + b[2], b[1] + b[3]}, &rr, false)
	rule := scan.NonZero
	if cs.EvenOdd != 0 {
		rule = scan.EvenOdd
	}
	return p, rule, true
}

// svgShapeBox is the reference box of element c a clip-path shape in
// box geom is in, x, y, width and height in its user space, as Blink's
// SVGResources::ReferenceBoxForEffects has it: its object bounding box,
// its stroke bounding box, or the viewport's.
func (e *engine) svgShapeBox(c dom.Ref, geom uint8, vw, vh float32) ([4]float32, bool) {
	if geom == style.GeomView {
		return [4]float32{0, 0, vw, vh}, true
	}
	name := e.doc.Name(c)
	b, _, ok := e.svgBoxOf(c, name, vw, vh)
	if !ok {
		m := NewSVGMeasure(e.doc, e.fc, e.res, e.scratch)
		if b, ok = m.BBox(c, vw, vh); !ok {
			return b, false
		}
	}
	if geom == style.GeomPadding || geom == style.GeomContent || geom == style.GeomFill {
		return b, true
	}
	// LayoutSVGShape::StrokeBoundingBox.
	paint := &e.svgStyle(c).X(e.mem).Paint
	w := paint.StrokeWidth
	if paint.Stroke == 0 && paint.StrokeServer == 0 || !(w > 0) {
		return b, true
	}
	switch string(name) {
	case "rect", "circle", "ellipse":
		return [4]float32{b[0] - w/2, b[1] - w/2, b[2] + w, b[3] + w}, true
	case "path", "polygon", "polyline", "line":
	default:
		return b, true
	}
	if !e.svgShape(c, name, svgXform{a: 1, d: 1}, vw, vh) {
		return b, true
	}
	r := e.rast()
	src := &r.strokeSrc
	src.Reset()
	if e.svgCurveOK {
		e.svgCurvePath(src, svgXform{a: 1, d: 1})
	} else {
		pts := e.svgPts.Slice()
		for _, s := range e.svgSubs.Slice() {
			for i, q := range pts[s.lo:s.hi] {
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
	cp, j := svgCapJoin(paint.Flags)
	r.stroker.Stroke(&r.strokeOut, src, w, paint.MiterLimit, cp, j, 1)
	x0, y0, x1, y1 := b[0], b[1], b[0]+b[2], b[1]+b[3]
	for _, q := range r.strokeOut.Points {
		x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
	}
	return [4]float32{x0, y0, x1 - x0, y1 - y0}, true
}

// plainRect reports whether clip shape cs, with values vals, is a
// rectangle without rounded corners.
func plainRect(cs *style.ClipShape, vals [][2]float32) bool {
	switch cs.Kind {
	case style.ShapeBox:
		return true
	case style.ShapeInset:
		for _, v := range vals[4:] {
			if v != ([2]float32{}) {
				return false
			}
		}
		return true
	}
	return false
}
