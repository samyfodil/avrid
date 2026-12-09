package layout

import (
	"sort"
	"unicode"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

//go:generate go run ./internal/gencase

// Word_Break classes, as ICU's word rules group them for capitalize.
const (
	wbOther uint8 = iota
	wbALetter
	wbNumeric
	wbExtendNumLet
	wbMidLetter
	wbMidNumLet
	wbMidNum
	wbExtend // Extend, Format and ZWJ, which belong to the character before
	wbNewline
)

type wbRange struct {
	lo, hi rune
	class  uint8
}

type special struct {
	r rune
	s string
}

// wordClass is r's Word_Break class.
func wordClass(r rune) uint8 {
	if r < 0x80 {
		switch {
		case r|0x20 >= 'a' && r|0x20 <= 'z':
			return wbALetter
		case r >= '0' && r <= '9':
			return wbNumeric
		}
	}
	i := sort.Search(len(wordBreaks), func(i int) bool { return wordBreaks[i].hi >= r })
	if i < len(wordBreaks) && wordBreaks[i].lo <= r {
		return wordBreaks[i].class
	}
	return wbOther
}

// segClass is r's class as Chromium's word break rules see it: they take
// colons from MidLetter and full stops from MidNumLet, so that neither
// joins letters.
func segClass(r rune) uint8 {
	switch r {
	case ':', 0xFE55, 0xFF1A:
		return wbOther
	case '.', 0xFF0E:
		return wbMidNum
	case 0xA0:
		// Blink takes a no-break space for a space, which ICU does not
		// take as a word separator.
		return wbOther
	}
	return wordClass(r)
}

// CaseText appends text to dst under text-transform t, as Chrome draws it:
// full case mappings for uppercase and lowercase, a final sigma lowercased
// as one, and for capitalize, the first character of each word titlecased,
// words as Chromium's ICU finds them in text after prev, the character
// before it (see PrevChar).
func CaseText(dst, text []byte, t style.Transform, prev rune) []byte {
	switch t {
	case style.TransformUppercase:
		for _, r := range string(text) {
			if s, ok := findSpecial(upperSpecial[:], r); ok {
				dst = append(dst, s...)
			} else {
				dst = utf8.AppendRune(dst, unicode.ToUpper(r))
			}
		}
	case style.TransformLowercase:
		for i, r := range string(text) {
			switch s, ok := findSpecial(lowerSpecial[:], r); {
			case ok:
				dst = append(dst, s...)
			case r == 'Σ' && finalSigma(text, i):
				dst = utf8.AppendRune(dst, 'ς')
			default:
				dst = utf8.AppendRune(dst, unicode.ToLower(r))
			}
		}
	case style.TransformCapitalize:
		return capitalize(dst, text, prev)
	default:
		return append(dst, text...)
	}
	return dst
}

func findSpecial(t []special, r rune) (string, bool) {
	if r < 0xDF {
		return "", false
	}
	i := sort.Search(len(t), func(i int) bool { return t[i].r >= r })
	if i < len(t) && t[i].r == r {
		return t[i].s, true
	}
	return "", false
}

// capitalize appends text to dst with the character at each word boundary
// titlecased, as Blink's Capitalize breaks prev and text into words: a
// letter begins none after a letter, a digit or a connector, nor after a
// letter and a character that may join two.
func capitalize(dst, text []byte, prev rune) []byte {
	// p1 and p2 are the classes of the last two characters but those
	// that belong to the character before them.
	p1, p2 := segClass(prev), uint8(wbNewline)
	if p1 == wbExtend {
		p1 = wbOther
	}
	for _, r := range string(text) {
		c := segClass(r)
		if c == wbExtend {
			if p1 != wbNewline {
				dst = utf8.AppendRune(dst, r)
				continue
			}
			c = wbOther
		}
		join := c == wbALetter && (p1 == wbALetter || p1 == wbNumeric || p1 == wbExtendNumLet ||
			(p1 == wbMidLetter || p1 == wbMidNumLet) && p2 == wbALetter)
		if !join && r != 0xA0 {
			r = unicode.ToTitle(r)
		}
		dst = utf8.AppendRune(dst, r)
		p1, p2 = c, p1
	}
	return dst
}

// finalSigma reports whether the capital sigma at i in text ends a word, as
// Unicode's Final_Sigma condition has it: a cased letter before it and none
// after it, case-ignorable characters between left out.
func finalSigma(text []byte, i int) bool {
	before := false
	for j := i; j > 0; {
		r, n := utf8.DecodeLastRune(text[:j])
		j -= n
		if !caseIgnorable(r) {
			before = cased(r)
			break
		}
	}
	if !before {
		return false
	}
	for j := i + len("Σ"); j < len(text); {
		r, n := utf8.DecodeRune(text[j:])
		j += n
		if !caseIgnorable(r) {
			return !cased(r)
		}
	}
	return true
}

func cased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) ||
		unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
}

func caseIgnorable(r rune) bool {
	switch wordClass(r) {
	case wbMidLetter, wbMidNumLet:
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// PrevChar is the character capitalize takes to come before text node n,
// as Blink's LayoutText::PreviousCharacter finds it: the last of the text
// laid out before n in tree order, passing inline boxes, out-of-flow boxes
// and empty text, or a space if another box comes first, as a block, a
// float, an atomic inline or the anonymous block n's line is in after a
// block does. styleOf is an element's computed style, nil if it has none.
func PrevChar(d *dom.Document, styleOf func(dom.Ref) *style.Style, n dom.Ref) rune {
	k := n
	for {
		if p := d.Prev(k); p != 0 {
			k = p
			if !hasBox(d, styleOf, k) {
				continue
			}
			if d.IsElement(k) {
				if s := styleOf(k); s.Display.BlockLevel() && s.Float == style.FloatNone && !outOfFlowPos(s) && !inInline(d, styleOf, k) {
					return ' '
				}
			}
			k = lastLaidOut(d, styleOf, k)
		} else if k = d.Parent(k); k == 0 || !d.IsElement(k) {
			return ' '
		}
		if d.Kind(k) == dom.KindText {
			if t := d.Data(k); len(t) > 0 {
				r, _ := utf8.DecodeLastRune(t)
				return r
			}
			continue
		}
		s := styleOf(k)
		switch {
		case d.IsHTML(k, dom.TagBr):
			return '\n'
		case s.Display == style.DisplayContents, outOfFlowPos(s),
			s.Display == style.DisplayInline && !AtomicLeaf(d, k):
		default:
			return ' '
		}
	}
}

func outOfFlowPos(s *style.Style) bool {
	return s.Position == style.PosAbsolute || s.Position == style.PosFixed
}

// hasBox reports whether node k is laid out: an element with a box or
// whose children may have one, or text in such an element.
func hasBox(d *dom.Document, styleOf func(dom.Ref) *style.Style, k dom.Ref) bool {
	switch d.Kind(k) {
	case dom.KindText:
		s := styleOf(d.Parent(k))
		return s != nil && s.Display != style.DisplayNone
	case dom.KindElement:
		s := styleOf(k)
		return s != nil && s.Display != style.DisplayNone
	}
	return false
}

// inInline reports whether element k's box is in an inline box, as a
// block inside an inline is, with no anonymous block around what follows.
func inInline(d *dom.Document, styleOf func(dom.Ref) *style.Style, k dom.Ref) bool {
	for p := d.Parent(k); p != 0 && d.IsElement(p); p = d.Parent(p) {
		if s := styleOf(p); s.Display != style.DisplayContents {
			return s.Display == style.DisplayInline
		}
	}
	return false
}

// lastLaidOut is the last node laid out in the subtree of k, in tree order.
func lastLaidOut(d *dom.Document, styleOf func(dom.Ref) *style.Style, k dom.Ref) dom.Ref {
	for d.IsElement(k) && !AtomicLeaf(d, k) {
		c := d.LastChild(k)
		for c != 0 && !hasBox(d, styleOf, c) {
			c = d.Prev(c)
		}
		if c == 0 {
			break
		}
		k = c
	}
	return k
}

// AtomicLeaf reports whether element k is replaced content or a form
// control whose children are not laid out as its content.
func AtomicLeaf(d *dom.Document, k dom.Ref) bool {
	if d.NS(k) != dom.NSHTML {
		return d.Is(k, dom.NSSVG, dom.TagSvg)
	}
	switch d.Tag(k) {
	case dom.TagImg, dom.TagIframe, dom.TagVideo, dom.TagAudio, dom.TagCanvas, dom.TagEmbed, dom.TagObject,
		dom.TagInput, dom.TagTextarea, dom.TagSelect, dom.TagMeter, dom.TagProgress:
		return true
	}
	return false
}
