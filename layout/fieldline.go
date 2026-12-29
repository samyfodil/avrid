package layout

import (
	"math"
	"slices"
	"unicode/utf8"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// fieldCaret is the run of runs sp, as fieldSpans gives them in a field
// of direction rtl, and the byte offset at one of its edges or in it, that
// the caret before byte off of the value is drawn at, -1 if there are no
// runs. The caret is in the run of the character after it, or at the end
// in the last; at a run's edge it moves as Blink's
// AdjustInlineCaretPositionForBidiText moves it: past a run of a higher
// level beside it to that run's far edge, so that at the line's ends and
// between runs it is where text of the lower level continues.
func fieldCaret(sp []fieldSpan, off uint32, rtl bool) (int, uint32) {
	i := -1
	for k, s := range sp {
		if s.lo <= off && off < s.hi {
			i = k
			break
		}
	}
	if i < 0 {
		for k, s := range sp {
			if s.hi == off {
				i = k
			}
		}
	}
	if i < 0 {
		return -1, off
	}
	odd := func(k int) bool { return sp[k].level&1 != 0 }
	left := func(k int) uint32 {
		if odd(k) {
			return sp[k].hi
		}
		return sp[k].lo
	}
	right := func(k int) uint32 {
		if odd(k) {
			return sp[k].lo
		}
		return sp[k].hi
	}
	// lv is run k's level, -1 past the line's ends.
	lv := func(k int) int {
		if k < 0 || k >= len(sp) {
			return -1
		}
		return int(sp[k].level)
	}
	level := lv(i)
	if odd(i) == rtl {
		// A run of the field's direction: the caret at its edge beside
		// a run of a lower level moves past runs of that level's
		// higher ones that do not lead back to it.
		switch off {
		case right(i):
			next := lv(i + 1)
			if next < 0 || next >= level {
				return i, off
			}
			p := i - 1
			for p >= 0 && lv(p) > next {
				p--
			}
			if p >= 0 && lv(p) == next {
				return i, off
			}
			for lv(i+1) >= next {
				i++
			}
			return i, right(i)
		case left(i):
			prev := lv(i - 1)
			if prev < 0 || prev >= level {
				return i, off
			}
			n := i + 1
			for n < len(sp) && lv(n) > prev {
				n++
			}
			if n < len(sp) && lv(n) == prev {
				return i, off
			}
			for lv(i-1) >= prev {
				i--
			}
			return i, left(i)
		}
		return i, off
	}
	switch off {
	case left(i):
		switch prev := lv(i - 1); {
		case prev < level:
			for lv(i+1) >= level {
				i++
			}
			return i, right(i)
		case prev > level:
			for lv(i-1) > level {
				i--
			}
			return i, left(i)
		}
	case right(i):
		switch next := lv(i + 1); {
		case next < level:
			for lv(i-1) >= level {
				i--
			}
			return i, left(i)
		case next > level:
			for lv(i+1) > level {
				i++
			}
			return i, right(i)
		}
	}
	return i, off
}

// fieldSpan is a run of a text field's value the bidi algorithm makes:
// its bytes [lo, hi) at a level.
type fieldSpan struct {
	lo, hi uint32
	level  uint8
}

// fieldSpans is text field value t, in a field of direction rtl, split
// into the runs the bidi algorithm makes of it, in visual order (rules
// W1 to L2), or nil if it has explicit formatting characters.
func (e *engine) fieldSpans(t []byte, rtl bool) []fieldSpan {
	if len(t) >= 1<<16 {
		return nil
	}
	if e.funits.Cap() == 0 {
		e.funits = pagemem.NewVec[bidiUnit](e.scratch, 64)
		e.fspans = pagemem.NewVec[fieldSpan](e.scratch, 8)
	}
	if e.bidx.Cap() == 0 {
		e.bidx = pagemem.NewVec[int32](e.scratch, 64)
		e.bseq = pagemem.NewVec[bidiUnit](e.scratch, 64)
	}
	para := uint8(0)
	if rtl {
		para = 1
	}
	e.funits.Truncate(0)
	for off := 0; off < len(t); {
		r, n := utf8.DecodeRune(t[off:])
		if r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return nil
		}
		c := bidiClass(r)
		e.funits.Push(bidiUnit{off: uint16(off), n: uint16(n), typ: c, orig: c, level: para, x: para, br: bracket(r), pair: -1, match: -1})
		off += n
	}
	u := e.funits.Slice()
	e.resolvePara(u, para)
	lineLevels(u, para)
	e.fspans.Truncate(0)
	top, odd := uint8(0), uint8(0xff)
	for i := 0; i < len(u); {
		j := i + 1
		for j < len(u) && u[j].level == u[i].level {
			j++
		}
		hi := uint32(len(t))
		if j < len(u) {
			hi = uint32(u[j].off)
		}
		l := u[i].level
		e.fspans.Push(fieldSpan{uint32(u[i].off), hi, l})
		top = max(top, l)
		if l&1 != 0 {
			odd = min(odd, l)
		}
		i = j
	}
	sp := e.fspans.Slice()
	for l := top; l >= odd && l > 0; l-- {
		for i := 0; i < len(sp); {
			if sp[i].level < l {
				i++
				continue
			}
			j := i
			for j < len(sp) && sp[j].level >= l {
				j++
			}
			slices.Reverse(sp[i:j])
			i = j
		}
	}
	return sp
}

// fieldRuns draws text field value t, styled s, in runs sp, as
// fieldSpans gives them, from content box x, cw wide, on baseline b: each
// run as wide as its text in LayoutUnits rounded up, as Blink sizes its
// inline items.
func (e *engine) fieldRuns(t []byte, sp []fieldSpan, s *style.Style, x, cw, b float32) {
	var w float32
	for _, r := range sp {
		w += ceil64(e.measureDir(t[r.lo:r.hi], s, 0, r.level&1 != 0))
	}
	x += fieldAlign(s, cw, ceil64(w))
	for _, r := range sp {
		rtl := r.level&1 != 0
		e.textDir(t[r.lo:r.hi], s, x, b, rtl, 0)
		x += ceil64(e.measureDir(t[r.lo:r.hi], s, 0, rtl))
	}
}

// fieldBox is where a run of a text field's line is: its left edge from
// the line's start, and its caret pens, [p0, p1) of the engine's fpens,
// at offsets of the value; in a text area's line, the fragment i it is.
type fieldBox struct {
	x      float32
	p0, p1 int32
	i      int32
}

// fieldLine lays out text field value t in runs sp, as fieldSpans gives
// them, into the engine's fboxes and fpens, each run as wide as its text
// in LayoutUnits rounded up, as fieldRuns draws them, and returns the
// line's width.
func (e *engine) fieldLine(t []byte, sp []fieldSpan, s *style.Style) float32 {
	if e.fboxes.Cap() == 0 {
		e.fboxes = pagemem.NewVec[fieldBox](e.scratch, 8)
		e.fpens = pagemem.NewVec[selPen](e.scratch, 64)
	}
	e.fboxes.Truncate(0)
	e.fpens.Truncate(0)
	var x float32
	for _, r := range sp {
		rtl := r.level&1 != 0
		p0 := int32(e.fpens.Len())
		for _, p := range e.pensOf(t[r.lo:r.hi], s, x, rtl, 0) {
			e.fpens.Push(selPen{int32(r.lo) + p.off, p.x})
		}
		e.fboxes.Push(fieldBox{x, p0, int32(e.fpens.Len()), 0})
		x += ceil64(e.measureDir(t[r.lo:r.hi], s, 0, rtl))
	}
	return x
}

// runPens are the caret pens of run k of the line fieldLine laid out.
func (e *engine) runPens(k int) []selPen {
	b := e.fboxes.At(k)
	return e.fpens.Slice()[b.p0:b.p1]
}

// fieldCaretX is the caret's x before byte off of the line fieldLine
// laid out in runs sp, in a field of direction rtl, from its start.
func (e *engine) fieldCaretX(sp []fieldSpan, off int32, rtl bool) float32 {
	k, o := fieldCaret(sp, uint32(off), rtl)
	if k < 0 {
		return 0
	}
	return penAt(e.runPens(k), int32(o))
}

// fieldAlign is where a text field's line of text w wide, in
// LayoutUnits, starts in its content box, cw wide, as Blink aligns it: as
// a last line, as text-align-last says, else text-align, start-aligned if
// it overflows.
func fieldAlign(s *style.Style, cw, w float32) float32 {
	return alignOffset(alignOf(lastAlign(s), s), s.RTL(), cw-w)
}

// caretLeft is the left edge of the caret Blink draws at x in a text
// field's line, from its content box's left, cw wide, the line from o, w
// wide: its 1px centered on x, kept in the line and the box, or in the
// line and left of it for a line whose caret aligns right, and rounded to
// a pixel.
func caretLeft(s *style.Style, cw, o, w, x float32) float32 {
	lo, hi := o, max(cw, o+w)-1
	if a := alignOf(lastAlign(s), s); a == style.AlignRight || a == style.AlignJustify && s.RTL() {
		lo, hi = min(0, o), o+w-1
	}
	lc, hf := float32(math.Ceil(float64(lo))), float32(math.Floor(float64(hi)))
	if lc >= hf {
		return hf
	}
	return float32(math.Floor(float64(min(max(x-0.5, lc), hf)) + 0.5))
}
