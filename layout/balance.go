package layout

import (
	"math"

	"github.com/samyfodil/avrid/style"
)

// maxBalanced is the most lines Chrome balances: text that fills more
// wraps as it comes.
const maxBalanced = 6

// balance is, for a container of text-wrap: balance, the chunks of items
// [from, to) that start its lines, as Chrome breaks them: as many lines as
// filling them as they come in width w takes, each no wider, their room
// left over as even as can be, its squares summed least, the last line
// holding more than one chunk if it can. It is nil for
// text it does not balance: of other containers, beside floats, broken
// by a forced break, or on one line or more than maxBalanced. l is the
// liner that lays them out, which has laid out none yet.
func (l *liner) balance(from, to int, w float32) []int32 {
	e := l.e
	cs := e.styleOf(l.container)
	if cs.WrapStyle != style.WrapBalance || !cs.WhiteSpace.Wrap() || l.fl != 0 || e.hasFloats() || w <= 0 {
		return nil
	}
	for i := from; i < to; i++ {
		switch e.items.At(i).kind {
		case itemBreak, itemFloat:
			return nil
		}
	}
	var rooms []chunkRoom
	m := *l
	m.x, m.w, m.cx, m.cw = 0, posInf, 0, posInf
	m.measure = &rooms
	mark := e.markStream()
	dry, mk := e.dry, e.marker
	units, firsts, paras := e.punits.Len(), e.pfirst.Len(), e.ppara.Len()
	e.dry, e.marker.active = true, false
	m.fill(from, to, w)
	e.line.Truncate(l.start)
	e.spans.Truncate(l.spanBase)
	e.late.Truncate(l.lateBase)
	e.flMap.Truncate(l.flBase)
	e.punits.Truncate(units)
	e.pfirst.Truncate(firsts)
	e.ppara.Truncate(paras)
	e.dry, e.marker = dry, mk
	e.rewind(mark)
	return balanceBreaks(rooms, w)
}

// balanceBreaks is where lines of the chunks rooms take start, balanced
// in width w (see balance).
func balanceBreaks(rooms []chunkRoom, w float32) []int32 {
	k := len(rooms)
	if k < 2 {
		return nil
	}
	// width is how wide a line of chunks [a, b) is.
	width := func(a, b int) float32 {
		r := &rooms[b-1]
		end := r.at + r.sw + r.w + r.hyphen
		if a == 0 {
			return end
		}
		return end - rooms[a].at - rooms[a].sw
	}
	starts := func(b int) bool { return b == 0 || b == k || !rooms[b].keep }
	fits := func(a, b int) bool { return width(a, b) <= w+0.01 }
	// As many lines as filling them takes.
	n := 0
	for a := 0; a < k; n++ {
		next := -1
		for b := a + 1; b <= k; b++ {
			if !starts(b) {
				continue
			}
			if next >= 0 && !fits(a, b) {
				break
			}
			next = b
		}
		a = next
	}
	if n < 2 || n > maxBalanced {
		return nil
	}
	inf := math.Inf(1)
	// cost[j][b] is the least sum of squares of the room left on j lines
	// of chunks [0, b), from[j][b] where the last of them starts.
	cost := make([][]float64, n+1)
	from := make([][]int, n+1)
	for j := range cost {
		cost[j] = make([]float64, k+1)
		from[j] = make([]int, k+1)
		for b := range cost[j] {
			cost[j][b] = inf
		}
	}
	cost[0][0] = 0
	for j := 1; j <= n; j++ {
		for b := 1; b <= k; b++ {
			if !starts(b) || j == n && b < k {
				continue
			}
			// The last line holds more than one chunk if it can.
			a0 := b - 1
			if j == n {
				a0 = b - 2
			}
			for a := a0; a >= 0; a-- {
				if !starts(a) || cost[j-1][a] == inf {
					continue
				}
				if !fits(a, b) {
					break
				}
				left := float64(w - width(a, b))
				if c := cost[j-1][a] + float64(left*left); c < cost[j][b] {
					cost[j][b], from[j][b] = c, a
				}
			}
		}
	}
	if cost[n][k] == inf && starts(k-1) && cost[n-1][k-1] < inf && fits(k-1, k) {
		cost[n][k], from[n][k] = cost[n-1][k-1], k-1
	}
	if cost[n][k] == inf {
		return nil
	}
	breaks := make([]int32, n-1)
	for j, b := n, k; j > 1; j-- {
		b = from[j][b]
		breaks[j-2] = int32(b)
	}
	return breaks
}
