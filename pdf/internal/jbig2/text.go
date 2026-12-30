package jbig2

import "math/bits"

// Reference corners (T.88 Table 16, REFCORNER).
const (
	cornerBottomLeft = iota
	cornerTopLeft
	cornerBottomRight
	cornerTopRight
)

// text holds a text region decoding procedure's parameters (T.88 §6.4.2,
// Table 9).
type text struct {
	w, h       int
	huff       bool
	refine     bool
	strips     int
	instances  uint32
	syms       []*bitmap
	symCodes   *huffTable
	corner     int
	transposed bool
	op         int
	defPixel   int
	dsOffset   int
	rtemplate  int
	rat        [4]int

	fs, ds, dt, rdw, rdh, rdx, rdy, rsize *huffTable
}

// textState is the arithmetic integer decoders a text region uses, which
// a symbol dictionary's refinements and aggregates share (T.88 §6.5.8.2).
type textState struct {
	dt, fs, ds, it, ri, rdw, rdh, rdx, rdy intDecoder
	id                                     *idDecoder
}

func newTextState(codeLen int) *textState { return &textState{id: newIDDecoder(codeLen)} }

// ceilLog2 is the least n with 1<<n >= v.
func ceilLog2(v int) int {
	if v <= 1 {
		return 0
	}
	return bits.Len(uint(v - 1))
}

func fits32(v int64) bool { return v >= -1<<31 && v < 1<<31 }

// placeSymbol combines symbol b into region r at strip position s and
// t (T.88 §6.4.5 3 c vi to x), returning how far s moves after it.
func (c *ctx) placeSymbol(r *bitmap, p *text, b *bitmap, s, t int64) (int64, bool) {
	wi, hi := int64(b.w), int64(b.h)
	if wi == 0 || hi == 0 {
		return 0, false
	}
	if !p.transposed && (p.corner == cornerTopRight || p.corner == cornerBottomRight) {
		s += wi - 1
	} else if p.transposed && (p.corner == cornerBottomLeft || p.corner == cornerBottomRight) {
		s += hi - 1
	}
	if !fits32(s) {
		return 0, false
	}
	var x, y, inc int64
	if !p.transposed {
		x, y = s, t
		switch p.corner {
		case cornerTopLeft:
			inc = wi - 1
		case cornerTopRight:
			x = s - wi + 1
		case cornerBottomLeft:
			y, inc = t-hi+1, wi-1
		default:
			x, y = s-wi+1, t-hi+1
		}
	} else {
		x, y = t, s
		switch p.corner {
		case cornerTopLeft:
			inc = hi - 1
		case cornerTopRight:
			x, inc = t-wi+1, hi-1
		case cornerBottomLeft:
			y = s - hi + 1
		default:
			x, y = t-wi+1, s-hi+1
		}
	}
	if c.spend(1+r.compose(b, int(x), int(y), p.op)) != nil {
		return 0, false
	}
	return s + inc, true
}

func (c *ctx) textRegionBitmap(p *text) (*bitmap, bool) {
	if !validSize(p.w, p.h) {
		return nil, false
	}
	r, err := c.newBitmap(p.w, p.h)
	if err != nil {
		return nil, false
	}
	r.fill(p.defPixel)
	return r, true
}

// refineSymbol is a text region's refinement of symbol id (T.88 §6.4.11),
// its reference offset (rdw >> shift) + rdx: PDFium shifts by 1 with
// arithmetic coding and by 2 with Huffman coding.
func (c *ctx) refineSymbol(d *arith, p *text, base *bitmap, rdw, rdh, rdx, rdy, shift int, grCx []cx) (*bitmap, bool) {
	w, h := int64(base.w)+int64(rdw), int64(base.h)+int64(rdh)
	dx, dy := int64(rdw>>shift)+int64(rdx), int64(rdh>>shift)+int64(rdy)
	if w < 0 || h < 0 || w > 0xffffffff || h > 0xffffffff || !fits32(dx) || !fits32(dy) {
		return nil, false
	}
	b, err := c.decodeRefine(d, &refinement{w: int(w), h: int(h), template: p.rtemplate, ref: base, dx: int(dx), dy: int(dy), at: p.rat}, grCx)
	if err != nil {
		return nil, false
	}
	if c.spend(d.count) != nil {
		return nil, false
	}
	d.count = 0
	return b, true
}

// decodeTextArith is T.88 §6.4.5 with arithmetic coding, as PDFium's
// CJBig2_TRDProc::DecodeArith.
func (c *ctx) decodeTextArith(d *arith, p *text, grCx []cx, st *textState) (*bitmap, bool) {
	r, ok := c.textRegionBitmap(p)
	if !ok {
		return nil, false
	}
	v, ok := st.dt.decode(d)
	if !ok {
		return nil, false
	}
	strips := int64(p.strips)
	stript := -int64(v) * strips
	var firsts int64
	for n := uint32(0); n < p.instances; {
		dt, ok := st.dt.decode(d)
		if !ok {
			return nil, false
		}
		stript += int64(dt) * strips
		var curs int64
		for first := true; ; first = false {
			if c.spend(1) != nil {
				return nil, false
			}
			if first {
				dfs, _ := st.fs.decode(d)
				firsts += int64(dfs)
				curs = firsts
			} else {
				ids, ok := st.ds.decode(d)
				if !ok {
					break
				}
				curs += int64(ids) + int64(p.dsOffset)
			}
			if n >= p.instances {
				break
			}
			curt := 0
			if p.strips != 1 {
				curt, _ = st.it.decode(d)
			}
			t := stript + int64(curt)
			if !fits32(stript) || !fits32(t) {
				return nil, false
			}
			id := st.id.decode(d)
			if id >= len(p.syms) {
				return nil, false
			}
			ri := 0
			if p.refine {
				ri, _ = st.ri.decode(d)
			}
			b := p.syms[id]
			if ri != 0 {
				rdw, _ := st.rdw.decode(d)
				rdh, _ := st.rdh.decode(d)
				rdx, _ := st.rdx.decode(d)
				rdy, _ := st.rdy.decode(d)
				if b == nil {
					return nil, false
				}
				if b, ok = c.refineSymbol(d, p, b, rdw, rdh, rdx, rdy, 1, grCx); !ok {
					return nil, false
				}
			}
			if b == nil || !fits32(firsts) || !fits32(curs) {
				return nil, false
			}
			if curs, ok = c.placeSymbol(r, p, b, curs, t); !ok {
				return nil, false
			}
			n++
		}
	}
	return r, true
}

// decodeTextHuff is T.88 §6.4.5 with Huffman coding, as PDFium's
// CJBig2_TRDProc::DecodeHuffman: an instance of an empty symbol is
// skipped and not counted.
func (c *ctx) decodeTextHuff(s *stream, p *text, grCx []cx) (*bitmap, bool) {
	r, ok := c.textRegionBitmap(p)
	if !ok {
		return nil, false
	}
	v, res := p.dt.decode(s)
	if res != huffOK {
		return nil, false
	}
	strips := int64(p.strips)
	stript := -int64(v) * strips
	var firsts int64
	for n := uint32(0); n < p.instances; {
		dt, res := p.dt.decode(s)
		if res != huffOK {
			return nil, false
		}
		stript += int64(dt) * strips
		var curs int64
		for first := true; ; first = false {
			if c.spend(1) != nil {
				return nil, false
			}
			if first {
				dfs, res := p.fs.decode(s)
				if res != huffOK {
					return nil, false
				}
				firsts += int64(dfs)
				curs = firsts
			} else {
				ids, res := p.ds.decode(s)
				if res == huffOOB {
					break
				}
				if res != huffOK {
					return nil, false
				}
				curs += int64(ids) + int64(p.dsOffset)
			}
			curt := 0
			if p.strips != 1 {
				if curt, ok = s.bits(max(1, ceilLog2(p.strips))); !ok {
					return nil, false
				}
			}
			t := stript + int64(curt)
			if !fits32(stript) || !fits32(t) {
				return nil, false
			}
			id, res := p.symCodes.decode(s)
			if res != huffOK || id < 0 || id >= len(p.syms) {
				return nil, false
			}
			ri := 0
			if p.refine {
				if ri, ok = s.readBit(); !ok {
					return nil, false
				}
			}
			b := p.syms[id]
			if ri != 0 {
				var vals [5]int
				for i, t := range []*huffTable{p.rdw, p.rdh, p.rdx, p.rdy, p.rsize} {
					if vals[i], res = t.decode(s); res != huffOK {
						return nil, false
					}
				}
				s.align()
				start := s.i
				if b == nil {
					return nil, false
				}
				d := newArith(s)
				if b, ok = c.refineSymbol(d, p, b, vals[0], vals[1], vals[2], vals[3], 2, grCx); !ok {
					return nil, false
				}
				s.align()
				s.skip(2)
				if vals[4] != s.i-start {
					return nil, false
				}
			}
			if b == nil {
				continue
			}
			if !fits32(firsts) || !fits32(curs) {
				return nil, false
			}
			if curs, ok = c.placeSymbol(r, p, b, curs, t); !ok {
				return nil, false
			}
			n++
		}
	}
	return r, true
}

// symbolsOf is the symbols of the symbol dictionaries seg refers to, in
// order, and the last of those dictionaries.
func (c *ctx) symbolsOf(seg *segment) ([]*bitmap, *segment, bool) {
	var syms []*bitmap
	var last *segment
	for _, n := range seg.referred {
		r := c.find(n)
		if r == nil {
			return nil, nil, false
		}
		if r.typ == 0 {
			syms = append(syms, r.symbols...)
			last = r
		}
	}
	return syms, last, true
}

// symbolCodes reads a text region's symbol ID Huffman table (T.88
// §7.4.3.1.7).
func symbolCodes(s *stream, n int) (*huffTable, bool) {
	var runs [35]int
	for i := range runs {
		v, ok := s.bits(4)
		if !ok {
			return nil, false
		}
		runs[i] = v
	}
	rt, ok := lengthTable(runs[:])
	if !ok {
		return nil, false
	}
	lengths := make([]int, n)
	for i := 0; i < n; {
		code, res := rt.decode(s)
		if res != huffOK {
			return nil, false
		}
		run := 0
		switch {
		case code < 32:
			lengths[i] = code
		case code == 32:
			v, ok := s.bits(2)
			if !ok {
				return nil, false
			}
			run = v + 3
		case code == 33:
			v, ok := s.bits(3)
			if !ok {
				return nil, false
			}
			run = v + 3
		default:
			v, ok := s.bits(7)
			if !ok {
				return nil, false
			}
			run = v + 11
		}
		if run == 0 {
			i++
			continue
		}
		if i+run > n {
			return nil, false
		}
		for k := range run {
			if code == 32 && i > 0 {
				lengths[i+k] = lengths[i-1]
			} else {
				lengths[i+k] = 0
			}
		}
		i += run
	}
	return lengthTable(lengths)
}

// textRegion reads a text region segment (T.88 §7.4.4), as PDFium's
// ParseTextRegion.
func (c *ctx) textRegion(s *stream, seg *segment) bool {
	ri, ok := readRegion(s)
	if !ok {
		return false
	}
	f, ok := s.u16()
	if !ok || !validSize(ri.w, ri.h) {
		return false
	}
	p := &text{
		w: ri.w, h: ri.h,
		huff:       f&1 != 0,
		refine:     f>>1&1 != 0,
		strips:     1 << (f >> 2 & 3),
		corner:     f >> 4 & 3,
		transposed: f>>6&1 != 0,
		op:         f >> 7 & 3,
		defPixel:   f >> 9 & 1,
		dsOffset:   f >> 10 & 0x1f,
		rtemplate:  f >> 15 & 1,
	}
	if p.dsOffset >= 16 {
		p.dsOffset -= 32
	}
	var hf int
	if p.huff {
		if hf, ok = s.u16(); !ok {
			return false
		}
	}
	if p.refine && p.rtemplate == 0 {
		for i := range 4 {
			if p.rat[i], ok = s.i8(); !ok {
				return false
			}
		}
	}
	if p.instances, ok = s.u32(); !ok {
		return false
	}
	// PDFium's bound: an instance takes at least a quarter of a bit.
	if int64(p.instances) > 32*int64(len(s.b)) {
		return false
	}
	if p.syms, _, ok = c.symbolsOf(seg); !ok {
		return false
	}
	if p.huff {
		if p.symCodes, ok = symbolCodes(s, len(p.syms)); !ok {
			return false
		}
		s.align()
		sel := func(v int, std ...int) *huffTable {
			if v < len(std) && std[v] > 0 {
				return stdTables[std[v]]
			}
			return nil
		}
		fields := []struct {
			v   int
			std []int
			t   **huffTable
		}{
			{hf & 3, []int{6, 7, 0}, &p.fs},
			{hf >> 2 & 3, []int{8, 9, 10}, &p.ds},
			{hf >> 4 & 3, []int{11, 12, 13}, &p.dt},
			{hf >> 6 & 3, []int{14, 15, 0}, &p.rdw},
			{hf >> 8 & 3, []int{14, 15, 0}, &p.rdh},
			{hf >> 10 & 3, []int{14, 15, 0}, &p.rdx},
			{hf >> 12 & 3, []int{14, 15, 0}, &p.rdy},
			{hf >> 14 & 1, []int{1}, &p.rsize},
		}
		custom := 0
		for _, fl := range fields {
			if fl.v < len(fl.std) && fl.std[fl.v] == 0 {
				return false
			}
			t := sel(fl.v, fl.std...)
			if t == nil {
				if t = c.referredTable(seg, custom); t == nil {
					return false
				}
				custom++
			}
			*fl.t = t
		}
	}
	var grCx []cx
	if p.refine {
		grCx = make([]cx, refContextSize(p.rtemplate))
	}
	var b *bitmap
	if p.huff {
		if b, ok = c.decodeTextHuff(s, p, grCx); !ok {
			return false
		}
		s.align()
	} else {
		d := newArith(s)
		if b, ok = c.decodeTextArith(d, p, grCx, newTextState(ceilLog2(len(p.syms)))); !ok {
			return false
		}
		if c.spend(d.count) != nil {
			return false
		}
		s.align()
		s.skip(2)
	}
	return c.place(seg, ri, b, seg.typ == 4)
}
