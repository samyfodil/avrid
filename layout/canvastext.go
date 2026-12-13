package layout

import (
	"math"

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
// are drawn from the left.
func (t *TextShaper) Shape(dst []TextGlyph, text []byte, s *style.Style, rtl bool) []TextGlyph {
	gs := t.e.shapeUncached(text, s, rtl, 0)
	for i := range gs {
		g := &gs[i]
		if rtl {
			g = &gs[len(gs)-1-i]
		}
		dst = append(dst, TextGlyph{Face: g.face, G: g.g, Syn: g.syn, X: g.x, Y: g.y, Adv: g.adv, Cluster: g.cluster})
	}
	return dst
}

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
