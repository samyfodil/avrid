// Package font reads TrueType and OpenType (glyf or CFF) fonts and
// rasterizes glyphs into an 8-bit coverage cache kept in its own linear
// memory.
package font

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/samyfodil/avrid/pagemem"
)

var be = binary.BigEndian

// Font is a parsed TrueType or OpenType font. Coordinates are in font
// units, y up.
type Font struct {
	UnitsPerEm      float32
	Ascent, Descent float32 // hhea; Descent is negative
	LineGap         float32
	XHeight         float32 // OS/2 sxHeight, or the top of x; 0 if unknown
	CapHeight       float32 // OS/2 sCapHeight, or the top of H
	// UnderlineThickness is post underlineThickness, or 0.
	UnderlineThickness float32
	AvgWidth           float32 // OS/2 xAvgCharWidth, or 0
	// TypoAscent and TypoDescent are OS/2 sTypoAscender and, positive,
	// sTypoDescender; 0 if unknown.
	TypoAscent, TypoDescent float32
	MaxAdvance              float32 // hhea advanceWidthMax
	BBoxWidth               float32 // head xMax - xMin
	numHMetrics             int
	numGlyphs               int
	hmtx, loca, glyf        []byte
	locaLong                bool
	cmap                    []byte
	uvs                     []byte // the cmap's format 14 subtable, of variation sequences
	math                    []byte // the MATH table
	cblc, cbdt              []byte // color bitmaps (see bitmap)
	sbix                    []byte // Apple's color bitmaps (see sbixBitmap)
	morx, feat              []byte // Apple's substitutions (see applyMorx)
	colr, cpal              []byte // layered color glyphs (see colrLayers)
	data                    []byte // the font file its tables are slices of: the file, or what a web font unpacked to
	face                    int    // its index in data, a collection's
	size                    int    // the bytes it keeps, data's
	cmapFormat              uint16
	cmapTable               []byte          // the whole cmap table (see CmapGlyph)
	names                   *glyphNameTable // of a PDF's font program, else nil
	ascii                   [128]uint16     // Index of the ASCII runes
	kern                    map[uint32]int16
	pairs                   []pairSub // GPOS kern subtables
	gposKern                bool      // GPOS has a kern feature, used in place of kern
	autohint                *autohintFace
	tt                      *ttFace  // glyf hinting programs
	cff                     *cffFont // CFF outlines, in place of glyf's
	gsub, gpos              layoutTable
	gdef                    gdef
	planCache               *planCache
	vary                    *varFont
	// coords is the normalized 2.14 location of a variable font's
	// instance (see Vary), nil for the font as parsed.
	coords []int16
	// hintNormal is set where Chrome hints the face fully, for LCD text,
	// which runs its TrueType instructions in place of the autohinter.
	hintNormal bool
}

type Point struct{ X, Y float32 }

// Seg is a line from P0 to P1, a quadratic curve through control C, or a
// cubic curve through controls C and C2.
type Seg struct {
	Quad, Cubic   bool
	P0, C, C2, P1 Point
}

// maxFile bounds the font files Parse takes, and maxMapped the system
// font files mapped rather than copied: Apple Color Emoji is 190 MB.
const (
	maxFile   = 32 << 20
	maxMapped = 1 << 30
)

// Parse parses a TrueType or OpenType font, the first face of a
// collection, or a WOFF or WOFF2 file holding one. It keeps b.
func Parse(b []byte) (*Font, error) { return ParseFace(b, 0) }

// ParseFace is Parse for face i of a TrueType or OpenType collection; a
// single font has only face 0.
func ParseFace(b []byte, i int) (*Font, error) { return parseFace(b, i, maxFile, false) }

// parseFace is ParseFace for a file of up to limit bytes. A lenient parse
// takes a font without the cmap, hhea, hmtx or maxp tables, as fonts
// embedded in PDF files may be (see ParseProgram).
func parseFace(b []byte, i, limit int, lenient bool) (*Font, error) {
	if unpack := webFont(b); unpack != nil {
		var err error
		if b, err = unpack(b); err != nil {
			return nil, err
		}
	}
	size := len(b)
	if len(b) < 12 {
		return nil, errors.New("font: too short")
	}
	if len(b) > limit {
		return nil, errors.New("font: file too big")
	}
	dir := 0
	if string(b[:4]) == "ttcf" {
		if i < 0 || uint64(i) >= uint64(be.Uint32(b[8:])) || 16+4*i > len(b) {
			return nil, errors.New("font: no such face in the collection")
		}
		dir = int(be.Uint32(b[12+4*i:]))
		if dir > len(b)-12 {
			return nil, errors.New("font: truncated collection")
		}
	} else if i != 0 {
		return nil, errors.New("font: not a collection")
	}
	tables := map[string][]byte{}
	n := int(be.Uint16(b[dir+4:]))
	for i := range n {
		rec := dir + 12 + 16*i
		if rec+16 > len(b) {
			return nil, errors.New("font: truncated table directory")
		}
		tag := string(b[rec : rec+4])
		off, ln := be.Uint32(b[rec+8:]), be.Uint32(b[rec+12:])
		if uint64(off)+uint64(ln) > uint64(len(b)) {
			return nil, fmt.Errorf("font: table %q out of range", tag)
		}
		tables[tag] = b[off : off+ln]
	}
	required := []string{"head", "hhea", "hmtx", "maxp", "cmap"}
	if lenient {
		required = required[:1]
	}
	for _, t := range required {
		if tables[t] == nil {
			return nil, fmt.Errorf("font: missing %q table", t)
		}
	}
	glyf := tables["glyf"] != nil && tables["loca"] != nil
	bitmaps := len(tables["CBLC"]) >= 8 && tables["CBDT"] != nil
	sbix := len(tables["sbix"]) >= 8
	if !glyf && tables["CFF2"] == nil && tables["CFF "] == nil && !bitmaps && !sbix {
		return nil, errors.New("font: no glyf or CFF outlines")
	}
	f := &Font{data: b, face: i, size: size, hmtx: tables["hmtx"], math: tables["MATH"], planCache: new(planCache)}
	if glyf {
		f.loca, f.glyf = tables["loca"], tables["glyf"]
	}
	if bitmaps {
		f.cblc, f.cbdt = tables["CBLC"], tables["CBDT"]
	}
	if sbix {
		f.sbix = tables["sbix"]
	}
	f.morx, f.feat = tables["morx"], tables["feat"]
	if c := tables["COLR"]; len(c) >= 14 && u16(c, 0) <= 1 && tables["CPAL"] != nil {
		f.colr, f.cpal = c, tables["CPAL"]
	}
	head, hhea, maxp := tables["head"], tables["hhea"], tables["maxp"]
	if lenient {
		if len(hhea) < 36 {
			hhea = make([]byte, 36)
		}
		if len(maxp) < 6 {
			maxp = make([]byte, 6)
			n := len(f.loca) / 2
			if len(head) >= 54 && be.Uint16(head[50:]) != 0 {
				n = len(f.loca) / 4
			}
			be.PutUint16(maxp[4:], uint16(min(max(n-1, 0), 0xffff)))
		}
	}
	if len(head) < 54 || len(hhea) < 36 || len(maxp) < 6 {
		return nil, errors.New("font: truncated head, hhea or maxp table")
	}
	f.UnitsPerEm = float32(be.Uint16(head[18:]))
	if f.UnitsPerEm < 16 || f.UnitsPerEm > 16384 {
		return nil, fmt.Errorf("font: unitsPerEm %v out of range", f.UnitsPerEm)
	}
	f.locaLong = be.Uint16(head[50:]) != 0
	f.BBoxWidth = float32(int16(be.Uint16(head[40:]))) - float32(int16(be.Uint16(head[36:])))
	f.Ascent = float32(int16(be.Uint16(hhea[4:])))
	f.Descent = float32(int16(be.Uint16(hhea[6:])))
	f.LineGap = float32(int16(be.Uint16(hhea[8:])))
	f.MaxAdvance = float32(be.Uint16(hhea[10:]))
	os2 := tables["OS/2"]
	if len(os2) >= 72 {
		f.TypoAscent = float32(int16(be.Uint16(os2[68:])))
		f.TypoDescent = -float32(int16(be.Uint16(os2[70:])))
	}
	// As Skia does, and FreeType doesn't, a font that sets USE_TYPO_METRICS
	// spaces its lines by its typographic metrics.
	if len(os2) >= 74 && be.Uint16(os2[0:]) != 0xffff && be.Uint16(os2[62:])&(1<<7) != 0 {
		f.Ascent = f.TypoAscent
		f.Descent = -f.TypoDescent
		f.LineGap = float32(int16(be.Uint16(os2[72:])))
	}
	if len(os2) >= 4 {
		f.AvgWidth = float32(int16(be.Uint16(os2[2:])))
	}
	f.numHMetrics = int(be.Uint16(hhea[34:]))
	if lenient && 4*f.numHMetrics > len(f.hmtx) {
		f.numHMetrics = len(f.hmtx) / 4
	}
	if !lenient && f.numHMetrics == 0 || 4*f.numHMetrics > len(f.hmtx) {
		return nil, errors.New("font: hmtx shorter than numberOfHMetrics")
	}
	f.numGlyphs = int(be.Uint16(maxp[4:]))
	locaEntry := 2
	if f.locaLong {
		locaEntry = 4
	}
	switch {
	case glyf:
		if (f.numGlyphs+1)*locaEntry > len(f.loca) {
			return nil, errors.New("font: loca shorter than numGlyphs")
		}
	case tables["CFF2"] == nil && tables["CFF "] == nil:
	case tables["CFF2"] != nil:
		var err error
		if f.cff, err = parseCFF2(tables["CFF2"], int32(f.UnitsPerEm)); err != nil {
			return nil, err
		}
	default:
		var err error
		if f.cff, err = parseCFF(tables["CFF "], int32(f.UnitsPerEm)); err != nil {
			return nil, err
		}
	}
	f.cmapTable = tables["cmap"]
	if err := f.parseCmap(tables["cmap"]); err != nil && !lenient {
		return nil, err
	}
	for r := range f.ascii {
		f.ascii[r] = f.lookup(rune(r))
	}
	if len(os2) >= 90 && be.Uint16(os2) >= 2 {
		f.XHeight = float32(int16(be.Uint16(os2[86:])))
		f.CapHeight = float32(int16(be.Uint16(os2[88:])))
	}
	if f.XHeight <= 0 {
		f.XHeight = f.top('x')
	}
	if f.CapHeight <= 0 {
		f.CapHeight = f.top('H')
	}
	if post := tables["post"]; len(post) >= 12 {
		f.UnderlineThickness = float32(int16(be.Uint16(post[10:])))
	}
	f.parseKern(tables["kern"])
	f.parseGPOS(tables["GPOS"])
	if f.cff == nil && !lenient {
		f.autohint = newAutohintFace(tables)
		f.tt = newTTFace(tables)
		f.vary = parseVar(tables)
	}
	f.gsub, f.gpos, f.gdef = parseLayout(tables["GSUB"]), parseLayout(tables["GPOS"]), parseGDEF(tables["GDEF"])
	return f, nil
}

// cffBounds is the box of CFF glyph g's points, control points too, in
// font units: empty, lo above hi, if it has none.
func (f *Font) cffBounds(g uint16) (lo, hi [2]float32, ok bool) {
	inf := float32(math.Inf(1))
	d := cffDraw{lo: [2]float32{inf, inf}, hi: [2]float32{-inf, -inf}}
	if d.glyph(f.cff, g, 0, false) != nil {
		return lo, hi, false
	}
	return d.lo, d.hi, true
}

// top is the top of rune r's glyph box, or 0.
func (f *Font) top(r rune) float32 {
	if f.cff != nil {
		lo, hi, ok := f.cffBounds(f.ascii[r])
		if !ok || lo[1] > hi[1] {
			return 0
		}
		return hi[1]
	}
	if d := f.glyphData(f.ascii[r]); len(d) >= 10 {
		return float32(int16(be.Uint16(d[8:])))
	}
	return 0
}

// parseCmap picks a Unicode subtable: format 12 (full range) over format 4 (BMP).
func (f *Font) parseCmap(c []byte) error {
	if len(c) < 4 {
		return errors.New("font: truncated cmap")
	}
	n := int(be.Uint16(c[2:]))
	var best, full []byte
	for i := range n {
		rec := 4 + 8*i
		if rec+8 > len(c) {
			break
		}
		pid, eid := be.Uint16(c[rec:]), be.Uint16(c[rec+2:])
		off := be.Uint32(c[rec+4:])
		if int(off)+4 > len(c) {
			continue
		}
		if pid == 0 && eid == 5 && be.Uint16(c[off:]) == 14 && int(off)+10 <= len(c) {
			if n := uint64(be.Uint32(c[off+6:])); 10+11*n <= uint64(len(c)-int(off)) {
				f.uvs = c[off:]
			}
			continue
		}
		unicode := pid == 0 || (pid == 3 && (eid == 1 || eid == 10))
		if !unicode {
			continue
		}
		sub := c[off:]
		switch be.Uint16(sub) {
		case 12:
			if len(sub) < 16 || 16+12*uint64(be.Uint32(sub[12:])) > uint64(len(sub)) {
				continue
			}
			if full == nil {
				full = sub
			}
		case 4:
			if len(sub) < 14 {
				continue
			}
			if segX2 := int(be.Uint16(sub[6:])); segX2%2 != 0 || 16+4*segX2 > len(sub) {
				continue
			}
			best = sub
		}
	}
	switch {
	case full != nil:
		f.cmap, f.cmapFormat = full, 12
	case best != nil:
		f.cmap, f.cmapFormat = best, 4
	default:
		return errors.New("font: no Unicode cmap (format 4 or 12)")
	}
	return nil
}

// Variation is the glyph of variation sequence r, vs in f's format 14
// cmap subtable, as HarfBuzz's get_variation_glyph finds it: the nominal
// glyph for a default sequence.
func (f *Font) Variation(r, vs rune) (uint16, bool) {
	u := f.uvs
	if u == nil {
		return 0, false
	}
	u24 := func(b []byte) rune { return rune(b[0])<<16 | rune(b[1])<<8 | rune(b[2]) }
	n := int(be.Uint32(u[6:]))
	lo, hi := 0, n
	for lo < hi {
		m := (lo + hi) / 2
		if u24(u[10+11*m:]) < vs {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo == n || u24(u[10+11*lo:]) != vs {
		return 0, false
	}
	rec := u[10+11*lo:]
	if d := int(be.Uint32(rec[3:])); d != 0 && d+4 <= len(u) {
		k := int(be.Uint32(u[d:]))
		if k <= (len(u)-d-4)/4 {
			ranges := u[d+4:]
			lo, hi := 0, k
			for lo < hi {
				m := (lo + hi) / 2
				start := u24(ranges[4*m:])
				switch {
				case r < start:
					hi = m
				case r > start+rune(ranges[4*m+3]):
					lo = m + 1
				default:
					g := f.Index(r)
					return g, g != 0
				}
			}
		}
	}
	if d := int(be.Uint32(rec[7:])); d != 0 && d+4 <= len(u) {
		k := int(be.Uint32(u[d:]))
		if k <= (len(u)-d-4)/5 {
			maps := u[d+4:]
			lo, hi := 0, k
			for lo < hi {
				m := (lo + hi) / 2
				switch c := u24(maps[5*m:]); {
				case r < c:
					hi = m
				case r > c:
					lo = m + 1
				default:
					return be.Uint16(maps[5*m+3:]), true
				}
			}
		}
	}
	return 0, false
}

// Index is the glyph for r, or 0 (.notdef).
func (f *Font) Index(r rune) uint16 {
	if uint32(r) < uint32(len(f.ascii)) {
		return f.ascii[r]
	}
	return f.lookup(r)
}

func (f *Font) lookup(r rune) uint16 {
	c := f.cmap
	if c == nil {
		return 0
	}
	if f.cmapFormat == 12 {
		n := int(be.Uint32(c[12:]))
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			g := c[16+12*m:]
			start, end := rune(be.Uint32(g)), rune(be.Uint32(g[4:]))
			switch {
			case r < start:
				hi = m
			case r > end:
				lo = m + 1
			default:
				return uint16(be.Uint32(g[8:]) + uint32(r-start))
			}
		}
		return 0
	}
	if r > 0xffff {
		return 0
	}
	segX2 := int(be.Uint16(c[6:]))
	ends, starts := c[14:], c[16+segX2:]
	deltas, ranges := c[16+2*segX2:], c[16+3*segX2:]
	lo, hi := 0, segX2/2
	for lo < hi {
		m := (lo + hi) / 2
		end := rune(be.Uint16(ends[2*m:]))
		if r > end {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo >= segX2/2 {
		return 0
	}
	start := rune(be.Uint16(starts[2*lo:]))
	if r < start {
		return 0
	}
	delta := be.Uint16(deltas[2*lo:])
	ro := int(be.Uint16(ranges[2*lo:]))
	if ro == 0 {
		return uint16(r) + delta
	}
	gi := 16 + 3*segX2 + 2*lo + ro + 2*int(r-start)
	if gi+2 > len(c) {
		return 0
	}
	g := be.Uint16(c[gi:])
	if g == 0 {
		return 0
	}
	return g + delta
}

func (f *Font) parseKern(k []byte) {
	if len(k) < 4 || be.Uint16(k) != 0 {
		return
	}
	f.kern = map[uint32]int16{}
	off := 4
	for range int(be.Uint16(k[2:])) {
		if off+6 > len(k) {
			return
		}
		length, coverage := int(be.Uint16(k[off+2:])), be.Uint16(k[off+4:])
		sub := k[off+6:]
		if coverage>>8 == 0 && coverage&1 == 1 && len(sub) >= 8 { // format 0, horizontal
			n := int(be.Uint16(sub))
			for i := range n {
				p := 8 + 6*i
				if p+6 > len(sub) {
					break
				}
				f.kern[be.Uint32(sub[p:])] = int16(be.Uint16(sub[p+4:]))
			}
		}
		off += length
	}
}

// Kern is the pair adjustment between glyphs a and b, in font units.
func (f *Font) Kern(a, b uint16) float32 {
	if f.gposKern {
		return float32(f.gposPair(int(a), int(b)))
	}
	return float32(f.kern[uint32(a)<<16|uint32(b)])
}

// Advance is the glyph's advance width in font units.
func (f *Font) Advance(g uint16) float32 {
	i := int(g)
	if f.numHMetrics == 0 {
		return 0
	}
	if i >= f.numHMetrics {
		i = f.numHMetrics - 1
	}
	a := float32(be.Uint16(f.hmtx[4*i:]))
	if f.coords != nil {
		a += float32(f.advanceVariation(g))
	}
	return a
}

func (f *Font) glyphData(g uint16) []byte {
	if int(g) >= f.numGlyphs || f.glyf == nil {
		return nil
	}
	var lo, hi uint32
	if f.locaLong {
		lo, hi = be.Uint32(f.loca[4*int(g):]), be.Uint32(f.loca[4*int(g)+4:])
	} else {
		lo, hi = 2*uint32(be.Uint16(f.loca[2*int(g):])), 2*uint32(be.Uint16(f.loca[2*int(g)+2:]))
	}
	if lo >= hi || hi > uint32(len(f.glyf)) {
		return nil
	}
	return f.glyf[lo:hi]
}

// Outliner holds an outline being decoded and the decoder's working arrays,
// all in an arena.
type Outliner struct {
	Segs  pagemem.Vec[Seg]
	ends  pagemem.Vec[uint16]
	flags pagemem.Vec[byte]
	pts   pagemem.Vec[Point]
	left  int  // glyph records the current outline may still decode
	open  bool // a CFF contour is being recorded
	// Skew slants the outline, x by Skew times y, and Bold emboldens it
	// with that strength in font units, for synthetic styles; evenly if
	// Even (see SynthWeb).
	Skew, Bold float32
	Even       bool
	vary       *outlineVar // a variable font instance's deltas, made on first use
}

// outlineVar is the working memory of an Outliner's glyph deltas.
type outlineVar struct {
	s   varScratch
	pts []ahPoint
	d   []fxPoint
}

// synth applies the synthetic styles to an outline's points: Skia skews
// the outline FreeType emboldens, but strokes its own before the skew.
func (o *Outliner) synth(pts []Point, ends []uint16) {
	if o.Bold != 0 && o.Even {
		embolden(pts, ends, o.Bold, true)
	}
	for i := range pts {
		pts[i].X += mul(o.Skew, pts[i].Y)
	}
	if o.Bold != 0 && !o.Even {
		embolden(pts, ends, o.Bold, false)
	}
}

// Limits on one outline, far above any real glyph, so a hostile font's
// composites cannot fan out exponentially or fill memory.
const (
	maxGlyphRecords = 1024
	maxSegs         = 1 << 16
)

// NewOutliner starts an empty outline in a.
func NewOutliner(a *pagemem.Arena) Outliner {
	return Outliner{
		Segs:  pagemem.NewVec[Seg](a, 64),
		ends:  pagemem.NewVec[uint16](a, 8),
		flags: pagemem.NewVec[byte](a, 64),
		pts:   pagemem.NewVec[Point](a, 64),
	}
}

// Outline appends glyph g's outline to o.Segs.
func (f *Font) Outline(g uint16, o *Outliner) {
	if f.cff != nil {
		f.cffOutline(g, o)
		return
	}
	o.left = maxGlyphRecords
	f.outline(g, o, [6]float32{1, 0, 0, 1, 0, 0}, 0)
}

// Point flags of a CFF outline being recorded, beside onCurve.
const (
	cffCubic = 1 << 1
	cffMove  = 1 << 2
)

// cffOutline appends glyph g's CFF outline, in font units as Skrifa draws
// it unscaled, to o.Segs. The points are kept as FreeType keeps them, so
// that emboldening moves them alike.
func (f *Font) cffOutline(g uint16, o *Outliner) {
	o.ends.Truncate(0)
	o.flags.Truncate(0)
	o.pts.Truncate(0)
	o.open = false
	d := cffDraw{rec: o}
	if d.glyph(f.cff, g, 0, false) != nil {
		return
	}
	o.cffClose()
	pts, ends, flags := o.pts.Slice(), o.ends.Slice(), o.flags.Slice()
	o.synth(pts, ends)
	start := 0
	for _, e := range ends {
		c, fl := pts[start:int(e)+1], flags[start:int(e)+1]
		start = int(e) + 1
		cur := c[0]
		for i := 1; i < len(c); i++ {
			if fl[i]&cffCubic == 0 {
				o.Segs.Push(Seg{P0: cur, P1: c[i]})
				cur = c[i]
				continue
			}
			if i+1 >= len(c) {
				break
			}
			end := c[0]
			if i+2 < len(c) {
				end = c[i+2]
			}
			o.Segs.Push(Seg{Cubic: true, P0: cur, C: c[i], C2: c[i+1], P1: end})
			cur = end
			i += 2
		}
		if cur != c[0] {
			o.Segs.Push(Seg{P0: cur, P1: c[0]})
		}
	}
}

func (o *Outliner) cffPoint(x, y float32, flag byte) {
	if o.pts.Len() >= maxSegs {
		return
	}
	if flag == cffMove {
		o.cffClose()
		o.open = true
		flag = onCurve
	}
	if !o.open {
		return
	}
	o.pts.Push(Point{x, y})
	o.flags.Push(flag)
}

// cffClose ends the contour being recorded, dropping its last point where
// it is on the first, as FreeType does.
func (o *Outliner) cffClose() {
	if !o.open {
		return
	}
	o.open = false
	first := 0
	if n := o.ends.Len(); n > 0 {
		first = int(o.ends.Slice()[n-1]) + 1
	}
	pts, flags := o.pts.Slice(), o.flags.Slice()
	last := len(pts) - 1
	if last > first && pts[last] == pts[first] && flags[last]&onCurve != 0 {
		o.pts.Truncate(last)
		o.flags.Truncate(last)
		last--
	}
	if last >= first && last <= 0xffff {
		o.ends.Push(uint16(last))
	} else {
		o.pts.Truncate(first)
		o.flags.Truncate(first)
	}
}

func (f *Font) outline(g uint16, o *Outliner, m [6]float32, depth int) {
	if o.left <= 0 || depth > 8 || o.Segs.Len() >= maxSegs {
		return
	}
	o.left--
	d := f.glyphData(g)
	if len(d) < 10 {
		return
	}
	if depth == 0 {
		// FreeType and Skrifa move the outline so that its first phantom
		// point, xMin - lsb, is at the origin.
		lsb, _ := f.ahHMetrics(uint32(g))
		m[4] -= float32(int32(int16(be.Uint16(d[2:]))) - lsb)
	}
	nc := int(int16(be.Uint16(d)))
	if nc < 0 {
		f.composite(d[10:], o, m, depth, g)
		return
	}
	o.simple(d[10:], nc, m, f, g, depth == 0)
}

const (
	onCurve = 1 << 0
	xShort  = 1 << 1
	yShort  = 1 << 2
	repeat  = 1 << 3
	xSame   = 1 << 4
	ySame   = 1 << 5
)

func (o *Outliner) simple(d []byte, nc int, m [6]float32, f *Font, g uint16, top bool) {
	if len(d) < 2*nc+2 {
		return
	}
	o.ends.Truncate(0)
	for i := range nc {
		o.ends.Push(be.Uint16(d[2*i:]))
	}
	ends := o.ends.Slice()
	np := 0
	if nc > 0 {
		np = int(ends[nc-1]) + 1
	}
	p := 2 * nc
	p += 2 + int(be.Uint16(d[p:])) // skip instructions
	o.flags.Truncate(0)
	for o.flags.Len() < np && p < len(d) {
		fl := d[p]
		p++
		o.flags.Push(fl)
		if fl&repeat != 0 && p < len(d) {
			n := int(d[p])
			p++
			for range n {
				o.flags.Push(fl)
			}
		}
	}
	if o.flags.Len() < np {
		return
	}
	flags := o.flags.Slice()[:np]
	o.pts.Truncate(0)
	for range np {
		o.pts.Push(Point{})
	}
	pts := o.pts.Slice()
	var v int
	for i, fl := range flags {
		switch {
		case fl&xShort != 0:
			if p >= len(d) {
				return
			}
			if fl&xSame != 0 {
				v += int(d[p])
			} else {
				v -= int(d[p])
			}
			p++
		case fl&xSame == 0:
			if p+2 > len(d) {
				return
			}
			v += int(int16(be.Uint16(d[p:])))
			p += 2
		}
		pts[i].X = float32(v)
	}
	v = 0
	for i, fl := range flags {
		switch {
		case fl&yShort != 0:
			if p >= len(d) {
				return
			}
			if fl&ySame != 0 {
				v += int(d[p])
			} else {
				v -= int(d[p])
			}
			p++
		case fl&ySame == 0:
			if p+2 > len(d) {
				return
			}
			v += int(int16(be.Uint16(d[p:])))
			p += 2
		}
		pts[i].Y = float32(v)
	}
	if f.varied() {
		if pp1 := o.varySimple(f, g, pts, ends); top {
			m[4] -= pp1
		}
	}
	for i := range pts {
		x, y := pts[i].X, pts[i].Y
		pts[i] = Point{mul(m[0], x) + mul(m[2], y) + m[4], mul(m[1], x) + mul(m[3], y) + m[5]}
	}
	o.synth(pts, ends)
	start := 0
	for _, e := range ends {
		end := int(e)
		if end >= np || end < start {
			break
		}
		contour(pts[start:end+1], flags[start:end+1], &o.Segs)
		start = end + 1
	}
}

// contour turns TrueType's on/off-curve point list into segments: two
// consecutive off-curve points imply an on-curve point at their midpoint.
func contour(pts []Point, flags []byte, dst *pagemem.Vec[Seg]) {
	n := len(pts)
	if n < 2 {
		return
	}
	mid := func(a, b Point) Point { return Point{(a.X + b.X) / 2, (a.Y + b.Y) / 2} }
	first := -1
	for i := range n {
		if flags[i]&onCurve != 0 {
			first = i
			break
		}
	}
	var start Point
	if first < 0 { // all off-curve
		start = mid(pts[0], pts[1])
		first = 0
	} else {
		start = pts[first]
	}
	cur := start
	var ctrl Point
	haveCtrl := false
	for k := 1; k <= n; k++ {
		i := (first + k) % n
		pt := pts[i]
		if flags[i]&onCurve != 0 {
			if haveCtrl {
				dst.Push(Seg{Quad: true, P0: cur, C: ctrl, P1: pt})
				haveCtrl = false
			} else {
				dst.Push(Seg{P0: cur, P1: pt})
			}
			cur = pt
			continue
		}
		if haveCtrl {
			m := mid(ctrl, pt)
			dst.Push(Seg{Quad: true, P0: cur, C: ctrl, P1: m})
			cur = m
		}
		ctrl, haveCtrl = pt, true
	}
	if haveCtrl {
		dst.Push(Seg{Quad: true, P0: cur, C: ctrl, P1: start})
	} else if cur != start {
		dst.Push(Seg{P0: cur, P1: start})
	}
}

func (f *Font) composite(d []byte, o *Outliner, m [6]float32, depth int, g uint16) {
	const (
		argWords  = 1 << 0
		argsXY    = 1 << 1
		haveScale = 1 << 3
		more      = 1 << 5
		haveXY    = 1 << 6
		have2x2   = 1 << 7
	)
	var deltas []fxPoint
	if f.varied() {
		deltas = o.varyComposite(f, g, d)
		if depth == 0 && len(deltas) >= 4 {
			m[4] -= float32(deltas[len(deltas)-4].x.toInt())
		}
	}
	p, ci := 0, 0
	for {
		if p+4 > len(d) {
			return
		}
		flags, g := be.Uint16(d[p:]), be.Uint16(d[p+2:])
		p += 4
		var dx, dy float32
		if flags&argWords != 0 {
			if p+4 > len(d) {
				return
			}
			dx, dy = float32(int16(be.Uint16(d[p:]))), float32(int16(be.Uint16(d[p+2:])))
			p += 4
		} else {
			if p+2 > len(d) {
				return
			}
			dx, dy = float32(int8(d[p])), float32(int8(d[p+1]))
			p += 2
		}
		if flags&argsXY == 0 {
			dx, dy = 0, 0 // point matching is not supported
		} else if deltas != nil && ci < len(deltas)-4 {
			dx += float32(deltas[ci].x.toInt())
			dy += float32(deltas[ci].y.toInt())
		}
		ci++
		a, b, c, e := float32(1), float32(0), float32(0), float32(1)
		f2 := func(i int) float32 { return float32(int16(be.Uint16(d[i:]))) / 16384 }
		switch {
		case flags&haveScale != 0 && p+2 <= len(d):
			a = f2(p)
			e = a
			p += 2
		case flags&haveXY != 0 && p+4 <= len(d):
			a, e = f2(p), f2(p+2)
			p += 4
		case flags&have2x2 != 0 && p+8 <= len(d):
			a, b, c, e = f2(p), f2(p+2), f2(p+4), f2(p+6)
			p += 8
		}
		// child transform: [a c dx; b e dy], then the parent's m.
		cm := [6]float32{
			mul(m[0], a) + mul(m[2], b), mul(m[1], a) + mul(m[3], b),
			mul(m[0], c) + mul(m[2], e), mul(m[1], c) + mul(m[3], e),
			mul(m[0], dx) + mul(m[2], dy) + m[4], mul(m[1], dx) + mul(m[3], dy) + m[5],
		}
		f.outline(g, o, cm, depth+1)
		if flags&more == 0 || o.left <= 0 {
			return
		}
	}
}
