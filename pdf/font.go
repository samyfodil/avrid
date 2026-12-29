package pdf

import (
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/font"
)

// A pdfFont is a font of a page's resources, as its text is drawn in:
// the face its glyphs come from, how a string's codes pick them, and
// their widths.
type pdfFont struct {
	face      *font.Font
	upem      float64
	composite bool // a Type0 font, two-byte codes (Identity-H/V)
	vertical  bool
	type3     *type3
	// Simple fonts: each code's glyph and width, in thousandths of the
	// text space unit.
	glyph [256]uint16
	width [256]float64
	// Composite fonts: CIDs to glyphs, and widths.
	cidToGID []byte
	cidWidth map[int]float64
	dw       float64
	// embedded is set when the face is the file's own program.
	embedded bool
}

type type3 struct {
	matrix [6]float64
	procs  map[byte]*Stream
	res    Dict
}

// standardFace is the built-in face that stands in for a font of base
// name base that the file does not embed, as PDFium's CFX_FontMapper
// substitutes the standard 14 and other common fonts: Liberation's,
// metric-compatible with Helvetica (Arial), Times and Courier.
func standardFace(fc *font.Cache, base string, flags int) *font.Font {
	b := strings.ToLower(base)
	if i := strings.IndexByte(b, '+'); i == 6 {
		b = b[7:]
	}
	fam := font.FamilySans
	switch {
	case strings.Contains(b, "courier"), strings.Contains(b, "mono"), flags&1 != 0:
		fam = font.FamilyMono
	case strings.Contains(b, "times"), strings.Contains(b, "serif") && !strings.Contains(b, "sans"), strings.Contains(b, "georgia"),
		strings.Contains(b, "garamond"), strings.Contains(b, "roman"), strings.Contains(b, "cambria"), strings.Contains(b, "book"),
		flags&2 != 0 && !strings.Contains(b, "arial") && !strings.Contains(b, "helvetica"):
		fam = font.FamilySerif
	}
	style := 0
	if strings.Contains(b, "bold") || strings.Contains(b, "black") || strings.Contains(b, "heavy") || strings.Contains(b, "semibold") ||
		flags&(1<<18) != 0 {
		style |= font.Bold
	}
	if strings.Contains(b, "italic") || strings.Contains(b, "oblique") || flags&(1<<6) != 0 {
		style |= font.Italic
	}
	return fc.Face(fam*4 + style)
}

// glyphRune is the character glyph name n stands for.
func glyphRune(n string) rune {
	if r, ok := glyphUnicode[n]; ok {
		return r
	}
	if i := strings.IndexByte(n, '.'); i > 0 {
		n = n[:i]
		if r, ok := glyphUnicode[n]; ok {
			return r
		}
	}
	if strings.HasPrefix(n, "uni") && len(n) >= 7 {
		if v, err := strconv.ParseUint(n[3:7], 16, 32); err == nil {
			return rune(v)
		}
	}
	if strings.HasPrefix(n, "u") && len(n) >= 5 && len(n) <= 7 {
		if v, err := strconv.ParseUint(n[1:], 16, 32); err == nil {
			return rune(v)
		}
	}
	if len(n) == 1 {
		return rune(n[0])
	}
	return 0
}

// loadFont reads font dictionary fd.
func (d *Document) loadFont(fd Dict, fc *font.Cache) *pdfFont {
	sub, _ := d.resolve(fd["Subtype"]).(Name)
	base, _ := d.resolve(fd["BaseFont"]).(Name)
	f := &pdfFont{dw: 1000}
	if sub == "Type0" {
		return d.loadComposite(fd, f, fc, string(base))
	}
	desc, _ := d.resolve(fd["FontDescriptor"]).(Dict)
	flags, _ := num(d.resolve(desc["Flags"]))
	if sub == "Type3" {
		f.type3 = &type3{matrix: [6]float64{0.001, 0, 0, 0.001, 0, 0}, procs: map[byte]*Stream{}}
		if m := d.nums(fd["FontMatrix"]); len(m) == 6 {
			copy(f.type3.matrix[:], m)
		}
		f.type3.res, _ = d.resolve(fd["Resources"]).(Dict)
	} else {
		f.face, f.embedded = d.embeddedFace(desc)
		if f.face == nil {
			f.face = standardFace(fc, string(base), int(flags))
		}
		f.upem = float64(f.face.UnitsPerEm)
	}
	// The encoding: a base encoding and its Differences (§9.6.5), the
	// font's own (Standard for the standard fonts) where none is named.
	var names [256]string
	enc := d.resolve(fd["Encoding"])
	baseEnc := &standardEncoding
	symbolic := int(flags)&4 != 0
	if sub == "TrueType" && !symbolic {
		baseEnc = &winAnsiEncoding
	}
	pick := func(n Name) {
		switch n {
		case "WinAnsiEncoding":
			baseEnc = &winAnsiEncoding
		case "MacRomanEncoding":
			baseEnc = &macRomanEncoding
		case "StandardEncoding":
			baseEnc = &standardEncoding
		}
	}
	if n, ok := enc.(Name); ok {
		pick(n)
	}
	encDict, _ := enc.(Dict)
	if n, ok := d.resolve(encDict["BaseEncoding"]).(Name); ok {
		pick(n)
	}
	names = *baseEnc
	if diffs, ok := d.resolve(encDict["Differences"]).(Array); ok {
		code := 0
		for _, o := range diffs {
			switch v := d.resolve(o).(type) {
			case int64:
				code = int(v)
			case float64:
				code = int(v)
			case Name:
				if code >= 0 && code < 256 {
					names[code] = string(v)
				}
				code++
			}
		}
	}
	if f.type3 != nil {
		if procs, ok := d.resolve(fd["CharProcs"]).(Dict); ok {
			for c := range 256 {
				if s, ok := d.resolve(procs[Name(names[c])]).(*Stream); ok {
					f.type3.procs[byte(c)] = s
				}
			}
		}
	} else {
		for c := range 256 {
			f.glyph[c] = f.glyphOf(byte(c), names[c], symbolic)
		}
	}
	// Widths, else the face's advances.
	first, _ := num(d.resolve(fd["FirstChar"]))
	ws, hasWidths := d.resolve(fd["Widths"]).(Array)
	missing, _ := num(d.resolve(desc["MissingWidth"]))
	for c := range 256 {
		switch {
		case hasWidths && c >= int(first) && c-int(first) < len(ws):
			f.width[c], _ = num(d.resolve(ws[c-int(first)]))
		case hasWidths || f.face == nil:
			f.width[c] = missing
		default:
			f.width[c] = float64(f.face.Advance(f.glyph[c])) * 1000 / f.upem
		}
	}
	return f
}

// glyphOf is the glyph of code c, named name by the encoding.
func (f *pdfFont) glyphOf(c byte, name string, symbolic bool) uint16 {
	if r := glyphRune(name); r != 0 {
		if g := f.face.Index(r); g != 0 {
			return g
		}
	}
	if f.embedded {
		// A symbolic TrueType font's (3, 0) cmap maps 0xF000 and the code
		// (§9.6.6.4).
		if g := f.face.Index(0xF000 + rune(c)); g != 0 {
			return g
		}
		if g := f.face.Index(rune(c)); g != 0 {
			return g
		}
	}
	return 0
}

// embeddedFace parses the font program descriptor desc embeds, that
// avrid's font package reads.
func (d *Document) embeddedFace(desc Dict) (*font.Font, bool) {
	for _, k := range []Name{"FontFile2", "FontFile3"} {
		s, ok := d.resolve(desc[k]).(*Stream)
		if !ok {
			continue
		}
		b, err := d.decode(s)
		if err != nil {
			continue
		}
		if f, err := font.Parse(b); err == nil {
			return f, true
		}
	}
	return nil, false
}

// loadComposite reads a Type0 font (§9.7) whose encoding is Identity-H
// or Identity-V: two-byte codes that are CIDs.
func (d *Document) loadComposite(fd Dict, f *pdfFont, fc *font.Cache, base string) *pdfFont {
	f.composite = true
	if e, _ := d.resolve(fd["Encoding"]).(Name); e == "Identity-V" {
		f.vertical = true
	}
	descs, _ := d.resolve(fd["DescendantFonts"]).(Array)
	var cid Dict
	if len(descs) > 0 {
		cid, _ = d.resolve(descs[0]).(Dict)
	}
	desc, _ := d.resolve(cid["FontDescriptor"]).(Dict)
	flags, _ := num(d.resolve(desc["Flags"]))
	f.face, f.embedded = d.embeddedFace(desc)
	if f.face == nil {
		f.face = standardFace(fc, base, int(flags))
	}
	f.upem = float64(f.face.UnitsPerEm)
	switch m := d.resolve(cid["CIDToGIDMap"]).(type) {
	case *Stream:
		f.cidToGID, _ = d.decode(m)
	}
	if v, ok := num(d.resolve(cid["DW"])); ok {
		f.dw = v
	}
	f.cidWidth = map[int]float64{}
	w, _ := d.resolve(cid["W"]).(Array)
	for i := 0; i < len(w); {
		c0, ok := num(d.resolve(w[i]))
		if !ok || i+1 >= len(w) {
			break
		}
		if a, ok := d.resolve(w[i+1]).(Array); ok {
			for k, x := range a {
				if v, ok := num(d.resolve(x)); ok && len(f.cidWidth) < 1<<16 {
					f.cidWidth[int(c0)+k] = v
				}
			}
			i += 2
			continue
		}
		if i+2 >= len(w) {
			break
		}
		c1, _ := num(d.resolve(w[i+1]))
		v, _ := num(d.resolve(w[i+2]))
		for c := int(c0); c <= int(c1) && c-int(c0) < 1<<16; c++ {
			f.cidWidth[c] = v
		}
		i += 3
	}
	return f
}

// cidGlyph is the glyph of CID c.
func (f *pdfFont) cidGlyph(c int) uint16 {
	if f.cidToGID != nil {
		if 2*c+1 < len(f.cidToGID) {
			return uint16(f.cidToGID[2*c])<<8 | uint16(f.cidToGID[2*c+1])
		}
		return 0
	}
	if !f.embedded {
		return f.face.Index(rune(c))
	}
	return uint16(c)
}
