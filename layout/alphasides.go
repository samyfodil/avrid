package layout

import (
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// alphaSides is a square border of fewer than four sides, solid and of
// one translucent color, drawn as rectangle commands [lo, hi), the first
// like first. Blink fills its sides as one path, the rectangles r[:n]
// whole, top, right, bottom and left, where they were drawn.
type alphaSides struct {
	lo, hi uint32
	first  Cmd
	r      [4][4]int32
	n      int
}

// translucentSides reports whether Blink fills the sides of a square
// border of styles bs, colors color and widths bw as one path: solid,
// of one translucent color, with no side there but transparent. vis are
// the sides it fills.
func translucentSides(bs *[4]style.BorderStyle, color [4]uint32, bw [4]int32) (vis [4]bool, ok bool) {
	var st [4]style.BorderStyle
	first := -1
	for i := range 4 {
		bw[i] = max(bw[i], 0)
		st[i] = effStyle(bs[i], bw[i])
		vis[i] = bw[i] > 0 && st[i] != style.BorderNone && st[i] != style.BorderHidden && color[i]>>24 != 0
		if vis[i] && first < 0 {
			first = i
		}
	}
	if first < 0 {
		return vis, false
	}
	alpha := false
	for i := range 4 {
		if vis[i] {
			if st[i] != st[first] || color[i] != color[first] {
				return vis, false
			}
			alpha = alpha || color[i]>>24 != 255
		} else if bw[i] > 0 && st[i] != style.BorderNone && st[i] != style.BorderHidden {
			return vis, false
		}
	}
	return vis, alpha && st[first] == style.BorderSolid
}

// addAlphaSides keeps the commands drawn since lo as the sides vis of
// the border box [x0, x1)×[y0, y1) with widths bw, dropping those a
// layout measuring boxes drew and took back.
func (e *engine) addAlphaSides(lo int, vis [4]bool, x0, y0, x1, y1 int32, bw [4]int32) {
	hi := e.list.Cmds.Len()
	if e.dry || hi <= lo {
		return
	}
	if e.alphaSides.Cap() == 0 {
		e.alphaSides = pagemem.NewVec[alphaSides](e.frame, 8)
	}
	n := e.alphaSides.Len()
	for n > 0 && int(e.alphaSides.At(n-1).lo) >= lo {
		n--
	}
	e.alphaSides.Truncate(n)
	as := alphaSides{lo: uint32(lo), hi: uint32(hi), first: *e.list.Cmds.At(lo)}
	for _, i := range [4]int{style.Top, style.Right, style.Bottom, style.Left} {
		if !vis[i] {
			continue
		}
		r := [4]int32{x0, y0, x1, y1}
		switch i {
		case style.Top:
			r[3] = y0 + bw[i]
		case style.Right:
			r[0] = x1 - bw[i]
		case style.Bottom:
			r[1] = y1 - bw[i]
		default:
			r[2] = x0 + bw[i]
		}
		as.r[as.n] = r
		as.n++
	}
	e.alphaSides.Push(as)
}

// alphaSidesAt is the border whose sides start at command i of src, if
// they are all still rectangles of its color.
func (e *engine) alphaSidesAt(src []Cmd, i uint32) *alphaSides {
	as := e.alphaSides.Slice()
	lo, hi := 0, len(as)
	for lo < hi {
		k := (lo + hi) / 2
		if as[k].lo < i {
			lo = k + 1
		} else {
			hi = k
		}
	}
	if lo == len(as) || as[lo].lo != i || int(as[lo].hi) > len(src) {
		return nil
	}
	a := &as[lo]
	if c := &src[i]; c.Kind != CmdRect || c.Color != a.first.Color || c.W != a.first.W || c.H != a.first.H {
		return nil
	}
	for j := a.lo + 1; j < a.hi; j++ {
		if c := &src[j]; c.Kind != CmdRect || c.Color != a.first.Color {
			return nil
		}
	}
	return a
}

// lowerAlphaSides fills border as's sides under s's matrix as one path,
// nonzero, into its first command, emptying the others.
func (e *engine) lowerAlphaSides(src []Cmd, as *alphaSides, s *lowSides, frame *pagemem.Arena) {
	dx, dy := src[as.lo].X-as.first.X-s.at[0], src[as.lo].Y-as.first.Y-s.at[1]
	s.n = 0
	for k, r := range as.r[:as.n] {
		q := [4]int32{r[0] + dx, r[1] + dy, r[2] + dx, r[3] + dy}
		e.lowerQuad(&s.m, q[0], q[1], q[2], q[3], k == 0)
		s.r[k] = q
		s.n++
	}
	for j := as.lo + 1; j < as.hi; j++ {
		src[j].W, src[j].H = 0, 0
	}
	e.lowerRects(&src[as.lo], s, frame)
}
