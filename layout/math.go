package layout

import (
	"cmp"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// MathML layout follows Blink's math layout algorithms. Each box is laid
// out with its border box at the origin, then moved into place; its
// metrics are in Blink's LayoutUnits, 64ths of a pixel. The primary font
// has no MATH table, so every constant is its fallback, from the font's
// x-height and underline thickness, and operators keep their glyph's size.

// Math layout kinds, by element.
const (
	mathRow = iota
	mathToken
	mathFrac
	mathSqrt
	mathRoot
	mathPadded
	mathSpace
	mathScripts
	mathUnderOver
)

// Script types.
const (
	scriptSub = iota
	scriptSup
	scriptSubSup
	scriptUnder
	scriptOver
	scriptUnderOver
	scriptMulti
)

// mathKind is the layout and script type of MathML element n, and whether
// it is a grouping element, laid out as a row.
func (e *engine) mathKind(n dom.Ref) (kind, script uint8, group bool) {
	switch string(e.doc.Name(n)) {
	case "mi", "mn", "mo", "ms", "mtext":
		return mathToken, 0, false
	case "mfrac":
		return mathFrac, 0, false
	case "msqrt":
		return mathSqrt, 0, false
	case "mroot":
		return mathRoot, 0, false
	case "mpadded":
		return mathPadded, 0, true
	case "mspace":
		return mathSpace, 0, false
	case "msub":
		return mathScripts, scriptSub, false
	case "msup":
		return mathScripts, scriptSup, false
	case "msubsup":
		return mathScripts, scriptSubSup, false
	case "mmultiscripts":
		return mathScripts, scriptMulti, false
	case "munder":
		return mathUnderOver, scriptUnder, false
	case "mover":
		return mathUnderOver, scriptOver, false
	case "munderover":
		return mathUnderOver, scriptUnderOver, false
	case "annotation", "annotation-xml", "malignmark", "mglyph", "mtable", "mtr", "mtd":
		return mathRow, 0, false
	}
	return mathRow, 0, true
}

// mathTarget is the size a stretchy operator is asked to cover: the
// ascent and descent of the row around it.
type mathTarget struct {
	asc, desc float32
	set       bool
	// w is the inline size an operator stretching across stretches to,
	// if wset.
	w    float32
	wset bool
}

// luT is v in LayoutUnits, cut toward zero, as LayoutUnit(float) converts.
func luT(v float32) float32 {
	f := float64(v) * 64
	f = max(min(f, math.MaxInt32), math.MinInt32)
	return float32(int32(f)) / 64
}

// luRaw is LayoutUnit v's raw value.
func luRaw(v float32) int64 { return int64(math.Round(float64(v) * 64)) }

// luHalf is LayoutUnit v divided by 2, cut toward zero.
func luHalf(v float32) float32 { return float32(luRaw(v)/2) / 64 }

// luMul is the product of LayoutUnits a and b, cut toward zero.
func luMul(a, b float32) float32 { return float32(luRaw(a)*luRaw(b)/64) / 64 }

// luMulDiv is LayoutUnit a times m over d, cut toward zero.
func luMulDiv(a, m, d float32) float32 {
	if luRaw(d) == 0 {
		return a
	}
	return float32(luRaw(a)*luRaw(m)/luRaw(d)) / 64
}

// mathFont is what the math constants take from a style's primary font:
// its MATH table, its x-height and underline thickness as floats, the
// axis height in LayoutUnits and the computed font size.
type mathFont struct {
	f                  *font.Font
	px                 float32
	xh, rt, axis, size float32
}

func (e *engine) mathFont(s *style.Style) mathFont {
	f := e.fc.Face(e.face(s))
	px := fontPx(s.Size)
	xh := mul(f.XHeight/f.UnitsPerEm, px)
	mf := mathFont{f: f, px: px, xh: xh, rt: mul(f.UnderlineThickness/f.UnitsPerEm, px), size: s.Size}
	mf.axis = mf.get(font.MathAxisHeight, xh/2)
	return mf
}

// get is math constant c in LayoutUnits, from the MATH table or, without
// one, fb.
func (mf *mathFont) get(c int, fb float32) float32 {
	if v, ok := mf.f.MathConstant(c, mf.px); ok {
		return luT(v)
	}
	return luT(fb)
}

// pick is c in display style and compact otherwise.
func pick(display bool, c, compact int) int {
	if display {
		return c
	}
	return compact
}

// pxSize matches Blink's ComputedStyle::FontSize: the computed font size
// rounded to a whole pixel.
func pxSize(s *style.Style) int { return int(s.Size + 0.5) }

func displayStyle(s *style.Style) bool { return s.Math&style.MathCompact == 0 }

// mathLen is MathML length i of s, resolved against def, or def.
func (e *engine) mathLen(s *style.Style, i int, def float32) float32 {
	if s.Ext == 0 {
		return def
	}
	x := s.X(e.mem)
	v := x.MathLen[i]
	switch {
	case v == style.Auto:
		return def
	case x.MathPct&(1<<i) != 0:
		return luT(mul(def, v))
	}
	return luT(v)
}

// mathChild reports whether n is an in-flow child of a math box: a MathML
// element that is displayed and not positioned out of flow.
func (e *engine) mathChild(n dom.Ref) bool {
	d := e.doc
	if d.Kind(n) != dom.KindElement || d.NS(n) != dom.NSMathML {
		return false
	}
	s := e.styleOf(n)
	return s.Display != style.DisplayNone && !e.outOfFlow(s)
}

func (e *engine) mathFirst(n dom.Ref) dom.Ref {
	c := e.doc.FirstChild(n)
	for c != 0 && !e.mathChild(c) {
		c = e.doc.Next(c)
	}
	return c
}

func (e *engine) mathNext(c dom.Ref) dom.Ref {
	c = e.doc.Next(c)
	for c != 0 && !e.mathChild(c) {
		c = e.doc.Next(c)
	}
	return c
}

func (e *engine) mathCount(n dom.Ref) int {
	k := 0
	for c := e.mathFirst(n); c != 0; c = e.mathNext(c) {
		k++
	}
	return k
}

func (e *engine) isMath(n dom.Ref) bool { return e.styleOf(n).Math&style.MathBox != 0 }

// spaceLike reports whether math child n is space-like: an mtext or
// mspace, or a grouping element of space-like children.
func (e *engine) spaceLike(n dom.Ref) bool {
	if !e.isMath(n) {
		return false
	}
	switch string(e.doc.Name(n)) {
	case "mtext", "mspace":
		return true
	}
	if _, _, group := e.mathKind(n); !group {
		return false
	}
	for c := e.mathFirst(n); c != 0; c = e.mathNext(c) {
		if !e.spaceLike(c) {
			return false
		}
	}
	return true
}

// coreOp is the mo whose properties math child n takes as an embellished
// operator, or 0.
func (e *engine) coreOp(n dom.Ref) dom.Ref {
	if !e.isMath(n) {
		return 0
	}
	kind, _, group := e.mathKind(n)
	switch {
	case string(e.doc.Name(n)) == "mo":
		return n
	case kind == mathScripts || kind == mathUnderOver || kind == mathFrac:
		if c := e.mathFirst(n); c != 0 {
			return e.coreOp(c)
		}
		return 0
	case !group:
		return 0
	}
	core := dom.Ref(0)
	for c := e.mathFirst(n); c != 0; c = e.mathNext(c) {
		if e.spaceLike(c) {
			continue
		}
		if core != 0 {
			return 0
		}
		if core = e.coreOp(c); core == 0 {
			return 0
		}
	}
	return core
}

// mathOp is an embellished operator's properties.
type mathOp struct {
	flags          uint8
	vertical       bool
	lspace, rspace float32
}

// embellished is the operator properties math child n has as an
// embellished operator, if it is one.
func (e *engine) embellished(n dom.Ref) (mathOp, bool) {
	core := e.coreOp(n)
	if core == 0 {
		return mathOp{}, false
	}
	return e.opProps(core), true
}

// opProps is mo n's properties: its attributes', or its dictionary
// category's.
func (e *engine) opProps(n dom.Ref) mathOp {
	s := e.styleOf(n)
	text, ok := e.tokenText(n)
	cat := opNone
	if ok && len(text) > 0 {
		form, explicit := e.opForm(n)
		cat = opCategory(text, form)
		if cat == opNone && !explicit {
			for _, f := range [...]int{formInfix, formPostfix, formPrefix} {
				if f == form {
					continue
				}
				if cat = opCategory(text, f); cat != opNone {
					break
				}
			}
		}
	}
	c := opCategories[cat]
	op := mathOp{flags: c.flags, vertical: true}
	for i, name := range [...]string{"stretchy", "symmetric", "largeop", "movablelimits"} {
		if v, ok := e.doc.Attr(n, name); ok {
			switch {
			case equalFoldASCII(v, "true"):
				op.flags |= 1 << i
			case equalFoldASCII(v, "false"):
				op.flags &^= 1 << i
			}
		}
	}
	if r, ok := singleRune(text); ok {
		op.vertical = verticalOp(r)
	}
	lead := luT64(float64(c.lead) / 18 * float64(pxSize(s)))
	trail := luT64(float64(c.trail) / 18 * float64(pxSize(s)))
	op.lspace = max(e.mathLen(s, style.MathLSpace, lead), 0)
	op.rspace = max(e.mathLen(s, style.MathRSpace, trail), 0)
	return op
}

// opForm is mo n's form: its form attribute's, or from where it stands
// among its sibling elements.
func (e *engine) opForm(n dom.Ref) (form int, explicit bool) {
	if v, ok := e.doc.Attr(n, "form"); ok {
		switch {
		case equalFoldASCII(v, "prefix"):
			return formPrefix, true
		case equalFoldASCII(v, "infix"):
			return formInfix, true
		case equalFoldASCII(v, "postfix"):
			return formPostfix, true
		}
	}
	d := e.doc
	prev, next := false, false
	for c := d.Prev(n); c != 0 && !prev; c = d.Prev(c) {
		prev = d.Kind(c) == dom.KindElement
	}
	for c := d.Next(n); c != 0 && !next; c = d.Next(c) {
		next = d.Kind(c) == dom.KindElement
	}
	switch {
	case !prev && next:
		return formPrefix, false
	case prev && !next:
		return formPostfix, false
	}
	return formInfix, false
}

func equalFoldASCII(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != s[i] {
			return false
		}
	}
	return true
}

// singleRune is the code point text holds, if it holds exactly one.
func singleRune(text []byte) (rune, bool) {
	r, n := utf8.DecodeRune(text)
	if n == 0 || n != len(text) || r == utf8.RuneError {
		return 0, false
	}
	return r, true
}

// tokenText is token element n's text, its text children's data joined,
// if all its children are character data and one is text.
func (e *engine) tokenText(n dom.Ref) ([]byte, bool) {
	d := e.doc
	var one dom.Ref
	texts, size := 0, 0
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		switch d.Kind(c) {
		case dom.KindText:
			texts++
			size += len(d.Data(c))
			one = c
		case dom.KindComment:
		default:
			return nil, false
		}
	}
	switch texts {
	case 0:
		return nil, false
	case 1:
		return d.Data(one), true
	}
	out := e.scratch.AllocUninit(uint32(size), 1)
	b := e.scratch.Memory().Slice(out, uint32(size))[:0]
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if d.Kind(c) == dom.KindText {
			b = append(b, d.Data(c)...)
		}
	}
	return b, true
}

// textOnly is token n's text if it holds text only, not all blank: Blink
// gives leading white space no layout object, so a blank token holds none.
func (e *engine) textOnly(n dom.Ref) ([]byte, bool) {
	t, ok := e.tokenText(n)
	if !ok || blank(t) {
		return nil, false
	}
	return t, true
}

// mbox is a laid out math child: its commands, its border box size and
// baseline, where its border box is, and its margins; and, if laid, the
// edges of what it laid out, there.
type mbox struct {
	n         dom.Ref
	c0, c1    int32
	w, h, asc float32
	ox, oy    float32
	ic        float32 // its italics correction, if an operator
	m         [4]float32
	px, py    float32 // where its border box goes, while its box lays out
	in        overflow
	laid      bool
}

func (b *mbox) ascent() float32  { return b.m[style.Top] + b.asc }
func (b *mbox) descent() float32 { return b.h + b.m[style.Top] + b.m[style.Bottom] - b.ascent() }
func (b *mbox) mw() float32      { return b.w + b.m[style.Left] + b.m[style.Right] }

// put moves child b of mc's box to (x, y), or, in right-to-left math,
// to x mirrored across the content box, as Blink turns a child's logical
// offset into a physical one. The layouts take a child's left margin as
// the one at its start, which right to left is its right margin.
func (e *engine) put(mc *mathCtx, b *mbox, x, y float32) {
	if mc.s.RTL() {
		x = mc.flip(x, b.w) + b.m[style.Left] - b.m[style.Right]
	}
	e.place(b, x, y)
}

// flip is where something at x and w wide goes mirrored across mc's
// content box, in right-to-left math; x otherwise.
func (mc *mathCtx) flip(x, w float32) float32 {
	if !mc.s.RTL() {
		return x
	}
	return 2*mc.x + mc.cw - x - w
}

// place moves child b's border box to (x, y), and its edges.
func (e *engine) place(b *mbox, x, y float32) {
	dx, dy := x-b.ox, y-b.oy
	e.moveBy(int(b.c0), int(b.c1), dx, dy)
	b.ox, b.oy = x, y
	if b.laid {
		e.addEdges(b.in, dx, dy)
		b.in = overflow{b.in[0] + dx, b.in[1] + dx, b.in[2] + dy, b.in[3] + dy}
	}
}

func (e *engine) pushBox(b mbox) {
	if e.mboxes.Cap() == 0 {
		e.mboxes = pagemem.NewVec[mbox](e.scratch, 16)
	}
	e.mboxes.Push(b)
}

// layChild lays out math child c, stretching to t if it is a stretchy
// operator, with its border box at the origin.
func (e *engine) layChild(c dom.Ref, t mathTarget) mbox {
	defer e.unbind(e.bind(c, e.mathAvail, e.cbh))
	s := e.styleOf(c)
	b := mbox{n: c, c0: int32(e.list.Cmds.Len()), m: s.Margin}
	out := e.asideEdges()
	base, hasBase := e.base, e.hasBase
	if s.Math&style.MathBox != 0 {
		e.mathT = t
		e.mathIC = 0
		b.w, b.h, b.asc = e.mathLayout(c, s, kindFlow, style.Auto)
		b.ic, e.mathIC = e.mathIC, 0
		e.mathT = mathTarget{}
	} else {
		var w, h, asc float32
		table := s.Display == style.DisplayTable || s.Display == style.DisplayInlineTable
		switch {
		case table && e.dry:
			// A dry layout is for widths, and no math width depends on
			// a height: the grid's width does without its cells.
			g := e.tableGrid(c, e.mathAvail)
			w = s.Margin[style.Left] + g.w + s.Margin[style.Right]
			h, asc = s.Margin[style.Top]+s.Margin[style.Bottom], s.Margin[style.Top]
			e.release(&g)
		case table:
			w, h, asc = e.inlineTable(c, e.mathAvail, kindAtomic)
			if string(e.doc.Name(c)) == "mtable" {
				bh := h - s.Margin[style.Top] - s.Margin[style.Bottom]
				asc = s.Margin[style.Top] + luT(luHalf(bh)+e.mathFont(s).axis)
			}
		default:
			w, h, asc = e.inlineBlock(c, s, e.mathAvail, kindAtomic)
		}
		b.ox, b.oy = s.Margin[style.Left], s.Margin[style.Top]
		b.w = w - s.Margin[style.Left] - s.Margin[style.Right]
		b.h = h - s.Margin[style.Top] - s.Margin[style.Bottom]
		b.asc = asc - s.Margin[style.Top]
	}
	e.base, e.hasBase = base, hasBase
	b.c1 = int32(e.list.Cmds.Len())
	b.in, b.laid = e.takeEdges(out), true
	return b
}

// blockStretchy reports whether math child n is an embellished operator
// that stretches down.
func (e *engine) blockStretchy(n dom.Ref) bool {
	op, ok := e.embellished(n)
	return ok && op.flags&opStretchy != 0 && op.vertical
}

// mathBox lays out math root n, an atomic inline or a float, with its
// margin box at the origin, for a line avail wide.
func (e *engine) mathBox(n dom.Ref, s *style.Style, avail float32, kind uint8) (w, h, asc float32) {
	ma := e.mathAvail
	e.mathAvail = avail
	c0 := e.list.Cmds.Len()
	out := e.asideEdges()
	bw, bh, base := e.mathLayout(n, s, kind, style.Auto)
	e.mathAvail = ma
	b := mbox{c0: int32(c0), c1: int32(e.list.Cmds.Len()), in: e.takeEdges(out), laid: true}
	e.place(&b, s.Margin[style.Left], s.Margin[style.Top])
	return bw + hMargins(s), bh + s.Margin[style.Top] + s.Margin[style.Bottom], s.Margin[style.Top] + base
}

// mathAt lays out math box n with its border box at (bx, by) and content
// width cw, for blockAt.
func (e *engine) mathAt(n dom.Ref, s *style.Style, kind uint8, bx, by, cw float32) (bh, base float32) {
	ma := e.mathAvail
	e.mathAvail = cw
	c0 := e.list.Cmds.Len()
	out := e.asideEdges()
	_, bh, base = e.mathLayout(n, s, kind, cw)
	e.mathAvail = ma
	b := mbox{c0: int32(c0), c1: int32(e.list.Cmds.Len()), in: e.takeEdges(out), laid: true}
	e.place(&b, bx, by)
	return bh, by + base
}

// mathBlock lays out block math root n in the block flow at y, as a
// replaced block is.
func (e *engine) mathBlock(n dom.Ref, cx, cw, y float32, st *strut, floor float32, cleared bool) float32 {
	s := e.styleOf(n)
	above := *st
	st.add(s.Margin[style.Top])
	y = e.clearTop(st, above, y, floor, cleared)
	w := specWidth(s, cw)
	if w == style.Auto {
		w = max(cw-hMargins(s)-hExtra(s), 0)
		if s.Flags&style.FitContent != 0 {
			mn, mx := e.contentSizes(n)
			w = e.fitWidth(s, mn, mx, w)
		}
	}
	w = max(clampWidth(s, w, cw), 0)
	ma := e.mathAvail
	e.mathAvail = cw
	c0 := e.list.Cmds.Len()
	out := e.asideEdges()
	bw, bh, base := e.mathLayout(n, s, kindFlow, w)
	e.mathAvail = ma
	dx := boxOffset(s, e.parentAlign(n), cw, bw+hMargins(s), 0, 0)
	b := mbox{c0: int32(c0), c1: int32(e.list.Cmds.Len()), in: e.takeEdges(out), laid: true}
	e.place(&b, cx+dx+s.Margin[style.Left], y)
	e.base, e.hasBase = y+base, true
	st.add(s.Margin[style.Bottom])
	return y + bh
}

// mathMemo is a measurement of math box n kept for the rest of the
// layout, as Blink caches layouts: what a box lays out to here may be
// asked for again at every level it is nested in, and each answer lays
// out everything inside it. The flex measurements' cache drops entries
// that collide, which costs a math box nested deep its whole subtree
// again for every level above it; this one keeps them all.
type mathMemo struct {
	n          dom.Ref
	kind       uint32 // memoSize or memoUnstretched
	avail, cbh float32
	a, b       float32 // the width, or the ascent and descent
}

const (
	memoSize = iota + 1
	memoUnstretched
)

func (e *engine) memoSlot(n dom.Ref, kind uint32, avail, cbh float32) *mathMemo {
	mask := uint64(e.memos.Len() - 1)
	k := (uint64(n)<<2 | uint64(kind)) * 0x9e3779b97f4a7c15
	k ^= uint64(math.Float32bits(avail))<<17 ^ uint64(math.Float32bits(cbh))<<37
	for i := k * 0xc2b2ae3d27d4eb4f >> 32 & mask; ; i = (i + 1) & mask {
		m := e.memos.At(int(i))
		if m.n == 0 || m.n == n && m.kind == kind && m.avail == avail && m.cbh == cbh {
			return m
		}
	}
}

func (e *engine) memo(n dom.Ref, kind uint32, avail, cbh float32) (*mathMemo, bool) {
	if e.memos.Len() == 0 {
		return nil, false
	}
	m := e.memoSlot(n, kind, avail, cbh)
	return m, m.n != 0
}

func (e *engine) keep(m mathMemo) {
	if 2*(e.nmemos+1) > e.memos.Len() {
		old := e.memos
		e.memos = pagemem.MakeVec[mathMemo](e.scratch, max(2*old.Len(), 64))
		for _, o := range old.Slice() {
			if o.n != 0 {
				*e.memoSlot(o.n, o.kind, o.avail, o.cbh) = o
			}
		}
	}
	*e.memoSlot(m.n, m.kind, m.avail, m.cbh) = m
	e.nmemos++
}

// unstretched is the ascent and descent of stretchy math child c laid out
// dry with nothing to stretch to.
func (e *engine) unstretched(c dom.Ref) (asc, desc float32) {
	avail, cbh := e.mathAvail, e.cbh
	if m, ok := e.memo(c, memoUnstretched, avail, cbh); ok {
		return m.a, m.b
	}
	mk := e.markStream()
	dry := e.dry
	e.dry = true
	b := e.layChild(c, mathTarget{set: true})
	e.dry = dry
	e.rewind(mk)
	e.keep(mathMemo{n: c, kind: memoUnstretched, avail: avail, cbh: cbh, a: b.asc, b: b.h - b.asc})
	return b.asc, b.h - b.asc
}

// sizeOf is the width of n laid out dry by measure, with percentages of
// its children's sizes indefinite, as in Blink's intrinsic sizes.
func (e *engine) sizeOf(n dom.Ref, measure func(dom.Ref) float32) float32 {
	if m, ok := e.memo(n, memoSize, style.Auto, style.Auto); ok {
		return m.a
	}
	ma, cbh := e.mathAvail, e.cbh
	e.mathAvail, e.cbh = style.Auto, style.Auto
	w := measure(n)
	e.mathAvail, e.cbh = ma, cbh
	e.keep(mathMemo{n: n, kind: memoSize, avail: style.Auto, cbh: style.Auto, a: w})
	return w
}

// mathSizes is math box n's content width, from a dry layout.
func (e *engine) mathSizes(n dom.Ref) float32 {
	return e.sizeOf(n, e.mathDry)
}

func (e *engine) mathDry(n dom.Ref) float32 {
	s := e.styleOf(n)
	m := e.markStream()
	dry, mk := e.dry, e.marker
	base, hasBase, firstBase, hasFirst := e.base, e.hasBase, e.firstBase, e.hasFirst
	e.dry = true
	w, _, _ := e.mathLayout(n, s, kindAtomic, style.Auto)
	e.dry, e.marker = dry, mk
	e.base, e.hasBase, e.firstBase, e.hasFirst = base, hasBase, firstBase, hasFirst
	e.rewind(m)
	return max(w-hExtra(s), 0)
}

// mathCtx is a math box being laid out: its style, its content box's
// origin and width, its border and padding across, the stretch target it
// was given, and what its content comes to: its ascent and descent from
// the baseline.
type mathCtx struct {
	n         dom.Ref
	s         *style.Style
	x, y      float32
	cw        float32
	bx        float32
	t         mathTarget
	anon      bool
	asc, desc float32
}

// width settles mc's content width: its own, or its content's, nat.
func (e *engine) width(mc *mathCtx, nat float32) float32 {
	if mc.cw == style.Auto {
		mc.cw = max(nat, 0)
		if !mc.anon {
			mc.cw = max(clampWidth(mc.s, e.sized(mc.s, style.SlotWidth, mc.cw), e.mathAvail), 0)
		}
	}
	return mc.cw
}

// mathLayout lays out math box n with its border box at the origin, its
// content box cw wide or, if style.Auto, as its width and content give,
// and returns its border box size and baseline.
func (e *engine) mathLayout(n dom.Ref, s *style.Style, kind uint8, cw float32) (w, h, asc float32) {
	t := e.mathT
	e.mathT = mathTarget{}
	if cw == style.Auto {
		if cw = specWidth(s, e.mathAvail); cw != style.Auto {
			cw = max(clampWidth(s, cw, e.mathAvail), 0)
		}
	}
	rec, oof := e.colRec, e.colOOF
	e.colRec, e.colOOF = false, false
	defer func() { e.colRec, e.colOOF = rec, oof }()
	bs := e.enter(n, s, kind, e.mathAvail)
	bg := e.background(n, s)
	e.clipStart(&bs, n, s)
	mc := mathCtx{n: n, s: s, x: s.Border[style.Left] + s.Pad[style.Left], y: s.Border[style.Top] + s.Pad[style.Top],
		cw: cw, bx: hExtra(s), t: t}
	ma := e.mathAvail
	if cw != style.Auto {
		e.mathAvail = cw
	}
	kindOf, script, _ := e.mathKind(n)
	switch kindOf {
	case mathToken:
		e.mathToken(&mc)
	case mathFrac:
		if e.mathCount(n) == 2 {
			e.mathFrac(&mc)
		} else {
			e.mathRow(&mc)
		}
	case mathSqrt:
		e.mathRadical(&mc, false)
	case mathRoot:
		if e.mathCount(n) == 2 {
			e.mathRadical(&mc, true)
		} else {
			e.mathRow(&mc)
		}
	case mathPadded:
		e.mathPadded(&mc)
	case mathSpace:
		e.width(&mc, 0)
		mc.asc = e.mathLen(s, style.MathHeight, 0)
		mc.desc = -mc.asc
	case mathScripts, mathUnderOver:
		switch {
		case !e.validScripts(n, script):
			e.mathRow(&mc)
		case kindOf == mathUnderOver && (displayStyle(s) || !e.movableBase(n)):
			e.mathUnderOver(&mc, script)
		default:
			e.mathScripts(&mc, script)
		}
	default:
		e.mathRow(&mc)
	}
	if kindOf != mathToken && kindOf != mathSqrt && kindOf != mathPadded {
		e.mathAbs(&mc)
	}
	e.mathAvail = ma
	cw = mc.cw
	ch := e.specHeight(s)
	if ch == style.Auto {
		ch = clampHeight(s, e.sized(s, style.SlotHeight, max(mc.asc+mc.desc, 0)))
	}
	pw, ph := cw+s.Pad[style.Left]+s.Pad[style.Right], ch+s.Pad[style.Top]+s.Pad[style.Bottom]
	e.contentEnd(&bs, s, s.Border[style.Left], s.Border[style.Top], pw, ph)
	w, h = cw+hExtra(s), ch+vExtra(s)
	e.decorate(s, bg, 0, 0, w, h)
	e.leave(&bs, s)
	return w, h, mc.y + mc.asc
}

// mathAbs gives the absolutely positioned children of math box mc.n, or
// of the anonymous row it wraps them in, the start of its content box as
// their static position.
func (e *engine) mathAbs(mc *mathCtx) {
	d := e.doc
	for c := d.FirstChild(mc.n); c != 0; c = d.Next(c) {
		if !e.isElement(c) {
			continue
		}
		if cs := e.styleOf(c); cs.Display == style.DisplayNone || cs.Position != style.PosAbsolute && cs.Position != style.PosFixed {
			continue
		}
		x, rtl := mc.x, e.parentRTL(c)
		if rtl {
			x += mc.cw
		}
		e.staticPos(c, x, mc.y, rtl)
	}
}

// mathRow lays out mc's box as a row: spaced unless it is an embellished
// operator itself, but for the math root, which block math centers.
func (e *engine) mathRow(mc *mathCtx) {
	root := string(e.doc.Name(mc.n)) == "math"
	_, op := e.embellished(mc.n)
	e.rowOf(mc, mc.n, root || !op, root && mc.s.Display != style.DisplayInlineBlock)
}

// anonRow lays out the math children of n, whose box has style s, as the
// anonymous row Blink wraps them in, with its border box at the origin.
func (e *engine) anonRow(n dom.Ref, s *style.Style) mbox {
	b := mbox{n: n, c0: int32(e.list.Cmds.Len())}
	out := e.asideEdges()
	mc := mathCtx{n: n, s: s, cw: style.Auto, anon: true}
	op := e.groupCore(n) != 0
	e.rowOf(&mc, n, !op, false)
	e.mathAbs(&mc)
	b.c1 = int32(e.list.Cmds.Len())
	b.in, b.laid = e.takeEdges(out), true
	b.w, b.h, b.asc = mc.cw, mc.asc+mc.desc, mc.asc
	return b
}

// isMtd reports whether n is an mtd table cell, whose math children Blink
// wraps in an anonymous row laid out as an atomic inline.
func (e *engine) isMtd(n dom.Ref) bool {
	d := e.doc
	return d.Kind(n) == dom.KindElement && d.NS(n) == dom.NSMathML && string(d.Name(n)) == "mtd" &&
		e.styleOf(n).Display == style.DisplayCell
}

// mtdRow lays out the anonymous row of mtd n across w at (x, y), centered
// if its text is and at its start otherwise, as Chrome aligns it, and
// returns its bottom.
func (e *engine) mtdRow(n dom.Ref, x, w, y float32) float32 {
	s := e.styleOf(n)
	ma, firstBase, hasFirst := e.mathAvail, e.firstBase, e.hasFirst
	e.mathAvail = w
	b := e.anonRow(n, s)
	e.mathAvail, e.firstBase, e.hasFirst = ma, firstBase, hasFirst
	off := float32(0)
	switch {
	case s.Align&style.AlignText == style.AlignCenter:
		off = max(luHalf(w-b.w), 0)
	case s.RTL():
		off = max(w-b.w, 0)
	}
	e.place(&b, x+off, y)
	e.base, e.hasBase = y+b.asc, true
	if !e.hasFirst {
		e.firstBase, e.hasFirst = e.base, true
	}
	return y + b.h
}

// mtdSizes is the width of mtd n's anonymous row, from a dry layout.
func (e *engine) mtdSizes(n dom.Ref) float32 {
	return e.sizeOf(n, e.mtdDry)
}

func (e *engine) mtdDry(n dom.Ref) float32 {
	m := e.markStream()
	dry, mk := e.dry, e.marker
	base, hasBase, firstBase, hasFirst := e.base, e.hasBase, e.firstBase, e.hasFirst
	e.dry = true
	b := e.anonRow(n, e.styleOf(n))
	e.dry, e.marker = dry, mk
	e.base, e.hasBase, e.firstBase, e.hasFirst = base, hasBase, firstBase, hasFirst
	e.rewind(m)
	return b.w
}

// groupCore is the core operator n's math children have as a group.
func (e *engine) groupCore(n dom.Ref) dom.Ref {
	core := dom.Ref(0)
	for c := e.mathFirst(n); c != 0; c = e.mathNext(c) {
		if e.spaceLike(c) {
			continue
		}
		if core != 0 {
			return 0
		}
		if core = e.coreOp(c); core == 0 {
			return 0
		}
	}
	return core
}

// rowOf lays out the math children of n as the row of mc's box, with
// their operators' spacing if spaced, centered across its border box if
// center. The stretchy operators among them cover the others, laid out
// first; one stretching in a row given a target covers that instead.
func (e *engine) rowOf(mc *mathCtx, n dom.Ref, spaced, center bool) {
	base := e.mboxes.Len()
	stretchy := false
	across := mc.t.wset && !mc.t.set
	for c := e.mathFirst(n); c != 0; c = e.mathNext(c) {
		if !across && e.blockStretchy(c) {
			stretchy = true
			e.pushBox(mbox{n: c, c0: -1})
			continue
		}
		var t mathTarget
		if across && e.inlineStretchy(c) {
			t = mc.t
		}
		e.pushBox(e.layChild(c, t))
	}
	if stretchy {
		t := mc.t
		if !t.set {
			t = mathTarget{set: true}
			all := true
			for i := base; i < e.mboxes.Len(); i++ {
				if b := e.mboxes.At(i); b.c0 >= 0 {
					t.asc, t.desc, all = max(t.asc, b.asc), max(t.desc, b.h-b.asc), false
				}
			}
			if all {
				for i := base; i < e.mboxes.Len(); i++ {
					asc, desc := e.unstretched(e.mboxes.At(i).n)
					t.asc, t.desc = max(t.asc, asc), max(t.desc, desc)
				}
			}
		}
		for i := base; i < e.mboxes.Len(); i++ {
			if b := e.mboxes.At(i); b.c0 < 0 {
				nb := e.layChild(b.n, t)
				*e.mboxes.At(i) = nb
			}
		}
	}
	var x, baseline, maxAsc, maxDesc, rowW float32
	for i := base; i < e.mboxes.Len(); i++ {
		b := e.mboxes.At(i)
		var ls, rs float32
		if spaced {
			if op, ok := e.embellished(b.n); ok {
				ls, rs = op.lspace, op.rspace
			}
		}
		x += b.m[style.Left] + ls
		a := b.ascent()
		baseline = max(baseline, a)
		b.px, b.py = x, b.m[style.Top]-a
		x += b.w + b.m[style.Right] + rs
		maxAsc = max(maxAsc, a+b.m[style.Top])
		maxDesc = max(maxDesc, b.h+b.m[style.Bottom]-a)
		rowW = max(rowW, x)
	}
	cw := e.width(mc, rowW)
	var off float32
	if center {
		off = max(luHalf(cw+mc.bx-rowW), 0)
	}
	for i := base; i < e.mboxes.Len(); i++ {
		b := e.mboxes.At(i)
		e.put(mc, b, mc.x+off+b.px, mc.y+baseline+b.py)
	}
	e.mboxes.Truncate(base)
	mc.asc, mc.desc = baseline, maxAsc+maxDesc-baseline
}

// inkMetrics is the ascent and descent of the ink of text in style s.
func (e *engine) inkMetrics(text []byte, s *style.Style) (asc, desc float32) {
	gs := e.shapeText(text, s, false, 0)
	top, bottom := float32(0), float32(0)
	any := false
	for i := range gs {
		g := &gs[i]
		size, syn := g.drawSize(s.Size)
		m := e.glyph(int(g.face), g.g, size, 0, 0, syn)
		if m.W <= 0 || m.H <= 0 {
			continue
		}
		t := float32(m.Top) - g.y
		b := t + float32(m.H)
		if !any {
			top, bottom, any = t, b, true
			continue
		}
		top, bottom = min(top, t), max(bottom, b)
	}
	return luT(-top), luT(bottom)
}

// mathToken lays out token element mc.n: text only, by the ink of its
// text, its line set on that; an operator that stretches or is large, as
// its glyph; and other content as a block.
func (e *engine) mathToken(mc *mathCtx) {
	n, s := mc.n, mc.s
	text, ok := e.textOnly(n)
	if !ok {
		e.tokenBlock(mc)
		return
	}
	if r, one := singleRune(text); one && string(e.doc.Name(n)) == "mo" {
		if op := e.opProps(n); op.flags&opStretchy != 0 || op.flags&opLargeOp != 0 && displayStyle(s) {
			f := e.fc.Face(e.face(s))
			if f.Index(r) != 0 {
				e.mathOperator(mc, op, text)
				return
			}
		}
	}
	asc, desc := e.inkMetrics(text, s)
	cw := mc.cw
	if cw == style.Auto {
		_, mx := e.flowSizes(n)
		cw = e.width(mc, mx)
	}
	c0 := e.list.Cmds.Len()
	e.hasBase = false
	var st strut
	out := e.asideEdges()
	e.flow(n, mc.x, cw, mc.y, &st)
	var dy float32
	if e.hasBase {
		dy = mc.y + asc - e.base
		e.shiftY(c0, e.list.Cmds.Len(), dy)
	}
	e.addEdges(e.takeEdges(out), 0, dy)
	mc.asc, mc.desc = asc, desc
}

// tokenBlock lays out token mc.n as a block: its baseline its first
// line's, or its bottom.
func (e *engine) tokenBlock(mc *mathCtx) {
	n := mc.n
	cw := mc.cw
	if cw == style.Auto {
		_, mx := e.flowSizes(n)
		cw = e.width(mc, mx)
	}
	e.hasFirst = false
	var st strut
	end := e.resolve(&st, e.flow(n, mc.x, cw, mc.y, &st))
	h := max(end-mc.y, 0)
	mc.asc, mc.desc = h, 0
	if e.hasFirst {
		mc.asc = e.firstBase - mc.y
		mc.desc = h - mc.asc
	}
}

// mathOperator lays out operator mc.n, which stretches or is large, as
// its glyph in the primary font, a variant or assembly of it from the
// font's MATH table: centered on the target it stretches to, or a large
// one on the axis. Its width is what Blink's min-max sizes give it, the
// glyph centered across.
func (e *engine) mathOperator(mc *mathCtx, op mathOp, text []byte) {
	s := mc.s
	mf := e.mathFont(s)
	axis := mf.axis
	if s.RTL() {
		text = e.mirrored(text)
	}
	gs := e.shapeText(text, s, false, 0)
	if len(gs) == 0 {
		e.width(mc, 0)
		return
	}
	gl := gs[0]
	var top, bottom float32
	if _, t, _, b, ok := e.ink(&gl, gl.g, s); ok {
		top, bottom = t, b
	}
	stretchy := op.flags&opStretchy != 0
	var tAsc, tDesc, target float32
	switch {
	case stretchy && op.vertical && mc.t.set:
		tAsc, tDesc = mc.t.asc, mc.t.desc
		if op.flags&opSymmetric != 0 {
			half := max(tAsc-axis, tDesc+axis)
			tAsc, tDesc = half+axis, half-axis
		}
		target = tAsc + tDesc
		unstretched := luT(bottom - top)
		minSize := max(e.mathLen(s, style.MathMinSize, unstretched), 0)
		maxSize := float32(math.MaxInt32) / 64
		if s.Ext != 0 && s.X(e.mem).MathLen[style.MathMaxSize] != style.Auto {
			maxSize = e.mathLen(s, style.MathMaxSize, unstretched)
		}
		maxSize = max(maxSize, minSize)
		switch {
		case target <= 0:
			tAsc = luHalf(minSize) + axis
			tDesc = minSize - tAsc
		case target < minSize:
			tAsc = luMulDiv(max(tAsc-axis, 0), minSize, target) + axis
			tDesc = minSize - tAsc
		case maxSize < target:
			tAsc = luMulDiv(max(tAsc-axis, 0), maxSize, target) + axis
			tDesc = maxSize - tAsc
		}
		target = tAsc + tDesc
	case stretchy && !op.vertical && mc.t.wset:
		target = mc.t.w
	case !stretchy:
		target = mf.get(font.MathDisplayOperatorMinHeight, 0)
	}
	vertical := op.vertical || !stretchy
	var w float32
	switch {
	case stretchy && op.vertical:
		w = e.stretchWidth(&gl, s)
	case stretchy:
		w = luT(e.stretch(&gl, s, false, 0).adv)
	}
	st := e.stretch(&gl, s, vertical, target)
	if !stretchy {
		w = luT(st.adv)
	}
	opAsc, opDesc := lu(st.asc), lu(st.desc)
	var delta float32
	switch {
	case op.vertical && stretchy:
		delta = luHalf((opAsc - opDesc) - (tAsc - tDesc))
	case op.flags&opLargeOp != 0 && op.flags&opSymmetric != 0:
		delta = luHalf((opAsc - opDesc) - 2*axis)
	}
	cw := e.width(mc, w)
	mc.asc, mc.desc = opAsc-delta, opDesc+delta
	e.mathIC = luT(st.ic)
	if s.Flags&style.Hidden == 0 {
		e.drawStretched(&st, s, mc.x+luHalf(cw-luT(st.adv)), mc.y+opAsc)
	}
}

// barPen is a fraction or radical bar: a rectangle Blink snaps to whole
// pixels, then lifts by half its height, recomputed where it moves.
type barPen struct {
	cmd        uint32
	x, y, w, t float32
}

// mathBar draws a bar at (x, y), w wide and t thick.
func (e *engine) mathBar(s *style.Style, x, y, w, t float32) {
	if s.Flags&style.Hidden != 0 || s.Color>>24 == 0 || e.dry {
		return
	}
	x0, y0, bw, bh := barRect(x, y, w, t)
	c := e.list.add(CmdRect, x0, y0, bw, bh, s.Color, 0)
	if e.bars.Cap() == 0 {
		e.bars = pagemem.NewVec[barPen](e.scratch, 8)
	}
	e.bars.Push(barPen{cmd: uint32(c), x: x, y: y, w: w, t: t})
}

// barRect is the rectangle Blink fills for a bar at (x, y), w wide and t
// thick: snapped to whole pixels, a size over 4/64px at least one, then
// lifted by half its height.
func barRect(x, y, w, t float32) (x0, y0, bw, bh int32) {
	x0, y0 = snap(x), snap(y)
	bw, bh = snapSize(x, w), snapSize(y, t)
	return x0, y0 - bh/2, bw, bh
}

// snapSize matches Blink's SnapSizeToPixel of size at pos.
func snapSize(pos, size float32) int32 {
	r := snap(pos+size) - snap(pos)
	if r == 0 && luRaw(size) > 4 {
		return 1
	}
	return max(r, 0)
}

// repenBars moves the bars among commands [c0, c1) dx right and dy down,
// under a whole pixel each, snapping them again.
func (e *engine) repenBars(c0, c1 int, dx, dy float32) {
	ps := e.bars.Slice()
	i, _ := slices.BinarySearchFunc(ps, uint32(c0), func(p barPen, c uint32) int { return cmp.Compare(p.cmd, c) })
	for ; i < len(ps) && ps[i].cmd < uint32(c1); i++ {
		p := &ps[i]
		c := e.list.Cmds.At(int(p.cmd))
		ox, oy, _, _ := barRect(p.x, p.y, p.w, p.t)
		p.x, p.y = p.x+dx, p.y+dy
		x0, y0, bw, bh := barRect(p.x, p.y, p.w, p.t)
		c.X += x0 - ox
		c.Y += y0 - oy
		c.W, c.H = bw, bh
	}
}

// mathFrac lays out fraction mc.n: its numerator over its denominator,
// both centered, around a bar on the math axis.
func (e *engine) mathFrac(mc *mathCtx) {
	n, s := mc.n, mc.s
	num := e.mathFirst(n)
	den := e.mathNext(num)
	nb := e.layChild(num, mathTarget{})
	db := e.layChild(den, mathTarget{})
	nAsc, nDesc, dAsc, dDesc := nb.ascent(), nb.descent(), db.ascent(), db.descent()
	mf := e.mathFont(s)
	display := displayStyle(s)
	t := max(e.mathLen(s, style.MathThickness, mf.get(font.MathFractionRuleThickness, mf.rt)), 0)
	var numShift, denShift float32
	if t != 0 {
		k := float32(1)
		if display {
			k = 3
		}
		numGap := mf.get(pick(display, font.MathFractionNumDisplayStyleGapMin, font.MathFractionNumeratorGapMin), mul(k, mf.rt))
		denGap := mf.get(pick(display, font.MathFractionDenomDisplayStyleGapMin, font.MathFractionDenominatorGapMin), numGap)
		numShift = max(mf.get(pick(display, font.MathFractionNumeratorDisplayStyleShiftUp, font.MathFractionNumeratorShiftUp), 0),
			mf.axis+luHalf(t)+numGap+nDesc)
		denShift = max(mf.get(pick(display, font.MathFractionDenominatorDisplayStyleShiftDown, font.MathFractionDenominatorShiftDown), 0),
			luHalf(t)+denGap+dAsc-mf.axis)
	} else {
		k := float32(3)
		if display {
			k = 7
		}
		gapMin := mf.get(pick(display, font.MathStackDisplayStyleGapMin, font.MathStackGapMin), mul(k, mf.rt))
		numShift = mf.get(pick(display, font.MathStackTopDisplayStyleShiftUp, font.MathStackTopShiftUp), 0)
		denShift = mf.get(pick(display, font.MathStackBottomDisplayStyleShiftDown, font.MathStackBottomShiftDown), 0)
		if gap := denShift - dAsc + numShift - nDesc; gap < gapMin {
			diff := gapMin - gap
			delta := luHalf(diff)
			numShift += delta
			denShift += diff - delta
		}
	}
	asc := max(max(numShift+nAsc, -denShift+dAsc), 0)
	desc := max(max(-numShift+nDesc, denShift+dDesc), 0)
	cw := e.width(mc, max(nb.mw(), db.mw()))
	e.put(mc, &nb, mc.x+nb.m[style.Left]+luHalf(cw-nb.mw()), mc.y+nb.m[style.Top]+asc-numShift-nAsc)
	e.put(mc, &db, mc.x+db.m[style.Left]+luHalf(cw-db.mw()), mc.y+db.m[style.Top]+asc+denShift-dAsc)
	if t > 0 {
		e.mathBar(s, mc.x, mc.y+asc-mf.axis, cw, t)
	}
	mc.asc, mc.desc = asc, desc
}

// luT64 is v in LayoutUnits, cut toward zero.
func luT64(v float64) float32 {
	return float32(int32(max(min(v*64, math.MaxInt32), math.MinInt32))) / 64
}

// mathRadical lays out msqrt mc.n, or mroot if index: the √ glyph, a bar
// over the base, and the index raised before it.
func (e *engine) mathRadical(mc *mathCtx, index bool) {
	n, s := mc.n, mc.s
	mf := e.mathFont(s)
	display := displayStyle(s)
	rt := mf.get(font.MathRadicalRuleThickness, mf.rt)
	gapFb := mul(5, mf.rt) / 4
	if display {
		gapFb = mf.rt + mf.xh/4
	}
	gap := mf.get(pick(display, font.MathRadicalDisplayStyleVerticalGap, font.MathRadicalVerticalGap), gapFb)
	extra := mf.get(font.MathRadicalExtraAscender, rt)
	var base, idx mbox
	if index {
		c := e.mathFirst(n)
		base = e.layChild(c, mathTarget{})
		idx = e.layChild(e.mathNext(c), mathTarget{})
	} else {
		base = e.anonRow(n, s)
	}
	baseAsc, baseDesc := base.ascent(), base.descent()
	var idxW, idxAsc, idxDesc, kb, ka float32
	if index {
		idxW, idxAsc, idxDesc = idx.mw(), idx.ascent(), idx.descent()
		kb = max(kern(&mf, font.MathRadicalKernBeforeDegree, 5, s), 0)
		ka = max(kern(&mf, font.MathRadicalKernAfterDegree, -10, s), -idxW)
	}
	var st stretched
	var opMax float32
	surd := false
	if mf.f.Index('√') != 0 {
		if gs := e.shapeText(sqrtSign, s, false, 0); len(gs) > 0 {
			surd = true
			gl := gs[0]
			opMax = e.stretchWidth(&gl, s)
			st = e.stretch(&gl, s, true, baseAsc+baseDesc+gap+rt)
		}
	}
	opW, opAsc := luT(st.adv), luT(st.asc)
	opH := luT(st.asc + st.desc)
	raise := float32(0)
	if index {
		pct := float32(0.6)
		if v, ok := mf.f.MathConstant(font.MathRadicalDegreeBottomRaisePercent, mf.px); ok {
			pct = v
		}
		raise = luMul(luT(pct), opH)
	}
	asc := baseAsc + gap + rt + extra
	desc := max(baseDesc, opH+extra-asc)
	if index {
		asc = max(asc, -desc+raise+idxDesc+idxAsc)
		desc = max(desc, desc-raise+idxDesc+idxAsc)
	}
	opX := idxW + kb + ka
	nat := opMax + base.mw()
	if index {
		nat += max(kb, 0) + idxW + ka
	}
	e.width(mc, nat)
	e.put(mc, &base, mc.x+opW+opX+base.m[style.Left], mc.y+base.m[style.Top]-baseAsc+asc)
	if index {
		e.put(mc, &idx, mc.x+idx.m[style.Left]+kb, mc.y+idx.m[style.Top]+asc+desc-raise-idxDesc-idxAsc)
	}
	start := base.m[style.Left]
	if s.RTL() {
		start = base.m[style.Right]
	}
	block := asc - gap - (base.asc + start)
	if surd && s.Flags&style.Hidden == 0 {
		e.drawStretched(&st, s, mc.flip(mc.x+opX, opW), mc.y+block+opAsc)
	}
	if rt > 0 {
		bw := base.w + base.m[style.Left] + base.m[style.Right]
		e.mathBar(s, mc.flip(mc.x+opX+opW, bw), mc.y+block, bw, rt)
	}
	mc.asc, mc.desc = asc, desc
}

var sqrtSign = []byte("√")

// kern is radical kern c, or k 18ths of the font size.
func kern(mf *mathFont, c int, k int, s *style.Style) float32 {
	if v, ok := mf.f.MathConstant(c, mf.px); ok {
		return luT(v)
	}
	return luT64(float64(k*pxSize(s)) / 18)
}

// mathPadded lays out mpadded mc.n: its content as a row, its ascent,
// descent and width as its attributes ask, moved by its lspace and
// voffset.
func (e *engine) mathPadded(mc *mathCtx) {
	s := mc.s
	b := e.anonRow(mc.n, s)
	cAsc, cDesc := b.asc, b.h-b.asc
	asc := cAsc
	if v := e.mathLen(s, style.MathHeight, -1); v >= 0 {
		asc = v
	}
	desc := cDesc
	if v := e.mathLen(s, style.MathDepth, -1); v >= 0 {
		desc = v
	}
	e.width(mc, b.w)
	ls := max(e.mathLen(s, style.MathLSpace, 0), 0)
	e.put(mc, &b, mc.x+ls, mc.y+asc-cAsc-e.mathLen(s, style.MathVOffset, 0))
	mc.asc, mc.desc = asc, desc
}

// validScripts reports whether scripts element n has the children its
// type asks for.
func (e *engine) validScripts(n dom.Ref, script uint8) bool {
	switch script {
	case scriptSub, scriptSup, scriptUnder, scriptOver:
		return e.mathCount(n) == 2
	case scriptSubSup, scriptUnderOver:
		return e.mathCount(n) == 3
	}
	c := e.mathFirst(n)
	if c == 0 || e.prescripts(c) {
		return false
	}
	even, found := true, false
	for c = e.mathNext(c); c != 0; c = e.mathNext(c) {
		if e.prescripts(c) {
			if !even || found {
				return false
			}
			found = true
			continue
		}
		even = !even
	}
	return even
}

func (e *engine) prescripts(n dom.Ref) bool { return string(e.doc.Name(n)) == "mprescripts" }

// movableBase reports whether under or over element n's base is an
// embellished operator with movable limits.
func (e *engine) movableBase(n dom.Ref) bool {
	op, ok := e.embellished(e.mathFirst(n))
	return ok && op.flags&opMovableLimits != 0
}

// smetrics is a script's or base's laid out box and its ascent and
// descent with its margins.
type smetrics struct {
	b         mbox
	asc, desc float32
	ok        bool
}

func (e *engine) layScript(c dom.Ref) smetrics {
	if c == 0 {
		return smetrics{}
	}
	b := e.layChild(c, mathTarget{})
	return smetrics{b: b, asc: b.asc + b.m[style.Top], desc: b.h - b.asc + b.m[style.Bottom], ok: true}
}

// mathScripts lays out msub, msup, msubsup and mmultiscripts mc.n, and an
// munder, mover or munderover whose base has movable limits outside
// display style, as Blink's MathScriptsLayoutAlgorithm: the scripts after
// the base, the prescripts before it, each pair a script space apart.
func (e *engine) mathScripts(mc *mathCtx, script uint8) {
	n, s := mc.n, mc.s
	base := e.mathFirst(n)
	// The pairs of scripts, sub then sup, in mboxes from pb; prescripts
	// from the pair at first.
	pb := e.mboxes.Len()
	var pres dom.Ref
	first := -1
	{
		var sub, sup dom.Ref
		even := true
		flush := func() {
			e.pushBox(mbox{n: sub})
			e.pushBox(mbox{n: sup})
			sub, sup = 0, 0
		}
		for c := e.mathNext(base); c != 0; c = e.mathNext(c) {
			switch script {
			case scriptSub, scriptUnder:
				sub = c
			case scriptSup, scriptOver:
				sup = c
			case scriptSubSup, scriptUnderOver:
				if sub == 0 {
					sub = c
				} else {
					sup = c
				}
			default:
				if e.prescripts(c) {
					first = (e.mboxes.Len() - pb) / 2
					pres = c
					continue
				}
				if sub == 0 {
					sub = c
				} else {
					sup = c
				}
				if even = !even; even {
					flush()
				}
			}
		}
		if script != scriptMulti || sub != 0 || sup != 0 {
			flush()
		}
	}
	pairs := (e.mboxes.Len() - pb) / 2
	var pm smetrics
	if pres != 0 {
		pm = e.layScript(pres)
	}
	sm := e.mboxes.Len()
	for i := range pairs {
		sub, sup := e.mboxes.At(pb+2*i).n, e.mboxes.At(pb+2*i+1).n
		subM, supM := e.layScript(sub), e.layScript(sup)
		e.pushScript(subM)
		e.pushScript(supM)
	}
	bm := e.layScript(base)
	mf := e.mathFont(s)
	xh := mf.xh
	subShiftDown := mf.get(font.MathSubscriptShiftDown, xh/3)
	supShiftUp := mf.get(font.MathSuperscriptShiftUp, xh)
	supShiftUpCramped := mf.get(font.MathSuperscriptShiftUpCramped, xh)
	subDropMin := mf.get(font.MathSubscriptBaselineDropMin, xh/2)
	supDropMax := mf.get(font.MathSuperscriptBaselineDropMax, xh/2)
	subSupGapMin := mf.get(font.MathSubSuperscriptGapMin, float32(pxSize(s)/5))
	supBottomMin := mf.get(font.MathSuperscriptBottomMin, xh/4)
	subTopMax := mf.get(font.MathSubscriptTopMax, 4*xh/5)
	supBottomMaxWithSub := mf.get(font.MathSuperscriptBottomMaxWithSubscript, 4*xh/5)
	var subShift, supShift, mAsc, mDesc float32
	if script == scriptSub || script == scriptSubSup || script == scriptMulti || script == scriptUnder {
		subShift = max(subShiftDown, bm.desc+subDropMin)
	}
	shiftUp := supShiftUp
	if script == scriptSup || script == scriptSubSup || script == scriptMulti || script == scriptOver {
		if s.Math&style.MathShiftCompact != 0 {
			shiftUp = supShiftUpCramped
		}
		supShift = max(shiftUp, bm.asc-supDropMax)
	}
	get := func(i int) (sub, sup smetrics) {
		return e.scriptAt(sm + 2*i), e.scriptAt(sm + 2*i + 1)
	}
	switch script {
	case scriptSub, scriptUnder:
		sub, _ := get(0)
		mDesc = sub.desc
		subShift = max(subShift, sub.asc-subTopMax)
	case scriptSup, scriptOver:
		_, sup := get(0)
		mAsc = sup.asc
		supShift = max(supShift, supBottomMin+sup.desc)
	default:
		for i := range pairs {
			sub, sup := get(i)
			if !sub.ok && !sup.ok {
				continue
			}
			mAsc = max(mAsc, sup.asc)
			mDesc = max(mDesc, sub.desc)
			ss := max(subShiftDown, bm.desc+subDropMin)
			ss = max(ss, sub.asc-subTopMax)
			ps := max(shiftUp, bm.asc-supDropMax)
			ps = max(ps, supBottomMin+sup.desc)
			g := (ss - sub.asc) + (ps - sup.desc)
			if g < subSupGapMin {
				if delta := supBottomMaxWithSub - (ps - sup.desc); delta > 0 {
					delta = min(delta, subSupGapMin-g)
					ps += delta
					g += delta
				}
				if g < subSupGapMin {
					ss += subSupGapMin - g
				}
			}
			subShift = max(subShift, ss)
			supShift = max(supShift, ps)
		}
	}
	asc := max(max(bm.asc, mAsc+supShift), 0)
	desc := max(max(bm.desc, mDesc+subShift), 0)
	space := mf.get(font.MathSpaceAfterScript, float32(pxSize(s)/5))
	// The width is Blink's min-content: the base, then each pair of
	// scripts as wide as the widest script so far, a space after each.
	nat := bm.b.mw()
	switch script {
	case scriptSub, scriptUnder, scriptSup, scriptOver:
		sub, sup := get(0)
		if sub.ok {
			nat += sub.b.mw()
		} else if sup.ok {
			nat += sup.b.mw()
		}
		nat += space
	default:
		var pair float32
		for i := range pairs {
			sub, sup := get(i)
			if !sub.ok {
				continue
			}
			pair = max(pair, sub.b.mw())
			if !sup.ok {
				continue
			}
			pair = max(pair, sup.b.mw())
			nat += pair + space
		}
	}
	e.width(mc, nat)
	x := float32(0)
	if pres != 0 {
		for i := max(first, 0); i < pairs; i++ {
			sub, sup := get(i)
			x += space + max(sub.b.w, sup.b.w)
			if sub.ok {
				e.placeScript(mc, sm+2*i, mc.x+x-sub.b.w+sub.b.m[style.Left], mc.y+asc+subShift-sub.asc+sub.b.m[style.Top])
			}
			if sup.ok {
				e.placeScript(mc, sm+2*i+1, mc.x+x-sup.b.w+sup.b.m[style.Left], mc.y+asc-supShift-sup.asc+sup.b.m[style.Top])
			}
		}
	} else {
		first = pairs
	}
	x += bm.b.m[style.Left]
	e.put(mc, &bm.b, mc.x+x, mc.y+asc-bm.asc+bm.b.m[style.Top])
	if pres != 0 {
		e.put(mc, &pm.b, mc.x+x, mc.y+asc-pm.asc+pm.b.m[style.Top])
	}
	x += bm.b.w + bm.b.m[style.Right]
	ic := min(bm.b.w, bm.b.ic)
	for i := 0; i < first; i++ {
		sub, sup := get(i)
		if sub.ok {
			e.placeScript(mc, sm+2*i, mc.x+max(x+sub.b.m[style.Left]-ic, 0), mc.y+asc+subShift-sub.asc+sub.b.m[style.Top])
		}
		if sup.ok {
			e.placeScript(mc, sm+2*i+1, mc.x+x+sup.b.m[style.Left], mc.y+asc-supShift-sup.asc+sup.b.m[style.Top])
		}
		x += space + max(sub.b.w, sup.b.w)
	}
	e.mboxes.Truncate(pb)
	mc.asc, mc.desc = asc, desc
}

// pushScript keeps a script's metrics in mboxes: its box, with its ascent
// and descent in px and py, and n 0 if there is none.
func (e *engine) pushScript(m smetrics) {
	b := m.b
	if !m.ok {
		b = mbox{}
	}
	b.px, b.py = m.asc, m.desc
	e.pushBox(b)
}

func (e *engine) scriptAt(i int) smetrics {
	b := *e.mboxes.At(i)
	if b.n == 0 {
		return smetrics{}
	}
	return smetrics{b: b, asc: b.px, desc: b.py, ok: true}
}

func (e *engine) placeScript(mc *mathCtx, i int, x, y float32) {
	e.put(mc, e.mboxes.At(i), x, y)
}

// mathUnderOver lays out munder, mover and munderover mc.n: the over
// script above the base and the under script below, each centered.
func (e *engine) mathUnderOver(mc *mathCtx, script uint8) {
	n, s := mc.n, mc.s
	base := e.mathFirst(n)
	var under, over dom.Ref
	switch c := e.mathNext(base); script {
	case scriptUnder:
		under = c
	case scriptOver:
		over = c
	default:
		under, over = c, e.mathNext(c)
	}
	bop, isOp := e.embellished(base)
	large := isOp && bop.flags&opLargeOp != 0
	across := isOp && bop.flags&opStretchy != 0 && !bop.vertical
	mf := e.mathFont(s)
	var underGap, overGap, underShift, overShift, underExtra, overExtra, accentBase float32
	fallback := false
	switch {
	case large:
		underGap, overGap = mf.get(font.MathLowerLimitGapMin, 0), mf.get(font.MathUpperLimitGapMin, 0)
		underShift, overShift = mf.get(font.MathLowerLimitBaselineDropMin, 0), mf.get(font.MathUpperLimitBaselineRiseMin, 0)
	case across:
		underGap, overGap = mf.get(font.MathStretchStackGapBelowMin, 0), mf.get(font.MathStretchStackGapAboveMin, 0)
		underShift, overShift = mf.get(font.MathStretchStackBottomShiftDown, 0), mf.get(font.MathStretchStackTopShiftUp, 0)
	default:
		underGap = mf.get(font.MathUnderbarVerticalGap, mul(3, mf.rt))
		overGap = mf.get(font.MathOverbarVerticalGap, mul(3, mf.rt))
		underExtra = mf.get(font.MathUnderbarExtraDescender, mf.rt)
		overExtra = mf.get(font.MathOverbarExtraAscender, mf.rt)
		accentBase = mf.get(font.MathAccentBaseHeight, mf.xh/2)
		fallback = true
	}
	// The children that stretch across stretch to the widest of the
	// others, or of themselves unstretched if all do; a base that does
	// takes what the box was given.
	inherits := mc.t.set || mc.t.wset
	var bb, ob, ub mbox
	var wide float32
	all := true
	for _, c := range [3]dom.Ref{base, over, under} {
		if c == 0 || e.inlineStretchy(c) {
			continue
		}
		all = false
		var t mathTarget
		if c == base && mc.t.set && e.blockStretchy(base) {
			t = mc.t
		}
		b := e.layChild(c, t)
		wide = max(wide, b.w)
		switch c {
		case base:
			bb = b
		case over:
			ob = b
		default:
			ub = b
		}
	}
	if all {
		for _, c := range [3]dom.Ref{base, over, under} {
			if c == 0 || c == base && inherits {
				continue
			}
			mk := e.markStream()
			dry := e.dry
			e.dry = true
			wide = max(wide, e.layChild(c, mathTarget{w: 0, wset: true}).w)
			e.dry = dry
			e.rewind(mk)
		}
	}
	for _, c := range [3]dom.Ref{base, over, under} {
		if c == 0 || !e.inlineStretchy(c) {
			continue
		}
		t := mathTarget{w: wide, wset: true}
		if c == base && inherits {
			t = mathTarget{}
			if mc.t.wset && !mc.t.set {
				t = mc.t
			}
		}
		b := e.layChild(c, t)
		switch c {
		case base:
			bb = b
		case over:
			ob = b
		default:
			ub = b
		}
	}
	baseAsc := bb.asc
	var asc, overY float32
	if over != 0 {
		asc += overExtra + ob.m[style.Top]
		overY = asc
		if fallback {
			asc += ob.h
			if e.accent(n, "accent") {
				if baseAsc < accentBase {
					asc += accentBase - baseAsc
				}
			} else {
				asc += overGap
			}
		} else {
			asc += max(ob.h+overGap, ob.asc+overShift)
		}
		asc += ob.m[style.Bottom]
	}
	asc += bb.m[style.Top]
	baseY := asc
	asc = max(asc+baseAsc, 0)
	desc := bb.h - baseAsc + bb.m[style.Bottom]
	var underY float32
	if under != 0 {
		desc += ub.m[style.Top]
		if fallback {
			if !e.accent(n, "accentunder") {
				desc += underGap
			}
		} else {
			desc += max(underGap, underShift-ub.asc)
		}
		underY = asc + desc
		desc += ub.h + underExtra + ub.m[style.Bottom]
	}
	desc = max(desc, 0)
	nat := bb.mw()
	if over != 0 {
		nat = max(nat, ob.mw())
	}
	if under != 0 {
		nat = max(nat, ub.mw())
	}
	cw := e.width(mc, nat)
	center := func(b *mbox) float32 { return mc.x + b.m[style.Left] + luHalf(cw-b.mw()) }
	if over != 0 {
		e.put(mc, &ob, center(&ob), mc.y+overY)
	}
	e.put(mc, &bb, center(&bb), mc.y+baseY)
	if under != 0 {
		e.put(mc, &ub, center(&ub), mc.y+underY)
	}
	mc.asc, mc.desc = asc, desc
}

// inlineStretchy reports whether math child n is an embellished operator
// that stretches across.
func (e *engine) inlineStretchy(n dom.Ref) bool {
	op, ok := e.embellished(n)
	return ok && op.flags&opStretchy != 0 && !op.vertical
}

// accent reports whether boolean attribute name of n is true.
func (e *engine) accent(n dom.Ref, name string) bool {
	v, ok := e.doc.Attr(n, name)
	return ok && equalFoldASCII(v, "true")
}
