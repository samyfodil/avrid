package jbig2

// symbolParams holds a symbol dictionary decoding procedure's parameters
// (T.88 §6.5.2, Table 13).
type symbolParams struct {
	huff, refagg        bool
	template            int
	rtemplate           int
	at                  [8]int
	rat                 [4]int
	numEx, numNew       uint32
	in                  []*bitmap
	dh, dw, bmsize, agg *huffTable
}

// sub is the w by h part of b from x, y; pixels outside b are 0. An
// empty size gives an empty bitmap.
func (c *ctx) sub(b *bitmap, x, y, w, h int) *bitmap {
	if w <= 0 || h <= 0 {
		return &bitmap{}
	}
	r, err := c.newBitmap(w, h)
	if err != nil {
		return nil
	}
	r.compose(b, -x, -y, opReplace)
	return r
}

// aggregate is the text region a symbol made of refagg instances is
// decoded with (T.88 §6.5.8.2.1, Table 17).
func aggregate(p *symbolParams, w, h int, n uint32, syms []*bitmap) *text {
	return &text{
		w: w, h: h, refine: true, strips: 1, instances: n, syms: syms,
		corner: cornerTopLeft, op: opOr, rtemplate: p.rtemplate, rat: p.rat,
		fs: stdTables[6], ds: stdTables[8], dt: stdTables[11], rdw: stdTables[15],
		rdh: stdTables[15], rdx: stdTables[15], rdy: stdTables[15], rsize: stdTables[1],
	}
}

// exported reads the export flags (T.88 §6.5.10) and is the symbols they
// keep.
func (c *ctx) exported(p *symbolParams, newSyms []*bitmap, run func() (int, bool)) ([]*bitmap, bool) {
	total := len(p.in) + int(p.numNew)
	flags := make([]bool, total)
	cur := false
	var ex int64
	for i := 0; i < total; {
		if c.spend(1) != nil {
			return nil, false
		}
		n, ok := run()
		if !ok {
			return nil, false
		}
		r := int64(uint32(n))
		if int64(i)+r > int64(total) {
			return nil, false
		}
		if cur {
			ex += r
		}
		for k := range int(r) {
			flags[i+k] = cur
		}
		i += int(r)
		cur = !cur
	}
	if ex > int64(p.numEx) {
		return nil, false
	}
	var out []*bitmap
	for i, f := range flags {
		if !f || len(out) >= int(p.numEx) {
			continue
		}
		if i < len(p.in) {
			out = append(out, p.in[i])
		} else {
			out = append(out, newSyms[i-len(p.in)])
		}
	}
	return out, true
}

// decodeSymbolsArith is T.88 §6.5.5 with arithmetic coding, as PDFium's
// CJBig2_SDDProc::DecodeArith: a symbol of no width or height is kept as
// none.
func (c *ctx) decodeSymbolsArith(d *arith, p *symbolParams, gbCx, grCx []cx) ([]*bitmap, bool) {
	var dh, dw, ai, ex intDecoder
	st := newTextState(ceilLog2(len(p.in) + int(p.numNew)))
	newSyms := make([]*bitmap, p.numNew)
	hc, n := int64(0), uint32(0)
	symbol := func(i int) *bitmap {
		if i < len(p.in) {
			return p.in[i]
		}
		return newSyms[i-len(p.in)]
	}
	for n < p.numNew {
		v, _ := dh.decode(d)
		hc += int64(v)
		if hc < 0 || hc > maxImageSide {
			return nil, false
		}
		var w int64
		for {
			if c.spend(1+int(d.count)) != nil {
				return nil, false
			}
			d.count = 0
			v, ok := dw.decode(d)
			if !ok {
				break
			}
			if n >= p.numNew {
				return nil, false
			}
			w += int64(v)
			if w < 0 || w > maxImageSide {
				return nil, false
			}
			if hc == 0 || w == 0 {
				n++
				continue
			}
			var b *bitmap
			if !p.refagg {
				g := &generic{w: int(w), h: int(hc), template: p.template, at: p.at}
				var rows int
				var err error
				if b, rows, err = c.decodeArith(d, g, gbCx); err != nil || rows < g.h {
					return nil, false
				}
			} else {
				agg, _ := ai.decode(d)
				switch k := uint32(agg); {
				case k > 1:
					syms := append(append([]*bitmap(nil), p.in...), newSyms[:n]...)
					var ok bool
					if b, ok = c.decodeTextArith(d, aggregate(p, int(w), int(hc), k, syms), grCx, st); !ok {
						return nil, false
					}
				case k == 1:
					id := st.id.decode(d)
					if id >= len(p.in)+int(n) {
						return nil, false
					}
					ref := symbol(id)
					rdx, _ := st.rdx.decode(d)
					rdy, _ := st.rdy.decode(d)
					if ref == nil {
						return nil, false
					}
					var err error
					g := &refinement{w: int(w), h: int(hc), template: p.rtemplate, ref: ref, dx: rdx, dy: rdy, at: p.rat}
					if b, err = c.decodeRefine(d, g, grCx); err != nil {
						return nil, false
					}
				}
			}
			newSyms[n] = b
			n++
		}
	}
	return c.exported(p, newSyms, func() (int, bool) {
		v, _ := ex.decode(d)
		return v, true
	})
}

// decodeSymbolsHuff is T.88 §6.5.5 with Huffman coding, as PDFium's
// CJBig2_SDDProc::DecodeHuffman.
func (c *ctx) decodeSymbolsHuff(s *stream, p *symbolParams, grCx []cx) ([]*bitmap, bool) {
	newSyms := make([]*bitmap, p.numNew)
	widths := make([]int, p.numNew)
	codeLen := max(1, ceilLog2(len(p.in)+int(p.numNew)))
	hc, n := int64(0), uint32(0)
	for n < p.numNew {
		v, res := p.dh.decode(s)
		if res != huffOK {
			return nil, false
		}
		hc += int64(v)
		if hc < 0 || hc > maxImageSide {
			return nil, false
		}
		var w, total int64
		first := n
		for {
			if c.spend(1) != nil {
				return nil, false
			}
			v, res := p.dw.decode(s)
			if res == huffOOB {
				break
			}
			if res != huffOK || n >= p.numNew {
				return nil, false
			}
			w += int64(v)
			if w < 0 || w > maxImageSide {
				return nil, false
			}
			total += w
			if hc == 0 || w == 0 {
				n++
				continue
			}
			if p.refagg {
				agg, res := p.agg.decode(s)
				if res != huffOK {
					return nil, false
				}
				var b *bitmap
				switch k := uint32(agg); {
				case k > 1:
					syms := append(append([]*bitmap(nil), p.in...), newSyms[:n]...)
					codes := make([]int, len(syms))
					for i := range codes {
						codes[i] = codeLen
					}
					t := aggregate(p, int(w), int(hc), k, syms)
					t.huff = true
					var ok bool
					if t.symCodes, ok = lengthTable(codes); !ok {
						return nil, false
					}
					if b, ok = c.decodeTextHuff(s, t, grCx); !ok {
						return nil, false
					}
				case k == 1:
					// Chrome 143's PDFium reads the symbol ID bit by bit
					// against an ID it can never match
					// (CJBig2_SDDProc::DecodeHuffman), and fails.
					return nil, false
				}
				newSyms[n] = b
			} else {
				widths[n] = int(w)
			}
			n++
		}
		if p.refagg {
			continue
		}
		size, res := p.bmsize.decode(s)
		if res != huffOK {
			return nil, false
		}
		s.align()
		var coll *bitmap
		if size == 0 {
			// An uncompressed collective bitmap (T.88 §6.5.9).
			if total > maxImageSide {
				return nil, false
			}
			stride := int((total + 7) / 8)
			if int64(s.left()) < int64(stride)*hc {
				return nil, false
			}
			if total > 0 && hc > 0 {
				var err error
				if coll, err = c.newBitmap(int(total), int(hc)); err != nil {
					return nil, false
				}
				for y := range int(hc) {
					copy(coll.row(y), s.b[s.i:s.i+stride])
					s.skip(stride)
				}
			} else {
				coll = &bitmap{}
			}
		} else {
			var err error
			if validSize(int(total), int(hc)) {
				if coll, err = c.decodeMMR(s, int(total), int(hc)); err != nil {
					return nil, false
				}
			}
			s.align()
		}
		if coll == nil {
			continue
		}
		x := 0
		for i := first; i < n; i++ {
			if newSyms[i] = c.sub(coll, x, 0, widths[i], int(hc)); newSyms[i] == nil {
				return nil, false
			}
			x += widths[i]
		}
	}
	return c.exported(p, newSyms, func() (int, bool) {
		v, res := stdTables[1].decode(s)
		return v, res == huffOK
	})
}

// symbolDict reads a symbol dictionary segment (T.88 §7.4.2), as
// PDFium's ParseSymbolDict.
func (c *ctx) symbolDict(s *stream, seg *segment) bool {
	f, ok := s.u16()
	if !ok {
		return false
	}
	p := &symbolParams{
		huff:      f&1 != 0,
		refagg:    f>>1&1 != 0,
		template:  f >> 10 & 3,
		rtemplate: min(f>>12&3, 1),
	}
	if !p.huff {
		n := 2
		if p.template == 0 {
			n = 8
		}
		for i := range n {
			if p.at[i], ok = s.i8(); !ok {
				return false
			}
		}
	}
	if p.refagg && p.rtemplate == 0 {
		for i := range 4 {
			if p.rat[i], ok = s.i8(); !ok {
				return false
			}
		}
	}
	var ok1, ok2 bool
	p.numEx, ok1 = s.u32()
	p.numNew, ok2 = s.u32()
	if !ok1 || !ok2 || p.numEx > maxSymbols || p.numNew > maxSymbols {
		return false
	}
	var last *segment
	if p.in, last, ok = c.symbolsOf(seg); !ok {
		return false
	}
	if p.huff {
		dh, dw := f>>2&3, f>>4&3
		if dh == 2 || dw == 2 {
			return false
		}
		custom := 0
		pick := func(v int, std ...int) *huffTable {
			if v < len(std) {
				return stdTables[std[v]]
			}
			t := c.referredTable(seg, custom)
			custom++
			return t
		}
		p.dh = pick(dh, 4, 5)
		p.dw = pick(dw, 2, 3)
		p.bmsize = pick(f>>6&1, 1)
		if p.refagg {
			p.agg = pick(f>>7&1, 1)
		}
		if p.dh == nil || p.dw == nil || p.bmsize == nil || p.refagg && p.agg == nil {
			return false
		}
	}
	var gbCx, grCx []cx
	if f&0x100 != 0 && last != nil {
		if !p.huff {
			if len(last.gbCx) != contextSize(p.template) {
				return false
			}
			gbCx = append([]cx(nil), last.gbCx...)
		}
		if p.refagg {
			if len(last.grCx) != refContextSize(p.rtemplate) {
				return false
			}
			grCx = append([]cx(nil), last.grCx...)
		}
	} else {
		if !p.huff {
			gbCx = make([]cx, contextSize(p.template))
		}
		if p.refagg {
			grCx = make([]cx, refContextSize(p.rtemplate))
		}
	}
	if !p.huff {
		d := newArith(s)
		if seg.symbols, ok = c.decodeSymbolsArith(d, p, gbCx, grCx); !ok || c.spend(d.count) != nil {
			return false
		}
		s.align()
		s.skip(2)
	} else {
		if seg.symbols, ok = c.decodeSymbolsHuff(s, p, grCx); !ok {
			return false
		}
		s.align()
	}
	if f&0x200 != 0 {
		seg.gbCx, seg.grCx = gbCx, grCx
	}
	return true
}

// patternDict reads a pattern dictionary segment (T.88 §7.4.5, §6.7).
func (c *ctx) patternDict(s *stream, seg *segment) bool {
	f, ok1 := s.u8()
	pw, ok2 := s.u8()
	ph, ok3 := s.u8()
	gray, ok4 := s.u32()
	if !ok1 || !ok2 || !ok3 || !ok4 || gray > maxPatternGray {
		return false
	}
	w := (int(gray) + 1) * pw
	if w > maxImageSide || !validSize(w, ph) {
		return false
	}
	var coll *bitmap
	if f&1 != 0 {
		var err error
		if coll, err = c.decodeMMR(s, w, ph); err != nil {
			return false
		}
		s.align()
	} else {
		g := &generic{w: w, h: ph, template: f >> 1 & 3, at: [8]int{-pw, 0, -3, -1, 2, -2, -2, -2}}
		d := newArith(s)
		var err error
		if coll, _, err = c.decodeArith(d, g, make([]cx, contextSize(g.template))); err != nil || c.spend(d.count) != nil {
			return false
		}
		s.align()
		s.skip(2)
	}
	seg.patterns = make([]*bitmap, gray+1)
	for i := range seg.patterns {
		if seg.patterns[i] = c.sub(coll, pw*i, 0, pw, ph); seg.patterns[i] == nil {
			return false
		}
	}
	return true
}

// halftoneRegion reads a halftone region segment (T.88 §7.4.6, §6.6), as
// PDFium's ParseHalftoneRegion.
func (c *ctx) halftoneRegion(s *stream, seg *segment) bool {
	ri, ok := readRegion(s)
	if !ok {
		return false
	}
	f, ok1 := s.u8()
	gw, ok2 := s.u32()
	gh, ok3 := s.u32()
	gx, ok4 := s.u32()
	gy, ok5 := s.u32()
	rx, ok6 := s.u16()
	ry, ok7 := s.u16()
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
		return false
	}
	hgw, hgh := int(int32(gw)), int(int32(gh))
	if !validSize(hgw, hgh) || !validSize(ri.w, ri.h) || len(seg.referred) != 1 {
		return false
	}
	pd := c.find(seg.referred[0])
	if pd == nil || pd.typ != 16 || len(pd.patterns) == 0 {
		return false
	}
	pats := pd.patterns
	pw, ph := pats[0].w, pats[0].h
	mmr := f&1 != 0
	template := f >> 1 & 3
	// Chrome 143's PDFium takes the operator's three bits as they are;
	// 5 to 7 combine nothing.
	op := f >> 4 & 7
	bpp := 1
	for 1<<bpp < len(pats) {
		bpp++
	}
	planes := make([]*bitmap, bpp)
	hx, hy := int64(int32(gx)), int64(int32(gy))
	// The grid position of cell mg, ng (T.88 §6.6.5.2).
	cell := func(mg, ng int) (int64, int64) {
		return (hx + int64(mg)*int64(ry) + int64(ng)*int64(rx)) >> 8, (hy + int64(mg)*int64(rx) - int64(ng)*int64(ry)) >> 8
	}
	if mmr {
		for j := bpp - 1; j >= 0; j-- {
			b, err := c.decodeMMR(s, hgw, hgh)
			if err != nil {
				return false
			}
			s.align()
			s.skip(3)
			if j < bpp-1 {
				b.compose(planes[j+1], 0, 0, opXor)
			}
			planes[j] = b
		}
	} else {
		var skip *bitmap
		if f>>3&1 != 0 {
			var err error
			if skip, err = c.newBitmap(hgw, hgh); err != nil {
				return false
			}
			for mg := range hgh {
				for ng := range hgw {
					x, y := cell(mg, ng)
					if x+int64(pw) <= 0 || x >= int64(ri.w) || y+int64(ph) <= 0 || y >= int64(ri.h) {
						skip.set(ng, mg, 1)
					}
				}
			}
		}
		g := &generic{w: hgw, h: hgh, template: template, skip: skip, at: [8]int{3, -1, -3, -1, 2, -2, -2, -2}}
		if template >= 2 {
			g.at[0] = 2
		}
		cxs := make([]cx, contextSize(template))
		d := newArith(s)
		for j := bpp - 1; j >= 0; j-- {
			b, _, err := c.decodeArith(d, g, cxs)
			if err != nil {
				return false
			}
			if j < bpp-1 {
				b.compose(planes[j+1], 0, 0, opXor)
			}
			planes[j] = b
		}
		if c.spend(d.count) != nil {
			return false
		}
	}
	r, err := c.newBitmap(ri.w, ri.h)
	if err != nil {
		return false
	}
	r.fill(f >> 7 & 1)
	for mg := range hgh {
		for ng := range hgw {
			gray := 0
			for i, p := range planes {
				gray |= p.get(ng, mg) << i
			}
			x, y := cell(mg, ng)
			if op > opReplace {
				if c.spend(1) != nil {
					return false
				}
				continue
			}
			if c.spend(1+r.compose(pats[min(gray, len(pats)-1)], int(x), int(y), op)) != nil {
				return false
			}
		}
	}
	if !mmr {
		s.align()
		s.skip(2)
	}
	return c.place(seg, ri, r, seg.typ == 20)
}
