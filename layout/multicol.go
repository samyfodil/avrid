package layout

import (
	"math"
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// A multi-column container (CSS Multi-column Layout) lays out its content
// as one column of the columns' width, recording the pieces it may break
// between: its lines and the boxes it cannot break inside. It then finds
// the columns' height as Chrome balances them: the content's height
// shared among the columns, at least its tallest piece, grown by the least
// space a column lacked until the content fits; with column-fill: auto and
// a definite height, that height. Each piece then moves, with what was
// drawn around it, to its column. A line breaks only where orphans and
// widows allow, and a box only where break-before, break-after and
// break-inside do.

// colPiece is a piece of a multi-column container's content that a column
// does not break: a line, or a box it cannot break inside. start is where
// a column that begins with it begins, above it by the borders and padding
// of the boxes that begin there.
//
// A spanner (column-span: all) is a piece from the bottom of the columns
// above it to the top of those below, its margins included: mb is its
// bottom one, which collapses with a spanner's right below.
//
// A slack piece is a box's own height below its content, which a column
// breaks anywhere above the bottom padding and border, its tail.
type colPiece struct {
	top, bottom, start float32
	mb, tail           float32
	base               float32 // a line's baseline
	para               int32   // the paragraph of a line, -1 for a box
	line, lines        int32   // the line's index in it, and its lines
	orphans, widows    int32
	force, avoid       bool // a forced or avoided break before it
	span, slack        bool
}

// multicol is a multi-column container's columns: n of them w wide, gap
// apart, in a content box avail wide.
type multicol struct {
	n             int
	w, gap, avail float32
}

// at is how far column k is from the first.
func (mc *multicol) at(k int) float32 {
	return float32(math.Round(float64(float32(k)*(mc.avail+mc.gap)*64/float32(mc.n)))) / 64
}

// isMulticol reports whether s makes a block container a multi-column
// container.
func (e *engine) isMulticol(n dom.Ref, s *style.Style) bool {
	if s.Ext == 0 || s.Flags&style.FlexBox != 0 || e.isReplaced(n) {
		return false
	}
	switch s.Display {
	case style.DisplayBlock, style.DisplayInlineBlock, style.DisplayListItem:
	default:
		return false
	}
	x := s.X(e.mem)
	return x.Columns != 0 || x.ColumnWidth != style.Auto
}

// columnGap is a multi-column container's gap: 1em for normal.
func columnGap(s *style.Style, x *style.Ext, w float32) float32 {
	if !x.GapSet[0] {
		return s.Size
	}
	return style.Resolve(x.ColumnGap, s.Flex&style.FlexPctColumnGap != 0, w)
}

// columnsOf is how s lays out columns in a content box w wide, in
// LayoutUnits as Chrome finds them.
func (e *engine) columnsOf(s *style.Style, w float32) multicol {
	x := s.X(e.mem)
	gap := lu(columnGap(s, x, w))
	w = lu(max(w, 0))
	n := int(x.Columns)
	if x.ColumnWidth != style.Auto {
		cw := max(lu(x.ColumnWidth), 1)
		k := max(int((w+gap)/(cw+gap)), 1)
		if n == 0 || k < n {
			n = k
		}
	}
	n = max(n, 1)
	cw := max(float32(math.Round(float64((w+gap)*64/float32(n))))/64-gap, 0)
	return multicol{n: n, w: cw, gap: gap, avail: w}
}

// multicolSizes is a multi-column container's min-content and max-content
// content width, from those of its content as one column, mn and mx.
func (e *engine) multicolSizes(s *style.Style, mn, mx float32) (float32, float32) {
	x := s.X(e.mem)
	if x.ColumnWidth != style.Auto {
		mn = min(mn, x.ColumnWidth)
		mx = max(mx, x.ColumnWidth)
	}
	n := max(int(x.Columns), 1)
	gap := float32(columnGap(s, x, 0) * float32(n-1))
	return float32(mn*float32(n)) + gap, float32(mx*float32(n)) + gap
}

// colFrag is a column or a spanner of a multi-column container: x its
// offset right, top where it goes, h its row's height, lead whether it is
// a row's first column, mid whether it begins inside its first piece,
// where at is.
type colFrag struct {
	x, top, h, at   float32
	span, lead, mid bool
}

// maxColFrags is how many columns and spanners of a multi-column
// container are drawn where they go; the content of any more is drawn in
// the last.
const maxColFrags = 64

// cutTop and cutBottom are the sides at which a box is broken across
// columns.
const (
	cutTop = 1 << iota
	cutBottom
)

// colPin is commands c0 to c1 drawn for fragment k, wherever they are.
type colPin struct{ c0, c1, k int32 }

// colRow is a row of n columns of a multi-column container, h high from
// top.
type colRow struct {
	top, h float32
	n      int
}

// columns lays out multi-column container n's content in columns mc at x
// from y, height its definite content height or style.Auto. It returns
// the bottom of its content, and its rows of columns are e.colRows from
// the index it returns, for the caller to draw and truncate.
func (e *engine) columns(n dom.Ref, s *style.Style, mc multicol, x, y, height float32, st *strut) (float32, int) {
	if e.colPieces.Cap() == 0 {
		e.colPieces = pagemem.NewVec[colPiece](e.scratch, 64)
		e.colFirst = pagemem.NewVec[int32](e.scratch, 8)
		e.colAt = pagemem.NewVec[float32](e.scratch, 8)
		e.colFrags = pagemem.NewVec[colFrag](e.scratch, 8)
		e.colRows = pagemem.NewVec[colRow](e.scratch, 4)
		e.colFrac = pagemem.NewVec[[2]float32](e.scratch, 8)
		e.colPins = pagemem.NewVec[colPin](e.scratch, 8)
	}
	c0, p0, q0, pin0, a0 := e.list.Cmds.Len(), e.colPieces.Len(), e.colFirst.Len(), e.colPins.Len(), e.pend.Len()
	filled, cA := -1, -1
	// A container inside another's columns lays out its own.
	outer, oof := e.colMap, e.colOOF
	e.colMap, e.colOOF = colMap{}, false
	defer func() { e.colMap, e.colOOF = outer, oof }()
	defer e.colPins.Truncate(pin0)
	defer e.colPieces.Truncate(p0)
	defer e.colFirst.Truncate(q0)
	defer e.colFrags.Truncate(q0)
	cm := e.colMap
	defer func() { e.colMap = cm }()
	e.colMap = colMap{}
	// The content is laid out twice: to find where it breaks, then shifted
	// in each column by the part of a pixel its commands cannot be moved
	// by.
	twice := !e.dry && mc.n > 1
	var m streamMark
	var f0, w0 int
	var btop float32
	sst := *st
	if twice {
		m, f0, w0, btop = e.markStream(), e.floats.Len(), e.waiting.Len(), e.bfc.top
		e.dry = true
	}
	end, full := e.colFlow(n, x, mc.w, mc.avail, y, st, p0)
	ps := e.colPieces.Slice()[p0:]
	r0 := e.colRows.Len()
	bottom := e.colPlan(ps, s, mc, y, end, full, height)
	filled = e.colFirst.Len()
	if twice {
		e.dry = false
		e.rewind(m)
		e.floats.Truncate(f0)
		e.waiting.Truncate(w0)
		e.bfc.top = btop
		*st = sst
		k0 := e.colFrac.Len()
		defer e.colFrac.Truncate(k0)
		frags := e.colFrags.Slice()[q0:]
		for k, f := range e.colFirst.Slice()[q0:] {
			cx, start, to := frags[k].x, colStart(ps, f, &frags[k], y), frags[k].top
			e.colFrac.Push([2]float32{cx - float32(snap(x+cx)-snap(x)), to - start - float32(snap(to)-snap(start))})
			// The second layout moves the flow down by that at a column's
			// start.
			if frags[k].mid {
				frags[k].at += e.colFrac.At(e.colFrac.Len() - 1)[1]
			}
		}
		e.colPieces.Truncate(p0)
		e.colMap = colMap{on: true, p0: p0, f0: q0, f1: e.colFirst.Len(), r0: k0, next: q0, y: y}
		e.colFlow(n, x, mc.w, mc.avail, y, st, p0)
		filled, cA = e.colFirst.Len(), e.list.Cmds.Len()
		e.colTail(mc, x)
		e.colAbs(n, a0)
		e.colMap = colMap{}
		ps = e.colPieces.Slice()[p0:]
	}
	e.colBaseline(ps, e.colFirst.Slice()[q0:filled], e.colFrags.Slice()[q0:filled], y)
	if !e.dry {
		e.moveToColumns(c0, cA, filled-q0, ps, e.colFirst.Slice()[q0:], e.colFrags.Slice()[q0:], e.colPins.Slice()[pin0:], x, y)
	}
	return bottom, r0
}

// colTail adds the columns of the last row of mc after those its content
// fills, empty, for the absolute boxes broken across the columns to run
// on into, as the second layout of the content at x has its fragments.
func (e *engine) colTail(mc multicol, x float32) {
	cm := &e.colMap
	np := int32(e.colPieces.Len() - cm.p0)
	if cm.f1 <= cm.f0 || np == 0 || e.colFrags.At(cm.f1-1).span {
		return
	}
	k := 0
	for j := cm.f1 - 1; j >= cm.f0 && !e.colFrags.At(j).span; j-- {
		k++
	}
	f := *e.colFrags.At(cm.f1 - 1)
	start := colStart(e.colPieces.Slice()[cm.p0:], *e.colFirst.At(cm.f1 - 1), &f, cm.y)
	for ; k < mc.n && cm.f1-cm.f0 < maxColFrags; k++ {
		start += f.h
		f.x, f.at, f.mid, f.lead = mc.at(k), start, true, false
		e.colFirst.Push(np - 1)
		e.colFrags.Push(f)
		e.colFrac.Push([2]float32{f.x - float32(snap(x+f.x)-snap(x)), f.top - start - float32(snap(f.top)-snap(start))})
		cm.f1++
	}
}

// colStart is where fragment f, beginning with piece i of ps, begins in
// the content laid out as one column from y.
func colStart(ps []colPiece, i int32, f *colFrag, y float32) float32 {
	switch {
	case f.mid:
		return f.at
	case f.span:
		return ps[i].top
	case !f.lead:
		return ps[i].start
	case i > 0:
		return ps[i-1].bottom
	}
	return y
}

// colPlan puts pieces ps, laid out as one column from y to end, in rows of
// columns mc between their spanners, pushing the fragments and rows, and
// returns the bottom of the last.
func (e *engine) colPlan(ps []colPiece, s *style.Style, mc multicol, y, end, full, height float32) float32 {
	spans := false
	for i := range ps {
		spans = spans || ps[i].span
	}
	fill := !spans && s.X(e.mem).ColumnFillAuto && height != style.Auto
	if spans {
		height = style.Auto
	}
	t, start := y, y
	for i := 0; ; {
		j := i
		for j < len(ps) && !ps[j].span {
			j++
		}
		stop, est := end, full
		if j < len(ps) {
			stop, est = ps[j].top, ps[j].top
		}
		row := ps[i:j]
		h := e.columnHeight(row, mc.n, start, stop, est, height, fill)
		f0 := e.colFirst.Len()
		e.fillColumns(row, int32(i), start, stop, h)
		for k := f0; k < e.colFirst.Len(); k++ {
			at := *e.colAt.At(k - f0)
			e.colFrags.Push(colFrag{x: mc.at(k - f0), top: t, h: h, at: at, lead: k == f0, mid: at != posInf})
		}
		e.colAt.Truncate(0)
		if len(row) > 0 {
			e.colRows.Push(colRow{top: t, h: h, n: e.colFirst.Len() - f0})
		}
		t += h
		if j == len(ps) {
			return t
		}
		e.colFirst.Push(int32(j))
		e.colFrags.Push(colFrag{top: t, span: true})
		t += ps[j].bottom - ps[j].top
		start, i = ps[j].bottom, j+1
	}
}

// colMap is where the lines of a multi-column container's content go, as
// it is laid out the second time from y: the pieces from p0 in
// e.colPieces are in the fragments whose first pieces are
// e.colFirst[f0:f1], each shifted by e.colFrac[r0+k]. The flow has been
// moved down for the fragments before next, by dy.
type colMap struct {
	on                   bool
	p0, f0, f1, r0, next int
	y, dy                float32
}

// colShift is how far right the next line is shifted in its column.
func (e *engine) colShift() float32 {
	cm := &e.colMap
	if !cm.on || !e.colRec || cm.f1 <= cm.f0 {
		return 0
	}
	i := int32(e.colIndex())
	k := cm.f1 - 1
	for k > cm.f0 && *e.colFirst.At(k) > i {
		k--
	}
	return e.colFrac.At(cm.r0 + k - cm.f0)[0]
}

// colIndex is the index among the container's pieces of the next: inside
// a box with break-inside: avoid, the one piece it becomes.
func (e *engine) colIndex() int {
	if e.colMerge >= 0 {
		return e.colMerge - e.colMap.p0
	}
	return e.colPieces.Len() - e.colMap.p0
}

// colBreakShift is how far the flow moves down at the next piece, if it
// begins a column.
func (e *engine) colBreakShift() float32 {
	return e.colShiftTo(e.colIndex(), false)
}

// colShiftTo is how far the flow moves down to the fragments begun before
// piece i, or at it but not inside it, or with mid inside it too.
func (e *engine) colShiftTo(i int, mid bool) float32 {
	cm := &e.colMap
	if !cm.on || !e.colRec {
		return 0
	}
	var d float32
	for cm.next < cm.f1 {
		first := int(*e.colFirst.At(cm.next))
		if first > i || first == i && !mid && e.colFrags.At(cm.next).mid {
			break
		}
		f := e.colFrac.At(cm.r0 + cm.next - cm.f0)[1]
		d += f - cm.dy
		cm.dy, cm.next = f, cm.next+1
	}
	return d
}

// colFlow lays out multi-column container n's content as one column w
// wide, its spanners avail wide, recording its pieces from p0, and returns
// its bottom without the margins at its end, which a column truncates,
// and with them.
func (e *engine) colFlow(n dom.Ref, x, w, avail, y float32, st *strut, p0 int) (float32, float32) {
	rec, pend, force, avoid, merge := e.colRec, e.colPend, e.colForce, e.colAvoid, e.colMerge
	node, cx, cw, base := e.colNode, e.colX, e.colW, e.colBase
	e.colRec, e.colPend, e.colForce, e.colAvoid, e.colMerge = true, posInf, false, false, -1
	e.colNode, e.colX, e.colW, e.colBase = n, x, avail, p0
	end := e.flow(n, x, w, y, st)
	full := max(e.resolve(st, end), e.floatBottom())
	end = max(end, e.floatBottom())
	e.colRec, e.colPend, e.colForce, e.colAvoid, e.colMerge = rec, pend, force, avoid, merge
	e.colNode, e.colX, e.colW, e.colBase = node, cx, cw, base
	ps := e.colPieces.Slice()[p0:]
	for i := 0; i < len(ps); {
		j := i + 1
		for ps[i].para >= 0 && j < len(ps) && ps[j].para == ps[i].para {
			j++
		}
		for k := i; k < j; k++ {
			ps[k].line, ps[k].lines = int32(k-i), int32(j-i)
		}
		i = j
	}
	return end, full
}

// columnRules draws the rules of multi-column container s between the
// columns mc of its rows from r0 in e.colRows, at x, and truncates them.
func (e *engine) columnRules(s *style.Style, bg int, mc multicol, r0 int, x float32) {
	defer e.colRows.Truncate(r0)
	ex := s.X(e.mem)
	if e.dry || ex.RuleStyle == style.BorderNone || ex.RuleWidth <= 0 || s.Flags&style.Hidden != 0 {
		return
	}
	rw := ex.RuleWidth
	if rw >= 1 {
		rw = float32(math.Floor(float64(rw)))
	} else {
		rw = 1
	}
	color := ex.RuleColor
	if color == 0 {
		color = s.Color
	}
	key := e.list.key
	e.list.setKey(e.own)
	lo := e.list.borders()
	var r [4][2]float32
	for _, row := range e.colRows.Slice()[r0:] {
		if row.h <= 0 {
			continue
		}
		for k := 1; k < row.n; k++ {
			mid := x + mc.at(k) - mc.gap/2
			x0, x1 := snap(mid-rw/2), snap(mid-rw/2+rw)
			bs := [4]style.BorderStyle{style.BorderNone, style.BorderNone, style.BorderNone, ex.RuleStyle}
			e.borders(&bs, [4]uint32{color, color, color, color}, x0, snap(row.top), x1, snap(row.top+row.h), [4]int32{0, 0, 0, x1 - x0}, &r)
		}
	}
	e.list.after(bg, lo)
	e.list.setKey(key)
}

// columnHeight is the height of the columns of pieces ps, from top to end,
// or est with the margins there, in n columns: height with fill, else
// balanced, at most height if definite.
func (e *engine) columnHeight(ps []colPiece, n int, top, end, est, height float32, fill bool) float32 {
	if fill {
		return height
	}
	if len(ps) == 0 {
		h := max(end-top, 0)
		if height != style.Auto {
			h = min(h, height)
		}
		return h
	}
	// The runs between forced breaks share the n-1 breaks the columns
	// make, each to the run tallest for its share.
	var runs [64]float32
	var shares [64]int
	nr := 0
	start, low := top, ps[0].bottom
	for i := range ps {
		if i > 0 && ps[i].force {
			if nr < len(runs) {
				runs[nr] = low - start
				nr++
			}
			start, low = ps[i].start, ps[i].bottom
		}
		// A run reaches as low as its content overflows.
		low = max(low, ps[i].bottom)
	}
	if nr < len(runs) {
		runs[nr] = max(est, low) - start
		nr++
	}
	for k := nr; k < n; k++ {
		best := 0
		for r := 1; r < nr; r++ {
			if runs[r]/float32(shares[r]+1) > runs[best]/float32(shares[best]+1) {
				best = r
			}
		}
		shares[best]++
	}
	var h float32
	for r := range nr {
		h = max(h, runs[r]/float32(shares[r]+1))
	}
	h = float32(math.Ceil(float64(h)*64)) / 64
	for i := range ps {
		if ps[i].slack {
			h = max(h, ps[i].tail)
		} else {
			h = max(h, ps[i].bottom-ps[i].top)
		}
	}
	if height != style.Auto {
		h = min(h, height)
	}
	for range len(ps) + 1 {
		f0 := e.colFirst.Len()
		short, bad := e.fillColumns(ps, 0, top, end, h)
		used := e.colFirst.Len() - f0
		e.colFirst.Truncate(f0)
		if used <= n && !bad || short == posInf {
			break
		}
		next := h + short
		if height != style.Auto {
			next = min(next, height)
		}
		if next <= h {
			break
		}
		h = next
	}
	return h
}

// fillColumns puts pieces ps, from top to end, in columns h high, pushing
// each column's first piece, offset by off, onto e.colFirst. It returns
// the least space a column lacked to take one more, and whether a column
// broke where orphans or an avoided break forbid, or the last could not
// take the end, which taller columns may mend.
func (e *engine) fillColumns(ps []colPiece, off int32, top, end, h float32) (float32, bool) {
	short := float32(posInf)
	bad := false
	e.colAt.Truncate(0)
	at := float32(posInf)
	for k := 0; k < len(ps); {
		e.colFirst.Push(off + int32(k))
		e.colAt.Push(at)
		start := top
		switch {
		case at != posInf:
			start = at
		case k > 0:
			start = ps[k].start
		}
		at = posInf
		// Past the columns a container draws, a box's own height goes
		// whole into the last.
		split := e.colAt.Len() < maxColFrags
		if c := colCut(&ps[k], start, start+h); split && c > start {
			short, at = min(short, ps[k].bottom-start-h), c
			continue
		}
		j := k + 1
		for j < len(ps) && !ps[j].force && ps[j].bottom-start <= h {
			j++
		}
		if k == 0 && ps[0].bottom-start > h {
			short = min(short, ps[0].bottom-start-h)
		}
		if j < len(ps) && !ps[j].force {
			short = min(short, ps[j].bottom-start-h)
			if c := colCut(&ps[j], start, start+h); split && c > ps[j].top {
				at, k = c, j
				continue
			}
			// Widows give way to orphans.
			b := j
			for b > k && !colBreakable(ps, k, b, true) {
				b--
			}
			if b == k {
				b = j
				for b > k && !colBreakable(ps, k, b, false) {
					b--
				}
			}
			if b > k {
				j = b
			} else {
				bad = true
			}
		}
		if j == len(ps) && end-start > h {
			short, bad = min(short, end-start-h), true
		}
		k = j
	}
	return short, bad
}

// colCut is where a column from start to lim breaks slack piece p, which
// goes on past lim, or start if it does not: at lim, or above p's tail,
// which goes to the next column whole (Chrome's FinishFragmentation).
func colCut(p *colPiece, start, lim float32) float32 {
	if !p.slack || p.bottom <= lim {
		return start
	}
	c := min(lim, p.bottom-p.tail)
	if c <= p.top {
		return start
	}
	return c
}

// colBreakable reports whether a column beginning with piece k may break
// before piece b: orphans counts the lines of b's paragraph in the column,
// widows, if counted, those after the break.
func colBreakable(ps []colPiece, k, b int, widows bool) bool {
	p := &ps[b]
	if p.avoid {
		return false
	}
	if p.para < 0 || p.line == 0 {
		return true
	}
	return min(p.line, int32(b-k)) >= p.orphans && (!widows || p.lines-p.line >= p.widows)
}

// moveToColumns moves the commands from c0 to the fragments firsts and fs
// the pieces they are drawn with are in: from the one a command's middle
// is in, in content laid out as one column at x from y, or the one pins
// give. Only the commands from cA, of the absolute boxes, go to the
// fragments past the first filled, which no content fills.
func (e *engine) moveToColumns(c0, cA, filled int, ps []colPiece, firsts []int32, fs []colFrag, pins []colPin, x, y float32) {
	var dx, dy, at [64]int32
	nc := min(len(firsts), len(dx))
	for nc > 0 && int(firsts[nc-1]) >= len(ps) {
		nc--
	}
	if nc < 2 {
		return
	}
	if cA < 0 {
		cA = e.list.Cmds.Len()
	}
	for k := range nc {
		start := colStart(ps, firsts[k], &fs[k], y)
		at[k] = snap(start)
		dx[k] = snap(x+fs[k].x) - snap(x)
		dy[k] = snap(fs[k].top) - snap(start)
	}
	slices.SortFunc(pins, func(a, b colPin) int { return int(a.c0 - b.c0) })
	for i := c0; i < e.list.Cmds.Len(); i++ {
		c := e.list.Cmds.At(i)
		k := -1
		for len(pins) > 0 && int(pins[0].c1) <= i {
			pins = pins[1:]
		}
		if len(pins) > 0 && int(pins[0].c0) <= i {
			k = min(int(pins[0].k), nc-1)
		} else {
			mid := c.Y + c.H/2
			k = nc - 1
			if i < cA {
				k = min(k, filled-1)
			}
			for k > 0 && mid < at[k] {
				k--
			}
		}
		c.X += dx[k]
		c.Y += dy[k]
	}
}

// colSlices draws the background and borders of box s, its border box at
// x, top, w wide to bottom, cut where the columns of a multi-column
// container break it, each piece but the last down to its column's
// bottom: in the second layout of the container's content, a box with
// just a background color and borders. It reports whether it did.
func (e *engine) colSlices(s *style.Style, bg int, x, top, w, bottom float32) bool {
	cm := &e.colMap
	if !cm.on || e.dry || !e.colRec && !e.colOOF || e.colRec && e.colMerge >= 0 || s.Flags&style.Hidden != 0 {
		return false
	}
	deco, outlined := s.BgImage != 0, false
	if s.Ext != 0 {
		ex := s.X(e.mem)
		if ex.Native != 0 || e.xformRec != 0 && e.xformS == s || e.clipRec != 0 && e.clipS == s || e.backdropRec != 0 && e.backdropS == s {
			return false
		}
		_, round := radii(ex, 1<<20, 1<<20)
		outlined = ex.OutlineStyle != style.BorderNone && ex.OutlineWidth > 0
		deco = deco || round || ex.Shadow != 0 || outlined
	}
	if bg < 0 && !outlined {
		return false
	}
	var starts [64]float32
	ka, kb := e.colFragsOf(top, bottom, &starts)
	if ka < 0 || kb <= ka {
		return false
	}
	if deco {
		e.colDecorate(s, bg, x, top, w, bottom, ka, kb, &starts)
		return true
	}
	e.left, e.right, e.top, e.bottom = min(e.left, x), max(e.right, x+w), min(e.top, top), max(e.bottom, bottom)
	key := e.list.key
	e.list.setKey(e.own)
	lo := e.list.borders()
	bw := borderWidths(s)
	var r [4][2]float32
	fs := e.colFrags.Slice()[cm.f0:cm.f1]
	for k := ka; k <= kb; k++ {
		fx := e.colFrac.At(cm.r0 + k)[0]
		x0, x1 := snap(x+fx), snap(x+w+fx)
		y0f, y1f := top, bottom
		if k > ka {
			y0f = starts[k]
		}
		if k < kb {
			y1f = starts[k] + fs[k].h
		}
		y0, y1 := snap(y0f), snap(y1f)
		c0 := e.list.Cmds.Len()
		if k == ka {
			c := e.list.Cmds.At(bg)
			c.X, c.Y, c.W, c.H = x0, y0, max(x1-x0, 0), max(y1-y0, 0)
			e.colPins.Push(colPin{c0: int32(bg), c1: int32(bg + 1), k: int32(k)})
		} else if s.Background>>24 != 0 {
			e.list.add(CmdRect, x0, y0, max(x1-x0, 0), max(y1-y0, 0), s.Background, 0)
		}
		if s.BorderStyle != style.BorderNone {
			w := bw
			if k > ka {
				w[style.Top] = 0
			}
			if k < kb {
				w[style.Bottom] = 0
			}
			e.placedBorders(&s.SideStyle, s.BorderRGBA(), x0, y0, x1, y1, w, &r)
		}
		e.colPins.Push(colPin{c0: int32(c0), c1: int32(e.list.Cmds.Len()), k: int32(k)})
	}
	e.list.after(bg, lo)
	e.list.setKey(key)
	return true
}

// colSlack records the own height of a box with content from top, its
// pieces from p0, below them to its content box's bottom at end and its
// border box's at bottom, as a slack piece, and returns bottom moved down
// as the second layout moves the flow to the last column it is in.
func (e *engine) colSlack(p0 int, top, end, bottom float32) float32 {
	if !e.colRec {
		return bottom
	}
	for _, p := range e.colPieces.Slice()[p0:] {
		top = max(top, p.bottom)
	}
	if end <= top {
		return bottom
	}
	tail := bottom - end
	bottom += e.colShiftTo(e.colIndex(), true)
	e.colPiece(colPiece{top: top, bottom: bottom, tail: tail, para: -1, slack: true})
	return bottom
}

// colDecorate draws box s as colSlices does, a box with rounded corners
// or an outline: each piece as a box of its own, its corners square and
// its borders open where it breaks, its outline whole, as Blink paints a
// fragment with the sides it includes.
func (e *engine) colDecorate(s *style.Style, bg int, x, top, w, bottom float32, ka, kb int, starts *[64]float32) {
	cm := &e.colMap
	fs := e.colFrags.Slice()[cm.f0:cm.f1]
	key, hits := e.list.key, e.hits
	piece := func(k int) (float32, float32) {
		y0, y1 := top, bottom
		if k > ka {
			y0 = starts[k]
		}
		if k < kb {
			y1 = starts[k] + fs[k].h
		}
		return y0, y1
	}
	var whole, before float32
	for k := ka; k <= kb; k++ {
		y0, y1 := piece(k)
		whole += y1 - y0
	}
	for k := ka; k <= kb; k++ {
		fx := e.colFrac.At(cm.r0 + k)[0]
		y0, y1 := piece(k)
		// The whole box is above the piece by the pieces before, from
		// its snapped top and from its top in the column, where it is
		// moved by whole pixels from where its content is laid out.
		t := float32(snap(y0)) - before
		e.decoWhole = [2]float32{t, t + whole}
		e.decoExact = y0 - before + fs[k].top - starts[k] - float32(snap(fs[k].top)-snap(starts[k]))
		before += y1 - y0
		cs := *s
		e.decoCut = 0
		if k > ka {
			cs.Border[style.Top], cs.Pad[style.Top] = 0, 0
			e.decoCut |= cutTop
		}
		if k < kb {
			cs.Border[style.Bottom], cs.Pad[style.Bottom] = 0, 0
			e.decoCut |= cutBottom
		}
		c0, slot, shadow := e.list.Cmds.Len(), bg, -1
		shadows := s.X(e.mem).Shadow != 0
		switch {
		case k > ka && bg < 0:
			// A box with just an outline has nothing to paint under its
			// content.
			slot = -1
			e.hits = false
		case k > ka:
			// A piece's background, drawn after the box's content, paints
			// right after the first's, under it.
			e.list.setKey(e.own)
			c0 = e.list.borders()
			if shadows {
				shadow = e.list.background(0)
			}
			slot = e.list.background(s.Background)
			e.list.setKey(key)
			e.hits = false
		case bg < 0:
		case shadows:
			e.colPins.Push(colPin{c0: int32(bg) - 1, c1: int32(bg + 1), k: int32(k)})
		default:
			e.colPins.Push(colPin{c0: int32(bg), c1: int32(bg + 1), k: int32(k)})
		}
		e.decorate(&cs, slot, x+fx, y0, w, y1-y0)
		e.hits = hits
		if shadow >= 0 {
			e.list.anchor(shadow, bg)
		}
		if k > ka && bg >= 0 {
			e.list.anchor(slot, bg)
		}
		e.colPins.Push(colPin{c0: int32(c0), c1: int32(e.list.Cmds.Len()), k: int32(k)})
	}
	e.decoCut = 0
}

// colAbs lays out the absolute boxes pending from a0 whose containing
// block is an inline box in multi-column container n, while the columns
// of its content are known: each is broken across the columns as its
// containing block is, which Chrome lays out in each column's piece of
// the inline box.
func (e *engine) colAbs(n dom.Ref, a0 int) {
	for i := a0; i < e.pend.Len(); i++ {
		p := e.pend.At(i)
		if p.done || p.fixed || p.top {
			continue
		}
		c := e.inlineCB(p.n)
		if c == nil {
			continue
		}
		a := c.n
		for a != 0 && a != n {
			a = e.doc.Parent(a)
		}
		if a == 0 {
			continue
		}
		p.done = true
		e.colOOF = true
		e.absBox(*p, 0, 0, 0, 0)
		e.colOOF = false
	}
}

// colWhole puts the commands from c0, a box with its top at top laid out
// whole, in the column its top is in.
func (e *engine) colWhole(c0 int, top float32) {
	if !e.colMap.on || e.dry {
		return
	}
	var starts [64]float32
	k, _ := e.colFragsOf(top, top, &starts)
	e.colPins.Push(colPin{c0: int32(c0), c1: int32(e.list.Cmds.Len()), k: int32(max(k, 0))})
}

// colLine records a line of height h at l.y as a piece of a multi-column
// container's content.
func (e *engine) colLine(l *liner, h float32) {
	if !e.colRec || h <= 0 {
		return
	}
	s := e.styleOf(l.container)
	o, w := int32(2), int32(2)
	if s.Ext != 0 {
		x := s.X(e.mem)
		o, w = int32(min(x.Orphans, 1<<20)), int32(min(x.Widows, 1<<20))
	}
	e.colPiece(colPiece{top: l.y, bottom: l.y + h, base: e.base, para: e.colPara, orphans: o, widows: w})
}

// colPiece records piece p, starting a column where the boxes pending
// begin.
func (e *engine) colPiece(p colPiece) {
	p.start = min(p.top, e.colPend)
	p.force = p.force || e.colForce
	p.avoid = p.avoid || e.colAvoid
	e.colPend, e.colForce, e.colAvoid = posInf, false, false
	e.colPieces.Push(p)
}

// colBlock lays out block-level box n of style s in a multi-column
// container's flow, its border box from top: a formatting context root
// (fc), a table or a replaced box as one piece, and other boxes as their
// pieces, joined as one with break-inside: avoid.
func (e *engine) colBlock(n dom.Ref, s *style.Style, fc bool, cx, cw, y float32, st *strut, top, floor float32, cleared, separated bool) float32 {
	var x *style.Ext
	if s.Ext != 0 {
		x = s.X(e.mem)
	}
	if x != nil {
		e.colForce = e.colForce || x.BreakBefore == style.BreakColumn
		e.colAvoid = e.colAvoid || x.BreakBefore == style.BreakAvoid
	}
	if s.Float != style.FloatNone || s.Position == style.PosAbsolute || s.Position == style.PosFixed {
		return e.placeBlock(n, s, cx, cw, y, st, floor, cleared, separated)
	}
	if e.isSpanner(n, s) && e.doc.Parent(n) == e.colNode {
		return e.colSpanner(n, s, y, st)
	}
	p0 := e.colPieces.Len()
	if fc || e.isReplaced(n) || s.Display == style.DisplayTable {
		if d := e.colBreakShift(); d != 0 {
			y, top, floor = y+d, top+d, floor+d
		}
		sx := e.colShift()
		e.colRec = false
		y = e.placeBlock(n, s, cx+sx, cw, y, st, floor, cleared, separated)
		e.colRec = true
		if y > top {
			e.colPiece(colPiece{top: top, bottom: y, para: -1})
		}
	} else {
		avoid := x != nil && x.BreakInside == style.BreakAvoid
		merge := e.colMerge
		if avoid && merge < 0 {
			e.colMerge = p0
		}
		y = e.placeBlock(n, s, cx, cw, y, st, floor, cleared, separated)
		e.colMerge = merge
		if ps := e.colPieces.Slice()[p0:]; len(ps) > 0 && avoid {
			p := ps[0]
			p.top, p.bottom, p.para, p.slack = p.start, y, -1, false
			for i := range ps {
				p.bottom = max(p.bottom, ps[i].bottom)
			}
			e.colPieces.Truncate(p0)
			e.colPieces.Push(p)
		}
	}
	if x != nil {
		e.colForce = e.colForce || x.BreakAfter == style.BreakColumn
		e.colAvoid = e.colAvoid || x.BreakAfter == style.BreakAvoid
	}
	return y
}

// isSpanner reports whether block-level box n of style s spans the columns
// of the multi-column container it is in, which must be its parent.
func (e *engine) isSpanner(n dom.Ref, s *style.Style) bool {
	if s.Ext == 0 || !s.X(e.mem).ColumnSpanAll || e.outOfFlow(s) || s.Float != style.FloatNone || e.inlineLevel(n) {
		return false
	}
	p := e.doc.Parent(n)
	return p != 0 && e.isElement(p) && e.isMulticol(p, e.styleOf(p))
}

// colSpanner lays out spanner n of style s across its multi-column
// container below the columns above it, which end at y without the margins
// pending in st, and returns the top of the columns below it.
func (e *engine) colSpanner(n dom.Ref, s *style.Style, y float32, st *strut) float32 {
	y = max(y, e.floatBottom())
	e.flushWaiting(y)
	*st = strut{}
	var m strut
	if i := e.colPieces.Len() - 1; i >= e.colBase {
		if p := e.colPieces.At(i); p.span && p.bottom == y {
			m.add(p.mb)
			p.bottom -= p.mb
			y = p.bottom
		}
	}
	y += e.colBreakShift()
	rec := e.colRec
	e.colRec = false
	bottom := e.resolve(&m, e.placeBlock(n, s, e.colX, e.colW, y, &m, negInf, false, false))
	e.colRec = rec
	e.colPend, e.colForce, e.colAvoid = posInf, false, false
	e.colPieces.Push(colPiece{top: y, bottom: bottom, start: y, mb: s.Margin[style.Bottom], para: -1, span: true})
	return bottom
}

// colBaseline sets the last baseline of a multi-column container whose
// content, laid out as one column from y, is pieces ps in fragments firsts
// and fs: the lowest of its lines' where their columns put them.
func (e *engine) colBaseline(ps []colPiece, firsts []int32, fs []colFrag, y float32) {
	if len(firsts) < 2 {
		return
	}
	base, found := float32(0), false
	k := 0
	for i := range ps {
		for k+1 < len(firsts) && int(firsts[k+1]) <= i {
			k++
		}
		if ps[i].para < 0 || int(firsts[k]) > i {
			continue
		}
		b := ps[i].base + fs[k].top - colStart(ps, firsts[k], &fs[k], y)
		if !found || b > base {
			base, found = b, true
		}
	}
	if found {
		e.base, e.hasBase = base, true
	}
}

// colFragsOf finds the fragments that the content from top to bottom is
// in, as the second layout of a multi-column container's content has
// recorded it so far: the first and the last, -1 for none, and where they
// begin in starts.
func (e *engine) colFragsOf(top, bottom float32, starts *[64]float32) (int, int) {
	cm := &e.colMap
	ps := e.colPieces.Slice()[cm.p0:]
	firsts := e.colFirst.Slice()[cm.f0:cm.f1]
	fs := e.colFrags.Slice()[cm.f0:cm.f1]
	ka, kb := -1, -1
	for k := range min(len(firsts), len(starts)) {
		if int(firsts[k]) >= len(ps) {
			break
		}
		starts[k] = colStart(ps, firsts[k], &fs[k], cm.y)
		if starts[k] <= top {
			ka = k
		}
		if starts[k] < bottom {
			kb = k
		}
	}
	return ka, kb
}

// colBoxShift is how far right a box from top to bottom is shifted in its
// column, as colShift shifts a line.
func (e *engine) colBoxShift(top, bottom float32) float32 {
	if !e.colMap.on || !e.colRec {
		return 0
	}
	var starts [64]float32
	_, k := e.colFragsOf(top, (top+bottom)/2, &starts)
	if k < 0 {
		return 0
	}
	return e.colFrac.At(e.colMap.r0 + k)[0]
}
