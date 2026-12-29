package layout

import (
	"math"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// atomic lays out atomic inline or float n (an inline-block, inline table,
// ruby or replaced element) with its margin box at the origin, for a line
// of width avail; the line moves its commands into place, and its edges.
// It returns the margin box size, the distance from its top to its
// baseline and its edges at the origin.
func (e *engine) atomic(n dom.Ref, avail float32, kind uint8) (w, h, asc float32, in overflow) {
	defer e.unbind(e.bind(n, avail, e.cbh))
	out := e.asideEdges()
	rec, oof := e.colRec, e.colOOF
	e.colRec, e.colOOF = false, false
	defer func() { e.colRec, e.colOOF = rec, oof }()
	s := e.styleOf(n)
	m := e.marker
	e.marker.active = false
	if kind == kindFloat && s.Display == style.DisplayListItem {
		// A floated list item has its marker; blockAt places it.
		e.setMarker(n, s.List, e.ordinal(n), 0)
		e.marker.fl0 = e.marker.fl1
	}
	base, hasBase := e.base, e.hasBase
	mid := false
	switch {
	case e.orthogonal(n, s):
		w, h, asc = e.turnedBox(n, s, kind, turnFit{avail: style.Auto, cbw: avail, block: style.Auto})
		mid = true
	case s.Math&style.MathBox != 0:
		w, h, asc = e.mathBox(n, s, avail, kind)
	case e.isReplaced(n):
		w, h, asc = e.replacedInline(n, s, avail, kind)
	case e.doc.IsHTML(n, dom.TagRuby) && s.Display == style.DisplayInline:
		w, h, asc = e.ruby(n)
	case s.Display == style.DisplayInlineTable || s.Display == style.DisplayTable:
		w, h, asc = e.inlineTable(n, avail, kind)
	default:
		w, h, asc = e.inlineBlock(n, s, avail, kind)
	}
	e.marker = m
	e.base, e.hasBase = base, hasBase
	if e.central {
		// On a central baseline, a box with no baseline of its own
		// stands by its middle.
		if mid || asc == h {
			asc = h - lu(h/2)
		}
		asc += e.lift(s)
	}
	return w, h, asc, e.takeEdges(out)
}

// inlineBlock lays out a shrink-to-fit block container: an inline-block or
// a float.
func (e *engine) inlineBlock(n dom.Ref, s *style.Style, avail float32, kind uint8) (w, h, asc float32) {
	hx := hExtra(s)
	ml, mr := s.Margin[style.Left], s.Margin[style.Right]
	cw := specWidth(s, avail)
	if cw == style.Auto && s.Ext != 0 {
		cw = e.ratioAutoWidth(n, s, e.specHeight(s))
	}
	if cw == style.Auto {
		mn, mx := e.contentSizes(n)
		cw = e.fitWidth(s, mn, mx, avail-ml-mr-hx)
		if s.Ext != 0 {
			cw = e.ratioClampWidth(s, cw, e.specHeight(s))
		}
	}
	if s.Width == style.Auto {
		cw = e.sized(s, style.SlotWidth, cw)
	}
	cw = max(e.kwClamp(n, s, clampWidth(s, cw, avail)), 0)
	ib := e.inlineBase
	e.inlineBase = true
	bh, base, hasBase := e.blockAt(n, s, kind, ml, s.Margin[style.Top], cw, style.Auto)
	e.inlineBase = ib
	h = s.Margin[style.Top] + bh + s.Margin[style.Bottom]
	asc = h
	if hasBase && !e.layoutContained(s) {
		switch {
		case !scrolls(s):
			asc = base
		case s.Flags&style.FlexBox != 0:
			// A flex or grid scroll container keeps its items' baseline,
			// within its border box; a block one stands on its bottom
			// margin edge.
			asc = min(max(base, s.Margin[style.Top]), s.Margin[style.Top]+bh)
		}
	}
	return ml + cw + hx + mr, h, asc
}

// blockAt lays out block container n, which establishes a formatting
// context, with its border box at (bx, by), content width cw and content
// height ch (style.Auto: from its content). It returns the border box
// height and the last line's baseline, if there is one.
func (e *engine) blockAt(n dom.Ref, s *style.Style, kind uint8, bx, by, cw, ch float32) (bh, base float32, hasBase bool) {
	if s.Math&style.MathBox != 0 {
		bh, base = e.mathAt(n, s, kind, bx, by, cw)
		return bh, base, true
	}
	// An absolute box broken across columns has the blocks in its flow
	// broken with it, but not a box in a context of its own.
	rec, in := e.colRec, e.colOOF
	oof := in && kind == kindAbs
	e.colRec, e.colOOF = false, oof
	defer func() { e.colRec, e.colOOF = rec, in }()
	bs := e.enter(n, s, kind, cw)
	bg := e.background(n, s)
	e.clipStart(&bs, n, s)
	cy := by + s.Border[style.Top] + s.Pad[style.Top]
	e.hasBase = false
	var st strut
	if ch == style.Auto && kind != kindAbs {
		ch = e.specHeight(s)
	}
	cbh := e.cbh
	e.cbh = ch
	byRatio := false
	if r, border := e.ratio(s); r > 0 && ch == style.Auto {
		ch, byRatio = clampHeight(s, e.sized(s, style.SlotHeight, ratioHeight(s, r, border, cw))), true
		if s.Flags&style.FlexBox == 0 || e.ratioFloor(s, ch, posInf) == ch {
			e.cbh = ch
		} else {
			e.ratioMain, e.hasRatioMain = ch, true
		}
	}
	var end float32
	var mc multicol
	rows := -1
	btn := e.buttonMark()
	if s.Display == style.DisplayListItem && e.marker.active {
		e.marker.x = bx + s.Border[style.Left] + s.Pad[style.Left]
		if s.RTL() {
			e.marker.x += cw
		}
	}
	if e.isMulticol(n, s) {
		mc = e.columnsOf(s, cw)
		end, rows = e.columns(n, s, mc, bx+s.Border[style.Left]+s.Pad[style.Left], cy, ch, &st)
	} else {
		end = e.resolve(&st, e.flow(n, bx+s.Border[style.Left]+s.Pad[style.Left], cw, cy, &st))
	}
	e.cbh = cbh
	end = max(end, e.floatBottom())
	e.extent = max(end-cy, 0)
	content := e.extent
	if c, ok := e.containedSize(n, 1); ok {
		content = c
	}
	h := ch
	switch {
	case byRatio:
		h = clampHeight(s, e.ratioFloor(s, ch, content))
	case h == style.Auto:
		h = clampHeight(s, e.sized(s, style.SlotHeight, content))
	}
	h = e.minContentHeight(s, fitHeight(s, h, content), content, byRatio)
	if d := e.centerButton(n, s, btn, content, h); d > 0 {
		end += d
		e.extent += d
	}
	bh = h + vExtra(s)
	if e.extent > h && e.xformRec == 0 && !e.dry {
		e.list.add(cmdExtent, snap(bx), snap(cy), 1, snap(end)-snap(cy), 0, 0)
	}
	bs.extent = e.extent
	e.contentEnd(&bs, s, bx+s.Border[style.Left], by+s.Border[style.Top],
		cw+s.Pad[style.Left]+s.Pad[style.Right], h+s.Pad[style.Top]+s.Pad[style.Bottom])
	if !oof || !e.colSlices(s, bg, bx, by, cw+hExtra(s), by+bh) {
		e.decoN = n
		e.decorate(s, bg, bx, by, cw+hExtra(s), bh)
		e.decoN = 0
	}
	if rows >= 0 {
		e.columnRules(s, bg, mc, rows, bx+s.Border[style.Left]+s.Pad[style.Left])
	}
	base, hasBase = e.base, e.hasBase
	e.leave(&bs, s)
	// The boxes positioned against this one, laid out at its end, had
	// their own.
	e.extent = bs.extent
	return bh, base, hasBase
}

// ruby lays out each base segment with its rt annotation centered above
// it, the pairs side by side.
func (e *engine) ruby(n dom.Ref) (w, h, asc float32) {
	// As in Blink, the annotations stand on the bases' em box, and the
	// bases' baseline is low enough for them. Each base and annotation is
	// spaced as ruby-align: space-around across its column, and an
	// annotation wider than its base may overhang the text beside the ruby.
	var above, below float32
	var first, last float32
	var baseEm, noteEm emBox
	c0 := e.list.Cmds.Len()
	cNotes := c0
	for pass := 0; pass < 2; pass++ {
		x := float32(0)
		for start := e.doc.FirstChild(n); start != 0; {
			rt, next := e.rubyPair(start)
			base := e.items.Len()
			e.collectBase(start, rt)
			mid := e.items.Len()
			if rt != 0 {
				e.inSpace = true
				e.collectChildren(rt)
			}
			end := e.items.Len()
			_, bw := e.runSizes(base, mid, 0)
			_, aw := e.runSizes(mid, end, 0)
			cw := max(aw, bw)
			last = 0
			if pass == 0 && rt != 0 && e.hasContent(mid, end) {
				c := e.list.Cmds.Len()
				e.hasBase = false
				e.around = 2 * e.styleOf(rt).Size
				e.inline(rt, x, cw, 0, mid, end, false)
				if e.hasBase {
					e.shiftY(c, e.list.Cmds.Len(), -e.base)
				}
				noteEm.unite(e.itemsEm(mid, end))
			}
			if pass == 1 && e.hasContent(base, mid) {
				c := e.list.Cmds.Len()
				e.hasBase = false
				e.around = math.MaxFloat32
				bh := e.inline(n, x, cw, 0, base, mid, false)
				over := float32(0)
				if rt != 0 && aw > bw && e.hasContent(mid, end) {
					over = min(e.inset, e.styleOf(rt).Size/2)
				}
				if x == 0 {
					first = over
				}
				last = over
				bl := bh
				if e.hasBase {
					bl = e.base
				}
				above, below = max(above, bl), max(below, bh-bl)
				e.shiftY(c, e.list.Cmds.Len(), -bl)
				baseEm.unite(e.itemsEm(base, mid))
			}
			e.items.Truncate(base)
			x += cw
			start = next
		}
		w = x
		if pass == 0 {
			cNotes = e.list.Cmds.Len()
		}
	}
	if !baseEm.ok {
		baseEm = emBox{above, below, true}
	}
	asc = above
	if noteEm.ok {
		asc = max(asc, baseEm.asc+noteEm.desc+noteEm.asc)
		e.shiftY(c0, cNotes, asc-baseEm.asc-noteEm.desc)
	}
	e.shiftY(cNotes, e.list.Cmds.Len(), asc)
	e.base, e.hasBase = asc, true
	e.rubyOver = [2]float32{first, last}
	e.rubyEm = [2]float32{asc - above, baseEm.desc}
	if noteEm.ok {
		e.rubyNotes = rubyNotes{uint32(c0), uint32(cNotes), baseEm.asc, noteEm.desc, noteEm.asc}
	}
	return w, asc + below, asc
}

// shiftY moves commands [c0, c1) down by dy, their glyphs exactly, so
// that they round once where they end up.
func (e *engine) shiftY(c0, c1 int, dy float32) { e.moveBy(c0, c1, 0, dy) }

// rubyPair finds the rt ending the base segment that begins at start, and
// the node after it. An rt with display: none makes no box, so the base
// runs on past it, as Blink's box tree has it.
func (e *engine) rubyPair(start dom.Ref) (rt, next dom.Ref) {
	d := e.doc
	for c := start; c != 0; c = d.Next(c) {
		if d.IsHTML(c, dom.TagRt) && e.style(e.aux(c)).Display != style.DisplayNone {
			return c, d.Next(c)
		}
	}
	return 0, 0
}

// collectBase collects the base content from start up to rt.
func (e *engine) collectBase(start, rt dom.Ref) {
	d := e.doc
	e.inSpace = true
	for c := start; c != 0 && c != rt; c = d.Next(c) {
		if d.IsHTML(c, dom.TagRtc) {
			continue
		}
		e.collect(c)
	}
}

func (e *engine) collectChildren(n dom.Ref) {
	for c := e.doc.FirstChild(n); c != 0; c = e.doc.Next(c) {
		e.collect(c)
	}
}

func (e *engine) rubyWidth(n dom.Ref) float32 {
	var w float32
	for start := e.doc.FirstChild(n); start != 0; {
		rt, next := e.rubyPair(start)
		base := e.items.Len()
		e.collectBase(start, rt)
		mid := e.items.Len()
		if rt != 0 {
			e.inSpace = true
			e.collectChildren(rt)
		}
		_, bw := e.runSizes(base, mid, 0)
		_, aw := e.runSizes(mid, e.items.Len(), 0)
		e.items.Truncate(base)
		w += max(aw, bw)
		start = next
	}
	return w
}
