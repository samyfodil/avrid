package layout

import (
	"math"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Tables use CSS's automatic table layout with separated borders. The grid
// (rows in thead, body, tfoot order; cells with their spans; columns) is
// built in the scratch Vecs above any enclosing table's entries.

type cell struct {
	node       dom.Ref
	row, col   int32
	rows, cols int32   // spans
	mn, mx     float32 // border-box min-content and max-content widths
	fixed, pct float32 // a specified border-box width, or a percentage
	h, base    float32 // laid out border-box height; first baseline from the top
	inner      float32 // the border-box height of its content alone, which it aligns
	// p0, p1 are the absolute boxes a positioned cell contains, pending
	// until it is placed in its row; p0 is -1 if none wait.
	p0, p1  int32
	c0, c1  uint32   // content commands, laid out with the cell's top at 0
	in      overflow // the edges of its content, laid out there
	bg      int32
	rowBg   int32 // its row's background color under it, or -1
	groupBg int32 // its row group's background color under that, or -1
	x, w    float32
	own     uint32 // the paint key its background and borders go in
	// mark is a mark at its border box's top left if it is sticky, else
	// noMark, and sk its index in stickies once placed.
	mark uint32
	sk   int32
}

type column struct {
	mn, mx     float32
	fixed, pct float32
	pctExtra   float32 // in fixed layout, the padding and borders of the cell giving pct
	w, x       float32
	until      int32 // rows before this index are covered by a rowspan
	start      bool  // a cell starts in it
	sized      bool  // a column element gives it a width
	to         int32 // its index once the columns are merged
}

type row struct {
	node, group dom.Ref
	h, y, base  float32
	inset       float32 // the least padding and border below a cell's content
	dx, dy      float32 // the relative offset of the row and its group
	bg, gbg     int32   // backgrounds of the row and of a group it starts, as background gives them
	cellBg      bool    // the row's background is a color its cells paint under them
	gCellBg     bool    // the same for its group's
	// The pending absolute boxes whose containing block is the row, and
	// on a group's last row the group, if positioned.
	p0, p1, gp0, gp1 int32
	gstart, gend     bool // first and last row of its group
	// stick is the row if sticky, gstick on its group's first row the
	// group; gsk is the group's index in stickies once placed. [cd0,
	// cd1) are the commands placeCells draws its cells' backgrounds with.
	stick, gstick stickyPart
	gsk           int32
	cd0, cd1      uint32
}

// stickyPart is a sticky row or row group: its index in stickies once
// placed or -1, a mark at its top left, the commands laid out in it and
// the paint key of its background.
type stickyPart struct {
	sk          int32
	mark        uint32
	c0, c1, own uint32
}

// grid is one table's slice of the scratch Vecs.
type grid struct {
	n                  dom.Ref
	s                  *style.Style
	cell0, col0, row0  int
	ncells, ncols, nrs int
	w                  float32 // border-box width
	spacing, vspacing  float32 // border-spacing between columns and between rows
	// In the collapsing border model, the grid's edges in e.edges from
	// edge0, and the styles the table and its cells are laid out with,
	// bound from binds[bmark].
	collapse     bool
	edge0, bmark int
	styles       pagemem.Ref
}

func (g *grid) cell(e *engine, i int) *cell  { return e.cells.At(g.cell0 + i) }
func (g *grid) col(e *engine, i int) *column { return e.cols.At(g.col0 + i) }
func (g *grid) row(e *engine, i int) *row    { return e.rows.At(g.row0 + i) }

func (e *engine) release(g *grid) {
	if g.collapse {
		e.unbind(g.bmark)
		e.edges.Truncate(g.edge0)
	}
	e.cells.Truncate(g.cell0)
	e.cols.Truncate(g.col0)
	e.rows.Truncate(g.row0)
}

// tableBlock lays out a block-level table and returns its bottom.
func (e *engine) tableBlock(n dom.Ref, cx, cw, y float32, st *strut, floor float32, cleared bool) float32 {
	s := e.styleOf(n)
	// A list marker stands on its first row's baseline, not in it.
	mk := e.marker
	e.marker.active = false
	bs := e.enter(n, s, kindFlow, cw)
	g := e.tableGrid(n, cw)
	s = g.s
	ml := boxOffset(s, e.parentAlign(n), cw, g.w, s.Margin[style.Left], s.Margin[style.Right])
	above := *st
	st.add(s.Margin[style.Top])
	y = e.clearTop(st, above, y, floor, cleared)
	e.tableAbs(n, tableStart(s, cx+ml, g.w), y+s.Border[style.Top])
	had := e.hasFirst
	h, base := e.tablePlace(&g, cx+ml, y)
	if g.nrs > 0 && !had {
		// Its first baseline is its first row's, not a caption's.
		e.firstBase, e.hasFirst = y+base, true
	}
	e.release(&g)
	e.contentEnd(&bs, s, cx+ml+s.Border[style.Left], y+s.Border[style.Top],
		g.w-s.Border[style.Left]-s.Border[style.Right], h-s.Border[style.Top]-s.Border[style.Bottom])
	e.leave(&bs, s)
	st.add(s.Margin[style.Bottom])
	e.marker = mk
	return y + h
}

// inlineTable lays out an inline table at the origin; its baseline is its
// first row's.
func (e *engine) inlineTable(n dom.Ref, avail float32, kind uint8) (w, h, asc float32) {
	s := e.styleOf(n)
	bs := e.enter(n, s, kind, avail)
	ml, mr := s.Margin[style.Left], s.Margin[style.Right]
	g := e.tableGrid(n, avail)
	s = g.s
	y0 := s.Margin[style.Top]
	e.tableAbs(n, tableStart(s, ml, g.w), y0+s.Border[style.Top])
	th, base := e.tablePlace(&g, ml, y0)
	e.release(&g)
	e.contentEnd(&bs, s, ml+s.Border[style.Left], y0+s.Border[style.Top],
		g.w-s.Border[style.Left]-s.Border[style.Right], th-s.Border[style.Top]-s.Border[style.Bottom])
	e.leave(&bs, s)
	h = y0 + th + s.Margin[style.Bottom]
	return ml + g.w + mr, h, y0 + base
}

// tableStart is the static position a table at x, w wide, gives its
// absolute children: its top left inner corner, or top right in
// right-to-left text.
func tableStart(s *style.Style, x, w float32) float32 {
	if s.RTL() {
		return x + w - s.Border[style.Right]
	}
	return x + s.Border[style.Left]
}

// tableAbs gives the absolutely positioned children of a table, its row
// groups and rows the table's top left corner as their static position.
func (e *engine) tableAbs(n dom.Ref, x, y float32) {
	d := e.doc
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if !e.isElement(c) {
			continue
		}
		cs := e.styleOf(c)
		switch {
		case cs.Display == style.DisplayNone:
		case cs.Position == style.PosAbsolute || cs.Position == style.PosFixed:
			e.staticPos(c, x, y, e.parentRTL(c))
		case cs.Display == style.DisplayRow || cs.Display == style.DisplayRowGroup ||
			cs.Display == style.DisplayHeaderGroup || cs.Display == style.DisplayFooterGroup:
			e.tableAbs(c, x, y)
		}
	}
}

// tableSizes is a table's min-content and max-content border-box width.
func (e *engine) tableSizes(n dom.Ref) (mn, mx float32) {
	g := e.tableGrid(n, -1)
	s := g.s
	sp := g.spacing * float32(g.ncols+1)
	if g.ncols == 0 {
		sp = 0
	}
	for i := range g.ncols {
		c := g.col(e, i)
		mn += c.mn
		mx += max(c.mx, c.mn)
	}
	e.release(&g)
	hx := hExtra(s)
	capMin := e.captionMin(n)
	mn, mx = max(mn+sp+hx, capMin), max(mx+sp+hx, capMin)
	if s.Width != style.Auto && s.Flags&style.PctWidth == 0 {
		w := max(intrinsicClamp(s, s.Width-hx)+hx, mn)
		return w, w
	}
	return max(intrinsicClamp(s, mn-hx)+hx, mn), max(intrinsicClamp(s, mx-hx)+hx, mn)
}

// rowGroups visits the row groups and bare rows of a table in visual
// order: the first thead, the body, then the first tfoot.
func (e *engine) rowGroups(n dom.Ref, visit func(group, r dom.Ref)) {
	d := e.doc
	var head, foot dom.Ref
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if !e.isElement(c) {
			continue
		}
		switch e.styleOf(c).Display {
		case style.DisplayHeaderGroup:
			if head == 0 {
				head = c
			}
		case style.DisplayFooterGroup:
			if foot == 0 {
				foot = c
			}
		}
	}
	rows := func(group dom.Ref) {
		for r := d.FirstChild(group); r != 0; r = d.Next(r) {
			if e.isElement(r) && e.styleOf(r).Display == style.DisplayRow {
				visit(group, r)
			}
		}
	}
	if head != 0 {
		rows(head)
	}
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if !e.isElement(c) || c == head || c == foot {
			continue
		}
		switch e.styleOf(c).Display {
		case style.DisplayRow:
			visit(0, c)
		case style.DisplayRowGroup, style.DisplayHeaderGroup, style.DisplayFooterGroup:
			rows(c)
		}
	}
	if foot != 0 {
		rows(foot)
	}
}

func spanAttr(d *dom.Document, n dom.Ref, name string, def, limit int) int {
	v, ok := d.Attr(n, name)
	if !ok {
		return def
	}
	k, ok := parseInt(v)
	if !ok || k < 1 {
		return def
	}
	return min(k, limit)
}

// tableGrid builds table n's grid and column widths for a containing block
// of width cw (-1: only the min and max widths are wanted).
func (e *engine) tableGrid(n dom.Ref, cw float32) grid {
	d := e.doc
	s := e.styleOf(n)
	g := grid{n: n, s: s, cell0: e.cells.Len(), col0: e.cols.Len(), row0: e.rows.Len(), spacing: s.Spacing[0], vspacing: s.Spacing[1]}
	var group dom.Ref
	e.rowGroups(n, func(gr, r dom.Ref) {
		if e.rows.Len() > g.row0 && gr != group {
			e.rows.Last().gend = true
		}
		e.rows.Push(row{node: r, group: gr, bg: -1, gbg: -1})
		if gr != group && gr != 0 {
			e.rows.Last().gstart = true
		}
		group = gr
	})
	if e.rows.Len() > g.row0 {
		e.rows.Last().gend = true
	}
	g.nrs = e.rows.Len() - g.row0
	ensure := func(k int) {
		for g.ncols < k {
			e.cols.Push(column{})
			g.ncols++
		}
	}
	for ri := range g.nrs {
		r := g.row(e, ri).node
		col := 0
		for c := d.FirstChild(r); c != 0; c = d.Next(c) {
			if !e.isElement(c) || e.styleOf(c).Display != style.DisplayCell {
				continue
			}
			for col < g.ncols && g.col(e, col).until > int32(ri) {
				col++
			}
			span := "colspan"
			if d.NS(c) == dom.NSMathML {
				span = "columnspan"
			}
			cs := spanAttr(d, c, span, 1, 1000)
			rs := min(spanAttr(d, c, "rowspan", 1, 65534), g.nrs-ri)
			if v, ok := d.Attr(c, "rowspan"); ok {
				if k, ok := parseInt(v); ok && k == 0 {
					rs = g.nrs - ri
				}
			}
			ensure(col + cs)
			for k := col; k < col+cs; k++ {
				cc := g.col(e, k)
				cc.until = max(cc.until, int32(ri+rs))
			}
			g.col(e, col).start = true
			e.cells.Push(cell{node: c, row: int32(ri), col: int32(col), rows: int32(rs), cols: int32(cs), bg: -1})
			col += cs
		}
	}
	g.ncells = e.cells.Len() - g.cell0
	e.columnElements(&g, ensure)
	e.mergeColumns(&g)
	// In right-to-left text the first column is the rightmost: the grid
	// is numbered from the left from here on.
	if s.RTL() {
		for i := range g.ncells {
			c := g.cell(e, i)
			c.col = int32(g.ncols) - c.col - c.cols
		}
		for i, j := 0, g.ncols-1; i < j; i, j = i+1, j-1 {
			a, b := g.col(e, i), g.col(e, j)
			*a, *b = *b, *a
		}
	}
	if s.Flags&style.Collapse != 0 {
		e.collapse(&g)
	}
	fixed := s.Ext != 0 && s.X(e.mem).TableFixed && s.Width != style.Auto
	for i := range g.ncells {
		c := g.cell(e, i)
		node := c.node
		cs := e.styleOf(node)
		hx := hExtra(cs)
		if !fixed {
			mn, mx := e.contentSizes(node)
			c = g.cell(e, i)
			c.mn, c.mx = mn+hx, mx+hx
		}
		if cs.Width != style.Auto {
			if cs.Flags&style.PctWidth != 0 {
				c.pct = cs.Width
			} else {
				c.fixed = specWidth(cs, 0) + hx
				c.mx = max(c.mn, c.fixed)
			}
		}
		if cs.WhiteSpace == style.WSNoWrap && c.fixed == 0 {
			c.mn = c.mx
		}
	}
	if fixed {
		g.w = e.fixedWidth(&g, cw)
		return g
	}
	e.columnWidths(&g)
	g.w = e.tableWidth(&g, cw)
	return g
}

// fixedWidth is the fixed table layout algorithm (CSS 2.1 17.5.2.1): the
// columns take the widths their column elements give, or else the cells of
// the first row, spanning cells split evenly; the others share what is
// left, and a table too narrow for them widens. It returns the table's
// border-box width; for cw < 0, that is only the columns'.
func (e *engine) fixedWidth(g *grid, cw float32) float32 {
	s := g.s
	for i := range g.ncells {
		c := g.cell(e, i)
		if c.row != 0 {
			break
		}
		// A percentage, like a length, is of the cell's content box.
		extra := float32(0)
		if c.pct > 0 {
			extra = hExtra(e.styleOf(c.node)) / float32(c.cols)
		}
		for k := c.col; k < c.col+c.cols; k++ {
			if col := g.col(e, int(k)); col.fixed == 0 && col.pct == 0 {
				col.fixed, col.pct, col.pctExtra = c.fixed/float32(c.cols), c.pct/float32(c.cols), extra
			}
		}
	}
	hx := hExtra(s)
	sp := float32(0)
	if g.ncols > 0 {
		sp = g.spacing * float32(g.ncols+1)
	}
	if cw < 0 {
		sum := float32(0)
		for i := range g.ncols {
			col := g.col(e, i)
			col.mn, col.mx = col.fixed, col.fixed
			sum += col.fixed
		}
		return sum + sp + hx
	}
	w := style.Resolve(s.Width, s.Flags&style.PctWidth != 0, cw)
	if s.Flags&style.BorderBox == 0 {
		w += hx
	}
	w = max(tableClamp(s, w, cw), e.captionMin(g.n))
	avail := max(w-sp-hx, 0)
	var total float32
	auto := 0
	for i := range g.ncols {
		col := g.col(e, i)
		switch {
		case col.pct > 0:
			col.w = col.pct*avail/100 + col.pctExtra
		case col.fixed > 0:
			col.w = col.fixed
		default:
			col.w = 0
			auto++
		}
		total += col.w
	}
	switch {
	case total >= avail:
		w = total + sp + hx
	case auto > 0:
		share := (avail - total) / float32(auto)
		for i := range g.ncols {
			if col := g.col(e, i); col.pct == 0 && col.fixed == 0 {
				col.w = share
			}
		}
	case total > 0:
		k := avail / total
		for i := range g.ncols {
			g.col(e, i).w *= k
		}
	}
	x := float32(0)
	for i := range g.ncols {
		c := g.col(e, i)
		c.x = x
		x += c.w + g.spacing
	}
	return w
}

// mergeColumns merges each column no cell starts in and no column
// element gives a width into the one before it, as Blink merges them: it
// has no width or spacing of its own, and the cells across it span one
// column less.
func (e *engine) mergeColumns(g *grid) {
	n := 0
	for i := range g.ncols {
		c := g.col(e, i)
		if i == 0 || c.start || c.sized {
			c.to = int32(n)
			n++
		} else {
			c.to = int32(n - 1)
		}
	}
	if n == g.ncols {
		return
	}
	for i := range g.ncells {
		c := g.cell(e, i)
		first, last := g.col(e, int(c.col)).to, g.col(e, int(c.col+c.cols-1)).to
		c.col, c.cols = first, last-first+1
	}
	for i := range g.ncols {
		if c := *g.col(e, i); i == 0 || c.start || c.sized {
			*g.col(e, int(c.to)) = c
		}
	}
	e.cols.Truncate(g.col0 + n)
	g.ncols = n
}

// columnElements applies col and colgroup widths.
func (e *engine) columnElements(g *grid, ensure func(int)) {
	d := e.doc
	k := 0
	apply := func(n dom.Ref, span int) {
		s := e.styleOf(n)
		ensure(k + span)
		for i := k; i < k+span; i++ {
			c := g.col(e, i)
			if s.Width != style.Auto {
				c.sized = true
				if s.Flags&style.PctWidth != 0 {
					c.pct = max(c.pct, s.Width)
				} else {
					c.fixed = max(c.fixed, s.Width)
				}
			}
		}
		k += span
	}
	for c := d.FirstChild(g.n); c != 0; c = d.Next(c) {
		if !e.isElement(c) {
			continue
		}
		switch e.styleOf(c).Display {
		case style.DisplayColumn:
			apply(c, spanAttr(d, c, "span", 1, 1000))
		case style.DisplayColumnGroup:
			has := false
			for col := d.FirstChild(c); col != 0; col = d.Next(col) {
				if e.isElement(col) && e.styleOf(col).Display == style.DisplayColumn {
					apply(col, spanAttr(d, col, "span", 1, 1000))
					has = true
				}
			}
			if !has {
				apply(c, spanAttr(d, c, "span", 1, 1000))
			}
		}
	}
}

// columnWidths gives each column its min and max width: single-column cells
// first, then spanning cells spread what their columns lack.
func (e *engine) columnWidths(g *grid) {
	for i := range g.ncells {
		c := *g.cell(e, i)
		if c.cols != 1 {
			continue
		}
		col := g.col(e, int(c.col))
		col.mn = max(col.mn, c.mn)
		col.mx = max(col.mx, c.mx)
		col.fixed = max(col.fixed, c.fixed)
		col.pct = max(col.pct, c.pct)
	}
	for i := range g.ncols {
		col := g.col(e, i)
		if col.fixed > 0 {
			col.mx = max(col.fixed, col.mn)
		}
		col.mx = max(col.mx, col.mn)
	}
	for span := int32(2); ; span++ {
		more := false
		for i := range g.ncells {
			c := *g.cell(e, i)
			if c.cols < span {
				continue
			}
			if c.cols > span {
				more = true
				continue
			}
			var mn, mx float32
			for k := c.col; k < c.col+c.cols; k++ {
				col := g.col(e, int(k))
				mn += col.mn
				mx += col.mx
			}
			sp := mul(g.spacing, float32(c.cols-1))
			grow := func(need, have float32, pick func(*column) *float32) {
				extra := need - sp - have
				if extra <= 0 {
					return
				}
				for k := c.col; k < c.col+c.cols; k++ {
					col := g.col(e, int(k))
					share := 1 / float32(c.cols)
					if mx > 0 {
						share = col.mx / mx
					}
					*pick(col) += mul(extra, share)
				}
			}
			grow(c.mn, mn, func(col *column) *float32 { return &col.mn })
			grow(max(c.mx, c.fixed), mx, func(col *column) *float32 { return &col.mx })
			for k := c.col; k < c.col+c.cols; k++ {
				col := g.col(e, int(k))
				col.mx = max(col.mx, col.mn)
			}
		}
		if !more {
			break
		}
	}
}

// tableClamp applies min-width and max-width to a table's border-box width
// w, which its columns and captions may still widen, as Blink's
// ComputeUsedInlineSizeForTableFragment does.
func tableClamp(s *style.Style, w, cw float32) float32 {
	hx := hExtra(s)
	return clampWidth(s, w-hx, cw) + hx
}

// tableWidth picks the table's border-box width and distributes it over
// the columns.
func (e *engine) tableWidth(g *grid, cw float32) float32 {
	s := g.s
	hx := hExtra(s)
	sp := float32(0)
	if g.ncols > 0 {
		sp = g.spacing * float32(g.ncols+1)
	}
	var sumMin, sumMax float32
	for i := range g.ncols {
		c := g.col(e, i)
		sumMin += c.mn
		sumMax += c.mx
	}
	capMin := e.captionMin(g.n)
	if cw < 0 {
		return max(sumMin+sp+hx, capMin)
	}
	avail := max(cw-s.Margin[style.Left]-s.Margin[style.Right], 0)
	var w float32
	if spec := style.Resolve(s.Width, s.Flags&style.PctWidth != 0, cw); spec != style.Auto {
		if s.Flags&style.BorderBox == 0 {
			spec += hx
		}
		w = spec
	} else {
		w = min(avail, sumMax+sp+hx)
		var pctSum float32
		for i := range g.ncols {
			pctSum += g.col(e, i).pct
		}
		if pctSum > 0 {
			// Percentage columns stretch an auto table up to the available width.
			for i := range g.ncols {
				c := g.col(e, i)
				if c.pct > 0 {
					w = max(w, min(avail, c.mx*100/c.pct+sp+hx))
				}
			}
		}
	}
	w = max(tableClamp(s, w, cw), sumMin+sp+hx, capMin)
	target := w - sp - hx
	e.distribute(g, target, sumMin, sumMax)
	x := float32(0)
	for i := range g.ncols {
		c := g.col(e, i)
		c.x = x
		x += c.w + g.spacing
	}
	return w
}

func (e *engine) distribute(g *grid, target, sumMin, sumMax float32) {
	if g.ncols == 0 {
		return
	}
	if target <= sumMin {
		for i := range g.ncols {
			c := g.col(e, i)
			c.w = c.mn
		}
		return
	}
	left := target
	var autoMin, autoMax, fixedSum float32
	nAuto := 0
	for i := range g.ncols {
		c := g.col(e, i)
		switch {
		case c.pct > 0:
			c.w = max(c.mn, lu(c.pct*target/100))
			left -= c.w
		case c.fixed > 0:
			c.w = c.mx
			fixedSum += c.w
		default:
			autoMin += c.mn
			autoMax += c.mx
			nAuto++
		}
	}
	left -= fixedSum
	switch {
	case left <= autoMin:
		// Not even the auto columns' minimum: shrink fixed and percentage
		// columns toward their minimum.
		for i := range g.ncols {
			c := g.col(e, i)
			if c.pct == 0 && c.fixed == 0 {
				c.w = c.mn
			}
		}
		e.scaleTo(g, target, func(c *column) bool { return c.pct > 0 || c.fixed > 0 })
	case left <= autoMax:
		e.shareAuto(g, left-autoMin, autoMax-autoMin, nAuto, func(c *column) (float32, float32) { return c.mn, c.mx - c.mn })
	default:
		e.shareAuto(g, left-autoMax, autoMax, nAuto, func(c *column) (float32, float32) { return c.mx, c.mx })
		if nAuto == 0 {
			e.scaleTo(g, target, func(*column) bool { return true })
		}
	}
}

// shareAuto sizes the n auto columns of g as Blink does, in 64ths of a
// pixel: each the base of from, and of room the part its weight is of
// total, cut down, or without weights an even share; the last takes the
// 64ths those leave too.
func (e *engine) shareAuto(g *grid, room, total float32, n int, from func(*column) (base, weight float32)) {
	units := func(v float32) int64 { return int64(math.Floor(float64(v) * 64)) }
	r, t := units(room), units(total)
	left, last := r, -1
	for i := range g.ncols {
		c := g.col(e, i)
		if c.pct > 0 || c.fixed > 0 {
			continue
		}
		base, weight := from(c)
		d := r / int64(n)
		if t > 0 {
			d = r * units(weight) / t
		}
		c.w = base + float32(d)/64
		left -= d
		last = i
	}
	if last >= 0 {
		g.col(e, last).w += float32(left) / 64
	}
}

// scaleTo resizes the columns sel picks so all columns sum to target,
// keeping each at its minimum.
func (e *engine) scaleTo(g *grid, target float32, sel func(*column) bool) {
	var sum, selSum, selMin float32
	for i := range g.ncols {
		c := g.col(e, i)
		sum += c.w
		if sel(c) {
			selSum += c.w
			selMin += c.mn
		}
	}
	want := target - (sum - selSum)
	if selSum <= 0 {
		return
	}
	want = max(want, selMin)
	for i := range g.ncols {
		c := g.col(e, i)
		if sel(c) {
			c.w = c.w * want / selSum
			c.w = max(c.w, c.mn)
		}
	}
}

// tablePlace lays out the captions and rows of a sized grid with the
// table's border box at (x, y) under its top captions. It returns the
// height including the captions and the first row's baseline.
func (e *engine) tablePlace(g *grid, x, y float32) (h, base float32) {
	s := g.s
	top := y
	y = e.captions(g, x, y, 0)
	bg := e.background(g.n, s)
	clipAt := -1
	if s.Overflow != 0 {
		clipAt = e.list.openClip(uint32(e.xformRec))
	}
	tableTop := y
	cx := x + s.Border[style.Left] + s.Pad[style.Left] + g.spacing
	// Lay every cell out with its top at 0; rows find their heights.
	// Rows and row groups that are positioned paint in groups of their
	// own and contain the absolute boxes in them.
	var gs, rs boxState
	gOpen, i, g0 := false, 0, 0
	for ri := range g.nrs {
		r := *g.row(e, ri)
		pr := g.row(e, ri)
		pr.stick, pr.gstick, pr.gsk, pr.cd0, pr.cd1 = stickyPart{sk: -1, mark: noMark}, stickyPart{sk: -1, mark: noMark}, -1, 0, 0
		if r.gstart {
			g0 = ri
			if gst := e.styleOf(r.group); gst.Position != style.PosStatic {
				gs, gOpen = e.enter(r.group, gst, kindFlow, g.w), true
				if gst.Position == style.PosSticky {
					pr.gstick = e.openSticky(&gs)
				}
			}
			if g.cellBg(e, e.styleOf(r.group)) {
				g.row(e, ri).gbg = int32(e.boxOnly(r.group, e.styleOf(r.group)))
			} else {
				g.row(e, ri).gbg = int32(e.background(r.group, e.styleOf(r.group)))
			}
		}
		g.row(e, ri).gCellBg = r.group != 0 && g.cellBg(e, e.styleOf(r.group))
		rst := e.styleOf(r.node)
		rOpen := rst.Position != style.PosStatic
		if rOpen {
			rs = e.enter(r.node, rst, kindFlow, g.w)
			if rst.Position == style.PosSticky {
				g.row(e, ri).stick = e.openSticky(&rs)
			}
		}
		if g.cellBg(e, rst) {
			g.row(e, ri).bg, g.row(e, ri).cellBg = int32(e.boxOnly(r.node, rst)), true
		} else {
			g.row(e, ri).bg = int32(e.background(r.node, rst))
		}
		for ; i < g.ncells && int(g.cell(e, i).row) <= ri; i++ {
			e.layoutCell(g, i, cx)
		}
		if rOpen {
			e.closePart(&rs)
			g.row(e, ri).p0, g.row(e, ri).p1 = rs.pend, int32(e.pend.Len())
			g.row(e, ri).stick.c1 = uint32(e.list.Cmds.Len())
		}
		if gOpen && r.gend {
			e.closePart(&gs)
			g.row(e, g0).gstick.c1 = uint32(e.list.Cmds.Len())
			g.row(e, ri).gp0, g.row(e, ri).gp1 = gs.pend, int32(e.pend.Len())
			gOpen = false
		}
	}
	for ; i < g.ncells; i++ {
		e.layoutCell(g, i, cx)
	}
	for ri := range g.nrs {
		rs := e.styleOf(g.row(e, ri).node)
		var rowH, above, below float32
		inset := float32(negInf)
		if rs.Height != style.Auto && rs.Flags&style.PctHeight == 0 {
			rowH = rs.Height
		}
		for i := range g.ncells {
			c := g.cell(e, i)
			if int(c.row) != ri {
				continue
			}
			cs := e.styleOf(c.node)
			if c.rows == 1 {
				in := cs.Border[style.Bottom] + cs.Pad[style.Bottom]
				if inset == negInf || in < inset {
					inset = in
				}
			}
			if cs.VAlign == style.VBaseline {
				above = max(above, c.base)
				if c.rows == 1 {
					below = max(below, c.h-c.base)
				}
			} else if c.rows == 1 {
				rowH = max(rowH, c.h)
			}
		}
		r := g.row(e, ri)
		r.base = above
		r.inset = max(inset, 0)
		r.h = max(rowH, above+below)
	}
	for i := range g.ncells {
		c := *g.cell(e, i)
		if c.rows < 2 {
			continue
		}
		total := g.vspacing * float32(c.rows-1)
		for k := c.row; k < c.row+c.rows; k++ {
			total += g.row(e, int(k)).h
		}
		if c.h > total {
			g.row(e, int(c.row+c.rows-1)).h += c.h - total
		}
	}
	rowsH := float32(0)
	if g.nrs > 0 {
		rowsH = g.vspacing * float32(g.nrs+1)
	}
	for ri := range g.nrs {
		rowsH += g.row(e, ri).h
	}
	inner := float32(style.Auto)
	if h := e.heightOf(s); h != style.Auto {
		inner = h
	} else if r, border := e.ratio(s); r > 0 {
		inner = ratioHeight(s, r, border, max(g.w-hExtra(s), 0))
	}
	if extra := inner - rowsH; inner != style.Auto && extra > 0 {
		for ri := range g.nrs {
			r := g.row(e, ri)
			if rowsH > 0 {
				r.h += extra * r.h / max(rowsH-mul(g.vspacing, float32(g.nrs+1)), 1e-6)
			}
		}
		rowsH = inner
	}
	ry := tableTop + s.Border[style.Top] + s.Pad[style.Top] + g.vspacing
	for ri := range g.nrs {
		r := g.row(e, ri)
		r.y = ry
		ry += r.h + g.vspacing
		gx, gy := e.partOffset(r.group, g.w, fixedHeight(s))
		r.dx, r.dy = e.partOffset(r.node, g.w, e.partHeight(r.group))
		r.dx, r.dy = r.dx+gx, r.dy+gy
	}
	e.placeCells(g)
	if g.collapse {
		e.drawEdges(g, cx)
	}
	right := cx
	if g.ncols > 0 {
		last := g.col(e, g.ncols-1)
		right = cx + last.x + last.w
	}
	// Collapsed, rows and groups draw their borders in the table's edges.
	part := func(n dom.Ref) *style.Style {
		ps := e.styleOf(n)
		if !g.collapse {
			return ps
		}
		c := *ps
		noBorders(&c)
		return &c
	}
	var groupTop float32
	gbg := int32(-1)
	gst := stickyPart{sk: -1, mark: noMark}
	var gd0, gcd0, gcd1 uint32
	own := e.own
	for ri := range g.nrs {
		r := *g.row(e, ri)
		if r.gstart {
			groupTop, gbg, gst, g0 = r.y, r.gbg, r.gstick, ri
			gd0, gcd0, gcd1 = uint32(e.list.Cmds.Len()), 0, 0
		}
		if r.cd1 > r.cd0 {
			if gcd1 == 0 {
				gcd0 = r.cd0
			}
			gcd1 = r.cd1
		}
		rd0 := uint32(e.list.Cmds.Len())
		if r.stick.mark != noMark {
			e.own = r.stick.own
		}
		if r.bg != -1 {
			e.decorate(part(r.node), int(r.bg), cx+r.dx, r.y+r.dy, right-cx, r.h)
		} else if r.bg < -1 {
			e.fillBox(int(r.bg), cx+r.dx, r.y+r.dy, right-cx, r.h)
		}
		if r.p1 > r.p0 {
			e.placeRange(int(r.p0), int(r.p1), cx+r.dx, r.y+r.dy, right-cx, r.h)
		}
		e.own = own
		if k := r.stick; k.mark != noMark {
			g.row(e, ri).stick.sk = e.placedSticky(r.node, k, r.bg, cx+r.dx, r.y+r.dy, right-cx, r.h,
				[2][2]uint32{{r.cd0, r.cd1}, {rd0, uint32(e.list.Cmds.Len())}})
		}
		if r.gend && r.group != 0 {
			gx, gy := e.partOffset(r.group, g.w, fixedHeight(s))
			if gst.mark != noMark {
				e.own = gst.own
			}
			if gbg != -1 {
				e.decorate(part(r.group), int(gbg), cx+gx, groupTop+gy, right-cx, r.y+r.h-groupTop)
			} else if gbg < -1 {
				e.fillBox(int(gbg), cx+gx, groupTop+gy, right-cx, r.y+r.h-groupTop)
			}
			if r.gp1 > r.gp0 {
				e.placeRange(int(r.gp0), int(r.gp1), cx+gx, groupTop+gy, right-cx, r.y+r.h-groupTop)
			}
			e.own = own
			if gst.mark != noMark {
				sk := e.placedSticky(r.group, gst, gbg, cx+gx, groupTop+gy, right-cx, r.y+r.h-groupTop,
					[2][2]uint32{{gcd0, gcd1}, {gd0, uint32(e.list.Cmds.Len())}})
				for k := g0; k <= ri; k++ {
					g.row(e, k).gsk = sk
				}
			}
		}
	}
	// What moves a sticky cell or row in its table, which it sticks in.
	for i := range g.ncells {
		if c := g.cell(e, i); c.sk >= 0 {
			r := g.row(e, int(c.row))
			e.stickies.At(int(c.sk)).shift = r.stick.sk
			if r.stick.sk < 0 {
				e.stickies.At(int(c.sk)).shift = r.gsk
			}
		}
	}
	for ri := range g.nrs {
		if r := g.row(e, ri); r.stick.sk >= 0 {
			e.stickies.At(int(r.stick.sk)).shift = r.gsk
		}
	}
	bh := rowsH + vExtra(s)
	if clipAt >= 0 {
		bw := borderWidths(s)
		c := e.list.Cmds.At(clipAt)
		c.X, c.Y = snap(x)+bw[3], snap(tableTop)+bw[0]
		c.W, c.H = max(snap(x+g.w)-bw[1]-c.X, 0), max(snap(tableTop+bh)-bw[2]-c.Y, 0)
		e.list.clip = c.Color
	}
	e.decorate(s, bg, x, tableTop, g.w, bh)
	base = tableTop + bh - top
	if g.nrs > 0 {
		r := g.row(e, 0)
		base = r.y + r.base - top
		if r.base == 0 {
			// Without baseline-aligned cells, the row's baseline is the
			// bottom of its lowest cell's content box.
			base = r.y + r.h - r.inset - top
		}
	}
	end := e.captions(g, x, tableTop+bh, style.CaptionBottom)
	// The table's box holds its captions, as Chrome's does.
	if b := e.reservedBox(bg); b >= 0 && (tableTop > top || end > tableTop+bh) {
		e.setBox(b, x, top, g.w, end-top)
	}
	return end - top, base
}

// captionMin is the widest min-content contribution of table n's
// captions, which the table is at least as wide as (CSS Tables 3).
func (e *engine) captionMin(n dom.Ref) float32 {
	d := e.doc
	w := float32(0)
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if e.isElement(c) && e.styleOf(c).Display == style.DisplayCaption {
			mn, _ := e.boxSizes(c)
			w = max(w, mn)
		}
	}
	return w
}

// captions lays out from y, in order, the table's captions whose
// caption-side is side (0 for top, style.CaptionBottom), and returns the
// bottom of the last one.
func (e *engine) captions(g *grid, x, y float32, side uint32) float32 {
	d := e.doc
	for c := d.FirstChild(g.n); c != 0; c = d.Next(c) {
		if !e.isElement(c) {
			continue
		}
		if cs := e.styleOf(c); cs.Display == style.DisplayCaption && cs.Flags&style.CaptionBottom == side {
			var st strut
			y = e.flowBox(c, x, g.w, y, &st, negInf, false)
			y += max(st.sum(), 0)
		}
	}
	return y
}

// layoutCell lays out cell i's content at its column position with its top
// at 0, recording its height and first baseline.
func (e *engine) layoutCell(g *grid, i int, cx float32) {
	c := *g.cell(e, i)
	cs := e.styleOf(c.node)
	first := g.col(e, int(c.col))
	last := g.col(e, int(c.col+c.cols-1))
	c.x, c.w = cx+first.x, last.x+last.w-first.x
	c.rowBg, c.groupBg = -1, -1
	r := g.row(e, int(c.row))
	if r.gCellBg {
		c.groupBg = e.colorUnder(e.styleOf(r.group))
	}
	if r.cellBg {
		c.rowBg = e.colorUnder(e.styleOf(r.node))
	}
	c.c0 = uint32(e.list.Cmds.Len())
	out := e.asideEdges()
	cbh := e.cbh
	e.cbh = e.partHeight(g.row(e, int(c.row)).node) // for the cell's relative offset
	bs := e.enter(c.node, cs, kindFlow, c.w)
	c.mark, c.sk = noMark, -1
	if cs.Position == style.PosSticky && !e.dry {
		c.mark = e.mark(0, 0)
	}
	c.bg = int32(e.background(c.node, cs))
	c.own = e.own
	e.clipStart(&bs, c.node, cs)
	// The absolute boxes a positioned cell contains wait for its row's
	// height and its content's alignment, which moves only their static
	// positions; those clipped or transformed with it are laid out in it.
	c.p0 = -1
	if bs.pend >= 0 && !bs.fixedCB && bs.clipAt < 0 {
		c.p0, bs.pend = bs.pend, -1
	}
	m := e.marker
	e.marker.active = false
	base, hasBase, firstBase, hasFirst := e.base, e.hasBase, e.firstBase, e.hasFirst
	e.hasFirst = false
	top := cs.Border[style.Top] + cs.Pad[style.Top]
	var st strut
	e.cbh = style.Auto
	end := e.resolve(&st, e.flow(c.node, c.x+cs.Border[style.Left]+cs.Pad[style.Left], max(c.w-hExtra(cs), 0), top, &st))
	e.cbh = cbh
	end = max(end, e.floatBottom())
	ch := max(end-top, 0)
	if v, ok := e.containedSize(c.node, 1); ok {
		ch = v
	}
	c.inner = ch + vExtra(cs)
	if cs.Height != style.Auto && cs.Flags&style.PctHeight == 0 {
		h := cs.Height
		if cs.Flags&style.BorderBox != 0 {
			h -= vExtra(cs)
		}
		ch = max(ch, h)
	}
	c.h = ch + vExtra(cs)
	e.contentEnd(&bs, cs, c.x+cs.Border[style.Left], cs.Border[style.Top], max(c.w-cs.Border[style.Left]-cs.Border[style.Right], 0),
		ch+cs.Pad[style.Top]+cs.Pad[style.Bottom])
	e.leave(&bs, cs)
	c.p1 = int32(e.pend.Len())
	c.base = top + ch
	if e.hasFirst {
		c.base = e.firstBase
	}
	c.c1 = uint32(e.list.Cmds.Len())
	c.in = e.takeEdges(out)
	e.marker = m
	e.base, e.hasBase, e.firstBase, e.hasFirst = base, hasBase, firstBase, hasFirst
	*g.cell(e, i) = c
}

// placeCells moves each cell's content to its row and vertical alignment,
// and draws its background and borders.
func (e *engine) placeCells(g *grid) {
	for i := range g.ncells {
		c := *g.cell(e, i)
		cs := e.styleOf(c.node)
		r := g.row(e, int(c.row))
		y := r.y
		end := g.row(e, int(c.row+c.rows-1))
		h := end.y + end.h - y
		var off float32
		switch cs.VAlign {
		case style.VMiddle:
			off = (h - c.inner) / 2
		case style.VBottom:
			off = h - c.inner
		case style.VBaseline:
			off = r.base - c.base
		}
		e.moveBy(int(c.c0), int(c.c1), r.dx, y+off+r.dy)
		e.addEdges(c.in, r.dx, y+off+r.dy)
		var dx, dy float32
		if cs.Position == style.PosRelative {
			dx, dy = RelOffset(cs, cs.RTL(), c.w, e.partHeight(r.node))
		}
		for _, bg := range [2]int32{c.groupBg, c.rowBg} {
			if bg >= 0 {
				k := e.list.Cmds.At(int(bg))
				x0, y0 := snap(c.x+r.dx), snap(y+r.dy)
				k.X, k.Y, k.W, k.H = x0, y0, max(snap(c.x+r.dx+c.w)-x0, 0), max(snap(y+r.dy+h)-y0, 0)
			}
		}
		own := e.own
		e.own = c.own
		d0 := uint32(e.list.Cmds.Len())
		e.decorate(cs, int(c.bg), c.x+r.dx+dx, y+r.dy+dy, c.w, h)
		e.own = own
		if g.collapse && cs.Position != style.PosStatic && c.bg >= 0 {
			// A positioned cell paints over the collapsed borders the
			// table paints, its background within its share of them, as
			// Chrome 143 leaves them showing.
			bw := borderWidths(cs)
			k := e.list.Cmds.At(int(c.bg))
			k.X, k.Y, k.W, k.H = k.X+bw[3], k.Y+bw[0], max(k.W-bw[1]-bw[3], 0), max(k.H-bw[0]-bw[2], 0)
		}
		if c.p0 >= 0 && c.p1 > c.p0 {
			bl, bt := cs.Border[style.Left], cs.Border[style.Top]
			e.placeRange(int(c.p0), int(c.p1), c.x+r.dx+dx+bl, y+r.dy+dy+bt,
				max(c.w-bl-cs.Border[style.Right], 0), max(h-bt-cs.Border[style.Bottom], 0))
		}
		d1 := uint32(e.list.Cmds.Len())
		if r.cd1 == 0 {
			r.cd0 = d0
		}
		r.cd1 = d1
		if c.mark != noMark {
			g.cell(e, i).sk = e.placedSticky(c.node, stickyPart{mark: c.mark, c0: c.c0, c1: c.c1}, c.bg, c.x+r.dx, y+r.dy, c.w, h,
				[2][2]uint32{{d0, d1}})
		}
	}
}

// openSticky starts sticky row or row group bs, reserving the mark of
// its top left.
func (e *engine) openSticky(bs *boxState) stickyPart {
	if e.dry {
		return stickyPart{sk: -1, mark: noMark}
	}
	return stickyPart{sk: -1, mark: e.mark(0, 0), c0: uint32(bs.c0), own: e.own}
}

// placedSticky lists in stickies table part n, sticky, with background bg,
// its border box at (x, y), w×h, and more the commands drawn for it after
// its rows, to stick in its table once that ends; it returns its index
// there.
func (e *engine) placedSticky(n dom.Ref, k stickyPart, bg int32, x, y, w, h float32, more [2][2]uint32) int32 {
	m := e.list.Cmds.At(int(k.mark))
	m.X, m.Y, m.Color, m.Mask = 0, 0, math.Float32bits(x), pagemem.Ref(math.Float32bits(y))
	e.stickies.Push(sticky{n: n, c0: k.c0, c1: k.c1, mark: k.mark, w: w, h: h, port: e.port, more: more, shift: -1, box: int32(e.reservedBox(int(bg)))})
	i := int32(e.stickies.Len() - 1)
	e.unplaced.Push(i)
	return i
}

// colorUnder reserves the background color of a row or group styled s
// under one of its cells, which has its own box.
func (e *engine) colorUnder(s *style.Style) int32 {
	key := e.list.key
	e.list.setKey(e.own)
	i := e.list.background(s.Background)
	e.list.setKey(key)
	return int32(i)
}

// cellBg reports whether a row styled s paints only its background
// color, which Chrome paints behind each of the row's cells, clipped to
// it, leaving the spacing between them and any place without a cell.
func (g *grid) cellBg(e *engine, s *style.Style) bool {
	if s.Background>>24 == 0 || s.BgImage != 0 || s.Flags&style.Hidden != 0 || !g.collapse && s.BorderStyle != style.BorderNone {
		return false
	}
	if s.Ext != 0 {
		ex := s.X(e.mem)
		if ex.Shadow != 0 || ex.OutlineStyle != style.BorderNone {
			return false
		}
	}
	return true
}

// partOffset is the relative offset of table part n (0: none), its
// percentages of a containing part w wide and h high (style.Auto if
// indefinite).
func (e *engine) partOffset(n dom.Ref, w, h float32) (dx, dy float32) {
	if n == 0 {
		return 0, 0
	}
	s := e.styleOf(n)
	if s.Position != style.PosRelative {
		return 0, 0
	}
	return RelOffset(s, s.RTL(), w, h)
}

// partHeight is the height table part n specifies, for the percentages
// of the parts in it, or style.Auto.
func (e *engine) partHeight(n dom.Ref) float32 {
	if n == 0 {
		return style.Auto
	}
	return fixedHeight(e.styleOf(n))
}

func fixedHeight(s *style.Style) float32 {
	if s.Height == style.Auto || s.Flags&style.PctHeight != 0 {
		return style.Auto
	}
	return s.Height
}
