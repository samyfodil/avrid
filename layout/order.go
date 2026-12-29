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

// Phases of a paint group, in the order CSS 2.1 Appendix E paints them.
// Commands carry phaseBg, phaseBlock, phaseInline or phaseOutline; child
// groups paint in phaseNeg, phaseFloat, phaseInline or phasePos.
const (
	phaseBg      = iota // the group's own background and borders
	phaseNeg            // stacking contexts with a negative z-index
	phaseBlock          // block-level descendants' backgrounds and borders
	phaseFloat          // floats
	phaseInline         // inline content, with atomic inlines in tree order
	phasePos            // positioned boxes and stacking contexts with z-index >= 0
	phaseOutline        // outlines
	nPhases
)

// group is a box painted atomically: a stacking context, or a float,
// atomic inline or positioned box with z-index auto, which paints as one
// but leaves its positioned descendants to its stacking context.
type group struct {
	parent uint32
	z      int32
	seq    uint32 // stream index where the group starts: its tree order
	phase  uint8
	alpha  uint8 // opacity, 255 opaque
	// opacity is the opacity alpha rounds, if the group's box sets it.
	opacity float32
	pos     bool // a positioned box, whose overflow extends the canvas
	// comp is set for the group of a box Chrome composites in a layer of
	// its own, which draws it with opacity calpha onto what is under it,
	// its commands the stream's [from, end), as they are for a box with
	// an opacity; apart if order draws them in a layer of their own, as
	// they draw more than one solid rectangle, which Chrome draws with its
	// opacity as it paints it. surface is set if Chrome draws more than
	// one layer for it, in a surface of their own, which its compositor
	// draws with opacity calpha (see LayerSurface): in a composited box,
	// one not comp is drawn in a layer that ends so. direct is set if the
	// box is composited for itself, as will-change asks, and moving if
	// for a transform, which keeps Chrome from drawing its text LCD
	// antialiased.
	comp, apart, surface, direct, moving bool
	// scaled is set for the group of a box whose transforms only scale it,
	// which Blink gives an effect of its own: cc saves it in a layer.
	scaled bool
	// wrap is set for a group roundClipped makes for boxes that paint
	// outside a rounded clip's group, clipped as it is.
	wrap      bool
	calpha    uint8
	from, end uint32
	mask      uint32 // 1 + the stream index of its cmdMask: a rounded clip or clip-path; 0 if none
	xform     uint32 // 1 + the stream index of its cmdXform; 0 if none
	// backdrop is 1 + the stream index of its cmdBackdrop; 0 if none.
	backdrop uint32
	// top is the box's place in the top layer (see topLayer), 0 if not
	// there.
	top uint32
	// in is 1 + the deferral it was made in, 0 if none: with seq, its
	// place in tree order.
	in uint32
	// blend is the box's mix-blend-mode, a kern blend mode, 0 for normal;
	// isolate is set for a stacking context a box in it blends into, which
	// Blink draws in a layer of its own (PaintLayer's
	// HasNonIsolatedDescendantWithBlendMode).
	blend   uint8
	isolate bool
}

func (e *engine) newGroup(parent uint32, phase uint8, z int32, alpha uint8, pos bool) uint32 {
	e.groups.Push(group{parent: parent, z: z, seq: uint32(e.list.Cmds.Len()), phase: phase, alpha: alpha, pos: pos, in: e.dfr})
	return uint32(e.groups.Len() - 1)
}

// orderer lists the commands in paint order.
type orderer struct {
	src    []Cmd
	groups []group
	start  []uint32 // the segments of key k are segs[start[k]:start[k+1]]
	segs   []seg    // runs by key, in stream order with moved runs after their anchors
	kids   []uint32 // child groups, by parent, then phase, z and tree order
	kid0   []uint32 // children of group g are kids[kid0[g]:kid0[g+1]]
	out    *List
	layer  uint32 // the next free CmdLayer, CmdLayerEnd pair in src
	// lone is the next free CmdLayer, CmdLayerEnd pair of a box composite
	// draws in a layer of its own; n0 is where the records order adds to
	// src begin.
	lone, n0 uint32
	bd       uint32 // the next free CmdBackdrop in src
	plain    bool   // no clips: commands go in as they are
	clips    pagemem.Vec[Clip]
	// lclip holds, by stream index, the clip each command put while a
	// group's layer is open was laid out in, which put drops from a
	// command that lies inside it; layers counts the open layers.
	lclip  pagemem.Vec[uint32]
	layers int
	mem    *pagemem.Memory
	depth  int
	// init is initLayers' answer, 0 until it is asked.
	init   uint8
	extent int32
	pins   [][2]uint32 // the commands of the boxes fixed in a scrolled viewport, which add no extent
	// sticks are the commands of the boxes sticky in the viewport drawn
	// apart, as List.Stickies lists them.
	sticks [][2]uint32
	// bdOf maps the CmdBackdrop of a box drawn apart to the record of its
	// box's backdrop, so that it is drawn apart with it.
	bdOf map[uint32]uint32
	// Inside a transformed group: clips opened before stream index xlo
	// apply to its layer, not its commands, and runs in Order from floor
	// on are its own.
	xlo   uint32
	floor int
	// xouter is 1 + the stream index of the record of the transformed
	// group being emitted, if any. defs are the groups inside it whose
	// lowering waits for it, their runs in defRuns.
	xouter  uint32
	defs    pagemem.Vec[lowerDef]
	defRuns pagemem.Vec[Run]
	// lifted are the records of the transformed groups drawn outside
	// the layers of the groups they share 3D space with, waiting for
	// the group whose space they are drawn in.
	lifted pagemem.Vec[uint32]
	e      *engine
	frame  *pagemem.Arena
}

// seg is a run of commands and where they are in tree order: at lo, or for
// moved borders at their background.
type seg struct{ lo, hi, at uint32 }

// order fills l.Order, in frame, with runs of commands in paint order:
// sorted by group and phase, cut to their overflow clips, with opacity
// groups between CmdLayer and CmdLayerEnd records added to l.Cmds.
func (e *engine) order(frame *pagemem.Arena) {
	l := e.list
	for _, i := range l.clipCmd.Slice() {
		c := l.Cmds.At(int(i))
		if c.Clip != 0 && l.Cmds.At(int(c.Clip-1)).Mask != 0 {
			continue
		}
		if p := c.Color; p != 0 {
			q := l.Cmds.At(int(p - 1))
			x0, y0 := max(c.X, q.X), max(c.Y, q.Y)
			x1, y1 := min(c.X+c.W, q.X+q.W), min(c.Y+c.H, q.Y+q.H)
			c.X, c.Y, c.W, c.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
		}
	}
	n0 := uint32(l.Cmds.Len())
	groups := e.groups.Slice()
	layers := 0
	blends := false
	for g := range groups {
		blends = blends || groups[g].blend != 0
	}
	if groups[0].isolate {
		// Blink draws the root's content in a layer of its own, over the
		// base background, and its text grayscale; one on an opaque canvas
		// color changes no pixel.
		l.GrayText = true
		groups[0].isolate = e.canvas == 0 || e.styleOf(e.canvas).Background>>24 != 255
	}
	if groups[0].isolate {
		l.Cmds.Push(Cmd{Kind: CmdLayer})
		l.Cmds.Push(Cmd{Kind: CmdLayerEnd})
		layers++
	}
	for g := 1; g < len(groups); g++ {
		if groups[g].alpha != 255 || groups[g].mask != 0 || groups[g].backdrop != 0 || groups[g].blend != 0 || groups[g].isolate {
			l.Cmds.Push(Cmd{Kind: CmdLayer})
			l.Cmds.Push(Cmd{Kind: CmdLayerEnd})
			layers++
		}
		if groups[g].scaled {
			l.Cmds.Push(Cmd{Kind: CmdLayer})
			l.Cmds.Push(Cmd{Kind: CmdLayerEnd})
			layers++
		}
	}
	bd := uint32(l.Cmds.Len())
	for g := 1; g < len(groups); g++ {
		if groups[g].backdrop != 0 {
			l.Cmds.Push(Cmd{Kind: CmdBackdrop})
		}
	}
	// A layer for each box fixed or sticky in the viewport a layout
	// painting them with the page holds.
	apart := uint32(l.Cmds.Len())
	if e.res != nil && e.res.Scrolled {
		for range e.stickies.Len() + e.pins.Len() {
			l.Cmds.Push(Cmd{Kind: CmdLayer})
			l.Cmds.Push(Cmd{Kind: CmdLayerEnd})
		}
	}
	e.compositeEffects(n0)
	// And one for each box Chrome composites for its opacity.
	for g := range groups {
		if gr := &groups[g]; gr.comp {
			gr.apart = gr.from < gr.end && !solidRect(l.Cmds.Slice()[gr.from:gr.end])
			if gr.apart {
				l.Cmds.Push(Cmd{Kind: CmdLayer})
				l.Cmds.Push(Cmd{Kind: CmdLayerEnd})
			}
		}
	}
	src := l.Cmds.Slice()
	runs := l.runs.Slice()
	end := func(r uint32) uint32 {
		if int(r)+1 < len(runs) {
			return runs[r+1].start
		}
		return n0
	}
	// walk visits the runs in tree order, each followed by the runs moved
	// after it.
	walk := func(visit func(r uint32)) {
		for r := range uint32(len(runs)) {
			if runs[r].anchor != 0 {
				continue
			}
			visit(r)
			for m := runs[r].after; m != 0; m = runs[m-1].after {
				visit(m - 1)
			}
		}
	}
	nk := len(groups) * nPhases
	startV := pagemem.MakeVec[uint32](e.scratch, nk+1)
	start := startV.Slice()
	n := 0
	walk(func(r uint32) {
		if runs[r].start < end(r) {
			start[runs[r].key+1]++
			n++
		}
	})
	for k := range nk {
		start[k+1] += start[k]
	}
	fillV := pagemem.MakeVec[uint32](e.scratch, nk)
	fill := fillV.Slice()
	copy(fill, start[:nk])
	o := orderer{src: src, groups: groups, start: start, out: l, layer: n0, bd: bd, lone: apart, n0: n0,
		plain: l.clipCmd.Len() == 0, clips: pagemem.NewVec[Clip](frame, 4), mem: e.mem, e: e, frame: frame,
		defs: pagemem.NewVec[lowerDef](frame, 4), defRuns: pagemem.NewVec[Run](frame, 8), lifted: pagemem.NewVec[uint32](frame, 4)}
	if blends {
		// A layer that blends is a SaveLayerOp, which keeps cc from saving
		// the opacity layers it draws with LCD text.
		o.init = 1
	}
	if e.res != nil && e.res.Scrolled {
		o.pins = e.pins.Slice()
	}
	if n := l.Stickies.Len(); n > 0 {
		o.sticks = make([][2]uint32, n)
		for i, k := range l.Stickies.Slice() {
			o.sticks[i] = [2]uint32{k.Lo, k.Hi}
		}
	}
	if len(groups) == 1 {
		l.Order = pagemem.MakeVec[Run](frame, n)
		order := l.Order.Slice()
		walk(func(r uint32) {
			if lo, hi := runs[r].start, end(r); lo < hi {
				k := runs[r].key
				order[fill[k]] = Run{lo, hi}
				fill[k]++
			}
		})
		if !o.plain {
			for _, r := range order {
				o.put(r, false)
			}
		}
	} else {
		segsV := pagemem.MakeVec[seg](e.scratch, n)
		o.segs = segsV.Slice()
		walk(func(r uint32) {
			if lo, hi := runs[r].start, end(r); lo < hi {
				k := runs[r].key
				at := lo
				if runs[r].anchor != 0 {
					at = runs[r].anchor - 1
				}
				o.segs[fill[k]] = seg{lo, hi, at}
				fill[k]++
			}
		})
		o.sortKids(e.scratch)
		l.Order = pagemem.NewVec[Run](frame, max(n+2*layers, 16))
		l.Sub = pagemem.NewVec[Run](frame, 4)
		l.Xforms = pagemem.NewVec[pagemem.Ref](frame, 4)
		o.emit(0, false)
	}
	l.Clips = o.clips
	for i := range src {
		d := &src[i]
		if d.Kind != cmdExtent || o.pinned(uint32(i)) {
			continue
		}
		bottom := d.Y + d.H
		for c := d.Clip; c != 0 && bottom > d.Y; c = src[c-1].Color {
			bottom = min(bottom, src[c-1].Y+src[c-1].H)
		}
		o.extent = max(o.extent, bottom+o.stuckDY(uint32(i)))
	}
	if o.extent > 0 {
		l.Height = max(l.Height, int(o.extent))
	}
	// Blink composites the boxes fixed in a frame's viewport only if it
	// has overflow (CompositingReasonsForScrollDependentPosition), those
	// of the outermost main frame's for its overscroll too
	// (CompositingReasonsForViewportScrollEffect). The page draws those it
	// lays out apart on planes all the same.
	if e.res == nil || e.res.Frame == FramePage || e.layered || l.Height > int(e.vh) || l.ScrollW > int(e.vw) {
		o.grayFixed(e.pins.Slice())
	}
	o.grayFixed(o.sticks)
	if e.layered {
		o.composite(false)
	}
	if e.layered && (e.pins.Len() > 0 || l.Stickies.Len() > 0) {
		o.layerFixed(n0)
	} else if !e.layered && e.res != nil && e.res.Scrolled {
		o.composite(true)
	}
	o.compositeGroups()
	if blends {
		o.grayInLayers()
	}
	if e.layered && !l.Unlayered {
		o.stack(n0)
	}
	fs := l.Folds.Slice()
	slices.SortFunc(fs, func(a, b Fold) int { return cmp.Compare(a.Cmd, b.Cmd) })
}

// loneGradient reports whether runs draw only a gradient, but for one
// Blink repeats from a tile image.
func (o *orderer) loneGradient(runs []Run) bool {
	var lone *Cmd
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if !c.Draws() {
				continue
			}
			if lone != nil || c.Kind != CmdShape {
				return false
			}
			lone = c
		}
	}
	if lone == nil {
		return false
	}
	sh := (*Shape)(o.mem.Ptr(lone.Mask))
	return sh.Fill != 0 && sh.FillImage == 0 && sh.Repeated == 0 && (*Gradient)(o.mem.Ptr(sh.Fill)).Kernel()
}

// fade is the opacity alpha rounds: the group's own if it sets that.
func (gr *group) fade(alpha uint8) float32 {
	if gr.opacity > 0 && opacityByte(gr.opacity) == alpha {
		return gr.opacity
	}
	return float32(alpha) / 255
}

// foldColor reports whether runs draw one draw in a color, through a
// coverage mask, a rectangle, a shape or a border all of one color, whose
// alpha it then scales by opacity op as Skia scales a paint's alpha: cc
// folds a layer's opacity into the one draw in it, which Skia blends
// otherwise than a layer drawn with that opacity.
func (o *orderer) foldColor(runs []Run, op float32) bool {
	var first *Cmd
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if whole, last, ok := o.e.bandAt(o.src, i, r.Hi); ok {
				if whole.Draws() {
					if first != nil {
						return false
					}
					first = c
				}
				i = last
				continue
			}
			if !c.Draws() || shapeColumn(o.src, int(i)) {
				continue
			}
			switch c.Kind {
			case CmdMask, CmdMaskTwo, CmdRect:
				if first != nil {
					return false
				}
				if o.borderFrame(i, r.Hi) {
					first = c
					i += 3
					continue
				}
				if as := o.e.alphaSidesAt(o.src, i); as != nil && as.hi <= r.Hi {
					first = c
					i = as.hi - 1
					continue
				}
			case CmdShape:
				if first != nil || (*Shape)(o.mem.Ptr(c.Mask)).Fill != 0 {
					return false
				}
			default:
				return false
			}
			first = c
		}
	}
	if first == nil {
		return false
	}
	a := uint32(opacityByte(float32(first.Color>>24) * (1.0 / 255) * op))
	color := first.Color&0xffffff | a<<24
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			if _, last, ok := o.e.bandAt(o.src, i, r.Hi); ok {
				for ; i <= last; i++ {
					o.src[i].Color = color
				}
				i--
			} else if c := &o.src[i]; c.Draws() {
				c.Color = color
			}
		}
	}
	return true
}

// loneImage reports whether runs draw only one image, a bitmap or the
// masks of an SVG image: cc folds a layer's opacity into the one image
// it draws, which Skia blends with that alpha as it blends a composited
// layer, or, a bitmap it scales, as its bitmap shader does, which scaled
// reports.
func (o *orderer) loneImage(runs []Run) (lone, scaled bool) {
	var img uint32
	n := 0
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if !c.Draws() {
				continue
			}
			switch c.Kind {
			case CmdImage:
				if n++; n > 1 || img != 0 || o.frameImage(c.Mask) {
					return false, false
				}
				im := (*Image)(o.mem.Ptr(c.Mask))
				scaled = int64(c.W) != int64(im.W) || int64(c.H) != int64(im.H)
			case CmdMask, CmdMaskTwo:
				k := o.e.imageOf(c.Mask)
				if k == 0 || n > 0 || img != 0 && k != img {
					return false, false
				}
				img = k
			default:
				return false, false
			}
		}
	}
	return n == 1 || img != 0, scaled
}

// foldImageXf reports whether runs draw only an image through a matrix,
// whose paint's alpha it then scales by opacity op: cc folds a layer's
// opacity into the one draw in it, but not past the clip an image drawn
// through one is drawn under.
func (o *orderer) foldImageXf(runs []Run, op float32) bool {
	var lone *Cmd
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if !c.Draws() {
				continue
			}
			if lone != nil || c.Kind != CmdImageXf {
				return false
			}
			lone = c
		}
	}
	if lone == nil {
		return false
	}
	xi := (*ImageXf)(o.mem.Ptr(lone.Mask))
	if xi.Clip {
		return false
	}
	xi.Alpha = opacityByte(float32(xi.Alpha) * (1.0 / 255) * op)
	return true
}

// recentred is matrix m, which maps a border box from its top left, at,
// mapping points on the page.
func recentred(m [6]float32, at [2]int32) [6]float32 {
	bx, by := float32(at[0]), float32(at[1])
	m[4] += bx - (mul(m[0], bx) + mul(m[2], by))
	m[5] += by - (mul(m[1], bx) + mul(m[3], by))
	return m
}

// frameImage reports whether image ref is a frame's, which Chrome
// paints as the draws of its document, not as one image.
func (o *orderer) frameImage(ref pagemem.Ref) bool {
	for _, f := range o.out.Frames.Slice() {
		if f.Image == ref {
			return true
		}
	}
	return false
}

// solidRect reports whether cmds draw only an opaque rectangle, which cc
// draws as a solid color, not as a layer.
func solidRect(cmds []Cmd) bool {
	n := 0
	for i := range cmds {
		c := &cmds[i]
		if !c.Draws() {
			continue
		}
		if n++; n > 1 || c.Kind != CmdRect || c.Color>>24 != 255 || c.Clip != 0 {
			return false
		}
	}
	return n == 1
}

// compositeGroups draws the commands of each box Chrome composites for
// its opacity or will-change, outermost, but for those fixed or sticky in
// the viewport, in a layer of its own that it draws onto what is under
// it with the box's opacity, as cc draws the box's layer, and lists them
// in l.Composited.
func (o *orderer) compositeGroups() {
	l := o.out
	var apart [][2]uint32
	for _, c := range l.Composited.Slice() {
		apart = append(apart, [2]uint32{c.Lo, c.Hi})
	}
	apart = append(apart, o.e.pins.Slice()...)
	for _, k := range o.e.stickies.Slice() {
		apart = append(apart, [2]uint32{k.c0, k.c1})
	}
	var rs [][2]uint32
	var alphas []uint8
	var surfaces []bool
	for g := range o.groups {
		gr := &o.groups[g]
		if gr.moving && !o.out.GrayText {
			for j := gr.from; j < gr.end; j++ {
				switch c := &o.src[j]; c.Kind {
				case CmdGlyphLCD:
					c.Kind = CmdGlyphGray
				case CmdGlyphLCDMask:
					c.Kind = CmdGlyphGrayMask
				}
			}
		}
		if !gr.apart {
			continue
		}
		r := [2]uint32{gr.from, gr.end}
		in := false
		for _, a := range append(apart, rs...) {
			in = in || r[0] < a[1] && r[1] > a[0]
		}
		if !in {
			rs, alphas, surfaces = append(rs, r), append(alphas, gr.calpha), append(surfaces, gr.surface)
		}
	}
	if len(rs) == 0 {
		return
	}
	if l.Composited.Cap() == 0 {
		l.Composited = pagemem.NewVec[Composited](o.frame, len(rs))
	}
	// cc keeps LCD text in a layer only on what is opaque in it, whatever
	// the opacity it draws the layer with: a box drawn in one layer, or
	// the layers of one it draws in a surface.
	var opaque [][2]uint32
	kept := o.e.lcdKept.Slice()
	for i, r := range rs {
		if alphas[i] == 255 || !surfaces[i] {
			opaque = append(opaque, r)
			continue
		}
		for j := r[0]; j < r[1]; j++ {
			if _, ok := slices.BinarySearch(kept, j); ok {
				continue
			}
			switch c := &o.src[j]; c.Kind {
			case CmdGlyphLCD:
				c.Kind = CmdGlyphGray
			case CmdGlyphLCDMask:
				c.Kind = CmdGlyphGrayMask
			}
		}
	}
	slices.SortFunc(opaque, func(a, b [2]uint32) int { return cmp.Compare(a[0], b[0]) })
	o.grayFixed(opaque)
	type laid struct {
		li      uint32
		rect    [4]int32
		alpha   uint8
		surface bool
	}
	var lays []laid
	for i, r := range rs {
		li := o.lone
		color := uint32(alphas[i])<<24 | LayerComposited
		if surfaces[i] {
			color |= LayerSurface
		}
		if !o.layerApartWith(r, color) {
			continue
		}
		run := o.ordered(r)
		x0, y0, x1, y1 := o.runBounds(run)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		ox, oy, _, _ := o.bounds(run, true)
		org := [2]int32{min(max(ox, x0), x1), min(max(oy, y0), y1)}
		l.Composited.Push(Composited{Lo: r[0], Hi: r[1], Org: org, Size: [2]int32{x1 - org[0], y1 - org[1]}})
		lays = append(lays, laid{li, [4]int32{x0, y0, x1, y1}, alphas[i], surfaces[i]})
	}
	cs := l.Composited.Slice()
	slices.SortFunc(cs, func(a, b Composited) int { return cmp.Compare(a.Lo, b.Lo) })
	if o.e.layered {
		for _, d := range lays {
			o.plane(d.li, d.rect, d.alpha, d.surface)
		}
		ps := l.Planes.Slice()
		slices.SortFunc(ps, func(a, b Plane) int { return cmp.Compare(a.Lo, b.Lo) })
	}
}

// plane lists in l.Planes the box drawn in the layer of CmdLayer li, in
// rect, opacity alpha, which compositeGroups draws apart, if nothing
// drawn after it but the boxes fixed or sticky in the viewport reaches
// into rect, it is drawn in no other layer, filters nothing under it,
// holds no frame and is not too big to paint whole: its layer's
// CmdLayerEnd then draws it opaque, the page drawing it with its opacity
// over the rest, which can then fade it without painting it again.
func (o *orderer) plane(li uint32, rect [4]int32, alpha uint8, surface bool) {
	l := o.out
	if float32(rect[2]-rect[0])*float32(rect[3]-rect[1]) > 4*max(o.e.vw*o.e.vh, 1) {
		return
	}
	order := l.Order.Slice()
	lo, hi, depth := -1, -1, 0
	for k, r := range order {
		if r.Lo == li && r.Hi == li+1 {
			if depth != 0 {
				return
			}
			lo = k
		}
		if r.Lo == li+1 && r.Hi == li+2 {
			hi = k + 1
			break
		}
		if lo >= 0 {
			for i := r.Lo; i < r.Hi; i++ {
				if c := &o.src[i]; c.Kind == CmdBackdrop || c.Kind == CmdImage && o.isFrame(c) {
					return
				}
			}
			continue
		}
		for i := r.Lo; i < r.Hi; i++ {
			switch o.src[i].Kind {
			case CmdLayer:
				depth++
			case CmdLayerEnd:
				depth--
			}
		}
	}
	if lo < 0 || hi < 0 {
		return
	}
	fs := l.FixedLayers.Slice()
	for k := hi; k < len(order); k++ {
		if f, _ := slices.BinarySearchFunc(fs, int32(k), func(f FixedLayer, k int32) int { return cmp.Compare(f.Hi, k+1) }); f < len(fs) && fs[f].Lo <= int32(k) {
			continue
		}
		r := order[k]
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if !c.Draws() {
				continue
			}
			x0, y0, x1, y1 := c.X, c.Y, c.X+c.W, c.Y+c.H
			if c.Clip != 0 {
				k := o.clips.At(int(c.Clip - 1))
				x0, y0, x1, y1 = max(x0, k.X0), max(y0, k.Y0), min(x1, k.X1), min(y1, k.Y1)
			}
			if x0 < rect[2]+1 && x1 > rect[0]-1 && y0 < rect[3]+1 && y1 > rect[1]-1 {
				return
			}
		}
	}
	end := &o.src[li+1]
	end.Color = 0xff<<24 | LayerComposited
	if l.Planes.Cap() == 0 {
		l.Planes = pagemem.NewVec[Plane](o.frame, 4)
	}
	l.Planes.Push(Plane{Lo: int32(lo), Hi: int32(hi), Rect: rect, Alpha: alpha, Surface: surface})
}

// isFrame reports whether image c is a frame's.
func (o *orderer) isFrame(c *Cmd) bool {
	for _, f := range o.out.Frames.Slice() {
		if f.Image == c.Mask {
			return true
		}
	}
	return false
}

// composite lists in l.Composited the boxes fixed or sticky in the
// viewport, outermost, that a layout painting them with the page holds,
// with the corner and size of what each draws, and draws the text of the
// sticky ones grayscale antialiased as grayFixed does the fixed ones, and
// each in a layer of its own: Chrome composites each in one as the page
// scrolls. Without all, it lists only the sticky boxes a layout drawing
// the rest apart paints with the page.
func (o *orderer) composite(all bool) {
	var sticks [][2]uint32
	for _, k := range o.e.stickies.Slice() {
		if k.resolved && k.port < 0 && k.c0 < k.c1 && !k.layer {
			sticks = append(sticks, [2]uint32{k.c0, k.c1})
		}
	}
	rs := slices.Clip(sticks)
	if all {
		rs = append(rs, o.pins...)
	}
	if len(rs) == 0 {
		return
	}
	slices.SortFunc(rs, func(a, b [2]uint32) int {
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		return cmp.Compare(b[1], a[1])
	})
	k := 0
	for _, r := range rs {
		if k > 0 && r[0] < rs[k-1][1] {
			continue
		}
		rs[k] = r
		k++
	}
	rs = rs[:k]
	slices.SortFunc(sticks, func(a, b [2]uint32) int { return cmp.Compare(a[0], b[0]) })
	o.grayFixed(sticks)
	for _, r := range rs {
		o.layerApart(r)
	}
	l := o.out
	l.Composited = pagemem.NewVec[Composited](o.frame, len(rs))
	for _, r := range rs {
		run := o.ordered(r)
		x0, y0, x1, y1 := o.runBounds(run)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		ox, oy, _, _ := o.bounds(run, true)
		org := [2]int32{min(max(ox, x0), x1), min(max(oy, y0), y1)}
		l.Composited.Push(Composited{Lo: r[0], Hi: r[1], Org: org, Size: [2]int32{x1 - org[0], y1 - org[1]}})
	}
}

// layerFixed lists the boxes fixed in the viewport in l.Fixed, and in
// l.FixedLayers the runs of Order that draw them and the boxes sticky in
// it that l.Stickies lists, wherever they are painted, cutting runs where
// the box they draw changes. It sets l.Unlayered if one is in a layer
// with anything else, filters what is under it through a transform,
// holds a frame or is in a layer masked as it is placed on the page,
// listing in l.Flatten a sticky one in a layer with anything else or too
// big to paint whole. The commands from n0 on are the records ordering
// added.
func (o *orderer) layerFixed(n0 uint32) {
	l := o.out
	for _, g := range o.groups {
		if g.backdrop != 0 && o.apart(g.backdrop-1) && g.xform != 0 {
			l.Unlayered = true
			return
		}
	}
	var frames map[pagemem.Ref]bool
	for _, f := range l.Frames.Slice() {
		if frames == nil {
			frames = map[pagemem.Ref]bool{}
		}
		frames[f.Image] = true
	}
	// pinnedMask reports whether LayerMask m is that of a group drawn
	// apart, not of one around it clipping it as the page is placed.
	var masks map[pagemem.Ref]uint32
	pinnedMask := func(m pagemem.Ref) bool {
		if masks == nil {
			masks = map[pagemem.Ref]uint32{}
			for _, g := range o.groups {
				if g.mask != 0 {
					if _, seen := masks[o.src[g.mask-1].Mask]; !seen {
						masks[o.src[g.mask-1].Mask] = g.mask
					}
				}
			}
		}
		g, ok := masks[m]
		return ok && o.apart(g-1)
	}
	// pinOf is the box drawn apart command i is of, the fixed ones first,
	// or -1.
	pinOf := func(i uint32) int {
		i = o.home(i)
		if j := in(o.pins, i); j >= 0 {
			return j
		}
		if j := in(o.sticks, i); j >= 0 {
			return len(o.pins) + j
		}
		return -1
	}
	record := func(i uint32) bool {
		return i >= n0 && (o.src[i].Kind == CmdLayer || o.src[i].Kind == CmdLayerEnd)
	}
	// Runs outside layers are cut where the box they draw changes.
	cut := pagemem.NewVec[Run](o.e.scratch, l.Order.Len()+8)
	depth := 0
	for _, r := range l.Order.Slice() {
		lo, at := r.Lo, -2
		for i := r.Lo; i < r.Hi; i++ {
			switch c := &o.src[i]; {
			case record(i) && c.Kind == CmdLayer:
				depth++
			case record(i):
				depth--
			case depth == 0 && c.Draws():
				if b := pinOf(i); b != at {
					if at != -2 {
						cut.Push(Run{lo, i})
						lo = i
					}
					at = b
				}
			}
		}
		cut.Push(Run{lo, r.Hi})
	}
	if depth != 0 {
		l.Unlayered = true
		return
	}
	l.Order.Truncate(0)
	l.Order.AppendSlice(cut.Slice())
	order := l.Order.Slice()
	// Each item is a run outside layers, or the runs of one, and the box
	// drawn apart all it draws is of, -1 for none, none if it draws
	// nothing and mixed if it draws more than one or one and the rest.
	const none, mixed = -2, -3
	type item struct {
		lo, hi, box int
		layer       bool // it starts with a CmdLayer
		bd          bool // it starts with a CmdBackdrop
	}
	var items []item
	for j := 0; j < len(order); {
		it, masked, stuck := item{lo: j, box: none}, false, -1
		for {
			r := order[j]
			for i := r.Lo; i < r.Hi; i++ {
				c := &o.src[i]
				switch {
				case record(i) && c.Kind == CmdLayer:
					it.layer = it.layer || depth == 0 && j == it.lo
					depth++
					masked = masked || c.Mask != 0 && !pinnedMask(c.Mask)
				case record(i):
					depth--
				case c.Draws():
					b := pinOf(i)
					if b >= 0 && c.Kind == CmdImage && frames[c.Mask] {
						l.Unlayered = true
						return
					}
					if c.Kind == CmdBackdrop && depth == 0 {
						// A compositor filters it, under the layer it starts.
						if b >= 0 && !ComposedFilters(o.mem, (*Backdrop)(o.mem.Ptr(c.Mask)).Filter) {
							l.Unlayered = true
							return
						}
						it.bd = it.bd || it.box == none
					}
					if b >= len(o.pins) && stuck < 0 {
						stuck = b - len(o.pins)
					}
					if it.box == none {
						it.box = b
					} else if it.box != b {
						it.box = mixed
					}
				}
			}
			j++
			if depth == 0 || j == len(order) {
				break
			}
		}
		it.hi = j
		if it.box == mixed || it.box >= 0 && masked {
			l.Unlayered = true
			if it.box == mixed {
				o.flatten(stuck)
			}
			return
		}
		items = append(items, it)
	}
	l.FixedLayers = pagemem.NewVec[FixedLayer](o.frame, len(o.pins)+len(o.sticks))
	start, box := -1, -1
	end := func(hi int) {
		if start >= 0 && hi > start {
			x0, y0, x1, y1 := o.runBounds(order[start:hi])
			ox, oy, _, _ := o.bounds(order[start:hi], true)
			stuck := int32(-1)
			if box >= len(o.pins) {
				stuck = int32(box - len(o.pins))
			}
			l.FixedLayers.Push(FixedLayer{Lo: int32(start), Hi: int32(hi), Rect: [4]int32{x0, y0, max(x1, x0), max(y1, y0)},
				Org: [2]int32{min(max(ox, x0), x1), min(max(oy, y0), y1)}, Sticky: stuck})
		}
		start, box = -1, -1
	}
	// The layer a box with a backdrop filter draws in goes with its
	// backdrop.
	bd := false
	for _, it := range items {
		switch {
		case it.box == none:
			// Drawing nothing, it goes with what is before it.
			continue
		case it.box < 0:
			end(it.lo)
		case start < 0 || it.box != box || it.layer && !bd || it.bd:
			end(it.lo)
			start, box = it.lo, it.box
		}
		bd = it.bd
	}
	end(len(order))
	for _, f := range l.FixedLayers.Slice() {
		// A sticky box is painted whole on a canvas of its own.
		if f.Sticky >= 0 && float32(f.Rect[2])*float32(f.Rect[3]) > 4*max(o.e.vw*o.e.vh, 1) {
			l.Unlayered = true
			o.flatten(int(f.Sticky))
			return
		}
	}
	l.Fixed = pagemem.MakeVec[[2]uint32](o.frame, len(o.pins))
	copy(l.Fixed.Slice(), o.pins)
}

// stack lists in l.Planes, with the boxes drawn apart for their opacity,
// the content Chrome composites in layers of its own as it paints over
// the boxes fixed or sticky in the viewport: what Order paints after one
// of FixedLayers that reaches into where it, or a plane over it, may be
// as the page scrolls, with all painted after that up to the next, is
// drawn on a plane over it, rather than on the page's canvas under it.
func (o *orderer) stack(n0 uint32) {
	l := o.out
	fs, qs := l.FixedLayers.Slice(), l.Planes.Slice()
	if len(fs) == 0 {
		return
	}
	// The layers over the page's canvas, where they may be on the page.
	var reach [][4]int32
	var adds []Plane
	top := -1 // the plane of adds on top of the rest, if it is
	order := l.Order.Slice()
	fi, qi := 0, 0
	for j := 0; j < len(order); {
		if fi < len(fs) && int(fs[fi].Lo) == j {
			reach = append(reach, o.reach(&fs[fi]))
			j, top = int(fs[fi].Hi), -1
			fi++
			continue
		}
		if qi < len(qs) && int(qs[qi].Lo) == j {
			reach = append(reach, qs[qi].Rect)
			j, top = int(qs[qi].Hi), -1
			qi++
			continue
		}
		k, depth := j, 0
		for {
			r := order[k]
			for i := r.Lo; i < r.Hi; i++ {
				if i >= n0 && o.src[i].Kind == CmdLayer {
					depth++
				} else if i >= n0 && o.src[i].Kind == CmdLayerEnd {
					depth--
				}
			}
			k++
			if depth == 0 || k == len(order) {
				break
			}
		}
		x0, y0, x1, y1 := o.runBounds(order[j:k])
		r := [4]int32{max(x0, 0), max(y0, 0), min(x1, int32(l.Width)), y1}
		drawn := r[0] < r[2] && r[1] < r[3]
		first := &o.src[order[j].Lo]
		bd := k == j+1 && order[j].Hi == order[j].Lo+1 && first.Kind == CmdBackdrop
		if drawn && (top >= 0 || overlaps(reach, r)) && !o.planar(order[j:k]) {
			l.Unlayered = true
			return
		}
		switch {
		case bd && drawn && (top >= 0 || overlaps(reach, r)):
			// A compositor filters what is under it, under the plane it
			// starts.
			adds = append(adds, Plane{Lo: int32(j), Hi: int32(k), Rect: r, Alpha: 255, Content: true})
			reach = append(reach, r)
			top = len(adds) - 1
		case top >= 0:
			a := &adds[top]
			a.Hi = int32(k)
			if drawn {
				a.Rect = [4]int32{min(a.Rect[0], r[0]), min(a.Rect[1], r[1]), max(a.Rect[2], r[2]), max(a.Rect[3], r[3])}
				reach[len(reach)-1] = a.Rect
			}
		case drawn && overlaps(reach, r):
			adds = append(adds, Plane{Lo: int32(j), Hi: int32(k), Rect: r, Alpha: 255, Content: true})
			reach = append(reach, r)
			top = len(adds) - 1
		}
		j = k
	}
	if len(adds) == 0 {
		return
	}
	var cmds [][2]uint32
	var of []int
	for i := range adds {
		a := &adds[i]
		runs := order[a.Lo:a.Hi]
		ox, oy, _, _ := o.bounds(runs, true)
		a.Org = [2]int32{min(max(ox, a.Rect[0]), a.Rect[2]), min(max(oy, a.Rect[1]), a.Rect[3])}
		for _, r := range runs {
			if r.Lo < r.Hi {
				cmds, of = append(cmds, [2]uint32{r.Lo, r.Hi}), append(of, i)
			}
		}
	}
	// Chrome keeps LCD text in a layer only on what is opaque in it.
	idx := make([]int, len(cmds))
	for i := range idx {
		idx[i] = i
	}
	slices.SortFunc(idx, func(a, b int) int { return cmp.Compare(cmds[a][0], cmds[b][0]) })
	sorted, sof := make([][2]uint32, len(cmds)), make([]int, len(cmds))
	for i, k := range idx {
		sorted[i], sof[i] = cmds[k], of[k]
	}
	o.grayInks(sorted, sof, len(adds))
	if l.Planes.Cap() == 0 {
		l.Planes = pagemem.NewVec[Plane](o.frame, len(adds))
	}
	for _, a := range adds {
		l.Planes.Push(a)
	}
	ps := l.Planes.Slice()
	slices.SortFunc(ps, func(a, b Plane) int { return cmp.Compare(a.Lo, b.Lo) })
}

// planar reports whether runs paint on a plane as on the page's canvas:
// they draw no frame, and no backdrop but those a compositor filters.
func (o *orderer) planar(runs []Run) bool {
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			switch c := &o.src[i]; c.Kind {
			case CmdBackdrop:
				if c.Draws() && !ComposedFilters(o.mem, (*Backdrop)(o.mem.Ptr(c.Mask)).Filter) {
					return false
				}
			case CmdImage:
				if o.isFrame(c) {
					return false
				}
			case CmdXform:
				if c.Mask != 0 && (*Xform)(o.mem.Ptr(c.Mask)).Backdrop != 0 {
					return false
				}
			}
		}
	}
	return true
}

// reach is where on the page fixed layer f may be as the page scrolls: a
// fixed box anywhere below where it is unscrolled and across as far as
// the page scrolls, a sticky one as far up and down as its containing
// block lets it move.
func (o *orderer) reach(f *FixedLayer) [4]int32 {
	r := f.Rect
	if f.Sticky < 0 {
		// As the page scrolls across, the box goes over what is right of
		// it, or left of it in a right-to-left viewport.
		l := o.out
		left, right := int32(0), int32(max(l.ScrollW-int(o.e.vw), 0))
		if l.RTL {
			left, right = right, 0
		}
		return [4]int32{r[0] - left, r[1], r[2] + right, 1 << 30}
	}
	k := o.out.Stickies.At(int(f.Sticky))
	up, down := int32(math.Ceil(float64(min(k.Room[0], 1<<29)))), int32(math.Ceil(float64(min(k.Room[1], 1<<29))))
	return [4]int32{r[0] + k.At[0], r[1] + k.At[1] - up, r[2] + k.At[0], r[3] + k.At[1] + down}
}

// overlaps reports whether r reaches within a pixel of one of rs.
func overlaps(rs [][4]int32, r [4]int32) bool {
	for _, q := range rs {
		if r[0] < q[2]+1 && r[2] > q[0]-1 && r[1] < q[3]+1 && r[3] > q[1]-1 {
			return true
		}
	}
	return false
}

// layerRecord reports whether run is a single record of kind that order
// added.
func (o *orderer) layerRecord(run Run, kind CmdKind) bool {
	return run.Lo >= o.n0 && run.Hi == run.Lo+1 && o.src[run.Lo].Kind == kind
}

// layerApart draws commands r, a box's that Chrome composites in a layer
// of its own, in a layer between a CmdLayer and a CmdLayerEnd, if nothing
// else is drawn between them: the runs in l.Order it begins and ends in
// are cut where it does.
func (o *orderer) layerApart(r [2]uint32) { o.layerApartWith(r, 0xff<<24) }

// layerApartWith is layerApart with the layer's CmdLayerEnd color c,
// reporting whether it drew r in a layer.
func (o *orderer) layerApartWith(r [2]uint32, color uint32) bool {
	l := o.out
	order := l.Order.Slice()
	first, last := -1, -1
	for k, run := range order {
		if run.Lo < r[1] && run.Hi > r[0] {
			if first < 0 {
				first = k
			}
			last = k
		}
	}
	if first < 0 {
		return false
	}
	// The layers that begin or end in it, as a rounded clip's around the
	// last box drawn in it, are in it whole: their records next to it are
	// too.
	ends, begins := 0, 0
	for _, run := range order[first : last+1] {
		for i := run.Lo; i < run.Hi; i++ {
			switch o.src[i].Kind {
			case CmdLayer:
				begins++
			case CmdLayerEnd:
				if begins > 0 {
					begins--
				} else {
					ends++
				}
			}
		}
	}
	for ; ends > 0 && first > 0 && o.layerRecord(order[first-1], CmdLayer); ends-- {
		first--
	}
	for ; begins > 0 && last+1 < len(order) && o.layerRecord(order[last+1], CmdLayerEnd); begins-- {
		last++
	}
	if ends > 0 || begins > 0 {
		return false
	}
	// Between them, only the records order adds for the layers in it.
	for _, run := range order[first+1 : max(first+1, last)] {
		if run.Lo < o.n0 && (run.Lo < r[0] || run.Hi > r[1]) {
			return false
		}
	}
	var runs []Run
	if head := order[first]; head.Lo < r[0] {
		runs = append(runs, Run{head.Lo, r[0]})
		order[first].Lo = r[0]
	}
	var after []Run
	if tail := order[last]; tail.Lo < o.n0 && tail.Hi > r[1] {
		after = append(after, Run{r[1], tail.Hi})
		order[last].Hi = r[1]
	}
	in := order[first : last+1]
	x0, y0, x1, y1 := o.runBounds(in)
	if x1 <= x0 || y1 <= y0 {
		return false
	}
	li := o.lone
	o.lone += 2
	c := &o.src[li]
	c.X, c.Y, c.W, c.H, c.Color = x0, y0, x1-x0, y1-y0, color
	end := *c
	end.Kind = CmdLayerEnd
	o.src[li+1] = end
	depth, deepest := 0, 0
	for k, run := range order[:last+1] {
		for i := run.Lo; i < run.Hi; i++ {
			switch o.src[i].Kind {
			case CmdLayer:
				depth++
				if k >= first {
					deepest = max(deepest, depth+1)
				}
			case CmdLayerEnd:
				depth--
			}
		}
		if k == first-1 {
			deepest = max(deepest, depth+1)
		}
	}
	l.Layers = max(l.Layers, deepest, 1)
	runs = append(runs, Run{li, li + 1})
	runs = append(runs, in...)
	runs = append(runs, Run{li + 1, li + 2})
	runs = append(runs, after...)
	rest := slices.Clone(order[last+1:])
	n := l.Order.Len()
	l.Order.Truncate(first)
	for _, run := range append(runs, rest...) {
		l.Order.Push(run)
	}
	// The fixed layers' runs, after these, moved.
	moved := int32(l.Order.Len() - n)
	fs := l.FixedLayers.Slice()
	for i := range fs {
		if fs[i].Lo > int32(last) {
			fs[i].Lo += moved
			fs[i].Hi += moved
		}
	}
	return true
}

// grayFixed draws the text of each box fixed in the viewport grayscale
// antialiased, as Chrome does, unless an opaque fill covers all the box
// draws, a rounded one as its rectangle does, and the largest drawn
// before each run of its text covers it, a rounded one as the rectangle
// Blink knows to be opaque in it: Chrome composites each in a layer of its
// own, and keeps LCD text only on what is opaque under it. Opacity over
// the box does not matter.
func (o *orderer) grayFixed(pins [][2]uint32) { o.grayInks(pins, nil, len(pins)) }

// grayInks is grayFixed for n layers, of which of[j] draws pins[j], or
// pins[j] layer j if of is nil.
func (o *orderer) grayInks(pins [][2]uint32, of []int, n int) {
	if len(pins) == 0 || o.out.GrayText {
		return
	}
	inkOf := func(j int) int {
		if of == nil {
			return j
		}
		return of[j]
	}
	type ink struct {
		x0, y0, x1, y1 int32
		opaque         [4]int32
		text           bool // its text is on the opaque fill
		cover          bool // a fill covers all it draws
		bleed          int  // the bleed layers open (see LayerBleed)
	}
	inks := make([]ink, n)
	for i := range inks {
		inks[i] = ink{x0: 1 << 30, y0: 1 << 30, x1: -1 << 30, y1: -1 << 30, text: true}
	}
	area := func(r [4]int32) int64 { return int64(max(r[2]-r[0], 0)) * int64(max(r[3]-r[1], 0)) }
	type cover struct {
		box int
		r   [4]int32
	}
	var covers []cover
	for _, r := range o.out.Order.Slice() {
		j, _ := slices.BinarySearchFunc(pins, r.Lo+1, func(p [2]uint32, v uint32) int { return cmp.Compare(p[1], v) })
		for ; j < len(pins) && pins[j][0] < r.Hi; j++ {
			p, k := pins[j], &inks[inkOf(j)]
			for i := max(r.Lo, p[0]); i < min(r.Hi, p[1]); i++ {
				c := &o.src[i]
				if c.Color&LayerBleed != 0 && c.Kind == CmdLayer {
					k.bleed++
				} else if c.Color&LayerBleed != 0 && c.Kind == CmdLayerEnd {
					k.bleed--
				}
				if !c.Draws() {
					continue
				}
				if c.Kind == CmdGlyphLCD || c.Kind == CmdGlyphLCDMask {
					t, q := o.textRect(i, c), k.opaque
					k.text = k.text && q[0] <= t[0] && q[1] <= t[1] && q[2] >= t[2] && q[3] >= t[3]
				}
				cx0, cy0, cx1, cy1 := c.X, c.Y, c.X+c.W, c.Y+c.H
				if c.Kind >= CmdGlyphLCD && c.Kind <= CmdGlyphGrayMask || c.Kind == CmdGlyph {
					// Not the pixel its antialiasing reaches past its outline.
					cx0, cy0, cx1, cy1 = cx0+1, cy0+1, cx1-1, cy1-1
				}
				if c.Clip != 0 {
					cl := o.clips.At(int(c.Clip - 1))
					cx0, cy0, cx1, cy1 = max(cx0, cl.X0), max(cy0, cl.Y0), min(cx1, cl.X1), min(cy1, cl.Y1)
				}
				k.x0, k.y0, k.x1, k.y1 = min(k.x0, cx0), min(k.y0, cy0), max(k.x1, cx1), max(k.y1, cy1)
				if k.bleed > 0 {
					// Blink paints in a bleed layer inside a rounded clip,
					// which ends what DrawingDisplayItem's
					// CalculateRectKnownToBeOpaqueForRecord looks at.
					continue
				}
				if q, ok := o.opaqueRect(c); ok && area(q) > area(k.opaque) {
					k.opaque = q
				}
				if o.fills(c) {
					covers = append(covers, cover{inkOf(j), [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}})
				}
			}
		}
	}
	for _, c := range covers {
		k := &inks[c.box]
		k.cover = k.cover || c.r[0] <= k.x0 && c.r[1] <= k.y0 && c.r[2] >= k.x1 && c.r[3] >= k.y1
	}
	for j, p := range pins {
		if k := &inks[inkOf(j)]; k.cover && k.text || k.x1 <= k.x0 {
			continue
		}
		for i := p[0]; i < p[1]; i++ {
			switch c := &o.src[i]; c.Kind {
			case CmdGlyphLCD:
				c.Kind = CmdGlyphGray
			case CmdGlyphLCDMask:
				c.Kind = CmdGlyphGrayMask
			}
		}
	}
}

// textRect is the rectangle Blink checks glyph command i, c, is on an
// opaque fill in: its ink, past which its antialiasing reaches a pixel,
// with the text's box from its pen, as tall as its font's ascent and
// descent from its baseline.
func (o *orderer) textRect(i uint32, c *Cmd) [4]int32 {
	r := [4]int32{c.X + 1, c.Y + 1, c.X + c.W - 1, c.Y + c.H - 1}
	ps := o.e.pens.Slice()
	if j, ok := slices.BinarySearchFunc(ps, i, func(p glyphPen, v uint32) int { return cmp.Compare(p.cmd, v) }); ok {
		// From the glyph's offset to its pen, as boxes drawn apart move
		// their commands, not their pens.
		p := &ps[j]
		_, sub := glyphAt(p.x, p.round)
		if m := o.e.glyph(int(p.face), p.g, p.size, sub, int(p.blur), int(p.syn)); int32(m.W) == c.W {
			r[0] = min(r[0], c.X-int32(m.Left))
			if f := o.e.fc.Face(int(p.face)); f != nil && f.UnitsPerEm > 0 {
				base := c.Y - int32(m.Top) - int32(math.Floor(float64(-p.gy)+0.5))
				asc := int32(math.Round(float64(f.Ascent * p.size / f.UnitsPerEm)))
				desc := int32(math.Round(float64(-f.Descent * p.size / f.UnitsPerEm)))
				r[1], r[3] = min(r[1], base-asc), max(r[3], base+desc)
			}
		}
	}
	return r
}

// opaqueRect is the rectangle c is known to draw opaque, as Blink finds
// it: the whole of what fills does, but of a rounded one the rectangle
// inset on each side by the most a corner there reaches times 1 - √2/2,
// where a corner's curve is the furthest in.
func (o *orderer) opaqueRect(c *Cmd) ([4]int32, bool) {
	if !o.fills(c) {
		return [4]int32{}, false
	}
	r := [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}
	if c.Kind != CmdShape {
		return r, true
	}
	rr := (*Shape)(o.mem.Ptr(c.Mask)).R
	if rr == ([4][2]float32{}) {
		return r, true
	}
	left, top := max(rr[0][0], rr[3][0]), max(rr[0][1], rr[1][1])
	right, bottom := max(rr[1][0], rr[2][0]), max(rr[3][1], rr[2][1])
	const scale = 1 - math.Sqrt2/2 + 1e-5
	q := [4]int32{ceil32(float32(r[0]) + float32(scale*left)), ceil32(float32(r[1]) + float32(scale*top)), floor32(float32(r[2]) - float32(scale*right)), floor32(float32(r[3]) - float32(scale*bottom))}
	return q, q[0] < q[2] && q[1] < q[3]
}

// fills reports whether c fills its rectangle with an opaque color, or a
// rounded rectangle in it, unclipped, or with an opaque gradient drawn
// whole over it.
func (o *orderer) fills(c *Cmd) bool {
	if c.Color>>24 != 0xff || c.Clip != 0 {
		return false
	}
	switch c.Kind {
	case CmdRect:
		return true
	case CmdShape:
		sh := (*Shape)(o.mem.Ptr(c.Mask))
		if sh.Hole != 0 || sh.FillImage != 0 {
			return false
		}
		if sh.Fill == 0 {
			return true
		}
		g := (*Gradient)(o.mem.Ptr(sh.Fill))
		return g.Opaque != 0 && g.Blend == 0 && sh.Repeated == 0 && sh.Lim[0] <= 0 && sh.Lim[1] <= 0 && sh.Lim[2] >= c.W && sh.Lim[3] >= c.H
	}
	return false
}

// pinned reports whether command i is one of a box fixed in the viewport.
func (o *orderer) pinned(i uint32) bool { return in(o.pins, i) >= 0 }

// apart reports whether command i is one of a box drawn apart: fixed in
// the viewport, or sticky in it.
func (o *orderer) apart(i uint32) bool {
	i = o.home(i)
	return o.pinned(i) || in(o.sticks, i) >= 0
}

// flatten lists in List.Flatten the box sticky in the viewport that
// sticks[j] is, if j is not -1: one painted under what is not apart.
func (o *orderer) flatten(j int) {
	if j < 0 {
		return
	}
	for _, k := range o.e.stickies.Slice() {
		if k.layer && k.c0 == o.sticks[j][0] {
			o.out.Flatten = pagemem.NewVec[dom.Ref](o.frame, 1)
			o.out.Flatten.Push(k.n)
			return
		}
	}
}

// home is the record of the box's backdrop CmdBackdrop i is of, if it is
// that of a box drawn apart, or i.
func (o *orderer) home(i uint32) uint32 {
	if j, ok := o.bdOf[i]; ok {
		return j
	}
	return i
}

// stuckDY is how far down the page command i is from where it is placed:
// a box sticky in the viewport drawn apart is placed from its origin.
func (o *orderer) stuckDY(i uint32) int32 {
	if j := in(o.sticks, i); j >= 0 {
		return o.out.Stickies.At(j).At[1]
	}
	return 0
}

// in is the index of the range of rs, in order, that holds i, or -1.
func in(rs [][2]uint32, i uint32) int {
	k, _ := slices.BinarySearchFunc(rs, i, func(r [2]uint32, i uint32) int { return cmp.Compare(r[1], i+1) })
	if k < len(rs) && rs[k][0] <= i {
		return k
	}
	return -1
}

// sortKids lists each group's children by phase, z-index and tree order.
func (o *orderer) sortKids(scratch *pagemem.Arena) {
	groups := o.groups
	ng := len(groups)
	kidsV := pagemem.MakeVec[uint32](scratch, ng-1)
	kids := kidsV.Slice()
	for i := range kids {
		kids[i] = uint32(i + 1)
	}
	slices.SortFunc(kids, func(a, b uint32) int {
		ga, gb := &groups[a], &groups[b]
		if c := cmp.Compare(ga.parent, gb.parent); c != 0 {
			return c
		}
		if c := cmp.Compare(ga.phase, gb.phase); c != 0 {
			return c
		}
		if c := cmp.Compare(ga.top, gb.top); c != 0 {
			return c
		}
		if c := cmp.Compare(ga.z, gb.z); c != 0 {
			return c
		}
		if c := o.treeOrder(ga, gb); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	kid0V := pagemem.MakeVec[uint32](scratch, ng+1)
	kid0 := kid0V.Slice()
	for _, k := range kids {
		kid0[groups[k].parent+1]++
	}
	for g := range ng {
		kid0[g+1] += kid0[g]
	}
	o.kids, o.kid0 = kids, kid0
}

// treeOrder compares the places of groups a and b in tree order: where
// their seqs are, those made in a deferral after its mark.
func (o *orderer) treeOrder(a, b *group) int {
	sa, ia, sb, ib := a.seq, a.in, b.seq, b.in
	if ia == ib {
		return cmp.Compare(sa, sb)
	}
	d := o.e.defers.Slice()
	depth := func(i uint32) int {
		n := 0
		for ; i != 0; i = d[i-1].in {
			n++
		}
		return n
	}
	da, db := depth(ia), depth(ib)
	inner := 0
	for ; da > db; da-- {
		sa, ia, inner = d[ia-1].mark, d[ia-1].in, 1
	}
	for ; db > da; db-- {
		sb, ib, inner = d[ib-1].mark, d[ib-1].in, -1
	}
	for ia != ib {
		sa, ia = d[ia-1].mark, d[ia-1].in
		sb, ib = d[ib-1].mark, d[ib-1].in
	}
	if c := cmp.Compare(sa, sb); c != 0 {
		return c
	}
	return inner
}

func (o *orderer) emit(g uint32, pos bool) {
	gr := o.groups[g]
	if gr.apart {
		gr.alpha = 255
	}
	if (gr.alpha == 0 || gr.apart && gr.calpha == 0) && g != 0 {
		if o.e.hits {
			o.boxesOnly(g)
		}
		return
	}
	if gr.backdrop != 0 {
		o.backdrop(&gr, pos)
	}
	if gr.xform == 0 || o.src[gr.xform-1].Mask == 0 {
		o.emitGroup(g, pos, gr.alpha)
		return
	}
	xlo, floor, xouter := o.xlo, o.floor, o.xouter
	from, d0, l0 := o.out.Order.Len(), o.defs.Len(), o.lifted.Len()
	o.xlo, o.floor, o.xouter = gr.seq, from, gr.xform
	o.emitGroup(g, pos, 255)
	o.xlo, o.floor, o.xouter = xlo, floor, xouter
	o.xform(gr.xform-1, from, uint32(gr.alpha), gr.fade(gr.alpha), gr.scaled, pos || gr.pos, d0, l0)
	if gr.blend != 0 && o.out.Order.Len() > from {
		o.blendAround(from, gr.blend)
	}
}

// blendAround puts the runs in Order from from in a layer restored in
// blend mode mode, around the layer of a transform or filter.
func (o *orderer) blendAround(from int, mode uint8) {
	l := o.out
	li := o.layer
	o.layer += 2
	n := l.Order.Len()
	l.Order.Push(Run{})
	order := l.Order.Slice()
	copy(order[from+1:], order[from:n])
	order[from] = Run{li, li + 1}
	depth, deepest := 0, 0
	for _, r := range order[from+1:] {
		for i := r.Lo; i < r.Hi; i++ {
			switch o.src[i].Kind {
			case CmdLayer:
				depth++
				deepest = max(deepest, depth)
			case CmdLayerEnd:
				depth--
			}
		}
	}
	l.Layers = max(l.Layers, o.depth+1+deepest)
	b := &o.src[li]
	*b = Cmd{Kind: CmdLayer}
	if x0, y0, x1, y1 := o.drawnBounds(order[from+1:], false); x1 > x0 && y1 > y0 {
		b.X, b.Y, b.W, b.H, b.Color = x0, y0, x1-x0, y1-y0, 255<<24|LayerBlend
	}
	end := *b
	end.Kind, end.Color = CmdLayerEnd, b.Color|uint32(mode)<<8
	if x0, y0, x1, y1 := o.inkBounds(order[from+1:]); x1 > x0 && y1 > y0 {
		b.X, b.Y, b.W, b.H = x0, y0, x1-x0, y1-y0
	}
	o.src[li+1] = end
	l.Order.Push(Run{li + 1, li + 2})
}

// grayInLayers draws the text in Order's saved layers grayscale
// antialiased, as cc saves them on a page that blends: without keeping
// LCD text (SaveLayerOp's HasEffectsPreventingLCDTextForSaveLayerAlpha).
func (o *orderer) grayInLayers() {
	var saved []bool
	in := 0
	for _, r := range o.out.Order.Slice() {
		for i := r.Lo; i < r.Hi; i++ {
			switch c := &o.src[i]; c.Kind {
			case CmdLayer:
				s := c.Color&LayerFold == 0 && (c.Mask == 0 || c.Color>>24 != 255 || c.Color&LayerBleed != 0)
				saved = append(saved, s)
				if s {
					in++
				}
			case CmdLayerEnd:
				if k := len(saved) - 1; k >= 0 {
					if saved[k] {
						in--
					}
					saved = saved[:k]
				}
			case CmdGlyphLCD:
				if in > 0 {
					c.Kind = CmdGlyphGray
				}
			case CmdGlyphLCDMask:
				if in > 0 {
					c.Kind = CmdGlyphGrayMask
				}
			}
		}
	}
}

// backdrop lists the CmdBackdrop of group gr, which paints before the
// group and outside its layers, with its opacity.
func (o *orderer) backdrop(gr *group, pos bool) {
	i := o.bd
	o.bd++
	c := &o.src[i]
	*c = o.src[gr.backdrop-1]
	c.Kind, c.Color = CmdBackdrop, uint32(gr.alpha)<<24
	if o.apart(gr.backdrop - 1) {
		if o.bdOf == nil {
			o.bdOf = map[uint32]uint32{}
		}
		o.bdOf[i] = gr.backdrop - 1
	}
	if c.Mask == 0 {
		c.W, c.H = 0, 0
		return
	}
	if !o.plain || pos {
		o.put(Run{i, i + 1}, pos || gr.pos)
	}
	if c.Draws() {
		o.out.Order.Push(Run{i, i + 1})
		o.out.Backdrops++
	}
}

// emitGroup lists group g's runs, with its child groups, in Order, inside
// a layer for its opacity alpha or its rounded clip.
// boxesOnly lists the CmdBox records of group g, which draws nothing
// (opacity: 0), and of the groups in it, in paint order: its boxes still
// take the mouse.
func (o *orderer) boxesOnly(g uint32) {
	kids := o.kids[o.kid0[g]:o.kid0[g+1]]
	k := 0
	for p := range uint8(nPhases) {
		key := int(g)*nPhases + int(p)
		segs := o.segs[o.start[key]:o.start[key+1]]
		var sg seg
		for {
			if sg.lo == sg.hi && len(segs) > 0 {
				sg, segs = segs[0], segs[1:]
			}
			kid := k < len(kids) && o.groups[kids[k]].phase == p
			if kid && (sg.lo == sg.hi || o.groups[kids[k]].seq <= sg.at) {
				o.boxesOnly(kids[k])
				k++
				continue
			}
			if sg.lo == sg.hi {
				break
			}
			part := Run{sg.lo, sg.hi}
			if kid && sg.at == sg.lo {
				part.Hi = min(part.Hi, o.groups[kids[k]].seq)
			}
			for i := part.Lo; i < part.Hi; i++ {
				if o.src[i].Kind != CmdBox {
					continue
				}
				if n := o.out.Order.Len(); n > o.floor && o.out.Order.At(n-1).Hi == i {
					o.out.Order.At(n - 1).Hi = i + 1
				} else {
					o.out.Order.Push(Run{i, i + 1})
				}
			}
			sg.lo = part.Hi
			sg.at = max(sg.at, sg.lo)
		}
	}
}

func (o *orderer) emitGroup(g uint32, pos bool, alpha uint8) {
	gr := o.groups[g]
	pos = pos || gr.pos
	layer := -1
	var li uint32
	// Chrome composites a box with a backdrop filter in a layer of its
	// own, drawn over what the filter draws.
	over := gr.backdrop != 0 && (gr.xform == 0 || o.src[gr.xform-1].Mask == 0)
	blend := gr.blend
	if gr.xform != 0 && o.src[gr.xform-1].Mask != 0 {
		blend = 0
	}
	if alpha < 255 || gr.mask != 0 || over || blend != 0 || gr.isolate {
		layer = o.out.Order.Len()
		li = o.layer
		o.layer += 2
		o.out.Order.Push(Run{li, li + 1})
		o.layers++
		o.depth++
		o.out.Layers = max(o.out.Layers, o.depth)
	}
	kids := o.kids[o.kid0[g]:o.kid0[g+1]]
	k := 0
	for p := range uint8(nPhases) {
		key := int(g)*nPhases + int(p)
		segs := o.segs[o.start[key]:o.start[key+1]]
		var sg seg
		for {
			if sg.lo == sg.hi && len(segs) > 0 {
				sg, segs = segs[0], segs[1:]
			}
			kid := k < len(kids) && o.groups[kids[k]].phase == p
			if kid && (sg.lo == sg.hi || o.groups[kids[k]].seq <= sg.at) {
				o.emit(kids[k], pos)
				k++
				continue
			}
			if sg.lo == sg.hi {
				break
			}
			part := Run{sg.lo, sg.hi}
			if kid && sg.at == sg.lo {
				part.Hi = min(part.Hi, o.groups[kids[k]].seq)
			}
			if !o.plain || pos {
				o.put(part, pos)
			}
			if n := o.out.Order.Len(); n > o.floor && o.out.Order.At(n-1).Hi == part.Lo {
				o.out.Order.At(n - 1).Hi = part.Hi
			} else {
				o.out.Order.Push(part)
			}
			sg.lo = part.Hi
			sg.at = max(sg.at, sg.lo)
		}
	}
	if layer >= 0 {
		o.depth--
		o.layers--
		x0, y0, x1, y1 := o.drawnBounds(o.out.Order.Slice()[layer+1:], false)
		if x1 <= x0 || y1 <= y0 {
			o.keepHits(layer)
			return
		}
		b := &o.src[li]
		b.X, b.Y, b.W, b.H, b.Color = x0, y0, x1-x0, y1-y0, uint32(alpha)<<24
		end := *b
		end.Kind = CmdLayerEnd
		if blend != 0 || gr.isolate {
			// Blink's effect for them is a layer cc saves, the blend's a
			// SaveLayerOp with the blend mode (PaintChunksToCcLayer's
			// StartEffect).
			if x0, y0, x1, y1 := o.inkBounds(o.out.Order.Slice()[layer+1:]); x1 > x0 && y1 > y0 {
				b.X, b.Y, b.W, b.H = x0, y0, x1-x0, y1-y0
			}
			b.Color |= LayerBlend
			end.Color |= LayerBlend | uint32(blend)<<8
			if alpha < 255 {
				if o.out.Folds.Cap() == 0 {
					o.out.Folds = pagemem.NewVec[Fold](o.frame, 4)
				}
				o.out.Folds.Push(Fold{li + 1, gr.fade(alpha)})
			}
		} else if gr.backdrop == 0 && gr.mask == 0 {
			runs := o.out.Order.Slice()[layer+1:]
			if gr.surface && !gr.comp {
				end.Color = uint32(gr.calpha)<<24 | LayerComposited | LayerSurface
			} else if lone, scaled := o.loneImage(runs); lone {
				end.Color |= LayerComposited
				if scaled {
					end.Color |= LayerScaled
				}
			} else if !o.clippedIn(runs, gr.seq) && o.foldImageXf(runs, gr.fade(alpha)) {
				b.Color |= LayerFold
				end.Color |= LayerFold
			} else if ops := o.layerOps(runs, x0, y0, gr.seq); ops != 0 {
				o.saveBounds(b, &end, runs)
				o.saveLayer(b, &end, ops, runs, [4]int32{b.X, b.Y, b.X + b.W, b.Y + b.H})
			} else if o.foldColor(runs, gr.fade(alpha)) {
				b.Color |= LayerFold
				end.Color |= LayerFold
			} else if o.loneGradient(runs) {
				b.Color |= LayerFold
				end.Color |= LayerFold
				if o.out.Folds.Cap() == 0 {
					o.out.Folds = pagemem.NewVec[Fold](o.frame, 4)
				}
				o.out.Folds.Push(Fold{li, gr.fade(alpha)})
			}
		}
		if gr.mask != 0 {
			if m := &o.src[gr.mask-1]; m.W > 0 && m.H > 0 {
				lm := (*LayerMask)(o.mem.Ptr(m.Mask))
				lm.Box = [4]float32{float32(m.X), float32(m.Y), float32(m.X + m.W), float32(m.Y + m.H)}
				if lm.Shape != 0 {
					o.e.clipCover(lm, m.X, m.Y, [4]int32{x0, y0, x1, y1}, o.xouter != 0, o.frame)
				}
				b.Mask, end.Mask = m.Mask, m.Mask
			}
		}
		o.src[li+1] = end
		if over {
			o.grayLayer(layer + 1)
		}
		o.out.Order.Push(Run{li + 1, li + 2})
	}
}

// keepHits drops the layer whose CmdLayer run is Order[k], which draws
// nothing, keeping of the runs in it the CmdBox and CmdXform records:
// Blink hit-tests the boxes in it, which take the mouse.
func (o *orderer) keepHits(k int) {
	n := o.out.Order.Len()
	if o.e.hits {
		for j := k + 1; j < n; j++ {
			r := *o.out.Order.At(j)
			for i := r.Lo; i < r.Hi; i++ {
				if c := o.src[i].Kind; c != CmdBox && c != CmdXform {
					continue
				}
				if m := o.out.Order.Len(); m > n && o.out.Order.At(m-1).Hi == i {
					o.out.Order.At(m - 1).Hi = i + 1
				} else {
					o.out.Order.Push(Run{i, i + 1})
				}
			}
		}
	}
	kept := o.out.Order.Slice()[n:]
	copy(o.out.Order.Slice()[k:], kept)
	o.out.Order.Truncate(k + len(kept))
}

// grayLayer draws the text of the runs of Order from k on grayscale
// antialiased but where it is on what they fill opaque: cc keeps LCD text
// in a layer only there.
func (o *orderer) grayLayer(k int) {
	var pins [][2]uint32
	for _, r := range o.out.Order.Slice()[k:] {
		pins = append(pins, [2]uint32{r.Lo, r.Hi})
	}
	slices.SortFunc(pins, func(a, b [2]uint32) int { return cmp.Compare(a[0], b[0]) })
	o.grayInks(pins, make([]int, len(pins)), 1)
}

// put cuts the commands of run r to their clips, in place: rectangles are
// cut exactly, glyphs and images keep a clip only if they cross its edge,
// and commands wholly outside are emptied, losing their clip too.
func (o *orderer) put(r Run, pos bool) {
	for i := r.Lo; i < r.Hi; i++ {
		if o.layers > 0 {
			if o.lclip.Cap() == 0 {
				o.lclip = pagemem.NewVec[uint32](o.e.scratch, len(o.src))
				o.lclip.Resize(len(o.src))
			}
			*o.lclip.At(int(i)) = o.src[i].Clip
		}
		if br := o.e.bandRunAt(o.src, i); br != nil && br.hi <= r.Hi {
			// The bands are one draw, of the whole mask, cut to its clip.
			whole := o.src[i]
			whole.X, whole.Y, whole.W, whole.H, whole.Clip = whole.X+br.box[0], whole.Y+br.box[1], br.box[2]-br.box[0], br.box[3]-br.box[1], br.raw
			br.gone = !o.cut(&whole)
			if br.clip = whole.Clip; !br.gone {
				o.extendBy(&whole, i, pos)
			}
		}
		d := &o.src[i]
		if d.Draws() && o.cut(d) {
			o.extendBy(d, i, pos)
		}
	}
}

// cut cuts command d to its clip, as put does, and reports whether any
// of it is left.
func (o *orderer) cut(d *Cmd) bool {
	if d.Clip != 0 && d.Clip-1 < o.xlo {
		d.Clip = 0
	}
	if d.Clip == 0 {
		return true
	}
	m := &o.src[d.Clip-1]
	cx0, cy0, cx1, cy1 := m.X, m.Y, m.X+m.W, m.Y+m.H
	x0, y0, x1, y1 := max(d.X, cx0), max(d.Y, cy0), min(d.X+d.W, cx1), min(d.Y+d.H, cy1)
	switch {
	case x1 <= x0 || y1 <= y0:
		d.W, d.H, d.Clip = 0, 0, 0
		return false
	case d.Kind == CmdRect && !o.e.runClip(o.src, d.Clip):
		d.X, d.Y, d.W, d.H, d.Clip = x0, y0, x1-x0, y1-y0, 0
	case x0 == d.X && y0 == d.Y && x1 == d.X+d.W && y1 == d.Y+d.H:
		d.Clip = 0
	default:
		if m.Mask == 0 {
			o.clips.Push(Clip{X0: cx0, Y0: cy0, X1: cx1, Y1: cy1})
			m.Mask = pagemem.Ref(o.clips.Len())
		}
		d.Clip = uint32(m.Mask)
	}
	return true
}

// extendBy adds put command d, src[i], to the page's extent if pos.
func (o *orderer) extendBy(d *Cmd, i uint32, pos bool) {
	// A transformed group's commands are in its layer's space: its
	// record adds the extent where its matrix puts them.
	if pos && o.xouter == 0 && d.Kind != CmdXform && !o.pinned(i) {
		bottom := d.Y + d.H
		if d.Clip != 0 {
			bottom = min(bottom, o.clips.At(int(d.Clip-1)).Y1)
		}
		o.extent = max(o.extent, bottom+o.stuckDY(i))
	}
}

// xform ends the transformed group whose cmdXform is src[ri]: its runs,
// listed in Order from from, move to Sub, its commands are moved to its
// layer's pixels, and the record becomes the CmdXform that draws the layer
// at opacity alpha, which rounds op. The groups waiting in it are defs
// from d0 on. fx is set if it has the effect of a box only scaled (see
// group.scaled).
func (o *orderer) xform(ri uint32, from int, alpha uint32, op float32, fx, pos bool, d0, l0 int) {
	defs := lowerDefs{o.defs.Slice()[d0:], o.defRuns.Slice()}
	o.defs.Truncate(d0)
	l := o.out
	rec := &o.src[ri]
	xf := (*Xform)(o.mem.Ptr(rec.Mask))
	xf.BoxAt = [2]int32{rec.X, rec.Y}
	if o.lifted.Len() > l0 {
		// The groups lifted out of it are in its space now.
		o.liftInto(xf, l0)
		if xf.Lift == 0 {
			clip := rec.Clip
			defer o.dropLifted(l0, clip, pos)
		}
	}
	runs := l.Order.Slice()[from:]
	x0, y0, x1, y1 := o.runBounds(runs)
	bw, bh := rec.W, rec.H
	if (xf.Backdrop != 0 || xf.MaskOp == MaskOpOut || xf.MaskOp == MaskOpIn) && bw > 0 && bh > 0 {
		// The backdrop draws over all the border box, as does a mask
		// image that clears what it does not cover.
		x0, y0, x1, y1 = min(x0, rec.X), min(y0, rec.Y), max(x1, rec.X+bw), max(y1, rec.Y+bh)
	}
	box := [4]float32{float32(rec.X), float32(rec.Y), float32(rec.X + bw), float32(rec.Y + bh)}
	rec.Kind, rec.W, rec.H = cmdMark, 0, 0
	// The matrix maps the border box from its top left, where the box
	// has ended up.
	m := recentred(xf.M, xf.BoxAt)
	bx, by := float32(rec.X), float32(rec.Y)
	inv, ok := invert6(m)
	proj := xf.Projective != 0
	low := float32(negInf)
	for _, x := range [2]int32{x0, x1} {
		for _, y := range [2]int32{y0, y1} {
			low = max(low, mul(m[1], float32(x))+mul(m[3], float32(y))+m[5])
		}
	}
	if (ok || proj) && xf.Hidden == 0 && (x1 <= x0 || y1 <= y0) && o.e.hits {
		// It draws nothing, but its boxes take the mouse where the
		// matrix puts them.
		if !o.plain || pos {
			for _, r := range runs {
				o.put(r, pos)
			}
		}
		return
	}
	if !ok && !proj || x1 <= x0 || y1 <= y0 || xf.Hidden != 0 {
		l.Order.Truncate(from)
		return
	}
	if !proj && xf.Filter == 0 && xf.Pattern == 0 && xf.MaskBy == 0 && xf.MaskKind == 0 && xf.Backdrop != 0 && bw > 0 && bh > 0 && o.backdropAlone(ri, from, m, inv, bw, bh, alpha, op, pos, defs) {
		return
	}
	if !proj && xf.Filter == 0 && xf.Backdrop == 0 && xf.Pattern == 0 && xf.MaskBy == 0 && xf.MaskKind == 0 && o.xouter != 0 && len(defs.defs) == 0 &&
		rec.Clip == o.src[o.xouter-1].Clip && o.e.canLower(o.src, runs, ri, m, o.clips.Slice(), defs) {
		// Chrome paints a transformed box inside another under both
		// matrices: the group waits for the one around it.
		lo := uint32(o.defRuns.Len())
		for _, r := range runs {
			o.defRuns.Push(r)
		}
		o.defs.Push(lowerDef{ri: ri, m: m, Lo: lo, Hi: uint32(o.defRuns.Len())})
		if !o.plain || pos {
			for _, r := range l.Order.Slice()[from:] {
				o.put(r, pos)
			}
		}
		if alpha < 255 || fx {
			o.effectLayer(from, alpha, op)
			li := l.Order.At(from).Lo
			for _, k := range [2]uint32{li, li + 1} {
				if c := &o.src[k]; c.W > 0 && c.H > 0 {
					x0, y0, x1, y1 := lowerBounds(&m, c)
					c.X, c.Y, c.W, c.H = int32(x0), int32(y0), int32(x1-x0), int32(y1-y0)
				}
			}
		}
		return
	}
	if rec.Clip != 0 && o.xouter == 0 {
		v := o.shown(rec.Clip)
		o.e.lowShown = &v
	}
	lowered := !proj && xf.Filter == 0 && xf.Backdrop == 0 && xf.Pattern == 0 && xf.MaskBy == 0 && xf.MaskKind == 0 && o.e.lowerXform(o.src, runs, ri, m, rec.Clip, o.clips.Slice(), defs, o.frame)
	o.e.lowShown = nil
	if lowered {
		if !o.plain || pos {
			for _, r := range runs {
				o.put(r, pos)
			}
		}
		if alpha < 255 || fx {
			o.effectLayer(from, alpha, op)
		}
		return
	}
	ox, oy := float32(x0), float32(y0)
	scaled := false
	if sx, sy, ok := o.rasterScale(xf, m); ok && !proj && o.e.lowerXform(o.src, runs, ri, [6]float32{sx, 0, 0, sy, -mul(sx, ox), -mul(sy, oy)}, 0, o.clips.Slice(), defs, o.frame) {
		scaled = true
		// Chrome rasterizes a transformed box's surface at the scale its
		// matrix draws it at, the lengths of the matrix's columns, from
		// the surface's top left, and resamples it through only what is
		// left of the matrix.
		x0, y0, x1, y1 = o.runBounds(runs)
		box = [4]float32{mul(sx, box[0]-ox), mul(sy, box[1]-oy), mul(sx, box[2]-ox), mul(sy, box[3]-oy)}
		if xf.Backdrop != 0 && bw > 0 && bh > 0 {
			x0, y0 = min(x0, int32(math.Floor(float64(box[0])))), min(y0, int32(math.Floor(float64(box[1]))))
			x1, y1 = max(x1, int32(math.Ceil(float64(box[2])))), max(y1, int32(math.Ceil(float64(box[3]))))
		}
		m = [6]float32{m[0] / sx, m[1] / sx, m[2] / sy, m[3] / sy, m[4] + mul(m[0], ox) + mul(m[2], oy), m[5] + mul(m[1], ox) + mul(m[3], oy)}
		inv, _ = invert6(m)
		for i := range xf.R {
			xf.R[i] = [2]float32{mul(sx, xf.R[i][0]), mul(sy, xf.R[i][1])}
		}
		xf.Filter = o.scaleFilters(xf.Filter, sx, sy)
		xf.Backdrop = o.scaleFilters(xf.Backdrop, sx, sy)
		if x1 <= x0 || y1 <= y0 {
			l.Order.Truncate(from)
			return
		}
	}
	var px, py float32
	if ps := xf.PScale; proj && (ps < 0.999 || ps > 1.001) && ps >= 1.0/16 && ps <= 4 && xf.Filter == 0 && xf.Backdrop == 0 && xf.Pattern == 0 && xf.MaskBy == 0 && xf.MaskKind == 0 &&
		o.e.lowerXform(o.src, runs, ri, [6]float32{ps, 0, 0, ps, -mul(ps, bx), -mul(ps, by)}, 0, o.clips.Slice(), defs, o.frame) {
		// Chrome rasterizes the layer from the border box's corner.
		scaled, px, py = true, bx, by
		x0, y0, x1, y1 = o.runBounds(runs)
		if x1 <= x0 || y1 <= y0 {
			l.Order.Truncate(from)
			return
		}
	}
	if proj {
		// A composited layer's text is grayscale.
		for _, r := range runs {
			for i := r.Lo; i < r.Hi; i++ {
				switch c := &o.src[i]; c.Kind {
				case CmdGlyphLCD:
					c.Kind = CmdGlyphGray
				case CmdGlyphLCDMask:
					c.Kind = CmdGlyphGrayMask
				}
			}
		}
	}
	if !scaled && len(defs.defs) > 0 {
		// The groups waiting in it go under their own matrices into its
		// layer, keeping the clips they were cut to when they waited.
		for _, d := range defs.defs {
			o.e.lowerXform(o.src, defs.runs[d.Lo:d.Hi], d.ri, d.m, keepClip, o.clips.Slice(), lowerDefs{}, o.frame)
		}
		x0, y0, x1, y1 = o.runBounds(runs)
		if xf.Backdrop != 0 && bw > 0 && bh > 0 {
			x0, y0, x1, y1 = min(x0, rec.X), min(y0, rec.Y), max(x1, rec.X+bw), max(y1, rec.Y+bh)
		}
	}
	if !scaled {
		// Drawn in its layer, the shapes lowering would fill again are
		// filled there.
		for _, r := range runs {
			for i := r.Lo; i < r.Hi; i++ {
				if br := o.e.bandRunAt(o.src, i); br != nil && br.hi <= r.Hi {
					if br.lazy {
						// Empty when put cut them, they take the clip it
						// cut their whole to.
						o.e.fillBands(o.src, br, o.frame)
						for k := br.lo; k < br.hi; k++ {
							o.src[k].Clip = br.clip
						}
					}
					i = br.hi - 1
				}
			}
		}
	}
	var pat *Pattern
	var tile [2]int32
	if xf.Pattern != 0 {
		// A pattern's layer is its tile, which paint repeats, drawn at
		// the corner of the box it covers, wherever that has moved to.
		pat = (*Pattern)(o.mem.Ptr(xf.Pattern))
		pat.move(rec.X-pat.X, rec.Y-pat.Y)
		tile = [2]int32{rec.X, rec.Y}
		x0, y0, x1, y1 = rec.X, rec.Y, rec.X+pat.TW, rec.Y+pat.TH
	}
	// The layer takes in what its filters spread its content to, and a
	// transparent ring a pixel wide around that lets paint sample next
	// to it without bounds checks.
	ops := style.Filters(o.mem, xf.Filter)
	corner := [2]int32{rec.X, rec.Y}
	if !scaled {
		v := filterVisual(o.mem, ops, [4]float32{0, 0, float32(bw), float32(bh)})
		if v[0] < v[2] && v[1] < v[3] {
			corner = [2]int32{rec.X + floor32(max(v[0], -maxFilterReach)), rec.Y + floor32(max(v[1], -maxFilterReach))}
		}
	}
	ol, ot, or, ob := FilterOutset(ops)
	x0, y0, x1, y1 = x0-ol, y0-ot, x1+or, y1+ob
	// An SVG filter draws over all its region, which its program now
	// measures from the layer's top left.
	for i := range ops {
		if ops[i].Kind == style.FilterSVG {
			f, _ := FilterPrims(o.mem, pagemem.Ref(ops[i].Color))
			r := f.Region
			x0, y0 = min(x0, rec.X+int32(math.Floor(float64(r[0])))), min(y0, rec.Y+int32(math.Floor(float64(r[1]))))
			x1, y1 = max(x1, rec.X+int32(math.Ceil(float64(r[2])))), max(y1, rec.Y+int32(math.Ceil(float64(r[3]))))
		}
	}
	x0, y0, x1, y1 = x0-1, y0-1, x1+1, y1+1
	for i := range ops {
		if ops[i].Kind == style.FilterSVG {
			f, prims := FilterPrims(o.mem, pagemem.Ref(ops[i].Color))
			dx, dy := float32(rec.X-x0), float32(rec.Y-y0)
			f.Region = [4]float32{f.Region[0] + dx, f.Region[1] + dy, f.Region[2] + dx, f.Region[3] + dy}
			f.Origin = [2]float32{f.Origin[0] + dx, f.Origin[1] + dy}
			for j := range prims {
				s := &prims[j].Sub
				*s = [4]float32{s[0] + dx, s[1] + dy, s[2] + dx, s[3] + dy}
			}
		}
	}
	if c := rec.Clip; c != 0 && !proj && len(ops) == 0 && xf.Backdrop == 0 && pat == nil && xf.MaskBy == 0 && xf.MaskKind == 0 && xf.Lift == 0 && o.xouter == 0 {
		// Only what the clips around it show of the layer is drawn,
		// and paint samples a pixel past that.
		v := o.shown(c)
		u0, u1 := float32(math.Inf(1)), float32(math.Inf(-1))
		w0, w1 := u0, u1
		for _, x := range [2]int32{v[0], v[2]} {
			for _, y := range [2]int32{v[1], v[3]} {
				u, w := mul(inv[0], float32(x))+mul(inv[2], float32(y))+inv[4], mul(inv[1], float32(x))+mul(inv[3], float32(y))+inv[5]
				u0, u1, w0, w1 = min(u0, u), max(u1, u), min(w0, w), max(w1, w)
			}
		}
		if v[0] < v[2] && v[1] < v[3] && u0 > -1<<30 && w0 > -1<<30 && u1 < 1<<30 && w1 < 1<<30 {
			x0, y0 = max(x0, floor32(u0)-2), max(y0, floor32(w0)-2)
			x1, y1 = max(min(x1, int32(math.Ceil(float64(u1)))+2), x0+1), max(min(y1, int32(math.Ceil(float64(w1)))+2), y0+1)
		}
	}
	w := min(x1-x0, MaxXformPixels)
	h := min(y1-y0, max(MaxXformPixels/w, 1))
	// The layer's pixel (0, 0) is at (x0, y0).
	inv[4] -= float32(x0)
	inv[5] -= float32(y0)
	lo := uint32(l.Sub.Len())
	clipBase := o.clips.Len()
	for _, r := range runs {
		if r.Lo <= ri && ri < r.Hi {
			if r.Lo < ri {
				l.Sub.Push(Run{r.Lo, ri})
			}
			if ri+1 < r.Hi {
				l.Sub.Push(Run{ri + 1, r.Hi})
			}
		} else {
			l.Sub.Push(r)
		}
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if !c.Draws() && c.Kind != CmdLayer && c.Kind != CmdLayerEnd {
				// A run of bands moves with its first command.
				if br := o.e.bandRunAt(o.src, i); br != nil {
					c.X -= x0
					c.Y -= y0
					if br.clip != 0 {
						br.clip = o.movedClip(br.clip, clipBase, x0, y0)
					}
				}
				continue
			}
			c.X -= x0
			c.Y -= y0
			if c.Clip != 0 {
				c.Clip = o.movedClip(c.Clip, clipBase, x0, y0)
			}
			switch {
			case c.Kind == CmdLayerEnd && c.Mask != 0 && c.Color&LayerSaved == 0:
				lm := (*LayerMask)(o.mem.Ptr(c.Mask))
				lm.Box[0] -= float32(x0)
				lm.Box[1] -= float32(y0)
				lm.Box[2] -= float32(x0)
				lm.Box[3] -= float32(y0)
				lm.CovRect = [4]int32{lm.CovRect[0] - x0, lm.CovRect[1] - y0, lm.CovRect[2] - x0, lm.CovRect[3] - y0}
			case c.Kind == CmdXform:
				in := (*Xform)(o.mem.Ptr(c.Mask))
				xf.Level = max(xf.Level, in.Level+1)
				in.Inv[4] += mul(in.Inv[0], float32(x0)) + mul(in.Inv[2], float32(y0))
				in.Inv[5] += mul(in.Inv[1], float32(x0)) + mul(in.Inv[3], float32(y0))
				if in.Pattern != 0 {
					(*Pattern)(o.mem.Ptr(in.Pattern)).move(-x0, -y0)
				}
				if in.Projective != 0 {
					for r := range 3 {
						in.PInv[3*r+2] += mul(in.PInv[3*r], float32(x0)) + mul(in.PInv[3*r+1], float32(y0))
					}
					in.CovRect = [4]int32{in.CovRect[0] - x0, in.CovRect[1] - y0, in.CovRect[2] - x0, in.CovRect[3] - y0}
				}
			}
		}
	}
	xf.Lo, xf.Hi, xf.W, xf.H, xf.Inv, xf.Alpha = lo, uint32(l.Sub.Len()), w, h, inv, alpha
	// Skia draws a pattern's tile from its own origin.
	xf.Org, xf.Corner, xf.Reach = [2]int32{x0 - tile[0], y0 - tile[1]}, corner, filterReach(o.mem, ops)
	if xf.Backdrop != 0 {
		ox, oy := float32(x0), float32(y0)
		xf.Box = [4]float32{box[0] - ox, box[1] - oy, box[2] - ox, box[3] - oy}
		l.Backdrops++
		o.e.backdropMask(xf, m, box)
	}
	l.Order.Truncate(from)
	// The layer's corners, transformed, bound what it draws.
	fx0, fy0, fx1, fy1 := float32(1e30), float32(1e30), float32(-1e30), float32(-1e30)
	for _, p := range [4][2]float32{{0, 0}, {float32(w), 0}, {0, float32(h)}, {float32(w), float32(h)}} {
		px, py := p[0]+float32(x0), p[1]+float32(y0)
		tx, ty := mul(m[0], px)+mul(m[2], py)+m[4], mul(m[1], px)+mul(m[3], py)+m[5]
		fx0, fy0, fx1, fy1 = min(fx0, tx), min(fy0, ty), max(fx1, tx), max(fy1, ty)
	}
	if proj && xf.Lift == 0 {
		var ok bool
		if fx0, fy0, fx1, fy1, ok = o.e.projectLayer(xf, rec.X, rec.Y, x0, y0, px, py, scaled); !ok {
			return
		}
	}
	if !(fx1-fx0 < 1<<24 && fy1-fy0 < 1<<24 && fx0 > -1<<24 && fy0 > -1<<24) {
		return
	}
	rec.Kind = CmdXform
	rec.X, rec.Y = int32(math.Floor(float64(fx0)))-1, int32(math.Floor(float64(fy0)))-1
	rec.W, rec.H = int32(math.Ceil(float64(fx1)))+1-rec.X, int32(math.Ceil(float64(fy1)))+1-rec.Y
	if pat != nil {
		rec.X, rec.Y, rec.W, rec.H = pat.X, pat.Y, pat.W, pat.H
	}
	l.Xforms.Push(rec.Mask)
	if xf.Lift != 0 {
		xf.LiftO, xf.LiftScaled = [2]float32{px, py}, 0
		if scaled {
			xf.LiftScaled = 1
		}
		o.lifted.Push(ri)
		return
	}
	if !o.plain || pos {
		o.put(Run{ri, ri + 1}, pos)
	}
	if pos && o.xouter == 0 && rec.Draws() && !o.pinned(ri) {
		bottom := rec.Y + rec.H
		if !proj {
			bottom = int32(math.Ceil(float64(low)))
		}
		if rec.Clip != 0 {
			bottom = min(bottom, o.clips.At(int(rec.Clip-1)).Y1)
		}
		o.extent = max(o.extent, bottom+o.stuckDY(ri))
	}
	if n := l.Order.Len(); n > o.floor && l.Order.At(n-1).Hi == ri {
		l.Order.At(n - 1).Hi = ri + 1
	} else {
		l.Order.Push(Run{ri, ri + 1})
	}
}

// liftInto multiplies the matrices of the groups lifted from l0 on, which
// share xf's 3D space, by xf's, from the canvas they are laid out on to
// the one xf is.
func (o *orderer) liftInto(xf *Xform, l0 int) {
	p := func(a, b float64) float64 { return float64(a * b) }
	var g [16]float64
	for i, v := range xf.Full {
		g[i] = float64(v)
	}
	bx, by := float64(xf.BoxAt[0]), float64(xf.BoxAt[1])
	for _, k := range o.lifted.Slice()[l0:] {
		in := (*Xform)(o.mem.Ptr(o.src[k].Mask))
		// T(-in) · T(xf) · G · T(-xf) · T(in) · in.Full
		dx, dy := float64(in.BoxAt[0])-bx, float64(in.BoxAt[1])-by
		m := g
		for r := range 4 {
			m[4*r+3] += p(m[4*r], dx) + p(m[4*r+1], dy)
		}
		for c := range 4 {
			m[c] -= p(dx, m[12+c])
			m[4+c] -= p(dy, m[12+c])
		}
		var f [16]float64
		for i, v := range in.Full {
			f[i] = float64(v)
		}
		f = style.Mul4(&m, f)
		for i, v := range f {
			in.Full[i] = float32(v)
		}
	}
}

// dropLifted draws the groups lifted from l0 on, now in the space of the
// group whose clip is clip, farthest first: each projected by its matrix
// unless it turns its back to the viewer and hides it.
func (o *orderer) dropLifted(l0 int, clip uint32, pos bool) {
	ks := o.lifted.Slice()[l0:]
	depth := func(k uint32) float32 {
		in := (*Xform)(o.mem.Ptr(o.src[k].Mask))
		f := &in.Full
		cx, cy := in.BoxWH[0]/2, in.BoxWH[1]/2
		return mul(f[8], cx) + mul(f[9], cy) + f[11]
	}
	slices.SortStableFunc(ks, func(a, b uint32) int { return cmp.Compare(depth(a), depth(b)) })
	l := o.out
	for _, k := range ks {
		rec := &o.src[k]
		in := (*Xform)(o.mem.Ptr(rec.Mask))
		var f [16]float64
		for i, v := range in.Full {
			f[i] = float64(v)
		}
		if in.HideBack != 0 && backVisible(&f) {
			rec.W, rec.H = 0, 0
			continue
		}
		for i, j := range [9]int{0, 1, 3, 4, 5, 7, 12, 13, 15} {
			in.Proj[i] = in.Full[j]
		}
		fx0, fy0, fx1, fy1, ok := o.e.projectLayer(in, in.BoxAt[0], in.BoxAt[1], in.Org[0], in.Org[1], in.LiftO[0], in.LiftO[1], in.LiftScaled != 0)
		if !ok || !(fx1-fx0 < 1<<24 && fy1-fy0 < 1<<24 && fx0 > -1<<24 && fy0 > -1<<24) {
			rec.W, rec.H = 0, 0
			continue
		}
		rec.X, rec.Y = int32(math.Floor(float64(fx0)))-1, int32(math.Floor(float64(fy0)))-1
		rec.W, rec.H = int32(math.Ceil(float64(fx1)))+1-rec.X, int32(math.Ceil(float64(fy1)))+1-rec.Y
		rec.Clip = clip
		if !o.plain || pos {
			o.put(Run{k, k + 1}, pos)
		}
		l.Order.Push(Run{k, k + 1})
	}
	o.lifted.Truncate(l0)
}

// runBounds is the pixels the commands of runs draw, as clipped.
func (o *orderer) runBounds(runs []Run) (x0, y0, x1, y1 int32) { return o.bounds(runs, false) }

// ordered is the parts of Order's runs within commands [r[0], r[1]): the
// commands there that draw, their clips found.
func (o *orderer) ordered(r [2]uint32) []Run {
	var runs []Run
	for _, run := range o.out.Order.Slice() {
		if lo, hi := max(run.Lo, r[0]), min(run.Hi, r[1]); lo < hi {
			runs = append(runs, Run{lo, hi})
		}
	}
	return runs
}

// bounds is runBounds, without the pixel a glyph's antialiasing reaches
// past its outline if ink.
func (o *orderer) bounds(runs []Run, ink bool) (x0, y0, x1, y1 int32) {
	x0, y0, x1, y1 = 1<<30, 1<<30, -1<<30, -1<<30
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if whole, last, ok := o.e.bandAt(o.src, i, r.Hi); ok {
				c, i = &whole, last
			}
			if c.Kind == CmdLayerEnd || !c.Draws() || shapeColumn(o.src, int(i)) {
				continue
			}
			cx0, cy0, cx1, cy1 := c.X, c.Y, c.X+c.W, c.Y+c.H
			if ink && (c.Kind >= CmdGlyphLCD && c.Kind <= CmdGlyphGrayMask || c.Kind == CmdGlyph) {
				cx0, cy0, cx1, cy1 = cx0+1, cy0+1, cx1-1, cy1-1
			}
			if c.Clip != 0 {
				k := o.clips.At(int(c.Clip - 1))
				cx0, cy0, cx1, cy1 = max(cx0, k.X0), max(cy0, k.Y0), min(cx1, k.X1), min(cy1, k.Y1)
			}
			x0, y0, x1, y1 = min(x0, cx0), min(y0, cy0), max(x1, cx1), max(y1, cy1)
		}
	}
	return x0, y0, x1, y1
}

// shown is the rectangle clip record src[c-1] and those it is in leave
// to be seen.
func (o *orderer) shown(c uint32) [4]int32 {
	v := [4]int32{-1 << 30, -1 << 30, 1 << 30, 1 << 30}
	for ; c != 0; c = o.src[c-1].Color {
		r := &o.src[c-1]
		v = [4]int32{max(v[0], r.X), max(v[1], r.Y), min(v[2], r.X+r.W), min(v[3], r.Y+r.H)}
	}
	return v
}

// rasterScale is the scale Chrome rasterizes the surface of transformed
// group xf at under matrix m, the lengths of m's columns, if it is not 1
// and the group's layer can be drawn at it: it holds no pattern or SVG
// filter, and blurs only if the scale is even.
func (o *orderer) rasterScale(xf *Xform, m [6]float32) (sx, sy float32, ok bool) {
	sx = float32(math.Hypot(float64(m[0]), float64(m[1])))
	sy = float32(math.Hypot(float64(m[2]), float64(m[3])))
	if xf.Pattern != 0 || xf.MaskBy != 0 || xf.MaskKind != 0 || math.Abs(float64(sx-1)) < 1e-3 && math.Abs(float64(sy-1)) < 1e-3 || !(sx >= 1.0/16 && sx <= 4 && sy >= 1.0/16 && sy <= 4) {
		return 0, 0, false
	}
	even := math.Abs(float64(sx-sy)) < 1e-3*float64(sx)
	for _, ref := range [2]pagemem.Ref{xf.Filter, xf.Backdrop} {
		for _, op := range style.Filters(o.mem, ref) {
			switch op.Kind {
			case style.FilterURL, style.FilterSVG:
				return 0, 0, false
			case style.FilterBlur, style.FilterDropShadow:
				if !even {
					return 0, 0, false
				}
			}
		}
	}
	return sx, sy, true
}

// scaleFilters is filter list ref copied with its blurs and shadows
// scaled by (sx, sy).
func (o *orderer) scaleFilters(ref pagemem.Ref, sx, sy float32) pagemem.Ref {
	ops := style.Filters(o.mem, ref)
	if len(ops) == 0 {
		return ref
	}
	size := uint32(unsafe.Sizeof(style.FilterOp{}))
	out := o.frame.Alloc(4+uint32(len(ops))*size, 4)
	o.mem.SetU32(out, uint32(len(ops)))
	list := unsafe.Slice((*style.FilterOp)(o.mem.Ptr(out+4)), len(ops))
	copy(list, ops)
	for i := range list {
		if k := list[i].Kind; k == style.FilterBlur || k == style.FilterDropShadow {
			list[i].A, list[i].X, list[i].Y = mul(sx, list[i].A), mul(sx, list[i].X), mul(sy, list[i].Y)
		}
	}
	return out
}

// backdropAlone draws the backdrop of transformed group src[ri], whose
// border box is bw×bh, apart from its content, which is lowered under
// matrix m, when m only scales and moves and Chrome filters that backdrop
// in the canvas's pixels: Chrome rasterizes the box's surface at the
// matrix's scale and only moves it into place, as it draws transformed
// content without a backdrop. The record becomes a CmdXform whose layer
// is empty, before the content's runs.
func (o *orderer) backdropAlone(ri uint32, from int, m, inv [6]float32, bw, bh int32, alpha uint32, op float32, pos bool, defs lowerDefs) bool {
	if m[1] != 0 || m[2] != 0 {
		return false
	}
	l := o.out
	rec := &o.src[ri]
	xf := (*Xform)(o.mem.Ptr(rec.Mask))
	bx, by := float32(rec.X), float32(rec.Y)
	o.e.backdropMask(xf, m, [4]float32{bx, by, bx + float32(bw), by + float32(bh)})
	if xf.BdMask == 0 {
		if m[1] != 0 || m[2] != 0 || m[0] != m[3] || !(m[0] > 0) {
			return false
		}
		ops := style.Filters(o.mem, xf.Backdrop)
		for i := range ops {
			if ops[i].Kind == style.FilterURL || ops[i].Kind == style.FilterSVG {
				return false
			}
		}
	}
	if !o.e.lowerXform(o.src, l.Order.Slice()[from:], ri, m, rec.Clip, o.clips.Slice(), defs, o.frame) {
		xf.BdMask = 0
		return false
	}
	fx0, fy0, fx1, fy1 := float32(1e30), float32(1e30), float32(-1e30), float32(-1e30)
	for _, p := range [4][2]float32{{bx, by}, {bx + float32(bw), by}, {bx, by + float32(bh)}, {bx + float32(bw), by + float32(bh)}} {
		tx, ty := mul(m[0], p[0])+mul(m[2], p[1])+m[4], mul(m[1], p[0])+mul(m[3], p[1])+m[5]
		fx0, fy0, fx1, fy1 = min(fx0, tx), min(fy0, ty), max(fx1, tx), max(fy1, ty)
	}
	inv[4] -= bx
	inv[5] -= by
	n := uint32(l.Sub.Len())
	xf.Lo, xf.Hi, xf.W, xf.H, xf.Inv, xf.Alpha = n, n, 2, 2, inv, alpha
	xf.Box = [4]float32{0, 0, float32(bw), float32(bh)}
	l.Backdrops++
	rec.Kind = CmdXform
	rec.X, rec.Y = int32(math.Floor(float64(fx0)))-1, int32(math.Floor(float64(fy0)))-1
	rec.W, rec.H = int32(math.Ceil(float64(fx1)))+1-rec.X, int32(math.Ceil(float64(fy1)))+1-rec.Y
	l.Xforms.Push(rec.Mask)
	// The record leaves the run it is in, if any, and goes first.
	n0 := l.Order.Len()
	for k := from; k < n0; k++ {
		r := l.Order.At(k)
		if r.Lo <= ri && ri < r.Hi {
			hi := r.Hi
			r.Hi = ri
			l.Order.Push(Run{})
			order := l.Order.Slice()
			copy(order[k+2:], order[k+1:])
			order[k+1] = Run{ri + 1, hi}
			break
		}
	}
	l.Order.Push(Run{})
	order := l.Order.Slice()
	copy(order[from+1:], order[from:])
	order[from] = Run{ri, ri + 1}
	if !o.plain || pos {
		for _, r := range order[from:] {
			o.put(r, pos)
		}
	}
	if alpha < 255 {
		o.layerAround(from+1, alpha, op)
	}
	return true
}

// effectLayer is layerAround for the effect of a box, which cc drops when
// its opacity is 1 unless it saves it.
func (o *orderer) effectLayer(from int, alpha uint32, op float32) {
	o.layerAround(from, alpha, op)
	li := o.out.Order.At(from).Lo
	if alpha == 255 && o.src[li].Color&LayerSaved == 0 {
		o.src[li].Color |= LayerFold
		o.src[li+1].Color |= LayerFold
	}
}

// layerAround puts the runs in Order from from in an opacity layer of
// alpha, which rounds op: the pair its group set aside, which its
// transform left unused.
func (o *orderer) layerAround(from int, alpha uint32, op float32) {
	l := o.out
	li := o.layer
	o.layer += 2
	n := l.Order.Len()
	l.Order.Push(Run{})
	order := l.Order.Slice()
	copy(order[from+1:], order[from:n])
	order[from] = Run{li, li + 1}
	// The layers inside go a level deeper.
	depth, deepest := 0, 0
	for _, r := range order[from+1:] {
		for i := r.Lo; i < r.Hi; i++ {
			switch o.src[i].Kind {
			case CmdLayer:
				depth++
				deepest = max(deepest, depth)
			case CmdLayerEnd:
				depth--
			}
		}
	}
	x0, y0, x1, y1 := o.drawnBounds(order[from+1:], false)
	l.Layers = max(l.Layers, o.depth+1+deepest)
	b := &o.src[li]
	*b = Cmd{Kind: CmdLayer}
	if x1 > x0 && y1 > y0 {
		b.X, b.Y, b.W, b.H, b.Color = x0, y0, x1-x0, y1-y0, alpha<<24
	}
	end := *b
	end.Kind = CmdLayerEnd
	if x1 > x0 && y1 > y0 {
		if lone, scaled := o.loneImage(order[from+1:]); lone {
			end.Color |= LayerComposited
			if scaled {
				end.Color |= LayerScaled
			}
		} else if o.foldImageXf(order[from+1:], op) {
			b.Color |= LayerFold
			end.Color |= LayerFold
		} else if ops := o.layerOps(order[from+1:], x0, y0, ^uint32(0)); ops != 0 {
			o.saveBounds(b, &end, order[from+1:])
			o.saveLayer(b, &end, ops, order[from+1:], [4]int32{b.X, b.Y, b.X + b.W, b.Y + b.H})
		} else if o.foldColor(order[from+1:], op) {
			b.Color |= LayerFold
			end.Color |= LayerFold
		}
	}
	o.src[li+1] = end
	l.Order.Push(Run{li + 1, li + 2})
}

// drawnBounds is the box the commands of runs that draw cover, within
// their clips; but for the columns just outside shapes if visual, as
// Blink bounds what it draws by its boxes.
func (o *orderer) drawnBounds(runs []Run, visual bool) (x0, y0, x1, y1 int32) {
	x0, y0, x1, y1 = 1<<30, 1<<30, -1<<30, -1<<30
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if whole, last, ok := o.e.bandAt(o.src, i, r.Hi); ok {
				c, i = &whole, last
			}
			if c.Kind == CmdLayerEnd || !c.Draws() || visual && shapeColumn(o.src, int(i)) {
				continue
			}
			cx0, cy0, cx1, cy1 := c.X, c.Y, c.X+c.W, c.Y+c.H
			if c.Clip != 0 {
				k := o.clips.At(int(c.Clip - 1))
				cx0, cy0, cx1, cy1 = max(cx0, k.X0), max(cy0, k.Y0), min(cx1, k.X1), min(cy1, k.Y1)
			}
			x0, y0, x1, y1 = min(x0, cx0), min(y0, cy0), max(x1, cx1), max(y1, cy1)
		}
	}
	return
}

// inkBounds is drawnBounds for the layer of an effect Blink bounds by
// what its chunks draw: glyphs by their ink, not the pixel round it their
// masks hold.
func (o *orderer) inkBounds(runs []Run) (x0, y0, x1, y1 int32) {
	x0, y0, x1, y1 = 1<<30, 1<<30, -1<<30, -1<<30
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			if whole, last, ok := o.e.bandAt(o.src, i, r.Hi); ok {
				c, i = &whole, last
			}
			if c.Kind == CmdLayerEnd || !c.Draws() {
				continue
			}
			cx0, cy0, cx1, cy1 := c.X, c.Y, c.X+c.W, c.Y+c.H
			if c.Kind >= CmdGlyphLCD && c.Kind <= CmdGlyphGrayMask || c.Kind == CmdGlyph {
				cx0, cy0, cx1, cy1 = cx0+1, cy0+1, cx1-1, cy1-1
			}
			if c.Clip != 0 {
				k := o.clips.At(int(c.Clip - 1))
				cx0, cy0, cx1, cy1 = max(cx0, k.X0), max(cy0, k.Y0), min(cx1, k.X1), min(cy1, k.Y1)
			}
			x0, y0, x1, y1 = min(x0, cx0), min(y0, cy0), max(x1, cx1), max(y1, cy1)
		}
	}
	return
}

// saveBounds bounds layer b, which end ends, drawing runs, as Skia saves
// it: by the boxes drawn, cutting off the columns just outside shapes at
// its sides.
func (o *orderer) saveBounds(b, end *Cmd, runs []Run) {
	if x0, y0, x1, y1 := o.drawnBounds(runs, true); x1 > x0 && y1 > y0 {
		b.X, b.Y, b.W, b.H = x0, y0, x1-x0, y1-y0
		end.X, end.Y, end.W, end.H = b.X, b.Y, b.W, b.H
	}
}

// saveLayer marks layer b, which end ends, x0, y0, x1, y1 drawing runs,
// as one Chrome may save, with its LayerOps ops, its clips filled from
// its corner: one it starts as a copy of what is under it if
// initLayers, but for a box fixed or sticky in the viewport, which Chrome
// draws in a layer of its own.
func (o *orderer) saveLayer(b, end *Cmd, ops pagemem.Ref, runs []Run, layer [4]int32) {
	b.Color |= LayerSaved
	end.Color |= LayerSaved
	end.Mask = ops
	apart := false
	for _, r := range runs {
		if r.Lo < o.n0 {
			apart = o.apart(r.Lo)
			break
		}
	}
	if !apart && o.initLayers() {
		b.Color |= LayerInit
		end.Color |= LayerInit
	}
	o.saveClips(runs, layer)
}

// initLayers reports whether cc saves the page's opacity layers keeping
// its LCD text, starting each as a copy of what is under it: the page
// draws text, and no filter or mask, which Blink draws in a layer of
// another kind.
func (o *orderer) initLayers() bool {
	if o.init == 0 {
		o.init = 1
		text := false
		for i := range o.src {
			switch c := &o.src[i]; c.Kind {
			case CmdGlyph, CmdGlyphLCD, CmdGlyphLCDMask, CmdGlyphGray, CmdGlyphGrayMask, CmdGlyphColor:
				text = true
			case CmdXform, cmdXform:
				if c.Mask == 0 {
					continue
				}
				if x := (*Xform)(o.mem.Ptr(c.Mask)); x.Filter != 0 || x.MaskBy != 0 {
					return false
				}
			}
		}
		if text {
			o.init = 2
		}
	}
	return o.init == 2
}

// saveClips has the images that runs draw through clips, in a layer x0,
// y0, x1, y1 Skia saves wherever they are, fill their clips from the
// layer's corner, as Skia fills them in the layer's bitmap.
func (o *orderer) saveClips(runs []Run, layer [4]int32) {
	depth := 0
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			switch c.Kind {
			case CmdLayer:
				depth++
			case CmdLayerEnd:
				depth--
			default:
				if depth == 0 && c.Draws() && o.clippedImage(c) {
					o.e.saveClip(c, layer)
				} else if depth == 0 && c.Kind == CmdShape && (c.X <= layer[0] || c.X+c.W >= layer[2]) {
					o.e.saveShape(o.src, int(i), layer)
				}
			}
		}
	}
}

// clippedImage reports whether c draws an image through a rounded box as
// a clip.
func (o *orderer) clippedImage(c *Cmd) bool {
	switch c.Kind {
	case CmdShape:
		return clipRRect((*Shape)(o.mem.Ptr(c.Mask)))
	case CmdImageXf:
		return (*ImageXf)(o.mem.Ptr(c.Mask)).Clip
	}
	return false
}

// clippedAt reports whether command i of a group starting at stream
// index seq was drawn through a clip opened in the group, whose save and
// clip cc plays between the layer's and the draw, keeping it from folding
// the layer's opacity into the draw.
func (o *orderer) clippedAt(i, seq uint32) bool {
	return int(i) < o.lclip.Len() && *o.lclip.At(int(i)) > seq
}

// clippedIn reports whether a command of runs, of a group starting at
// stream index seq, is clippedAt.
func (o *orderer) clippedIn(runs []Run, seq uint32) bool {
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			if o.clippedAt(i, seq) {
				return true
			}
		}
	}
	return false
}

// layerOps is the LayerOps of a layer from corner (x0, y0) drawing the
// commands of runs, of a group starting at stream index seq, which Chrome
// may save, or 0 if it draws them as one draw with the layer's opacity,
// or its compositor draws them, filtering what is under them. A layer
// inside counts as two draws, as do an image drawn through a clip and a
// draw clippedAt, as cc folds the opacity only into a draw right after
// the layer is saved, and a line of glyphs of one color, which it never
// folds it into.
func (o *orderer) layerOps(runs []Run, x0, y0 int32, seq uint32) pagemem.Ref {
	ops := pagemem.NewVec[[4]int32](o.e.scratch, 8)
	depth, text := 0, uint32(0)
	glyphs := false
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &o.src[i]
			glyph := false
			switch c.Kind {
			case CmdBackdrop:
				return 0
			case CmdLayer:
				if depth == 0 && c.Draws() {
					b := o.drawBox(c)
					ops.Push(b)
					ops.Push(b)
				}
				depth++
				glyphs = false
				continue
			case CmdLayerEnd:
				depth--
				continue
			case CmdGlyph, CmdGlyphLCD, CmdGlyphLCDMask, CmdGlyphGray, CmdGlyphGrayMask, CmdGlyphColor:
				glyph = true
			}
			if whole, last, ok := o.e.bandAt(o.src, i, r.Hi); ok && depth == 0 {
				if whole.Draws() {
					b := o.drawBox(&whole)
					ops.Push(b)
					if o.clippedAt(i, seq) {
						ops.Push(b)
					}
					glyphs = false
				}
				i = last
				continue
			}
			if depth > 0 || !c.Draws() {
				continue
			}
			b := o.drawBox(c)
			if shapeColumn(o.src, int(i)) && ops.Len() > 0 {
				k := ops.At(ops.Len() - 1)
				*k = [4]int32{min(k[0], b[0]), min(k[1], b[1]), max(k[2], b[2]), max(k[3], b[3])}
				continue
			}
			if c.Kind == CmdRect && o.borderFrame(i, r.Hi) {
				b[2], b[3] = max(b[2], o.drawBox(&o.src[i+3])[2]), max(b[3], o.drawBox(&o.src[i+1])[3])
				ops.Push(b)
				glyphs = false
				i += 3
				continue
			}
			if as := o.e.alphaSidesAt(o.src, i); c.Kind == CmdRect && as != nil && as.hi <= r.Hi {
				for j := i + 1; j < as.hi; j++ {
					if k := o.drawBox(&o.src[j]); k[2] > k[0] && k[3] > k[1] {
						b = [4]int32{min(b[0], k[0]), min(b[1], k[1]), max(b[2], k[2]), max(b[3], k[3])}
					}
				}
				ops.Push(b)
				glyphs = false
				i = as.hi - 1
				continue
			}
			if glyph && glyphs && c.Color == text {
				k := ops.At(ops.Len() - 1)
				*k = [4]int32{min(k[0], b[0]), min(k[1], b[1]), max(k[2], b[2]), max(k[3], b[3])}
				*ops.At(ops.Len() - 2) = *k
				continue
			}
			glyphs, text = glyph, c.Color
			ops.Push(b)
			if glyph || o.clippedImage(c) || o.clippedAt(i, seq) {
				ops.Push(b)
			}
		}
	}
	if ops.Len() < 2 {
		return 0
	}
	ref := o.frame.Alloc(uint32(4+16*ops.Len()), 4)
	*(*uint32)(o.mem.Ptr(ref)) = uint32(ops.Len())
	rects := LayerOpRects(o.mem, ref)
	for k, b := range ops.Slice() {
		rects[k] = [4]int32{b[0] - x0, b[1] - y0, b[2] - x0, b[3] - y0}
	}
	return ref
}

// borderFrame reports whether commands i to i+3, before hi, are the top,
// bottom, left and right sides of a border all of one color, which Blink
// draws as one rectangle stroked.
func (o *orderer) borderFrame(i, hi uint32) bool {
	return borderFrame(o.src, i, hi)
}

// borderFrame reports whether src[i:i+4], before hi, are the top, bottom,
// left and right sides of a border of one color.
func borderFrame(src []Cmd, i, hi uint32) bool {
	if i+4 > hi {
		return false
	}
	t, b, l, r := &src[i], &src[i+1], &src[i+2], &src[i+3]
	for _, c := range []*Cmd{b, l, r} {
		if c.Kind != CmdRect || c.Color != t.Color || c.Clip != t.Clip {
			return false
		}
	}
	return b.X == t.X && b.W == t.W && b.Y >= t.Y+t.H && l.X == t.X && l.Y == t.Y+t.H && l.Y+l.H == b.Y &&
		r.Y == l.Y && r.H == l.H && r.X+r.W == t.X+t.W && r.X >= l.X+l.W
}

// drawBox is the rectangle command c draws in, cut to its clip.
func (o *orderer) drawBox(c *Cmd) [4]int32 {
	b := [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}
	if c.Clip != 0 {
		k := o.clips.At(int(c.Clip - 1))
		b = [4]int32{max(b[0], k.X0), max(b[1], k.Y0), min(b[2], k.X1), min(b[3], k.Y1)}
	}
	return b
}

// movedClip is the clip, among those from clipBase on, that is clip k
// moved by (-dx, -dy), added if it isn't there yet.
func (o *orderer) movedClip(k uint32, clipBase int, dx, dy int32) uint32 {
	c := *o.clips.At(int(k - 1))
	c.X0, c.Y0, c.X1, c.Y1 = c.X0-dx, c.Y0-dy, c.X1-dx, c.Y1-dy
	for i := clipBase; i < o.clips.Len(); i++ {
		if *o.clips.At(i) == c {
			return uint32(i + 1)
		}
	}
	o.clips.Push(c)
	return uint32(o.clips.Len())
}

// invert6 is affine matrix m's inverse, ok unless m flattens the plane.
func invert6(m [6]float32) ([6]float32, bool) {
	a, b, c, d, e, f := float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3]), float64(m[4]), float64(m[5])
	det := mul64(a, d) - mul64(b, c)
	if !(math.Abs(det) > 1e-9) {
		return [6]float32{}, false
	}
	return [6]float32{
		float32(d / det), float32(-b / det), float32(-c / det), float32(a / det),
		float32((mul64(c, f) - mul64(d, e)) / det), float32((mul64(b, e) - mul64(a, f)) / det),
	}, true
}

// maxFilterReach bounds how far filters spread a layer's content, in px.
const maxFilterReach = 1 << 12

// FilterOutset is how far filters spread content left, up, right and down:
// three standard deviations of each blur, and a drop shadow's offset too.
func FilterOutset(ops []style.FilterOp) (l, t, r, b int32) {
	px := func(v float32) int32 {
		return int32(math.Ceil(float64(min(max(v, -maxFilterReach), maxFilterReach))))
	}
	for _, op := range ops {
		s := px(3 * op.A)
		switch op.Kind {
		case style.FilterBlur:
			l, t, r, b = l+s, t+s, r+s, b+s
		case style.FilterDropShadow:
			dx, dy := px(op.X), px(op.Y)
			l, t = max(l, l+s-dx), max(t, t+s-dy)
			r, b = max(r, r+s+dx), max(b, b+s+dy)
		}
		l, t, r, b = min(l, maxFilterReach), min(t, maxFilterReach), min(r, maxFilterReach), min(b, maxFilterReach)
	}
	return l, t, r, b
}
