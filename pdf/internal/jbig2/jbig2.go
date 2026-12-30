// Package jbig2 decodes JBIG2 (ITU-T T.88) images in the embedded stream
// format PDF's JBIG2Decode filter uses (ISO 32000-1 §7.4.7): segments
// without a file header, a page's segments after the JBIG2Globals
// stream's. It covers what PDFium's CJBig2_Context does (generic,
// refinement, text and halftone regions, symbol and pattern dictionaries,
// standard and custom Huffman tables) and fails where it fails, so that a
// damaged image draws, or not, as Chrome draws it.
package jbig2

import "errors"

var (
	errData   = errors.New("jbig2: bad data")
	errBudget = errors.New("jbig2: more work than the budget")
)

// Limits on hostile data, PDFium's (jbig2_define.h).
const (
	maxImageSide   = 65535
	maxReferred    = 64
	maxSymbols     = 1 << 20
	maxPatternGray = 65535
	minSegmentSize = 11
)

func validSize(w, h int) bool { return w > 0 && w <= maxImageSide && h > 0 && h <= maxImageSide }

// Decode decodes data, with the segments of globals before, into the page
// dst, w by h pixels in rows of stride bytes, 1 for black. As PDFium, the
// page is the size the caller gives, whatever the page information
// segment says, and decoding stops at the first end of page or end of
// file segment. budget bounds the work, counted in pixels allocated,
// decoded and combined: past it Decode fails.
func Decode(dst []byte, w, h, stride int, data, globals []byte, budget int) (err error) {
	if w <= 0 || h <= 0 || stride < (w+7)/8 || len(dst) < stride*h {
		return errData
	}
	c := &ctx{budget: budget}
	defer func() {
		// Every index is checked; this guards the decoder's callers
		// against a slip all the same.
		if r := recover(); r != nil {
			err = errData
		}
	}()
	c.page = &bitmap{w: w, h: h, stride: stride, data: dst[:stride*h]}
	c.page.fill(0)
	if len(globals) > 0 {
		g := &ctx{budget: budget, global: true}
		if res := g.run(globals); res == resFail {
			return g.failure()
		}
		c.globals = g.segments
		c.budget = g.budget
	}
	// Empty data is a failure too, PDFium's kEndReached.
	if res := c.run(data); res != resOK {
		return c.failure()
	}
	return nil
}

type ctx struct {
	budget   int
	global   bool
	err      error
	page     *bitmap
	inPage   bool
	segments []*segment
	globals  []*segment
}

func (c *ctx) failure() error {
	if c.err != nil {
		return c.err
	}
	return errData
}

func (c *ctx) spend(n int) error {
	c.budget -= n
	if c.budget < 0 {
		c.err = errBudget
		return errBudget
	}
	return nil
}

func (c *ctx) newBitmap(w, h int) (*bitmap, error) {
	if w <= 0 || h <= 0 || w > 1<<31/h {
		return nil, errData
	}
	if err := c.spend(w * h); err != nil {
		return nil, err
	}
	stride := (w + 7) / 8
	return &bitmap{w: w, h: h, stride: stride, data: make([]byte, stride*h)}, nil
}

// segment is a parsed segment header (T.88 §7.2) and what its data gave.
type segment struct {
	number   uint32
	typ      int
	referred []uint32
	length   uint32
	offset   int

	symbols  []*bitmap // a symbol dictionary's exported symbols
	gbCx     []cx      // its retained contexts
	grCx     []cx
	patterns []*bitmap
	image    *bitmap // an intermediate region's
	table    *huffTable
}

const (
	resOK = iota
	resEnd
	resFail
)

// run reads segments from data, as PDFium's DecodeSequential.
func (c *ctx) run(data []byte) int {
	s := &stream{b: data}
	if s.left() <= 0 {
		return resEnd
	}
	for s.left() >= minSegmentSize {
		seg, ok := c.header(s)
		if !ok {
			return resFail
		}
		res := c.parse(s, seg)
		if res == resEnd {
			return resOK
		}
		if res != resOK {
			return res
		}
		if seg.length != 0xffffffff {
			s.setOffset(seg.offset + int(seg.length))
		} else {
			// A generic region of unknown length ends with its row count.
			s.skip(4)
		}
		c.segments = append(c.segments, seg)
	}
	return resOK
}

func (c *ctx) header(s *stream) (*segment, bool) {
	seg := &segment{}
	var ok bool
	if seg.number, ok = s.u32(); !ok {
		return nil, false
	}
	flags, ok := s.u8()
	if !ok {
		return nil, false
	}
	seg.typ = flags & 0x3f
	n := 0
	if s.i < len(s.b) && s.b[s.i]>>5 == 7 {
		v, _ := s.u32()
		n = int(v & 0x1fffffff)
		if n > maxReferred {
			return nil, false
		}
		// Chrome 143's PDFium (CJBig2_Context::ParseSegmentHeader) does not
		// skip the retain flags that follow (T.88 §7.2.4), so the referred
		// segment numbers are read from them.
	} else {
		v, ok := s.u8()
		if !ok {
			return nil, false
		}
		n = v >> 5
	}
	size := 1
	if seg.number > 65536 {
		size = 4
	} else if seg.number > 256 {
		size = 2
	}
	for range n {
		var r uint32
		switch size {
		case 1:
			v, ok := s.u8()
			if !ok {
				return nil, false
			}
			r = uint32(v)
		case 2:
			v, ok := s.u16()
			if !ok {
				return nil, false
			}
			r = uint32(v)
		default:
			if r, ok = s.u32(); !ok {
				return nil, false
			}
		}
		if r >= seg.number {
			return nil, false
		}
		seg.referred = append(seg.referred, r)
	}
	if flags&0x40 != 0 {
		_, ok = s.u32()
	} else {
		_, ok = s.u8()
	}
	if !ok {
		return nil, false
	}
	if seg.length, ok = s.u32(); !ok {
		return nil, false
	}
	seg.offset = s.i
	return seg, true
}

func (c *ctx) find(n uint32) *segment {
	for _, seg := range c.globals {
		if seg.number == n {
			return seg
		}
	}
	for _, seg := range c.segments {
		if seg.number == n {
			return seg
		}
	}
	return nil
}

// referredTable is the i-th code table segment seg refers to.
func (c *ctx) referredTable(seg *segment, i int) *huffTable {
	for _, r := range seg.referred {
		if t := c.find(r); t != nil && t.typ == 53 {
			if i == 0 {
				return t.table
			}
			i--
		}
	}
	return nil
}

// parse reads a segment's data (T.88 §7.4), as PDFium's
// ProcessingParseSegmentData.
func (c *ctx) parse(s *stream, seg *segment) int {
	ok := true
	switch seg.typ {
	case 0:
		ok = c.symbolDict(s, seg)
	case 4, 6, 7:
		ok = c.inPage && c.textRegion(s, seg)
	case 16:
		ok = c.patternDict(s, seg)
	case 20, 22, 23:
		ok = c.inPage && c.halftoneRegion(s, seg)
	case 36, 38, 39:
		ok = c.inPage && c.genericRegion(s, seg)
	case 40, 42, 43:
		ok = c.inPage && c.refinementRegion(s, seg)
	case 48:
		// Page information (§7.4.8): only its default pixel value counts,
		// the page being the caller's.
		for range 4 {
			if _, ok := s.u32(); !ok {
				return resFail
			}
		}
		f, ok1 := s.u8()
		_, ok2 := s.u16()
		if !ok1 || !ok2 || c.page == nil {
			return resFail
		}
		c.page.fill(f >> 2 & 1)
		c.inPage = true
	case 49:
		c.inPage = false
		return resEnd
	case 51:
		return resEnd
	case 53:
		seg.table, ok = parseTable(s)
		s.align()
	}
	if !ok {
		return resFail
	}
	return resOK
}

// regionInfo is a region segment information field (§7.4.1).
type regionInfo struct {
	w, h, x, y int
	flags      int
}

func readRegion(s *stream) (regionInfo, bool) {
	var r regionInfo
	w, ok1 := s.u32()
	h, ok2 := s.u32()
	x, ok3 := s.u32()
	y, ok4 := s.u32()
	f, ok5 := s.u8()
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		return r, false
	}
	return regionInfo{int(int32(w)), int(int32(h)), int(int32(x)), int(int32(y)), f}, true
}

// place combines region image b into the page, unless seg is an
// intermediate region, which keeps it for a refinement to read.
func (c *ctx) place(seg *segment, ri regionInfo, b *bitmap, intermediate bool) bool {
	if intermediate {
		seg.image = b
		return true
	}
	return c.spend(c.page.compose(b, ri.x, ri.y, composeOp(ri.flags))) == nil
}

func (c *ctx) genericRegion(s *stream, seg *segment) bool {
	ri, ok := readRegion(s)
	if !ok {
		return false
	}
	f, ok := s.u8()
	if !ok || ri.w < 0 || ri.h < 0 {
		return false
	}
	g := &generic{w: ri.w, h: ri.h, template: f >> 1 & 3, tpgdon: f>>3&1 != 0}
	mmr := f&1 != 0
	if !mmr {
		n := 2
		if g.template == 0 {
			n = 8
		}
		for i := range n {
			if g.at[i], ok = s.i8(); !ok {
				return false
			}
		}
	}
	var b *bitmap
	var err error
	if mmr {
		if b, err = c.decodeMMR(s, g.w, g.h); err != nil {
			return false
		}
		s.align()
	} else {
		if !validSize(g.w, g.h) {
			return false
		}
		d := newArith(s)
		var rows int
		b, rows, err = c.decodeArith(d, g, make([]cx, contextSize(g.template)))
		if err != nil {
			return false
		}
		if c.spend(d.count) != nil {
			return false
		}
		s.align()
		s.skip(2)
		// Chrome 143's PDFium places the rows its progressive decoder
		// finished: those before the data ran out (PDFium's
		// IsComplete), and none for template 1 with its AT pixel moved,
		// whose decoder (ProgressiveDecodeArithTemplate1Unopt) does not
		// count its rows.
		if g.template == 1 && (g.at[0] != 3 || g.at[1] != -1) {
			rows = 0
		}
		if seg.typ != 36 {
			if rows == 0 {
				return true
			}
			b.h = rows
		}
	}
	return c.place(seg, ri, b, seg.typ == 36)
}

func (c *ctx) refinementRegion(s *stream, seg *segment) bool {
	ri, ok := readRegion(s)
	if !ok {
		return false
	}
	f, ok := s.u8()
	if !ok || !validSize(ri.w, ri.h) {
		return false
	}
	g := &refinement{w: ri.w, h: ri.h, template: f & 1, tpgron: f>>1&1 != 0}
	if g.template == 0 {
		for i := range 4 {
			if g.at[i], ok = s.i8(); !ok {
				return false
			}
		}
	}
	if len(seg.referred) > 0 {
		// PDFium looks at the first referred segment only.
		r := c.find(seg.referred[0])
		if r == nil || r.typ != 4 && r.typ != 20 && r.typ != 36 && r.typ != 40 || r.image == nil {
			return false
		}
		g.ref = r.image
	} else {
		// The page is the reference as it is, not its part under the
		// region, in Chrome 143's PDFium.
		g.ref = c.page
	}
	d := newArith(s)
	b, err := c.decodeRefine(d, g, make([]cx, refContextSize(g.template)))
	if err != nil || c.spend(d.count) != nil {
		return false
	}
	s.align()
	s.skip(2)
	return c.place(seg, ri, b, seg.typ == 40)
}
