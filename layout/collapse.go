package layout

import (
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// edge is one grid-line segment of a table's collapsed borders, the
// winner of CSS 2.1 section 17.6.2.1 among the borders that meet there.
type edge struct {
	w      float32
	color  uint32
	style  style.BorderStyle
	origin uint8 // table 1, row group 2, row 3, cell 4; 0: no border
	hidden bool
	_      uint8
	order  int32 // Blink's box order: cells, then rows, groups, the table
}

// beats reports whether border b wins over a.
func (a *edge) beats(b edge) bool {
	switch {
	case a.hidden:
		return false
	case b.hidden:
		return true
	case b.w == 0:
		return false
	case a.w == 0:
		return true
	case b.w != a.w:
		return b.w > a.w
	case styleRank[b.style] != styleRank[a.style]:
		return styleRank[b.style] > styleRank[a.style]
	}
	return b.origin > a.origin
}

// styleRank ranks inset as ridge and outset as groove, the styles they
// are drawn in when collapsed, as Chrome does.
var styleRank = [...]uint8{
	style.BorderGroove: 2, style.BorderOutset: 2, style.BorderRidge: 4, style.BorderInset: 4,
	style.BorderDotted: 5, style.BorderDashed: 6, style.BorderSolid: 7, style.BorderDouble: 8,
	style.BorderNone: 0, style.BorderHidden: 0,
}

// offer makes side i of s, a box of the given origin and box order, a
// candidate for e.
func (e *edge) offer(s *style.Style, i int, origin uint8, order int32) {
	var b edge
	switch s.SideStyle[i] {
	case style.BorderHidden:
		b.hidden = true
	case style.BorderNone:
		return
	default:
		b = edge{w: s.Border[i], color: s.BorderRGBA()[i], style: s.SideStyle[i], origin: origin, order: order}
	}
	if e.beats(b) {
		*e = b
	}
}

// Origins of collapsed borders, weakest first.
const (
	fromTable = iota + 1
	fromGroup
	fromRow
	fromCell
)

// hEdge is the edge on horizontal grid line i (0 is the table's top) over
// column c; vEdge the one on vertical line j over row r.
func (g *grid) hEdge(e *engine, i, c int) *edge {
	return e.edges.At(g.edge0 + i*g.ncols + c)
}

func (g *grid) vEdge(e *engine, r, j int) *edge {
	return e.edges.At(g.edge0 + (g.nrs+1)*g.ncols + r*(g.ncols+1) + j)
}

// collapse resolves the borders of a table in the collapsing border model
// and gives the table and each cell a style of their own for layout: the
// table's borders half its outer edges and its padding and spacing none,
// each cell's borders half the widest edge on each side. The edges are
// drawn by drawEdges.
func (e *engine) collapse(g *grid) {
	g.collapse = true
	g.spacing, g.vspacing = 0, 0
	if e.edges.Cap() == 0 {
		e.edges = pagemem.NewVec[edge](e.scratch, 64)
		e.slots = pagemem.NewVec[int32](e.scratch, 64)
	}
	nr, nc := g.nrs, g.ncols
	// The cell covering each slot of the grid, or -1.
	slots := e.slots.Len()
	for range nr * nc {
		e.slots.Push(-1)
	}
	at := func(r, c int) int32 { return *e.slots.At(slots + r*nc + c) }
	for i := range g.ncells {
		c := *g.cell(e, i)
		for r := c.row; r < c.row+c.rows && int(r) < nr; r++ {
			for k := c.col; k < c.col+c.cols && int(k) < nc; k++ {
				*e.slots.At(slots + int(r)*nc + int(k)) = int32(i)
			}
		}
	}
	g.edge0 = e.edges.Len()
	for range (nr+1)*nc + nr*(nc+1) {
		e.edges.Push(edge{})
	}
	ts := g.s
	// Blink visits the cells in order, then the rows, the row groups and
	// the table; a group's order is its first row's, which keeps groups
	// in order.
	rowOrder := func(r int) int32 { return int32(g.ncells + 1 + r) }
	groupOrder := func(r int) int32 {
		for r > 0 && !g.row(e, r).gstart {
			r--
		}
		return int32(g.ncells + nr + 1 + r)
	}
	tableOrder := int32(g.ncells + 2*nr + 1)
	for i := 0; i <= nr; i++ {
		for c := range nc {
			var ed edge
			above, below := int32(-1), int32(-1)
			if i > 0 {
				above = at(i-1, c)
			}
			if i < nr {
				below = at(i, c)
			}
			if above >= 0 && above == below {
				continue // inside a cell spanning rows
			}
			if above >= 0 {
				if cl := g.cell(e, int(above)); int(cl.row+cl.rows) == i {
					ed.offer(e.styleOf(cl.node), style.Bottom, fromCell, 1+above)
				}
			}
			if below >= 0 {
				if cl := g.cell(e, int(below)); int(cl.row) == i {
					ed.offer(e.styleOf(cl.node), style.Top, fromCell, 1+below)
				}
			}
			if i > 0 {
				r := g.row(e, i-1)
				ed.offer(e.styleOf(r.node), style.Bottom, fromRow, rowOrder(i-1))
				if r.group != 0 && (r.gend || i == nr) {
					ed.offer(e.styleOf(r.group), style.Bottom, fromGroup, groupOrder(i-1))
				}
			}
			if i < nr {
				r := g.row(e, i)
				ed.offer(e.styleOf(r.node), style.Top, fromRow, rowOrder(i))
				if r.group != 0 && r.gstart {
					ed.offer(e.styleOf(r.group), style.Top, fromGroup, groupOrder(i))
				}
			}
			if i == 0 {
				ed.offer(ts, style.Top, fromTable, tableOrder)
			}
			if i == nr {
				ed.offer(ts, style.Bottom, fromTable, tableOrder)
			}
			*g.hEdge(e, i, c) = ed
		}
	}
	for r := range nr {
		row := *g.row(e, r)
		for j := 0; j <= nc; j++ {
			var ed edge
			left, right := int32(-1), int32(-1)
			if j > 0 {
				left = at(r, j-1)
			}
			if j < nc {
				right = at(r, j)
			}
			if left >= 0 && left == right {
				continue
			}
			if left >= 0 {
				if cl := g.cell(e, int(left)); int(cl.col+cl.cols) == j {
					ed.offer(e.styleOf(cl.node), style.Right, fromCell, 1+left)
				}
			}
			if right >= 0 {
				if cl := g.cell(e, int(right)); int(cl.col) == j {
					ed.offer(e.styleOf(cl.node), style.Left, fromCell, 1+right)
				}
			}
			if j == 0 || j == nc {
				side := style.Left
				if j == nc {
					side = style.Right
				}
				ed.offer(e.styleOf(row.node), side, fromRow, rowOrder(r))
				if row.group != 0 {
					ed.offer(e.styleOf(row.group), side, fromGroup, groupOrder(r))
				}
				ed.offer(ts, side, fromTable, tableOrder)
			}
			*g.vEdge(e, r, j) = ed
		}
	}
	e.slots.Truncate(slots)

	// The table's style, then each cell's, bound until release.
	size := uint32(unsafe.Sizeof(style.Style{}))
	g.styles = e.scratch.Alloc(size*uint32(1+g.ncells), uint32(unsafe.Alignof(style.Style{})))
	g.bmark = e.binds.Len()
	t := e.style(g.styles)
	*t = *ts
	t.Pad, t.Spacing = [4]float32{}, [2]float32{}
	if nr > 0 && nc > 0 {
		t.Border = [4]float32{}
		for c := range nc {
			t.Border[style.Top] = max(t.Border[style.Top], g.hEdge(e, 0, c).w/2)
			t.Border[style.Bottom] = max(t.Border[style.Bottom], g.hEdge(e, nr, c).w/2)
		}
		for r := range nr {
			t.Border[style.Left] = max(t.Border[style.Left], g.vEdge(e, r, 0).w/2)
			t.Border[style.Right] = max(t.Border[style.Right], g.vEdge(e, r, nc).w/2)
		}
		noBorders(t)
	}
	if e.hits && !e.dry {
		e.list.Collapsed.Push(Collapsed{g.n, t.Border})
	}
	e.binds.Push(binding{n: g.n, ref: g.styles})
	for i := range g.ncells {
		c := *g.cell(e, i)
		ref := g.styles + pagemem.Ref(size)*pagemem.Ref(1+i)
		cs := e.style(ref)
		*cs = *e.styleOf(c.node)
		cs.Border = [4]float32{}
		for k := c.col; k < c.col+c.cols && int(k) < nc; k++ {
			if int(c.row) < nr {
				cs.Border[style.Top] = max(cs.Border[style.Top], g.hEdge(e, int(c.row), int(k)).w/2)
			}
			if end := min(int(c.row+c.rows), nr); end > 0 {
				cs.Border[style.Bottom] = max(cs.Border[style.Bottom], g.hEdge(e, end, int(k)).w/2)
			}
		}
		for r := c.row; r < c.row+c.rows && int(r) < nr; r++ {
			if int(c.col) < nc {
				cs.Border[style.Left] = max(cs.Border[style.Left], g.vEdge(e, int(r), int(c.col)).w/2)
			}
			if end := min(int(c.col+c.cols), nc); end > 0 {
				cs.Border[style.Right] = max(cs.Border[style.Right], g.vEdge(e, int(r), end).w/2)
			}
		}
		noBorders(cs)
		if e.hits && !e.dry {
			e.list.Collapsed.Push(Collapsed{c.node, cs.Border})
		}
		e.binds.Push(binding{n: c.node, ref: ref})
	}
	g.s = t
}

// noBorders keeps s's border widths for layout but draws none.
func noBorders(s *style.Style) {
	s.BorderStyle = style.BorderNone
	s.SideStyle = [4]style.BorderStyle{}
}

// paints reports whether e is an edge that draws.
func (e *edge) paints() bool {
	return e != nil && !e.hidden && e.origin != 0 && e.w > 0
}

// paintOrder matches Blink's TableCollapsedEdge::CompareForPaint of the edges
// meeting at a joint, nil where there is none: 1 if a paints the joint, -1
// if b does, 0 for a tie.
func paintOrder(a, b *edge) int {
	if a == b {
		return 0
	}
	ap, bp := a.paints(), b.paints()
	switch {
	case ap && bp:
		switch {
		case a.w > b.w:
			return 1
		case a.w < b.w:
			return -1
		case styleRank[a.style] == styleRank[b.style]:
			switch {
			case a.order < b.order:
				return 1
			case a.order > b.order:
				return -1
			}
			return 0
		case styleRank[a.style] > styleRank[b.style]:
			return 1
		}
		return -1
	case !ap && !bp:
		return 0
	case !ap:
		return -1
	}
	return 1
}

func (e *edge) width() float32 {
	if e == nil {
		return 0
	}
	return e.w
}

// joint matches Blink's ComputeEdgeJoints at one end of an edge: before and
// after are the edges along the row axis, over and under along the column
// axis. It returns the joint's size along the row axis and along the
// column axis, and whether the edge, a row-axis one if inline, wins it, at
// its start or end.
func joint(before, after, over, under *edge, inline, start bool) (iw, bw float32, wins bool) {
	ic := paintOrder(before, after)
	bc := paintOrder(over, under)
	bw, iw = after.width(), under.width()
	if ic == 1 {
		bw = before.width()
	}
	if bc == 1 {
		iw = over.width()
	}
	a, b := after, under
	if ic == 1 {
		a = before
	}
	if bc == 1 {
		b = over
	}
	ivb := paintOrder(a, b)
	switch {
	case inline && start:
		wins = ivb != -1 && ic != 1
	case inline:
		wins = ivb != -1 && ic != -1
	case start:
		wins = ivb != 1 && bc != 1
	default:
		wins = ivb != 1 && bc != -1
	}
	return iw, bw, wins
}

// drawEdges draws a collapsed table's borders as Blink's
// TablePainter::PaintCollapsedBorders does: each centered on its grid
// line, its ends reaching over a joint it wins or stopping short of one it
// loses, by half the joint.
func (e *engine) drawEdges(g *grid, cx float32) {
	nr, nc := g.nrs, g.ncols
	if nr == 0 || nc == 0 {
		return
	}
	lineY := func(i int) float32 {
		if i < nr {
			return g.row(e, i).y
		}
		r := g.row(e, nr-1)
		return r.y + r.h
	}
	lineX := func(j int) float32 {
		if j < nc {
			return cx + g.col(e, j).x
		}
		c := g.col(e, nc-1)
		return cx + c.x + c.w
	}
	h := func(i, c int) *edge {
		if i < 0 || i > nr || c < 0 || c >= nc {
			return nil
		}
		return g.hEdge(e, i, c)
	}
	v := func(r, j int) *edge {
		if r < 0 || r >= nr || j < 0 || j > nc {
			return nil
		}
		return g.vEdge(e, r, j)
	}
	key := e.list.key
	e.list.setKey(e.own)
	var square [4][2]float32
	draw := func(ed *edge, fx0, fy0, fx1, fy1 float32, side int) {
		x0, y0, x1, y1 := snap(fx0), snap(fy0), snap(fx1), snap(fy1)
		if !ed.paints() || x1 <= x0 || y1 <= y0 {
			return
		}
		defer e.boxPen(-1, e.list.Cmds.Len(), [4]float32{fx0, fy0, fx1, fy1}, [4]int32{x0, y0, x1, y1})
		var st [4]style.BorderStyle
		var col [4]uint32
		var bw [4]int32
		st[side], col[side] = ed.style, ed.color
		switch ed.style {
		case style.BorderInset:
			st[side] = style.BorderRidge
		case style.BorderOutset:
			st[side] = style.BorderGroove
		}
		if side == style.Top {
			bw[side] = y1 - y0
		} else {
			bw[side] = x1 - x0
		}
		e.borders(&st, col, x0, y0, x1, y1, bw, &square)
	}
	for i := 0; i <= nr; i++ {
		for c := 0; c <= nc; c++ {
			if ed := v(i, c); ed.paints() {
				y0, y1 := lineY(i), lineY(i+1)
				_, sb, sw := joint(h(i, c-1), h(i, c), v(i-1, c), ed, false, true)
				_, eb, ew := joint(h(i+1, c-1), h(i+1, c), ed, v(i+1, c), false, false)
				if sw {
					y0 -= sb / 2
				} else {
					y0 += sb / 2
				}
				if ew {
					y1 += eb / 2
				} else {
					y1 -= eb / 2
				}
				x := lineX(c) - ed.w/2
				draw(ed, x, y0, x+ed.w, y1, style.Left)
			}
			if ed := h(i, c); ed.paints() {
				x0, x1 := lineX(c), lineX(c+1)
				si, _, sw := joint(h(i, c-1), ed, v(i-1, c), v(i, c), true, true)
				ei, _, ew := joint(ed, h(i, c+1), v(i-1, c+1), v(i, c+1), true, false)
				if sw {
					x0 -= si / 2
				} else {
					x0 += si / 2
				}
				if ew {
					x1 += ei / 2
				} else {
					x1 -= ei / 2
				}
				y := lineY(i) - ed.w/2
				draw(ed, x0, y, x1, y+ed.w, style.Top)
			}
		}
	}
	e.list.setKey(key)
}
