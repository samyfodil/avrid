package layout

import (
	"math"

	"github.com/samyfodil/avrid/style"
)

// A box with mask images paints into a layer of its own, as one with
// filters does, which is composited through the layer its mask images
// are drawn in, as an SVG element's is through its mask's: a sibling of
// its group that draws nothing itself.

// masked reports whether a box styled s paints through mask images or
// an SVG mask element. One whose mask names no mask element paints
// nothing, as in Chrome.
func (e *engine) masked(s *style.Style) bool {
	return s.Ext != 0 && (s.X(e.mem).Mask.Image != 0 || s.X(e.mem).Paint.Mask != 0)
}

// maskLayer draws the mask images of the box styled s, whose border box
// is x0, y0 to x1, y1 with corner radii r, into the layer the box's layer
// is composited through. The box's cmdXform is at e.xformRec.
func (e *engine) maskLayer(s *style.Style, ex *style.Ext, x0, y0, x1, y1 int32, r *[4][2]float32) {
	c := e.list.Cmds.At(int(e.xformRec - 1))
	if c.Mask == 0 {
		return
	}
	xf := (*Xform)(e.mem.Ptr(c.Mask))
	if xf.MaskBy != 0 {
		return
	}
	g := e.groups.Len() - 1
	for g > 0 && e.groups.At(g).xform != uint32(e.xformRec) {
		g--
	}
	box := *e.groups.At(g)
	key := e.list.key
	mg := e.newGroup(box.parent, box.phase, box.z, 255, false)
	e.list.setKey(mg*nPhases + phaseInline)
	rec := e.list.add(cmdXform, 0, 0, 0, 0, 0, 0)
	e.groups.At(int(mg)).xform = uint32(rec + 1)
	m := ex.Mask
	el := e.maskElem(ex)
	if el != 0 {
		// The box's user space has its origin at its border box's corner.
		bw, bh := float32(x1-x0), float32(y1-y0)
		e.svgReady()
		// Only the mask's region bounds what it draws.
		bounds, inf := e.svgBounds, float32(math.Inf(1))
		e.svgBounds = [4]float32{-inf, -inf, inf, inf}
		e.svgMaskContent(el, svgXform{a: 1, d: 1, e: float32(x0), f: float32(y0)}, [4]float32{0, 0, bw, bh}, bw, bh, 0)
		e.svgBounds = bounds
	} else {
		origin, clip, cr := e.bgAreas(m.Flags, s, [4]int32{x0, y0, x1, y1}, r)
		e.bgLayers(&m, origin, clip, clip, &cr, true, allLayers)
	}
	mx := e.svgLayerEnd(rec, key)
	mc := e.list.Cmds.At(rec)
	mc.X, mc.Y, mc.W, mc.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
	switch {
	case el != 0:
		// Chrome draws an SVG mask on a box as a CSS mask image.
		mx.MaskKind = e.maskKind(s, el) + MaskCSSLuminance - MaskLuminance
	case m.Flags&style.MaskLuminance != 0:
		mx.MaskKind = MaskCSSLuminance
	default:
		mx.MaskKind = MaskCSSAlpha
	}
	xf.MaskBy = e.list.Cmds.At(rec).Mask
}
