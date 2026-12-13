package font

import (
	"unicode"
	"unicode/utf8"
)

// extend reports whether r continues the grapheme cluster before it
// (UAX #29's Extend and SpacingMark, ZWJ included).
func extend(r rune) bool {
	switch {
	case r < 0x300:
		return false
	case r == 0x200c, r == 0x200d, variationSelector(r), emojiModifier(r), r >= 0xe0020 && r <= 0xe007f:
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc)
}

// graphemeEnd is the end of the grapheme cluster at byte i of s: a
// character with the marks, joiners, selectors and skin tones after it,
// a pictograph joined by ZWJ continuing it, a flag's two regional
// indicators, or CR LF.
func graphemeEnd(s string, i int) int {
	r, n := utf8.DecodeRuneInString(s[i:])
	j := i + n
	if r == '\r' && j < len(s) && s[j] == '\n' {
		return j + 1
	}
	if r < ' ' {
		return j
	}
	if regionalIndicator(r) {
		if q, m := utf8.DecodeRuneInString(s[j:]); regionalIndicator(q) {
			j += m
		}
	}
	pict := ExtPict(r)
	for j < len(s) {
		q, m := utf8.DecodeRuneInString(s[j:])
		if !extend(q) {
			break
		}
		j += m
		if q == 0x200d && pict {
			if p, k := utf8.DecodeRuneInString(s[j:]); ExtPict(p) {
				j += k
			}
		}
	}
	return j
}

// GraphemeAfter is the end of the grapheme cluster at byte i of s, where
// the caret moves to from i, or len(s).
func GraphemeAfter(s string, i int) int {
	if i >= len(s) {
		return len(s)
	}
	return graphemeEnd(s, i)
}

// GraphemeBefore is the start of the grapheme cluster ending at byte i of
// s, where the caret moves to from i, or 0.
func GraphemeBefore(s string, i int) int {
	if i <= 0 {
		return 0
	}
	k := 0
	for j := i - 1; j > 0; j-- {
		if c := s[j-1]; c < 0x80 && c != '\r' {
			k = j - 1
			break
		}
	}
	for {
		e := graphemeEnd(s, k)
		if e >= i {
			return k
		}
		k = e
	}
}

// BackspaceBefore is where Backspace at byte i of s deletes back to, as
// Blink's backspace state machine finds it: the character before i only,
// unless it ends an emoji sequence, which goes whole: a character and its
// variation selector, a skin tone and its base, a keycap, a flag, a tag
// sequence and its base, and the emoji joined to them by ZWJ.
func BackspaceBefore(s string, i int) int {
	if i <= 0 {
		return 0
	}
	last := func(j int) (rune, int) { return utf8.DecodeLastRuneInString(s[:j]) }
	element := func(j int) int {
		r, n := last(j)
		j -= n
		switch {
		case j == 0:
		case r == 0x20e3:
			if q, m := last(j); q == 0xfe0f {
				j -= m
			}
			if q, m := last(j); keycapBase(q) {
				j -= m
			}
		case regionalIndicator(r):
			k := 0
			for p := j; p > 0; k++ {
				q, m := last(p)
				if !regionalIndicator(q) {
					break
				}
				p -= m
			}
			if k%2 == 1 {
				_, m := last(j)
				j -= m
			}
		case r == 0xe007f:
			for j > 0 {
				q, m := last(j)
				if q < 0xe0020 || q > 0xe007e {
					break
				}
				j -= m
			}
			if q, m := last(j); j > 0 && IsEmoji(q) {
				j -= m
			}
		case variationSelector(r):
			_, m := last(j)
			j -= m
		case emojiModifier(r):
			if q, m := last(j); inRanges(emojiModifierBaseRanges[:], q) {
				j -= m
			}
		}
		return j
	}
	r, _ := last(i)
	j := element(i)
	if r == 0x200d || !(ExtPict(r) || emojiModifier(r) || variationSelector(r) || r == 0xe007f || r == 0x20e3) {
		return j
	}
	for j > 0 {
		q, m := last(j)
		if q != 0x200d || j-m == 0 {
			break
		}
		if p, _ := last(j - m); !ExtPict(p) && !emojiModifier(p) && p != 0xfe0f && p != 0xe007f {
			break
		}
		j = element(j - m)
	}
	return j
}
