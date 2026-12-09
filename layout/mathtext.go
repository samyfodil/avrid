package layout

import (
	"unicode/utf8"

	"github.com/samyfodil/avrid/pagemem"
)

// mathAuto applies text-transform: math-auto to the n bytes of text at
// ref: as in Blink, text of one UTF-16 unit becomes its italic
// mathematical variant.
func (e *engine) mathAuto(ref pagemem.Ref, n uint32) (pagemem.Ref, uint32) {
	src := e.bytes(ref, n)
	r, size := utf8.DecodeRune(src)
	if size != len(src) || r >= 0x10000 {
		return ref, n
	}
	m := italicMath(r)
	if m == r {
		return ref, n
	}
	out := e.scratch.AllocUninit(4, 1)
	dst := e.scratch.Memory().Slice(out, 4)[:0]
	dst = utf8.AppendRune(dst, m)
	return out, uint32(len(dst))
}

// italicMath is r's italic mathematical variant, or r: Blink's
// ItalicMathVariant.
func italicMath(r rune) rune {
	const boldAlpha, italicAlpha = 0x1D6A8, 0x1D6E2
	switch {
	case r == 0x3A2, r == 0x3DC, r == 0x3DD:
		return r
	case r == 0x131:
		return 0x1D6A4
	case r == 0x237:
		return 0x1D6A5
	case r >= 'A' && r <= 'Z':
		return 0x1D434 + r - 'A'
	case r == 'h':
		return 0x210E
	case r >= 'a' && r <= 'z':
		return 0x1D44E + r - 'a'
	case r >= 0x391 && r <= 0x3A9:
		return italicAlpha + r - 0x391
	case r >= 0x3B1 && r <= 0x3C9:
		return italicAlpha + 0x1D6C2 - boldAlpha + r - 0x3B1
	}
	var bold rune
	switch r {
	case 0x3F4:
		bold = 0x1D6B9
	case 0x2207:
		bold = 0x1D6C1
	case 0x2202:
		bold = 0x1D6DB
	case 0x3F5:
		bold = 0x1D6DC
	case 0x3D1:
		bold = 0x1D6DD
	case 0x3F0:
		bold = 0x1D6DE
	case 0x3D5:
		bold = 0x1D6DF
	case 0x3F1:
		bold = 0x1D6E0
	case 0x3D6:
		bold = 0x1D6E1
	default:
		return r
	}
	return italicAlpha + bold - boldAlpha
}
