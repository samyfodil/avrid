package page

import (
	"unicode"

	"github.com/samyfodil/avrid/font"
)

// primaryPrefix reports whether s starts with prefix as Blink's
// StartsWithIgnoringCaseAndAccents finds it, through an ICU string search
// at primary strength: case, accents and compatibility forms aside, and
// ending between two characters of s, not inside what one expands to.
func primaryPrefix(s string, prefix []rune) bool {
	var buf [32]rune
	key := buf[:0]
	for _, r := range prefix {
		key = primaryFold(key, r)
	}
	var cbuf [8]rune
	at := 0
	for _, r := range s {
		if at == len(key) {
			return true
		}
		e := primaryFold(cbuf[:0], r)
		if len(e) > len(key)-at {
			return false
		}
		for i, c := range e {
			if key[at+i] != c {
				return false
			}
		}
		at += len(e)
	}
	return at == len(key)
}

// primaryFold appends to dst the letters r weighs as at ICU's primary
// strength: its canonical decomposition less its marks, lower case, with
// the Latin letters and compatibility forms the root collation sorts as
// others with a secondary or tertiary difference spelled as those.
func primaryFold(dst []rune, r rune) []rune {
	if s := primaryLatin(r); s != "" {
		for _, c := range s {
			dst = primaryFold(dst, c)
		}
		return dst
	}
	switch {
	case r >= 0xff01 && r <= 0xff5e:
		return primaryFold(dst, r-0xfee0)
	case r >= 0x2160 && r <= 0x217f:
		for _, c := range romanNumerals[(r-0x2160)%16] {
			dst = primaryFold(dst, c)
		}
		return dst
	}
	if a, b, ok := font.Decompose(r); ok {
		dst = primaryFold(dst, a)
		if b != 0 {
			dst = primaryFold(dst, b)
		}
		return dst
	}
	if unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me) {
		return dst
	}
	return append(dst, unicode.ToLower(r))
}

var romanNumerals = [16]string{"i", "ii", "iii", "iv", "v", "vi", "vii", "viii", "ix", "x", "xi", "xii", "l", "c", "d", "m"}

// primaryLatin is how CLDR's root collation spells, at the primary level,
// Latin letter r if r has no canonical decomposition and is weighed as
// other letters, "" otherwise.
func primaryLatin(r rune) string {
	switch r {
	case 'ß', 'ẞ':
		return "ss"
	case 'ſ':
		return "s"
	case 'æ', 'Æ':
		return "ae"
	case 'œ', 'Œ':
		return "oe"
	case 'ø', 'Ø':
		return "o"
	case 'ł', 'Ł', 'ƚ', 'ŀ', 'Ŀ':
		return "l"
	case 'đ', 'Đ':
		return "d"
	case 'ħ', 'Ħ':
		return "h"
	case 'ŧ', 'Ŧ':
		return "t"
	case 'ƀ':
		return "b"
	case 'ɨ':
		return "i"
	case 'ĳ', 'Ĳ':
		return "ij"
	case 'Ǆ', 'ǅ', 'ǆ':
		return "dž"
	case 'Ǉ', 'ǈ', 'ǉ':
		return "lj"
	case 'Ǌ', 'ǋ', 'ǌ':
		return "nj"
	case 'Ǳ', 'ǲ', 'ǳ':
		return "dz"
	case 'ﬀ':
		return "ff"
	case 'ﬁ':
		return "fi"
	case 'ﬂ':
		return "fl"
	case 'ﬃ':
		return "ffi"
	case 'ﬄ':
		return "ffl"
	case 'ﬅ', 'ﬆ':
		return "st"
	}
	return ""
}
