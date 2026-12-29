package font

import (
	"errors"
	"sync"
)

// CFF outlines are read as Skrifa 0.44 and read-fonts 0.41 read them, so
// that glyphs come out exactly as Chrome draws them: see cff_cs.go for the
// charstrings and cff_hint.go for the hinter Chrome runs on them.

var errCFF = errors.New("font: malformed CFF table")

// cffIndex is a CFF INDEX: count objects at offsets into data.
type cffIndex struct {
	count   int
	offSize int
	offsets []byte
	data    []byte
	empty   bool
}

// readIndex reads the INDEX at the start of d, as read-fonts' Index1::read
// (or Index2::read for CFF2) does.
func readIndex(d []byte, cff2 bool) (cffIndex, error) {
	hdr := 3
	if cff2 {
		hdr = 5
	}
	if len(d) < hdr {
		return cffIndex{}, errCFF
	}
	var ix cffIndex
	if cff2 {
		ix.count, ix.offSize = int(be.Uint32(d)), int(d[4])
	} else {
		ix.count, ix.offSize = int(be.Uint16(d)), int(d[2])
	}
	end := hdr + (ix.count+1)*ix.offSize
	if end <= len(d) {
		ix.offsets, ix.data = d[hdr:end], d[end:]
	}
	return ix, nil
}

// newIndex matches read-fonts' Index::new: an empty INDEX may be just its count.
func newIndex(d []byte, cff2 bool) (cffIndex, error) {
	if !cff2 && len(d) == 2 && be.Uint16(d) == 0 || cff2 && len(d) == 4 && be.Uint32(d) == 0 {
		return cffIndex{empty: true}, nil
	}
	return readIndex(d, cff2)
}

func (ix *cffIndex) offset(i int) (int, bool) {
	if ix.empty || i > ix.count {
		return 0, false
	}
	p := i * ix.offSize
	if p < 0 || p+ix.offSize > len(ix.offsets) {
		return 0, false
	}
	o := ix.offsets[p:]
	var v int
	switch ix.offSize {
	case 1:
		v = int(o[0])
	case 2:
		v = int(be.Uint16(o))
	case 3:
		v = int(o[0])<<16 | int(o[1])<<8 | int(o[2])
	case 4:
		v = int(be.Uint32(o))
	default:
		return 0, false
	}
	return v - 1, v != 0
}

func (ix *cffIndex) get(i int) ([]byte, bool) {
	if i < 0 {
		return nil, false
	}
	s, ok := ix.offset(i)
	if !ok {
		return nil, false
	}
	e, ok := ix.offset(i + 1)
	if !ok || s > e || e > len(ix.data) {
		return nil, false
	}
	return ix.data[s:e], true
}

// size is the INDEX's length in bytes, from a CFF1 header.
func (ix *cffIndex) size() (int, bool) {
	if ix.count == 0 {
		return 2, true
	}
	last, ok := ix.offset(ix.count)
	return 3 + len(ix.offsets) + last, ok
}

func (ix *cffIndex) bias() int32 {
	switch {
	case ix.count < 1240:
		return 107
	case ix.count < 33900:
		return 1131
	}
	return 32768
}

// cffStack matches read-fonts' operand stack, stale entries and all: reads
// past the top see what an earlier operator left there.
type cffStack struct {
	v   [cffMaxStack]int32
	fx  [cffMaxStack]bool
	top int
}

const cffMaxStack = 513

var errStack = errors.New("font: CFF stack error")

func (s *cffStack) push(v int32, isFixed bool) error {
	if s.top == cffMaxStack {
		return errStack
	}
	s.v[s.top], s.fx[s.top] = v, isFixed
	s.top++
	return nil
}

func (s *cffStack) pushFixed(v fixed) error { return s.push(int32(v), true) }

func (s *cffStack) pop() int {
	if s.top > 0 {
		s.top--
		return s.top
	}
	return 0
}

func (s *cffStack) getI32(i int) (int32, error) {
	if i >= cffMaxStack {
		return 0, nil
	}
	if s.fx[i] {
		return 0, errStack
	}
	return s.v[i], nil
}

func (s *cffStack) getFixed(i int) fixed {
	if i >= cffMaxStack {
		return 0
	}
	if s.fx[i] {
		return fixed(s.v[i])
	}
	return fxInt(s.v[i])
}

func (s *cffStack) popI32() (int32, error) { return s.getI32(s.pop()) }
func (s *cffStack) popFixed() fixed        { return s.getFixed(s.pop()) }

// fixedAt is entry i, or 0 above the top: read-fonts' fixed_array.
func (s *cffStack) fixedAt(i int) fixed {
	if i >= s.top {
		return 0
	}
	return s.getFixed(i)
}

func (s *cffStack) deltaPrefixSum() {
	if s.top > 1 {
		var sum fixed
		for i := range s.top {
			sum += s.getFixed(i)
			s.v[i], s.fx[i] = int32(sum), true
		}
	}
}

// cffBlues matches read-fonts' Blues: up to seven pairs.
type cffBlues struct {
	v [7][2]fixed
	n int
}

func (s *cffStack) blues() cffBlues {
	var b cffBlues
	for i := range min(s.top, 14) {
		b.v[i/2][i&1] = s.getFixed(i)
		if i&1 == 1 {
			b.n++
		}
	}
	return b
}

// Dict operators, one byte or 256 plus the byte after the escape.
const (
	dCharset      = 15
	dCharstrings  = 17
	dPrivate      = 18
	dVStore       = 24
	dBlueValues   = 6
	dOtherBlues   = 7
	dFamilyBlues  = 8
	dFamilyOther  = 9
	dSubrs        = 19
	dVSIndex      = 22
	dBlend        = 23
	dFontMatrix   = 256 + 7
	dROS          = 256 + 30
	dFDArray      = 256 + 36
	dFDSelect     = 256 + 37
	dBlueScale    = 256 + 9
	dBlueShift    = 256 + 10
	dBlueFuzz     = 256 + 11
	dLanguageGrp  = 256 + 17
	dStemSnapH    = 256 + 12
	dStemSnapV    = 256 + 13
	dCopyright    = 256 + 0
	dIsFixedPitch = 256 + 1
)

func validDictOp(op int) bool {
	if op < 256 {
		return op <= 24 && op != 12
	}
	switch op - 256 {
	case 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 17, 18, 19, 20, 21, 22, 23, 30, 31, 32, 33, 34, 35, 36, 37, 38:
		return true
	}
	return false
}

// dictPopsI32 reports whether entry op pops an integer, which fails on a
// real number.
func dictPopsI32(op int) bool {
	if op < 256 {
		switch op {
		case 0, 1, 2, 3, 4, 13, 15, 16, 17, 19, 22, 24:
			return true
		}
		return false
	}
	switch op - 256 {
	case 0, 1, 5, 6, 14, 17, 19, 20, 21, 22, 33, 34, 35, 36, 37, 38:
		return true
	}
	return false
}

// cffDict walks a DICT as read-fonts' dict::entries does. Each entry's
// operands are on st when next returns its operator.
type cffDict struct {
	d       []byte
	p, pos  int
	st      cffStack
	lastBCD bcd
	hasBCD  bool
	blend   *cffBlend
	matrix  scaledMatrix
}

// next returns the next entry's operator, or ok false at the end. A
// matrix entry leaves its value in matrix.
func (r *cffDict) next() (op int, ok bool, err error) {
	for r.p < len(r.d) {
		b0 := r.d[r.p]
		r.p++
		if b0 == 12 {
			if r.p >= len(r.d) {
				return 0, false, errCFF
			}
			op = 256 + int(r.d[r.p])
			r.p++
		} else if b0 == 28 || b0 == 29 || b0 >= 32 && b0 <= 254 {
			v, ok := parseCFFInt(r.d, &r.p, b0)
			if !ok {
				return 0, false, errCFF
			}
			r.hasBCD = false
			if err := r.st.push(v, false); err != nil {
				return 0, false, err
			}
			continue
		} else if b0 == 30 {
			c, ok := parseBCD(r.d, &r.p)
			if !ok {
				return 0, false, errCFF
			}
			r.lastBCD, r.hasBCD = c, true
			if err := r.st.pushFixed(c.value(false)); err != nil {
				return 0, false, err
			}
			continue
		} else {
			op = int(b0)
		}
		if !validDictOp(op) {
			r.st.top = 0
			continue
		}
		if op == dBlend || op == dVSIndex {
			if r.blend == nil {
				return 0, false, errCFF
			}
			if op == dVSIndex {
				ix, err := r.st.getI32(0)
				if err != nil {
					return 0, false, err
				}
				if !r.blend.setIndex(uint16(ix)) {
					return 0, false, errCFF
				}
			} else {
				if err := r.blend.apply(&r.st); err != nil {
					return 0, false, err
				}
				continue
			}
		}
		if op == dBlueScale && r.hasBCD {
			c := r.lastBCD
			r.hasBCD = false
			r.st.popFixed()
			if r.st.pushFixed(c.value(true)) != nil {
				return 0, false, nil
			}
		}
		if op == dFontMatrix {
			r.st.top = 0
			r.hasBCD = false
			if m, ok := parseScaledMatrix(r.d, r.pos); ok {
				r.matrix = m
				return op, true, nil
			}
			continue
		}
		r.hasBCD = false
		if dictPopsI32(op) {
			if _, err := r.st.getI32(max(r.st.top-1, 0)); err != nil {
				return 0, false, err
			}
		}
		if op == dPrivate || op == dROS {
			for i := range 2 {
				if _, err := r.st.getI32(i); err != nil {
					return 0, false, err
				}
			}
		}
		r.pos = r.p
		return op, true, nil
	}
	return 0, false, nil
}

// done clears the stack after an entry, as read-fonts does once parsed.
func (r *cffDict) done() { r.st.top = 0 }

// i32 is the integer an entry pops; next has checked it is one.
func (r *cffDict) i32() int32 {
	v, _ := r.st.popI32()
	return v
}

// cffFont is a parsed CFF or CFF2 table.
type cffFont struct {
	data        []byte
	cff2        bool
	upem        int32
	gsubrs      cffIndex
	charstrings cffIndex
	fdArray     cffIndex
	fdSelect    []byte
	private     [2]uint64
	topMatrix   scaledMatrix
	hasMatrix   bool
	vstore      []byte
	// hintable is whether every subfont parses, without which Skrifa makes
	// no hinting instance and Chrome draws the outlines unhinted.
	hintable bool
	charset  cffCharset
	// The top dict and String INDEX of a CFF table, for the names and
	// encodings a PDF's fonts select glyphs by (see program.go).
	top     []byte
	strings cffIndex
	isCID   bool
	sidOnce sync.Once
	sids    []uint16 // glyph to string id, nil for the ISOAdobe charset
	cidOnce sync.Once
	cids    []uint16 // CID to glyph, of a CID-keyed font
	encOnce sync.Once
	enc     [256]uint16 // the built-in encoding's glyphs
}

type cffCharset struct {
	ok     bool
	format int // -1 ISOAdobe
	data   []byte
}

func parseCFF(t []byte, upem int32) (*cffFont, error) {
	if len(t) < 4 {
		return nil, errCFF
	}
	c := &cffFont{data: t, upem: upem}
	start := 4 + max(int(t[2])-4, 0)
	if start > len(t) {
		return nil, errCFF
	}
	d := t[start:]
	var ix [4]cffIndex
	for i := range ix {
		var err error
		if ix[i], err = readIndex(d, false); err != nil {
			return nil, err
		}
		if i < 3 {
			n, ok := ix[i].size()
			if !ok || n > len(d) {
				return nil, errCFF
			}
			d = d[n:]
		}
	}
	c.gsubrs, c.strings = ix[3], ix[2]
	top, ok := ix[1].get(0)
	if !ok {
		return nil, errCFF
	}
	if err := c.parseTop(top); err != nil {
		return nil, err
	}
	c.top = top
	c.isCID = c.hasROS()
	c.charset = c.parseCharset(top)
	return c, c.finish()
}

func parseCFF2(t []byte, upem int32) (*cffFont, error) {
	if len(t) < 5 {
		return nil, errCFF
	}
	hdr, n := int(t[2]), int(be.Uint16(t[3:]))
	if hdr+n > len(t) {
		return nil, errCFF
	}
	c := &cffFont{data: t, upem: upem, cff2: true}
	var err error
	if c.gsubrs, err = readIndex(t[hdr+n:], true); err != nil {
		return nil, err
	}
	if err := c.parseTop(t[hdr : hdr+n]); err != nil {
		return nil, err
	}
	return c, c.finish()
}

func (c *cffFont) at(off int32) []byte {
	if off < 0 || int(off) > len(c.data) {
		return nil
	}
	return c.data[off:]
}

func (c *cffFont) parseTop(top []byte) error {
	r := cffDict{d: top}
	for {
		op, ok, err := r.next()
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		switch op {
		case dCharstrings:
			if c.charstrings, err = newIndex(c.at(r.i32()), c.cff2); err != nil {
				return err
			}
		case dFDArray:
			if c.fdArray, err = newIndex(c.at(r.i32()), c.cff2); err != nil {
				return err
			}
		case dFDSelect:
			c.fdSelect = c.at(r.i32())
			if !validFDSelect(c.fdSelect) {
				return errCFF
			}
		case dPrivate:
			n, s := r.st.v[0], r.st.v[1]
			c.private = [2]uint64{uint64(int64(s)), uint64(int64(s)) + uint64(int64(n))}
			if c.private[1] < c.private[0] {
				return errCFF
			}
		case dFontMatrix:
			c.topMatrix, c.hasMatrix = r.matrix.normalize(), true
		case dVStore:
			off := r.i32()
			if c.cff2 {
				if c.vstore = c.at(off + 2); off+2 < off || len(c.vstore) < 8 {
					return errCFF
				}
			}
		}
		r.done()
	}
}

func validFDSelect(d []byte) bool {
	if len(d) < 1 {
		return false
	}
	switch d[0] {
	case 0:
		return true
	case 3:
		return len(d) >= 5
	case 4:
		return len(d) >= 9
	}
	return false
}

func (c *cffFont) finish() error {
	if c.charstrings.count == 0 {
		return errCFF
	}
	c.hintable = true
	for i := range max(c.fdArray.count, 1) {
		var sf cffSubfont
		if c.subfont(i, &sf) != nil {
			c.hintable = false
			break
		}
	}
	return nil
}

func (c *cffFont) numGlyphs() int { return c.charstrings.count }

// fdIndex is the subfont of glyph g.
func (c *cffFont) fdIndex(g uint16) int {
	d := c.fdSelect
	if d == nil {
		return 0
	}
	switch d[0] {
	case 0:
		if 1+int(g) < len(d) {
			return int(d[1+int(g)])
		}
	case 3:
		n := int(be.Uint16(d[1:]))
		if 3+3*n > len(d) {
			return 0
		}
		return int(fdRange(n, func(i int) (uint32, int) {
			r := d[3+3*i:]
			return uint32(be.Uint16(r)), int(r[2])
		}, uint32(g)))
	case 4:
		n := int(be.Uint32(d[1:]))
		if n < 0 || 5+6*n > len(d) {
			return 0
		}
		return int(fdRange(n, func(i int) (uint32, int) {
			r := d[5+6*i:]
			return be.Uint32(r), int(be.Uint16(r[4:]))
		}, uint32(g)))
	}
	return 0
}

// fdRange is the subfont of the last of n ranges starting at or before g,
// found by Rust's binary search.
func fdRange(n int, rng func(int) (uint32, int), g uint32) int {
	if n == 0 {
		return 0
	}
	size, base := n, 0
	for size > 1 {
		half := size / 2
		mid := base + half
		if first, _ := rng(mid); first <= g {
			base = mid
		}
		size -= half
	}
	first, fd := rng(base)
	if first == g {
		return fd
	}
	ix := base
	if first < g {
		ix++
	}
	ix = max(ix-1, 0)
	_, fd = rng(ix)
	return fd
}

// cffSubfont is a subfont's private dict: Skrifa's PrivateDict and
// FontDict.
type cffSubfont struct {
	blues, familyBlues, otherBlues, familyOtherBlues cffBlues
	blueScale, blueShift, blueFuzz                   fixed
	languageGroup                                    int32
	subrsAt                                          uint64
	hasSubrs                                         bool
	storeIndex                                       uint16
	matrix                                           scaledMatrix
	hasMatrix                                        bool
}

func (c *cffFont) subfont(i int, sf *cffSubfont) error {
	*sf = cffSubfont{blueScale: fxFloat(0.039625), blueShift: fxInt(7), blueFuzz: fxOne}
	priv := c.private
	if c.fdArray.count != 0 {
		fd, ok := c.fdArray.get(i)
		if !ok {
			return errCFF
		}
		r := cffDict{d: fd}
		found := false
		for {
			op, ok, err := r.next()
			if err != nil {
				return err
			}
			if !ok {
				break
			}
			switch op {
			case dPrivate:
				n, s := r.st.v[0], r.st.v[1]
				lo := uint64(int64(s))
				hi := lo + uint64(int64(n))
				if hi < lo {
					return errCFF
				}
				priv, found = [2]uint64{lo, hi}, true
			case dFontMatrix:
				sf.matrix, sf.hasMatrix = r.matrix, true
			}
			r.done()
		}
		if !found {
			return errCFF
		}
	}
	if priv[0] > priv[1] || priv[1] > uint64(len(c.data)) {
		return errCFF
	}
	var bl *cffBlend
	var blend cffBlend
	if c.vstore != nil {
		if !blend.init(c.vstore, 0) {
			return errCFF
		}
		bl = &blend
	}
	r := cffDict{d: c.data[priv[0]:priv[1]], blend: bl}
	for {
		op, ok, err := r.next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		st := &r.st
		switch op {
		case dBlueValues, dOtherBlues, dFamilyBlues, dFamilyOther:
			st.deltaPrefixSum()
			b := st.blues()
			switch op {
			case dBlueValues:
				sf.blues = b
			case dOtherBlues:
				sf.otherBlues = b
			case dFamilyBlues:
				sf.familyBlues = b
			default:
				sf.familyOtherBlues = b
			}
		case dBlueScale:
			sf.blueScale = st.popFixed()
		case dBlueShift:
			sf.blueShift = st.popFixed()
		case dBlueFuzz:
			sf.blueFuzz = st.popFixed()
		case dLanguageGrp:
			sf.languageGroup = r.i32()
		case dSubrs:
			sf.subrsAt = priv[0] + uint64(int64(r.i32()))
			if sf.subrsAt < priv[0] {
				return errCFF
			}
			sf.hasSubrs = true
		case dVSIndex:
			sf.storeIndex = uint16(r.i32())
		}
		r.done()
	}
	return nil
}

// scales matches Skrifa's Subfont scale and font matrix for a size; ppem 0 is
// unscaled.
func (c *cffFont) scales(sf *cffSubfont, ppem float32) (scale fixed, hasScale bool, m fxMatrix, hasM bool) {
	upem := c.upem
	if ppem > 0 && upem > 0 {
		scale, hasScale = fixed(int32(ppem*64)).div(fixed(upem)), true
	}
	var fm scaledMatrix
	have := true
	switch {
	case c.hasMatrix && sf.hasMatrix:
		top, sub := c.topMatrix, sf.matrix
		scaling := int32(1)
		if top.scale > 1 && sub.scale > 1 {
			scaling = min(top.scale, sub.scale)
		}
		mm := combineScaled(&top.m, &sub.m, scaling)
		u := fixed(sub.scale).mulDiv(fixed(top.scale), fixed(scaling))
		fm = scaledMatrix{mm, int32(u)}.normalize()
	case c.hasMatrix:
		fm = c.topMatrix
	case sf.hasMatrix:
		fm = sf.matrix.normalize()
	default:
		have = false
	}
	if have {
		if fm.scale != upem {
			orig := fxInt(64)
			if hasScale {
				orig = scale
			}
			scale, hasScale = orig.mulDiv(fixed(upem), fixed(fm.scale)), true
		}
		if fm.m != fxIdentity {
			m, hasM = fm.m, true
		}
	}
	return
}

// cffStandardEncoding maps a seac's character codes to string ids.
var cffStandardEncoding = [256]uint8{
	32: 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
	17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32,
	33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48,
	49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63, 64,
	65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79, 80,
	81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95, 0,
	160: 0, 96, 97, 98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 108, 109, 110,
	0, 111, 112, 113, 114, 0, 115, 116, 117, 118, 119, 120, 121, 122, 0, 123,
	0, 124, 125, 126, 127, 128, 129, 130, 131, 0, 132, 133, 0, 134, 135, 136,
	137, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 138, 0, 139, 0, 0, 0, 0, 140, 141, 142, 143, 0, 0, 0, 0,
	0, 144, 0, 0, 0, 145, 0, 0, 146, 147, 148, 149, 0, 0, 0, 0,
}

// parseCharset finds the charset a seac's components are looked up in, as
// read-fonts' Cff::charset does; a CID-keyed font uses ISOAdobe's.
func (c *cffFont) parseCharset(top []byte) cffCharset {
	r := cffDict{d: top}
	off, haveOff, haveCount := int32(0), false, false
	for {
		op, ok, err := r.next()
		if err != nil || !ok {
			break
		}
		switch op {
		case dCharset:
			off, haveOff = r.i32(), true
		case dCharstrings:
			if _, err := readIndex(c.at(r.i32()), false); err != nil {
				return cffCharset{}
			}
			haveCount = true
		case dROS:
			return cffCharset{ok: true, format: -1}
		}
		r.done()
	}
	if !haveOff || !haveCount {
		return cffCharset{ok: true, format: -1}
	}
	switch off {
	case 0:
		return cffCharset{ok: true, format: -1}
	case 1, 2:
		return cffCharset{}
	}
	d := c.at(off)
	if len(d) < 1 || d[0] > 2 {
		return cffCharset{}
	}
	return cffCharset{ok: true, format: int(d[0]), data: d[1:]}
}

// seacGlyph is the glyph of standard code code, or -1.
func (c *cffFont) seacGlyph(code int32) int {
	if code < 0 || code > 255 || !c.charset.ok {
		return -1
	}
	sid := int(cffStandardEncoding[code])
	d := c.charset.data
	switch c.charset.format {
	case -1:
		if sid <= 228 {
			return sid
		}
	case 0:
		if sid == 0 {
			return 0
		}
		for i := 0; i+2 <= len(d); i += 2 {
			if int(be.Uint16(d[i:])) == sid {
				if n := uint16(i / 2); n != 0xffff {
					return int(n) + 1
				}
				return 0xffff
			}
		}
	default:
		if sid == 0 {
			return 0
		}
		rl := 3
		if c.charset.format == 2 {
			rl = 4
		}
		gid := 1
		for i := 0; i+rl <= len(d); i += rl {
			first := int(be.Uint16(d[i:]))
			var left int
			if rl == 3 {
				left = int(d[i+2])
			} else {
				left = int(be.Uint16(d[i+2:]))
			}
			if first <= sid && sid <= first+left {
				return gid + sid - first
			}
			gid += left + 1
		}
	}
	return -1
}
