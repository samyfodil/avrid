package pdf

import (
	"math"
	"strings"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/font"
)

// A vertMetric is the W2 entry of CIDs lo to hi (§9.7.4.3): the vertical
// displacement w1 and the position vector (vx, vy) from the horizontal
// origin to the vertical one, in thousandths.
type vertMetric struct {
	lo, hi     int
	w1, vx, vy float64
}

// vertMetrics are a vertical CIDFont's W2 and DW2 (vy, w1).
type vertMetrics struct {
	w2  []vertMetric
	dw2 [2]float64
}

const maxVertMetrics = 1 << 16

// loadVertical reads CIDFont cid's W2 and DW2, as PDFium's
// CPDF_CIDFont::Load does for a vertical font.
func (d *Document) loadVertical(cid Dict) *vertMetrics {
	v := &vertMetrics{dw2: [2]float64{880, -1000}}
	if a := d.nums(cid["DW2"]); len(a) >= 2 {
		v.dw2 = [2]float64{a[0], a[1]}
	}
	w, _ := d.resolve(cid["W2"]).(Array)
	for i := 0; i < len(w) && len(v.w2) < maxVertMetrics; {
		c0, ok := num(d.resolve(w[i]))
		if !ok || i+1 >= len(w) {
			break
		}
		if a, ok := d.resolve(w[i+1]).(Array); ok {
			for k := 0; k+2 < len(a) && len(v.w2) < maxVertMetrics; k += 3 {
				w1, _ := num(d.resolve(a[k]))
				vx, _ := num(d.resolve(a[k+1]))
				vy, _ := num(d.resolve(a[k+2]))
				c := int(c0) + k/3
				v.w2 = append(v.w2, vertMetric{c, c, w1, vx, vy})
			}
			i += 2
			continue
		}
		if i+4 >= len(w) {
			break
		}
		c1, _ := num(d.resolve(w[i+1]))
		w1, _ := num(d.resolve(w[i+2]))
		vx, _ := num(d.resolve(w[i+3]))
		vy, _ := num(d.resolve(w[i+4]))
		v.w2 = append(v.w2, vertMetric{int(c0), int(c1), w1, vx, vy})
		i += 5
	}
	return v
}

// vertical is the vertical displacement and position vector of CID cid,
// horizontally w wide, as PDFium's CPDF_CIDFont::GetVertWidth and
// GetVertOrigin give them: W2's first entry for it, else DW2's, the
// vector half the width across.
func (v *vertMetrics) vertical(cid int, w float64) (w1, vx, vy float64) {
	for _, m := range v.w2 {
		if m.lo <= cid && cid <= m.hi {
			return m.w1, m.vx, m.vy
		}
	}
	return v.dw2[1], w / 2, v.dw2[0]
}

// cjkFace is the face of the embedder's CJK fonts (font.Cache.SetCJK)
// that a font of collection cs and base name base that the file does not
// embed is drawn in, or nil: as Chrome's viewer has PDFium's
// CFX_FontMapper ask the system for a font of the collection's language,
// which on Linux is Noto Sans CJK for serif and sans names alike; bold
// for a bold one. Of a collection of faces, the one for the language is
// taken by its place in Noto Sans CJK's (JP, KR, SC, TC), as other
// collections need not have them.
func cjkFace(fc *font.Cache, cs charset, base string, flags int) *font.Font {
	var face int
	switch cs {
	case csJapan1:
		face = 0
	case csKorea1:
		face = 1
	case csGB1:
		face = 2
	case csCNS1:
		face = 3
	default:
		return nil
	}
	b := strings.ToLower(base)
	k := 0
	if strings.Contains(b, "bold") || strings.Contains(b, "heavy") || strings.Contains(b, "black") || flags&(1<<18) != 0 {
		k = fc.CJK(font.CJKBold)
	}
	if k == 0 {
		k = fc.CJK(0)
	}
	if k == 0 {
		return nil
	}
	k--
	if fc.Faces(k) > face {
		var err error
		if k, err = fc.CollectionFace(k, face); err != nil {
			return nil
		}
	}
	return fc.Face(k)
}

// codeGlyph is the glyph and width of a composite font's code of n
// bytes, as PDFium's CPDF_CIDFont::GlyphFromCharCode finds the glyph:
// for a font the file does not embed, through the character of its CID
// in its collection, of its code, or of its ToUnicode, in the face it is
// drawn in (the code itself as a glyph if it has none); else its CID,
// through CIDToGIDMap if the font has one.
func (f *pdfFont) codeGlyph(code uint32, n int) (uint16, float64) {
	cid := f.enc.cid(code, n)
	w := f.dw
	if v, ok := f.cidWidth[int(cid)]; ok {
		w = v
	}
	if !f.embedded && (f.cidToGID == nil || f.cs != csUnknown) {
		var u rune
		if cid != 0 {
			u = cidUnicode(f.cs, cid)
		}
		if u == 0 {
			u = f.codeUnicode(code)
		}
		if u == 0 && f.toUnicode != nil {
			if t, ok := f.toUnicode.unicode(nil, code); ok && len(t) > 0 {
				u = t[0]
			}
		}
		if u == 0 {
			return uint16(code), w
		}
		if f.cs == csJapan1 {
			switch u {
			case '\\':
				u = '/'
			case 0xa5:
				u = '\\'
			}
		}
		g := f.face.Index(u)
		if g != 0 && (f.vertical && u != 0x2502 || f.cs == csJapan1 && turnedCID(cid)) {
			g = f.face.VerticalGlyph(g)
		}
		return g, w
	}
	if f.cidToGID != nil {
		c := int(cid)
		if 2*c+1 < len(f.cidToGID) {
			return uint16(f.cidToGID[2*c])<<8 | uint16(f.cidToGID[2*c+1]), w
		}
		return 0, w
	}
	if f.face.CIDKeyed() {
		return f.face.CIDGlyph(int(cid)), w
	}
	return uint16(cid), w
}

// turnedCID reports whether Adobe-Japan1 CID cid is one of the vertical
// forms PDFium draws, in a font the file does not embed, by turning the
// horizontal form's glyph (kJapan1VerticalCIDs). avrid draws the face's
// vertical form instead, which has the same shape.
func turnedCID(cid uint32) bool {
	return cid == 97 || cid >= 7887 && cid <= 7939 || cid >= 8720 && cid <= 8819
}

// codeUnicode is the character of a composite font's code by its
// encoding, as PDFium's CPDF_CIDFont::GetUnicodeFromCharCode has it: the
// code of a Unicode-coded CMap, the character of its CID in the font's
// collection, or 0.
func (f *pdfFont) codeUnicode(code uint32) rune {
	switch {
	case f.enc.unicodeCoded():
		return rune(code)
	case f.enc.coding == codingCID:
		return cidUnicode(f.cs, code&0xffff)
	case f.enc.table != nil:
		return cidUnicode(f.cs, f.enc.cid(code, 2))
	}
	return 0
}

// fitsWidths reports whether f's glyphs are fitted to its widths as PDFium's
// CPDF_Font::GetCharPosList fits a substitute face's
// (ShouldApplyGlyphSpacingHeuristic): a composite font the file does not
// embed, written horizontally, whose name is not one of the standard
// fonts'.
func (f *pdfFont) fitsWidths(base string) bool {
	if f.embedded || f.vertical {
		return false
	}
	b := strings.ToLower(base)
	if i := strings.IndexByte(b, '+'); i == 6 {
		b = b[7:]
	}
	for _, p := range []string{"arial", "helvetica", "times", "courier", "symbol", "zapfdingbats"} {
		if strings.HasPrefix(b, p) {
			return false
		}
	}
	return true
}

// fit is trm for glyph g, w thousandths wide, of a font whose glyphs are
// fitted to its widths: a glyph narrower than its width by more than a
// unit moved right by half the difference, a wider one squeezed to it.
func (f *pdfFont) fit(g uint16, w float64, trm canvas.Matrix) canvas.Matrix {
	fw := math.Round(float64(f.face.Advance(g)) * 1000 / f.upem)
	w = math.Trunc(w)
	switch {
	case fw > 0 && w > fw+1:
		return trm.Mul(canvas.Matrix{1, 0, 0, 1, (w - fw) / 2000, 0})
	case fw > 0 && w > 0 && w < fw:
		return trm.Mul(canvas.Matrix{w / fw, 0, 0, 1, 0, 0})
	}
	return trm
}
