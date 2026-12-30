package pdf

import (
	"math"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
)

// PageText is the text a page shows, in the order its content shows it.
type PageText struct {
	Chars []TextChar
	Runes []rune
	// kern is the spacing a TJ number put before the next character of
	// vertical text.
	kern float64
}

// A TextChar is a code a page shows: the characters it stands for,
// Runes[Start:End], none if the file does not say, and the box its glyph
// is drawn in, in the page's space at Render's scale 1 (points, y down,
// the page turned by its rotation), from its origin to its advance and
// from its font's descent to its ascent.
type TextChar struct {
	Start, End     int32
	X0, Y0, X1, Y1 float32
	vertical       bool // its font's writing is vertical
}

// maxTextChars bounds the characters a page's text keeps.
const maxTextChars = 1 << 20

// Text is page i's text, as PDFium's CPDF_TextPage reads it for find and
// selection, before it orders it: with the spaces and line breaks it
// generates between characters apart on a line or on different lines,
// which no character stands for.
func (d *Document) Text(i int, fc *font.Cache, mem *pagemem.Memory) (*PageText, error) {
	t := &PageText{}
	if err := d.render(i, nil, fc, mem, View{Scale: 1}, t); err != nil {
		return nil, err
	}
	return t, nil
}

// generated is the character PDFium's CPDF_TextPage::ProcessInsertObject
// puts between characters a and b, in content order, if any: a line
// break where b is not on a's line (their boxes overlap by less than half
// the smaller's height), a space where b starts more than an eighth of
// its height past a's end on the same line and neither side is a space
// already. In vertical writing, a line break where b is not in a's
// column or goes back up past it.
func generated(a, b TextChar, ra, rb rune) rune {
	if a.vertical && b.vertical {
		wa, wb := a.X1-a.X0, b.X1-b.X0
		if min(a.X1, b.X1)-max(a.X0, b.X0) < min(wa, wb)/2 || b.Y0 < a.Y0-max(wa, wb) {
			return '\n'
		}
		return 0
	}
	ha, hb := a.Y1-a.Y0, b.Y1-b.Y0
	overlap := min(a.Y1, b.Y1) - max(a.Y0, b.Y0)
	if overlap < min(ha, hb)/2 {
		return '\n'
	}
	if b.X0 < a.X0-max(ha, hb) {
		return '\n'
	}
	if ra == ' ' || rb == ' ' {
		return 0
	}
	if b.X0-a.X1 > hb/8 {
		return ' '
	}
	return 0
}

// ligatures are the compatibility decompositions of the Latin ligatures
// U+FB00 to U+FB06, which PDFium's text gives in their place.
var ligatures = [...]string{"ff", "fi", "fl", "ffi", "ffl", "st", "st"}

// addText records the character code of f shows, w thousandths wide,
// drawn through text rendering matrix trm: its text from the ToUnicode
// CMap, else from its glyph name, a Unicode-coded CMap or its CID's
// character in its collection, as PDFium's CPDF_Font::UnicodeFromCharCode
// finds it, else the code itself.
//
// A character of vertical text, w1 its vertical displacement and vy its
// vertical origin's height, spans its displacement below that origin;
// PDFium's CPDF_TextPage puts a space before it where a TJ number moved
// it more than a quarter of the font size up (CalculateSpaceThreshold, for
// a font whose space is half the size wide).
func (r *renderer) addText(f *pdfFont, code uint32, w float64, trm canvas.Matrix, w1, vy float64) {
	t := r.text
	if len(t.Chars) >= maxTextChars {
		return
	}
	start := len(t.Runes)
	// last is the character before with text, which a character
	// generated goes after.
	var last TextChar
	for k := len(t.Chars) - 1; k >= 0 && k >= len(t.Chars)-64; k-- {
		if t.Chars[k].End > t.Chars[k].Start {
			last = t.Chars[k]
			break
		}
	}
	ok := false
	if f.toUnicode != nil {
		t.Runes, ok = f.toUnicode.unicode(t.Runes, code)
	}
	var u rune
	switch {
	case ok:
	case f.composite:
		u = f.codeUnicode(code)
	case code < 256:
		u = f.uni[code]
	}
	if !ok && u == 0 {
		// PDFium's CPDF_TextPage gives the code of a character with none.
		u = rune(code)
	}
	if !ok && u != 0 {
		t.Runes = append(t.Runes, u)
	}
	m := r.mat().Mul(trm)
	x0, x1, y0, y1 := 0.0, w/1000, f.descent/1000, f.ascent/1000
	if f.vert != nil {
		y0, y1 = (vy+w1)/1000, vy/1000
	}
	if f.type3 != nil {
		y0, y1 = 0, 1
	}
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, p := range [4][2]float64{{x0, y0}, {x1, y0}, {x0, y1}, {x1, y1}} {
		x, y := m[0]*p[0]+m[2]*p[1]+m[4], m[1]*p[0]+m[3]*p[1]+m[5]
		lo[0], lo[1] = min(lo[0], x), min(lo[1], y)
		hi[0], hi[1] = max(hi[0], x), max(hi[1], y)
	}
	c := TextChar{Start: int32(start), End: int32(len(t.Runes)), X0: float32(lo[0]), Y0: float32(lo[1]), X1: float32(hi[0]), Y1: float32(hi[1]),
		vertical: f.vert != nil}
	if c.End > c.Start {
		if r := t.Runes[start]; r >= 0xfb00 && r <= 0xfb06 && c.End == c.Start+1 {
			t.Runes = append(t.Runes[:start], []rune(ligatures[r-0xfb00])...)
			c.End = int32(len(t.Runes))
		}
	}
	if c.End > c.Start && last.End > last.Start {
		g := generated(last, c, t.Runes[last.End-1], t.Runes[c.Start])
		if g == 0 && c.vertical && t.kern > r.gs.size/4 && t.Runes[last.End-1] != ' ' && t.Runes[c.Start] != ' ' {
			g = ' '
		}
		if g != 0 {
			t.Runes = append(t.Runes[:start], append([]rune{g}, t.Runes[start:]...)...)
			c.Start++
			c.End++
		}
	}
	t.Chars = append(t.Chars, c)
	t.kern = 0
}

// String is the text's characters, in content order.
func (t *PageText) String() string { return string(t.Runes) }
