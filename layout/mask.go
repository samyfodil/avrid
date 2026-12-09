package layout

import "github.com/samyfodil/avrid/style"

// A box with mask images paints into a layer of its own, as one with
// filters does, which is composited through the layer its mask images
// are drawn in, as an SVG element's is through its mask's: a sibling of
// its group that draws nothing itself.

// masked reports whether a box styled s paints through mask images.
func (e *engine) masked(s *style.Style) bool {
	return s.Ext != 0 && s.X(e.mem).Mask.Image != 0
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
	origin, clip, cr := e.bgAreas(m.Flags, s, [4]int32{x0, y0, x1, y1}, r)
	e.bgLayers(&m, origin, clip, clip, &cr, true)
	mx := e.svgLayerEnd(rec, key)
	mc := e.list.Cmds.At(rec)
	mc.X, mc.Y, mc.W, mc.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
	mx.MaskKind = MaskCSSAlpha
	if m.Flags&style.MaskLuminance != 0 {
		mx.MaskKind = MaskCSSLuminance
	}
	xf.MaskBy = e.list.Cmds.At(rec).Mask
}
