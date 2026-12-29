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
}

// A TextChar is a code a page shows: the characters it stands for,
// Runes[Start:End], none if the file does not say, and the box its glyph
// is drawn in, in the page's space at Render's scale 1 (points, y down,
// the page turned by its rotation), from its origin to its advance and
// from its font's descent to its ascent.
type TextChar struct {
	Start, End     int32
	X0, Y0, X1, Y1 float32
}

// maxTextChars bounds the characters a page's text keeps.
const maxTextChars = 1 << 20

// Text is page i's text, as PDFium's CPDF_TextPage reads it for find and
// selection, before it orders it.
func (d *Document) Text(i int, fc *font.Cache, mem *pagemem.Memory) (*PageText, error) {
	t := &PageText{}
	if err := d.render(i, nil, fc, mem, 1, t); err != nil {
		return nil, err
	}
	return t, nil
}

// addText records the character code of f shows, w thousandths wide,
// drawn through text rendering matrix trm: its text from the ToUnicode
// CMap, else from its glyph name or a Unicode-coded CMap, as PDFium's
// CPDF_Font::UnicodeFromCharCode finds it.
func (r *renderer) addText(f *pdfFont, code uint32, w float64, trm canvas.Matrix) {
	t := r.text
	if len(t.Chars) >= maxTextChars {
		return
	}
	start := len(t.Runes)
	ok := false
	if f.toUnicode != nil {
		t.Runes, ok = f.toUnicode.unicode(t.Runes, code)
	}
	switch {
	case ok:
	case f.composite && f.enc.utf16:
		t.Runes = append(t.Runes, rune(code))
	case !f.composite && code < 256 && f.uni[code] != 0:
		t.Runes = append(t.Runes, f.uni[code])
	}
	m := r.mat().Mul(trm)
	x0, x1, y0, y1 := 0.0, w/1000, f.descent/1000, f.ascent/1000
	if f.type3 != nil {
		y0, y1 = 0, 1
	}
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, p := range [4][2]float64{{x0, y0}, {x1, y0}, {x0, y1}, {x1, y1}} {
		x, y := m[0]*p[0]+m[2]*p[1]+m[4], m[1]*p[0]+m[3]*p[1]+m[5]
		lo[0], lo[1] = min(lo[0], x), min(lo[1], y)
		hi[0], hi[1] = max(hi[0], x), max(hi[1], y)
	}
	t.Chars = append(t.Chars, TextChar{Start: int32(start), End: int32(len(t.Runes)),
		X0: float32(lo[0]), Y0: float32(lo[1]), X1: float32(hi[0]), Y1: float32(hi[1])})
}

// String is the text's characters, in content order.
func (t *PageText) String() string { return string(t.Runes) }
