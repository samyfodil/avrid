package layout

import (
	"math"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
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
	b := [4]int32{x0, y0, x1, y1}
	el := e.maskElem(ex)
	each := el == 0 && e.maskEach(&m)
	switch {
	case el != 0:
		e.maskContent(el, b)
	case each:
		e.maskEachLayer(s, &m, b, r)
	default:
		origin, clip, cr := e.bgAreas(m.Flags, s, b, r)
		e.bgLayers(&m, origin, clip, clip, &cr, true, allLayers)
	}
	mx := e.svgLayerEnd(rec, key)
	mc := e.list.Cmds.At(rec)
	mc.X, mc.Y, mc.W, mc.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
	switch {
	case el != 0:
		// Chrome draws an SVG mask on a box as a CSS mask image.
		mx.MaskKind = e.maskKind(s, el) + MaskCSSLuminance - MaskLuminance
	case m.Flags&style.MaskLuminance != 0 && !each:
		mx.MaskKind = MaskCSSLuminance
	default:
		mx.MaskKind = MaskCSSAlpha
	}
	xf.MaskBy = e.list.Cmds.At(rec).Mask
}

// maskContent draws the content of SVG mask element el for a box whose
// mask positioning area is a: the box's user space has its origin at the
// area's corner, and the area is its bounding box.
func (e *engine) maskContent(el dom.Ref, a [4]int32) {
	bw, bh := float32(a[2]-a[0]), float32(a[3]-a[1])
	e.svgReady()
	// Only the mask's region bounds what it draws.
	bounds, inf := e.svgBounds, float32(math.Inf(1))
	e.svgBounds = [4]float32{-inf, -inf, inf, inf}
	e.svgMaskContent(el, svgXform{a: 1, d: 1, e: float32(a[0]), f: float32(a[1])}, [4]float32{0, 0, bw, bh}, bw, bh, 0)
	e.svgBounds = bounds
}

// maskFlags is the mask-origin, -clip and -mode of layer i of mask images
// m: its own where the mask shorthand gave each layer its own, else the
// first layer's.
func (e *engine) maskFlags(m *style.Layers, i int) uint32 {
	if m.Lists[0] != 0 && m.Lists[0] == m.Lists[2] {
		return m.Layer(e.mem, 2, i).Flags
	}
	return m.Flags
}

// maskRefElem is the SVG mask element mask image ref names as url(#id),
// or 0.
func (e *engine) maskRefElem(ref pagemem.Ref) dom.Ref {
	img, _ := style.GetImage(e.mem, ref)
	if img.Kind != style.ImageURL || img.URLLen < 2 || e.svgMaskDepth >= 4 || e.root == 0 {
		return 0
	}
	u := e.mem.Slice(img.URL, img.URLLen)
	if u[0] != '#' {
		return 0
	}
	e.idScope()
	el := e.svgByID(u[1:])
	if el == 0 || e.doc.NS(el) != dom.NSSVG || string(e.doc.Name(el)) != "mask" {
		return 0
	}
	return el
}

// maskEach reports whether mask images m are drawn a layer at a time:
// whether their layers differ in origin, clip or mode, one names an SVG
// mask element, or one above the bottom one is composited other than by
// adding it.
func (e *engine) maskEach(m *style.Layers) bool {
	const own = style.BgOriginBorder | style.BgOriginContent | style.BgClipPadding | style.BgClipContent |
		style.MaskNoClip | style.MaskLuminance | style.MaskModeAlpha
	i := 0
	for ref := m.Image; ref != 0 && i < maxBgLayers; i++ {
		img, _ := style.GetImage(e.mem, ref)
		f := e.maskFlags(m, i)
		if e.maskRefElem(ref) != 0 || (f^m.Flags)&own != 0 || img.Next != 0 && maskOp(f) != 0 {
			return true
		}
		ref = img.Next
	}
	return false
}

// maskOp is the Xform.MaskOp of a mask layer with flags f that is not
// the bottom one, by its mask-composite. Chrome composites by the
// keywords of -webkit-mask-composite that are not mask-composite's as by
// their blend modes; those but source-in, source-out and xor are drawn
// here as by add.
func maskOp(f uint32) uint16 {
	k := int(f >> style.MaskCompositeShift & 15)
	if k >= len(style.MaskComposites) {
		return 0
	}
	switch style.MaskComposites[k] {
	case "subtract", "source-out":
		return MaskOpOut
	case "intersect", "source-in":
		return MaskOpIn
	case "exclude", "xor":
		return MaskOpXor
	}
	return 0
}

// maskEachLayer draws mask images m of the box styled s, whose border box
// is b with corner radii r, a layer at a time, the bottom one first, as
// Blink's PaintFillLayer paints them: each in its own positioning and
// painting areas, one above the bottom one composited as its
// mask-composite says, and one masking by its luminance in a layer of its
// own composited through a luma color filter (ScopedMaskLuminanceLayer).
// A layer naming an SVG mask element draws the element's content in its
// positioning area, by luminance unless the element's mask-type or the
// layer's mask-mode says alpha.
func (e *engine) maskEachLayer(s *style.Style, m *style.Layers, b [4]int32, r *[4][2]float32) {
	var layers [maxBgLayers]pagemem.Ref
	n := 0
	for ref := m.Image; ref != 0 && n < len(layers); n++ {
		layers[n] = ref
		img, _ := style.GetImage(e.mem, ref)
		ref = img.Next
	}
	for i := n - 1; i >= 0; i-- {
		f := e.maskFlags(m, i)
		origin, clip, cr := e.bgAreas(f, s, b, r)
		el := e.maskRefElem(layers[i])
		draw := func() {
			if el != 0 {
				e.maskContent(el, origin)
			} else {
				e.bgLayers(m, origin, clip, clip, &cr, true, oneLayer+i)
			}
		}
		lum := f&style.MaskLuminance != 0
		if el != 0 && f&(style.MaskLuminance|style.MaskModeAlpha) == 0 {
			lum = e.svgStyle(el).X(e.mem).Paint.Flags&style.MaskAlpha == 0
		}
		var op uint16
		if i < n-1 {
			// The bottom layer is drawn as by add.
			op = maskOp(f)
		}
		if !lum && op == 0 {
			draw()
			continue
		}
		rec, key := e.svgLayerStart()
		draw()
		lx := e.svgLayerEnd(rec, key)
		lx.MaskKind, lx.MaskOp = MaskImageLayer, op
		if lum {
			lx.MaskKind = MaskLumaLayer
		}
		c := e.list.Cmds.At(rec)
		c.X, c.Y, c.W, c.H = b[0], b[1], max(b[2]-b[0], 0), max(b[3]-b[1], 0)
	}
}
