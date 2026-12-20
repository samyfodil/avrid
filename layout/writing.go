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

// A box whose writing mode sets its lines across its parent's is laid out
// as horizontal text, with every style in it turned so that its sides and
// sizes are the logical ones, and drawn turned back into place: Chrome's
// vertical text is the same box laid out horizontally and rotated, its
// glyphs on their side.

// turnOf is how content laid out horizontally turns to be in writing mode
// wm: clockwise for the vertical modes (vertical-lr's lines stack right to
// left here, as vertical-rl's do), counterclockwise for sideways-lr.
func turnOf(wm uint8) uint8 {
	switch wm & style.WritingMode {
	case style.WritingHorizontal:
		return 0
	case style.WritingSidewaysLR:
		return style.TurnCCW
	}
	return style.TurnCW
}

// rotEntry maps a style, turned by turn, to its turned copy.
type rotEntry struct {
	from, to pagemem.Ref
	turn     uint8
}

// orthogonal reports whether element n, of style s in the current frame,
// sets its lines across those of the frame.
// A replaced element has no lines: it stands upright in vertical text.
func (e *engine) orthogonal(n dom.Ref, s *style.Style) bool {
	if !e.isElement(n) || n == e.turnRoot || s.Display == style.DisplayContents || s.Display == style.DisplayNone {
		return false
	}
	if e.isReplaced(n) {
		return e.turn != 0
	}
	return s.Display != style.DisplayInline && (e.writing(n, s)&style.WritingMode != 0) != (e.turn != 0)
}

// writing is the writing mode element n, of style s, lays its lines out
// in.
func (e *engine) writing(n dom.Ref, s *style.Style) uint8 {
	switch {
	case n == e.root:
		return e.rootWM
	case e.isReplaced(n):
		return style.WritingHorizontal
	}
	return s.Writing
}

// turned is style r as the current frame lays it out.
func (e *engine) turned(r pagemem.Ref) pagemem.Ref {
	if e.turn == 0 || r == 0 {
		return r
	}
	if e.rots.Len() == 0 {
		e.rots = pagemem.MakeVec[rotEntry](e.frame, 64)
	}
	t := e.turn
	if e.central {
		t |= 4
	}
	mask := uint32(e.rots.Len() - 1)
	h := (r*0x9e3779b1 ^ uint32(t)) & mask
	for {
		en := e.rots.At(int(h))
		if en.from == 0 {
			break
		}
		if en.from == r && en.turn == t {
			return en.to
		}
		h = (h + 1) & mask
	}
	to := e.frame.Alloc(uint32(unsafe.Sizeof(style.Style{})), uint32(unsafe.Alignof(style.Style{})))
	u := e.style(to)
	*u = *e.style(r)
	e.rotate(u, e.turn)
	if e.central {
		// Shift becomes the offset of the box's alphabetic baseline from
		// its block's central one.
		u.Shift += e.lift(u)
	}
	e.rotUsed++
	if e.rotUsed*2 > e.rots.Len() {
		old := e.rots
		e.rots = pagemem.MakeVec[rotEntry](e.frame, old.Len()*2)
		mask = uint32(e.rots.Len() - 1)
		for _, en := range old.Slice() {
			if en.from == 0 {
				continue
			}
			k := (en.from*0x9e3779b1 ^ uint32(en.turn)) & mask
			for e.rots.At(int(k)).from != 0 {
				k = (k + 1) & mask
			}
			*e.rots.At(int(k)) = en
		}
		h = (r*0x9e3779b1 ^ uint32(t)) & mask
		for e.rots.At(int(h)).from != 0 {
			h = (h + 1) & mask
		}
	}
	*e.rots.At(int(h)) = rotEntry{from: r, to: to, turn: t}
	return to
}

// rotate turns style u, a copy, into the frame of content turned by turn:
// its sides, corners and sizes become the ones they are in that frame.
func (e *engine) rotate(u *style.Style, turn uint8) {
	k := 1 // the physical side each side is, clockwise from it
	if turn == style.TurnCCW {
		k = 3
	}
	u.Margin = permute(u.Margin, k)
	u.Pad = permute(u.Pad, k)
	u.Border = permute(u.Border, k)
	u.BorderColor = permute(u.BorderColor, k)
	u.SideStyle = permute(u.SideStyle, k)
	u.Inset = permute(u.Inset, k)
	u.Width, u.Height = u.Height, u.Width
	u.MinWidth, u.MinHeight = u.MinHeight, u.MinWidth
	u.MaxWidth, u.MaxHeight = u.MaxHeight, u.MaxWidth
	f := u.Flags
	margins := [4]bool{f&style.AutoMarginTop != 0, f&style.AutoRight != 0, f&style.AutoMarginBottom != 0, f&style.AutoLeft != 0}
	margins = permute(margins, k)
	f &^= style.AutoMarginTop | style.AutoRight | style.AutoMarginBottom | style.AutoLeft
	for i, bit := range [4]uint32{style.AutoMarginTop, style.AutoRight, style.AutoMarginBottom, style.AutoLeft} {
		if margins[i] {
			f |= bit
		}
	}
	for _, first := range [2]uint32{style.AutoTop, style.PctTop} {
		var sides [4]bool
		for i := range 4 {
			sides[i] = f&(first<<i) != 0
		}
		sides = permute(sides, k)
		f &^= first * 15
		for i := range 4 {
			if sides[i] {
				f |= first << i
			}
		}
	}
	pw, ph := f&style.PctWidth != 0, f&style.PctHeight != 0
	f &^= style.PctWidth | style.PctHeight | style.PctMinWidth | style.PctMaxWidth | style.FitContent
	if pw {
		f |= style.PctHeight
	}
	if ph {
		f |= style.PctWidth
	}
	if u.Flags&style.PctMinWidth != 0 {
		u.MinHeight = 0
	}
	if u.Flags&style.PctMaxWidth != 0 {
		u.MaxHeight = style.Auto
	}
	amw, amh := f&style.AutoMinWidth != 0, f&style.AutoMinHeight != 0
	f &^= style.AutoMinWidth | style.AutoMinHeight
	if amw {
		f |= style.AutoMinHeight
	}
	if amh {
		f |= style.AutoMinWidth
	}
	u.Flags = f
	u.Overflow = u.Overflow&^0x77 | u.Overflow>>4&7 | u.Overflow&7<<4
	if u.Ext == 0 {
		return
	}
	r := e.frame.Alloc(uint32(unsafe.Sizeof(style.Ext{})), uint32(unsafe.Alignof(style.Ext{})))
	x := (*style.Ext)(e.mem.Ptr(r))
	*x = *u.X(e.mem)
	u.Ext = r
	src := *x
	for i := range 4 {
		c := (i + k) & 3
		x.Radius[i] = [2]float32{src.Radius[c][1], src.Radius[c][0]}
		x.RadiusPct[i] = [2]float32{src.RadiusPct[c][1], src.RadiusPct[c][0]}
	}
	if x.Ratio > 0 {
		x.Ratio = 1 / x.Ratio
	}
	slot := func(i int) int {
		switch {
		case i == style.SlotWidth:
			return style.SlotHeight
		case i == style.SlotHeight:
			return style.SlotWidth
		case i == style.SlotMinWidth:
			return style.SlotMinHeight
		case i == style.SlotMinHeight:
			return style.SlotMinWidth
		case i == style.SlotMaxWidth:
			return style.SlotMaxHeight
		case i == style.SlotMaxHeight:
			return style.SlotMaxWidth
		case i == style.SlotBasis:
			return i
		}
		base := style.SlotMargin + (i-style.SlotMargin)/4*4
		return base + (i-base+k)&3
	}
	x.CalcSet = 0
	for i := range style.NumSlots {
		j := slot(i)
		x.Calc[i] = src.Calc[j]
		if src.CalcSet&(1<<j) != 0 {
			x.CalcSet |= 1 << i
		}
	}
}

// permute is the sides of a, each the one k sides clockwise from it.
func permute[T any](a [4]T, k int) [4]T {
	return [4]T{a[k&3], a[(1+k)&3], a[(2+k)&3], a[(3+k)&3]}
}

// turnFit is the room a box whose lines cross its parent's is laid out
// in: avail across the parent's lines (auto: the parent frame's containing
// block's, or the initial one's), its containing block cbw along them,
// whether it fills avail rather than fitting its content, and its border
// box's length along the parent's lines if they set one, else auto. With
// force, avail and block are its used sizes, whatever its own.
type turnFit struct {
	avail, cbw, block float32
	stretch, force    bool
}

// turnedBox lays out element n, of style s in the current frame, whose
// lines go across the frame's, as an inline-block would be, in the room
// f gives it, with its margin box at the origin, and returns that box's
// size and the distance from its top to its baseline, its bottom.
func (e *engine) turnedBox(n dom.Ref, s *style.Style, kind uint8, f turnFit) (w, h, asc float32) {
	outer, root, rootRef, cent := e.turn, e.turnRoot, e.turnRef, e.central
	inner := turnOf(e.writing(n, s))
	rel := inner
	if inner == 0 {
		rel = style.TurnCW + style.TurnCCW - outer
	}
	avail := f.avail
	if avail == style.Auto {
		avail = e.cbh
	}
	if avail == style.Auto {
		avail = e.vh
		if outer != 0 {
			avail = e.vw
		}
	}
	e.turn, e.central = inner, inner != 0 && central(e.writing(n, s))
	r := e.turned(e.doc.Aux(n))
	if inner == 0 {
		r = e.doc.Aux(n)
	}
	rr := e.frame.Alloc(uint32(unsafe.Sizeof(style.Style{})), uint32(unsafe.Alignof(style.Style{})))
	ls := e.style(rr)
	*ls = *e.style(r)
	xr := e.frame.Alloc(uint32(unsafe.Sizeof(style.Ext{})), uint32(unsafe.Alignof(style.Ext{})))
	x := (*style.Ext)(e.mem.Ptr(xr))
	*x = *ls.X(e.mem)
	x.Transform |= style.TransformTurn
	x.Turn = rel
	ls.Ext = xr
	e.turnRoot, e.turnRef = n, rr
	if f.force {
		ls.MinWidth, ls.MaxWidth, ls.MinHeight, ls.MaxHeight = 0, style.Auto, 0, style.Auto
		ls.Flags &^= style.PctMinWidth | style.PctMaxWidth
		if f.stretch {
			ls.Width = style.Auto
		}
		if f.block != style.Auto {
			ls.Height = style.Auto
		}
	}
	if f.stretch && ls.Width == style.Auto {
		ls.Width = avail - ls.Margin[style.Left] - ls.Margin[style.Right]
		if ls.Flags&style.BorderBox == 0 {
			ls.Width -= hExtra(ls)
		}
		ls.Width = max(ls.Width, 0)
		ls.Flags &^= style.PctWidth | style.FitContent
	}
	if f.block != style.Auto && ls.Height == style.Auto {
		ls.Height = f.block
		if ls.Flags&style.BorderBox == 0 {
			ls.Height -= vExtra(ls)
		}
		ls.Height = max(ls.Height, 0)
		ls.Flags &^= style.PctHeight
	}
	cbh := e.cbh
	e.cbh = f.cbw
	c0 := e.list.Cmds.Len()
	if kind == kindAbs {
		kind = kindAtomic // its height is its own, not its insets'
	}
	var lw, lh float32
	if e.isReplaced(n) {
		lw, lh, _ = e.replacedInline(n, ls, avail, kind)
	} else {
		lw, lh, _ = e.inlineBlock(n, ls, avail, kind)
	}
	e.cbh = cbh
	e.turn, e.turnRoot, e.turnRef, e.central = outer, root, rootRef, cent
	e.snapTurned(c0, rel, lw-ls.Margin[style.Left]-ls.Margin[style.Right], lh-ls.Margin[style.Top]-ls.Margin[style.Bottom])
	if !e.dry {
		if e.turns.Cap() == 0 {
			e.turns = pagemem.NewVec[turnRange](e.scratch, 8)
		}
		e.turns.Push(turnRange{c0: uint32(c0), c1: uint32(e.list.Cmds.Len()), turn: rel})
	}
	e.list.translate(c0, e.list.Cmds.Len(), snap(s.Margin[style.Left]-ls.Margin[style.Left]), snap(s.Margin[style.Top]-ls.Margin[style.Top]))
	return lh, lw, lw
}

// lift is how far above its alphabetic baseline style s's central one
// is: as in Blink, the central baseline halves the em box, the half
// under it cut to a whole pixel.
func (e *engine) lift(s *style.Style) float32 {
	asc, desc, _ := e.vmetrics(s)
	return asc - (asc + desc - float32(math.Floor(float64((asc+desc)/2))))
}

// halfX is half the x-height of style s's font as Blink takes it to align
// a box's middle: the font's own, if it has one, rounded to 64ths.
func (e *engine) halfX(s *style.Style) float32 {
	f := e.fc.Face(e.face(s))
	if f.XHeight <= 0 {
		return e.xHeight(s) / 2
	}
	return float32(math.Round(float64(f.XHeight*fontPx(s.Size)/f.UnitsPerEm/2)*64) / 64)
}

// central reports whether lines in writing mode wm stand on the central
// baseline, as vertical ones do unless their text is set sideways.
func central(wm uint8) bool {
	switch wm & style.WritingMode {
	case style.WritingVerticalRL, style.WritingVerticalLR:
		return wm&style.TextOrientation != style.OrientSideways
	}
	return false
}

// turnedBlock lays out block-level box n whose lines go across its
// parent's, as replacedBlock lays out a replaced one.
func (e *engine) turnedBlock(n dom.Ref, s *style.Style, cx, cw, y float32, st *strut, floor float32, cleared bool) float32 {
	above := *st
	st.add(s.Margin[style.Top])
	y = e.clearTop(st, above, y, floor, cleared)
	c0 := e.list.Cmds.Len()
	f := turnFit{avail: style.Auto, cbw: cw, block: style.Auto}
	if n == e.root {
		// The root lays its lines out as the initial containing block
		// does: it fills it across them.
		f.stretch = true
	}
	w, h, _ := e.turnedBox(n, s, kindAtomic, f)
	dx := boxOffset(s, e.parentAlign(n), cw, w, 0, 0)
	if n == e.root {
		// The initial containing block's blocks start at its left or right
		// side, as its writing mode has it, whatever its direction.
		dx = 0
		if style.PhysSide(style.Top, e.rootWM, false) == style.Right {
			dx = cw - w
		}
	}
	e.list.translate(c0, e.list.Cmds.Len(), snap(cx+dx), snap(y-s.Margin[style.Top]))
	st.add(s.Margin[style.Bottom])
	return y - s.Margin[style.Top] + h - s.Margin[style.Bottom]
}

// aux is the computed style of node n as the current frame lays it out.
func (e *engine) aux(n dom.Ref) pagemem.Ref {
	if n == e.turnRoot && n != 0 {
		return e.turnRef
	}
	return e.turned(e.doc.Aux(n))
}

var nan32 = float32(math.NaN())

// paintsBox reports whether inline box s paints, so that Blink gives it a
// box fragment of its own: a background, border, padding or margin, or a
// position or group of its own.
func (e *engine) paintsBox(s *style.Style) bool {
	return s.Background != 0 || s.BgImage != 0 || s.Border != [4]float32{} || s.Pad != [4]float32{} ||
		s.Margin != [4]float32{} || e.inlineGroup(s)
}

// turnRange is the commands of a box whose lines cross its parent's, and
// how they turn.
type turnRange struct {
	c0, c1 uint32
	turn   uint8
}

// turnIn is the first box among commands [from, c1) that turns, all of
// it in them.
func (e *engine) turnIn(from, c1 int) (turnRange, bool) {
	var best turnRange
	found := false
	ts := e.turns.Slice()
	// Recorded as they end, so in the order of end.
	i, _ := slices.BinarySearchFunc(ts, uint32(from)+1, func(t turnRange, c uint32) int { return cmp.Compare(t.c1, c) })
	for _, t := range ts[i:] {
		if int(t.c1) > c1 {
			break
		}
		if int(t.c0) >= from && t.c0 < t.c1 && (!found || t.c0 < best.c0) {
			best, found = t, true
		}
	}
	return best, found
}

// unturn is (dx, dy) as the content of a box turned by turn moves.
func unturn(turn uint8, dx, dy float32) (float32, float32) {
	if turn == style.TurnCCW {
		return -dy, dx
	}
	return dy, -dx
}

// snapTurned moves the content of the turned box whose commands start at
// c0, w×h before it turns, along the side its turn flips so that the box
// ends there on a whole pixel, and its matrix back by as much: Chrome
// snaps a vertical box's edges where they are drawn, so from the edge
// its content starts at.
func (e *engine) snapTurned(c0 int, turn uint8, w, h float32) {
	c1 := e.list.Cmds.Len()
	var xf *Xform
	for i := c0; i < c1; i++ {
		if c := e.list.Cmds.At(i); c.Kind == cmdXform {
			if c.Mask != 0 {
				xf = (*Xform)(e.mem.Ptr(c.Mask))
			}
			break
		}
	}
	if xf == nil {
		return
	}
	var dx, dy float32
	if turn == style.TurnCCW {
		dx = float32(math.Floor(float64(w)+0.5)) - w
	} else {
		dy = float32(math.Floor(float64(h)+0.5)) - h
	}
	if dx == 0 && dy == 0 {
		return
	}
	e.repen(c0, c1, dx, dy)
	xf.M = mat6(xf.M, [6]float32{1, 0, 0, 1, -dx, -dy})
}

// roundRec is a box of vertical text whose content Chrome paints from a
// whole pixel: commands [c0, c1), from x to x+w along the line in the
// frame turn turns into place.
type roundRec struct {
	c0, c1 uint32
	x, w   float32
	turn   uint8
}

// roundBox records the box of vertical text whose commands began at c0
// and end here, from x0 to x1 along the line.
func (e *engine) roundBox(c0 uint32, x0, x1 float32) {
	if e.rounds.Cap() == 0 {
		e.rounds = pagemem.NewVec[roundRec](e.scratch, 16)
	}
	e.rounds.Push(roundRec{c0: c0, c1: uint32(e.list.Cmds.Len()), x: x0, w: x1 - x0, turn: e.turn})
}

// moveRounds moves the recorded boxes among commands [c0, c1) dx along
// their lines.
func (e *engine) moveRounds(c0, c1 int, dx float32) {
	rs := e.rounds.Slice()
	// Recorded as they end, so in the order of end.
	i, _ := slices.BinarySearchFunc(rs, uint32(c0), func(r roundRec, c uint32) int { return cmp.Compare(r.c1, c) })
	for ; i < len(rs) && int(rs[i].c1) <= c1; i++ {
		if int(rs[i].c0) >= c0 {
			rs[i].x += dx
		}
	}
}

// roundTurned moves each recorded box, outer ones first, so that its
// top edge is on a whole pixel where it ends up: its start along the
// line, or its end where the line runs up.
func (e *engine) roundTurned() {
	rs := e.rounds.Slice()
	slices.SortStableFunc(rs, func(a, b roundRec) int {
		if a.c0 != b.c0 {
			return cmp.Compare(a.c0, b.c0)
		}
		return cmp.Compare(b.c1, a.c1)
	})
	for i := range rs {
		r := rs[i]
		var d float32
		if r.turn == style.TurnCCW {
			v := r.x + r.w
			d = -v - float32(math.Floor(float64(0.5-v)))
		} else {
			d = float32(snap(r.x)) - r.x
		}
		if d != 0 {
			e.repen(int(r.c0), int(r.c1), d, 0)
		}
	}
}
