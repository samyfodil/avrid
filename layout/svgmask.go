package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// An element with a mask is drawn as Chrome draws it: into a layer of its
// own, which the layer of the mask's content, drawn in the mask's region,
// is then composited into with blend mode dst-in through a luminance
// color filter. Here the mask's layer is a sibling of the element's that
// paint reads when it composites the element's.

// svgMaskOf is the mask element SVG element c's mask names, or 0.
func (e *engine) svgMaskOf(c dom.Ref) dom.Ref {
	return e.maskElem(e.svgStyle(c).X(e.mem))
}

// maskElem is the SVG mask element the mask of an element with extension
// x names, or 0.
func (e *engine) maskElem(x *style.Ext) dom.Ref {
	ref := x.Paint.Mask
	if ref == 0 || e.svgMaskDepth >= 4 || e.root == 0 {
		return 0
	}
	e.idScope()
	m := e.svgByID(style.Server(e.mem, ref))
	if m == 0 || e.doc.NS(m) != dom.NSSVG || string(e.doc.Name(m)) != "mask" {
		return 0
	}
	return m
}

// maskKind is how mask m masks an element styled s: by the element's
// mask-mode, or if it is match-source, by m's mask-type.
func (e *engine) maskKind(s *style.Style, m dom.Ref) uint32 {
	if s.Ext != 0 {
		switch f := s.X(e.mem).Mask.Flags; {
		case f&style.MaskLuminance != 0:
			return MaskLuminance
		case f&style.MaskModeAlpha != 0:
			return MaskAlpha
		}
	}
	if e.svgStyle(m).X(e.mem).Paint.Flags&style.MaskAlpha != 0 {
		return MaskAlpha
	}
	return MaskLuminance
}

// svgLayerStart opens a paint group drawn into a layer, painted in its
// place among the commands around it, and returns the stream index of its
// layer record and the key to go back to.
func (e *engine) svgLayerStart() (rec int, key uint32) {
	key = e.list.key
	g := e.newGroup(key/nPhases, uint8(key%nPhases), 0, 255, false)
	e.list.setKey(g*nPhases + phaseInline)
	rec = e.list.add(cmdXform, 0, 0, 0, 0, 0, 0)
	e.groups.At(int(g)).xform = uint32(rec + 1)
	return rec, key
}

// svgLayerEnd closes the group of layer record rec and gives it its
// untransformed Xform.
func (e *engine) svgLayerEnd(rec int, key uint32) *Xform {
	e.list.setKey(key)
	r := e.list.Cmds.At(rec)
	r.Mask = e.frame.Alloc(uint32(unsafe.Sizeof(Xform{})), 4)
	xf := (*Xform)(e.mem.Ptr(r.Mask))
	xf.M = [6]float32{1, 0, 0, 1, 0, 0}
	xf.Tiled = 1
	return xf
}

// svgMaskEnd closes the layer of element c, drawn under ct with geometry
// g on the canvas, and draws mask m's content into a layer it is
// composited through.
func (e *engine) svgMaskEnd(c, m dom.Ref, rec int, key uint32, ct svgXform, g svgGeom, vw, vh float32, depth int) {
	xf := e.svgLayerEnd(rec, key)
	var b [4]float32
	ok := true
	if units, content := e.maskUnits(m); units || content {
		b, ok = e.svgElemBBox(c, ct, g, vw, vh)
	}
	mrec, mkey := e.svgLayerStart()
	if ok {
		e.svgMaskContent(m, ct, b, vw, vh, depth)
	}
	mxf := e.svgLayerEnd(mrec, mkey)
	mxf.MaskKind = e.maskKind(e.svgStyle(c), m)
	xf.MaskBy = e.list.Cmds.At(mrec).Mask
}

// maskUnits reports whether mask m's region, and its content, are in the
// units of the bounding box of the element it masks.
func (e *engine) maskUnits(m dom.Ref) (units, content bool) {
	v, _ := e.doc.Attr(m, "maskUnits")
	c, _ := e.doc.Attr(m, "maskContentUnits")
	return string(trimSpaces(v)) != "userSpaceOnUse", string(trimSpaces(c)) == "objectBoundingBox"
}

// svgMaskContent draws mask m's content, clipped to its region, for an
// element whose user space ct maps to the canvas and whose bounding box
// in it is b, in a viewport vw×vh.
func (e *engine) svgMaskContent(m dom.Ref, ct svgXform, b [4]float32, vw, vh float32, depth int) {
	units, content := e.maskUnits(m)
	num := func(name string, def, base, at float32) float32 {
		v, has := e.svgUnitOK(m, name, base, units)
		if !has {
			v = mul(def, base)
		}
		if units {
			v += at
		}
		return v
	}
	bw, bh := vw, vh
	if units {
		bw, bh = b[2], b[3]
	}
	x, y := num("x", -0.1, bw, b[0]), num("y", -0.1, bh, b[1])
	w, h := num("width", 1.2, bw, 0), num("height", 1.2, bh, 0)
	bounds, clip, listClip, geom := e.svgBounds, e.svgClip, e.list.clip, e.svgGeom
	e.svgClip, e.svgGeom = svgMask{}, svgGeom{}
	if w > 0 && h > 0 && e.svgClipBox(ct, x, y, w, h) {
		t := ct
		if content {
			t = ct.then(svgXform{a: b[2], d: b[3], e: b[0], f: b[1]})
		}
		e.svgMaskDepth++
		e.svgChildren(m, t, 1, vw, vh, depth+1)
		e.svgMaskDepth--
	}
	e.svgBounds, e.svgClip, e.list.clip, e.svgGeom = bounds, clip, listClip, geom
}

// svgElemBBox is the bounding box of element c in its user space, which
// ct maps to the canvas, where its shapes covered g: a shape's own
// geometry, or g mapped back.
func (e *engine) svgElemBBox(c dom.Ref, ct svgXform, g svgGeom, vw, vh float32) ([4]float32, bool) {
	name := e.doc.Name(c)
	switch string(name) {
	case "rect", "circle", "ellipse", "line", "polyline", "polygon", "path":
		if !e.svgShape(c, name, ct, vw, vh) {
			return [4]float32{}, false
		}
		return e.svgBBox()
	}
	inv, ok := ct.invert()
	if !g.ok || !ok {
		return [4]float32{}, false
	}
	x0, y0, x1, y1 := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, p := range [4][2]float32{{g.x0, g.y0}, {g.x1, g.y0}, {g.x0, g.y1}, {g.x1, g.y1}} {
		x := mul(inv.a, p[0]) + mul(inv.c, p[1]) + inv.e
		y := mul(inv.b, p[0]) + mul(inv.d, p[1]) + inv.f
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
	}
	return [4]float32{x0, y0, x1 - x0, y1 - y0}, x1 > x0 && y1 > y0
}
