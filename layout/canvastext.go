package layout

import (
	"math"
	"slices"
	"unicode/utf8"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// TextGlyph is a glyph of a run of text: its face, glyph and the synthetic
// styles it is drawn in, its offset from the pen, its advance in px, and
// the byte its cluster starts at.
type TextGlyph struct {
	Face    int32
	G       uint16
	Syn     uint8
	X, Y    float32
	Adv     float32
	Cluster int32
}

// TextShaper shapes text as layout shapes the page's, with the same fonts
// and fallbacks, for a canvas's text.
type TextShaper struct{ e engine }

// NewTextShaper makes a TextShaper drawing in the faces of fc and res,
// with its buffers in scratch, which it keeps from call to call: nothing
// else may reset or release scratch while it is used.
func NewTextShaper(fc *font.Cache, res *Resources, scratch *pagemem.Arena) *TextShaper {
	t := &TextShaper{}
	t.e.fc, t.e.res, t.e.scratch, t.e.mem = fc, res, scratch, scratch.Memory()
	return t
}

// Shape appends the glyphs of text in style s to dst, in the order they
// are drawn from the left. As Blink's PlainTextNode::SegmentText does for
// canvas text, the text is split into the runs of the bidi algorithm in a
// paragraph of direction rtl, and each run into words and the spaces, tabs
// and zero width spaces between them, which are shaped apart: canvas text
// sets no kerning or ligatures of its own, so none reach across a space.
func (t *TextShaper) Shape(dst []TextGlyph, text []byte, s *style.Style, rtl bool) []TextGlyph {
	sp := t.e.fieldSpans(text, rtl)
	if sp == nil {
		sp = []fieldSpan{{0, uint32(len(text)), bit(rtl)}}
	}
	for _, r := range sp {
		dst = t.shapeRun(dst, text, int(r.lo), int(r.hi), s, r.level&1 != 0)
	}
	return dst
}

func (t *TextShaper) shapeRun(dst []TextGlyph, text []byte, lo, hi int, s *style.Style, rtl bool) []TextGlyph {
	n := len(dst)
	for i := lo; i < hi; {
		j := wordEnd(text[:hi], i)
		gs := t.e.shapeUncached(text[i:j], s, rtl, 0)
		k := len(dst)
		for m := range gs {
			g := &gs[m]
			if rtl {
				g = &gs[len(gs)-1-m]
			}
			dst = append(dst, TextGlyph{Face: g.face, G: g.g, Syn: g.syn, X: g.x, Y: g.y, Adv: g.adv, Cluster: g.cluster + int32(i)})
		}
		if rtl {
			// Right to left, each word goes before those already drawn.
			slices.Reverse(dst[n:k])
			slices.Reverse(dst[k:])
			slices.Reverse(dst[n:])
		}
		i = j
	}
	return dst
}

// measureWords is the width of text in style s as Blink's Font::Width
// measures it, a word and each space between words shaped apart.
func (e *engine) measureWords(text []byte, s *style.Style) float32 {
	var w float32
	for i := 0; i < len(text); {
		j := wordEnd(text, i)
		w += e.measure(text[i:j], s)
		i = j
	}
	return w
}

// wordEnd is where the word or word delimiter at byte i of text ends, as
// Blink's NextWordEndIndex has it, but for CJK and emoji, which it ends
// at each character.
func wordEnd(text []byte, i int) int {
	if r, n := utf8.DecodeRune(text[i:]); wordDelimiter(r) {
		return i + n
	}
	for j := i; j < len(text); {
		r, n := utf8.DecodeRune(text[j:])
		if wordDelimiter(r) {
			return j
		}
		j += n
	}
	return len(text)
}

func wordDelimiter(r rune) bool { return r == ' ' || r == '\t' || r == 0x200b }

// A Pen is where the caret goes before byte Off of a run of text, X px
// from where the run is drawn from.
type Pen struct {
	Off int32
	X   float32
}

// Pens are the caret's places in text drawn in style s as layout draws a
// word with the spaces ctx of a Word: before each character, in order of
// offset, then after the last, the characters of a cluster of several
// sharing its advance evenly. They are dst's, appended to.
func (t *TextShaper) Pens(dst []Pen, text []byte, s *style.Style, rtl bool, ctx uint8) []Pen {
	if rtl {
		text = t.e.mirrored(text)
	}
	for _, p := range t.e.pensFrom(t.e.shapeUncached(text, s, rtl, ctx), text, 0, rtl) {
		dst = append(dst, Pen{p.off, p.x})
	}
	return dst
}

// TextMetrics are the vertical metrics of a style's primary font, px: its
// ascent and descent as Blink rounds them, and its em box, the OS/2 typo
// ascent and descent scaled to sum to the font size.
type TextMetrics struct {
	Face            int
	Ascent, Descent float32
	EmAscent        float32
	EmDescent       float32
}

// Metrics are the metrics of text in style s.
func (t *TextShaper) Metrics(s *style.Style) TextMetrics {
	asc, desc, _ := t.e.vmetrics(s)
	fi := t.e.face(s)
	f := t.e.fc.Face(fi)
	ta, td := f.TypoAscent, f.TypoDescent
	if ta <= 0 || td < 0 {
		ta, td = f.Ascent, -f.Descent
	}
	m := TextMetrics{Face: fi, Ascent: asc, Descent: desc}
	size := fontPx(s.Size)
	if ta+td > 0 {
		r64 := func(v float32) float32 { return float32(math.Round(float64(v)*64) / 64) }
		m.EmAscent = r64(ta * size / (ta + td))
		m.EmDescent = r64(size) - m.EmAscent
	}
	return m
}

// GlyphSize is the size a glyph mask is drawn at for text of size px.
func GlyphSize(size float32) float32 { return fontPx(min(size, maxGlyph)) }

// MaxMaskText is the largest text drawn from glyph masks.
const MaxMaskText = maxMaskText
