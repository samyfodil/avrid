package layout

import (
	"math"
	"unicode/utf8"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/style"
)

// Text a face has no glyph for is drawn by Chrome on Linux in a fallback
// font: Noto Sans CJK for Chinese, Japanese and Korean, Noto Color Emoji
// for emoji (see emojiClass), and DejaVu Sans, which is built in (see
// altFaces), for most else. Lacking the first two, layout gives such text
// their advances and their part in the line height, and draws the face's
// missing glyph.
const (
	fallbackNone = iota
	fallbackCJK
	fallbackEmoji
)

// fallbackLines are the ascent, descent and units per em of the fallback
// fonts.
var fallbackLines = [...][3]float32{
	fallbackCJK:   {1160, 288, 1000},
	fallbackEmoji: {1900, 500, 2048},
}

// Emoji classes of text, as Blink segments it for fallback (see
// font.EmojiSequence): text; text presentation asked for by VS15, which
// tries the system's text fonts before the emoji font; and emoji, which
// the emoji font draws if the family's fonts do not.
const (
	classText = iota
	classTextVS
	classEmoji
)

// emojiClass is the emoji class of the sequence at the start of text in
// font-variant-emoji present (a font.Present value), which makes a
// sequence with no variation selector emoji, if it starts with one, or
// text, as Blink changes its fallback priority.
func emojiClass(text []byte, present uint8) uint8 {
	if len(text) == 0 || present != font.PresentEmoji && text[0] < 0x80 && (len(text) == 1 || text[1] < 0x80) {
		return classText
	}
	n, emoji, vs := font.EmojiSequence(text)
	switch {
	case vs && emoji:
		return classEmoji
	case vs:
		return classTextVS
	case present == font.PresentText:
		return classText
	case emoji:
		return classEmoji
	case present == font.PresentEmoji:
		if r, _ := utf8.DecodeRune(text[:n]); font.IsEmoji(r) {
			return classEmoji
		}
	}
	return classText
}

// emojiAt is the length of the emoji sequence at the start of text that
// the emoji font draws, as fonts' family fonts lack it, or 0.
func emojiAt(text []byte, fonts *[maxFonts]altFont, present uint8) int {
	if emojiClass(text, present) != classEmoji {
		return 0
	}
	n, _, vs := font.EmojiSequence(text)
	vs = vs || present == font.PresentEmoji
	for i := range fonts {
		a := &fonts[i]
		if a.system {
			break
		}
		if a.f == nil || vs && !a.f.HasColor() {
			continue
		}
		all := true
		for _, r := range string(text[:n]) {
			if !ignorable(r) && !a.draws(r) {
				all = false
				break
			}
		}
		if all {
			return 0
		}
	}
	return n
}

// emojiVariant is s's font-variant-emoji, a font.Present value.
func (e *engine) emojiVariant(s *style.Style) uint8 {
	if !s.FontFeat {
		return font.PresentNone
	}
	shift, mask := style.VariantBits(4, 0)
	return uint8(s.X(e.mem).Paint.Variants & mask >> shift)
}

// fallbackOf is the fallback font rune r is drawn in.
func fallbackOf(r rune) uint8 {
	switch {
	case r < 0x1100:
		return fallbackNone
	case r <= 0x11ff, r >= 0x2e80 && r <= 0x9fff, r >= 0xa960 && r <= 0xa97f, r >= 0xac00 && r <= 0xd7ff,
		r >= 0xf900 && r <= 0xfaff, r >= 0xfe30 && r <= 0xfe4f, r >= 0xff00 && r <= 0xffef,
		r >= 0x20000 && r <= 0x3ffff:
		return fallbackCJK
	case r >= 0x1f000 && r <= 0x1faff:
		return fallbackEmoji
	case r >= 0x2300 && r <= 0x2bff:
		for _, e := range emojiBMP {
			if r >= rune(e[0]) && r <= rune(e[1]) {
				return fallbackEmoji
			}
		}
	}
	return fallbackNone
}

// emojiBMP are the ranges of characters below U+10000 drawn as emoji by
// default (Emoji_Presentation).
var emojiBMP = [...][2]uint16{
	{0x231a, 0x231b}, {0x23e9, 0x23ec}, {0x23f0, 0x23f0}, {0x23f3, 0x23f3}, {0x25fd, 0x25fe},
	{0x2614, 0x2615}, {0x2648, 0x2653}, {0x267f, 0x267f}, {0x2693, 0x2693}, {0x26a1, 0x26a1},
	{0x26aa, 0x26ab}, {0x26bd, 0x26be}, {0x26c4, 0x26c5}, {0x26ce, 0x26ce}, {0x26d4, 0x26d4},
	{0x26ea, 0x26ea}, {0x26f2, 0x26f3}, {0x26f5, 0x26f5}, {0x26fa, 0x26fa}, {0x26fd, 0x26fd},
	{0x2705, 0x2705}, {0x270a, 0x270b}, {0x2728, 0x2728}, {0x274c, 0x274c}, {0x274e, 0x274e},
	{0x2753, 0x2755}, {0x2757, 0x2757}, {0x2795, 0x2797}, {0x27b0, 0x27b0}, {0x27bf, 0x27bf},
	{0x2b1b, 0x2b1c}, {0x2b50, 0x2b50}, {0x2b55, 0x2b55},
}

// fallbackAdvance is the advance of rune r in fallback font fb at size,
// in whole pixels as Chrome draws it.
func fallbackAdvance(r rune, fb uint8, size float32) float32 {
	em := float32(1)
	switch {
	case fb == fallbackEmoji:
		em = 2550.0 / 2048
	case r >= 0xff61 && r <= 0xffdc, r >= 0xffe8 && r <= 0xffee:
		em = 0.5 // halfwidth forms
	case r <= 0x11ff, r >= 0x3130 && r <= 0x318f, r >= 0xa960 && r <= 0xa97f, r >= 0xac00 && r <= 0xd7ff:
		em = 0.92 // Hangul
	}
	return float32(math.Round(float64(em * size)))
}

// fallbackMetrics is the rounded ascent and descent, with their leading,
// of the tallest font other than the primary face that draws some of
// text's glyphs, and whether there is one.
func (e *engine) fallbackMetrics(text []byte, s *style.Style) (asc, desc float32, ok bool) {
	var fonts [maxFonts]altFont
	prim := -1
	ascii := !e.ranged(s) && e.emojiVariant(s) != font.PresentEmoji
	for i := 0; i < len(text); {
		if ascii && text[i] < 0x80 && (i+1 == len(text) || text[i+1] < 0x80) {
			i++
			continue
		}
		if prim < 0 {
			fonts, prim = e.shapeFonts(s, text), e.face(s)
		}
		r, n := utf8.DecodeRune(text[i:])
		k, fb := -1, uint8(fallbackEmoji)
		if m := emojiAt(text[i:], &fonts, e.emojiVariant(s)); m > 0 {
			n = m
		} else {
			if ignorable(r) {
				i += n
				continue
			}
			k, fb = fontFor(r, &fonts), fallbackOf(r)
		}
		i += n
		if k >= 0 || fb == fallbackNone {
			if k >= 0 && fonts[k].face != prim {
				// Blink adds the font's line gap as leading, the half
				// above cut down.
				a := fonts[k].f
				gap := float32(math.Round(float64(a.LineGap * s.Size / a.UnitsPerEm)))
				lead := float32(math.Floor(float64(gap / 2)))
				asc = max(asc, float32(math.Round(float64(a.Ascent*s.Size/a.UnitsPerEm)))+lead)
				desc = max(desc, float32(math.Round(float64(-a.Descent*s.Size/a.UnitsPerEm)))+gap-lead)
				ok = true
			}
			continue
		}
		m := &fallbackLines[fb]
		asc = max(asc, float32(math.Round(float64(float32(m[0]*s.Size)/m[2]))))
		desc = max(desc, float32(math.Round(float64(float32(m[1]*s.Size)/m[2]))))
		ok = true
	}
	return asc, desc, ok
}

// fallbackTypo are the OS/2 typo ascent and descent of the fallback fonts.
var fallbackTypo = [...][2]float32{
	fallbackCJK:   {880, 120},
	fallbackEmoji: {1900, 500},
}

// emBox is the em box Blink places ruby annotations against, above and
// below the baseline.
type emBox struct {
	asc, desc float32
	ok        bool
}

func (b *emBox) unite(o emBox) {
	if o.ok {
		b.asc, b.desc, b.ok = max(b.asc, o.asc), max(b.desc, o.desc), true
	}
}

// normalizedEm is the em box of a font with typo ascent ta and descent td
// at size: their ratio kept over 1em, in Blink's 1/64 px, rounded up to
// whole pixels.
func normalizedEm(ta, td, size float32) (float32, float32) {
	r64 := func(v float32) float64 { return math.Round(float64(v)*64) / 64 }
	a := r64(float32(ta*size) / (ta + td))
	d := r64(size) - a
	return float32(math.Ceil(a)), float32(math.Ceil(d))
}

// itemsEm is the em box of the words in items [from, to).
func (e *engine) itemsEm(from, to int) emBox {
	var b emBox
	for i := from; i < to; i++ {
		if it := e.items.At(i); it.kind == itemWord {
			b.unite(e.textEm(e.bytes(it.text, it.n), e.style(it.style)))
		}
	}
	return b
}

// textEm is the em box of text in style s: the union of those of the fonts
// that draw it, within the face's rounded ascent and descent.
func (e *engine) textEm(text []byte, s *style.Style) emBox {
	fi := e.face(s)
	f := e.fc.Face(fi)
	fonts := e.shapeFonts(s, text)
	primary := false
	var alts [maxFonts]bool
	var used [len(fallbackTypo)]bool
	for i := 0; i < len(text); {
		if n := emojiAt(text[i:], &fonts, e.emojiVariant(s)); n > 0 {
			used[fallbackEmoji] = true
			i += n
			continue
		}
		r, n := utf8.DecodeRune(text[i:])
		i += n
		k := fontFor(r, &fonts)
		switch fb := fallbackOf(r); {
		case k >= 0 && fonts[k].face == fi:
			primary = true
		case k >= 0:
			alts[k] = true
		case fb != fallbackNone:
			used[fb] = true
		case ignorable(r):
		default:
			primary = true
		}
	}
	var b emBox
	add := func(ta, td float32) {
		a, d := normalizedEm(ta, td, s.Size)
		b.unite(emBox{a, d, true})
	}
	if primary {
		ta, td := f.TypoAscent, f.TypoDescent
		if ta <= 0 || td < 0 {
			ta, td = f.Ascent, -f.Descent
		}
		add(ta, td)
	}
	for fb, u := range used {
		if u {
			add(fallbackTypo[fb][0], fallbackTypo[fb][1])
		}
	}
	for k, u := range alts {
		if a := fonts[k].f; u {
			ta, td := a.TypoAscent, a.TypoDescent
			if ta <= 0 || td < 0 {
				ta, td = a.Ascent, -a.Descent
			}
			add(ta, td)
		}
	}
	pa, pd, _ := e.vmetrics(s)
	b.asc, b.desc = min(b.asc, pa), min(b.desc, pd)
	return b
}
