package layout

import (
	"cmp"
	"fmt"
	"math"
	"math/bits"
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Flex containers follow CSS Flexible Box Layout Level 1, section 9. A
// container's items and lines are records in the scratch Vecs above those of
// the containers around it. Sizing lays items out dry, rewinding their
// commands; then, unless the container is itself being measured, each item
// is laid out once more at its final size and place, in order-modified
// document order, which is also the order they paint in. Items paint as
// atomic inlines do.

type flexKind uint8

const (
	flexBlock flexKind = iota // a block container or a flex container
	flexText                  // an anonymous item around a run of text
	flexReplaced
	flexTable
)

// An item's auto margins: the left or top one (0) and the right or bottom
// one (1) on each axis.
const (
	autoMain0 = 1 << iota
	autoMain1
	autoCross0
	autoCross1
)

// posInf is past every size: no maximum.
const posInf = 1e30

type flexItem struct {
	node, end       dom.Ref // the element, or the run of text nodes [node, end)
	idx, order      int32   // index among the container's children; order
	ordinal         int32   // a list item's number
	kind            flexKind
	auto            uint8
	align           style.BoxAlign // used align-self
	frozen, stretch bool
	hasAsc          bool
	_               [2]uint8
	grow, shrink    float32
	mm0, mm1        float32 // main-axis margins, left or top first
	cm0, cm1        float32 // cross-axis margins
	mpb, cpb        float32 // padding and border along each axis
	base, hyp       float32 // flex base size and hypothetical main size, content box
	minM, maxM      float32
	main, viol      float32 // target main size and its min/max violation
	cross           float32 // cross size, content box
	asc             float32 // baseline from the border-box top
	last            float32 // last baseline from the border-box top, or its bottom
	pm, pc          float32 // margin-box offsets in the content box, along each axis
}

// outer is the item's margin-box main size.
func (it *flexItem) outer() float32 { return it.main + it.mpb + it.mm0 + it.mm1 }

func (it *flexItem) outerCross() float32 { return it.cross + it.cpb + it.cm0 + it.cm1 }

// ascent is the item's baseline from its cross-axis margin edge, synthesized
// from the border box's bottom when its content has none.
func (it *flexItem) ascent() float32 {
	if it.hasAsc {
		return it.cm0 + it.asc
	}
	return it.cm0 + it.cross + it.cpb
}

// descent is the item's last baseline from its cross-axis margin edge
// at the end.
func (it *flexItem) descent() float32 {
	if it.hasAsc {
		return it.cm1 + it.cross + it.cpb - it.last
	}
	return it.cm1
}

type flexLine struct {
	start, end int32   // its items
	cross, asc float32 // cross size and its baseline-aligned items' largest ascent
	desc       float32 // its last-baseline-aligned items' largest descent
	pos        float32 // offset of its left or top edge
}

// flexBox is one container's layout parameters.
type flexBox struct {
	n                       dom.Ref
	s                       *style.Style
	x                       *style.Ext // s's
	row, rev, wrap, wrapRev bool       // rev and wrapRev: the axes run right to left or bottom to top
	mainL, crossL           bool       // the axes are reversed by flex-direction and flex-wrap, so start is their end
	colRTL                  bool       // a column in right-to-left text: start is the right
	mainDefinite            bool
	w                       float32 // content width
	main, cross             float32 // inner sizes, style.Auto while indefinite
	avail                   float32 // where lines break
	mainGap, crossGap       float32
	b0, l0                  int // its items and lines
}

// anonItem is the style of an anonymous flex item.
var anonItem = func() style.Style {
	s := style.Root()
	s.Border = [4]float32{}
	return s
}()

func (e *engine) itemStyle(it *flexItem) *style.Style {
	if it.kind == flexText {
		return &anonItem
	}
	return e.styleOf(it.node)
}

// flexLayout lays out the items of flex container n in its content box at
// x, width w, from y; e.cbh is its definite content height or style.Auto.
// It returns the bottom of the content box.
func (e *engine) flexLayout(n dom.Ref, x, w, y float32) float32 {
	ratioMain, hasRatioMain := e.ratioMain, e.hasRatioMain
	e.hasRatioMain = false
	mark := e.binds.Len()
	for c := e.doc.FirstChild(n); c != 0; c = e.doc.Next(c) {
		e.bind(c, w, e.cbh)
	}
	defer e.unbind(mark)
	s := e.styleOf(n)
	dir := s.Flex & style.FlexDirection
	f := flexBox{n: n, s: s, x: s.X(e.mem), row: dir < style.FlexColumn, mainL: dir&1 != 0,
		wrap: s.Flex&style.FlexWrap != 0, crossL: s.Flex&style.FlexWrapReverse != 0,
		w: w, b0: e.fitems.Len(), l0: e.flines.Len()}
	// The inline axis runs from the right in right-to-left text.
	f.rev, f.wrapRev = f.mainL, f.crossL
	if s.RTL() {
		if f.row {
			f.rev = !f.rev
		} else {
			f.wrapRev, f.colRTL = !f.wrapRev, true
		}
	}
	colGap := style.Resolve(f.x.ColumnGap, s.Flex&style.FlexPctColumnGap != 0, w)
	rowGap := f.x.RowGap
	if s.Flex&style.FlexPctRowGap != 0 {
		rowGap = 0
		if e.cbh != style.Auto {
			rowGap = f.x.RowGap * e.cbh / 100
		}
	}
	// Blink keeps gaps in 64ths of a pixel, cut down.
	colGap, rowGap = lu(colGap), lu(rowGap)
	if f.row {
		f.main, f.cross, f.mainGap, f.crossGap, f.avail = w, e.cbh, colGap, rowGap, w
	} else {
		f.main, f.cross, f.mainGap, f.crossGap, f.avail = e.cbh, w, rowGap, colGap, e.cbh
		if f.main == style.Auto {
			_, f.avail = minMaxHeight(s)
			if hasRatioMain {
				f.avail = ratioMain
			}
		}
	}
	f.mainDefinite = f.main != style.Auto
	if !f.wrap {
		f.avail = posInf
	}
	e.flexCollect(&f)
	e.flexSizeItems(&f)
	e.flexLines(&f)
	if !f.mainDefinite {
		var longest float32
		for l := f.l0; l < e.flines.Len(); l++ {
			ln := *e.flines.At(l)
			used := f.mainGap * float32(ln.end-ln.start-1)
			for i := ln.start; i < ln.end; i++ {
				it := e.fitems.At(int(i))
				used += it.hyp + it.mpb + it.mm0 + it.mm1
			}
			longest = max(longest, used)
		}
		f.main = clampHeight(s, longest)
	}
	for l := f.l0; l < e.flines.Len(); l++ {
		e.resolveFlexible(&f, *e.flines.At(l))
	}
	if f.row {
		e.flexMeasureRow(&f)
	} else {
		e.flexRatioCross(&f)
	}
	cross := e.flexCross(&f)
	e.flexMain(&f)
	h := f.main
	if f.row {
		h = cross
	}
	base, hasBase := e.flexBaseline(&f)
	if !e.dry {
		e.flexEmit(&f, x, y, h)
	}
	if hasBase {
		e.base, e.hasBase = y+base, true
		if !e.hasFirst {
			e.firstBase, e.hasFirst = y+base, true
		}
	}
	e.fitems.Truncate(f.b0)
	e.flines.Truncate(f.l0)
	return y + h
}

// flexItemBox reports whether child c of a flex container is an element
// with a box of its own. A <br> is not: Blink lays it out as text, a line
// break in the run of text around it.
func (e *engine) flexItemBox(f *flexBox, c dom.Ref) bool {
	return e.isElement(c) && !e.doc.IsHTML(c, dom.TagBr) && !e.skipped(f.n, c) && !e.isLegendOf(f.n, c)
}

// inRun reports whether child c of a flex or grid container goes in the
// run of text it is in: text, or a <br>.
func (e *engine) inRun(parent, c dom.Ref) bool {
	return (e.doc.Kind(c) == dom.KindText || e.doc.IsHTML(c, dom.TagBr)) && !e.skipped(parent, c)
}

// flexCollect lists the container's in-flow items, each run of text with
// content as an anonymous item, sorted by order.
func (e *engine) flexCollect(f *flexBox) {
	d := e.doc
	idx := int32(0)
	reorder := false
	counter := e.listCounter(f.n)
	for c := d.FirstChild(f.n); c != 0; {
		if e.flexItemBox(f, c) {
			cs := e.styleOf(c)
			if !e.outOfFlow(cs) {
				kind := flexBlock
				switch {
				case e.isReplaced(c):
					kind = flexReplaced
				case cs.Display == style.DisplayTable || cs.Display == style.DisplayInlineTable:
					kind = flexTable
				}
				it := flexItem{node: c, idx: idx, order: cs.X(e.mem).Order, kind: kind}
				if cs.Display == style.DisplayListItem {
					it.ordinal = int32(counter.next(d, c))
				}
				e.fitems.Push(it)
				reorder = reorder || it.order != 0
			}
			c = d.Next(c)
			idx++
			continue
		}
		start, at := c, idx
		base := e.items.Len()
		e.inSpace = true
		for ; c != 0 && !e.flexItemBox(f, c); c = d.Next(c) {
			if e.inRun(f.n, c) {
				e.collect(c)
			}
			idx++
		}
		if e.hasContent(base, e.items.Len()) && !e.whiteRun(start, c) {
			e.fitems.Push(flexItem{node: start, end: c, idx: at, kind: flexText})
		}
		e.items.Truncate(base)
	}
	if reorder {
		slices.SortStableFunc(e.fitems.Slice()[f.b0:], func(a, b flexItem) int { return cmp.Compare(a.order, b.order) })
	}
}

// flexSizeItems finds each item's margins, alignment, flex base size and
// hypothetical main size, and in a column its cross size.
func (e *engine) flexSizeItems(f *flexBox) {
	for i := f.b0; i < e.fitems.Len(); i++ {
		it := *e.fitems.At(i)
		is := e.itemStyle(&it)
		m, fl := is.Margin, is.Flags
		var a uint8
		set := func(flag uint32, bit uint8) {
			if fl&flag != 0 {
				a |= bit
			}
		}
		if f.row {
			it.mm0, it.mm1, it.cm0, it.cm1 = m[style.Left], m[style.Right], m[style.Top], m[style.Bottom]
			it.mpb, it.cpb = hExtra(is), vExtra(is)
			set(style.AutoLeft, autoMain0)
			set(style.AutoRight, autoMain1)
			set(style.AutoMarginTop, autoCross0)
			set(style.AutoMarginBottom, autoCross1)
		} else {
			it.mm0, it.mm1, it.cm0, it.cm1 = m[style.Top], m[style.Bottom], m[style.Left], m[style.Right]
			it.mpb, it.cpb = vExtra(is), hExtra(is)
			set(style.AutoMarginTop, autoMain0)
			set(style.AutoMarginBottom, autoMain1)
			set(style.AutoLeft, autoCross0)
			set(style.AutoRight, autoCross1)
		}
		it.auto = a
		ix := is.X(e.mem)
		it.grow, it.shrink = ix.Grow, ix.Shrink
		align := ix.AlignSelf
		if align == style.BoxNormal {
			align = f.x.AlignItems
		}
		switch align {
		case style.BoxNormal:
			align = style.BoxStretch
		case style.BoxLastBaseline:
			if !f.row || a&(autoCross0|autoCross1) != 0 {
				align = style.BoxFlexEnd
			}
		case style.BoxBaseline:
			if !f.row || a&(autoCross0|autoCross1) != 0 {
				align = style.BoxFlexStart
			}
		}
		it.align = align
		crossAuto := specWidth(is, f.w) == style.Auto && is.Flags&style.FitContent == 0
		if f.row {
			crossAuto = e.specHeight(is) == style.Auto && !e.fitHeight(is)
		}
		r, border := e.ratio(is)
		if it.kind == flexReplaced {
			r = 0
		}
		it.stretch = align == style.BoxStretch && crossAuto && a&(autoCross0|autoCross1) == 0 && it.kind != flexTable
		stretched := float32(style.Auto)
		if f.row && r > 0 && crossAuto {
			// Stretched to a definite cross size, the ratio takes its width
			// from that; otherwise its height from its width.
			if it.stretch && f.cross != style.Auto && !f.wrap {
				stretched = max(f.cross-it.cm0-it.cm1-it.cpb, 0)
			} else {
				it.stretch = false
			}
		}

		autoMin := !scrolls(is)
		var content, minContent float32
		basis := ix.Basis
		switch {
		case ix.CalcSet&(1<<style.SlotBasis) != 0:
			if f.mainDefinite {
				basis = max(ix.CalcAt(e.mem, style.SlotBasis, f.main), 0)
			}
		case basis >= 0 && is.Flex&style.FlexPctBasis != 0:
			basis = style.BasisContent
			if f.mainDefinite {
				basis = ix.Basis * f.main / 100
			}
		}
		if f.row {
			it.minM, it.maxM = minMaxWidth(is, f.w)
			if lo, hi := e.sizeKw(is, style.SlotMinWidth), e.sizeKw(is, style.SlotMaxWidth); lo|hi != 0 {
				c0, c1 := e.itemSizes(f, &it, is)
				if hi != 0 {
					it.maxM = kwSize(hi, c0, c1)
				}
				if lo != 0 {
					it.minM = kwSize(lo, c0, c1)
				}
			}
			autoMin = autoMin && fl&style.AutoMinWidth != 0
			h := e.specHeight(is)
			if h == style.Auto {
				h = stretched
			}
			if basis == style.Auto {
				basis = specWidth(is, f.w)
				if basis == style.Auto && r > 0 && h != style.Auto {
					basis = ratioWidth(is, r, border, h)
				}
			} else if basis >= 0 && fl&style.BorderBox != 0 {
				basis = max(basis-it.mpb, 0)
			}
			if basis < 0 || autoMin {
				minContent = style.Auto
				if r > 0 {
					minContent = e.ratioAutoWidth(it.node, is, h)
					content = minContent
				}
				if minContent == style.Auto {
					minContent, content = e.itemSizes(f, &it, is)
					if r > 0 {
						minContent = e.ratioClampWidth(is, minContent, h)
						content = e.ratioClampWidth(is, content, h)
					}
				}
			}
		} else {
			it.minM, it.maxM = minMaxHeight(is)
			autoMin = autoMin && fl&style.AutoMinHeight != 0
			cw := specWidth(is, f.w)
			if cw == style.Auto {
				avail := max(f.w-it.cm0-it.cm1-it.cpb, 0)
				if it.stretch && !f.wrap {
					cw = avail
				} else {
					mn, mx := e.itemSizes(f, &it, is)
					cw = e.fitWidth(is, mn, mx, avail)
				}
			}
			mn, mx := minMaxWidth(is, f.w)
			it.cross = clampTo(cw, mn, mx)
			if lo, hi := e.sizeKw(is, style.SlotMinWidth), e.sizeKw(is, style.SlotMaxWidth); lo|hi != 0 {
				c0, c1 := e.itemSizes(f, &it, is)
				it.cross = kwLimit(lo, hi, c0, c1, it.cross)
			}
			if basis == style.Auto {
				basis = e.heightOf(is)
				if basis == style.Auto && r > 0 {
					basis = ratioHeight(is, r, border, it.cross)
				}
			} else if basis >= 0 && fl&style.BorderBox != 0 {
				basis = max(basis-it.mpb, 0)
			}
			*e.fitems.At(i) = it
			_, ext, asc, has := e.measureItem(f, i, it.cross, style.Auto)
			content, minContent = ext, ext
			if r > 0 {
				content = e.ratioFloor(is, ratioHeight(is, r, border, it.cross), ext)
				minContent = clampTo(content, ratioHeight(is, r, border, mn), ratioHeight(is, r, border, mx))
			}
			it.asc, it.hasAsc = asc, has
		}
		if basis < 0 {
			basis = content
			if f.row && ix.Basis == style.Auto && e.sizeKw(is, style.SlotWidth) == style.SizeMinContent {
				basis = minContent
			}
		}
		if ix.Basis == style.Auto {
			if f.row && is.Width == style.Auto {
				basis = e.sized(is, style.SlotWidth, basis)
			} else if !f.row && is.Height == style.Auto {
				basis = e.sized(is, style.SlotHeight, basis)
			}
		}
		it.base = basis
		if autoMin {
			sugg := minContent
			spec := specWidth(is, f.w)
			if !f.row {
				spec = e.heightOf(is)
			}
			if spec != style.Auto {
				sugg = min(sugg, spec)
			}
			slot := style.SlotMinWidth
			if !f.row {
				slot = style.SlotMinHeight
			}
			it.minM = min(max(e.sized(is, slot, sugg), it.minM), it.maxM)
		}
		it.hyp = clampTo(it.base, it.minM, it.maxM)
		*e.fitems.At(i) = it
	}
}

func clampTo(v, mn, mx float32) float32 { return max(min(v, mx), mn, 0) }

// minMaxWidth is s's min-width and max-width as content widths in a
// containing block of width cw; posInf if there is no maximum.
func minMaxWidth(s *style.Style, cw float32) (mn, mx float32) {
	bb := hSizing(s)
	mx = posInf
	if v := style.Resolve(s.MaxWidth, s.Flags&style.PctMaxWidth != 0, cw); v != style.Auto {
		mx = max(v-bb, 0)
	}
	return max(style.Resolve(s.MinWidth, s.Flags&style.PctMinWidth != 0, cw)-bb, 0), mx
}

// minMaxHeight is s's min-height and max-height as content heights.
func minMaxHeight(s *style.Style) (mn, mx float32) {
	bb := vSizing(s)
	mx = posInf
	if s.MaxHeight >= 0 {
		mx = max(s.MaxHeight-bb, 0)
	}
	return max(s.MinHeight-bb, 0), mx
}

// whiteRun reports whether the text of children [from, to) of a flex or
// grid container is all white space, without a <br>, which makes no
// anonymous item whatever white-space says.
func (e *engine) whiteRun(from, to dom.Ref) bool {
	for c := from; c != to; c = e.doc.Next(c) {
		switch {
		case e.doc.Kind(c) == dom.KindText && !blank(e.doc.Data(c)):
			return false
		case e.doc.IsHTML(c, dom.TagBr) && e.styleOf(c).Display != style.DisplayNone:
			return false
		}
	}
	return true
}

// collectRun collects the inline items of anonymous item it and returns
// where they start.
func (e *engine) collectRun(f *flexBox, it *flexItem) int {
	base := e.items.Len()
	e.inSpace = true
	for c := it.node; c != it.end; c = e.doc.Next(c) {
		if e.inRun(f.n, c) {
			e.collect(c)
		}
	}
	return base
}

// itemSizes is an item's min-content and max-content content width.
func (e *engine) itemSizes(f *flexBox, it *flexItem, is *style.Style) (mn, mx float32) {
	switch it.kind {
	case flexText:
		base := e.collectRun(f, it)
		mn, mx = e.runSizes(base, e.items.Len(), 0)
		e.items.Truncate(base)
		return mn, mx
	case flexReplaced:
		// Its content sizes are its own, whatever its width.
		t := *is
		t.Width = style.Auto
		t.Flags &^= style.PctWidth
		w, _ := e.replacedSize(it.node, &t, f.w)
		mn = w
		switch e.doc.Tag(it.node) {
		case dom.TagProgress, dom.TagMeter:
			mn = 0
		case dom.TagInput:
			if style.InputType(e.doc, it.node) == "color" && !is.X(e.mem).NoAppearance {
				mn = colorWell
			}
		}
		// A text field, menu, range or file input can shrink to its
		// percentage width resolved against zero.
		if zero, pct := e.widthAtZero(is); pct && e.compressible(it.node) {
			mn = max(zero-hSizing(is), 0)
		}
		return mn, w
	case flexTable:
		a, b := e.tableSizes(it.node)
		hx := hExtra(is)
		return max(a-hx, 0), max(b-hx, 0)
	}
	return e.contentSizes(it.node)
}

// colorWell is the least content width of a color input: its swatch's
// insets and edges, the swatch itself shrinking to nothing.
const colorWell = 6

// widthAtZero is s's width with its percentage resolved against zero, and
// whether it has one.
func (e *engine) widthAtZero(s *style.Style) (float32, bool) {
	if s.Flags&style.PctWidth != 0 {
		return 0, true
	}
	if s.Ext == 0 {
		return 0, false
	}
	x := s.X(e.mem)
	if x.CalcSet&(1<<style.SlotWidth) == 0 {
		return 0, false
	}
	v := x.CalcAt(e.mem, style.SlotWidth, 0)
	return max(style.LU(v), 0), v != x.CalcAt(e.mem, style.SlotWidth, 1000)
}

// compressible reports whether n is a text field, menu, range or file
// input, whose min-content width a percentage width sets.
func (e *engine) compressible(n dom.Ref) bool {
	switch e.doc.Tag(n) {
	case dom.TagTextarea, dom.TagSelect:
		return true
	case dom.TagInput:
		switch style.InputType(e.doc, n) {
		case "text", "search", "url", "tel", "email", "password", "number", "range", "file":
			return true
		}
	}
	return false
}

// flexLines breaks the items into lines.
func (e *engine) flexLines(f *flexBox) {
	start := f.b0
	var used float32
	for i := f.b0; i < e.fitems.Len(); i++ {
		it := e.fitems.At(i)
		o := it.hyp + it.mpb + it.mm0 + it.mm1
		if i > start && used+f.mainGap+o > f.avail+0.01 {
			e.flines.Push(flexLine{start: int32(start), end: int32(i)})
			start, used = i, o
			continue
		}
		if i > start {
			used += f.mainGap
		}
		used += o
	}
	if start < e.fitems.Len() {
		e.flines.Push(flexLine{start: int32(start), end: int32(e.fitems.Len())})
	}
}

// resolveFlexible sets the main sizes of line ln's items (section 9.7).
func (e *engine) resolveFlexible(f *flexBox, ln flexLine) {
	items := e.fitems.Slice()[ln.start:ln.end]
	extra := f.mainGap * float32(len(items)-1)
	var sum float32
	for i := range items {
		it := &items[i]
		extra += it.mpb + it.mm0 + it.mm1
		sum += it.hyp
	}
	grow := sum+extra < f.main
	factor := func(it *flexItem) float32 {
		if grow {
			return it.grow
		}
		return it.shrink
	}
	for i := range items {
		it := &items[i]
		it.main = it.hyp
		it.frozen = factor(it) == 0 || grow && it.base > it.hyp || !grow && it.base < it.hyp
	}
	initial := f.main - extra
	for i := range items {
		if it := &items[i]; it.frozen {
			initial -= it.main
		} else {
			initial -= it.base
		}
	}
	for {
		free := f.main - extra
		var sumF, sumScaled float32
		open := false
		for i := range items {
			it := &items[i]
			if it.frozen {
				free -= it.main
				continue
			}
			open = true
			free -= it.base
			sumF += factor(it)
			sumScaled += mul(it.shrink, it.base)
		}
		if !open {
			return
		}
		if sumF < 1 {
			if v := initial * sumF; abs32(v) < abs32(free) {
				free = v
			}
		}
		var total float32
		for i := range items {
			it := &items[i]
			if it.frozen {
				continue
			}
			t := it.base
			switch {
			case free == 0:
			case grow && sumF > 0:
				t += free * it.grow / sumF
			case !grow && sumScaled > 0:
				t += free * it.shrink * it.base / sumScaled
			}
			c := clampTo(t, it.minM, it.maxM)
			it.viol, it.main = c-t, c
			total += it.viol
		}
		// total is NaN when infinite sizes meet; like 0, that freezes all.
		all := !(total > 0) && !(total < 0)
		for i := range items {
			it := &items[i]
			if !it.frozen && (all || total > 0 && it.viol > 0 || total < 0 && it.viol < 0) {
				it.frozen = true
			}
		}
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// flexMeasureRow lays each item of a row out dry at its main size to find
// its hypothetical cross size and baseline.
func (e *engine) flexMeasureRow(f *flexBox) {
	for i := f.b0; i < e.fitems.Len(); i++ {
		it := *e.fitems.At(i)
		bh, _, asc, has := e.measureItem(f, i, it.main, e.specHeight(e.itemStyle(&it)))
		it.cross, it.asc, it.last, it.hasAsc = max(bh-it.cpb, 0), asc, e.itemLast, has
		*e.fitems.At(i) = it
	}
}

// flexRatioCross gives each column item whose width is auto and not
// stretched to a definite size the width its preferred aspect ratio takes
// from its flexed height.
func (e *engine) flexRatioCross(f *flexBox) {
	for i := f.b0; i < e.fitems.Len(); i++ {
		it := e.fitems.At(i)
		if it.kind != flexBlock && it.kind != flexReplaced || it.stretch && !f.wrap {
			continue
		}
		is := e.styleOf(it.node)
		if specWidth(is, f.w) != style.Auto {
			continue
		}
		if it.kind == flexReplaced {
			t := *is
			t.Height = it.main
			if t.Flags&style.BorderBox != 0 {
				t.Height += vExtra(is)
			}
			t.Flags &^= style.PctHeight
			it.cross, _ = e.replacedSize(it.node, &t, f.w)
			continue
		}
		r, border := e.ratio(is)
		if r == 0 {
			continue
		}
		mn, mx := minMaxWidth(is, f.w)
		it.cross = clampTo(ratioWidth(is, r, border, it.main), mn, mx)
	}
}

// flexCross sizes the lines, places them by align-content, stretches the
// items and aligns them in their lines. It returns the container's inner
// cross size.
func (e *engine) flexCross(f *flexBox) float32 {
	nl := e.flines.Len() - f.l0
	var sum float32
	for l := f.l0; l < e.flines.Len(); l++ {
		ln := *e.flines.At(l)
		var outer, asc, desc, lasc, ldesc float32
		for i := ln.start; i < ln.end; i++ {
			it := e.fitems.At(int(i))
			o := it.outerCross()
			switch it.align {
			case style.BoxBaseline:
				a := it.ascent()
				asc, desc = max(asc, a), max(desc, o-a)
			case style.BoxLastBaseline:
				d := it.descent()
				lasc, ldesc = max(lasc, o-d), max(ldesc, d)
			default:
				outer = max(outer, o)
			}
		}
		ln.asc, ln.desc, ln.cross = asc, ldesc, max(outer, asc+desc, lasc+ldesc)
		if !f.wrap {
			if f.cross != style.Auto {
				ln.cross = f.cross
			} else {
				mn, mx := minMaxHeight(f.s)
				ln.cross = clampTo(ln.cross, mn, mx)
			}
		}
		*e.flines.At(l) = ln
		sum += ln.cross
	}
	if nl > 1 {
		sum += mul(f.crossGap, float32(nl-1))
	}
	used := f.cross
	if used == style.Auto {
		used = clampHeight(f.s, sum)
	}
	off, between := float32(0), f.crossGap
	if free := used - sum; f.wrap && nl > 0 {
		ac := f.x.AlignContent
		switch ac {
		case style.BoxBaseline:
			ac = style.BoxFlexStart
		case style.BoxLastBaseline:
			ac = style.BoxFlexEnd
		case style.BoxStart:
			ac = style.BoxFlexStart
			if f.crossL {
				ac = style.BoxFlexEnd
			}
		case style.BoxEnd:
			ac = style.BoxFlexEnd
			if f.crossL {
				ac = style.BoxFlexStart
			}
		}
		off, between = distribute(ac, free, nl, f.crossGap)
		if (ac == style.BoxNormal || ac == style.BoxStretch) && free > 0 {
			for l := f.l0; l < e.flines.Len(); l++ {
				e.flines.At(l).cross += free / float32(nl)
			}
		}
	}
	pos := off
	for l := f.l0; l < e.flines.Len(); l++ {
		ln := e.flines.At(l)
		ln.pos = pos
		if f.wrapRev {
			ln.pos = used - pos - ln.cross
		}
		pos += ln.cross + between
		e.alignLine(f, *ln)
	}
	return used
}

// distribute is where the first of n boxes goes and the space between
// them, for the content alignment a of free space; flex-start when it
// doesn't distribute.
func distribute(a style.BoxAlign, free float32, n int, gap float32) (off, between float32) {
	between = gap
	switch a {
	case style.BoxFlexEnd:
		off = free
	case style.BoxCenter:
		off = free / 2
	case style.BoxSpaceBetween:
		if free > 0 && n > 1 {
			between += free / float32(n-1)
		}
	case style.BoxSpaceAround:
		if free > 0 {
			between += free / float32(n)
			off = free / float32(2*n)
		} else {
			off = free / 2
		}
	case style.BoxSpaceEvenly:
		if free > 0 {
			between += free / float32(n+1)
			off = free / float32(n+1)
		} else {
			off = free / 2
		}
	}
	return off, between
}

// alignLine stretches the items of line ln and aligns them across it.
func (e *engine) alignLine(f *flexBox, ln flexLine) {
	for i := ln.start; i < ln.end; i++ {
		it := *e.fitems.At(int(i))
		if it.stretch {
			is := e.itemStyle(&it)
			mn, mx := minMaxHeight(is)
			if !f.row {
				mn, mx = minMaxWidth(is, f.w)
			}
			it.cross = clampTo(ln.cross-it.cm0-it.cm1-it.cpb, mn, mx)
		}
		free := ln.cross - it.outerCross()
		var o float32
		if it.auto&(autoCross0|autoCross1) != 0 {
			if free > 0 {
				switch it.auto & (autoCross0 | autoCross1) {
				case autoCross0 | autoCross1:
					it.cm0 += free / 2
					it.cm1 += free / 2
				case autoCross0:
					it.cm0 += free
				default:
					it.cm1 += free
				}
			}
		} else {
			switch it.align {
			case style.BoxFlexStart, style.BoxStretch:
				if f.wrapRev {
					o = free
				}
			case style.BoxFlexEnd:
				if !f.wrapRev {
					o = free
				}
			case style.BoxEnd:
				if !f.colRTL {
					o = free
				}
			case style.BoxStart:
				if f.colRTL {
					o = free
				}
			case style.BoxCenter:
				o = free / 2
			case style.BoxBaseline:
				o = ln.asc - it.ascent()
			case style.BoxLastBaseline:
				o = free - (ln.desc - it.descent())
			}
		}
		it.pc = ln.pos + o
		*e.fitems.At(int(i)) = it
	}
}

// flexMain distributes each line's free space to auto margins or by
// justify-content and places the items along the main axis.
func (e *engine) flexMain(f *flexBox) {
	jc := f.x.Justify
	switch {
	case jc == style.BoxStart, jc == style.BoxRight && !f.row:
		jc = style.BoxFlexStart
		if f.mainL {
			jc = style.BoxFlexEnd
		}
	case jc == style.BoxEnd:
		jc = style.BoxFlexEnd
		if f.mainL {
			jc = style.BoxFlexStart
		}
	case jc == style.BoxRight:
		jc = style.BoxFlexEnd
		if f.rev {
			jc = style.BoxFlexStart
		}
	}
	for l := f.l0; l < e.flines.Len(); l++ {
		ln := *e.flines.At(l)
		items := e.fitems.Slice()[ln.start:ln.end]
		used := f.mainGap * float32(len(items)-1)
		autos := 0
		for i := range items {
			used += items[i].outer()
			if items[i].auto&autoMain0 != 0 {
				autos++
			}
			if items[i].auto&autoMain1 != 0 {
				autos++
			}
		}
		free := f.main - used
		var off float32
		between := f.mainGap
		if free > 0 && autos > 0 {
			share := free / float32(autos)
			for i := range items {
				if items[i].auto&autoMain0 != 0 {
					items[i].mm0 += share
				}
				if items[i].auto&autoMain1 != 0 {
					items[i].mm1 += share
				}
			}
		} else {
			off, between = distribute(jc, free, len(items), f.mainGap)
		}
		pos := off
		for i := range items {
			it := &items[i]
			o := it.outer()
			it.pm = pos
			if f.rev {
				it.pm = f.main - pos - o
			}
			pos += o + between
		}
	}
}

// flexBaseline is the container's first baseline from its content box's
// top: its first line's baseline-aligned items', or else its first item's.
func (e *engine) flexBaseline(f *flexBox) (float32, bool) {
	if e.flines.Len() == f.l0 {
		return 0, false
	}
	ln := *e.flines.At(f.l0)
	for i := ln.start; i < ln.end; i++ {
		if e.fitems.At(int(i)).align == style.BoxBaseline {
			return ln.pos + ln.asc, true
		}
	}
	it := e.fitems.At(int(ln.start))
	if f.row {
		return it.pc + it.ascent(), true
	}
	asc := it.main + it.mpb
	if it.hasAsc {
		asc = it.asc
	}
	return it.pm + it.mm0 + asc, true
}

// flexEmit lays the items out at their places in the content box at (x,
// y) of height h, and gives the absolutely positioned children their static
// positions.
func (e *engine) flexEmit(f *flexBox, x, y, h float32) {
	d := e.doc
	c, idx := d.FirstChild(f.n), int32(0)
	bottom, items, top := y+h, float32(negInf), float32(posInf)
	for i := f.b0; i < e.fitems.Len(); i++ {
		it := *e.fitems.At(i)
		for ; c != 0 && idx < it.idx; c, idx = d.Next(c), idx+1 {
			e.flexAbs(f, c, x, y, h)
		}
		if f.row {
			ch := it.cross
			if !it.stretch && e.heightOf(e.itemStyle(&it)) == style.Auto {
				ch = style.Auto
			}
			e.layoutItem(f, i, x+it.pm+it.mm0, y+it.pc+it.cm0, it.main, ch)
			bottom = max(bottom, y+it.pc+it.cm0+it.cross)
			items, top = max(items, y+it.pc+it.outerCross()), min(top, y+it.pc)
		} else {
			ch := it.main
			if !f.mainDefinite && it.main == it.hyp && e.heightOf(e.itemStyle(&it)) == style.Auto {
				ch = style.Auto
			}
			e.layoutItem(f, i, x+it.pc+it.cm0, y+it.pm+it.mm0, it.cross, ch)
			bottom = max(bottom, y+it.pm+it.mm0+it.main)
			items, top = max(items, y+it.pm+it.outer()), min(top, y+it.pm)
		}
	}
	for ; c != 0; c = d.Next(c) {
		e.flexAbs(f, c, x, y, h)
	}
	e.itemsTop, e.itemsEnd, e.itemsOf = top, items, f.n
	if bottom > y+h && e.xformRec == 0 {
		// Items below the container overflow it, and the page grows.
		e.list.add(cmdExtent, snap(x), snap(y), 1, snap(bottom)-snap(y), 0, 0)
	}
}

// flexAbs gives absolutely positioned child c its static position: where it
// would be as the container's only item, placed by justify-content and
// align-self, in the content box at (x, y) of height h.
func (e *engine) flexAbs(f *flexBox, c dom.Ref, x, y, h float32) {
	if !e.flexItemBox(f, c) || !e.outOfFlow(e.styleOf(c)) {
		return
	}
	cs := e.styleOf(c)
	fx, fy := mainFraction(f), crossFraction(f, cs.X(e.mem).AlignSelf)
	if !f.row {
		fx, fy = fy, fx
	}
	auto := func(a, b int) bool {
		return cs.Flags&(style.AutoTop<<a|style.AutoTop<<b) == style.AutoTop<<a|style.AutoTop<<b
	}
	autoX := auto(style.Left, style.Right)
	if !autoX {
		fx = 0
	}
	if !auto(style.Top, style.Bottom) {
		fy = 0
	}
	if autoX && fx == 0.5 {
		if fy != 0 {
			_, bh := e.absExtent(c, cs, f.w)
			y += mul(h-bh, fy)
		}
		e.staticPos(c, x+f.w/2, y, false)
		e.pend.At(e.pend.Len() - 1).center = true
		return
	}
	// In right-to-left text the static position is the box's right edge.
	rtl := autoX && cs.RTL()
	if fx != 0 || fy != 0 || rtl {
		w, bh := e.absExtent(c, cs, f.w)
		x += mul(f.w-w, fx)
		if rtl {
			x += w
		}
		y += mul(h-bh, fy)
	}
	e.staticPos(c, x, y, e.parentRTL(c))
}

// mainFraction is how far along the free main space justify-content puts a
// lone item: 0 at the left or top, 1 at the right or bottom.
func mainFraction(f *flexBox) float32 {
	start, end := float32(0), float32(1)
	if f.rev {
		start, end = end, start
	}
	switch f.x.Justify {
	case style.BoxCenter, style.BoxSpaceAround, style.BoxSpaceEvenly:
		return 0.5
	case style.BoxFlexEnd:
		return end
	case style.BoxEnd, style.BoxStart:
		// The inline axis runs from the right in a right-to-left row.
		if (f.x.Justify == style.BoxEnd) != (f.row && f.s.RTL()) {
			return 1
		}
		return 0
	case style.BoxRight:
		if f.row {
			return 1
		}
		return 0
	}
	return start
}

// crossFraction is how far across the free cross space an item with
// align-self self is put.
func crossFraction(f *flexBox, self style.BoxAlign) float32 {
	start, end := float32(0), float32(1)
	if f.wrapRev {
		start, end = end, start
	}
	a := self
	if a == style.BoxNormal {
		a = f.x.AlignItems
	}
	switch a {
	case style.BoxCenter:
		return 0.5
	case style.BoxFlexEnd, style.BoxLastBaseline:
		return end
	case style.BoxEnd, style.BoxStart:
		if (a == style.BoxEnd) != f.colRTL {
			return 1
		}
		return 0
	}
	return start
}

// absExtent is the margin-box size of absolutely positioned box c laid out
// dry in a containing block of width cw.
func (e *engine) absExtent(c dom.Ref, cs *style.Style, cw float32) (w, h float32) {
	m := e.markStream()
	dry, mk := e.dry, e.marker
	base, hasBase, firstBase, hasFirst := e.base, e.hasBase, e.firstBase, e.hasFirst
	e.dry, e.marker.active = true, false
	switch {
	case e.isReplaced(c):
		w, h, _ = e.replacedInline(c, cs, cw, kindAbs)
	case cs.Display == style.DisplayTable:
		w, h, _ = e.inlineTable(c, cw, kindAbs)
	default:
		hx := hExtra(cs)
		bw := specWidth(cs, cw)
		if bw == style.Auto {
			mn, mx := e.contentSizes(c)
			bw = min(max(mn, cw-hx-hMargins(cs)), mx)
		}
		bw = max(clampWidth(cs, bw, cw), 0)
		bh, _, _ := e.blockAt(c, cs, kindAbs, 0, 0, bw, e.specHeight(cs))
		w, h = bw+hx+hMargins(cs), bh+cs.Margin[style.Top]+cs.Margin[style.Bottom]
	}
	e.dry, e.marker = dry, mk
	e.base, e.hasBase, e.firstBase, e.hasFirst = base, hasBase, firstBase, hasFirst
	e.rewind(m)
	return w, h
}

// streamMark is the layout state a dry layout rewinds to.
type streamMark struct {
	cmds, runs, groups, clips, pend, icbs, pens, icons, boxes, borders, snaps, imgs, bars              int
	rclips, rwraps, wraps, persps, flats, perspDone, turns, rounds, spaces, moves, places, fades, inks int
	corners, cornerWraps, redecos, shifts, moved, collapsed                                            int
	last                                                                                               run
	key, clip                                                                                          uint32
}

func (e *engine) markStream() streamMark {
	l := e.list
	return streamMark{cmds: l.Cmds.Len(), runs: l.runs.Len(), groups: e.groups.Len(), clips: l.clipCmd.Len(),
		pend: e.pend.Len(), icbs: e.icbs.Len(), pens: e.pens.Len(), icons: e.iconPens.Len(), boxes: e.boxPens.Len(), borders: e.borderRecs.Len(), snaps: e.snapPens.Len(), imgs: e.imagePens.Len(), bars: e.bars.Len(),
		rclips: e.rclips.Len(), rwraps: e.rwraps.Len(), wraps: e.wraps.Len(), persps: e.persps.Len(), flats: e.flats.Len(), perspDone: e.perspDone.Len(), turns: e.turns.Len(), rounds: e.rounds.Len(), spaces: l.Spaces.Len(), moves: e.moves.Len(), places: e.places.Len(), fades: e.fades.Len(), inks: e.inks.Len(), corners: e.corners.Len(), cornerWraps: e.cornerWraps.Len(), redecos: e.redecos.Len(), shifts: e.shifts.Len(), moved: l.Moved.Len(), collapsed: l.Collapsed.Len(), last: *l.runs.Last(), key: l.key, clip: l.clip}
}

func (e *engine) rewind(m streamMark) {
	l := e.list
	l.Cmds.Truncate(m.cmds)
	l.Spaces.Truncate(m.spaces)
	e.moves.Truncate(m.moves)
	e.places.Truncate(m.places)
	e.fades.Truncate(m.fades)
	if e.inks.Cap() > 0 {
		e.inks.Truncate(m.inks)
	}
	e.corners.Truncate(m.corners)
	e.cornerWraps.Truncate(m.cornerWraps)
	e.redecos.Truncate(m.redecos)
	e.shifts.Truncate(m.shifts)
	l.Moved.Truncate(m.moved)
	l.Collapsed.Truncate(m.collapsed)
	l.runs.Truncate(m.runs)
	*l.runs.Last() = m.last
	e.groups.Truncate(m.groups)
	l.clipCmd.Truncate(m.clips)
	e.pend.Truncate(m.pend)
	e.icbs.Truncate(m.icbs)
	e.pens.Truncate(m.pens)
	e.iconPens.Truncate(m.icons)
	e.boxPens.Truncate(m.boxes)
	e.borderRecs.Truncate(m.borders)
	e.snapPens.Truncate(m.snaps)
	e.imagePens.Truncate(m.imgs)
	if e.bars.Cap() > 0 {
		e.bars.Truncate(m.bars)
	}
	e.rclips.Truncate(m.rclips)
	e.rwraps.Truncate(m.rwraps)
	e.wraps.Truncate(m.wraps)
	if e.persps.Cap() > 0 {
		e.persps.Truncate(m.persps)
	}
	if e.perspDone.Cap() > 0 {
		e.perspDone.Truncate(m.perspDone)
	}
	if e.flats.Cap() > 0 {
		e.flats.Truncate(m.flats)
	}
	if e.turns.Cap() > 0 {
		e.turns.Truncate(m.turns)
	}
	if e.rounds.Cap() > 0 {
		e.rounds.Truncate(m.rounds)
	}
	rcs := e.rclips.Slice()
	for i := range rcs {
		if int(rcs[i].last) >= m.groups {
			rcs[i].last = 0
		}
	}
	l.key, l.clip = m.key, m.clip
}

// measured is an entry of the cache of item measurements: a box's size
// depends only on what its key k holds, the width and height it is given
// and, if its height is a percentage, the containing block height.
type measured struct {
	k                uint64
	cw, ch, cbh      float32
	bh, content, asc float32
	last             float32
	hasAsc           bool
	_                [3]uint8
}

// measureItem lays item i out dry at content width cw and content height
// ch (style.Auto: from its content), as layoutItem does.
func (e *engine) measureItem(f *flexBox, i int, cw, ch float32) (bh, content, asc float32, hasAsc bool) {
	it := e.fitems.At(i)
	node, cbh := it.node, float32(0)
	if it.kind != flexText && e.styleOf(node).Flags&style.PctHeight != 0 {
		cbh = e.cbh
	}
	c, hit := e.measured(f, it, cw, ch, cbh)
	if hit && CheckSizes && e.sz != nil {
		was := *c
		m := e.markStream()
		dry := e.dry
		e.dry = true
		bh, content, asc, hasAsc = e.layoutItem(f, i, 0, 0, cw, ch)
		e.dry = dry
		e.rewind(m)
		if bh != was.bh || content != was.content || hasAsc && asc != was.asc || hasAsc != was.hasAsc || e.itemLast != was.last {
			panic(fmt.Sprintf("layout: flex item %d at %v×%v kept as %+v, measured %v %v %v %v %v", node, cw, ch, was, bh, content, asc, hasAsc, e.itemLast))
		}
		return bh, content, asc, hasAsc
	}
	if hit {
		e.itemLast = c.last
		return c.bh, c.content, c.asc, c.hasAsc
	}
	k := c.k
	m := e.markStream()
	dry := e.dry
	e.dry = true
	bh, content, asc, hasAsc = e.layoutItem(f, i, 0, 0, cw, ch)
	e.dry = dry
	e.rewind(m)
	*c = measured{k: k, cw: cw, ch: ch, cbh: cbh, bh: bh, content: content, asc: asc, last: e.itemLast, hasAsc: hasAsc}
	return bh, content, asc, hasAsc
}

// measured is the cache entry for item it of f laid out at cw, ch and cbh,
// and whether it holds that measurement; if not, the caller fills it.
func (e *engine) measured(f *flexBox, it *flexItem, cw, ch, cbh float32) (*measured, bool) {
	var k uint64
	if it.kind == flexText {
		// A run of text is the container's.
		k = mix(e.sizeKey(f.n) ^ uint64(it.idx)<<40)
	} else {
		k = e.sizeKey(it.node)
	}
	if e.sz != nil {
		// The container's style and width and the item's number are
		// the same for all its layouts in one.
		k = mix(k ^ uint64(e.doc.Aux(f.n))<<20 ^ uint64(math.Float32bits(f.w)) ^ uint64(uint32(it.ordinal))<<32)
		if sg := &e.sub; sg.node != 0 {
			k = e.subKey(k, sg)
		}
	}
	return e.measuredAt(k, cw, ch, cbh)
}

// measuredAt is the cache entry for the box keyed k laid out at cw, ch
// and cbh, and whether it holds that measurement.
func (e *engine) measuredAt(k uint64, cw, ch, cbh float32) (*measured, bool) {
	if e.measures.Len() == 0 {
		n := max(1024, min(1<<16, 2*e.doc.Nodes))
		e.measures = pagemem.MakeVec[measured](e.scratch, 1<<bits.Len(uint(n-1)))
	}
	k = max(k, 1)
	h := k*0x9e3779b97f4a7c15 ^ uint64(math.Float32bits(cw))<<1 ^
		uint64(math.Float32bits(ch))<<21 ^ uint64(math.Float32bits(cbh))<<41
	c := e.measures.At(int(h * 0xc2b2ae3d27d4eb4f >> (65 - bits.Len(uint(e.measures.Len())))))
	if c.k == k && c.cw == cw && c.ch == ch && c.cbh == cbh {
		return c, true
	}
	c.k = k
	return c, false
}

// layoutItem lays item i out with its border box at (bx, by), content width
// cw and content height ch (style.Auto: from its content). It returns the
// border-box height, the height of its content, and its first baseline from
// the border-box top; e.itemLast is its last baseline, or its bottom if it
// has none.
func (e *engine) layoutItem(f *flexBox, i int, bx, by, cw, ch float32) (bh, content, asc float32, hasAsc bool) {
	it := *e.fitems.At(i)
	mk := e.marker
	e.marker.active = false
	base, hasBase, firstBase, hasFirst := e.base, e.hasBase, e.firstBase, e.hasFirst
	e.hasFirst, e.hasBase = false, false
	switch it.kind {
	case flexText:
		b := e.collectRun(f, &it)
		group, own, key := e.group, e.own, e.list.key
		e.group = e.newGroup(e.group, phaseInline, 0, 255, false)
		e.own = e.group*nPhases + phaseBg
		e.list.setKey(e.group*nPhases + phaseInline)
		end := e.inline(f.n, bx, cw, by, b, e.items.Len(), false)
		e.items.Truncate(b)
		e.group, e.own = group, own
		e.list.setKey(key)
		bh, content, asc = end-by, end-by, e.firstBase-by
	case flexReplaced, flexTable:
		s := e.styleOf(it.node)
		ml, mt := s.Margin[style.Left], s.Margin[style.Top]
		c0 := e.list.Cmds.Len()
		out := e.asideEdges()
		var h, a float32
		if it.kind == flexTable {
			_, h, a = e.inlineTable(it.node, cw+hExtra(s)+hMargins(s), kindAtomic)
		} else {
			bs := e.enter(it.node, s, kindAtomic, f.w)
			ts := e.restyled(s)
			ts.Width, ts.Height = cw, ch
			ts.Flags &^= style.PctWidth | style.PctHeight | style.PctMinWidth | style.PctMaxWidth |
				style.BorderBox | style.FitContent
			ts.MinWidth, ts.MaxWidth, ts.MinHeight, ts.MaxHeight = 0, style.Auto, 0, style.Auto
			if ch == style.Auto {
				// A height from its content keeps to its min-height and
				// max-height, which nothing has applied yet.
				mn, mx := minMaxHeight(s)
				g := vSizing(ts)
				ts.MinHeight = mn + g
				if mx < posInf {
					ts.MaxHeight = mx + g
				}
			}
			_, h, a = e.replacedBox(it.node, ts, f.w)
			e.contentEnd(&bs, s, 0, 0, 0, 0)
			e.leave(&bs, s)
		}
		e.moveBy(c0, e.list.Cmds.Len(), bx-ml, by-mt)
		e.addEdges(e.takeEdges(out), bx-ml, by-mt)
		bh = h - mt - s.Margin[style.Bottom]
		content, asc, e.hasFirst = bh-vExtra(s), a-mt, it.kind == flexTable
	default:
		if e.orthogonal(it.node, e.styleOf(it.node)) {
			// An item whose lines cross the container's fills the width the
			// container gives it, and the height if it gives one.
			s := e.styleOf(it.node)
			ml, mt := s.Margin[style.Left], s.Margin[style.Top]
			f := turnFit{avail: style.Auto, cbw: cw, block: cw + hExtra(s), force: true}
			if r, _ := e.ratio(s); ch == style.Auto && r > 0 && s.Width != style.Auto {
				// Its ratio sets its height from its width.
				ch = cw / r
				if s.Flags&style.BorderBox != 0 {
					ch = (cw+hExtra(s))/r - vExtra(s)
				}
			}
			if ch != style.Auto {
				f.avail, f.stretch = ch+vExtra(s)+mt+s.Margin[style.Bottom], true
				if r, _ := e.ratio(s); r > 0 && s.Width == style.Auto {
					// Its ratio sets its width from that height.
					f.block = style.Auto
				}
			}
			c0 := e.list.Cmds.Len()
			out := e.asideEdges()
			_, h, _ := e.turnedBox(it.node, s, kindAtomic, f)
			e.moveBy(c0, e.list.Cmds.Len(), bx-ml, by-mt)
			e.addEdges(e.takeEdges(out), bx-ml, by-mt)
			bh = h - mt - s.Margin[style.Bottom]
			content, asc, e.hasFirst = bh-vExtra(s), bh, false
			break
		}
		s := e.styleOf(it.node)
		if s.Display == style.DisplayListItem {
			e.setMarker(it.node, s.List, int(it.ordinal), bx+s.Border[style.Left]+s.Pad[style.Left])
		}
		bh, _, _ = e.blockAt(it.node, s, kindAtomic, bx, by, cw, ch)
		content = e.extent
		asc = e.firstBase - by
		if scrolls(s) {
			// A scroll container's baselines are within its border box.
			asc = min(max(asc, 0), bh)
			e.base = min(max(e.base, by), by+bh)
		}
	}
	hasAsc = e.hasFirst
	switch {
	case e.hasBase && hasAsc:
		e.itemLast = e.base - by
	case hasAsc:
		e.itemLast = asc
	default:
		e.itemLast = bh
	}
	e.marker = mk
	e.base, e.hasBase, e.firstBase, e.hasFirst = base, hasBase, firstBase, hasFirst
	return bh, content, asc, hasAsc
}

// flexSizes is a flex container's min-content and max-content content
// width: its items' contributions side by side in a row, the widest in a
// column; a wrapping row's minimum is its widest item's.
func (e *engine) flexSizes(n dom.Ref) (mn, mx float32) {
	d := e.doc
	s := e.styleOf(n)
	row := s.Flex&style.FlexDirection < style.FlexColumn
	wrap := s.Flex&style.FlexWrap != 0
	f := flexBox{n: n, s: s, x: s.X(e.mem)}
	count := 0
	add := func(a, b float32) {
		count++
		switch {
		case !row:
			mn, mx = max(mn, a), max(mx, b)
		case wrap:
			mn, mx = max(mn, a), mx+b
		default:
			mn, mx = mn+a, mx+b
		}
	}
	for c := d.FirstChild(n); c != 0; {
		if e.flexItemBox(&f, c) {
			if !e.outOfFlow(e.styleOf(c)) {
				add(e.boxSizes(c))
			}
			c = d.Next(c)
			continue
		}
		base := e.items.Len()
		e.inSpace = true
		start := c
		for ; c != 0 && !e.flexItemBox(&f, c); c = d.Next(c) {
			if e.inRun(n, c) {
				e.collect(c)
			}
		}
		if e.hasContent(base, e.items.Len()) && !e.whiteRun(start, c) {
			add(e.runSizes(base, e.items.Len(), 0))
		}
		e.items.Truncate(base)
	}
	if row && count > 1 && s.Flex&style.FlexPctColumnGap == 0 {
		g := mul(lu(f.x.ColumnGap), float32(count-1))
		mx += g
		if !wrap {
			mn += g
		}
	}
	return mn, mx
}
