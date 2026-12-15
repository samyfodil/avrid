package layout

import (
	"math"
	"unicode/utf8"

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
