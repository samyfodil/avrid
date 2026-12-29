package layout

import (
	"cmp"
	"math"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

func snap(v float32) int32 { return int32(math.Floor(float64(v) + 0.5)) }

// rect emits a filled rectangle with edges snapped to whole pixels.
func (e *engine) rect(x, y, w, h float32, color uint32) {
	if color>>24 == 0 {
		return
	}
	x0, y0, x1, y1 := snap(x), snap(y), snap(x+w), snap(y+h)
	if x1 > x0 && y1 > y0 {
		e.list.add(CmdRect, x0, y0, x1-x0, y1-y0, color, 0)
	}
}

// background reserves n's background rectangle before its content is laid
// out, so it paints underneath; decorate fills in its geometry. -1 if none.
// A box with shadows reserves a slot for its outer shadows first, at the
// index before.
//
// With CmdBox records, the box's comes first, and a box without a
// background gives -2 less the record's index instead of -1.
func (e *engine) background(n dom.Ref, s *style.Style) int {
	box := e.boxOnly(n, s)
	shadows := s.Ext != 0 && s.X(e.mem).Shadow != 0
	rules := s.Ext != 0 && s.X(e.mem).RuleStyle != style.BorderNone && e.isMulticol(n, s)
	if s.Background>>24 == 0 && s.BorderStyle == style.BorderNone && s.BgImage == 0 && !shadows && !rules ||
		s.Flags&style.Hidden != 0 || n == e.canvas {
		return box
	}
	key := e.list.key
	e.list.setKey(e.own)
	if shadows {
		e.list.background(0)
	}
	i := e.list.background(s.Background)
	e.list.setKey(key)
	return i
}

// boxOnly reserves the CmdBox record of n's box, for a box with no
// background of its own: -2 less its index, or -1 without CmdBox records.
func (e *engine) boxOnly(n dom.Ref, s *style.Style) int {
	if !e.hits {
		return -1
	}
	key := e.list.key
	e.list.setKey(e.own)
	h := e.hitNode(n)
	box := e.addBox(s, 0, 0, 0, 0, h, h != n)
	if h != n && e.doc.Kind(n) == dom.KindElement {
		e.list.Generated.Push(Generated{n, uint32(e.list.Boxes.Len() - 1)})
	}
	e.list.setKey(key)
	return -2 - box
}

// fillBox sets the CmdBox record background reserved with bg to the
// border box at (x, y), w×h, and returns bg as decorate takes it: -1 if
// the box has no background.
func (e *engine) fillBox(bg int, x, y, w, h float32) (int, int) {
	b := e.reservedBox(bg)
	bg = max(bg, -1)
	if b >= 0 {
		c := e.list.Cmds.At(b)
		// The images drawn in the box, from its corner, keep their place.
		dx, dy := float32(c.X-snap(x)), float32(c.Y-snap(y))
		for i := e.list.Media.Len() - 1; i >= 0 && (dx != 0 || dy != 0); i-- {
			m := e.list.Media.At(i)
			if m.Box != uint32(b) {
				break
			}
			m.Rect = [4]float32{m.Rect[0] + dx, m.Rect[1] + dy, m.Rect[2] + dx, m.Rect[3] + dy}
			m.Clip = [4]float32{m.Clip[0] + dx, m.Clip[1] + dy, m.Clip[2] + dx, m.Clip[3] + dy}
		}
		e.setBox(b, x, y, w, h)
	}
	return bg, b
}

// reservedBox is the index of the CmdBox record reserved with background
// bg, -1 if none.
func (e *engine) reservedBox(bg int) int {
	if bg < -1 {
		return -2 - bg
	}
	if e.hits {
		for i := bg - 1; i >= max(bg-2, 0); i-- {
			if e.list.Cmds.At(i).Kind == CmdBox {
				return i
			}
		}
	}
	return -1
}

// setBox places CmdBox record b at (x, y), w×h.
func (e *engine) setBox(b int, x, y, w, h float32) {
	c := e.list.Cmds.At(b)
	c.X, c.Y, c.W, c.H = snap(x), snap(y), snap(x+w)-snap(x), snap(y+h)-snap(y)
	*e.list.Boxes.At(int(c.Color >> 2)) = [4]float32{x - float32(c.X), y - float32(c.Y), w, h}
}

// addBox adds a CmdBox record for node n's box styled s at (x, y), w×h,
// generated for n if gen.
func (e *engine) addBox(s *style.Style, x, y, w, h float32, n dom.Ref, gen bool) int {
	c := uint32(e.list.Boxes.Len()) << 2
	// Chrome hit tests table rows and row groups only through their cells.
	if !e.hittable(s) || s.Display >= style.DisplayRowGroup && s.Display <= style.DisplayRow {
		c |= BoxNoHit
	}
	if gen {
		c |= BoxGenerated
	}
	e.list.Boxes.Push([4]float32{x - float32(snap(x)), y - float32(snap(y)), w, h})
	e.list.Words.Push(Word{})
	return e.list.add(CmdBox, snap(x), snap(y), snap(x+w)-snap(x), snap(y+h)-snap(y), c, n)
}

// hittable reports whether a box styled s takes the mouse: visible, not
// pointer-events: none, and not inert.
func (e *engine) hittable(s *style.Style) bool {
	return s.Flags&style.Hidden == 0 && (s.Ext == 0 || s.X(e.mem).Paint.Flags&(style.PointerNone|style.Inert) == 0)
}

// topLayer is box n's place in the top layer, which paints above the rest
// in its order, each element's ::backdrop just under it: 2i+2 for the
// element at index i, 2i+1 for its backdrop, 0 if n is not there.
func (e *engine) topLayer(n dom.Ref) uint32 {
	d := e.doc
	if len(d.TopLayer) == 0 || n == 0 {
		return 0
	}
	el, back := n, uint32(0)
	if css.IsPseudo(d, n) && string(d.Name(n)) == "::backdrop" {
		el, back = d.Parent(n), 1
	}
	for i, l := range d.TopLayer {
		if l.Ref == el {
			return uint32(2*i+2) - back
		}
	}
	return 0
}

// repenHits moves the boxes recorded for the mouse among commands [c0,
// c1) dx right and dy down, under a whole pixel each.
func (e *engine) repenHits(c0, c1 int, dx, dy float32) {
	if !e.hits || dx == 0 && dy == 0 {
		return
	}
	for i := c0; i < c1; i++ {
		c := e.list.Cmds.At(i)
		if c.Kind != CmdBox {
			continue
		}
		g := e.list.Boxes.At(int(c.Color >> 2))
		x, y := float32(c.X)+g[0]+dx, float32(c.Y)+g[1]+dy
		c.X, c.Y = snap(x), snap(y)
		c.W, c.H = snap(x+g[2])-c.X, snap(y+g[3])-c.Y
		g[0], g[1] = x-float32(c.X), y-float32(c.Y)
	}
}

// hitNode is the node a CmdBox of n names: n, or for a generated box or
// its text, the element it is generated for.
func (e *engine) hitNode(n dom.Ref) dom.Ref {
	d := e.doc
	p := n
	if d.Kind(n) == dom.KindText {
		p = d.Parent(n)
	}
	if !css.IsPseudo(d, p) {
		return n
	}
	for p != 0 && (css.IsPseudo(d, p) || !d.IsElement(p)) {
		p = d.Parent(p)
	}
	return p
}

// decorate sets the reserved background to the border box at (x, y), w×h,
// and draws the shadows, borders and outline. A box with rounded corners
// leaves the reserved rectangle empty and draws its background as a shape
// before the borders.
func (e *engine) decorate(s *style.Style, bg int, x, y, w, h float32) {
	themed := e.themed
	e.themed = false
	bg, box := e.fillBox(bg, x, y, w, h)
	// What the viewport scrolls takes in no empty box, but for its
	// children a scroll container takes in their boxes even empty.
	if !e.dry && (w > 0 && h > 0 || e.port >= 0) {
		e.left, e.right, e.top, e.bottom = min(e.left, x), max(e.right, x+w), min(e.top, y), max(e.bottom, y+h)
	}
	if s.Ext != 0 && e.persps.Len() > 0 && s.X(e.mem).Persp > 0 {
		e.resolvePersp(s, x, y, w, h)
	}
	x0, y0, x1, y1 := snap(x), snap(y), snap(x+w), snap(y+h)
	n0 := e.list.Cmds.Len()
	defer e.boxPen(bg, n0, [4]float32{x, y, x + w, y + h}, [4]int32{x0, y0, x1, y1})
	ex := s.X(e.mem)
	r, round := cutRadii(ex, x1-x0, y1-y0, e.decoCut)
	// The color is painted in the bottom layer's area.
	clip, cr := [4]int32{x0, y0, x1, y1}, r
	textClip := ex.BgFlags&style.BgClipText != 0
	// Blink clips the background of a rounded <img> with no border to the
	// border box, antialiased, filling the rectangle through it.
	clipRound := round && bg >= 0 && e.clipDeco && e.xformRec != 0 && !e.dry && !themed &&
		s.Background>>24 != 0 && s.BgImage == 0 && ex.BgFlags&(style.BgClipPadding|style.BgClipContent|style.BgClipText) == 0 &&
		borderWidths(s) == [4]int32{} && ex.BorderImage.Source == 0
	if bg >= 0 {
		_, clip, cr = e.bgAreas(ex.BgFlags, s, clip, &r)
		c := e.list.Cmds.At(bg)
		c.X, c.Y, c.W, c.H = clip[0], clip[1], max(clip[2]-clip[0], 0), max(clip[3]-clip[1], 0)
		if round && !clipRound || textClip || themed {
			c.W, c.H = 0, 0
		}
		if textClip && s.Flags&style.Hidden == 0 {
			e.textBox(s, [4]int32{x0, y0, x1, y1}, &r, 0)
		}
	}
	if bg >= 0 && e.clipDeco && !round && (s.Background>>24 != 0 || s.BgImage != 0) {
		e.addClipRun(bg, bg+1, clipRun{aa: [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}, hasAA: true})
	}
	if clipRound {
		e.addClipRun(bg, bg+1, clipRun{aa: [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}, r: r, hasAA: true})
	}
	if e.xformRec != 0 && e.xformS == s {
		e.xformBox(ex, x0, y0, x1, y1, w, h, &r, s.Flags&style.Hidden != 0)
		if e.masked(s) {
			e.maskLayer(s, ex, x0, y0, x1, y1, &r)
		}
	}
	if e.clipRec != 0 && e.clipS == s {
		e.clipBox(s, ex, x, y, w, h, x0, y0, x1, y1, &r)
	}
	if s.Flags&style.Hidden != 0 {
		e.decorated(e.decoN, -1, -1, false, round)
		return
	}
	if e.backdropRec != 0 && e.backdropS == s {
		c := e.list.Cmds.At(int(e.backdropRec - 1))
		if c.Mask == 0 {
			c.X, c.Y, c.W, c.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
			c.Mask = e.frame.Alloc(uint32(unsafe.Sizeof(Backdrop{})), 4)
			*(*Backdrop)(e.mem.Ptr(c.Mask)) = Backdrop{R: r, Filter: e.backdropList(ex.Backdrop, float32(x1-x0), float32(y1-y0))}
		}
	}
	var shadows []style.Shadow
	if bg >= 0 {
		shadows = ex.Shadows(e.mem)
	}
	inset := false
	for i := range shadows {
		inset = inset || shadows[i].Inset != 0
	}
	opaque, bw := s.Background>>24 == 255, borderWidths(s)
	var outer, inner, edges [2]int
	if len(shadows) > 0 {
		outer[0] = e.list.Cmds.Len()
		e.shadows(shadows, false, bg-1, opaque, bw, x0, y0, x1, y1, &r)
		outer[1] = e.list.Cmds.Len()
	}
	images := bg >= 0 && s.BgImage != 0 && !textClip && !themed
	borders := s.BorderStyle != style.BorderNone && !themed
	bimg := ex.BorderImage.Source != 0 && !themed
	shapeAt, bleeds := -1, false
	if ex.Native&style.NativeLook != 0 {
		st := ctlNormal
		if ex.Native&style.NativeDisabled == 0 && box >= 0 {
			st = e.controlState(dom.Ref(e.list.Cmds.At(box).Mask))
		}
		e.native(ex.Native, st, s.Scheme == style.SchemeDark, s.BorderRGBA()[style.Top], bg, x0, y0, x1, y1, s.ZoomFactor())
	} else if borders || bimg || round && bg >= 0 && !textClip && !themed && !clipRound || images || inset {
		key := e.list.key
		e.list.setKey(e.own)
		lo := e.list.borders()
		var bleed pagemem.Ref
		depth := e.borderDepth
		edged := borders && bw != [4]int32{}
		if round && bg >= 0 && !bimg && !textClip && !themed && !clipRound && !e.dry && !inset && s.Flags&style.Collapse == 0 &&
			(edged && (s.Background>>24 != 0 || images) && !hidesBgEdge(s) || !edged && images && e.bgUnderImage(s)) {
			bleed = e.bleedLayer(x0, y0, x1, y1, &r)
			e.borderDepth = 0
		}
		// Blink draws a background with a blend mode in a layer of its own,
		// its color under its images (BoxPainterBase::PaintFillLayers).
		iso := -1
		if images && ex.BgBlendN != 0 && !e.dry {
			iso = e.list.add(CmdLayer, x0, y0, x1-x0, y1-y0, 255<<24|LayerClipBounds, 0)
			if c := e.list.Cmds.At(bg); c.W > 0 && c.H > 0 && c.Color>>24 != 0 && bleed == 0 && !round {
				at := e.list.add(CmdRect, c.X, c.Y, c.W, c.H, c.Color, 0)
				if e.clipDeco {
					e.addClipRun(at, at+1, clipRun{aa: [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}, hasAA: true})
				}
				c.W, c.H = 0, 0
			}
		}
		if bleed != 0 && ex.BgFlags&(style.BgClipPadding|style.BgClipContent) == 0 {
			// Blink fills the border box, which the layer's clip rounds.
			if s.Background>>24 != 0 {
				e.list.add(CmdRect, x0, y0, x1-x0, y1-y0, s.Background, 0)
			}
		} else if round && bg >= 0 && !textClip && !themed && !clipRound {
			e.shapeInset = e.bleedInset(s)
			at := e.list.Cmds.Len()
			if e.shape(clip[0], clip[1], clip[2], clip[3], &cr, s.Background, nil, 0) != nil {
				shapeAt = at
			}
		}
		if images {
			pick := allLayers
			if e.localDrawn == s {
				pick, e.localDrawn = scrollLayers, nil
			}
			e.bgBox, e.bgCmd = box+1, bg+1
			ir := &r
			if bleed != 0 && ex.BgFlags&(style.BgClipPadding|style.BgClipContent) == 0 {
				// The layer's clip rounds the images of the border box.
				ir = &[4][2]float32{}
			}
			if iso >= 0 {
				e.bgBlend = ex
			}
			e.bgImages(s, x0, y0, x1, y1, ir, pick)
			e.bgBox, e.bgCmd, e.bgBlend = 0, 0, nil
		}
		if iso >= 0 {
			end := *e.list.Cmds.At(iso)
			end.Kind, end.Color = CmdLayerEnd, 255<<24
			e.list.Cmds.Push(end)
			e.borderDepth = max(e.borderDepth, 2)
		}
		e.shapeInset = [4]float32{}
		if inset {
			inner[0] = e.list.Cmds.Len()
			e.shadows(shadows, true, -1, opaque, bw, x0, y0, x1, y1, &r)
			inner[1] = e.list.Cmds.Len()
		}
		// A border image paints instead of the borders, unless it failed
		// to load.
		drawn := bimg && e.borderImage(ex, x, y, x+w, y+h, bw)
		if borders && !drawn {
			edges[0] = e.list.Cmds.Len()
			e.bleeding = bleed != 0
			e.placedBorders(&s.SideStyle, s.BorderRGBA(), x0, y0, x1, y1, bw, &r)
			e.bleeding = false
			edges[1] = e.list.Cmds.Len()
		}
		if e.clipDeco && !round && (s.Background>>24 != 0 || s.BgImage != 0) {
			e.addClipRun(lo, e.list.Cmds.Len(), clipRun{aa: [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}, hasAA: true})
		}
		if bleed != 0 {
			e.list.add(CmdLayerEnd, x0, y0, x1-x0, y1-y0, 255<<24|LayerBleed, bleed)
			bleeds = true
			e.borderDepth = max(depth, e.borderDepth+1)
		}
		e.list.after(bg, lo)
		e.list.setKey(key)
	}
	outlined := ex.OutlineStyle != style.BorderNone && ex.OutlineWidth > 0
	if outlined {
		or := r
		if e.decoCut != 0 {
			// Blink outlines each piece of a box broken across columns
			// with all its corners.
			or, _ = radii(ex, x1-x0, y1-y0)
		}
		e.outline(s, ex, e.own/nPhases, x0, y0, x1, y1, &or)
	}
	if e.decoN != 0 {
		plain := ex.Native&style.NativeLook == 0 && !images && !bimg && !themed && !bleeds &&
			!textClip && !outlined && ex.Backdrop == 0 && !(e.clipRec != 0 && e.clipS == s) && !(e.xformRec != 0 && e.xformS == s && e.masked(s)) &&
			clip == [4]int32{x0, y0, x1, y1} && cr == r
		e.decorated(e.decoN, bg, shapeAt, plain, round)
		if plain {
			d := redeco{box: [4]int32{x0, y0, x1, y1}, bw: bw, bs: s.SideStyle, color: s.BorderRGBA(), opaque: opaque, plain: e.tileOrigin(0, 0).plain}
			e.redecorated(e.decoN, cornerShadow, outer, d)
			e.redecorated(e.decoN, cornerInset, inner, d)
			e.redecorated(e.decoN, cornerBorder, edges, d)
		}
	}
}

// shadows draws s's outer or inset box shadows for the border box [x0,
// x1)×[y0, y1) with radii r, the bottom one first. Outer ones go in a run
// that paints after reserved command slot, or in place if slot is -1.
func (e *engine) shadows(list []style.Shadow, inset bool, slot int, opaque bool, bw [4]int32, x0, y0, x1, y1 int32, r *[4][2]float32) {
	key, lo := e.list.key, 0
	moved := !inset && slot >= 0
	if moved {
		e.list.setKey(e.own)
		lo = e.list.borders()
	}
	clip := [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}
	cr := *r
	if inset {
		clip = [4]float32{clip[0] + float32(bw[3]), clip[1] + float32(bw[0]), clip[2] - float32(bw[1]), clip[3] - float32(bw[2])}
		cr = insetRadii(r, bw)
		if clip[2] <= clip[0] || clip[3] <= clip[1] {
			return
		}
	}
	// Blink clips an outer shadow out of the border box, but out of the
	// box a pixel inside it under an opaque background, which hides the
	// shadow's edge.
	cut, cutR := clip, cr
	if !inset && opaque {
		cut = [4]float32{clip[0] + 1, clip[1] + 1, clip[2] - 1, clip[3] - 1}
		cutR = insetRadii(&cr, [4]int32{1, 1, 1, 1})
	}
	var tiles pagemem.Ref
	var tw, th [4]int32
	tiled := false
	for i := len(list) - 1; i >= 0; i-- {
		sh := &list[i]
		if (sh.Inset != 0) != inset || sh.Color>>24 == 0 {
			continue
		}
		sp := sh.Spread
		if inset {
			sp = -sp
		}
		box := [4]float32{clip[0] + sh.X - sp, clip[1] + sh.Y - sp, clip[2] + sh.X + sp, clip[3] + sh.Y + sp}
		// Where a box is broken across columns, Blink grows the shadow
		// past the break and clips it there (AdjustRectForSideClipping).
		if !inset && e.decoCut&cutTop != 0 {
			box[1] -= max(sh.Y, 0) + sh.Blur
		}
		if !inset && e.decoCut&cutBottom != 0 {
			box[3] += sh.Blur - min(sh.Y, 0)
		}
		var br [4][2]float32
		for k, c := range cr {
			if c[0] > 0 && c[1] > 0 {
				br[k] = spreadRadius(c, sp, clip[2]-clip[0], clip[3]-clip[1])
			}
		}
		sigma := sh.Blur / 2
		area := clip
		var m shadowMask
		var outer [4]float32
		if !inset {
			if box[2] <= box[0] || box[3] <= box[1] {
				continue
			}
			reach := float32(math.Ceil(float64(3 * sigma)))
			area = [4]float32{box[0] - reach, box[1] - reach, box[2] + reach, box[3] + reach}
			if e.blurRRect(&m, box, &br, sigma) {
				for k := range 2 {
					area[k] = min(area[k], float32(m.box[k]))
					area[k+2] = max(area[k+2], float32(m.box[k+2]))
				}
			}
		} else if box[2] > box[0] && box[3] > box[1] {
			// Blink fills the clip box grown by the blur radius, and by
			// as much again shifted back by the offset, less the box.
			g := sh.Blur + max(-sh.Spread, 0)
			outer = [4]float32{clip[0] - g, clip[1] - g, clip[2] + g, clip[3] + g}
			outer = [4]float32{
				min(outer[0], outer[0]+sh.X), min(outer[1], outer[1]+sh.Y),
				max(outer[2], outer[2]+sh.X), max(outer[3], outer[3]+sh.Y),
			}
			e.blurInset(&m, outer, box, &br, clip, sigma)
		}
		if !inset && e.decoCut&cutTop != 0 {
			area[1] = max(area[1], clip[1])
		}
		if !inset && e.decoCut&cutBottom != 0 {
			area[3] = min(area[3], clip[3])
		}
		for k, v := range area {
			area[k] = min(max(v, -farAway), farAway)
		}
		ax0, ay0 := int32(math.Floor(float64(area[0]))), int32(math.Floor(float64(area[1])))
		ax1, ay1 := int32(math.Ceil(float64(area[2]))), int32(math.Ceil(float64(area[3])))
		ref := e.frame.Alloc(uint32(unsafe.Sizeof(BoxShadow{})), 4)
		rec := (*BoxShadow)(e.mem.Ptr(ref))
		ox, oy := float32(ax0), float32(ay0)
		*rec = BoxShadow{
			Box:   [4]float32{box[0] - ox, box[1] - oy, box[2] - ox, box[3] - oy},
			R:     br,
			Clip:  [4]float32{cut[0] - ox, cut[1] - oy, cut[2] - ox, cut[3] - oy},
			CR:    cutR,
			Sigma: sigma,
			Inset: sh.Inset,
			Outer: [4]float32{outer[0] - ox, outer[1] - oy, outer[2] - ox, outer[3] - oy},
		}
		if !tiled {
			tiled = true
			tiles, tw, th = e.clipTiles(cut, &cutR)
		}
		rec.Tiles, rec.TW, rec.TH, rec.tiled = tiles, tw, th, e.tileOrigin(ax0, ay0)
		if sigma < 0.25 && br != [4][2]float32{} {
			if inset {
				rec.BTiles, rec.BW, rec.BH = e.holeTiles(outer, box, &br)
			} else {
				rec.BTiles, rec.BW, rec.BH = e.clipTiles(box, &br)
			}
		}
		if m.ref != 0 {
			rec.Mask, rec.MW, rec.MH, rec.CX, rec.CY = m.ref, m.w, m.h, m.cx, m.cy
			rec.MBox = [4]int32{m.box[0] - ax0, m.box[1] - ay0, m.box[2] - ax0, m.box[3] - ay0}
		}
		e.list.add(CmdShadow, ax0, ay0, ax1-ax0, ay1-ay0, sh.Color, ref)
	}
	if moved {
		e.list.after(slot, lo)
		e.list.setKey(key)
	}
}

// clipTiles is the coverage of the rounded rectangle box with radii r as
// Skia builds an antialiased clip of it, in the boxes its rounded corners
// span, as Shape's Tiles, over the pixels box touches.
func (e *engine) clipTiles(box [4]float32, r *[4][2]float32) (ref pagemem.Ref, tw, th [4]int32) {
	return e.cornerTiles(box, r, nil)
}

// holeTiles is clipTiles for the rounded rectangle as the hole Blink fills
// an inset shadow around, in outer: the rectangle and it filled even-odd
// with drawDRRect, the coverage left over.
func (e *engine) holeTiles(outer, box [4]float32, r *[4][2]float32) (ref pagemem.Ref, tw, th [4]int32) {
	return e.cornerTiles(box, r, &outer)
}

func (e *engine) cornerTiles(box [4]float32, r *[4][2]float32, outer *[4]float32) (ref pagemem.Ref, tw, th [4]int32) {
	if e.dry || box[2] <= box[0] || box[3] <= box[1] {
		return 0, tw, th
	}
	x0, y0, x1, y1 := floor32(box[0]), floor32(box[1]), ceil32(box[2]), ceil32(box[3])
	total := int64(0)
	for i, c := range r {
		if c[0] > 0 && c[1] > 0 {
			if i == 0 || i == 3 {
				tw[i] = ceil32(box[0]+c[0]) - x0
			} else {
				tw[i] = x1 - floor32(box[2]-c[0])
			}
			if i < 2 {
				th[i] = ceil32(box[1]+c[1]) - y0
			} else {
				th[i] = y1 - floor32(box[3]-c[1])
			}
			tw[i], th[i] = min(tw[i], x1-x0), min(th[i], y1-y0)
			total += int64(tw[i]) * int64(th[i])
		}
	}
	if total == 0 || total > maxLowered {
		return 0, [4]int32{}, [4]int32{}
	}
	ref = e.frame.Alloc(uint32(total), 16)
	at := [4][2]int32{{x0, y0}, {x1 - tw[1], y0}, {x1 - tw[2], y1 - th[2]}, {x0, y1 - th[3]}}
	ras := e.rast()
	ras.fill.RLE = outer == nil
	off := uint32(0)
	for i := range 4 {
		n := uint32(tw[i] * th[i])
		if n == 0 {
			continue
		}
		p := &ras.path
		p.Reset()
		rule := scan.NonZero
		if outer != nil {
			o := outer
			p.MoveTo(o[0], o[1])
			p.LineTo(o[2], o[1])
			p.LineTo(o[2], o[3])
			p.LineTo(o[0], o[3])
			p.Close()
			rule = scan.EvenOdd
		}
		rrectPath(p, box[0], box[1], box[2], box[3], r)
		dst := e.mem.Slice(ref+off, n)
		e.fillWhole(p, rule, dst, tw[i], th[i], at[i][0], at[i][1])
		if outer != nil {
			for k, v := range dst {
				dst[k] = 255 - v
			}
		}
		off += n
	}
	ras.fill.RLE = false
	return ref, tw, th
}

// shadowMask is a blurred rounded rectangle, as BoxShadow's Mask: w×h
// coverage at ref, laid over the canvas box box, stretched at cx, cy.
type shadowMask struct {
	ref    pagemem.Ref
	w, h   int32
	box    [4]int32
	cx, cy int32
}

// spreadRadius is corner radius c of a w×h box grown by spread sp, as
// Blink shapes a shadow's corners: a sharp corner stays sharper than its
// radius plus the spread.
func spreadRadius(c [2]float32, sp, w, h float32) [2]float32 {
	if sp <= 0 {
		return [2]float32{max(c[0]+sp, 0), max(c[1]+sp, 0)}
	}
	cov := 2 * min(c[0]/w, c[1]/h)
	var o [2]float32
	for i, r := range c {
		o[i] = r + sp
		if r <= sp && cov <= 1 {
			k := float64(1-r/sp) * float64(1-r/sp) * float64(1-r/sp)
			q := mul64(float64(cov)*float64(cov), float64(cov))
			o[i] = float32(float64(r) + float64(float64(sp)*(1-float64(k*(1-q)))))
		}
	}
	return o
}

// skRadii is r fitted to box as SkRRect fits them, scaled down to fit and
// with square corners zeroed; round reports that a corner is rounded and
// same that the four are equal.
func skRadii(box [4]float32, r *[4][2]float32) (rad [4][2]float32, round, same bool) {
	rad = *r
	w, h := float64(box[2])-float64(box[0]), float64(box[3])-float64(box[1])
	scale := 1.0
	for _, s := range [4][3]float64{
		{float64(rad[0][0]), float64(rad[1][0]), w}, {float64(rad[1][1]), float64(rad[2][1]), h},
		{float64(rad[2][0]), float64(rad[3][0]), w}, {float64(rad[3][1]), float64(rad[0][1]), h},
	} {
		if s[0]+s[1] > s[2] {
			scale = min(scale, s[2]/(s[0]+s[1]))
		}
	}
	same = true
	for i := range rad {
		if scale < 1 {
			rad[i] = [2]float32{float32(float64(rad[i][0]) * scale), float32(float64(rad[i][1]) * scale)}
		}
		if rad[i][0] > 0 && rad[i][1] > 0 {
			round = true
		} else {
			rad[i] = [2]float32{}
		}
		same = same && rad[i] == rad[0]
	}
	return rad, round, same
}

func roundOut(r [4]float32) [4]int32 {
	return [4]int32{
		int32(math.Floor(float64(r[0]))), int32(math.Floor(float64(r[1]))),
		int32(math.Ceil(float64(r[2]))), int32(math.Ceil(float64(r[3]))),
	}
}

// blurRRect sets m to the rounded rectangle box with radii r blurred with
// standard deviation sigma as Skia's blur mask filter draws it on the CPU,
// and reports whether it did. Skia blurs a small copy of the rectangle,
// its corners and a pixel between them, and stretches that into a
// nine-patch; if the corners leave no pixel between them, or the
// rectangle is an ellipse, it blurs the whole of it.
func (e *engine) blurRRect(m *shadowMask, box [4]float32, r *[4][2]float32, sigma float32) bool {
	rad, round, same := skRadii(box, r)
	b := int32(scan.BlurBorder(float64(sigma)))
	if e.dry || !round || b < 0 {
		return false
	}
	w, h := float64(box[2])-float64(box[0]), float64(box[3])-float64(box[1])
	ib := roundOut(box)
	m.box = [4]int32{ib[0] - b, ib[1] - b, ib[2] + b, ib[3] + b}
	oval := same && rad[0][0] >= float32(w/2) && rad[0][1] >= float32(h/2)
	left := int32(math.Ceil(float64(max(rad[0][0], rad[3][0])))) + b
	right := int32(math.Ceil(float64(max(rad[1][0], rad[2][0])))) + b
	top := int32(math.Ceil(float64(max(rad[0][1], rad[1][1])))) + b
	bottom := int32(math.Ceil(float64(max(rad[2][1], rad[3][1])))) + b
	sw, sh := left+right+1, top+bottom+1
	src := [4]float32{0, 0, float32(sw), float32(sh)}
	m.cx, m.cy = b+left, b+top
	if oval || float64(sw) >= w || float64(sh) >= h {
		sw, sh = ib[2]-ib[0], ib[3]-ib[1]
		src = [4]float32{box[0] - float32(ib[0]), box[1] - float32(ib[1]), box[2] - float32(ib[0]), box[3] - float32(ib[1])}
		m.cx, m.cy = -1, -1
	}
	p := &e.rast().path
	p.Reset()
	rrectPath(p, src[0], src[1], src[2], src[3], &rad)
	return e.blurPath(m, scan.NonZero, sw, sh, b, sigma)
}

// blurInset sets m to an inset shadow's mask as Blink draws one whose
// rectangle box has rounded corners r: the rectangle outer less box,
// blurred as Skia's blur mask filter blurs a path, over the part of it
// within a blur's reach of the box clip it is clipped to.
func (e *engine) blurInset(m *shadowMask, outer, box [4]float32, r *[4][2]float32, clip [4]float32, sigma float32) bool {
	rad, _, _ := skRadii(box, r)
	b := int32(scan.BlurBorder(float64(sigma)))
	if e.dry || b < 0 {
		return false
	}
	src := roundOut([4]float32{outer[0] - 0.5, outer[1] - 0.5, outer[2] + 0.5, outer[3] + 0.5})
	cb := roundOut(clip)
	src = [4]int32{max(src[0], cb[0]-b), max(src[1], cb[1]-b), min(src[2], cb[2]+b), min(src[3], cb[3]+b)}
	if src[2] <= src[0] || src[3] <= src[1] {
		return false
	}
	m.box = [4]int32{src[0] - b, src[1] - b, src[2] + b, src[3] + b}
	m.cx, m.cy = -1, -1
	ox, oy := float32(src[0]), float32(src[1])
	p := &e.rast().path
	p.Reset()
	p.MoveTo(outer[0]-ox, outer[1]-oy)
	p.LineTo(outer[2]-ox, outer[1]-oy)
	p.LineTo(outer[2]-ox, outer[3]-oy)
	p.LineTo(outer[0]-ox, outer[3]-oy)
	p.Close()
	rrectPath(p, box[0]-ox, box[1]-oy, box[2]-ox, box[3]-oy, &rad)
	return e.blurPath(m, scan.EvenOdd, src[2]-src[0], src[3]-src[1], b, sigma)
}

// blurPath fills the path in e.rast().path over sw×sh pixels and blurs
// that with standard deviation sigma, growing it by b, into m.
func (e *engine) blurPath(m *shadowMask, rule scan.FillRule, sw, sh, b int32, sigma float32) bool {
	m.w, m.h = sw+2*b, sh+2*b
	if int64(m.w)*int64(m.h) > maxLowered {
		return false
	}
	ras := e.rast()
	n := int(sw) * int(sh)
	if cap(ras.blurSrc) < n {
		ras.blurSrc = make([]byte, n)
	}
	in := ras.blurSrc[:n]
	clear(in)
	ras.fill.Fill(&ras.path, rule, in, int(sw), int(sh), int(sw))
	size := uint32(m.w) * uint32(m.h)
	m.ref = e.frame.Alloc(size, 16)
	e.blur(float64(sigma), in, sw, sh, e.mem.Slice(m.ref, size))
	return true
}

// blur blurs the sw×sh mask in with standard deviation sigma into out,
// grown by the blur's border, copying the blur of a mask a layout
// before blurred alike.
func (e *engine) blur(sigma float64, in []byte, sw, sh int32, out []byte) {
	var rs *Rasters
	var k rasterKey
	if e.res != nil && e.res.Rasters != nil {
		rs = e.res.Rasters
		k = rs.blurKey(in, sw, sh, sigma, uint32(len(out)))
		if rs.get(k, out, nil) {
			return
		}
	}
	e.rast().blur.Blur(sigma, in, int(sw), int(sh), out)
	if rs != nil {
		rs.put(k, out, nil)
	}
}

// farAway bounds the shadows' and outlines' reach, in px, well past any
// canvas, so that their boxes stay within int32.
const farAway = 1 << 24

// outline draws s's outline around the border box [x0, x1)×[y0, y1) with
// radii r, over everything else in paint group group.
func (e *engine) outline(s *style.Style, ex *style.Ext, group uint32, x0, y0, x1, y1 int32, r *[4][2]float32) {
	w := max(snap(min(ex.OutlineWidth, farAway)), 1)
	d := snap(min(max(ex.OutlineOffset, -farAway), farAway)) + w
	var or [4][2]float32
	for i, c := range r {
		if c[0] > 0 && c[1] > 0 {
			or[i] = [2]float32{max(c[0]+float32(d), 0), max(c[1]+float32(d), 0)}
		}
	}
	c := ex.OutlineColor
	if c == 0 {
		c = s.Color
	}
	bs := ex.OutlineStyle
	key := e.list.key
	e.list.setKey(group*nPhases + phaseOutline)
	if bs == style.BorderAuto {
		e.focusRing(s, ex, c, x0, y0, x1, y1, r)
		e.list.setKey(key)
		return
	}
	e.placedBorders(&[4]style.BorderStyle{bs, bs, bs, bs}, [4]uint32{c, c, c, c}, x0-d, y0-d, x1+d, y1+d, [4]int32{w, w, w, w}, &or)
	e.list.setKey(key)
}

// focusRing draws outline-style auto as Chrome's focus ring around the
// border box [x0, x1)×[y0, y1): two 2px strokes, the inner in c on the box
// moved out by outline-offset, less up to 1px of its border, and a white
// one 1px further out under it, with corners rounded at least 3px, or as
// the theme rounds a control it draws. In the dark scheme the inner one is
// white whatever c is, and the outer one near black.
func (e *engine) focusRing(s *style.Style, ex *style.Ext, c uint32, x0, y0, x1, y1 int32, r *[4][2]float32) {
	off := int32(min(max(ex.OutlineOffset, -farAway), farAway))
	off = int32(float32(off) - min(s.Border[0], s.Border[1], s.Border[2], s.Border[3], 1))
	off = max(off, -(y1-y0)/2, -(x1-x0)/2)
	rad := float32(3)
	if ex.Native&style.NativeCorner != 0 {
		rad = 2
	} else if r[0][0] > 0 && r[0][1] > 0 {
		rad = max(min(r[0][0], r[0][1])+float32(off), 3)
	}
	ring := func(c uint32, out int32, rad float32) {
		x, y := float32(x0-out), float32(y0-out)
		w, h := float32(x1-x0+2*out), float32(y1-y0+2*out)
		e.controlPath(c, 2, 0, func() { e.svgRoundRect(x, y, w, h, rad, rad) })
	}
	outer := uint32(white)
	if s.Scheme == style.SchemeDark {
		c, outer = white, 0xff101010
	}
	ring(outer, off+1, rad+min(max(rad-3, 0), 1))
	ring(c, off, rad)
}

// borderWidths is s's border widths in whole pixels, at least 1 where set.
func borderWidths(s *style.Style) [4]int32 {
	var bw [4]int32
	for i, v := range s.Border {
		if v > 0 {
			bw[i] = max(1, snap(v))
		}
	}
	return bw
}

// radii resolves x's corner radii for a w×h border box and scales them
// down together until adjacent ones fit (CSS Backgrounds 5.5). round
// reports whether any corner is rounded.
func radii(x *style.Ext, w, h int32) (r [4][2]float32, round bool) {
	return cutRadii(x, w, h, 0)
}

// cutRadii is radii for a box broken across columns: cut has cutTop if it
// is broken at its top, cutBottom at its bottom, which square those
// corners before the radii are fitted (Blink's sides to include).
func cutRadii(x *style.Ext, w, h int32, cut uint8) (r [4][2]float32, round bool) {
	if !x.Rounded() {
		return r, false
	}
	base := [2]float32{float32(w), float32(h)}
	for i, c := range x.Radius {
		for k, v := range c {
			r[i][k] = max(v+x.RadiusPct[i][k]*base[k]/100, 0)
		}
	}
	if cut&cutTop != 0 {
		r[0], r[1] = [2]float32{}, [2]float32{}
	}
	if cut&cutBottom != 0 {
		r[2], r[3] = [2]float32{}, [2]float32{}
	}
	f := 1.0
	fit := func(a, b, side float32) {
		if sum := float64(a) + float64(b); sum > float64(side) {
			f = min(f, float64(side)/sum)
		}
	}
	fit(r[0][0], r[1][0], base[0])
	fit(r[3][0], r[2][0], base[0])
	fit(r[0][1], r[3][1], base[1])
	fit(r[1][1], r[2][1], base[1])
	for i := range r {
		r[i][0] *= float32(f)
		r[i][1] *= float32(f)
		if r[i][0] <= 0 || r[i][1] <= 0 {
			r[i] = [2]float32{}
		} else {
			round = true
		}
	}
	return r, round
}

// shape emits a CmdShape for the box [x0, x1)×[y0, y1) with corner radii r,
// less the box inset by hole if not nil, keeping only sides if not 0,
// and, filled in color as Skia fills it in runs, the pixels its fill
// covers just outside the box's left and right sides.
func (e *engine) shape(x0, y0, x1, y1 int32, r *[4][2]float32, color uint32, hole *[4]int32, sides uint32) *Shape {
	if color>>24 == 0 || x1 <= x0 || y1 <= y0 {
		return nil
	}
	bleed := sides == 0 && !e.shapeOwn && e.shapeStroke != 1 && !scan.MaskSized(x1-x0, y1-y0)
	e.shapeBleed = bleed
	sh := e.shapeClip(x0, y0, x1, y1, r, color, hole, sides)
	e.shapeBleed = false
	if bleed && sh != nil {
		// A side whose corners are square has no column; the others have
		// one, empty while nothing is drawn there, for Flow.Round to fill.
		for i, ref := range e.bleed {
			if r[i] != ([2]float32{}) || r[3-i] != ([2]float32{}) {
				e.list.add(CmdMaskTwo, [2]int32{x0 - 1, x1}[i], y0, min(int32(ref), 1), y1-y0, color, ref)
			}
		}
	}
	e.bleed = [2]pagemem.Ref{}
	return sh
}

// shapeClip is shape without the pixels outside the box, for a shape an
// image is drawn through or that clips one, as Blink clips to it.
func (e *engine) shapeClip(x0, y0, x1, y1 int32, r *[4][2]float32, color uint32, hole *[4]int32, sides uint32) *Shape {
	if color>>24 == 0 || x1 <= x0 || y1 <= y0 {
		return nil
	}
	ref := e.frame.Alloc(uint32(unsafe.Sizeof(Shape{})), 4)
	sh := (*Shape)(e.mem.Ptr(ref))
	sh.R, sh.Sides = *r, sides
	if hole != nil {
		sh.In, sh.HR, sh.Hole, sh.Square = *hole, insetRadii(r, *hole), 1, e.bleeding
	}
	e.shapeTiles(sh, x0, y0, x1, y1)
	e.list.add(CmdShape, x0, y0, x1-x0, y1-y0, color, ref)
	return sh
}

// fillBleed fills p, as fillWholeTwo does, in the column just outside
// corner i of the box [x0, x1)×[y0, y1), th rows from y, into e.bleed.
func (e *engine) fillBleed(p *scan.Path, rule scan.FillRule, i int, x0, y0, x1, y1, y, th int32) {
	side := 0
	x := x0 - 1
	if i == 1 || i == 2 {
		side, x = 1, x1
	}
	if e.bleedTry.Len() < int(2*th) {
		e.bleedTry = pagemem.MakeVec[byte](e.scratch, int(max(2*th, 64)))
	}
	try := e.bleedTry.Slice()[:2*th]
	clear(try)
	e.fillWholeTwo(p, rule, try[:th], try[th:], 1, th, x, y)
	if !slices.ContainsFunc(try[:th], func(a byte) bool { return a != 0 }) {
		return
	}
	h := y1 - y0
	if e.bleed[side] == 0 {
		e.bleed[side] = e.frame.Alloc(uint32(2*h), 16)
	}
	col := e.mem.Slice(e.bleed[side], uint32(2*h))
	copy(col[y-y0:], try[:th])
	copy(col[h+y-y0:], try[th:])
}

// shapeTiles fills in sh.Tiles for shape sh over [x0, x1)×[y0, y1): its
// outline, less its hole, filled as Skia fills a rounded rectangle's path,
// in the boxes its rounded corners span.
func (e *engine) shapeTiles(sh *Shape, x0, y0, x1, y1 int32) {
	if e.dry {
		return
	}
	w, h := x1-x0, y1-y0
	var tw, th [4]int32
	total := int64(0)
	for i, c := range sh.R {
		if c[0] > 0 && c[1] > 0 {
			tw[i] = min(int32(math.Ceil(float64(c[0]))), w)
			th[i] = min(int32(math.Ceil(float64(c[1]))), h)
			total += int64(tw[i]) * int64(th[i])
		}
	}
	if total == 0 || total > maxLowered {
		return
	}
	if sh.edgeOK {
		const far = 1 << 30
		c := [4]int32{-far, -far, far, far}
		if sh.cutOK {
			c = [4]int32{x0 + sh.cut[0], y0 + sh.cut[1], x0 + sh.cut[2], y0 + sh.cut[3]}
		}
		if c = e.edgeCut(c); c[0] > x0-2 || c[1] > y0-1 || c[2] < x1+2 || c[3] < y1+1 {
			e.shapeCut = &c
			defer func() { e.shapeCut = nil }()
		}
	}
	ref := e.frame.Alloc(2*uint32(total), 16)
	two := ref + uint32(total)
	at := [4][2]int32{{x0, y0}, {x1 - tw[1], y0}, {x1 - tw[2], y1 - th[2]}, {x0, y1 - th[3]}}
	off := uint32(0)
	rs := e.rast()
	p := &rs.path
	if s := e.shapeStroke; s > 0 {
		// The stroke's straight edges fall on the same whole pixels as the
		// ring's.
		e.ringCenter(float32(x0), float32(y0), float32(x1), float32(y1), s, &sh.R)
		if s > 1 {
			rs.stroker.Stroke(&rs.strokeOut, &rs.center, float32(s), 4, scan.ButtCap, scan.MiterJoin, 1)
		}
	}
	// Skia fills a clip's path in runs, as it keeps the clip.
	rs.fill.RLE = sh.Clip
	rs.fill.Layer = sh.layerAt(x0, y0)
	for i := range 4 {
		n := uint32(tw[i] * th[i])
		if n == 0 {
			continue
		}
		p.Reset()
		if e.shapeStroke == 1 {
			// Skia draws a stroke no wider than a pixel as a hairline.
			o := &rs.center
			p.Verbs = append(p.Verbs, o.Verbs...)
			p.Weights = append(p.Weights, o.Weights...)
			p.Points = append(p.Points, o.Points...)
			p.ScaleTranslate(1, 1, -float32(at[i][0]), -float32(at[i][1]))
			e.hairMask(p, e.mem.Slice(ref+off, n), e.mem.Slice(two+off, n), tw[i], th[i], at[i][0], at[i][1])
			off += n
			continue
		}
		if e.shapeOwn {
			// Blended as blitAntiH blends each pixel, its marks left out,
			// and filled in runs, whose coverage Skia snaps, as Chrome
			// fills thumbs however short.
			rrectPath(p, 0, 0, float32(w), float32(h), &sh.R)
			rle := rs.fill.RLE
			rs.fill.RLE = true
			rs.fill.FillIn(p, scan.EvenOdd, false, e.mem.Slice(ref+off, n), int(tw[i]), int(th[i]), int(tw[i]), int(at[i][0]-x0), int(at[i][1]-y0), [4]int{0, 0, int(w), int(h)})
			rs.fill.RLE = rle
			off += n
			continue
		}
		if e.shapeStroke > 0 {
			o := &rs.strokeOut
			p.Verbs = append(p.Verbs, o.Verbs...)
			p.Weights = append(p.Weights, o.Weights...)
			p.Points = append(p.Points, o.Points...)
			e.fillWholeTwo(p, scan.NonZero, e.mem.Slice(ref+off, n), e.mem.Slice(two+off, n), tw[i], th[i], at[i][0], at[i][1])
			if e.shapeBleed {
				e.fillBleed(p, scan.NonZero, i, x0, y0, x1, y1, at[i][1], th[i])
			}
			off += n
			continue
		}
		if in := e.shapeInset; in != ([4]float32{}) {
			ir := insetRadiiF(&sh.R, in)
			rrectPath(p, float32(x0)+in[3], float32(y0)+in[0], float32(x1)-in[1], float32(y1)-in[2], &ir)
		} else if sh.Square {
			rectPath(p, float32(x0), float32(y0), float32(x1), float32(y1))
		} else {
			rrectPath(p, float32(x0), float32(y0), float32(x1), float32(y1), &sh.R)
		}
		if sh.Hole != 0 && x0+sh.In[3] < x1-sh.In[1] && y0+sh.In[0] < y1-sh.In[2] {
			rrectPath(p, float32(x0+sh.In[3]), float32(y0+sh.In[0]), float32(x1-sh.In[1]), float32(y1-sh.In[2]), &sh.HR)
		}
		e.fillWholeTwo(p, scan.EvenOdd, e.mem.Slice(ref+off, n), e.mem.Slice(two+off, n), tw[i], th[i], at[i][0], at[i][1])
		if e.shapeBleed && !sh.Square {
			e.fillBleed(p, scan.EvenOdd, i, x0, y0, x1, y1, at[i][1], th[i])
		}
		off += n
	}
	rs.fill.RLE, rs.fill.Layer = false, [4]int{}
	sh.Tiles, sh.Two, sh.TW, sh.TH = ref, two, tw, th
	sh.tiled, sh.stroke, sh.Bleed = e.tileOrigin(x0, y0), e.shapeStroke, e.shapeInset
	sh.tiled.plain = sh.tiled.plain || e.shapeOwn
	if sh.Shader || sh.Clip {
		e.shapeStarts(sh, x0, y0, x1, y1)
	}
}

// ringCenter puts in e.rast().center the rounded rectangle down the
// middle of a border s wide all round box x0, y0, x1, y1 with radii r,
// which Blink strokes s wide.
func (e *engine) ringCenter(x0, y0, x1, y1 float32, s int32, r *[4][2]float32) {
	hs := float32(s) / 2
	var cr [4][2]float32
	for i, c := range r {
		if c != ([2]float32{}) {
			cr[i] = [2]float32{c[0] - hs, c[1] - hs}
		}
	}
	c := &e.rast().center
	c.Reset()
	skRRectPath(c, x0+hs, y0+hs, x1-hs, y1-hs, &cr)
}

// layerAt is sh.layer for its box at (x, y), in canvas pixels.
func (sh *Shape) layerAt(x, y int32) [4]int {
	l := sh.layer
	if l == [4]int32{} {
		return [4]int{}
	}
	return [4]int{int(x + l[0]), int(y + l[1]), int(x + l[2]), int(y + l[3])}
}

// shapeStarts fills in sh.Starts for shape sh over [x0, x1)×[y0, y1)
// where Blink fills it with an image's shader, or draws an image through
// it as a clip: on the rows its corners round, where the runs Skia's
// legacy blitter shades start, as shapeTiles fills them.
func (e *engine) shapeStarts(sh *Shape, x0, y0, x1, y1 int32) {
	sh.Starts, sh.SB, sh.SW = 0, [2]int32{}, 0
	w, h := x1-x0, y1-y0
	if e.dry || sh.Tiles == 0 || !e.shaderRRect(sh, w, h) && !clipRRect(sh) {
		return
	}
	top, bot := max(sh.TH[0], sh.TH[1]), max(sh.TH[2], sh.TH[3])
	if top+bot >= h {
		top, bot = h, 0
	}
	n := int64(w) * int64(top+bot)
	if n == 0 || n > maxLowered {
		return
	}
	cov := e.frame.Alloc(2*uint32(n), 16)
	starts := cov + pagemem.Ref(n)
	rs := e.rast()
	off := pagemem.Ref(0)
	for _, b := range [2][2]int32{{y0, top}, {y1 - bot, bot}} {
		k := uint32(w * b[1])
		if k == 0 {
			continue
		}
		rs.path.Reset()
		rrectPath(&rs.path, float32(x0), float32(y0), float32(x1), float32(y1), &sh.R)
		rs.fill.Starts(e.mem.Slice(starts+off, k))
		rs.fill.RLE, rs.fill.Layer = sh.Clip, sh.layerAt(x0, y0)
		e.fillWholeTwo(&rs.path, scan.EvenOdd, e.mem.Slice(cov+off, k), nil, w, b[1], x0, b[0])
		rs.fill.RLE, rs.fill.Layer = false, [4]int{}
		rs.fill.Starts(nil)
		off += pagemem.Ref(k)
	}
	sh.Starts, sh.SB, sh.SW = starts, [2]int32{top, bot}, w
}

// borderRec is a border as drawn, for retile to draw again where its box
// is placed: its commands [c0, c1), the first at x, y then, and what
// borders was given.
type borderRec struct {
	c0, c1 uint32
	x, y   int32
	plain  bool
	bleed  bool
	bs     [4]style.BorderStyle
	color  [4]uint32
	box    [4]int32
	bw     [4]int32
	r      [4][2]float32
}

// placedBorders is borders for a box that may be moved once laid out,
// recorded if it is drawn through masks, which Chrome's tiles fill where
// the box ends up.
func (e *engine) placedBorders(bs *[4]style.BorderStyle, color [4]uint32, x0, y0, x1, y1 int32, bw [4]int32, r *[4][2]float32) {
	c0 := e.list.Cmds.Len()
	e.borders(bs, color, x0, y0, x1, y1, bw, r)
	c1 := e.list.Cmds.Len()
	if e.dry {
		return
	}
	for i := c0; i < c1; i++ {
		if k := e.list.Cmds.At(i).Kind; (k == CmdMask || k == CmdMaskTwo) && !shapeColumn(e.list.Cmds.Slice(), i) {
			if e.borderRecs.Cap() == 0 {
				e.borderRecs = pagemem.NewVec[borderRec](e.scratch, 16)
			}
			c := e.list.Cmds.At(c0)
			e.borderRecs.Push(borderRec{uint32(c0), uint32(c1), c.X, c.Y, e.tileOrigin(0, 0).plain, e.bleeding, *bs, color, [4]int32{x0, y0, x1, y1}, bw, *r})
			return
		}
	}
}

// redrawBorder draws border b again where its box is now, if it moved or
// force.
func (e *engine) redrawBorder(rec *borderRec, force bool) {
	b := *rec
	first := e.list.Cmds.At(int(b.c0))
	dx, dy := first.X-b.x, first.Y-b.y
	if b.plain || dx == 0 && dy == 0 && !force {
		return
	}
	n0 := e.list.Cmds.Len()
	e.bleeding = b.bleed
	e.borders(&b.bs, b.color, b.box[0]+dx, b.box[1]+dy, b.box[2]+dx, b.box[3]+dy, b.bw, &b.r)
	e.bleeding = false
	if e.list.Cmds.Len()-n0 == int(b.c1-b.c0) && e.sameBorder(int(b.c0), n0, int(b.c1-b.c0)) {
		for k := range int(b.c1 - b.c0) {
			o, n := e.list.Cmds.At(int(b.c0)+k), e.list.Cmds.At(n0+k)
			o.X, o.Y, o.W, o.H, o.Mask = n.X, n.Y, n.W, n.H, n.Mask
		}
	}
	e.list.Cmds.Truncate(n0)
}

// sameBorder reports whether the n commands from a and from b are the
// same but for their masks' coverage and bounds.
func (e *engine) sameBorder(a, b, n int) bool {
	for k := range n {
		o, c := e.list.Cmds.At(a+k), e.list.Cmds.At(b+k)
		if o.Kind != c.Kind || o.Color != c.Color || o.Kind != CmdMask && o.Kind != CmdMaskTwo && (o.X != c.X || o.Y != c.Y || o.W != c.W || o.H != c.H) {
			return false
		}
	}
	return true
}

// tileOrigin is the tileOrigin of a command at x, y filling its tiles now.
func (e *engine) tileOrigin(x, y int32) tileOrigin {
	return tileOrigin{x, y, e.svgPatterns > 0 || e.svgFilters > 0 || e.xformRec != 0}
}

// retile fills again the corner tiles of the shapes, shadows' clips and
// rounded clips that moved since they were filled, where Chrome's raster
// tiles cut them in a different place: a float or an inline-block is laid
// out before it is placed. With force, it fills them all again, in tiles
// of another size.
func (e *engine) retile(force bool) {
	for i := range e.borderRecs.Len() {
		e.redrawBorder(e.borderRecs.At(i), force)
	}
	cmds := e.list.Cmds.Slice()
	for i := range cmds {
		e.retileCmd(cmds, i, force)
	}
	for i := range e.svgRefills.Len() {
		e.svgRefill(e.svgRefills.At(i), force)
	}
}

// recutShape sets the clip shape sh, of command c, is filled through to
// the one around it once the boxes are placed, and reports whether it
// changed: none if it holds what the shape's edges reach, or if the
// shape is in a transformed box, which lowering fills again.
func (e *engine) recutShape(sh *Shape, c *Cmd) bool {
	if sh.tiled.plain {
		return false
	}
	const far = 1 << 30
	d := e.deviceClip([4]int32{-far, -far, far, far}, c.Clip, 0, 0)
	cut, ok := shapeClip(d, c)
	edge, edgeOK := shapeClip(e.edgeCut(d), c)
	if ok == sh.cutOK && cut == sh.cut && edgeOK == sh.edgeOK && edge == sh.edge {
		return false
	}
	sh.cut, sh.cutOK, sh.edge, sh.edgeOK = cut, ok, edge, edgeOK
	return true
}

// shapeClip is clip d from the origin of shape command c, if it cuts
// what the shape's edges reach.
func shapeClip(d [4]int32, c *Cmd) ([4]int32, bool) {
	if d[0] > c.X-2 || d[1] > c.Y-1 || d[2] < c.X+c.W+2 || d[3] < c.Y+c.H+1 {
		return [4]int32{d[0] - c.X, d[1] - c.Y, d[2] - c.X, d[3] - c.Y}, true
	}
	return [4]int32{}, false
}

// retileCmd fills again the corner tiles of shape, shadow or rounded clip
// cmds[i] if it moved since they were filled and the tiles cut them in
// another place, or if force.
func (e *engine) retileCmd(cmds []Cmd, i int, force bool) {
	c := &cmds[i]
	recut := func(o tileOrigin, box [4]int32, tw, th *[4]int32) bool {
		return force && !o.plain || e.recut(o, c.X, c.Y, box, tw, th)
	}
	switch c.Kind {
	case CmdShape:
		sh := (*Shape)(e.mem.Ptr(c.Mask))
		box := [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}
		cut := !force && sh.Tiles != 0 && e.recutShape(sh, c)
		if sh.Tiles != 0 && recut(sh.tiled, box, &sh.TW, &sh.TH) || cut {
			e.refillShape(cmds, i)
		}
	case CmdShadow:
		b := (*BoxShadow)(e.mem.Ptr(c.Mask))
		x, y := float32(c.X), float32(c.Y)
		cut := [4]float32{b.Clip[0] + x, b.Clip[1] + y, b.Clip[2] + x, b.Clip[3] + y}
		box := [4]int32{int32(cut[0]), int32(cut[1]), int32(cut[2]), int32(cut[3])}
		sb := [4]float32{b.Box[0] + x, b.Box[1] + y, b.Box[2] + x, b.Box[3] + y}
		clip := b.Tiles != 0 && recut(b.tiled, box, &b.TW, &b.TH)
		own := b.BTiles != 0 && recut(b.tiled, pixels(sb), &b.BW, &b.BH)
		if clip {
			b.Tiles, b.TW, b.TH = e.clipTiles(cut, &b.CR)
		}
		if own && b.Inset != 0 {
			outer := [4]float32{b.Outer[0] + x, b.Outer[1] + y, b.Outer[2] + x, b.Outer[3] + y}
			b.BTiles, b.BW, b.BH = e.holeTiles(outer, sb, &b.R)
		} else if own {
			b.BTiles, b.BW, b.BH = e.clipTiles(sb, &b.R)
		}
		if clip || own {
			b.tiled = e.tileOrigin(c.X, c.Y)
		}
	case CmdLayer:
		if c.Color&LayerBleed == 0 || c.Mask == 0 {
			break
		}
		lm := (*LayerMask)(e.mem.Ptr(c.Mask))
		box := [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}
		lm.Box = [4]float32{float32(box[0]), float32(box[1]), float32(box[2]), float32(box[3])}
		if lm.Tiles != 0 && recut(lm.tiled, box, &lm.TW, &lm.TH) {
			lm.Tiles, lm.TW, lm.TH = e.clipTiles(lm.Box, &lm.R)
			lm.tiled = e.tileOrigin(c.X, c.Y)
		}
	case cmdMask:
		lm := (*LayerMask)(e.mem.Ptr(c.Mask))
		box := [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}
		if lm.Tiles != 0 && recut(lm.tiled, box, &lm.TW, &lm.TH) {
			lm.Tiles, lm.TW, lm.TH = e.clipTiles([4]float32{float32(box[0]), float32(box[1]), float32(box[2]), float32(box[3])}, &lm.R)
			lm.tiled = e.tileOrigin(c.X, c.Y)
		}
	}
}

// unlayer moves the commands that order moved into the pixels of their
// layers back to where they were drawn, with sign 1, or into the pixels
// again, with -1: the tiles of the layer a layer is drawn onto cut what
// it draws where it lands there.
func (e *engine) unlayer(sign int32) {
	l := e.list
	for i := range l.Cmds.Len() {
		c := l.Cmds.At(i)
		if c.Kind != CmdXform || c.Mask == 0 {
			continue
		}
		xf := (*Xform)(e.mem.Ptr(c.Mask))
		for _, r := range l.Sub.Slice()[xf.Lo:xf.Hi] {
			e.translateLayers(int(r.Lo), int(r.Hi), sign*xf.Org[0], sign*xf.Org[1])
		}
	}
}

// translateLayers is translate for commands that are moved and back
// again, with the masks, in canvas pixels, the layers ending among them
// are drawn through: retileCmd sets a bleed layer's from where its
// commands are while they are moved.
func (e *engine) translateLayers(from, to int, dx, dy int32) {
	l := e.list
	l.translate(from, to, dx, dy)
	if dx == 0 && dy == 0 {
		return
	}
	for i := from; i < to; i++ {
		if c := l.Cmds.At(i); c.Kind == CmdLayerEnd && c.Mask != 0 && c.Color&LayerSaved == 0 {
			(*LayerMask)(e.mem.Ptr(c.Mask)).move(dx, dy)
		}
	}
}

// retileLayers fills again, in the tiles of the layer Chrome composites
// each box fixed or sticky in the viewport in, the borders, corner tiles
// and kept SVG masks of what it draws, which were filled in the page's.
// Chrome draws a layer from its corner: its commands are moved there
// while they are filled, for the paths to be built where Chrome builds
// them.
func (e *engine) retileLayers() {
	l := e.list
	type layer struct {
		runs      []Run
		org, size [2]int32
	}
	var layers []layer
	order := l.Order.Slice()
	// The content composited over fixed layers holds composited boxes:
	// those are retiled in their own layers after it.
	for _, q := range l.Planes.Slice() {
		if q.Content {
			layers = append(layers, layer{order[q.Lo:q.Hi], q.Org, [2]int32{q.Rect[2] - q.Org[0], q.Rect[3] - q.Org[1]}})
		}
	}
	outers := len(layers)
	for _, f := range l.FixedLayers.Slice() {
		layers = append(layers, layer{order[f.Lo:f.Hi], f.Org, [2]int32{f.Rect[2] - f.Org[0], f.Rect[3] - f.Org[1]}})
	}
	for _, c := range l.Composited.Slice() {
		layers = append(layers, layer{[]Run{{c.Lo, c.Hi}}, c.Org, c.Size})
	}
	if len(layers) == 0 {
		return
	}
	type span struct{ lo, hi, layer uint32 }
	var spans, outer []span
	for k, f := range layers {
		for _, r := range f.runs {
			if r.Lo < r.Hi {
				if k < outers {
					outer = append(outer, span{r.Lo, r.Hi, uint32(k)})
				} else {
					spans = append(spans, span{r.Lo, r.Hi, uint32(k)})
				}
			}
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.lo, b.lo) })
	slices.SortFunc(outer, func(a, b span) int { return cmp.Compare(a.lo, b.lo) })
	find := func(spans []span, i uint32) int {
		k, _ := slices.BinarySearchFunc(spans, i+1, func(s span, v uint32) int { return cmp.Compare(s.lo, v) })
		if k > 0 && i < spans[k-1].hi {
			return int(spans[k-1].layer)
		}
		return -1
	}
	layerOf := func(i uint32) int {
		if k := find(spans, i); k >= 0 {
			return k
		}
		return find(outer, i)
	}
	borders := make([][]int32, len(layers))
	for i := range e.borderRecs.Len() {
		if b := e.borderRecs.At(i); b.c0 < b.c1 {
			if k := layerOf(b.c0); k >= 0 {
				borders[k] = append(borders[k], int32(i))
			}
		}
	}
	svgs := make([][]int32, len(layers))
	for i := range e.svgRefills.Len() {
		if r := e.svgRefills.At(i); r.cmd != 0 {
			if k := layerOf(uint32(r.cmd - 1)); k >= 0 {
				svgs[k] = append(svgs[k], int32(i))
			}
		}
	}
	page := e.grid
	for k, f := range layers {
		for _, r := range f.runs {
			e.translateLayers(int(r.Lo), int(r.Hi), -f.org[0], -f.org[1])
		}
		w, h := int(f.size[0]), int(f.size[1])
		t := scan.TileSize(w, h)
		e.grid = scan.Grid{W: w, H: h, TW: t[0], TH: t[1]}
		for _, i := range borders[k] {
			e.redrawBorder(e.borderRecs.At(int(i)), true)
		}
		for _, r := range f.runs {
			for i := r.Lo; i < r.Hi; i++ {
				e.retileCmd(l.Cmds.Slice(), int(i), true)
			}
		}
		for _, i := range svgs[k] {
			e.svgRefill(e.svgRefills.At(int(i)), true)
		}
		for _, r := range f.runs {
			e.translateLayers(int(r.Lo), int(r.Hi), f.org[0], f.org[1])
		}
	}
	e.grid = page
}

// recut reports whether the corner tiles tw×th of box, filled with their
// command at o and now at x, y, are cut by Chrome's raster tiles where
// they are now or where they were filled, which then cut them wrongly.
func (e *engine) recut(o tileOrigin, x, y int32, box [4]int32, tw, th *[4]int32) bool {
	if o.plain || o.x == x && o.y == y {
		return false
	}
	dx, dy := x-o.x, y-o.y
	for i := range 4 {
		if tw[i] == 0 {
			continue
		}
		ax, ay := box[0], box[1]
		if i == 1 || i == 2 {
			ax = box[2] - tw[i]
		}
		if i >= 2 {
			ay = box[3] - th[i]
		}
		for _, d := range [2][2]int32{{0, 0}, {dx, dy}} {
			// Cut by a tile, or reaching the layer's left, that clips it.
			px, py := int(ax-d[0]), int(ay-d[1])
			if g := &e.grid; px <= g.X || g.TileOrigin(0, px) != g.TileOrigin(0, px+int(tw[i])-1) || g.TileOrigin(1, py) != g.TileOrigin(1, py+int(th[i])-1) {
				return true
			}
		}
	}
	return false
}

// borders draws a border of styles bs and widths bw (top, right, bottom,
// left) inside the box [x0, x1)×[y0, y1) with corner radii r.
func (e *engine) borders(bs *[4]style.BorderStyle, color [4]uint32, x0, y0, x1, y1 int32, bw [4]int32, r *[4][2]float32) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	if e.mitered(bs, color, x0, y0, x1, y1, bw, r) {
		return
	}
	// Grooves, ridges and double borders are an outer and an inner border.
	two := false
	for i, b := range bs {
		if bw[i] > 0 && (b == style.BorderGroove || b == style.BorderRidge || b == style.BorderDouble && bw[i] >= 3) {
			two = true
		}
	}
	if two {
		var os, is [4]style.BorderStyle
		var ow, iw, off [4]int32
		for i, b := range bs {
			w := bw[i]
			switch {
			case b == style.BorderGroove:
				os[i], is[i], ow[i], iw[i] = style.BorderInset, style.BorderOutset, w-w/2, w/2
			case b == style.BorderRidge:
				os[i], is[i], ow[i], iw[i] = style.BorderOutset, style.BorderInset, w-w/2, w/2
			case b == style.BorderDouble && w >= 3:
				os[i], is[i], ow[i], iw[i] = style.BorderSolid, style.BorderSolid, (w+1)/3, (w+1)/3
			default:
				os[i], ow[i] = b, w
			}
			off[i] = w - iw[i]
		}
		e.borders(&os, color, x0, y0, x1, y1, ow, r)
		ir := insetRadii(r, off)
		// Only the outer stripe reaches the bleed layer's edge; the inner
		// one is rounded, or clipped to the border's middle.
		bleeding := e.bleeding
		e.bleeding = false
		e.borders(&is, color, x0+off[3], y0+off[0], x1-off[1], y1-off[2], iw, &ir)
		e.bleeding = bleeding
		return
	}
	if *r != ([4][2]float32{}) {
		e.ring(bs, color, x0, y0, x1, y1, bw, r)
		return
	}
	side := func(i int) uint32 { return sideColor(bs[i], i, color[i]) }
	lo := e.list.Cmds.Len()
	if vis, ok := translucentSides(bs, color, bw); ok && vis != [4]bool{true, true, true, true} {
		defer e.addAlphaSides(lo, vis, x0, y0, x1, y1, bw)
	}
	if bw[0] > 0 {
		e.side(bs[0], true, x0, y0, x1-x0, min(bw[0], y1-y0), x0, x1, side(0))
	}
	if bw[2] > 0 {
		h := min(bw[2], y1-y0)
		e.side(bs[2], true, x0, y1-h, x1-x0, h, x0, x1, side(2))
	}
	if lo, hi := y0+bw[0], y1-bw[2]; hi > lo {
		if bw[3] > 0 {
			e.side(bs[3], false, x0, y0, min(bw[3], x1-x0), y1-y0, lo, hi, side(3))
		}
		if bw[1] > 0 {
			w := min(bw[1], x1-x0)
			e.side(bs[1], false, x1-w, y0, w, y1-y0, lo, hi, side(1))
		}
	}
}

// insetRadii is the radii of a box's corners after insetting it by in.
func insetRadii(r *[4][2]float32, in [4]int32) [4][2]float32 {
	var o [4][2]float32
	// Each corner's horizontal inset is its left or right side's, the
	// vertical its top or bottom one's.
	h := [4]int32{in[3], in[1], in[1], in[3]}
	v := [4]int32{in[0], in[0], in[2], in[2]}
	for i, c := range r {
		o[i] = [2]float32{max(c[0]-float32(h[i]), 0), max(c[1]-float32(v[i]), 0)}
		if o[i][0] == 0 || o[i][1] == 0 {
			o[i] = [2]float32{}
		}
	}
	return o
}

// insetRadiiF is insetRadii for fractional insets.
func insetRadiiF(r *[4][2]float32, in [4]float32) [4][2]float32 {
	var o [4][2]float32
	h := [4]float32{in[3], in[1], in[1], in[3]}
	v := [4]float32{in[0], in[0], in[2], in[2]}
	for i, c := range r {
		o[i] = [2]float32{max(c[0]-h[i], 0), max(c[1]-v[i], 0)}
		if o[i][0] == 0 || o[i][1] == 0 {
			o[i] = [2]float32{}
		}
	}
	return o
}

// bleedInset is how far Blink insets the rounded rectangle a background
// of s clipped to the border box is painted in, so that it does not show
// through the antialiased edge of a border that hides its edge: half each
// border's width, a sixth if one is double, when every side hides it (see
// hidesBgEdge). It is zero otherwise.
func (e *engine) bleedInset(s *style.Style) [4]float32 {
	if s.Flags&style.Collapse != 0 || s.X(e.mem).BgFlags&(style.BgClipPadding|style.BgClipContent) != 0 || !hidesBgEdge(s) {
		return [4]float32{}
	}
	bw := borderWidths(s)
	k := float32(0.5)
	for i, st := range s.SideStyle {
		if effStyle(st, bw[i]) == style.BorderDouble {
			k = 1.0 / 6
		}
	}
	var in [4]float32
	for i := range in {
		in[i] = mul(float32(bw[i]), k)
	}
	return in
}

// hidesBgEdge reports whether each side of s's border hides the edge of
// the background, as Blink's BorderObscuresBackgroundEdge has it: its
// color is opaque and it is neither hidden, dotted nor dashed, even a side
// with no border.
func hidesBgEdge(s *style.Style) bool {
	bw, col := borderWidths(s), s.BorderRGBA()
	for i, st := range s.SideStyle {
		st = effStyle(st, bw[i])
		if col[i]>>24 != 255 || st == style.BorderHidden || st == style.BorderDotted || st == style.BorderDashed {
			return false
		}
	}
	return true
}

// bgUnderImage reports whether something is painted under the top image
// of s's background, its color or another layer, that the image does not
// hide, as Blink's FillLayer::ImageOccludesNextLayers has it: tiled both
// ways and known to be opaque.
func (e *engine) bgUnderImage(s *style.Style) bool {
	l := s.X(e.mem).Bg(s.BgImage)
	n := 0
	for ref := l.Image; ref != 0; n++ {
		img, _ := style.GetImage(e.mem, ref)
		ref = img.Next
	}
	if n == 0 || n == 1 && s.Background>>24 == 0 {
		return false
	}
	if l.Layer(e.mem, 2, 0).Flags&(style.BgNoRepeatX|style.BgNoRepeatY|style.BgSpaceX|style.BgSpaceY) != 0 {
		return true
	}
	img, stops := style.GetImage(e.mem, l.Image)
	switch img.Kind {
	case style.ImageURL:
		_, im, _ := e.bgLoaded(l.Image)
		return im == nil || !e.opaqueImage(im)
	case style.ImageLinear, style.ImageRadial, style.ImageConic:
		for _, st := range stops {
			if st.Kind&style.StopHint == 0 && st.Color>>24 != 0xff {
				return true
			}
		}
		return false
	}
	return true
}

// opaqueImage reports whether every pixel of im is opaque, as a JPEG's
// are.
func (e *engine) opaqueImage(im *Image) bool {
	if im.JPEG != 0 {
		return true
	}
	if im.Pix == 0 {
		return false
	}
	stride := 4 * (im.W + 1)
	pix := e.mem.Slice(im.Pix, stride*im.H)
	for y := range im.H {
		row := pix[y*stride : y*stride+4*im.W]
		for k := 3; k < len(row); k += 4 {
			if row[k] != 0xff {
				return false
			}
		}
	}
	return true
}

// bleedLayer opens the layer Blink paints the background and borders of a
// rounded box in when its borders do not hide the background's edge
// (kBackgroundBleedClipLayer): what is drawn in it is not clipped, and it
// ends drawn through the border box x0, y0, x1, y1 with radii r as an
// antialiased clip. It returns its LayerMask.
func (e *engine) bleedLayer(x0, y0, x1, y1 int32, r *[4][2]float32) pagemem.Ref {
	ref := e.frame.Alloc(uint32(unsafe.Sizeof(LayerMask{})), 4)
	lm := (*LayerMask)(e.mem.Ptr(ref))
	box := [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}
	tiles, tw, th := e.clipTiles(box, r)
	*lm = LayerMask{Box: box, R: *r, Tiles: tiles, TW: tw, TH: th, tiled: e.tileOrigin(x0, y0)}
	e.list.add(CmdLayer, x0, y0, x1-x0, y1-y0, 255<<24|LayerBleed, ref)
	return ref
}

// side draws one straight border side in the rectangle (x, y), w×h: along
// x if horizontal, else along y, kept to [lo, hi) on that axis. Dashes and
// dots are spaced to start and end at the rectangle's ends.
func (e *engine) side(bs style.BorderStyle, horizontal bool, x, y, w, h, lo, hi int32, c uint32) {
	if c>>24 == 0 {
		return
	}
	if bs != style.BorderDashed && bs != style.BorderDotted {
		if horizontal {
			e.brect(x, y, w, h, c)
		} else if hi > lo {
			e.brect(x, lo, w, hi-lo, c)
		}
		return
	}
	length, t, at := h, w, y
	if horizontal {
		length, t, at = w, h, x
	}
	seg := func(a, b int32) {
		a, b = max(at+a, lo), min(at+b, hi)
		if b <= a {
			return
		}
		if horizontal {
			e.brect(a, y, b-a, h, c)
		} else {
			e.brect(x, a, w, b-a, c)
		}
	}
	var rec dashSide
	ds := e.dashSide(&rec, horizontal, x, y, w, h)
	rect := float32(0)
	// segF draws [a, b) as Chrome draws a dash, its ends covering their
	// pixels in part: Skia's analytic edges put the ends of a dash along y
	// on quarter pixels, though not those of a hairline's.
	segF := func(a, b float32) {
		a, b = max(a, float32(lo)), min(b, float32(hi))
		if b > a && ds != nil {
			e.dashPts.Push(a)
			e.dashPts.Push(b)
			e.dashPts.Push(rect)
		}
		if !horizontal && t > 1 {
			a, b = quarterY(a), quarterY(b)
		}
		if b > a {
			e.dashFill(horizontal, a, b, x, y, w, h, c)
		}
	}
	switch {
	case bs == style.BorderDashed || t <= 3:
		// Blink fills a dot at an end as a rectangle, not antialiased.
		dotF := func(a, b float32) {
			rect = 1
			segF(a, b)
			rect = 0
		}
		strokeDashes(bs == style.BorderDotted, at, length, t, segF, dotF)
		e.endDashSide(ds)
	case bs == style.BorderDotted:
		// Blink strokes a thick dotted side as dashes of no length with
		// round caps along its middle, from half a dot in from each end,
		// the gap fitted to the length less a hundredth of a pixel. Each
		// side runs the box's whole length, so the corners' dots are
		// drawn twice.
		// Skia's dash path effect puts the k-th dot k intervals along,
		// summed in double, then at that fraction of the line's length
		// along it, in float.
		tf := float32(t)
		step := 2 * tf
		if length >= 2*t {
			step = bestDashGap(float32(length), tf, tf) + tf - float32(0.01)
		}
		a, b := float32(at)+tf/2, float32(at+length)-tf/2
		n := float32(math.Sqrt(float64(mul(b-a, b-a))))
		if ds != nil {
			ds.dots = true
		}
		p := &e.rast().path
		p.Reset()
		// A long side's dots go in batches whose masks stay small.
		batch := max(1, min(256, maxLowered/4/((int64(step)+1)*int64(t+1))))
		for i := int64(0); float64(i)*float64(step) < float64(n); i++ {
			if i > 0 && i%batch == 0 {
				e.dots(p, c)
				p.Reset()
			}
			q := a + mul(b-a, float32(float64(i)*float64(step))/n)
			if ds != nil {
				e.dashPts.Push(q)
				e.dashPts.Push(q)
				e.dashPts.Push(2)
			}
			if horizontal {
				circlePath(p, q, float32(y)+tf/2, tf/2)
			} else {
				circlePath(p, float32(x)+tf/2, q, tf/2)
			}
		}
		e.dots(p, c)
		e.endDashSide(ds)
	default:
		seg(0, length)
	}
}

// dashFill fills the dash [a, b) along a side in the rectangle (x, y), w×h,
// along x if horizontal, else along y, as Chrome fills a dash: a
// rectangle through Skia's analytic filler, its ends cut to 256ths of a
// pixel, those along y then to quarters, and blended as blitV does.
func (e *engine) dashFill(horizontal bool, a, b float32, x, y, w, h int32, c uint32) {
	blit := func(x, y, w, h, alpha int32) {
		if alpha >= 255 {
			e.brect(x, y, w, h, c)
			return
		}
		if alpha <= 0 || e.dry {
			return
		}
		ref := e.frame.Alloc(uint32(w*h), 16)
		m := e.mem.Slice(ref, uint32(w*h))
		for i := range m {
			m[i] = byte(alpha)
		}
		e.bmask(x, y, w, h, c, ref)
	}
	if horizontal && h == 1 || !horizontal && w == 1 {
		hairDash(a, b, func(p, n, alpha int32) {
			if horizontal {
				blit(p, y, n, 1, alpha)
			} else {
				blit(x, p, 1, n, alpha)
			}
		})
		return
	}
	if !horizontal {
		antiFillDot8(x<<8, dot8(a), (x+w)<<8, dot8(b), blit)
		return
	}
	// Along x the analytic filler covers an end's pixel by its 256ths k,
	// through a clip as 255·k/256.
	part := func(k int32) int32 { return k }
	if e.bclip.w != 0 {
		part = func(k int32) int32 { return 255 * k >> 8 }
	}
	L, R := dot8(a), dot8(b)
	l, r := L>>8, R>>8
	if l == r {
		blit(l, y, 1, h, part(R-L))
		return
	}
	if L&0xff != 0 {
		blit(l, y, 1, h, part(256-L&0xff))
		l++
	}
	if r > l {
		blit(l, y, r-l, h, 255)
	}
	if R&0xff != 0 {
		blit(r, y, 1, h, part(R&0xff))
	}
}

// hairDash is the blits along its length of a dash [a, b) one pixel thick,
// which Chrome strokes as a hairline, as f(p, n, alpha): its ends cut to
// 64ths of a pixel, as SkScan_Antihair's caps cover them.
func hairDash(a, b float32, f func(p, n, alpha int32)) {
	x0, x1 := int32(a*64), int32(b*64)
	if x1 <= x0 {
		return
	}
	start, stop := x0>>6, (x1+63)>>6
	if stop-start == 1 {
		f(start, 1, 255*(x1-x0)>>6)
		return
	}
	f(start, 1, 255*(64-x0&63)>>6)
	end := stop
	if x1&63 != 0 {
		end--
		f(end, 1, 255*(x1&63)>>6)
	}
	if end > start+1 {
		f(start+1, end-start-1, 255)
	}
}

// dot8 is v in 256ths of a pixel, as SkScalarToFDot8 cuts it.
func dot8(v float32) int32 { return int32(v * 256) }

// antiFillDot8 matches Skia's antifilldot8: the blits that fill [L, R)×[T, B),
// in 256ths of a pixel, as f(x, y, w, h, alpha), alpha 255 or more
// covering whole pixels.
func antiFillDot8(L, T, R, B int32, f func(x, y, w, h, alpha int32)) {
	if L >= R || T >= B {
		return
	}
	row := func(L, top, R, alpha int32) {
		if L>>8 == (R-1)>>8 {
			f(L>>8, top, 1, 1, alpha*(R-L)>>8)
			return
		}
		left := L >> 8
		if L&0xff != 0 {
			f(left, top, 1, 1, alpha*(256-L&0xff)>>8)
			left++
		}
		if rite := R >> 8; rite > left {
			f(left, top, rite-left, 1, alpha)
		}
		if R&0xff != 0 {
			f(R>>8, top, 1, 1, alpha*(R&0xff)>>8)
		}
	}
	top := T >> 8
	if top == (B-1)>>8 {
		row(L, top, R, B-T-1)
		return
	}
	if T&0xff != 0 {
		row(L, top, R, 256-T&0xff)
		top++
	}
	if bot := B >> 8; bot > top {
		height := bot - top
		left := L >> 8
		if left == (R-1)>>8 {
			f(left, top, 1, height, R-L-1)
		} else {
			if L&0xff != 0 {
				f(left, top, 1, height, 256-L&0xff)
				left++
			}
			if rite := R >> 8; rite > left {
				f(left, top, rite-left, height, 256)
			}
			if R&0xff != 0 {
				f(R>>8, top, 1, height, R&0xff)
			}
		}
	}
	if B&0xff != 0 {
		row(L, B>>8, R, B&0xff)
	}
}

// strokeDashes lays the dashes Blink strokes a dashed side, or a dotted
// one at most 3px thick, length long and t thick with, from its start:
// dashes 3t long and 2t apart, or 2t and t from 3px, the gap stretched to
// fit; dots t long and t apart, the dots at the ends drawn whole and the
// gaps next to them a pixel apart from t as the length needs.
func strokeDashes(dotted bool, at, length, t int32, f, dot func(a, b float32)) {
	L, w, o := float32(length), float32(t), float32(at)
	dash, gap := w, w
	if !dotted {
		dash, gap = 3*w, 2*w
		if t >= 3 {
			dash, gap = 2*w, w
		}
	}
	p1, p2 := float32(0), L
	if dotted {
		m4, m6 := length%4, length%6
		var startDot, endDot bool
		var grow, off, endGrow int32
		if (t == 1 && length%2 == 0) || (t == 3 && m6 == 0) {
			startDot, grow, off = true, 1, 1
		}
		if (t == 2 && (m4 == 0 || m4 == 1)) || (t == 3 && (m6 == 1 || m6 == 2)) {
			startDot, off = true, -1
		}
		if (t == 2 && m4 == 0) || (t == 3 && m6 == 1) {
			endDot = true
		}
		if (t == 2 && m4 == 3) || (t == 3 && (m6 == 4 || m6 == 5)) {
			startDot, off = true, 1
		}
		if t == 3 && m6 == 5 {
			endDot = true
		} else if t == 3 && m6 == 0 {
			endDot, endGrow = true, 1
		}
		if startDot {
			dot(o, o+float32(t+grow))
			p1 = float32(2*t + off)
		}
		if endDot {
			dot(o+L-float32(t+endGrow), o+L)
			p2 = L - float32(t+endGrow+1)
		}
	}
	if p2 < p1 {
		p1, p2 = p2, p1
	}
	switch {
	case L <= 2*dash:
		f(o+p1, o+p2)
		return
	case L <= 2*dash+gap:
		m := L / (2*dash + gap)
		dash, gap = dash*m, gap*m
	case !dotted:
		gap = bestDashGap(L, dash, gap)
	}
	// Skia steps along the dashes in float64 and puts each end at its
	// distance along the line's tangent, n times 1/n, which is not always
	// 1, though not a hairline's.
	n, tan := p2-p1, float32(1)
	if t > 1 && !dotted {
		tan = n * (1 / n)
	}
	pos := func(d float64) float32 { return o + p1 + float32(tan*float32(d)) }
	for d := float64(0); d < float64(n); d += float64(dash) + float64(gap) {
		f(pos(d), pos(min(d+float64(dash), float64(n))))
	}
}

// quarterY is v where Skia's analytic edges put a horizontal edge at v:
// cut to 256ths of a pixel, then rounded to a quarter (SkAnalyticEdge's
// SnapY).
func quarterY(v float32) float32 {
	f := math.Floor(float64(v) * 256)
	return float32(math.Floor((f+32)/64)) / 4
}

// bestDashGap is the gap, nearest gap, that fits a whole number of dashes
// in length with one at each end, as Blink's SelectBestDashGap.
func bestDashGap(length, dash, gap float32) float32 {
	n := float32(math.Floor(float64((length + gap) / (dash + gap))))
	minGap := (length - mul(n, dash)) / (n - 1)
	maxGap := (length - mul(n+1, dash)) / n
	if maxGap <= 0 || math.Abs(float64(minGap-gap)) < math.Abs(float64(maxGap-gap)) {
		return minGap
	}
	return maxGap
}

// pattern lays segments of length seg along [0, length), the first at 0 and
// the last ending at length, with gaps as near gap as fit. Too short for
// two, it is one segment over the whole length.
func pattern(length, seg, gap int32, f func(a, b int32)) {
	n := int32(math.Round(float64(length+gap) / float64(seg+gap)))
	if n < 2 || length <= seg {
		f(0, length)
		return
	}
	step := float64(length-seg) / float64(n-1)
	for i := range n {
		a := int32(math.Round(float64(i) * step))
		f(a, a+seg)
	}
}

// ring draws a rounded border as one shape per color, each keeping the
// sides drawn in that color.
func (e *engine) ring(bs *[4]style.BorderStyle, color [4]uint32, x0, y0, x1, y1 int32, bw [4]int32, r *[4][2]float32) {
	var set, done uint32
	for i, w := range bw {
		if w > 0 {
			set |= 1 << i
		}
	}
	for i := range 4 {
		if set&(1<<i) == 0 || done&(1<<i) != 0 {
			continue
		}
		c := sideColor(bs[i], i, color[i])
		var sides uint32
		for j := i; j < 4; j++ {
			if set&(1<<j) != 0 && sideColor(bs[j], j, color[j]) == c {
				sides |= 1 << j
			}
		}
		done |= sides
		uniform := sides == set && bw == [4]int32{bw[0], bw[0], bw[0], bw[0]} &&
			bs[0] == bs[1] && bs[0] == bs[2] && bs[0] == bs[3]
		if uniform && (bs[0] == style.BorderDashed || bs[0] == style.BorderDotted) {
			// Blink strokes the pattern along the rounded path only for the
			// sides that meet a rounded inner corner; the others are
			// straight sides with patterns of their own.
			ir := insetRadii(r, bw)
			for j := range 4 {
				if ir[j] == ([2]float32{}) && ir[(j+1)%4] == ([2]float32{}) {
					sides &^= 1 << j
					e.straightSide(bs[0], j, x0, y0, x1, y1, bw[0], c)
				}
			}
			if sides == 0 || e.ringPattern(bs[0], x0, y0, x1, y1, bw[0], r, sides, c) {
				continue
			}
		}
		if sides == set {
			sides = 0
			if simpleRing(r, bw) && !e.bleeding {
				e.shapeStroke = bw[0]
			}
		}
		e.shape(x0, y0, x1, y1, r, c, &bw, sides)
		e.shapeStroke = 0
	}
}

// simpleRing reports whether a ring of widths bw inside corners r is one
// Blink's GraphicsContext::FillDRRect strokes along its middle: of one
// width all round, each corner square or a circle whose inner corner is a
// circle as much smaller as the ring is wide.
func simpleRing(r *[4][2]float32, bw [4]int32) bool {
	if bw[0] <= 0 || bw != [4]int32{bw[0], bw[0], bw[0], bw[0]} {
		return false
	}
	ir := insetRadii(r, bw)
	w := float32(bw[0])
	for i, c := range r {
		if c == ([2]float32{}) && ir[i] == ([2]float32{}) {
			continue
		}
		if c[0] != c[1] || ir[i][0] != ir[i][1] || c[0] != ir[i][0]+w {
			return false
		}
	}
	return true
}

// straightSide draws side i (top, right, bottom, left) of the box
// [x0, x1)×[y0, y1), t thick, in style bs over the box's whole length.
func (e *engine) straightSide(bs style.BorderStyle, i int, x0, y0, x1, y1, t int32, c uint32) {
	switch i {
	case 0:
		e.side(bs, true, x0, y0, x1-x0, min(t, y1-y0), x0, x1, c)
	case 1:
		w := min(t, x1-x0)
		e.side(bs, false, x1-w, y0, w, y1-y0, y0, y1, c)
	case 2:
		h := min(t, y1-y0)
		e.side(bs, true, x0, y1-h, x1-x0, h, x0, x1, c)
	default:
		e.side(bs, false, x0, y0, min(t, x1-x0), y1-y0, y0, y1, c)
	}
}

// closedDashGap is bestDashGap for a closed path, which has no ends.
func closedDashGap(length, dash, gap float32) float32 {
	n := max(float32(math.Floor(float64(length/(dash+gap)))), 1)
	minGap := (length - mul(n, dash)) / n
	maxGap := (length - mul(n+1, dash)) / (n + 1)
	if maxGap <= 0 || math.Abs(float64(minGap-gap)) < math.Abs(float64(maxGap-gap)) {
		return minGap
	}
	return maxGap
}

// sideColor shades inset and outset borders the way Blink's
// CalculateInsetOutsetColor does: the dark sides (top and left of inset)
// darken, and the light ones keep the color, unless it is too dark to
// stand out enough from its darkened shade, a contrast ratio under 1.75,
// when they lighten it.
func sideColor(bs style.BorderStyle, side int, c uint32) uint32 {
	if bs != style.BorderInset && bs != style.BorderOutset {
		return c
	}
	d := dark(c)
	if (side == 0 || side == 3) == (bs == style.BorderInset) {
		return d
	}
	// Blink skips the ratio for colors it is known to be enough for.
	if c&0xff >= 150 || c>>8&0xff >= 92 {
		return c
	}
	a, b := luminance(c)+0.05, luminance(d)+0.05
	if max(a, b)/min(a, b) < 1.75 {
		return light(c)
	}
	return c
}

// luminance is c's relative luminance, as color_utils computes it.
func luminance(c uint32) float32 {
	lin := func(v uint32) float32 {
		x := float32(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return float32(math.Pow(float64((x+0.055)/1.055), 2.4))
	}
	return float32(0.2126*lin(c&0xff)) + float32(0.7152*lin(c>>8&0xff)) + float32(0.0722*lin(c>>16&0xff))
}

func channels(c uint32) (r, g, b float32) {
	return float32(c&0xff) / 255, float32(c>>8&0xff) / 255, float32(c>>16&0xff) / 255
}

func pack(r, g, b float32, mul float32, a uint32) uint32 {
	const scale = 255.99998 // the largest float32 below 256
	ch := func(v float32) uint32 { return uint32(min(float32(float32(mul*v)*scale), 255)) }
	return a&0xff000000 | ch(b)<<16 | ch(g)<<8 | ch(r)
}

func light(c uint32) uint32 {
	r, g, b := channels(c)
	v := max(r, g, b)
	if v == 0 {
		return c&0xff000000 | 0x545454
	}
	return pack(r, g, b, min(1, v+0.33)/v, c)
}

func dark(c uint32) uint32 {
	if c&0xffffff == 0xffffff {
		return c&0xff000000 | 0xababab
	}
	r, g, b := channels(c)
	v := max(r, g, b)
	mul := float32(0)
	if v > 0 {
		mul = max(0, float32(v-0.33)/v)
	}
	return pack(r, g, b, mul, c)
}

// restyled is a copy in the frame of box style s, to lay the box out with,
// which the box's transform, clip and backdrop layers then belong to.
func (e *engine) restyled(s *style.Style) *style.Style {
	t := e.style(e.frame.Alloc(uint32(unsafe.Sizeof(style.Style{})), uint32(unsafe.Alignof(style.Style{}))))
	*t = *s
	if e.xformS == s {
		e.xformS = t
	}
	if e.clipS == s {
		e.clipS = t
	}
	if e.backdropS == s {
		e.backdropS = t
	}
	return t
}

// xformBox records the border box of the transformed or filtered box being
// laid out, the matrix its transforms map it with and its filters, in its
// cmdXform.
func (e *engine) xformBox(ex *style.Ext, x0, y0, x1, y1 int32, w, h float32, r *[4][2]float32, hidden bool) {
	c := e.list.Cmds.At(int(e.xformRec - 1))
	if c.Mask != 0 {
		return
	}
	c.X, c.Y, c.W, c.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
	c.Mask = e.frame.Alloc(uint32(unsafe.Sizeof(Xform{})), 4)
	xf := (*Xform)(e.mem.Ptr(c.Mask))
	xf.M, xf.Filter = [6]float32{1, 0, 0, 1, 0, 0}, e.filterList(ex.Filter, w, h)
	if ex.Transform != 0 && (!wholeMove(e.mem, ex, w, h) || e.xformP) {
		xf.Parts = ex.AffineParts(e.mem, w, h)
		xf.M = xf.Parts.M
		if ex.Is3D() || e.xformP {
			e.xform3D(ex, xf, e.xformRec-1, w, h)
		}
		if !hidden && !e.xformP {
			xf.Backdrop, xf.R = e.backdropList(ex.Backdrop, w, h), *r
		}
	}
	if e.moves.Cap() > 0 {
		ok := ex.Transform != 0 && !wholeMove(e.mem, ex, w, h) && !ex.Is3D() && !e.xformP
		e.moves.Push(moved{n: e.xformN, xf: c.Mask, w: w, h: h, m: xf.M, ok: ok})
	}
}

// wholeMove reports whether the transforms of a box w×h only move it, by
// whole pixels, as an offset does; a fraction of a pixel moves its
// painted edges with it, which Chrome antialiases.
func wholeMove(m *pagemem.Memory, ex *style.Ext, w, h float32) bool {
	if ex.Transform == 0 || !ex.Moves() {
		return false
	}
	dx, dy := ex.Offset(m, w, h)
	return dx == float32(math.Floor(float64(dx))) && dy == float32(math.Floor(float64(dy)))
}

// mayMoveByFraction reports whether transforms that only move a box may
// move it by a fraction of a pixel, which its size decides when they
// move it by a percentage of it.
func mayMoveByFraction(m *pagemem.Memory, ex *style.Ext) bool {
	if ex.Transform&style.TransformFn != 0 && (ex.TE[1] != 0 || ex.TE[2] != 0 || ex.TF[1] != 0 || ex.TF[2] != 0 || ex.ListProg[0].Prog != 0) ||
		ex.Transform&style.TransformMove != 0 && (ex.MovePct[0] != 0 || ex.MovePct[1] != 0 || ex.MoveProg != [2]pagemem.Ref{}) {
		return true
	}
	return !wholeMove(m, ex, 0, 0)
}

// boxPen is a box's own rectangles, its background and the commands
// [lo, end) drawn for it, whose edges Chrome snaps where the box lands:
// placing it at a fraction of a pixel moves each edge to the pixel its box
// edge rounds to there. box is its border box, in the coordinates it was
// laid out in; each command's cls says which box edge each of its own
// left, right, top and bottom edges follows: bit 0, 1, 2 and 3 set for the
// right or bottom one.
type boxPen struct {
	end, lo uint32
	box     [4]float32
	n       uint8
	cmd     [maxBoxPen]uint32
	cls     [maxBoxPen]uint8
}

const maxBoxPen = 24

// boxPen records the rectangles decorate drew for the box at border box
// box, snapped to snapped, background bg and commands from n0, if they are
// all plain rectangles.
func (e *engine) boxPen(bg, n0 int, box [4]float32, snapped [4]int32) {
	n1 := e.list.Cmds.Len()
	if e.dry || n1-n0+1 > maxBoxPen || (bg < 0 && n1 == n0) {
		return
	}
	p := boxPen{end: uint32(n1), lo: uint32(n0), box: box}
	mx, my := snapped[0]+snapped[2], snapped[1]+snapped[3]
	add := func(i int) bool {
		c := e.list.Cmds.At(i)
		if c.Kind != CmdRect && c.Kind != CmdImage && c.Kind != CmdMask && c.Kind != CmdMaskTwo && c.Kind != CmdMaskPipe {
			return false
		}
		var k uint8
		if 2*c.X >= mx {
			k |= 1
		}
		if 2*(c.X+c.W) > mx {
			k |= 2
		}
		if 2*c.Y >= my {
			k |= 4
		}
		if 2*(c.Y+c.H) > my {
			k |= 8
		}
		// A mask moves with one corner, as it cannot stretch.
		if (c.Kind == CmdMask || c.Kind == CmdMaskTwo || c.Kind == CmdMaskPipe) && ((k&1 != 0) != (k&2 != 0) || (k&4 != 0) != (k&8 != 0)) {
			return false
		}
		p.cmd[p.n], p.cls[p.n] = uint32(i), k
		p.n++
		return true
	}
	if bg >= 0 {
		p.lo = uint32(min(bg, n0))
		if !add(bg) {
			return
		}
	}
	for i := n0; i < n1; i++ {
		if !add(i) {
			return
		}
	}
	if e.boxPens.Cap() == 0 {
		e.boxPens = pagemem.NewVec[boxPen](e.scratch, 64)
	}
	e.boxPens.Push(p)
}

// repenBoxes moves the edges of the boxes drawn in commands [c0, c1) to
// where they snap once moved dx right and dy down, under a pixel each.
func (e *engine) repenBoxes(c0, c1 int, dx, dy float32) {
	ps := e.boxPens.Slice()
	// Boxes are recorded as they end, so in the order of end.
	i, _ := slices.BinarySearchFunc(ps, uint32(c0), func(p boxPen, c uint32) int { return cmp.Compare(p.end, c+1) })
	for ; i < len(ps) && ps[i].end <= uint32(c1); i++ {
		p := &ps[i]
		if p.lo < uint32(c0) {
			continue
		}
		var d [4]int32
		for k, v := range p.box {
			off := dx
			if k&1 != 0 {
				off = dy
			}
			d[k] = snap(v+off) - snap(v)
			p.box[k] = v + off
		}
		for j := range p.n {
			c := e.list.Cmds.At(int(p.cmd[j]))
			k := p.cls[j]
			l, r, t, b := d[0], d[0], d[1], d[1]
			if k&1 != 0 {
				l = d[2]
			}
			if k&2 != 0 {
				r = d[2]
			}
			if k&4 != 0 {
				t = d[3]
			}
			if k&8 != 0 {
				b = d[3]
			}
			c.X, c.W = c.X+l, max(c.W+r-l, 0)
			c.Y, c.H = c.Y+t, max(c.H+b-t, 0)
		}
	}
}

// dots draws p, a side's dots, circles as Skia's stroker rounds the caps
// of a dash of no length, in one fill, as Chrome strokes them in one path.
func (e *engine) dots(p *scan.Path, c uint32) {
	if c>>24 == 0 || e.dry || len(p.Points) == 0 {
		return
	}
	b := [4]float32{p.Points[0].X, p.Points[0].Y, p.Points[0].X, p.Points[0].Y}
	for _, q := range p.Points {
		b = [4]float32{min(b[0], q.X), min(b[1], q.Y), max(b[2], q.X), max(b[3], q.Y)}
	}
	if !(b[0] > -farAway && b[1] > -farAway && b[2] < farAway && b[3] < farAway) {
		return
	}
	x0, y0 := int32(math.Floor(float64(b[0]))), int32(math.Floor(float64(b[1])))
	w, h := int32(math.Ceil(float64(b[2])))-x0, int32(math.Ceil(float64(b[3])))-y0
	if w <= 0 || h <= 0 || int64(w)*int64(h) > maxLowered {
		return
	}
	n := uint32(w * h)
	if e.bclip.w == 0 {
		// Skia blends the pixels its filler blits with blitAntiH2 its own
		// way, unless a clip's blitter takes the blits.
		ref := e.lowerMask(w, h, true, e.frame)
		e.fillWholeTwo(p, scan.NonZero, e.mem.Slice(ref, n), e.mem.Slice(ref+pagemem.Ref(n), n), w, h, x0, y0)
		e.list.add(CmdMaskTwo, x0, y0, w, h, c, ref)
		return
	}
	ref := e.frame.Alloc(n, 16)
	dst := e.mem.Slice(ref, n)
	if e.svgPatterns > 0 || e.svgFilters > 0 || e.xformRec != 0 {
		e.fillWhole(p, scan.NonZero, dst, w, h, x0, y0)
		e.bmask(x0, y0, w, h, c, ref)
		return
	}
	// Skia fills the dots through the clip, cutting their edges at its
	// bounds, and in runs if it is antialiased.
	k := e.bclip
	mark := e.scratch.Mark()
	reg := e.scratch.Memory().Slice(e.scratch.Alloc(n, 16), n)
	src := e.mem.Slice(k.ref, uint32(k.w*k.h))
	for row := range h {
		for col := range w {
			if px, py := x0+col, y0+row; px >= k.x && py >= k.y && px < k.x+k.w && py < k.y+k.h {
				reg[row*w+col] = src[(py-k.y)*k.w+px-k.x]
			}
		}
	}
	rs := e.rast()
	rs.fill.RLE = k.n == 0 || k.aa[0] || k.n > 1 && k.aa[1]
	rs.fill.FillMasked(p, scan.NonZero, dst, int(w), int(h), int(w), int(x0), int(y0), reg, int(w))
	rs.fill.RLE = false
	e.scratch.Release(mark)
	e.bmask(x0, y0, w, h, c, ref)
}

// ringMeasure matches Skia's measure of a rounded rectangle's outline, added
// as Skia adds one: from the top side's start, clockwise, each side then
// the corner after it, a conic. Each corner is measured as chords of its
// conic, cut in two while the curve strays more than half a pixel.
type ringMeasure struct {
	segs   [8][3][2]float32
	chords [8 * 64]ringChord
	n      int
	length float32
}

// ringChord is the distance along the outline at a chord's end, its
// segment and the conic's parameter there.
type ringChord struct {
	d   float32
	seg int32
	t   float32
}

const conicWeight = math.Sqrt2 / 2

func (m *ringMeasure) build(x0, y0, x1, y1 float32, r *[4][2]float32) {
	m.segs = [8][3][2]float32{
		{{x0 + r[0][0], y0}, {}, {x1 - r[1][0], y0}},
		{{x1 - r[1][0], y0}, {x1, y0}, {x1, y0 + r[1][1]}},
		{{x1, y0 + r[1][1]}, {}, {x1, y1 - r[2][1]}},
		{{x1, y1 - r[2][1]}, {x1, y1}, {x1 - r[2][0], y1}},
		{{x1 - r[2][0], y1}, {}, {x0 + r[3][0], y1}},
		{{x0 + r[3][0], y1}, {x0, y1}, {x0, y1 - r[3][1]}},
		{{x0, y1 - r[3][1]}, {}, {x0, y0 + r[0][1]}},
		{{x0, y0 + r[0][1]}, {x0, y0}, {x0 + r[0][0], y0}},
	}
	m.n, m.length = 0, 0
	for i, s := range m.segs {
		if i%2 == 0 {
			m.chord(i, 1, s[0], s[2])
		} else if s[0] != s[2] {
			m.conic(i, 0, maxT, s[0], s[2])
		}
	}
}

func (m *ringMeasure) chord(seg int, t float32, p0, p1 [2]float32) {
	dx, dy := p1[0]-p0[0], p1[1]-p0[1]
	d := float32(math.Sqrt(float64(mul(dx, dx) + mul(dy, dy))))
	if l := m.length + d; l > m.length && m.n < len(m.chords) {
		m.length = l
		m.chords[m.n] = ringChord{m.length, int32(seg), t}
		m.n++
	}
}

// maxT matches SkContourMeasure's kMaxTValue, t = 1 in the steps of 2⁻³⁰ it
// holds t in.
const maxT = 0x3FFFFFFF

// conic measures segment seg's conic between parameters mint and maxt,
// in steps of maxT, at points p0 and p1, as compute_conic_segs.
func (m *ringMeasure) conic(seg int, mint, maxt int32, p0, p1 [2]float32) {
	half := int32((int64(mint) + int64(maxt)) >> 1)
	hp := conicAt(&m.segs[seg], float32(half)/(1<<30))
	dx, dy := hp[0]-mul(p0[0]+p1[0], 0.5), hp[1]-mul(p0[1]+p1[1], 0.5)
	if (maxt-mint)>>10 != 0 && max(abs32(dx), abs32(dy)) > 0.5 && m.n < len(m.chords)-1 {
		m.conic(seg, mint, half, p0, hp)
		m.conic(seg, half, maxt, hp, p1)
		return
	}
	m.chord(seg, float32(maxt)/(1<<30), p0, p1)
}

// at is the point d along the outline and the direction there, k the
// chord to look from, moved to d's.
func (m *ringMeasure) at(d float32, k *int) (p, dir [2]float32) {
	for *k < m.n-1 && m.chords[*k].d < d {
		*k++
	}
	for *k > 0 && m.chords[*k-1].d >= d {
		*k--
	}
	c := m.chords[*k]
	var d0, t0 float32
	if *k > 0 {
		d0 = m.chords[*k-1].d
		if m.chords[*k-1].seg == c.seg {
			t0 = m.chords[*k-1].t
		}
	}
	t := t0
	if c.d > d0 {
		t = t0 + mul(c.t-t0, d-d0)/(c.d-d0)
	}
	s := &m.segs[c.seg]
	if c.seg%2 == 0 {
		return [2]float32{s[0][0] + mul(s[2][0]-s[0][0], t), s[0][1] + mul(s[2][1]-s[0][1], t)},
			[2]float32{s[2][0] - s[0][0], s[2][1] - s[0][1]}
	}
	return conicAt(s, t), conicTangent(s, t)
}

// conicAt matches SkConic::evalAt: the point at parameter t of the conic from
// s[0] through control s[1] to s[2].
func conicAt(s *[3][2]float32, t float32) [2]float32 {
	u := 1 - t
	a, b, c := mul(u, u), mul(mul(2*u, t), conicWeight), mul(t, t)
	den := a + b + c
	var p [2]float32
	for i := range 2 {
		p[i] = (mul(a, s[0][i]) + mul(b, s[1][i]) + mul(c, s[2][i])) / den
	}
	return p
}

// conicTangent matches SkConic::evalTangentAt: the conic's direction at t.
func conicTangent(s *[3][2]float32, t float32) [2]float32 {
	if t == 0 && s[0] == s[1] || t == 1 && s[1] == s[2] {
		return [2]float32{s[2][0] - s[0][0], s[2][1] - s[0][1]}
	}
	var v [2]float32
	for i := range 2 {
		p20, p10 := s[2][i]-s[0][i], s[1][i]-s[0][i]
		c := mul(conicWeight, p10)
		a := mul(conicWeight, p20) - p20
		b := p20 - c - c
		v[i] = mul(mul(a, t)+b, t) + c
	}
	return v
}

// ringPattern draws a dashed or dotted rounded border t thick around the
// box [x0, x1)×[y0, y1) with corner radii r, on the sides set in sides,
// as Blink strokes it: along the box's outline inset by half the width cut
// to a whole pixel (so a 1px border's line is its outer edge), dashes with
// butt caps, dots no wider than 3px among them, or round caps on dashes of
// no length, spaced by the whole pixels of Skia's measure of that path,
// and clipped to the border. It reports false, drawing nothing, when Blink
// draws the border solid, too short for two dashes.
func (e *engine) ringPattern(bs style.BorderStyle, x0, y0, x1, y1, t int32, r *[4][2]float32, sides, c uint32) bool {
	in := float32(t / 2)
	var cr [4][2]float32
	for i, v := range r {
		cr[i] = [2]float32{max(v[0]-in, 0), max(v[1]-in, 0)}
		if cr[i][0] == 0 || cr[i][1] == 0 {
			cr[i] = [2]float32{}
		}
	}
	m := &e.ringPath
	m.build(float32(x0)+in, float32(y0)+in, float32(x1)-in, float32(y1)-in, &cr)
	if m.n == 0 {
		return true
	}
	tf := float32(t)
	L := float32(math.Floor(float64(m.length)))
	dots := bs == style.BorderDotted && t > 3
	var dash, gap float32
	switch {
	case dots:
		dash, gap = 0, 2*tf
		if L >= 2*tf {
			gap = closedDashGap(L, tf, tf) + tf - 0.01
		}
	case bs == style.BorderDotted:
		dash, gap = tf, tf
	case t >= 3:
		dash, gap = 2*tf, tf
	default:
		dash, gap = 3*tf, 2*tf
	}
	if !dots {
		switch {
		case L <= 2*dash:
			return false
		case L <= 2*dash+2*gap:
			k := L / (2*dash + 2*gap)
			dash, gap = mul(dash, k), mul(gap, k)
		case bs == style.BorderDashed:
			gap = closedDashGap(L, dash, gap)
		}
	}
	k := 0
	for d := float64(0); d < float64(m.length); d += float64(dash) + float64(gap) {
		p := &e.rast().path
		p.Reset()
		if dots {
			pt, _ := m.at(float32(d), &k)
			circlePath(p, pt[0], pt[1], tf/2)
		} else {
			e.dashPath(p, float32(d), min(float32(d)+dash, m.length), 1.1*tf, &k)
		}
		e.clippedRing(x0, y0, x1, y1, t, r, sides, c)
	}
	return true
}

// dashPath adds to p the stroke, half wide either side with butt caps, of
// the outline in e.ringPath from d0 to d1.
func (e *engine) dashPath(p *scan.Path, d0, d1, half float32, k *int) {
	m := &e.ringPath
	const most = 128
	n := min(max(int(math.Ceil(float64(d1-d0)*2)), 1), most)
	var pts [most + 1][2][2]float32
	for i := 0; i <= n; i++ {
		pt, dir := m.at(d0+(d1-d0)*float32(i)/float32(n), k)
		l := float32(math.Hypot(float64(dir[0]), float64(dir[1])))
		if l > 0 {
			dir = [2]float32{dir[0] / l * half, dir[1] / l * half}
		}
		pts[i] = [2][2]float32{{pt[0] - dir[1], pt[1] + dir[0]}, {pt[0] + dir[1], pt[1] - dir[0]}}
	}
	p.MoveTo(pts[0][0][0], pts[0][0][1])
	for i := 1; i <= n; i++ {
		p.LineTo(pts[i][0][0], pts[i][0][1])
	}
	for i := n; i >= 0; i-- {
		p.LineTo(pts[i][1][0], pts[i][1][1])
	}
	p.Close()
}

// circlePath adds to p the circle of radius r centered at (cx, cy) as
// Skia strokes a round cap: four conics, each cut into the quadratics
// within a quarter pixel of it.
func circlePath(p *scan.Path, cx, cy, r float32) {
	p.MoveTo(cx+r, cy)
	for _, q := range [4][4]float32{{r, r, 0, r}, {-r, r, -r, 0}, {-r, -r, 0, -r}, {r, -r, r, 0}} {
		p.ConicTo(cx+q[0], cy+q[1], cx+q[2], cy+q[3], conicWeight)
	}
	p.Close()
}

// maxBackdropMask bounds the pixels of a backdrop's mask in the canvas.
const maxBackdropMask = 1 << 22

// backdropMask fills in xf.BdMask for a box with a backdrop filter whose
// matrix m, which maps border box b into the canvas, does more than scale
// evenly and move, and that has no filter of its own: Chrome filters such
// a backdrop in the canvas's pixels and cuts it to the box's rounded
// rectangle under the matrix, as its path covers them. A backdrop with an
// SVG filter is done so only if m keeps lengths, as the filter's region
// would otherwise need scaling into the surface.
func (e *engine) backdropMask(xf *Xform, m [6]float32, b [4]float32) {
	xf.BdMask = 0
	if e.dry || xf.Filter != 0 || m[1] == 0 && m[2] == 0 && m[0] == m[3] && m[0] > 0 {
		return
	}
	sx, sy := math.Hypot(float64(m[0]), float64(m[1])), math.Hypot(float64(m[2]), float64(m[3]))
	ops := style.Filters(e.mem, xf.Backdrop)
	for i := range ops {
		if (ops[i].Kind == style.FilterURL || ops[i].Kind == style.FilterSVG) && (math.Abs(sx-1) > 1e-4 || math.Abs(sy-1) > 1e-4) {
			return
		}
	}
	inv, ok := invert6(m)
	if !ok {
		return
	}
	p := &e.rast().path
	p.Reset()
	rrectPath(p, b[0], b[1], b[2], b[3], &xf.R)
	p.Transform(m)
	if m[1] == 0 && m[2] == 0 {
		// Chrome puts the surface of a box that is only scaled and moved
		// on whole pixels, the backdrop's edges with it.
		x, y := xmap(&m, b[0], b[1])
		p.ScaleTranslate(1, 1, float32(math.Floor(float64(x)))-x, float32(math.Floor(float64(y)))-y)
	}
	fx0, fy0, fx1, fy1 := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		fx0, fy0, fx1, fy1 = min(fx0, q.X), min(fy0, q.Y), max(fx1, q.X), max(fy1, q.Y)
	}
	x0, y0 := int32(math.Floor(float64(max(fx0, 0)))), int32(math.Floor(float64(max(fy0, 0))))
	x1, y1 := int32(math.Ceil(float64(min(fx1, 1<<20)))), int32(math.Ceil(float64(min(fy1, 1<<20))))
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 || int64(w)*int64(h) > maxBackdropMask {
		return
	}
	ref := e.frame.Alloc(uint32(w*h), 16)
	e.fillDevice(p, scan.NonZero, e.mem.Slice(ref, uint32(w*h)), w, h, x0, y0)
	xf.BdMask, xf.BdRect = ref, [4]int32{x0, y0, x1, y1}
	cx0, cy0, cx1, cy1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, q := range [4][2]int32{{x0, y0}, {x1, y0}, {x0, y1}, {x1, y1}} {
		dx, dy := float64(q[0]), float64(q[1])
		u := (mul64(float64(inv[0]), dx) + mul64(float64(inv[2]), dy) + float64(inv[4]) - float64(b[0])) * sx
		v := (mul64(float64(inv[1]), dx) + mul64(float64(inv[3]), dy) + float64(inv[5]) - float64(b[1])) * sy
		cx0, cy0, cx1, cy1 = min(cx0, u), min(cy0, v), max(cx1, u), max(cy1, v)
	}
	xf.BdSurf = [4]int32{int32(math.Floor(cx0)), int32(math.Floor(cy0)), int32(math.Ceil(cx1)), int32(math.Ceil(cy1))}
}

// rectPath adds the rectangle x0, y0, x1, y1 to p, clockwise.
func rectPath(p *scan.Path, x0, y0, x1, y1 float32) {
	p.MoveTo(x0, y0)
	p.LineTo(x1, y0)
	p.LineTo(x1, y1)
	p.LineTo(x0, y1)
	p.Close()
}

// rrectPath adds to p the rounded rectangle [x0, x1)×[y0, y1) with corner
// radii r as SkPath::RRect makes it.
func rrectPath(p *scan.Path, x0, y0, x1, y1 float32, r *[4][2]float32) {
	skRRectPath(p, x0, y0, x1, y1, r)
}

// clippedRing draws the shape in e.rast().path in color c, clipped as Blink
// clips a rounded border's sides: inside the box [x0, x1)×[y0, y1) with
// corner radii r, outside the box inset by t, and, unless sides is all
// four, nearer one of sides than the others.
func (e *engine) clippedRing(x0, y0, x1, y1, t int32, r *[4][2]float32, sides, c uint32) {
	p := &e.rast().path
	if len(p.Points) == 0 || c>>24 == 0 || e.dry {
		return
	}
	fx0, fy0 := float32(math.Inf(1)), float32(math.Inf(1))
	fx1, fy1 := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range p.Points {
		fx0, fy0, fx1, fy1 = min(fx0, q.X), min(fy0, q.Y), max(fx1, q.X), max(fy1, q.Y)
	}
	bx0 := max(int32(math.Floor(float64(fx0))), x0)
	by0 := max(int32(math.Floor(float64(fy0))), y0)
	bx1 := min(int32(math.Ceil(float64(fx1))), x1)
	by1 := min(int32(math.Ceil(float64(fy1))), y1)
	w, h := bx1-bx0, by1-by0
	if w <= 0 || h <= 0 || int64(w)*int64(h) > maxLowered {
		return
	}
	n := int(w * h)
	ref := e.frame.Alloc(uint32(n), 16)
	mask := e.mem.Slice(ref, uint32(n))
	e.fillDevice(p, scan.NonZero, mask, w, h, bx0, by0)
	if e.ringClip.Len() < 2*n {
		e.ringClip = pagemem.MakeVec[byte](e.scratch, max(2*n, 2*e.ringClip.Len()))
	}
	clip := e.ringClip.Slice()[:2*n]
	clear(clip)
	outer, inner := clip[:n], clip[n:]
	if e.bleeding {
		for i := range outer {
			outer[i] = 255
		}
	} else {
		p.Reset()
		rrectPath(p, float32(x0), float32(y0), float32(x1), float32(y1), r)
		e.fillDevice(p, scan.NonZero, outer, w, h, bx0, by0)
	}
	ir := insetRadii(r, [4]int32{t, t, t, t})
	if x1-x0 > 2*t && y1-y0 > 2*t {
		p.Reset()
		rrectPath(p, float32(x0+t), float32(y0+t), float32(x1-t), float32(y1-t), &ir)
		e.fillDevice(p, scan.NonZero, inner, w, h, bx0, by0)
	}
	any := false
	for i := range mask {
		v := mulDiv255(uint32(mask[i]), mulDiv255(uint32(outer[i]), 255-uint32(inner[i])))
		if v != 0 && sides != 0xf {
			x, y := bx0+int32(i)%w, by0+int32(i)/w
			d := [4]int32{y - y0, x1 - 1 - x, y1 - 1 - y, x - x0}
			best := 0
			for j, dv := range d {
				if dv < d[best] {
					best = j
				}
			}
			if sides&(1<<best) == 0 {
				v = 0
			}
		}
		mask[i] = byte(v)
		any = any || v != 0
	}
	if any {
		e.list.add(CmdMask, bx0, by0, w, h, c, ref)
	}
}

// mulDiv255 matches SkMulDiv255Round: round(a*b/255) for bytes.
func mulDiv255(a, b uint32) uint32 {
	p := a*b + 128
	return (p + p>>8) >> 8
}

func floor32(v float32) int32 { return int32(math.Floor(float64(v))) }

func ceil32(v float32) int32 { return int32(math.Ceil(float64(v))) }

// pixels is the box of the pixels b touches.
func pixels(b [4]float32) [4]int32 {
	return [4]int32{floor32(b[0]), floor32(b[1]), ceil32(b[2]), ceil32(b[3])}
}
