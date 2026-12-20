package font

import (
	"unicode"
	"unicode/utf8"
)

// The Unicode properties shaping looks at, in HarfBuzz's terms.

// General categories, numbered as HarfBuzz numbers them.
const (
	gcCc = iota
	gcCf
	gcCn
	gcCo
	gcCs
	gcLl
	gcLm
	gcLo
	gcLt
	gcLu
	gcMc
	gcMe
	gcMn
	gcNd
	gcNl
	gcNo
	gcPc
	gcPd
	gcPe
	gcPf
	gcPi
	gcPo
	gcPs
	gcSc
	gcSk
	gcSm
	gcSo
	gcZl
	gcZp
	gcZs
)

var categories = [...]struct {
	t  *unicode.RangeTable
	gc uint8
}{
	{unicode.Lo, gcLo}, {unicode.Ll, gcLl}, {unicode.Lu, gcLu}, {unicode.Mn, gcMn},
	{unicode.Nd, gcNd}, {unicode.Zs, gcZs}, {unicode.Po, gcPo}, {unicode.Cf, gcCf},
	{unicode.Mc, gcMc}, {unicode.Me, gcMe}, {unicode.Lm, gcLm}, {unicode.Lt, gcLt},
	{unicode.Nl, gcNl}, {unicode.No, gcNo}, {unicode.Pc, gcPc}, {unicode.Pd, gcPd},
	{unicode.Ps, gcPs}, {unicode.Pe, gcPe}, {unicode.Pi, gcPi}, {unicode.Pf, gcPf},
	{unicode.Sm, gcSm}, {unicode.Sc, gcSc}, {unicode.Sk, gcSk}, {unicode.So, gcSo},
	{unicode.Zl, gcZl}, {unicode.Zp, gcZp}, {unicode.Co, gcCo}, {unicode.Cs, gcCs},
	{unicode.Cc, gcCc},
}

var asciiCategory [128]uint8

func init() {
	for r := range asciiCategory {
		asciiCategory[r] = slowCategory(rune(r))
	}
}

func slowCategory(r rune) uint8 {
	for _, c := range categories {
		if unicode.Is(c.t, r) {
			return c.gc
		}
	}
	return gcCn
}

func category(r rune) uint8 {
	if r >= 0 && r < 0x80 {
		return asciiCategory[r]
	}
	return slowCategory(r)
}

func isMarkCategory(gc uint8) bool { return gc == gcMc || gc == gcMe || gc == gcMn }

func isLetterCategory(gc uint8) bool { return gc >= gcLl && gc <= gcLu }

type cccRange struct {
	lo, hi rune
	ccc    uint8
}

// CombiningClass is r's canonical combining class.
func CombiningClass(r rune) uint8 { return combiningClass(r) }

func combiningClass(r rune) uint8 {
	lo, hi := 0, len(cccRanges)
	for lo < hi {
		m := (lo + hi) / 2
		switch c := &cccRanges[m]; {
		case r < c.lo:
			hi = m
		case r > c.hi:
			lo = m + 1
		default:
			return c.ccc
		}
	}
	return 0
}

// modifiedClasses reorder some classes as HarfBuzz does: Hebrew points in
// the order of the SBL manual, shadda before the other Arabic vowels.
var modifiedClasses = func() (m [256]uint8) {
	for i := range m {
		m[i] = uint8(i)
	}
	for k, v := range map[uint8]uint8{
		10: 22, 11: 15, 12: 16, 13: 17, 14: 23, 15: 18, 16: 19, 17: 20, 18: 21, 19: 14, 20: 24,
		21: 12, 22: 25, 23: 13, 24: 10, 25: 11, 26: 26, 27: 28, 28: 29, 29: 30, 30: 31, 31: 32,
		32: 33, 33: 27, 34: 34, 35: 35, 36: 36, 84: 4, 91: 5, 103: 3, 107: 107, 118: 118,
		122: 122, 129: 129, 130: 132, 132: 131,
	} {
		m[k] = v
	}
	return m
}()

func modifiedClass(r rune) uint8 {
	switch r {
	case 0x1a60, 0xfc6:
		return 254
	case 0xf39:
		return 127
	}
	return modifiedClasses[combiningClass(r)]
}

// Hangul syllable composition.
const (
	hangulS                      = 0xac00
	hangulL                      = 0x1100
	hangulV                      = 0x1161
	hangulT                      = 0x11a7
	hangulL0, hangulV0, hangulT0 = 19, 21, 28
	hangulN                      = hangulV0 * hangulT0
	hangulCount                  = hangulL0 * hangulN
)

// Decompose is r's canonical decomposition into a and b, b 0 for one.
func Decompose(r rune) (a, b rune, ok bool) { return decompose(r) }

// decompose is ab's canonical decomposition into a and b (b 0 for one).
func decompose(ab rune) (rune, rune, bool) {
	if si := ab - hangulS; si >= 0 && si < hangulCount {
		if ti := si % hangulT0; ti != 0 {
			return ab - ti, hangulT + ti, true
		}
		return hangulL + si/hangulN, hangulV + si%hangulN/hangulT0, true
	}
	lo, hi := 0, len(decompositions)
	for lo < hi {
		m := (lo + hi) / 2
		switch d := &decompositions[m]; {
		case ab < d[0]:
			hi = m
		case ab > d[0]:
			lo = m + 1
		default:
			return d[1], d[2], true
		}
	}
	return 0, 0, false
}

// compose is the primary composite of a and b.
func compose(a, b rune) (rune, bool) {
	if li := a - hangulL; li >= 0 && li < hangulL0 {
		if vi := b - hangulV; vi >= 0 && vi < hangulV0 {
			return hangulS + (li*hangulV0+vi)*hangulT0, true
		}
	}
	if si := a - hangulS; si >= 0 && si < hangulCount && si%hangulT0 == 0 {
		if ti := b - hangulT; ti > 0 && ti < hangulT0 {
			return a + ti, true
		}
	}
	lo, hi := 0, len(compositions)
	for lo < hi {
		m := (lo + hi) / 2
		c := &compositions[m]
		switch {
		case a < c[0] || a == c[0] && b < c[1]:
			hi = m
		case a > c[0] || b > c[1]:
			lo = m + 1
		default:
			return c[2], true
		}
	}
	return 0, false
}

// defaultIgnorable reports whether r is a default-ignorable code point that
// HarfBuzz hides.
func defaultIgnorable(r rune) bool {
	switch {
	case r < 0xad:
		return false
	case r == 0xad, r == 0x34f, r == 0x61c, r >= 0x17b4 && r <= 0x17b5, r >= 0x180b && r <= 0x180f,
		r >= 0x200b && r <= 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2060 && r <= 0x206f,
		r >= 0xfe00 && r <= 0xfe0f, r == 0xfeff, r >= 0xfff0 && r <= 0xfff8,
		r >= 0x1d173 && r <= 0x1d17a, r >= 0xe0000 && r <= 0xe0fff:
		return true
	}
	return false
}

func variationSelector(r rune) bool {
	return r >= 0xfe00 && r <= 0xfe0f || r >= 0xe0100 && r <= 0xe01ef
}

// Space fallback types: the fraction of an em, or another glyph's width.
const (
	spaceNot     = 0
	spaceEm      = 1
	spaceEm2     = 2
	spaceEm3     = 3
	spaceEm4     = 4
	spaceEm5     = 5
	spaceEm6     = 6
	spaceEm16    = 16
	space4Em18   = 17
	spaceSpace   = 18
	spaceFigure  = 19
	spacePunct   = 20
	spaceNarrow  = 21
	spaceUnknown = 22
)

func spaceFallback(r rune) uint8 {
	switch r {
	case 0x20, 0xa0:
		return spaceSpace
	case 0x2000, 0x2002:
		return spaceEm2
	case 0x2001, 0x2003, 0x3000:
		return spaceEm
	case 0x2004:
		return spaceEm3
	case 0x2005:
		return spaceEm4
	case 0x2006:
		return spaceEm6
	case 0x2007:
		return spaceFigure
	case 0x2008:
		return spacePunct
	case 0x2009:
		return spaceEm5
	case 0x200a:
		return spaceEm16
	case 0x202f:
		return spaceNarrow
	case 0x205f:
		return space4Em18
	}
	return spaceNot
}

// Joining types, as HarfBuzz's Arabic shaper numbers them.
const (
	jtU      = 0
	jtL      = 1
	jtR      = 2
	jtD      = 3
	jtAlaph  = 4
	jtDalath = 5
	jtT      = 6
)

type joinRange struct {
	lo, hi rune
	t      uint8
}

func joiningType(r rune, gc uint8) uint8 {
	lo, hi := 0, len(joiningTypes)
	for lo < hi {
		m := (lo + hi) / 2
		switch j := &joiningTypes[m]; {
		case r < j.lo:
			hi = m
		case r > j.hi:
			lo = m + 1
		default:
			return j.t
		}
	}
	if gc == gcMn || gc == gcMe || gc == gcCf {
		return jtT
	}
	return jtU
}

func tag(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

// Script tags.
var (
	tagLatn = tag("latn")
	tagArab = tag("arab")
	tagHebr = tag("hebr")
	tagSyrc = tag("syrc")
	tagDFLT = tag("DFLT")
	tagDflt = tag("dflt")
)

var scripts = [...]struct {
	t   *unicode.RangeTable
	tag uint32
	rtl bool
}{
	{unicode.Latin, tagLatn, false}, {unicode.Arabic, tagArab, true}, {unicode.Hebrew, tagHebr, true},
	{unicode.Cyrillic, tag("cyrl"), false}, {unicode.Greek, tag("grek"), false},
	{unicode.Common, 0, false}, {unicode.Inherited, 0, false},
	{unicode.Syriac, tagSyrc, true}, {unicode.Thaana, tag("thaa"), true}, {unicode.Nko, tag("nko "), true},
	{unicode.Armenian, tag("armn"), false}, {unicode.Georgian, tag("geor"), false},
	{unicode.Han, tag("hani"), false}, {unicode.Hiragana, tag("kana"), false},
	{unicode.Katakana, tag("kana"), false}, {unicode.Hangul, tag("hang"), false},
	{unicode.Thai, tag("thai"), false}, {unicode.Mongolian, tag("mong"), false},
}

// ScriptOf is the script of text's first letter of one shaping knows,
// for ShapeOptions.Script, or 0.
func ScriptOf(text []byte) uint8 {
	for i := 0; i < len(text); {
		r, w := utf8.DecodeRune(text[i:])
		i += w
		if t, _ := scriptOf(r); t != 0 {
			for k := range scripts {
				if unicode.Is(scripts[k].t, r) {
					return uint8(k + 1)
				}
			}
		}
	}
	return 0
}

// scriptOf is the OpenType tag of r's script and whether it is written
// right to left; 0 for the common and inherited scripts and the ones
// shaping knows nothing of.
func scriptOf(r rune) (uint32, bool) {
	if r < 0x80 {
		if r|0x20 >= 'a' && r|0x20 <= 'z' {
			return tagLatn, false
		}
		return 0, false
	}
	for _, s := range scripts {
		if unicode.Is(s.t, r) {
			return s.tag, s.rtl
		}
	}
	return 0, false
}
