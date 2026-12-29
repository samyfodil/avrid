package layout

import (
	"cmp"
	"math"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// How a box takes part in its parent's layout.
const (
	kindFlow   = iota // a block-level box in normal flow
	kindAtomic        // an atomic inline
	kindFloat
	kindAbs // absolutely or fixed positioned
)

// boxState is what a box changes while its content is laid out, restored
// when it ends.
type boxState struct {
	node                dom.Ref
	group, sc, own, key uint32
	clip                uint32
	clipAt              int32   // stream index of the box's cmdClip, or -1
	maskAt              int32   // stream index of its cmdMask, or -1
	localAt             int32   // stream index of the slot its local background layers paint after, or -1
	maskOwn             uint32  // the box's own key, outside its mask
	rclips              int32   // the rounded clips open around it
	bw, bh              float32 // its border box size, once its content is done
	pend                int32   // the first pending absolute box it contains, if positioned; else -1
	icb                 int32   // the first inline containing block recorded inside it, if positioned
	c0                  int32   // the box's first command
	cbw, cbh            float32
	bfc                 bfc
	newBFC              bool
	cbRTL               bool    // its containing block has direction: rtl
	extent              float32 // the height of its content, for its scroll bars
	// left, right, top and bottom are the content's edges around it, if
	// it clips, and itemsTop the top of its items' margin boxes, if it is
	// a flex container.
	left, right, top, bottom float32
	itemsTop                 float32
	// outer, if moves, is the left, right, top and bottom edges around a
	// box that its relative offset or transforms move, its own taken apart
	// to be moved.
	outer [4]float32
	moves bool
	// fl and flOwner are the first-line style pending around it; flows
	// reports whether the box is an in-flow block, whose lines are its
	// parent's.
	fl, flOwner pagemem.Ref
	flows       bool
	xrec        int32 // the transformed box around it
	xformed     bool
	xs          *style.Style
	xn          dom.Ref
	xp          bool
	proj        bool  // the box is seen in perspective
	crec        int32 // the box with a clip-path shape around it
	cs          *style.Style
	brec        int32 // the box with a backdrop-filter around it
	bs          *style.Style
	made        uint32 // the paint group it starts, if not 0
	comp        uint32 // 1 + the group it starts if Chrome composites it or fades it, if not 0
	backdrops   int32  // the backdrops laid out before its descendants
	fixedCB     bool   // it is the containing block of fixed boxes too
	port        int32  // the scroll container around it: an index in ports, or -1 for the viewport
	sticky      int32  // its index in stickies if it is sticky, else -1
}

// pending is an absolutely positioned box waiting for its containing block
// to be laid out.
type pending struct {
	n     dom.Ref
	mark  uint32 // stream index of its static position
	sc    uint32 // the stacking context it paints in
	fixed bool
	done  bool
	rtl   bool // the static position is its right edge
	// center says the static position is its center, as center
	// alignment in a flex container puts it (CSS Align 3 section 5.4).
	center bool
	top    bool   // in the top layer, its containing block the viewport's
	in     uint32 // 1 + the deferral its mark is in, 0 if none
}

// deferral is the layout of an absolute box, done after what follows it
// in tree order: the mark of its static position, and 1 + the deferral
// that mark is in, 0 if none. The groups made in it paint in tree order
// where the mark is.
type deferral struct{ mark, in uint32 }

// made is what laying out a box added: the groups, deferrals and
// pending absolute boxes in [g0, g1), [d0, d1) and [p0, p1).
type made struct{ g0, g1, d0, d1, p0, p1 uint32 }

// deferAfter keeps after atomic inline g in tree order, once line
// placement has moved its place to the end of the stream, what its
// layout made in the stacking context around it: groups and the static
// positions of absolute boxes, put in a deferral at its new place.
func (e *engine) deferAfter(g uint32, m made) {
	gr := e.groups.At(int(g))
	in := uint32(0)
	into := func() uint32 {
		if in == 0 {
			e.defers.Push(deferral{gr.seq, gr.in})
			in = uint32(e.defers.Len())
		}
		return in
	}
	for k := m.g0; k < m.g1; k++ {
		if d := e.groups.At(int(k)); k != g && d.in == gr.in {
			d.in = into()
		}
	}
	for k := m.d0; k < m.d1; k++ {
		if d := e.defers.At(int(k)); d.in == gr.in {
			d.in = into()
		}
	}
	for k := m.p0; k < min(m.p1, uint32(e.pend.Len())); k++ {
		if p := e.pend.At(int(k)); !p.done && p.in == gr.in {
			p.in = into()
		}
	}
	if in != 0 {
		// A record that draws nothing, so that the next atomic on the
		// line, and what it defers, have a place after this one's.
		e.list.add(cmdMark, 0, 0, 0, 0, 0, 0)
	}
}

// enter starts box n: its paint group (a stacking context, or a float,
// atomic inline or positioned box painted as one), its block formatting
// context, and if positioned, the absolute boxes it contains. cbw is its
// containing block's width.
func (e *engine) enter(n dom.Ref, s *style.Style, kind uint8, cbw float32) boxState {
	bs := boxState{node: n, group: e.group, sc: e.sc, own: e.own, key: e.list.key, clip: e.list.clip,
		clipAt: -1, maskAt: -1, localAt: -1, pend: -1, c0: int32(e.list.Cmds.Len()), cbw: cbw, cbh: e.cbh, bfc: e.bfc,
		port: e.port, sticky: -1, itemsTop: posInf}
	// Blink scrolls no outer <svg>, which hides its overflow.
	if ox, oy := s.OverflowX(), s.OverflowY(); !e.dry && (ox != style.OverflowVisible && ox != style.OverflowClip ||
		oy != style.OverflowVisible && oy != style.OverflowClip) && !e.isSVGRoot(n) {
		e.port = int32(e.ports.Len())
		e.ports.Push(scrollPort{mark: noMark})
	}
	if s.Position == style.PosRelative {
		bs.cbRTL = e.parentRTL(n)
	}
	e.enterFirstLine(&bs, n, s, kind)
	pos := s.Position != style.PosStatic
	// z-index applies to flex items even when they are not positioned.
	zItem := !pos && s.Flags&(style.FlexItem|style.ZAuto) == style.FlexItem
	transformed := s.Ext != 0 && s.X(e.mem).Transform != 0
	filtered := s.Ext != 0 && (s.X(e.mem).Filter != 0 || s.X(e.mem).Backdrop != 0)
	clipped := s.Ext != 0 && s.X(e.mem).Paint.ClipShape != 0
	masked := e.masked(s)
	comp := s.Ext != 0 && s.X(e.mem).Will&style.WillComposite != 0
	isolated := s.Ext != 0 && s.X(e.mem).Isolate || e.containsBox(s)
	blend := uint8(0)
	if s.Ext != 0 {
		blend = s.X(e.mem).Blend
	}
	made := true
	clipG := uint32(0)
	switch {
	case pos || zItem || s.Opacity < 1 || transformed || filtered || clipped || masked || comp || isolated || blend != 0:
		z := int32(0)
		real := s.Opacity < 1 || s.Position == style.PosFixed || s.Position == style.PosSticky || transformed || filtered || clipped || masked || comp || isolated || blend != 0
		if (pos || zItem) && s.Flags&style.ZAuto == 0 {
			z, real = s.ZIndex, true
		}
		phase := uint8(phasePos)
		top := e.topLayer(n)
		if top != 0 {
			z, real = 0, true
		}
		if z < 0 {
			phase = phaseNeg
		}
		alpha := opacityByte(s.Opacity)
		e.group = e.newGroup(e.roundClipped(e.sc, phase, z, pos), phase, z, alpha, pos)
		e.groups.At(int(e.group)).top = top
		clipG = e.group
		e.groups.At(int(e.group)).opacity = s.Opacity
		if blend != 0 {
			e.groups.At(int(e.group)).blend = blend
			e.groups.At(int(e.sc)).isolate = true
		}
		if comp || alpha != 255 {
			g := e.groups.At(int(e.group))
			g.comp, g.direct, g.calpha, g.from = comp, comp, compositedAlpha(s.Opacity), uint32(bs.c0)
			g.moving = s.Ext != 0 && s.X(e.mem).Will&style.WillTransform != 0
			bs.comp = e.group + 1
		}
		if (alpha != 255 || comp) && e.fades.Cap() > 0 {
			e.fades.Push(faded{n, e.group})
		}
		if clipped && (!transformed || s.X(e.mem).Moves()) && s.X(e.mem).Backdrop == 0 &&
			len(style.Filters(e.mem, s.X(e.mem).Filter)) > 0 {
			// The clip-path cuts what the filters draw: it clips a group
			// around the filtered one, which takes the opacity too.
			e.group = e.newGroup(clipG, phasePos, 0, 255, false)
		}
		if real {
			e.sc = e.group
		}
	case kind == kindFloat:
		e.group = e.newGroup(e.group, phaseFloat, 0, 255, false)
	case kind == kindAtomic:
		e.group = e.newGroup(e.group, phaseInline, 0, 255, false)
	default:
		made = false
	}
	if made {
		e.own = e.group*nPhases + phaseBg
		bs.made = e.group
	} else {
		e.own = e.group*nPhases + phaseBlock
	}
	e.list.setKey(e.group*nPhases + phaseInline)
	bs.xrec, bs.xs, bs.brec, bs.bs = e.xformRec, e.xformS, e.backdropRec, e.backdropS
	bs.xn, bs.xp, bs.xformed = e.xformN, e.xformP, e.xformed
	e.xformed = e.xformed || transformed
	bs.crec, bs.cs = e.clipRec, e.clipS
	if clipped {
		i := e.list.add(cmdMask, 0, 0, 0, 0, 0, e.frame.Alloc(uint32(unsafe.Sizeof(LayerMask{})), 4))
		e.groups.At(int(clipG)).mask = uint32(i + 1)
		e.clipRec, e.clipS = int32(i+1), s
	}
	bs.proj = transformed && e.composited(n, s.X(e.mem))
	rotated := transformed && (!s.X(e.mem).Moves() || mayMoveByFraction(e.mem, s.X(e.mem)) || bs.proj)
	if filtered && !rotated && len(style.Filters(e.mem, s.X(e.mem).Backdrop)) > 0 {
		key := e.list.key
		e.list.setKey(e.own)
		i := e.list.add(cmdBackdrop, 0, 0, 0, 0, 0, 0)
		e.list.setKey(key)
		e.groups.At(int(e.group)).backdrop = uint32(i + 1)
		e.backdropRec, e.backdropS = int32(i+1), s
		e.backdrops++
	}
	bs.backdrops = e.backdrops
	if rotated || filtered && len(style.Filters(e.mem, s.X(e.mem).Filter)) > 0 || masked {
		i := e.list.add(cmdXform, 0, 0, 0, 0, 0, 0)
		g := e.groups.At(int(e.group))
		g.xform, g.scaled = uint32(i+1), transformed && e.scaleEffect(n, s.X(e.mem))
		e.xformRec, e.xformS, e.xformN, e.xformP = int32(i+1), s, n, bs.proj
	}
	if !e.dry && (s.Position == style.PosRelative || transformed) {
		bs.moves, bs.outer = true, [4]float32{e.left, e.right, e.top, e.bottom}
		e.left, e.right, e.top, e.bottom = posInf, negInf, posInf, negInf
	}
	// A transformed or filtered box is the containing block of its
	// absolute and fixed descendants, so that they move with it, and so is
	// one with layout or paint containment.
	if pos || transformed || filtered || e.containsBox(s) {
		bs.pend, bs.icb = int32(e.pend.Len()), int32(e.icbs.Len())
		bs.fixedCB = transformed || filtered || e.containsBox(s)
	}
	if kind != kindFlow || e.bfcRoot(n, s) {
		bs.newBFC = true
		e.bfc = bfc{base: int32(e.floats.Len()), wait: int32(e.waiting.Len()), top: negInf}
	}
	return bs
}

// clipStart opens n's overflow clip, after its background is reserved.
func (e *engine) clipStart(bs *boxState, n dom.Ref, s *style.Style) {
	if s.Overflow == 0 && !e.clipsPaint(s) || n == e.viewportScroller || n == e.viewportBody {
		return
	}
	bs.clipAt = int32(e.list.openClip(uint32(e.xformRec)))
	if x, y := s.OverflowX(), s.OverflowY(); e.focus != 0 && !e.dry && (x >= style.OverflowScroll || y >= style.OverflowScroll) {
		e.scrollers.Push(uint32(bs.clipAt))
	}
	bs.left, bs.right, bs.top, bs.bottom = e.left, e.right, e.top, e.bottom
	e.left, e.right, e.top, e.bottom = posInf, negInf, posInf, negInf
	// Content clipped to rounded corners paints into a layer of its own,
	// composited through them; the box's background, borders and shadows
	// stay outside it.
	if s.Ext != 0 && s.X(e.mem).Rounded() {
		e.group = e.newGroup(e.group, phaseBlock, 0, 255, false)
		bs.rclips = int32(e.rclips.Len())
		e.rclips.Push(roundClip{group: e.group, wraps: int32(e.rwraps.Len())})
		bs.maskAt = int32(e.list.Cmds.Len())
		e.groups.At(int(e.group)).mask = uint32(bs.maskAt) + 1
		e.list.add(cmdMask, 0, 0, 0, 0, 0, e.frame.Alloc(uint32(unsafe.Sizeof(LayerMask{})), 4))
		e.list.setKey(e.group*nPhases + phaseInline)
		bs.maskOwn, e.own = e.own, e.group*nPhases+phaseBlock
	}
	if e.port != bs.port && e.localBg(s) {
		key := e.list.key
		e.list.setKey(e.own)
		bs.localAt = int32(e.list.background(0))
		e.list.setKey(key)
	}
}

// roundClip is a rounded overflow clip open while laying out: the group
// its box's content paints in, through its mask, and the first of the
// masks in rwraps that clip boxes painting outside that group alike. last
// is the latest group made for such boxes, in group in at phase and z.
type roundClip struct {
	group uint32
	wraps int32
	last  uint32
	in    uint32
	z     int32
	phase uint8
}

// roundClipped is the group to start a positioned box's group in, whose
// stacking context's group is sc: sc, or if the box paints outside the
// group of a rounded clip open around it, a group in sc, at the box's
// phase and z, clipped as that group is. Boxes that paint one after
// another there share the group, so that, as in Chrome, the clip's edges
// are antialiased once over all of them.
func (e *engine) roundClipped(sc uint32, phase uint8, z int32, pos bool) uint32 {
	for i := range e.rclips.Len() {
		rc := e.rclips.At(i)
		if e.inGroup(sc, rc.group) {
			continue
		}
		if rc.last != 0 && rc.in == sc && rc.phase == phase && rc.z == z {
			sc, phase, z = rc.last, phasePos, 0
			continue
		}
		g := e.newGroup(sc, phase, z, 255, pos)
		c := e.list.add(cmdMask, 0, 0, 0, 0, 0, e.frame.Alloc(uint32(unsafe.Sizeof(LayerMask{})), 4))
		e.groups.At(int(g)).mask, e.groups.At(int(g)).wrap = uint32(c+1), true
		e.rwraps.Push(int32(c))
		rc.last, rc.in, rc.phase, rc.z = g, sc, phase, z
		sc, phase, z = g, phasePos, 0
	}
	return sc
}

// inGroup reports whether group g is group a or inside it.
func (e *engine) inGroup(g, a uint32) bool {
	for g != a {
		if g == 0 {
			return false
		}
		g = e.groups.At(int(g)).parent
	}
	return true
}

// contentEnd ends a box's content, given its padding box: the absolute
// boxes it is the containing block of are laid out, and its clip closes.
func (e *engine) contentEnd(bs *boxState, s *style.Style, px, py, pw, ph float32) {
	scrolls := bs.clipAt >= 0 && e.port != bs.port
	if e.itemsOf == bs.node {
		if scrolls {
			// A flex container scrolls its items' margin boxes, its
			// padding after them.
			bs.extent = max(bs.extent, e.itemsEnd-py-s.Pad[style.Top])
			bs.itemsTop = e.itemsTop
		}
		e.itemsOf = 0
	}
	if scrolls {
		e.overflowExtent(bs, s, py)
	}
	skips := false
	if !e.dry && s.Ext != 0 {
		x := s.X(e.mem)
		cw, ch := max(pw-s.Pad[style.Left]-s.Pad[style.Right], 0), max(ph-s.Pad[style.Top]-s.Pad[style.Bottom], 0)
		if x.Container != 0 {
			e.list.Containers.Push(ContainerBox{Node: bs.node, W: cw, H: ch})
		}
		skips = e.skips(bs.node, x)
		if x.ContentVis == style.CVAuto || x.IntrinsicAuto != 0 {
			e.list.Autos.Push(AutoBox{Node: bs.node, W: cw, H: ch, Auto: x.ContentVis == style.CVAuto, Skipped: skips})
		}
	}
	bs.bw = pw + s.Border[style.Left] + s.Border[style.Right]
	bs.bh = ph + s.Border[style.Top] + s.Border[style.Bottom]
	if !e.dry {
		e.stickyEnd(bs, s, px, py, pw, ph)
	}
	if bs.pend >= 0 && !e.placePending(int(bs.pend), bs.fixedCB, px, py, pw, ph) {
		e.icbs.Truncate(int(bs.icb))
	}
	if bs.clipAt >= 0 {
		k := -1
		var left, top int32
		if scrolls {
			e.overflowExtent(bs, s, py)
			k = e.scrollContent(bs, s, px, py, pw, ph)
			left, top = e.list.Scrollers.At(k).Left, e.list.Scrollers.At(k).Top
		}
		x0, y0, x1, y1 := snap(px), snap(py), snap(px+pw), snap(py+ph)
		ox, oy := s.OverflowX(), s.OverflowY()
		if ox == style.OverflowVisible && oy == style.OverflowClip {
			x0, x1 = -1<<29, 1<<29
		}
		if oy == style.OverflowVisible && ox == style.OverflowClip {
			y0, y1 = -1<<29, 1<<29
		}
		c := e.list.Cmds.At(int(bs.clipAt))
		c.X, c.Y, c.W, c.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
		if skips {
			c.W, c.H = 0, 0
		}
		if bs.maskAt < 0 && !skips && left == 0 && top == 0 && x1-x0 < 1<<28 && y1-y0 < 1<<28 {
			// Under a transform Blink clips to the padding box
			// antialiased, even where it cuts nothing untransformed.
			e.addClipRun(int(bs.clipAt)+1, e.list.Cmds.Len(), clipRun{aa: [4]float32{px, py, px + pw, py + ph}, hasAA: true, clip: uint32(bs.clipAt) + 1})
		}
		if bs.maskAt >= 0 {
			// The padding box, its radii those of the border box less
			// the borders.
			bw := borderWidths(s)
			bx0, by0 := snap(px)-bw[3], snap(py)-bw[0]
			bx1, by1 := snap(px+pw)+bw[1], snap(py+ph)+bw[2]
			r, _ := radii(s.X(e.mem), bx1-bx0, by1-by0)
			m := e.list.Cmds.At(int(bs.maskAt))
			m.X, m.Y, m.W, m.H = snap(px), snap(py), max(snap(px+pw)-snap(px), 0), max(snap(py+ph)-snap(py), 0)
			ir := insetRadii(&r, bw)
			tiles, tw, th := e.clipTiles([4]float32{float32(m.X), float32(m.Y), float32(m.X + m.W), float32(m.Y + m.H)}, &ir)
			lm := (*LayerMask)(e.mem.Ptr(m.Mask))
			lm.R, lm.Tiles, lm.TW, lm.TH, lm.tiled = ir, tiles, tw, th, e.tileOrigin(m.X, m.Y)
			e.own = bs.maskOwn
			rc := e.rclips.At(int(bs.rclips))
			e.clippedRound(bs.node, bs.maskAt, bw, e.rwraps.Slice()[rc.wraps:])
			for _, i := range e.rwraps.Slice()[rc.wraps:] {
				w := e.list.Cmds.At(int(i))
				w.X, w.Y, w.W, w.H = m.X, m.Y, m.W, m.H
				*(*LayerMask)(e.mem.Ptr(w.Mask)) = *lm
				e.wraps.Push([2]int32{i, bs.maskAt})
			}
			e.rwraps.Truncate(int(rc.wraps))
			e.rclips.Truncate(int(bs.rclips))
		}
		var looks [2][2]BarPart
		if e.res != nil && k >= 0 && e.res.Look.Box == bs.node {
			i := 1
			if e.res.Look.Vertical {
				i = 0
			}
			looks[i] = [2]BarPart{e.res.Look.Hover, e.res.Look.Press}
		}
		var sk *Scroller
		if k >= 0 {
			sk = e.list.Scrollers.At(k)
		}
		g := e.group
		e.group = e.barGroup(bs)
		thumbs := e.scrollBars(s, px, py, pw, ph, bs.extent, sk, looks, false)
		e.group = g
		if sk != nil {
			sk.thumbs = thumbs
		}
		e.left, e.right, e.top, e.bottom = bs.left, bs.right, bs.top, bs.bottom
	}
	if scrolls && bs.sticky >= 0 {
		// A sticky box that scrolls sticks where its border box is, not
		// where its scrolled content took its mark.
		e.stickies.At(int(bs.sticky)).mark = e.mark(px-s.Border[style.Left], py-s.Border[style.Top])
	}
	e.list.clip = bs.clip
}

// barGroup is the paint group scroller bs draws its bars in: the one it
// is in, or, if positioned boxes or stacking contexts in it paint after
// that, one painted over them, as Blink paints its overflow controls after
// them (PaintLayerStackingNode's reordered overlay overflow controls).
func (e *engine) barGroup(bs *boxState) uint32 {
	gs := e.groups.Slice()
	i, _ := slices.BinarySearchFunc(gs, uint32(bs.c0), func(g group, c uint32) int { return cmp.Compare(g.seq, c) })
	z, over := int32(0), false
	for _, g := range gs[i:] {
		in := g.parent == e.sc || gs[g.parent].wrap && gs[g.parent].parent == e.sc
		if in && g.phase == phasePos && !g.wrap {
			z, over = max(z, g.z), true
		}
	}
	if !over {
		return e.group
	}
	return e.newGroup(e.sc, phasePos, z, 255, false)
}

// enterFirstLine updates the ::first-line style pending for the next line
// placed as box n starts. A block's first line is in its first in-flow
// block child if that comes before any line, so the child takes over what
// is pending and, done, ends it; a box that lays out lines of its own (an
// inline-block, float, table, flex item) sets it aside until it is done.
// A box with a ::first-line of its own makes that pending.
func (e *engine) enterFirstLine(bs *boxState, n dom.Ref, s *style.Style, kind uint8) {
	bs.fl, bs.flOwner = e.fl, e.flOwner
	bs.flows = kind == kindFlow && (s.Display == style.DisplayBlock || s.Display == style.DisplayListItem) &&
		s.Flags&style.FlexBox == 0
	if !bs.flows {
		e.fl = 0
	}
	if s.Ext != 0 {
		if fl := s.X(e.mem).FirstLine; fl != 0 {
			e.fl, e.flOwner = fl, e.aux(n)
		}
	}
}

// leave ends a box: a relatively positioned box moves with its content, and
// the paint group and formatting context end.
func (e *engine) leave(bs *boxState, s *style.Style) {
	e.port = bs.port
	if bs.comp != 0 {
		e.groups.At(int(bs.comp - 1)).end = uint32(e.list.Cmds.Len())
	}
	if bs.sticky >= 0 {
		e.stickies.At(int(bs.sticky)).c1 = uint32(e.list.Cmds.Len())
	}
	if bs.flows {
		e.fl = 0 // its parent's first line was in it, if anywhere
	} else {
		e.fl, e.flOwner = bs.fl, bs.flOwner
	}
	if bs.newBFC {
		e.flushWaiting(e.bfc.top)
		e.floats.Truncate(int(e.bfc.base))
		e.bfc = bs.bfc
	}
	var dx, dy float32
	if s.Position == style.PosRelative {
		dx, dy = RelOffset(s, bs.cbRTL, bs.cbw, bs.cbh)
	}
	whole := s.Ext != 0 && !bs.proj && wholeMove(e.mem, s.X(e.mem), bs.bw, bs.bh)
	rel := [2]float32{dx, dy}
	if whole {
		tx, ty := s.X(e.mem).Offset(e.mem, bs.bw, bs.bh)
		dx, dy = dx+tx, dy+ty
		if e.hits && !e.dry {
			e.list.Moved.Push(Moved{bs.node, tx, ty})
		}
	}
	if bs.moves {
		e.moveEdges(bs, dx, dy)
	}
	if e.hits && e.xformRec != bs.xrec {
		if c := e.list.Cmds.At(int(e.xformRec - 1)); c.Mask != 0 {
			xf := (*Xform)(e.mem.Ptr(c.Mask))
			xf.Rec, xf.End = uint32(e.xformRec-1), uint32(e.list.Cmds.Len())
			e.list.Spaces.Push(c.Mask)
		}
	}
	own := int32(0)
	if e.xformRec != bs.xrec {
		own = e.xformRec
	}
	e.xformRec, e.xformS, e.backdropRec, e.backdropS = bs.xrec, bs.xs, bs.brec, bs.bs
	e.xformN, e.xformP, e.xformed = bs.xn, bs.xp, bs.xformed
	e.clipRec, e.clipS = bs.crec, bs.cs
	e.backdropRoot(bs, s)
	if bs.proj {
		if e.flats.Cap() == 0 {
			e.flats = pagemem.NewVec[[2]uint32](e.scratch, 8)
		}
		e.flats.Push([2]uint32{uint32(bs.c0), uint32(e.list.Cmds.Len())})
		// By where each begins: a box ends after those in it.
		fs := e.flats.Slice()
		for k := len(fs) - 1; k > 0 && fs[k-1][0] > fs[k][0]; k-- {
			fs[k-1], fs[k] = fs[k], fs[k-1]
		}
	}
	if dx != 0 || dy != 0 {
		e.moveBy(int(bs.c0), e.list.Cmds.Len(), reach(dx), reach(dy))
	}
	if whole && e.shifts.Cap() > 0 && !e.dry {
		e.shifts.Push(shift{n: bs.node, c0: uint32(bs.c0), c1: uint32(e.list.Cmds.Len()), rel: rel, w: bs.bw, h: bs.bh,
			at: [2]int32{snap(reach(dx)), snap(reach(dy))}})
	}
	e.group, e.sc, e.own, e.list.clip = bs.group, bs.sc, bs.own, bs.clip
	e.list.setKey(bs.key)
	if own != 0 && e.xformRec == 0 && !e.dry {
		e.turnedExtent(own - 1)
	}
}

// turnedExtent has the page grow to the bottom of the border box that
// cmdXform i maps, where its matrix turns or moves it, as far down as
// Blink's layout overflow reaches: in 64ths of a pixel, then to the
// nearest pixel.
func (e *engine) turnedExtent(i int32) {
	c := *e.list.Cmds.At(int(i))
	if c.Mask == 0 {
		return
	}
	m := (*Xform)(e.mem.Ptr(c.Mask)).M
	low := float32(negInf)
	for _, x := range [2]float32{0, float32(c.W)} {
		for _, y := range [2]float32{0, float32(c.H)} {
			low = max(low, float32(m[1]*x)+float32(m[3]*y)+m[5])
		}
	}
	bottom := c.Y + int32(math.Floor(math.Ceil(float64(low)*64)/64+0.5))
	if bottom > c.Y+c.H {
		e.list.add(cmdExtent, c.X, c.Y, max(c.W, 1), bottom-c.Y, 0, 0)
	}
}

// overflowExtent has the height scroll container bs scrolls take in the
// bottom of the boxes and lines laid out in it, which overflow without its
// padding after them.
func (e *engine) overflowExtent(bs *boxState, s *style.Style, py float32) {
	if e.bottom > negInf {
		bs.extent = max(bs.extent, e.bottom-py-s.Pad[style.Top]-s.Pad[style.Bottom])
	}
}

// moveEdges adds the edges of what is laid out in the box bs ends to
// those around it, moved by (dx, dy), or where it is turned, by its
// matrix about its border box.
func (e *engine) moveEdges(bs *boxState, dx, dy float32) {
	l, r, t, b := e.left+dx, e.right+dx, e.top+dy, e.bottom+dy
	if e.xformRec != bs.xrec && l <= r {
		if c := e.list.Cmds.At(int(e.xformRec - 1)); c.Mask != 0 {
			m := (*Xform)(e.mem.Ptr(c.Mask)).M
			x0, y0 := float32(c.X), float32(c.Y)
			ys := [2]float32{min(0, e.top-y0), max(float32(c.H), e.bottom-y0)}
			l, r, t, b = posInf, negInf, posInf, negInf
			for _, x := range [2]float32{e.left - x0, e.right - x0} {
				for _, y := range ys {
					mx, my := x0+float32(m[0]*x)+float32(m[2]*y)+m[4]+dx, y0+float32(m[1]*x)+float32(m[3]*y)+m[5]+dy
					l, r, t, b = min(l, mx), max(r, mx), min(t, my), max(b, my)
				}
			}
		}
	}
	e.left, e.right, e.top, e.bottom = min(bs.outer[0], l), max(bs.outer[1], r), min(bs.outer[2], t), max(bs.outer[3], b)
}

// overflow is e.left, e.right, e.top and e.bottom: the scrollable overflow
// of what was laid out.
type overflow [4]float32

// asideEdges sets aside the edges of what was laid out so far, for a box
// laid out at the origin and moved into place after, and returns them.
func (e *engine) asideEdges() overflow {
	out := overflow{e.left, e.right, e.top, e.bottom}
	e.left, e.right, e.top, e.bottom = posInf, negInf, posInf, negInf
	return out
}

// takeEdges puts back the edges asideEdges set aside, out, and returns
// those of what was laid out since.
func (e *engine) takeEdges(out overflow) overflow {
	in := overflow{e.left, e.right, e.top, e.bottom}
	e.left, e.right, e.top, e.bottom = out[0], out[1], out[2], out[3]
	return in
}

// addEdges adds the edges takeEdges took of a box laid out at the origin,
// moved by (dx, dy) to where it is placed: its scrollable overflow goes
// with it, as Blink adds a child's ScrollableOverflowRectForPropagation at
// its offset.
func (e *engine) addEdges(in overflow, dx, dy float32) {
	if in[0] > in[1] {
		return
	}
	e.left, e.right = min(e.left, in[0]+dx), max(e.right, in[1]+dx)
	e.top, e.bottom = min(e.top, in[2]+dy), max(e.bottom, in[3]+dy)
}

// backdropRoot gives a box with opacity or a backdrop-filter that has
// backdrops inside a layer of its own, if it has none, so that they filter
// only what it paints.
func (e *engine) backdropRoot(bs *boxState, s *style.Style) {
	if bs.made == 0 || e.backdrops == bs.backdrops || e.groups.At(int(bs.made)).xform != 0 ||
		s.Opacity >= 1 && (s.Ext == 0 || s.X(e.mem).Backdrop == 0) {
		return
	}
	key := e.list.key
	e.list.setKey(bs.made*nPhases + phaseInline)
	i := e.list.add(cmdXform, 0, 0, 0, 0, 0, e.frame.Alloc(uint32(unsafe.Sizeof(Xform{})), 4))
	e.list.setKey(key)
	(*Xform)(e.mem.Ptr(e.list.Cmds.At(i).Mask)).M = [6]float32{1, 0, 0, 1, 0, 0}
	e.groups.At(int(bs.made)).xform = uint32(i + 1)
}

// RelOffset is a relatively positioned box's offset in a containing block
// of direction rtl or not. Percentages of an indefinite containing block
// height count as auto.
func RelOffset(s *style.Style, rtl bool, cbw, cbh float32) (dx, dy float32) {
	inset := func(side int, base float32, pctOK bool) (float32, bool) {
		if s.Flags&(style.AutoTop<<side) != 0 {
			return 0, false
		}
		pct := s.Flags&(style.PctTop<<side) != 0
		if pct && !pctOK {
			return 0, false
		}
		return style.Resolve(s.Inset[side], pct, base), true
	}
	// Over-constrained, the start side wins.
	l, lok := inset(style.Left, cbw, true)
	r, rok := inset(style.Right, cbw, true)
	switch {
	case rok && (!lok || rtl):
		dx = -r
	case lok:
		dx = l
	}
	if v, ok := inset(style.Top, cbh, cbh != style.Auto); ok {
		dy = v
	} else if v, ok := inset(style.Bottom, cbh, cbh != style.Auto); ok {
		dy = -v
	}
	return dx, dy
}

// staticPos records absolutely positioned n's static position, (x, y), as a
// mark in the stream that moves with the content around it.
func (e *engine) staticPos(n dom.Ref, x, y float32, rtl bool) {
	m := e.mark(x, y)
	p := pending{n: n, mark: m, sc: e.sc, fixed: e.styleOf(n).Position == style.PosFixed, rtl: rtl, in: e.dfr}
	if e.topLayer(n) != 0 {
		p.sc, p.top = 0, true
	}
	e.pend.Push(p)
}

// inlineCB is a relatively positioned inline box, the containing block of
// its absolute descendants (CSS 2.1 section 10.1): marks m0 at the top left
// padding corner of its first fragment and m1 at the bottom right one of
// its last, moving with the content around them. In right-to-left text
// the block spans from the left of the last fragment, l1, to the right of
// the first, r0.
type inlineCB struct {
	n      dom.Ref
	m0, m1 uint32
	l1, r0 uint32
}

// noMark is an inlineCB mark not yet made.
const noMark = ^uint32(0)

func (e *engine) mark(x, y float32) uint32 {
	return uint32(e.list.add(cmdMark, 0, 0, 0, 0, math.Float32bits(x), pagemem.Ref(math.Float32bits(y))))
}

// repenMarks moves the static positions marked in commands [c0, c1) by
// the fraction of a pixel the commands were moved short of.
func (e *engine) repenMarks(c0, c1 int, dx, dy float32) {
	ps := e.pend.Slice()
	i, _ := slices.BinarySearchFunc(ps, uint32(c0), func(p pending, c uint32) int { return cmp.Compare(p.mark, c) })
	for ; i < len(ps) && ps[i].mark < uint32(c1); i++ {
		c := e.list.Cmds.At(int(ps[i].mark))
		c.Color = math.Float32bits(math.Float32frombits(c.Color) + dx)
		c.Mask = pagemem.Ref(math.Float32bits(math.Float32frombits(uint32(c.Mask)) + dy))
	}
}

func (e *engine) markPos(m uint32) (x, y float32) {
	c := e.list.Cmds.At(int(m))
	return math.Float32frombits(c.Color) + float32(c.X), math.Float32frombits(uint32(c.Mask)) + float32(c.Y)
}

// inlineCB is the recorded inline box that is the containing block of
// absolutely positioned n, or nil if its containing block is a block.
func (e *engine) inlineCB(n dom.Ref) *inlineCB {
	if e.icbs.Len() == 0 {
		return nil
	}
	d := e.doc
	for a := d.Parent(n); a != 0 && d.Kind(a) == dom.KindElement; a = d.Parent(a) {
		s := e.styleOf(a)
		if s.Position == style.PosStatic && (s.Ext == 0 || s.X(e.mem).Transform == 0) {
			continue
		}
		if s.Display != style.DisplayInline {
			return nil
		}
		for i := e.icbs.Len() - 1; i >= 0; i-- {
			if c := e.icbs.At(i); c.n == a {
				return c
			}
		}
		return nil
	}
	return nil
}

// placePending lays out the absolute boxes pending since from in the
// containing block (x, y, w, h); fixed ones wait for the viewport unless
// fixed is set, and those of the top layer for the viewport. Those whose
// containing block is an inline box in the columns of a multi-column
// container wait for the columns, and it reports whether any did.
func (e *engine) placePending(from int, fixed bool, x, y, w, h float32) bool {
	waits := false
	for i := from; i < e.pend.Len(); i++ {
		p := e.pend.At(i)
		if p.done || p.fixed && !fixed || p.top && !e.pinning {
			continue
		}
		if e.colRec && e.colMap.on && e.inlineCB(p.n) != nil {
			waits = true
			continue
		}
		p.done = true
		e.absBox(*p, x, y, w, h)
	}
	j := from
	for i := from; i < e.pend.Len(); i++ {
		if p := *e.pend.At(i); !p.done {
			*e.pend.At(j) = p
			j++
		}
	}
	e.pend.Truncate(j)
	return waits
}

// placeRange lays out the pending absolute boxes in [from, to) that are
// not done in the containing block (x, y, w, h), leaving them in place for
// the next placePending to drop.
func (e *engine) placeRange(from, to int, x, y, w, h float32) {
	for i := from; i < to; i++ {
		if p := e.pend.At(i); !p.done && !p.fixed && !p.top {
			p.done = true
			e.absBox(*p, x, y, w, h)
		}
	}
}

// closePart ends the paint group of a positioned table row or row group
// that enter opened; its offset is applied as its cells are placed.
func (e *engine) closePart(bs *boxState) {
	e.group, e.sc, e.own, e.list.clip = bs.group, bs.sc, bs.own, bs.clip
	e.list.setKey(bs.key)
}

// absBox lays out absolutely positioned box p in containing block (cbx,
// cby, cbw, cbh), solving the insets, margins and size as CSS 2.1 sections
// 10.3.7, 10.3.8, 10.6.4 and 10.6.5 do.
func (e *engine) absBox(p pending, cbx, cby, cbw, cbh float32) {
	n := p.n
	if !p.fixed && !p.top {
		if c := e.inlineCB(n); c != nil {
			cbx, cby = e.markPos(c.m0)
			x1, y1 := e.markPos(c.m1)
			if e.styleOf(c.n).RTL() && c.r0 != noMark {
				cbx, _ = e.markPos(c.l1)
				x1, _ = e.markPos(c.r0)
			}
			cbw, cbh = max(x1-cbx, 0), max(y1-cby, 0)
		}
	}
	defer e.unbind(e.bind(n, cbw, cbh))
	s := e.styleOf(n)
	oof := e.colOOF && !p.fixed && !p.top
	defer func(was bool) { e.colOOF = was }(e.colOOF)
	e.colOOF = oof
	sx, sy := e.markPos(p.mark)
	bottom := false
	if p.top {
		// A box in the top layer has the initial containing block for its
		// static-position rectangle (CSS Position 3): its static position
		// is the block-start, inline-start corner of the root's writing
		// mode.
		wm := e.rootWM
		p.rtl = style.PhysSide(style.Left, wm, p.rtl) == style.Right || style.PhysSide(style.Top, wm, p.rtl) == style.Right
		bottom = style.PhysSide(style.Left, wm, e.parentRTL(n)) == style.Bottom
		sx, sy = cbx, cby
		if p.rtl {
			sx = cbx + cbw
		}
	}
	if e.pinning {
		// Only the boxes placed in the viewport itself are pinned to it.
		e.pinning = false
		defer func() { e.pinning = true }()
		if p.fixed {
			// Its containing block is the viewport, and its static
			// position in it, where it is scrolled to. It adds nothing to
			// what the viewport scrolls.
			left, right, top, bottom := e.left, e.right, e.top, e.bottom
			defer func() { e.left, e.right, e.top, e.bottom = left, right, top, bottom }()
			// The viewport is OriginX right of the page's left edge
			// where it is not scrolled.
			dx, dy := e.pinX()-e.originX, e.pinY()
			cbx, sx = cbx+dx, sx+dx
			cby, sy = cby+dy, sy+dy
			c0 := uint32(e.list.Cmds.Len())
			defer func() { e.pins.Push([2]uint32{c0, uint32(e.list.Cmds.Len())}) }()
		}
	}
	group, sc, key, own := e.group, e.sc, e.list.key, e.own
	e.group, e.sc = p.sc, p.sc
	g0 := e.groups.Len()
	dfr := e.dfr
	e.defers.Push(deferral{p.mark, p.in})
	e.dfr = uint32(e.defers.Len())
	mk := e.marker
	e.marker.active = false
	base, hasBase, firstBase, hasFirst := e.base, e.hasBase, e.firstBase, e.hasFirst

	inset := func(side int, b float32) (float32, bool) {
		if s.Flags&(style.AutoTop<<side) != 0 {
			return 0, true
		}
		return style.Resolve(s.Inset[side], s.Flags&(style.PctTop<<side) != 0, b), false
	}
	L, la := inset(style.Left, cbw)
	R, ra := inset(style.Right, cbw)
	T, ta := inset(style.Top, cbh)
	B, ba := inset(style.Bottom, cbh)
	ml, mr := s.Margin[style.Left], s.Margin[style.Right]
	mt, mb := s.Margin[style.Top], s.Margin[style.Bottom]
	hx, vx := hExtra(s), vExtra(s)

	// The static position is the start edge: the right one in
	// right-to-left text.
	rtl := e.parentRTL(n)
	avail := cbw - ml - mr - hx
	switch {
	case !la && !ra:
		avail -= L + R
	case la && ra && p.center:
		// Twice the distance from the center to the nearer edge.
		avail -= cbw - 2*max(min(sx-cbx, cbx+cbw-sx), 0)
	case la && ra && p.rtl:
		avail -= cbx + cbw - sx
	case la && ra:
		avail -= sx - cbx
	case la:
		avail -= R
	default:
		avail -= L
	}
	solveX := func(bw float32) float32 {
		switch {
		case la && ra && p.center:
			L = sx - cbx - (bw+ml+mr)/2
		case la && ra && p.rtl:
			L = sx - cbx - bw - ml - mr
		case la && ra:
			L = sx - cbx
		case la:
			L = cbw - R - bw - ml - mr
		case !ra:
			free := cbw - L - R - bw - ml - mr
			switch s.Flags & (style.AutoLeft | style.AutoRight) {
			case style.AutoLeft | style.AutoRight:
				// Blink halves the space in layout units, cutting.
				if free > 0 {
					ml += luHalf(free)
				} else if rtl {
					ml += free
				}
			case style.AutoLeft:
				ml += free
			case 0:
				if rtl {
					ml += free
				}
			}
		}
		return cbx + L + ml
	}
	solveY := func(bh float32) float32 {
		switch {
		case ta && ba && bottom:
			return cby + cbh - mb - bh
		case ta && ba:
			return sy + mt
		case ta:
			return cby + cbh - B - mb - bh
		case !ba:
			// An inset-modified containing block of negative height is
			// none tall, at its top.
			free := max(cbh-T-B, 0) - bh - mt - mb
			switch s.Flags & (style.AutoMarginTop | style.AutoMarginBottom) {
			case style.AutoMarginTop | style.AutoMarginBottom:
				return cby + T + mt + luHalf(free)
			case style.AutoMarginTop:
				return cby + T + mt + free
			}
		}
		return cby + T + mt
	}

	c0 := e.list.Cmds.Len()
	var bw, bh float32
	if e.isReplaced(n) || s.Display == style.DisplayTable || e.orthogonal(n, s) {
		// Laid out where it starts, and then moved, the box is not broken
		// across columns: it goes whole in the one its top is in.
		e.colOOF = false
		out := e.asideEdges()
		var w, h float32
		switch {
		case e.orthogonal(n, s):
			across := cbh
			if !ta {
				across -= T
			}
			if !ba {
				across -= B
			}
			f := turnFit{avail: max(across, 0), cbw: cbw, block: style.Auto, stretch: !ta && !ba}
			if !la && !ra {
				f.block = max(cbw-L-R-ml-mr, 0)
			}
			w, h, _ = e.turnedBox(n, s, kindAbs, f)
		case e.isReplaced(n):
			rs := s
			if e.semiReplaced(n) {
				// A form control fills the space between its insets.
				ts := e.restyled(s)
				bx, by := float32(0), float32(0)
				if s.Flags&style.BorderBox != 0 {
					bx, by = hx, vx
				}
				if !la && !ra && specWidth(s, cbw) == style.Auto {
					ts.Width = max(avail, 0) + bx
					ts.Flags &^= style.PctWidth | style.FitContent
				}
				if !ta && !ba && s.Height == style.Auto {
					ts.Height = max(cbh-T-B-mt-mb-vx, 0) + by
				}
				rs = ts
			}
			ocbh := e.cbh
			e.cbh = cbh
			w, h, _ = e.replacedInline(n, rs, cbw, kindAbs)
			e.cbh = ocbh
		default:
			w, h, _ = e.inlineTable(n, max(avail+hx, 0), kindAbs)
		}
		bw, bh = w-ml-mr, h-mt-mb
		x, y := solveX(bw), solveY(bh)
		e.moveBy(c0, e.list.Cmds.Len(), x-s.Margin[style.Left], y-mt)
		e.addEdges(e.takeEdges(out), x-s.Margin[style.Left], y-mt)
		if oof {
			e.colWhole(c0, y)
		}
	} else {
		r, _ := e.ratio(s)
		h := float32(style.Auto)
		if s.Height != style.Auto {
			h = style.Resolve(s.Height, s.Flags&style.PctHeight != 0, cbh) - vSizing(s)
			h = clampHeight(s, max(h, 0))
		}
		w := specWidth(s, cbw)
		if w == style.Auto && r > 0 && (h != style.Auto || la || ra) {
			// A height its insets set, when they leave its width open,
			// gives the ratio its width.
			rh := h
			if rh == style.Auto && !ta && !ba {
				rh = clampHeight(s, max(cbh-T-B-mt-mb-vx, 0))
			}
			w = e.ratioAutoWidth(n, s, rh)
		}
		if w == style.Auto {
			if !la && !ra && s.Flags&style.FitContent == 0 {
				w = avail
			} else {
				mn, mx := e.contentSizes(n)
				w = e.fitWidth(s, mn, mx, avail)
			}
			w = e.ratioClampWidth(s, w, h)
		}
		if s.Width == style.Auto {
			w = e.sized(s, style.SlotWidth, w)
		}
		w = max(e.kwClamp(n, s, clampWidth(s, w, cbw)), 0)
		bw = w + hx
		x := solveX(bw)
		switch {
		case h != style.Auto, r > 0: // blockAt takes the height from the ratio
		case !ta && !ba && !e.fitHeight(s):
			h = clampHeight(s, e.sized(s, style.SlotHeight, max(cbh-T-B-mt-mb-vx, 0)))
		}
		y := cby + T + mt
		if ta {
			y = sy + mt
		}
		if oof && !ba && (ta || s.Flags&(style.AutoMarginTop|style.AutoMarginBottom) != 0) {
			// Broken across columns where it is laid out, a box placed by
			// its height is measured first.
			m, dry, mk := e.markStream(), e.dry, e.marker
			e.dry = true
			dh, _, _ := e.blockAt(n, s, kindAbs, x, y, w, h)
			e.dry, e.marker = dry, mk
			e.rewind(m)
			y = solveY(dh)
		}
		clipAt := -1
		if s.Flags&style.ClipRect != 0 {
			clipAt = e.list.openClip(uint32(e.xformRec))
		}
		bh, _, _ = e.blockAt(n, s, kindAbs, x, y, w, h)
		if clipAt >= 0 {
			side := func(v, auto float32) int32 {
				if v == style.ClipAuto {
					v = auto
				}
				return snap(v)
			}
			c, k := e.list.Cmds.At(clipAt), &s.X(e.mem).Clip
			x0, y0 := snap(x)+side(k[style.Left], 0), snap(y)+side(k[style.Top], 0)
			x1, y1 := snap(x)+side(k[style.Right], bw), snap(y)+side(k[style.Bottom], bh)
			c.X, c.Y, c.W, c.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
			e.list.clip = c.Color
		}
		if ny := solveY(bh); ny != y {
			// Moved by whole pixels, and its content by the fraction of
			// one left.
			dy := snap(ny) - snap(y)
			e.list.translate(c0, e.list.Cmds.Len(), 0, dy)
			e.repenFrom(c0, e.list.Cmds.Len(), 0, ny-y-float32(dy), c0, true)
		}
	}

	// The box's group, and those made around it for rounded clips it
	// paints outside, paint in tree order, not layout order.
	for g := g0; g < e.groups.Len(); g++ {
		gr := e.groups.At(g)
		gr.seq, gr.in = p.mark, p.in
		if !gr.wrap {
			break
		}
	}
	e.group, e.sc, e.own, e.dfr = group, sc, own, dfr
	e.list.setKey(key)
	e.marker = mk
	e.base, e.hasBase, e.firstBase, e.hasFirst = base, hasBase, firstBase, hasFirst
}

// reach clamps an offset to ±farAway, and NaN (from infinities that cancel)
// to 0.
func reach(v float32) float32 {
	if v != v {
		return 0
	}
	return min(max(v, -farAway), farAway)
}

// opacityByte is opacity o as Skia takes a paint's alpha: the product
// with 255 in single precision, rounded.
func opacityByte(o float32) uint8 {
	return uint8(math.Floor(float64(float32(min(max(o, 0), 1)*255)) + 0.5))
}

// compositedAlpha is opacity o as Chrome's compositor draws a layer with
// it, cut rather than rounded.
func compositedAlpha(o float32) uint8 {
	return uint8(float32(min(max(o, 0), 1)) * 255)
}

// sticky is a position: sticky box: its commands [c0, c1), a mark at its
// border box's top left, its size, how far its containing block lets it
// move each way (top, right, bottom, left), and its scroll container.
type sticky struct {
	n        dom.Ref
	c0, c1   uint32
	mark     uint32
	w, h     float32
	room     [4]float32
	port     int32
	resolved bool
	// layer is set when it is drawn apart, in List.Stickies.
	layer bool
	// moved is how far its commands were moved from their place in the
	// flow, frac how far its box was moved past that, and tot how far it
	// was moved with how far the sticky box in shift moved it.
	moved     [2]int32
	frac, tot [2]float32
	// more are the commands of a table part drawn apart from [c0, c1)
	// once its table's rows are placed: its cells' and its own
	// backgrounds and borders.
	more [2][2]uint32
	// shift is the sticky box between it and its containing block that
	// moves it, a table cell's row or row group, or -1.
	shift int32
	// box is its CmdBox record, which keeps the fraction of a pixel its
	// mark loses as layout moves it, or -1.
	box int32
}

// scrollPort is a scroll container's padding box: a mark at its top left
// and its size.
type scrollPort struct {
	mark uint32
	w, h float32
}

// stickyEnd records, as box bs ends with padding box (px, py, pw, ph), the
// sticky box it is, the room it leaves the sticky boxes it contains, and
// the scrollport it is.
func (e *engine) stickyEnd(bs *boxState, s *style.Style, px, py, pw, ph float32) {
	if pw == 0 && ph == 0 && px == 0 && py == 0 {
		return
	}
	if e.port >= 0 && e.ports.At(int(e.port)).mark == noMark && bs.port != e.port {
		// Its boxes stick within its scrollport less its padding, as
		// LayoutBox::ComputeStickyConstrainingRect has it; the padding
		// holds the scroll bars' room.
		p, pad := e.ports.At(int(e.port)), s.Pad
		p.mark = e.mark(px+pad[style.Left], py+pad[style.Top])
		p.w, p.h = max(pw-pad[style.Left]-pad[style.Right], 0), max(ph-pad[style.Top]-pad[style.Bottom], 0)
	}
	if e.unplaced.Len() > 0 {
		cx0, cy0 := px+s.Pad[style.Left], py+s.Pad[style.Top]
		cx1, cy1 := px+pw-s.Pad[style.Right], py+ph-s.Pad[style.Bottom]
		if e.port != bs.port {
			// It scrolls: its children stick within what it scrolls.
			cy1 = max(cy1, cy0+bs.extent)
			if s.RTL() {
				cx0 = min(cx0, e.left)
			} else if e.right > negInf {
				cx1 = max(cx1, e.right)
			}
		}
		wait := e.unplaced.Slice()
		left := wait[:0]
		for _, i := range wait {
			k := e.stickies.At(int(i))
			if e.stickyContainer(k.n) != bs.node {
				left = append(left, i)
				continue
			}
			ks := e.styleOf(k.n)
			x, y := e.markPos(k.mark)
			m := ks.Margin
			k.room = [4]float32{max(y-m[style.Top]-cy0, 0), max(cx1-(x+k.w+m[style.Right]), 0),
				max(cy1-(y+k.h+m[style.Bottom]), 0), max(x-m[style.Left]-cx0, 0)}
			k.resolved = true
		}
		e.unplaced.Truncate(len(left))
	}
	// A table's parts stick as their table places them (placedSticky).
	if s.Position == style.PosSticky && (s.Display < style.DisplayRowGroup || s.Display > style.DisplayCell) {
		bs.sticky = int32(e.stickies.Len())
		e.stickies.Push(sticky{n: bs.node, c0: uint32(bs.c0), c1: uint32(e.list.Cmds.Len()),
			mark: e.mark(px-s.Border[style.Left], py-s.Border[style.Top]), w: bs.bw, h: bs.bh, port: bs.port, shift: -1, box: -1})
		e.unplaced.Push(int32(e.stickies.Len() - 1))
	}
}

// stickyContainer is the box sticky box n moves within: its parent, but
// for a table's row group, row or cell, the table, as
// LayoutTableRow::StickyContainer and LayoutTableCell::StickyContainer
// have it.
func (e *engine) stickyContainer(n dom.Ref) dom.Ref {
	p := e.doc.Parent(n)
	if d := e.styleOf(n).Display; d < style.DisplayRowGroup || d > style.DisplayCell {
		return p
	}
	for ; p != 0; p = e.doc.Parent(p) {
		if d := e.styleOf(p).Display; d == style.DisplayTable || d == style.DisplayInlineTable {
			return p
		}
	}
	return e.doc.Parent(n)
}

// placeSticky moves each sticky box as Chrome shows it scrolled to the top
// left: within its scrollport inset by its top, right, bottom and left, as
// far as its containing block lets it, the top and left winning. vw×vh is
// the viewport. A layered layout keeps those sticky in the viewport apart
// in List.Stickies instead, moved only across, where the page places them
// as it scrolls.
func (e *engine) placeSticky(vw, vh, sx, sy float32) {
	layer := e.layered && e.layerSticky()
	for i := e.stickies.Len() - 1; i >= 0; i-- {
		k := *e.stickies.At(i)
		if !k.resolved || k.layer {
			continue
		}
		s := e.styleOf(k.n)
		px, py, pw, ph := sx, sy, vw, vh
		apart := layer && k.port < 0 && k.more == [2][2]uint32{} && !e.res.Flat[k.n] && !e.clipped(k.c0, k.c1)
		if k.port < 0 {
			if !apart {
				e.list.Pinned = true
			}
		} else {
			p := e.ports.At(int(k.port))
			if p.mark == noMark {
				continue
			}
			px, py = e.markPos(p.mark)
			pw, ph = p.w, p.h
		}
		inset := func(side int, base float32) (float32, bool) {
			if s.Flags&(style.AutoTop<<side) != 0 {
				return 0, false
			}
			return style.Resolve(s.Inset[side], s.Flags&(style.PctTop<<side) != 0, base), true
		}
		nan := float32(math.NaN())
		var ins [2]float32
		for j, side := range [2]int{style.Top, style.Bottom} {
			ins[j] = nan
			if v, ok := inset(side, ph); ok {
				ins[j] = v
			}
		}
		// Its mark moved with it.
		x, y := e.markPos(k.mark)
		x, y = x-float32(k.moved[0]), y-float32(k.moved[1])
		if k.box >= 0 {
			c := e.list.Cmds.At(int(k.box))
			g := e.list.Boxes.At(int(c.Color >> 2))
			x, y = float32(c.X-k.moved[0])+g[0]-k.frac[0], float32(c.Y-k.moved[1])+g[1]-k.frac[1]
		}
		if k.shift >= 0 {
			// The box between it and its containing block moved it
			// within that block, as ComputeStickyOffset has it.
			d := e.stickies.At(int(k.shift)).tot
			fx, fy := d[0], d[1]
			k.room = [4]float32{max(k.room[style.Top]+fy, 0), max(k.room[style.Right]-fx, 0),
				max(k.room[style.Bottom]-fy, 0), max(k.room[style.Left]+fx, 0)}
		}
		var dx float32
		if r, ok := inset(style.Right, pw); ok {
			if over := x + k.w - (px + pw - r); over > 0 {
				dx = -min(over, k.room[style.Left])
			}
		}
		if l, ok := inset(style.Left, pw); ok {
			if need := px + l - x; need > 0 {
				dx = min(need, k.room[style.Right])
			}
		}
		room := [2]float32{k.room[style.Top], k.room[style.Bottom]}
		if apart {
			to := int32(math.Round(float64(dx))) - k.moved[0]
			e.list.translate(int(k.c0), int(k.c1), to, 0)
			at := e.drawnFrom(int(k.c0), int(k.c1))
			e.list.translate(int(k.c0), int(k.c1), -at[0], -at[1])
			e.list.Stickies.Push(Sticky{Lo: k.c0, Hi: k.c1, At: at, Y: y, H: k.h, VH: ph, Inset: ins, Room: room})
			e.stickies.At(i).layer = true
			e.stickies.At(i).moved = [2]int32{k.moved[0] + to - at[0], k.moved[1] - at[1]}
			continue
		}
		dy := stickDY(y, k.h, py, ph, ins, room)
		// Blink moves it by a fraction of a pixel, which its box and its
		// glyphs keep, and paints it snapped where it is moved to.
		to := [2]int32{snap(x+dx) - snap(x), snap(y+dy) - snap(y)}
		fr := [2]float32{dx - float32(to[0]), dy - float32(to[1])}
		for _, r := range [3][2]uint32{{k.c0, k.c1}, k.more[0], k.more[1]} {
			e.list.translate(int(r[0]), int(r[1]), to[0]-k.moved[0], to[1]-k.moved[1])
			e.repenFrom(int(r[0]), int(r[1]), fr[0]-k.frac[0], fr[1]-k.frac[1], int(r[0]), true)
		}
		tot := [2]float32{dx, dy}
		if k.shift >= 0 {
			d := e.stickies.At(int(k.shift)).tot
			tot = [2]float32{dx + d[0], dy + d[1]}
		}
		e.stickies.At(i).moved, e.stickies.At(i).frac, e.stickies.At(i).tot = to, fr, tot
	}
	slices.SortFunc(e.list.Stickies.Slice(), func(a, b Sticky) int { return cmp.Compare(a.Lo, b.Lo) })
	// A sticky box moved the masks in it of the rounded clips around it,
	// which stay where their boxes are.
	e.rewrap()
}

// layerSticky reports whether the boxes sticky in the viewport may be
// drawn apart: none is in another or in a box fixed in it, nor holds one.
// It sets List.Unlayered if not.
func (e *engine) layerSticky() bool {
	var rs [][2]uint32
	for _, k := range e.stickies.Slice() {
		if k.resolved && k.port < 0 {
			rs = append(rs, [2]uint32{k.c0, k.c1})
		}
	}
	slices.SortFunc(rs, func(a, b [2]uint32) int { return cmp.Compare(a[0], b[0]) })
	pins := e.pins.Slice()
	j := 0
	for i, a := range rs {
		// Ranges nest or are apart: one overlapping a is next to it.
		if i > 0 && rs[i-1][1] > a[0] {
			e.list.Unlayered = true
			return false
		}
		for j < len(pins) && pins[j][1] <= a[0] {
			j++
		}
		if j < len(pins) && pins[j][0] < a[1] {
			e.list.Unlayered = true
			return false
		}
	}
	return true
}

// clipped reports whether a clip around the box of commands [c0, c1)
// applies to them, which stays where it is as the box sticks, so that it
// is not drawn apart.
func (e *engine) clipped(c0, c1 uint32) bool {
	for c := c0; c < c1; c++ {
		if k := e.list.Cmds.At(int(c)).Clip; k != 0 && k-1 < c0 {
			return true
		}
	}
	return false
}

// drawnFrom is the top left of what commands [c0, c1) draw, or of where
// they are if they draw nothing.
func (e *engine) drawnFrom(c0, c1 int) [2]int32 {
	at := [2]int32{math.MaxInt32, math.MaxInt32}
	for i := c0; i < c1; i++ {
		if c := e.list.Cmds.At(i); c.Draws() {
			at = [2]int32{min(at[0], c.X), min(at[1], c.Y)}
		}
	}
	if at[0] == math.MaxInt32 {
		c := e.list.Cmds.At(c0)
		at = [2]int32{c.X, c.Y}
	}
	return at
}

// scaleEffect reports whether Blink gives box n, transformed as x says,
// an effect for its transforms, as it does when they only scale it in the
// plane, but not a replaced box, one will-change or an animation
// composites for a transform, nor one with a backdrop filter or keeping
// 3D.
func (e *engine) scaleEffect(n dom.Ref, x *style.Ext) bool {
	if x.Will&style.WillTransform != 0 || x.Backdrop != 0 || x.Space&style.Preserve3D != 0 || x.Is3D() {
		return false
	}
	if e.isReplaced(n) {
		switch e.doc.Tag(n) {
		case dom.TagInput, dom.TagSelect, dom.TagTextarea, dom.TagMeter, dom.TagProgress:
		default:
			return false
		}
	}
	if x.Transform&style.TransformMove != 0 && (x.Move != [2]float32{} || x.MovePct != [2]float32{} || x.MoveProg != [2]pagemem.Ref{}) ||
		x.Transform&style.TransformRotate != 0 && x.Rotate != 0 {
		return false
	}
	scaled := x.Transform&style.TransformScale != 0 && x.Scale != [2]float32{1, 1}
	if x.Transform&style.TransformFn != 0 {
		l := x.Linear
		if l[1] != 0 || l[2] != 0 || x.TE != [3]float32{} || x.TF != [3]float32{} || x.ListProg[0].Prog != 0 || x.ListProg[1].Prog != 0 {
			return false
		}
		scaled = scaled || l[0] != 1 || l[3] != 1
	}
	return scaled
}
