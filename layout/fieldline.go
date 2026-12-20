package layout

import (
	"math"
	"slices"
	"unicode/utf8"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// fieldRun is how the bidi algorithm lays out a text field's value t in a
// field of direction rtl when it makes it a single run: right to left
// (rtlRun), or left to right in a right-to-left field, where the caret at
// its offsets 0 and len(t) is at the line's start and end (ends). ok is
// false for text it splits into runs, which is drawn left to right.
func fieldRun(t []byte, rtl bool) (rtlRun, ends, ok bool) {
	var hasL, hasR, hasEN, hasAN bool
	first, last := bON, bON
	for i := 0; i < len(t); {
		r, n := utf8.DecodeRune(t[i:])
		if r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return false, false, false
		}
		c := bidiClass(r)
		switch c {
		case bL:
			hasL = true
		case bR, bAL:
			hasR = true
		case bEN:
			hasEN = true
		case bAN:
			hasAN = true
		}
		if i == 0 {
			first = c
		}
		last = c
		i += n
	}
	switch {
	case !rtl:
		return false, false, !hasR && !hasAN
	case !hasL && !hasEN && !hasAN:
		return true, false, true
	case !hasR && !hasAN && (first == bL || first == bEN) && (last == bL || last == bEN):
		return false, true, true
	}
	return false, false, false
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
