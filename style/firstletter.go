package style

import (
	"unicode"
	"unicode/utf8"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

var firstLetterName = []byte("::first-letter")

// blockContainer reports whether s lays out its content in lines, so that
// it can have a ::first-letter.
func blockContainer(s *Style) bool {
	switch s.Display {
	case DisplayBlock, DisplayListItem, DisplayInlineBlock, DisplayCell, DisplayCaption:
		return s.Flags&FlexBox == 0 && s.Math&MathBox == 0
	}
	return false
}

// maxLetterDepth bounds the elements searched into for a first letter.
const maxLetterDepth = 32

// firstLetter wraps the first letter of block container n's first line,
// with the punctuation around it, in a ::first-letter node styled by n's
// rules for it, which inherits from the element the letter is in. It is
// inline unless it floats.
func (c *computer) firstLetter(n dom.Ref, f *frame) {
	d := c.doc
	t, from, to, _ := c.letterText(n, 0)
	if t == 0 {
		return
	}
	ps := c.style(d.Aux(t))
	if fl := ps.X(c.mem).FirstLine; fl != 0 {
		// It inherits from the first line it is on.
		ps = c.style(fl)
	}
	c.cascade(n, ps, css.PseudoFirstLetter, f)
	s := &c.out
	if s.Display == DisplayNone {
		return
	}
	if s.Float == FloatNone {
		s.Display = DisplayInline
	} else {
		s.Display = DisplayBlock
	}
	ref := c.intern(s)
	if from > 0 {
		t = d.SplitText(t, from)
	}
	if to-from < len(d.Data(t)) {
		d.SplitText(t, to-from)
	}
	pn := d.NewElement(dom.NSNone, dom.TagNone, firstLetterName)
	d.SetAux(pn, ref)
	d.InsertBefore(d.Parent(t), pn, t)
	d.Remove(t)
	d.Append(pn, t)
	d.SetAux(t, ref)
}

// letterText finds the first letter of the first line of block container
// n: text node t and the bytes [from, to) of t's text it spans. t is 0 if
// none was found; stop reports that the line starts with something else,
// so there is none.
func (c *computer) letterText(n dom.Ref, depth int) (t dom.Ref, from, to int, stop bool) {
	d := c.doc
	if depth > maxLetterDepth {
		return 0, 0, 0, true
	}
	for k := d.FirstChild(n); k != 0; k = d.Next(k) {
		switch d.Kind(k) {
		case dom.KindText:
			b := d.Data(k)
			i := 0
			for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r' || b[i] == '\f') {
				i++
			}
			if i == len(b) {
				continue
			}
			if j := letterEnd(b, i); j > i {
				return k, i, j, false
			}
			return 0, 0, 0, true
		case dom.KindElement:
			if d.Aux(k) == 0 {
				continue
			}
			s := c.style(d.Aux(k))
			switch {
			case s.Display == DisplayNone, s.Float != FloatNone, s.Position == PosAbsolute, s.Position == PosFixed:
				continue
			case replacedTag(d, k):
				return 0, 0, 0, true
			case s.Display == DisplayInline,
				s.Display.BlockLevel() && blockContainer(s):
				if t, from, to, stop = c.letterText(k, depth+1); t != 0 || stop {
					return t, from, to, stop
				}
			default:
				return 0, 0, 0, true
			}
		}
	}
	return 0, 0, 0, false
}

// replacedTag reports whether element n is replaced content or a line
// break, either of which ends the search for a first letter.
func replacedTag(d *dom.Document, n dom.Ref) bool {
	switch d.NS(n) {
	case dom.NSHTML:
		switch d.Tag(n) {
		case dom.TagImg, dom.TagIframe, dom.TagVideo, dom.TagCanvas, dom.TagEmbed, dom.TagAudio, dom.TagObject,
			dom.TagInput, dom.TagSelect, dom.TagTextarea, dom.TagMeter, dom.TagProgress, dom.TagBr, dom.TagButton:
			return true
		}
	case dom.NSSVG:
		return true
	}
	return false
}

// letterEnd is the end of the typographic letter unit at b[i:], with the
// punctuation before and after it: a character, with a regional indicator
// pair as one, and the marks, variation selectors and joined characters
// that follow it. As in Blink, punctuation that ends the text or comes
// before a space starts no letter: letterEnd is then i.
func letterEnd(b []byte, i int) int {
	start := i
	for i < len(b) {
		r, w := utf8.DecodeRune(b[i:])
		if !isLetterPunct(r) {
			break
		}
		i += w
	}
	if i == len(b) {
		return start
	}
	r, w := utf8.DecodeRune(b[i:])
	if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' {
		return start
	}
	i += w
	if isRegional(r) {
		if r2, w2 := utf8.DecodeRune(b[i:]); isRegional(r2) {
			i += w2
		}
	}
	for i < len(b) {
		r, w := utf8.DecodeRune(b[i:])
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc), r >= 0xfe00 && r <= 0xfe0f,
			r >= 0xe0100 && r <= 0xe01ef, r >= 0x1f3fb && r <= 0x1f3ff:
			i += w
			continue
		case r == 0x200d:
			i += w
			if i < len(b) {
				_, w = utf8.DecodeRune(b[i:])
				i += w
			}
			continue
		}
		break
	}
	for i < len(b) {
		r, w := utf8.DecodeRune(b[i:])
		if !isLetterPunct(r) {
			break
		}
		i += w
	}
	return i
}

// isLetterPunct reports whether r is punctuation that goes with a first
// letter: open, close, initial, final or other punctuation.
func isLetterPunct(r rune) bool {
	return r < utf8.RuneSelf && (r == '"' || r == '\'' || r == '(' || r == ')' || r == '[' || r == ']' ||
		r == '{' || r == '}' || r == '!' || r == '#' || r == '%' || r == '&' || r == '*' || r == ',' ||
		r == '.' || r == '/' || r == ':' || r == ';' || r == '?' || r == '@' || r == '\\') ||
		r >= utf8.RuneSelf && unicode.In(r, unicode.Ps, unicode.Pe, unicode.Pi, unicode.Pf, unicode.Po)
}

func isRegional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
