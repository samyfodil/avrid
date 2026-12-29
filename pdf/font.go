package pdf

import (
	"strconv"
	"strings"
	"sync"

	"github.com/samyfodil/avrid/font"
)

// A pdfFont is a font of a page's resources, as its text is drawn in:
// the face its glyphs come from, how a string's codes pick them, and
// their widths.
type pdfFont struct {
	face      *font.Font
	t1        *type1Font // an embedded Type 1 program, in place of face
	upem      float64
	composite bool // a Type0 font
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
	// enc is a composite font's encoding CMap, toUnicode the font's
	// ToUnicode CMap or nil, and uni a simple font's codes' characters
	// by their glyph names.
	enc       *cmap
	toUnicode *cmap
	uni       [256]rune
	// ascent and descent bound its glyphs' boxes, in thousandths.
	ascent, descent float64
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
	case strings.Contains(b, "times"), strings.Contains(b, "serif") && !strings.Contains(b, "sans"), strings.Contains(b, "georgia"), strings.HasPrefix(b, "symbol"),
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
	fl, _ := num(d.resolve(desc["Flags"]))
	flags := int(fl)
	if sub == "Type3" {
		f.type3 = &type3{matrix: [6]float64{0.001, 0, 0, 0.001, 0, 0}, procs: map[byte]*Stream{}}
		if m := d.nums(fd["FontMatrix"]); len(m) == 6 {
			copy(f.type3.matrix[:], m)
		}
		f.type3.res, _ = d.resolve(fd["Resources"]).(Dict)
	} else {
		d.embeddedFace(desc, f)
		if f.face == nil && f.t1 == nil {
			f.face = standardFace(fc, string(base), flags)
		}
		f.upem = 1000
		if f.face != nil {
			f.upem = float64(f.face.UnitsPerEm)
		}
	}
	trueType := sub == "TrueType" && f.t1 == nil && (f.face == nil || !f.face.CFF())
	names, baseEnc := d.encoding(fd, f.embedded, trueType)
	d.fontText(f, fd, desc)
	for c := range 256 {
		n := names[c]
		if n == "" && f.t1 != nil {
			n = f.t1.enc[c]
		}
		if n == "" && f.embedded && f.face != nil && f.face.CFF() && !f.face.CIDKeyed() {
			_, n = f.face.BuiltinGlyph(byte(c))
		}
		f.uni[c] = glyphRune(n)
		// A Differences name with no character, .notdef say, leaves the
		// code the base encoding's character, as Chrome's text has it.
		if f.uni[c] == 0 && baseEnc != nil {
			f.uni[c] = glyphRune(baseEnc[c])
		}
	}
	switch {
	case f.type3 != nil:
		if procs, ok := d.resolve(fd["CharProcs"]).(Dict); ok {
			for c := range 256 {
				if s, ok := d.resolve(procs[Name(names[c])]).(*Stream); ok {
					f.type3.procs[byte(c)] = s
				}
			}
		}
	case !f.embedded:
		if baseEnc == nil {
			for c, n := range standardEncoding {
				if names[c] == "" {
					names[c] = n
				}
			}
		}
		for c := range 256 {
			f.glyph[c] = f.substituteGlyph(names[c])
		}
	case trueType:
		f.trueTypeGlyphs(&names, baseEnc, flags, fd)
	default:
		f.type1Glyphs(&names, flags)
	}
	// Widths, else the program's advances.
	first, _ := num(d.resolve(fd["FirstChar"]))
	ws, hasWidths := d.resolve(fd["Widths"]).(Array)
	missing, _ := num(d.resolve(desc["MissingWidth"]))
	for c := range 256 {
		switch {
		case hasWidths && c >= int(first) && c-int(first) < len(ws):
			f.width[c], _ = num(d.resolve(ws[c-int(first)]))
		case hasWidths || f.type3 != nil:
			f.width[c] = missing
		case f.t1 != nil:
			f.width[c] = f.t1.advance(f.glyph[c])
		default:
			f.width[c] = float64(f.face.Advance(f.glyph[c])) * 1000 / f.upem
		}
	}
	return f
}

// encoding is the glyph names of a simple font's codes, its base
// encoding's and its Differences' (§9.6.5), and the base encoding, nil
// for the font program's own, as PDFium's CPDF_SimpleFont::
// LoadPDFEncoding settles them.
func (d *Document) encoding(fd Dict, embedded, trueType bool) ([256]string, *[256]string) {
	var baseEnc *[256]string
	desc, _ := d.resolve(fd["FontDescriptor"]).(Dict)
	flags, _ := num(d.resolve(desc["Flags"]))
	symbolic := int(flags)&4 != 0
	if !embedded {
		baseEnc = &standardEncoding
		if trueType && !symbolic {
			baseEnc = &winAnsiEncoding
		}
	}
	pick := func(n Name) {
		switch n {
		case "WinAnsiEncoding", "MacExpertEncoding":
			baseEnc = &winAnsiEncoding
		case "MacRomanEncoding":
			baseEnc = &macRomanEncoding
		case "StandardEncoding":
			baseEnc = &standardEncoding
		}
	}
	// PDFium's CPDF_Type1Font keeps the Symbol font's own encoding,
	// whatever the file names.
	base, _ := d.resolve(fd["BaseFont"]).(Name)
	symbolFont := !embedded && strings.HasPrefix(string(base), "Symbol")
	if symbolFont {
		baseEnc = &symbolEncoding
	}
	enc := d.resolve(fd["Encoding"])
	if n, ok := enc.(Name); ok && !symbolFont {
		pick(n)
	}
	var names [256]string
	encDict, isDict := enc.(Dict)
	if isDict {
		if n, ok := d.resolve(encDict["BaseEncoding"]).(Name); ok && !symbolFont {
			pick(n)
		}
		if baseEnc == nil && trueType {
			baseEnc = &standardEncoding
		}
	}
	if baseEnc != nil {
		names = *baseEnc
	}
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
	return names, baseEnc
}

// substituteGlyph is the glyph of the character glyph name n stands
// for, in a built-in face.
func (f *pdfFont) substituteGlyph(n string) uint16 {
	if r := glyphRune(n); r != 0 {
		return f.face.Index(r)
	}
	return 0
}

// cmapPrefixes are where a symbolic TrueType font's (3, 0) subtable puts
// a code (§9.6.6.4).
var cmapPrefixes = [4]uint32{0, 0xf000, 0xf100, 0xf200}

// trueTypeGlyphs picks an embedded TrueType program's glyphs for the
// codes of names, as PDFium's CPDF_TrueTypeFont::LoadGlyphMap does.
func (f *pdfFont) trueTypeGlyphs(names *[256]string, baseEnc *[256]string, flags int, fd Dict) {
	face := f.face
	symbolic, nonSymbolic := flags&4 != 0, flags&32 != 0
	hasCmap := face.HasCmap(3, 1) || face.HasCmap(1, 0) || face.HasCmap(3, 0) || face.Index('A') != 0 || face.HasCmap(0, 3)
	if !symbolic && (baseEnc == &winAnsiEncoding || baseEnc == &macRomanEncoding) && hasCmap {
		win, mac := face.HasCmap(3, 1), face.HasCmap(1, 0)
		switch {
		case baseEnc == &winAnsiEncoding && !win && mac:
			baseEnc = &macRomanEncoding
		case baseEnc == &macRomanEncoding && !mac && win:
			baseEnc = &winAnsiEncoding
		}
	}
	differs := baseEnc == nil || *names != *baseEnc
	if (baseEnc == &winAnsiEncoding || baseEnc == &macRomanEncoding) && !differs || nonSymbolic {
		if !hasCmap && face.GlyphNamed(".notdef") == 0 && face.GlyphNamed("A") == 0 {
			// No cmap and no names: the codes from FirstChar are glyphs
			// from 3 on.
			first, _ := num(fd["FirstChar"])
			if first < 0 || first > 255 {
				return
			}
			for c := int(first); c < 256; c++ {
				f.glyph[c] = uint16(c - int(first) + 3)
			}
			return
		}
		var pid, eid uint16
		msUnicode, macRoman, msSymbol := face.HasCmap(3, 1), false, false
		switch {
		case msUnicode:
			pid, eid = 3, 1
		case nonSymbolic:
			if macRoman = face.HasCmap(1, 0); !macRoman {
				msSymbol = face.HasCmap(3, 0)
			}
		default:
			if msSymbol = face.HasCmap(3, 0); !msSymbol {
				macRoman = face.HasCmap(1, 0)
			}
		}
		switch {
		case macRoman:
			pid, eid = 1, 0
		case msSymbol:
			pid, eid = 3, 0
		}
		cur := func(c uint32) uint16 {
			if pid == 0 {
				return face.Index(rune(c))
			}
			g, _ := face.CmapGlyph(pid, eid, c)
			return g
		}
		for c := range 256 {
			name := names[c]
			if name == "" {
				f.glyph[c] = cur(uint32(c))
				continue
			}
			var g uint16
			r := glyphRune(name)
			switch {
			case msSymbol:
				for _, p := range cmapPrefixes {
					if g, _ = face.CmapGlyph(3, 0, p+uint32(c)); g != 0 {
						break
					}
				}
			case r != 0 && msUnicode:
				g, _ = face.CmapGlyph(3, 1, uint32(r))
			case r != 0 && macRoman:
				if mc := macRomanCode(r); mc != 0 {
					g, _ = face.CmapGlyph(1, 0, uint32(mc))
				} else {
					g = face.GlyphNamed(name)
				}
			}
			if g == 0 {
				if name == ".notdef" {
					g = cur(' ')
				} else {
					g = face.GlyphNamed(name)
				}
			}
			f.glyph[c] = g
		}
		return
	}
	if face.HasCmap(3, 0) {
		found := false
		for c := range 256 {
			for _, p := range cmapPrefixes {
				if g, _ := face.CmapGlyph(3, 0, p+uint32(c)); g != 0 {
					f.glyph[c], found = g, true
					break
				}
			}
		}
		if found {
			return
		}
	}
	if face.HasCmap(1, 0) {
		for c := range 256 {
			f.glyph[c], _ = face.CmapGlyph(1, 0, uint32(c))
		}
		return
	}
	for c := range 256 {
		if r := glyphRune(names[c]); r != 0 {
			f.glyph[c] = face.Index(r)
		} else if !hasCmap {
			f.glyph[c] = uint16(c)
		}
	}
}

var (
	macRomanOnce sync.Once
	macRomanRev  map[rune]byte
)

// macRomanCode is the MacRomanEncoding code of r, or 0.
func macRomanCode(r rune) byte {
	macRomanOnce.Do(func() {
		macRomanRev = map[rune]byte{}
		for c, n := range macRomanEncoding {
			if u := glyphRune(n); u != 0 {
				macRomanRev[u] = byte(c)
			}
		}
	})
	return macRomanRev[r]
}

// type1Glyphs picks an embedded Type 1, CFF or OpenType program's glyphs
// for the codes of names, as PDFium's CPDF_Type1Font::LoadGlyphMap does:
// by name, codes the PDF names none for by the program's own encoding.
func (f *pdfFont) type1Glyphs(names *[256]string, flags int) {
	symbolic := flags&4 != 0
	for c := range 256 {
		name := names[c]
		if name == "" {
			f.glyph[c] = f.builtinGlyph(byte(c))
			continue
		}
		g := f.namedGlyph(name)
		if g == 0 && !symbolic && name != ".notdef" && name != "space" {
			if r := glyphRune(name); r != 0 && f.face != nil {
				g = f.face.Index(r)
			}
			if g == 0 && f.t1 != nil {
				g = f.t1.unicodeGlyph(glyphRune(name))
			}
			if g == 0 {
				g = f.builtinGlyph(byte(c))
			}
		}
		f.glyph[c] = g
	}
}

// namedGlyph is the program's glyph named name, or 0.
func (f *pdfFont) namedGlyph(name string) uint16 {
	if f.t1 != nil {
		g, _ := f.t1.glyphs[name]
		return g
	}
	return f.face.GlyphNamed(name)
}

// builtinGlyph is the glyph the program's own encoding gives code c.
func (f *pdfFont) builtinGlyph(c byte) uint16 {
	if f.t1 != nil {
		if n := f.t1.enc[c]; n != "" {
			return f.t1.glyphs[n]
		}
		return 0
	}
	if f.face.CFF() && !f.face.CIDKeyed() {
		if g, _ := f.face.BuiltinGlyph(c); g != 0 {
			return g
		}
	}
	for _, p := range cmapPrefixes {
		if g, ok := f.face.CmapGlyph(3, 0, p+uint32(c)); g != 0 || !ok {
			if g != 0 {
				return g
			}
			break
		}
	}
	if g, ok := f.face.CmapGlyph(1, 0, uint32(c)); ok {
		return g
	}
	return f.face.Index(rune(c))
}

// embeddedFace reads the font program descriptor desc embeds into f.
func (d *Document) embeddedFace(desc Dict, f *pdfFont) {
	if s, ok := d.resolve(desc["FontFile"]).(*Stream); ok {
		if b, err := d.decode(s); err == nil {
			n1, _ := num(d.resolve(s.Dict["Length1"]))
			if t, err := parseType1(b, int(n1)); err == nil {
				f.t1, f.embedded = t, true
				return
			}
		}
	}
	for _, k := range []Name{"FontFile2", "FontFile3"} {
		s, ok := d.resolve(desc[k]).(*Stream)
		if !ok {
			continue
		}
		b, err := d.decode(s)
		if err != nil {
			continue
		}
		if face, err := font.ParseProgram(b); err == nil {
			f.face, f.embedded = face, true
			return
		}
	}
}

// fontText reads what f's text is found by: its ToUnicode CMap, and the
// ascent and descent of its glyphs' boxes, the descriptor's, else the
// face's, as PDFium's CPDF_Font::GetTypeAscent gives them.
func (d *Document) fontText(f *pdfFont, fd, desc Dict) {
	f.toUnicode = d.loadCMap(fd["ToUnicode"], 0)
	if f.toUnicode != nil && len(f.toUnicode.uni) == 0 && !f.toUnicode.utf16 {
		f.toUnicode = nil
	}
	f.ascent, f.descent = 800, -200
	if f.face != nil && f.face.Ascent != 0 {
		f.ascent, f.descent = float64(f.face.Ascent)*1000/f.upem, float64(f.face.Descent)*1000/f.upem
	}
	if a, ok := num(d.resolve(desc["Ascent"])); ok && a != 0 {
		f.ascent = a
	}
	if v, ok := num(d.resolve(desc["Descent"])); ok && v != 0 {
		f.descent = v
	}
}

// loadComposite reads a Type0 font (§9.7): its encoding CMap, predefined
// or embedded, and its CIDFont.
func (d *Document) loadComposite(fd Dict, f *pdfFont, fc *font.Cache, base string) *pdfFont {
	f.composite = true
	f.enc = d.loadCMap(fd["Encoding"], 0)
	if f.enc == nil {
		f.enc = predefinedCMap("Identity-H")
	}
	f.vertical = f.enc.vertical
	descs, _ := d.resolve(fd["DescendantFonts"]).(Array)
	var cid Dict
	if len(descs) > 0 {
		cid, _ = d.resolve(descs[0]).(Dict)
	}
	desc, _ := d.resolve(cid["FontDescriptor"]).(Dict)
	defer d.fontText(f, fd, desc)
	flags, _ := num(d.resolve(desc["Flags"]))
	d.embeddedFace(desc, f)
	if f.t1 != nil {
		f.t1, f.embedded = nil, false
	}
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

// codeGlyph is the glyph and width of a composite font's code of n
// bytes: through its CID, or, for a Unicode-coded CMap, the font's
// Unicode cmap, as PDFium's CPDF_CIDFont::GlyphFromCharCode finds it;
// for a font the file does not embed, the character its ToUnicode
// gives.
func (f *pdfFont) codeGlyph(code uint32, n int) (uint16, float64) {
	cid := int(f.enc.cid(code, n))
	w := f.dw
	if v, ok := f.cidWidth[cid]; ok {
		w = v
	}
	if f.enc.utf16 && f.face != nil && f.cidToGID == nil {
		if g := f.face.Index(rune(code)); g != 0 {
			return g, w
		}
	}
	if !f.embedded && f.toUnicode != nil {
		if t, ok := f.toUnicode.unicode(nil, code); ok && len(t) > 0 {
			return f.face.Index(t[0]), w
		}
	}
	return f.cidGlyph(cid), w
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
	if f.face.CIDKeyed() {
		return f.face.CIDGlyph(c)
	}
	return uint16(c)
}
