package layout

import (
	"fmt"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// negInf is below every position: no floor.
const negInf = -1e30

// flt is a placed float's margin box. Floats are placed with
// nondecreasing tops; bot, left and rightBot are the largest bottoms of all
// floats up to this one, of the left ones and of the right ones, so queries
// skip the floats that end above them by binary search.
type flt struct {
	x0, x1, y0, y1      float32
	bot, left, rightBot float32
	pen                 [2]float32 // the glyphs' move under a pixel (see repen)
	right               bool
	_                   [3]uint8
}

// bfc is the block formatting context boxes are being laid out in; its
// floats are floats[base:].
type bfc struct {
	base int32
	wait int32   // its floats waiting for the margins above them to resolve are waiting[wait:]
	top  float32 // no float goes above an earlier float's top
}

// waitFloat is a float met while margins were still collapsing: it goes
// where the next content's margins resolve.
type waitFloat struct {
	fb     floatBox
	cx, cw float32
}

// resolve resolves the pending margins at y and places the floats that
// waited for them.
func (e *engine) resolve(st *strut, y float32) float32 {
	y = st.resolve(y)
	e.flushWaiting(y)
	return y
}

func (e *engine) flushWaiting(y float32) {
	if e.waiting.Len() == int(e.bfc.wait) {
		return
	}
	for i := int(e.bfc.wait); i < e.waiting.Len(); i++ {
		w := *e.waiting.At(i)
		e.placeFloat(w.fb, w.cx, w.cw, y)
	}
	e.waiting.Truncate(int(e.bfc.wait))
}

// floatBox is a float laid out at the origin, waiting to be placed.
type floatBox struct {
	n      dom.Ref
	c0, c1 uint32 // its commands
	w, h   float32
	in     overflow // laid out at the origin
	at     float32  // inside an unbreakable chunk, how much of it comes first
}

func (e *engine) bfcFloats() []flt { return e.floats.Slice()[e.bfc.base:] }

// near is the floats that may overlap [y, bot): those after the last one
// whose prefix bottom is at most y, up to the first that starts at bot.
func (e *engine) near(y, bot float32) []flt {
	fs := e.bfcFloats()
	lo, hi := 0, len(fs)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if fs[m].bot <= y {
			lo = m + 1
		} else {
			hi = m
		}
	}
	end := len(fs)
	for a, b := lo, len(fs); a < b; {
		m := int(uint(a+b) >> 1)
		if fs[m].y0 < bot {
			a = m + 1
		} else {
			b = m
		}
		end = a
	}
	return fs[lo:end]
}

func (e *engine) hasFloats() bool { return e.floats.Len() > int(e.bfc.base) }

// space is the part of [x0, x1) that floats overlapping [y, y+h) leave
// free; narrowed reports whether any float overlaps. A float with no width
// overlaps nothing.
func (e *engine) space(y, h, x0, x1 float32) (lo, hi float32, narrowed bool) {
	return e.spaceOf(y, h, x0, x1, false)
}

// fcSpace is the space floats leave a formatting context root at y over
// height h. Floats with no width bound it only beside a float that
// narrows it.
func (e *engine) fcSpace(y, h float32) (lo, hi float32, narrowed bool) {
	lo, hi, narrowed = e.space(y, h, negInf, posInf)
	if narrowed {
		lo, hi, _ = e.spaceOf(y, h, negInf, posInf, true)
	}
	return lo, hi, narrowed
}

func (e *engine) spaceOf(y, h, x0, x1 float32, zero bool) (lo, hi float32, narrowed bool) {
	lo, hi = x0, x1
	bot := y + max(h, 0.01)
	for _, f := range e.near(y, bot) {
		if f.y1 <= y || f.y0 >= bot || f.x1 <= f.x0 && !zero {
			continue
		}
		narrowed = true
		if f.right {
			hi = min(hi, f.x0)
		} else {
			lo = max(lo, f.x1)
		}
	}
	return lo, hi, narrowed
}

// floatFit is where float fb goes at y in the containing block [x0, x1),
// against the floats beside it there, and whether it fits (CSS 2.1 9.5.1):
// it may not overlap the floats on the other side (rule 3), and only when
// a float on its own side is beside it must it stay inside the containing
// block (rule 7).
func (e *engine) floatFit(y float32, fb floatBox, right bool, x0, x1 float32) (x float32, fits bool) {
	lo, hi := x0, x1
	limLo, limHi := float32(negInf), float32(posInf)
	bot := y + max(fb.h, 0.01)
	for _, f := range e.near(y, bot) {
		if f.y1 <= y || f.y0 >= bot {
			continue
		}
		if f.right {
			hi, limHi = min(hi, f.x0), min(limHi, f.x0)
			if right {
				limLo = max(limLo, x0)
			}
		} else {
			lo, limLo = max(lo, f.x1), max(limLo, f.x1)
			if !right {
				limHi = min(limHi, x1)
			}
		}
	}
	if right {
		x = hi - fb.w
		return x, x >= limLo-0.01
	}
	return lo, lo+fb.w <= limHi+0.01
}

// nextEdge is the first float bottom below y among the floats overlapping
// [y, y+h), or y if there is none.
func (e *engine) nextEdge(y, h float32) float32 {
	next := float32(1e30)
	bot := y + max(h, 0.01)
	for _, f := range e.near(y, bot) {
		if f.y1 > y && f.y0 < bot {
			next = min(next, f.y1)
		}
	}
	if next == 1e30 {
		return y
	}
	return next
}

// clearY is the bottom of the floats that clear c moves a box below.
func (e *engine) clearY(c style.Clear) float32 {
	fs := e.bfcFloats()
	if len(fs) == 0 {
		return negInf
	}
	f := &fs[len(fs)-1]
	switch c {
	case style.ClearLeft:
		return f.left
	case style.ClearRight:
		return f.rightBot
	}
	return f.bot
}

// floatBottom is the bottom of the lowest float, which a formatting context
// root's auto height includes.
func (e *engine) floatBottom() float32 {
	return e.clearY(style.ClearBoth)
}

// layoutFloat lays out float n at the origin, shrink-to-fit in a containing
// block of width cw.
func (e *engine) layoutFloat(n dom.Ref, cw float32) floatBox {
	c0 := e.list.Cmds.Len()
	w, h, _, in := e.atomic(n, cw, kindFloat)
	return floatBox{n: n, c0: uint32(c0), c1: uint32(e.list.Cmds.Len()), w: w, h: h, in: in}
}

// placeFloat places a float in the containing block [cx, cx+cw) no higher
// than y, following the rules of CSS 2.1 section 9.5.1.
func (e *engine) placeFloat(fb floatBox, cx, cw, y float32) {
	s := e.styleOf(fb.n)
	y = max(y, e.bfc.top)
	if s.Clear != style.ClearNone {
		y = max(y, e.clearY(s.Clear))
	}
	right := s.Float == style.FloatRight
	var x float32
	for {
		var fits bool
		x, fits = e.floatFit(y, fb, right, cx, cx+cw)
		if fits {
			break
		}
		ny := e.nextEdge(y, fb.h)
		if ny <= y {
			break
		}
		y = ny
	}
	ix, iy := snap(x), snap(y)
	e.moveBy(int(fb.c0), int(fb.c1), x, y)
	e.addEdges(fb.in, x, y)
	f := flt{x0: x, x1: x + fb.w, y0: y, y1: y + fb.h, pen: [2]float32{x - float32(ix), y - float32(iy)}, right: right, bot: negInf, left: negInf, rightBot: negInf}
	if fs := e.bfcFloats(); len(fs) > 0 {
		p := &fs[len(fs)-1]
		f.bot, f.left, f.rightBot = p.bot, p.left, p.rightBot
	}
	f.bot = max(f.bot, f.y1)
	if right {
		f.rightBot = max(f.rightBot, f.y1)
	} else {
		f.left = max(f.left, f.y1)
	}
	e.floats.Push(f)
	e.bfc.top = y
}

// avoidFloats finds where a box that must not overlap floats (a table, a
// replaced element or a formatting context root) goes, its border box no
// higher than y: the containing block narrowed to the space beside the
// floats there, and the floor its border box starts at.
//
// From each candidate top, the highest first, it tries the rectangles of
// free space that start there, the widest first, each running down until
// a float narrows it: the box goes in the first that holds it, laid out
// at that width, over its whole height. The candidate tops are y and the
// float bottoms below it.
func (e *engine) avoidFloats(n dom.Ref, s *style.Style, cx, cw, y float32) (ncx, ncw, floor float32) {
	ml, mr := s.Margin[style.Left], s.Margin[style.Right]
	// need is the border box's width in a containing block w wide where
	// that is known before the box is laid out: a block's auto width fills
	// it, borders and padding included, which Blink's BlockLayoutAlgorithm::
	// LayoutNewFormattingContext fits beside the floats too.
	fixed, fill := float32(-1), false
	if w := specWidth(s, cw); w != style.Auto {
		fixed = clampWidth(s, w, cw) + hExtra(s)
	} else if e.isReplaced(n) {
		w, _ := e.replacedSize(n, s, cw)
		fixed = w + hExtra(s)
	} else {
		fill = s.Display != style.DisplayTable && s.Flags&style.FitContent == 0 &&
			(s.Ext == 0 || e.ratioAutoWidth(n, s, e.specHeight(s)) == style.Auto)
	}
	need := func(w float32) float32 {
		switch {
		case fixed >= 0:
			return fixed
		case fill:
			return clampWidth(s, max(w-ml-mr-hExtra(s), 0), w) + hExtra(s)
		}
		return hExtra(s)
	}
	// For floats leaving [lo, hi) free, as Blink's BlockLayoutAlgorithm::
	// LayoutNewFormattingContext has it: the containing block that gives
	// the box its width and place, [l, r) the room its border box has, and
	// [x0, x1) the span it must fit in. Beside floats a margin may overlap
	// them, a negative one counting as 0; the box must not reach into a
	// float's side nor be wider than the space between them.
	rtl := e.parentRTL(n)
	narrow := func(lo, hi float32) (left, w, l, r, x0, x1 float32) {
		lo, hi = max(lo, cx), min(hi, cx+cw)
		fl, fr := lo > cx, hi < cx+cw
		l, r = cx+ml, cx+cw-mr
		x0, x1 = negInf, posInf
		if fl || fr {
			l, r = max(lo, cx+max(ml, 0)), min(hi, cx+cw-max(mr, 0))
			if rtl {
				x0, x1 = r-(hi-lo), r
				if fl {
					x0 = lo
				}
			} else {
				x0, x1 = l, l+(hi-lo)
				if fr {
					x1 = hi
				}
			}
		}
		w = max(max(r-l, 0)+ml+mr, 0)
		if rtl {
			return r + mr - w, w, l, r, x0, x1
		}
		return l - ml, w, l, r, x0, x1
	}
	floor = negInf
	for {
		lo, hi, narrowed := e.fcSpace(y, 0)
		for {
			left, w, l, r, x0, x1 := narrow(lo, hi)
			// A box measured dry is fitted at its top only, so measuring
			// boxes nested in it doesn't multiply.
			end := float32(posInf)
			if !e.dry {
				end = e.narrowsAt(y, l, r)
			}
			if !narrowed && end == posInf {
				return cx, cw, floor
			}
			if x0+need(w) > x1+0.01 {
				break
			}
			if end == posInf && s.Display != style.DisplayTable {
				return left, w, floor
			}
			bw, bh := e.fcExtent(n, s, w)
			if x0+bw > x1+0.01 {
				break
			}
			if y+bh <= end {
				return left, w, floor
			}
			nlo, nhi, _ := e.fcSpace(y, end-y+0.01)
			if nlo == lo && nhi == hi {
				// So far from 0 that the float at end is lost to rounding.
				break
			}
			lo, hi, narrowed = nlo, nhi, true
		}
		ny := e.nextBottom(y)
		if ny <= y {
			lo, hi, _ := e.fcSpace(y, 0)
			left, w, _, _, _, _ := narrow(lo, hi)
			return left, w, floor
		}
		y, floor = ny, ny
	}
}

// narrowsAt is the top of the first float that starts below y and
// intrudes on [lo, hi), or posInf.
func (e *engine) narrowsAt(y, lo, hi float32) float32 {
	at := float32(posInf)
	for _, f := range e.near(y, posInf) {
		if f.y0 > y && f.y0 < at && f.x1 > f.x0 && (f.right && f.x0 < hi || !f.right && f.x1 > lo) {
			at = f.y0
		}
	}
	return at
}

// nextBottom is the first float bottom below y, or y if there is none.
func (e *engine) nextBottom(y float32) float32 {
	next := float32(posInf)
	for _, f := range e.near(y, posInf) {
		if f.y1 > y {
			next = min(next, f.y1)
		}
	}
	if next == posInf {
		return y
	}
	return next
}

// fcExtent is the border-box size of n, a box that must not overlap
// floats, laid out dry in a containing block cw wide.
func (e *engine) fcExtent(n dom.Ref, s *style.Style, cw float32) (bw, bh float32) {
	c, hit := e.measuredAt(e.sizeKey(n), cw, -1, e.cbh)
	if hit && !(CheckSizes && e.sz != nil) {
		return c.content, c.bh
	}
	was, k := *c, c.k
	m := e.markStream()
	dry, mk := e.dry, e.marker
	base, hasBase, firstBase, hasFirst := e.base, e.hasBase, e.firstBase, e.hasFirst
	e.dry, e.marker.active = true, false
	switch {
	case e.isReplaced(n):
		w, h := e.replacedSize(n, s, cw)
		bw, bh = w+hExtra(s), h+vExtra(s)
	case s.Display == style.DisplayTable:
		w, h, _ := e.inlineTable(n, cw, kindAtomic)
		bw = w - s.Margin[style.Left] - s.Margin[style.Right]
		bh = h - s.Margin[style.Top] - s.Margin[style.Bottom]
	default:
		_, w := e.hsize(n, s, cw)
		bw = w
		bh, _, _ = e.blockAt(n, s, kindAtomic, 0, 0, w-hExtra(s), style.Auto)
	}
	e.dry, e.marker = dry, mk
	e.base, e.hasBase, e.firstBase, e.hasFirst = base, hasBase, firstBase, hasFirst
	e.rewind(m)
	if hit && (bw != was.content || bh != was.bh) {
		panic(fmt.Sprintf("layout: box %d at %v kept as %v×%v, measured %v×%v", n, cw, was.content, was.bh, bw, bh))
	}
	*c = measured{k: k, cw: cw, ch: -1, cbh: e.cbh, bh: bh, content: bw}
	return bw, bh
}
