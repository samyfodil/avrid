package font

import (
	"errors"
	"strings"
	"sync"
)

// ParseProgram parses a font program as a PDF file embeds one (ISO
// 32000-1 §9.9): a TrueType or OpenType font that may lack the tables a
// PDF reader does not need (cmap, hhea, hmtx, maxp), or a bare CFF
// font, CID-keyed or not, as FreeType's FT_New_Memory_Face opens them for
// PDFium. It keeps b.
func ParseProgram(b []byte) (*Font, error) {
	if len(b) >= 4 && b[0] == 1 && b[2] >= 4 {
		return parseBareCFF(b)
	}
	f, err := parseFace(b, 0, maxFile, true)
	if err == nil {
		f.names = new(glyphNameTable)
	}
	return f, err
}

type glyphNameTable struct {
	once sync.Once
	m    map[string]uint16
}

func parseBareCFF(b []byte) (*Font, error) {
	if len(b) > maxFile {
		return nil, errors.New("font: file too big")
	}
	c, err := parseCFF(b, 1000)
	if err != nil {
		return nil, err
	}
	upem := int32(1000)
	if c.hasMatrix && c.topMatrix.scale >= 16 && c.topMatrix.scale <= 16384 {
		upem = c.topMatrix.scale
	}
	c.upem = upem
	return &Font{data: b, size: len(b), UnitsPerEm: float32(upem), cff: c, numGlyphs: c.numGlyphs(),
		planCache: new(planCache), names: new(glyphNameTable)}, nil
}

// NumGlyphs is the number of glyphs in f.
func (f *Font) NumGlyphs() int { return f.numGlyphs }

// CmapGlyph is the glyph of code in f's cmap subtable for platform pid
// and encoding eid, as FT_Get_Char_Index finds it once FT_Select_Charmap
// picked that subtable; ok is false if f has no such subtable in a
// format read here (0, 4, 6 or 12).
func (f *Font) CmapGlyph(pid, eid uint16, code uint32) (g uint16, ok bool) {
	c := f.cmapTable
	if len(c) < 4 {
		return 0, false
	}
	for i := range int(be.Uint16(c[2:])) {
		rec := 4 + 8*i
		if rec+8 > len(c) {
			break
		}
		if be.Uint16(c[rec:]) != pid || be.Uint16(c[rec+2:]) != eid {
			continue
		}
		off := int(be.Uint32(c[rec+4:]))
		if off < 0 || off+4 > len(c) {
			continue
		}
		if g, ok := cmapSubtable(c[off:], code); ok {
			return g, true
		}
	}
	return 0, false
}

// cmapSubtable looks code up in cmap subtable s.
func cmapSubtable(s []byte, code uint32) (uint16, bool) {
	switch be.Uint16(s) {
	case 0:
		if len(s) < 6+256 {
			return 0, false
		}
		if code < 256 {
			return uint16(s[6+code]), true
		}
		return 0, true
	case 4:
		if len(s) < 14 {
			return 0, false
		}
		segX2 := int(be.Uint16(s[6:]))
		if segX2%2 != 0 || 16+4*segX2 > len(s) {
			return 0, false
		}
		f := Font{cmap: s, cmapFormat: 4}
		if code > 0xffff {
			return 0, true
		}
		return f.lookup(rune(code)), true
	case 6:
		if len(s) < 10 {
			return 0, false
		}
		first, n := uint32(be.Uint16(s[6:])), uint32(be.Uint16(s[8:]))
		if 10+2*int(n) > len(s) {
			return 0, false
		}
		if code >= first && code-first < n {
			return be.Uint16(s[10+2*(code-first):]), true
		}
		return 0, true
	case 12:
		if len(s) < 16 || 16+12*uint64(be.Uint32(s[12:])) > uint64(len(s)) {
			return 0, false
		}
		f := Font{cmap: s, cmapFormat: 12}
		return f.lookup(rune(code)), true
	}
	return 0, false
}

// HasCmap is whether f has a cmap subtable for platform pid and encoding
// eid.
func (f *Font) HasCmap(pid, eid uint16) bool {
	_, ok := f.CmapGlyph(pid, eid, 0)
	return ok
}

// GlyphNamed is the glyph named name in f's post table or CFF charset,
// as FT_Get_Name_Index finds it, or 0. Only fonts ParseProgram parsed
// have their names read.
func (f *Font) GlyphNamed(name string) uint16 {
	t := f.names
	if t == nil {
		return 0
	}
	t.once.Do(func() { t.m = f.glyphNames() })
	return t.m[name]
}

// glyphNames maps f's glyph names to its glyphs, the first of a name.
func (f *Font) glyphNames() map[string]uint16 {
	m := map[string]uint16{}
	add := func(n string, g int) {
		if _, ok := m[n]; !ok && n != "" && g <= 0xffff {
			m[n] = uint16(g)
		}
	}
	if c := f.cff; c != nil {
		if c.isCID {
			return m
		}
		for g := 1; g < c.numGlyphs() && g < 1<<16; g++ {
			if sid, ok := c.glyphSID(g); ok {
				add(c.sidName(sid), g)
			}
		}
		return m
	}
	post := f.postTable()
	if len(post) < 32 {
		return m
	}
	switch be.Uint32(post) {
	case 0x10000:
		for g := range min(f.numGlyphs, 258) {
			add(macGlyphName(g), g)
		}
	case 0x20000:
		if len(post) < 34 {
			return m
		}
		n := int(be.Uint16(post[32:]))
		if 34+2*n > len(post) {
			return m
		}
		var extra []string
		p := 34 + 2*n
		for p < len(post) && len(extra) < 1<<16 {
			l := int(post[p])
			if p+1+l > len(post) {
				break
			}
			extra = append(extra, string(post[p+1:p+1+l]))
			p += 1 + l
		}
		for g := range n {
			i := int(be.Uint16(post[34+2*g:]))
			switch {
			case i < 258:
				add(macGlyphName(i), g)
			case i-258 < len(extra):
				add(extra[i-258], g)
			}
		}
	}
	return m
}

// postTable is f's post table, or nil.
func (f *Font) postTable() []byte {
	b, dir := f.data, 0
	if len(b) >= 16 && string(b[:4]) == "ttcf" {
		dir = int(be.Uint32(b[12+4*f.face:]))
	}
	if dir+12 > len(b) {
		return nil
	}
	for i := range int(be.Uint16(b[dir+4:])) {
		rec := dir + 12 + 16*i
		if rec+16 > len(b) {
			return nil
		}
		if string(b[rec:rec+4]) == "post" {
			off, n := be.Uint32(b[rec+8:]), be.Uint32(b[rec+12:])
			if uint64(off)+uint64(n) <= uint64(len(b)) {
				return b[off : off+n]
			}
		}
	}
	return nil
}

// CFF reports whether f's outlines are CFF, and CIDKeyed whether that
// CFF font is CID-keyed (its top dict has an ROS).
func (f *Font) CFF() bool      { return f.cff != nil }
func (f *Font) CIDKeyed() bool { return f.cff != nil && f.cff.isCID }

// CIDGlyph is the glyph of CID cid in a CID-keyed CFF font, through its
// charset, as FreeType's cff_charset_cid_to_gindex finds it, or 0.
func (f *Font) CIDGlyph(cid int) uint16 {
	c := f.cff
	if c == nil || cid < 0 || cid > 0xffff {
		return 0
	}
	c.cidOnce.Do(c.buildCIDs)
	if cid < len(c.cids) {
		return c.cids[cid]
	}
	return 0
}

// BuiltinGlyph is the glyph CFF font f's built-in encoding gives code
// c, and its name, as FreeType's cff_encoding_load reads the encoding
// for a PDF's font that names none; 0 if it gives none.
func (f *Font) BuiltinGlyph(code byte) (uint16, string) {
	c := f.cff
	if c == nil || c.isCID {
		return 0, ""
	}
	c.encOnce.Do(c.buildEncoding)
	g := c.enc[code]
	if g == 0 {
		return 0, ""
	}
	sid, _ := c.glyphSID(int(g))
	return g, c.sidName(sid)
}

// hasROS is whether the top dict has an ROS.
func (c *cffFont) hasROS() bool {
	r := cffDict{d: c.top}
	for {
		op, ok, err := r.next()
		if err != nil || !ok {
			return false
		}
		if op == dROS {
			return true
		}
		r.done()
	}
}

// topOffset is the operand of top dict operator op, or -1.
func (c *cffFont) topOffset(op int) int32 {
	r := cffDict{d: c.top}
	for {
		o, ok, err := r.next()
		if err != nil || !ok {
			return -1
		}
		if o == op {
			return r.i32()
		}
		r.done()
	}
}

// glyphSID is the string id (a CID, in a CID-keyed font) of glyph g in
// the charset (CFF §13), the ISOAdobe one if the font names none.
func (c *cffFont) glyphSID(g int) (int, bool) {
	c.sidOnce.Do(c.readCharset)
	if g == 0 {
		return 0, true
	}
	if c.sids == nil {
		return g, g <= 228
	}
	if g < len(c.sids) {
		return int(c.sids[g]), true
	}
	return 0, false
}

// readCharset reads the charset's string ids, in one pass.
func (c *cffFont) readCharset() {
	off := c.topOffset(dCharset)
	if off <= 0 {
		return
	}
	n := min(c.numGlyphs(), 1<<16)
	c.sids = make([]uint16, 1, n)
	if off <= 2 {
		return
	}
	d := c.at(off)
	if len(d) < 1 {
		return
	}
	switch d[0] {
	case 0:
		for g := 1; g < n && 1+2*g <= len(d); g++ {
			c.sids = append(c.sids, be.Uint16(d[1+2*(g-1):]))
		}
	case 1, 2:
		rl := 3 + int(d[0]) - 1
		for i := 1; i+rl <= len(d) && len(c.sids) < n; i += rl {
			first := int(be.Uint16(d[i:]))
			left := int(d[i+2])
			if rl == 4 {
				left = int(be.Uint16(d[i+2:]))
			}
			for k := 0; k <= left && len(c.sids) < n; k++ {
				c.sids = append(c.sids, uint16(first+k))
			}
		}
	}
}

func (c *cffFont) buildCIDs() {
	n := min(c.numGlyphs(), 1<<16)
	for g := n - 1; g >= 0; g-- {
		cid, ok := c.glyphSID(g)
		if !ok || cid < 0 || cid > 0xffff {
			continue
		}
		if cid >= len(c.cids) {
			c.cids = append(c.cids, make([]uint16, cid+1-len(c.cids))...)
		}
		c.cids[cid] = uint16(g)
	}
}

func (c *cffFont) buildEncoding() {
	bySID := map[int]uint16{}
	for g := min(c.numGlyphs(), 1<<16) - 1; g > 0; g-- {
		if s, ok := c.glyphSID(g); ok {
			bySID[s] = uint16(g)
		}
	}
	sidGlyph := func(sid int) uint16 { return bySID[sid] }
	off := c.topOffset(16)
	if off <= 1 {
		// The standard (or expert, read as standard) encoding: codes to
		// string ids, and those to glyphs by the charset.
		for code := 1; code < 256; code++ {
			if sid := int(cffStandardEncoding[code]); sid != 0 {
				c.enc[code] = sidGlyph(sid)
			}
		}
		return
	}
	d := c.at(off)
	if len(d) < 2 {
		return
	}
	p := 2
	switch d[0] & 0x7f {
	case 0:
		n := int(d[1])
		for i := 0; i < n && p < len(d); i++ {
			c.enc[d[p]] = uint16(i + 1)
			p++
		}
	case 1:
		g := 1
		for range int(d[1]) {
			if p+2 > len(d) {
				return
			}
			first, left := int(d[p]), int(d[p+1])
			for k := 0; k <= left && first+k < 256; k++ {
				c.enc[first+k] = uint16(g)
				g++
			}
			p += 2
		}
	default:
		return
	}
	if d[0]&0x80 != 0 && p < len(d) {
		n := int(d[p])
		p++
		for range n {
			if p+3 > len(d) {
				return
			}
			c.enc[d[p]] = sidGlyph(int(be.Uint16(d[p+1:])))
			p += 3
		}
	}
}

// sidName is string sid: a standard string (CFF Appendix A) or one of the
// font's String INDEX.
func (c *cffFont) sidName(sid int) string {
	if sid < numCFFStandard {
		return cffStandardString(sid)
	}
	if b, ok := c.strings.get(sid - numCFFStandard); ok {
		return string(b)
	}
	return ""
}

func macGlyphName(i int) string {
	macNamesOnce.Do(func() { macNames = strings.Fields(macNamesData) })
	if i < len(macNames) {
		return macNames[i]
	}
	return ""
}

func cffStandardString(i int) string {
	cffStdOnce.Do(func() { cffStd = strings.Fields(cffStandardData) })
	if i < len(cffStd) {
		return cffStd[i]
	}
	return ""
}

var (
	macNamesOnce, cffStdOnce sync.Once
	macNames, cffStd         []string
)

const numCFFStandard = 391

// macNamesData is the Macintosh order of the 258 standard glyph names of
// a post table (OpenType's post table, format 1).
const macNamesData = `.notdef .null nonmarkingreturn space exclam quotedbl numbersign dollar percent
ampersand quotesingle parenleft parenright asterisk plus comma hyphen period slash zero one two
three four five six seven eight nine colon semicolon less equal greater question at A B C D E F G
H I J K L M N O P Q R S T U V W X Y Z bracketleft backslash bracketright asciicircum underscore
grave a b c d e f g h i j k l m n o p q r s t u v w x y z braceleft bar braceright asciitilde
Adieresis Aring Ccedilla Eacute Ntilde Odieresis Udieresis aacute agrave acircumflex adieresis
atilde aring ccedilla eacute egrave ecircumflex edieresis iacute igrave icircumflex idieresis
ntilde oacute ograve ocircumflex odieresis otilde uacute ugrave ucircumflex udieresis dagger
degree cent sterling section bullet paragraph germandbls registered copyright trademark acute
dieresis notequal AE Oslash infinity plusminus lessequal greaterequal yen mu partialdiff
summation product pi integral ordfeminine ordmasculine Omega ae oslash questiondown exclamdown
logicalnot radical florin approxequal Delta guillemotleft guillemotright ellipsis
nonbreakingspace Agrave Atilde Otilde OE oe endash emdash quotedblleft quotedblright quoteleft
quoteright divide lozenge ydieresis Ydieresis fraction currency guilsinglleft guilsinglright fi
fl daggerdbl periodcentered quotesinglbase quotedblbase perthousand Acircumflex Ecircumflex
Aacute Edieresis Egrave Iacute Icircumflex Idieresis Igrave Oacute Ocircumflex apple Ograve
Uacute Ucircumflex Ugrave dotlessi circumflex tilde macron breve dotaccent ring cedilla
hungarumlaut ogonek caron Lslash lslash Scaron scaron Zcaron zcaron brokenbar Eth eth Yacute
yacute Thorn thorn minus multiply onesuperior twosuperior threesuperior onehalf onequarter
threequarters franc Gbreve gbreve Idotaccent Scedilla scedilla Cacute cacute Ccaron ccaron
dcroat`

// cffStandardData is the CFF standard strings, string ids 0 to 390 (CFF
// Appendix A).
const cffStandardData = `.notdef space exclam quotedbl numbersign dollar percent ampersand
quoteright parenleft parenright asterisk plus comma hyphen period slash zero one two three four
five six seven eight nine colon semicolon less equal greater question at A B C D E F G H I J K L M
N O P Q R S T U V W X Y Z bracketleft backslash bracketright asciicircum underscore quoteleft a b
c d e f g h i j k l m n o p q r s t u v w x y z braceleft bar braceright asciitilde exclamdown
cent sterling fraction yen florin section currency quotesingle quotedblleft guillemotleft
guilsinglleft guilsinglright fi fl endash dagger daggerdbl periodcentered paragraph bullet
quotesinglbase quotedblbase quotedblright guillemotright ellipsis perthousand questiondown grave
acute circumflex tilde macron breve dotaccent dieresis ring cedilla hungarumlaut ogonek caron
emdash AE ordfeminine Lslash Oslash OE ordmasculine ae dotlessi lslash oslash oe germandbls
onesuperior logicalnot mu trademark Eth onehalf plusminus Thorn onequarter divide brokenbar
degree thorn threequarters twosuperior registered minus eth multiply threesuperior copyright
Aacute Acircumflex Adieresis Agrave Aring Atilde Ccedilla Eacute Ecircumflex Edieresis Egrave
Iacute Icircumflex Idieresis Igrave Ntilde Oacute Ocircumflex Odieresis Ograve Otilde Scaron
Uacute Ucircumflex Udieresis Ugrave Yacute Ydieresis Zcaron aacute acircumflex adieresis agrave
aring atilde ccedilla eacute ecircumflex edieresis egrave iacute icircumflex idieresis igrave
ntilde oacute ocircumflex odieresis ograve otilde scaron uacute ucircumflex udieresis ugrave
yacute ydieresis zcaron exclamsmall Hungarumlautsmall dollaroldstyle dollarsuperior
ampersandsmall Acutesmall parenleftsuperior parenrightsuperior twodotenleader onedotenleader
zerooldstyle oneoldstyle twooldstyle threeoldstyle fouroldstyle fiveoldstyle sixoldstyle
sevenoldstyle eightoldstyle nineoldstyle commasuperior threequartersemdash periodsuperior
questionsmall asuperior bsuperior centsuperior dsuperior esuperior isuperior lsuperior msuperior
nsuperior osuperior rsuperior ssuperior tsuperior ff ffi ffl parenleftinferior
parenrightinferior Circumflexsmall hyphensuperior Gravesmall Asmall Bsmall Csmall Dsmall Esmall
Fsmall Gsmall Hsmall Ismall Jsmall Ksmall Lsmall Msmall Nsmall Osmall Psmall Qsmall Rsmall Ssmall
Tsmall Usmall Vsmall Wsmall Xsmall Ysmall Zsmall colonmonetary onefitted rupiah Tildesmall
exclamdownsmall centoldstyle Lslashsmall Scaronsmall Zcaronsmall Dieresissmall Brevesmall
Caronsmall Dotaccentsmall Macronsmall figuredash hypheninferior Ogoneksmall Ringsmall
Cedillasmall questiondownsmall oneeighth threeeighths fiveeighths seveneighths onethird
twothirds zerosuperior foursuperior fivesuperior sixsuperior sevensuperior eightsuperior
ninesuperior zeroinferior oneinferior twoinferior threeinferior fourinferior fiveinferior
sixinferior seveninferior eightinferior nineinferior centinferior dollarinferior periodinferior
commainferior Agravesmall Aacutesmall Acircumflexsmall Atildesmall Adieresissmall Aringsmall
AEsmall Ccedillasmall Egravesmall Eacutesmall Ecircumflexsmall Edieresissmall Igravesmall
Iacutesmall Icircumflexsmall Idieresissmall Ethsmall Ntildesmall Ogravesmall Oacutesmall
Ocircumflexsmall Otildesmall Odieresissmall OEsmall Oslashsmall Ugravesmall Uacutesmall
Ucircumflexsmall Udieresissmall Yacutesmall Thornsmall Ydieresissmall 001.000 001.001 001.002
001.003 Black Bold Book Light Medium Regular Roman Semibold`
