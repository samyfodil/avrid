package h264

// fillNeighbours finds the neighbours of the macroblock at s.addr (6.4.9)
// and loads what decoding it needs of them into the caches, as FFmpeg's
// fill_decode_neighbors and fill_decode_caches do.
func (d *Decoder) fillNeighbours() {
	s := &d.s
	if s.mbaff {
		d.fillNeighboursMBAFF()
		return
	}
	step := d.mbW
	if d.structure != picFrame {
		step *= 2
	}
	a := s.addr
	avail := func(n int) int {
		if n >= 0 && d.sliceTable[n] == s.num {
			return n
		}
		return -1
	}
	s.left, s.top, s.topLeft, s.topRight = -1, -1, -1, -1
	if s.mbX > 0 {
		s.left = avail(a - 1)
	}
	s.leftBot, s.leftOpt, s.leftBlock = s.left, 0, [2]int{0, 2}
	s.topLeftMid = false
	if a-step >= 0 {
		s.top = avail(a - step)
		if s.mbX > 0 {
			s.topLeft = avail(a - step - 1)
		}
		if s.mbX < d.mbW-1 {
			s.topRight = avail(a - step + 1)
		}
	}
	d.loadCaches()
}

func (d *Decoder) typeOf(n int) uint32 {
	if n < 0 {
		return 0
	}
	return d.cur.mbType[n]
}

// loadCaches fills the caches from the neighbours s.left, s.leftBot,
// s.top, s.topLeft and s.topRight, as fill_decode_caches does.
func (d *Decoder) loadCaches() {
	s := &d.s
	cur := d.cur
	s.leftType, s.leftBotType = d.typeOf(s.left), d.typeOf(s.leftBot)
	s.topType = d.typeOf(s.top)
	s.topLeftType, s.topRightType = d.typeOf(s.topLeft), d.typeOf(s.topRight)
	rows := &leftRows[s.leftOpt]
	leftOf := func(y int) int {
		if y < 2 {
			return s.left
		}
		return s.leftBot
	}
	constrained := d.pps.constrainedIntr
	ok := func(n int) bool {
		return n >= 0 && (!constrained || cur.mbType[n]&mbIntra != 0)
	}
	s.topSamples = ok(s.top)
	s.topLeftSamples, s.topRightSamples = ok(s.topLeft), ok(s.topRight)
	s.leftSamplesTop, s.leftSamplesBot = ok(s.left), ok(s.left)
	if s.mbaff && s.mbField != (s.leftType&mbInterlaced != 0) {
		if s.mbField {
			s.leftSamplesBot = ok(s.leftBot)
		} else if s.left >= 0 && !ok(s.left+d.mbW) {
			s.leftSamplesTop, s.leftSamplesBot = false, false
		}
	}
	s.leftSamples = s.leftSamplesTop && s.leftSamplesBot

	// Intra 4×4 and 8×8 prediction modes.
	for i := range 4 {
		var m int8 = -1
		if ok(s.top) {
			m = 2
			if s.topType&mbIntra4x4 != 0 {
				m = d.i4Tab[s.top*16+12+i]
			}
		}
		s.i4Cache[c8(i, -1)] = m
		m = -1
		if n := leftOf(i); ok(n) {
			m = 2
			if cur.mbType[n]&mbIntra4x4 != 0 {
				m = d.i4Tab[n*16+4*rows[i]+3]
			}
		}
		s.i4Cache[c8(-1, i)] = m
	}

	// Coefficient counts.
	for p := range 3 {
		bw, bh := 4, 4
		if p > 0 {
			switch d.chroma {
			case 0:
				continue
			case 1:
				bw, bh = 2, 2
			case 2:
				bw, bh = 2, 4
			}
		}
		for x := range bw {
			v := uint8(nzNA)
			if s.top >= 0 {
				v = d.nzTab[s.top*48+p*16+(bh-1)*bw+x]
			}
			s.nzCache[p][c8(x, -1)] = v
		}
		for y := range bh {
			n, r := leftOf(y), rows[y]
			if bh == 2 {
				n, r = leftOf(2*y), leftRowsC[s.leftOpt][y]
			}
			v := uint8(nzNA)
			if n >= 0 {
				v = d.nzTab[n*48+p*16+r*bw+bw-1]
			}
			s.nzCache[p][c8(-1, y)] = v
		}
	}

	if d.s.sh.nos == sliceI {
		return
	}
	// Motion.
	for l := range s.sh.listCount {
		rc, mc, md := &s.refCache[l], &s.mvCache[l], &s.mvdCache[l]
		load := func(n, bx, by, idx int) {
			switch {
			case n < 0:
				rc[idx], mc[idx], md[idx] = refNA, mvec{}, [2]uint8{}
			case cur.mbType[n]&mbIntra != 0:
				rc[idx], mc[idx], md[idx] = refUnused, mvec{}, [2]uint8{}
			default:
				rc[idx] = cur.ref[l][n*4+by/2*2+bx/2]
				mc[idx] = cur.mv[l][n*16+by*4+bx]
				md[idx] = d.mvdTab[(n*2+l)*16+by*4+bx]
			}
		}
		for x := range 4 {
			load(s.top, x, 3, c8(x, -1))
		}
		for y := range 4 {
			load(leftOf(y), 3, rows[y], c8(-1, y))
		}
		if s.topLeftMid {
			load(s.topLeft, 3, 1, c8(-1, -1))
		} else {
			load(s.topLeft, 3, 3, c8(-1, -1))
		}
		load(s.topRight, 0, 3, c8(4, -1))
		if s.mbaff {
			s.mapF2F(l)
		}
		rc[c8(2, 0)], rc[c8(2, 2)] = refNA, refNA
		rc[c8(4, 0)], rc[c8(4, 1)], rc[c8(4, 2)] = refNA, refNA, refNA
	}
	if s.sh.nos == sliceB {
		for y := range 4 {
			for x := range 4 {
				s.dirCache[c8(x, y)] = 0
			}
		}
		for i := range 2 {
			var v uint8
			if s.top >= 0 && s.topType&mbIntra == 0 {
				v = d.dirTab[s.top*4+2+i]
			}
			s.dirCache[c8(2*i, -1)] = v
			v = 0
			if n := leftOf(2 * i); n >= 0 && cur.mbType[n]&mbIntra == 0 {
				v = d.dirTab[n*4+rows[2*i]&^1+1]
			}
			s.dirCache[c8(-1, 2*i)] = v
		}
	}
}

// writeBack stores what later macroblocks, deblocking and later pictures
// need of the macroblock just decoded.
func (d *Decoder) writeBack() {
	s := &d.s
	a := s.addr
	cur := d.cur
	cur.mbType[a] = s.typ
	d.sliceTable[a] = s.num
	d.qpTab[a] = uint8(s.qp)
	d.cbpTab[a] = uint16(s.cbp | s.cbpHi)
	d.chromaTab[a] = uint8(s.chromaPred)
	for p := range 3 {
		bw, bh := 4, 4
		if p > 0 {
			switch d.chroma {
			case 0:
				continue
			case 1:
				bw, bh = 2, 2
			case 2:
				bw, bh = 2, 4
			}
		}
		nz := d.nzTab[a*48+p*16:]
		for y := range bh {
			copy(nz[y*bw:y*bw+bw], s.nzCache[p][c8(0, y):])
		}
	}
	if s.typ&mbIntra4x4 != 0 {
		m := d.i4Tab[a*16:]
		for y := range 4 {
			copy(m[y*4:y*4+4], s.i4Cache[c8(0, y):])
		}
	}
	for l := range 2 {
		mv := cur.mv[l][a*16 : a*16+16]
		rf := cur.ref[l][a*4 : a*4+4]
		md := d.mvdTab[(a*2+l)*16 : (a*2+l)*16+16]
		if s.typ&mbIntra != 0 || l >= s.sh.listCount {
			clear(mv)
			clear(md)
			for i := range rf {
				rf[i] = refUnused
			}
			continue
		}
		for y := range 4 {
			copy(mv[y*4:y*4+4], s.mvCache[l][c8(0, y):])
			copy(md[y*4:y*4+4], s.mvdCache[l][c8(0, y):])
		}
		for y := range 2 {
			for x := range 2 {
				rf[y*2+x] = s.refCache[l][c8(2*x, 2*y)]
			}
		}
	}
	if s.sh.nos == sliceB {
		for i := range 4 {
			var v uint8
			if s.typ&mbDirect2 != 0 || s.typ&mb8x8 != 0 && s.sub[i]&mbDirect2 != 0 {
				v = 1
			}
			d.dirTab[a*4+i] = v
		}
	}
}

// writeBackPCM stores an I_PCM macroblock.
func (d *Decoder) writeBackPCM() {
	s := &d.s
	q := s.qp
	s.qp = 0
	qc := s.qpc
	s.qpc = [2]int{d.chromaQP(0, 0), d.chromaQP(1, 0)}
	d.writeBack()
	s.qp, s.qpc = q, qc
}

// clearNZ marks every block of the macroblock as without coefficients.
func (d *Decoder) clearNZ() {
	s := &d.s
	for p := range 3 {
		for y := range 4 {
			for x := range 4 {
				s.nzCache[p][c8(x, y)] = 0
			}
		}
	}
}

func (s *slice) fillRef(l, idx, w, h, v int) {
	c := &s.refCache[l]
	for y := range h {
		row := c[idx+y*8 : idx+y*8+w]
		for x := range row {
			row[x] = int8(v)
		}
	}
}

func (s *slice) fillMV(l, idx, w, h int, v mvec) {
	c := &s.mvCache[l]
	for y := range h {
		row := c[idx+y*8 : idx+y*8+w]
		for x := range row {
			row[x] = v
		}
	}
}

func (s *slice) fillMVD(l, idx, w, h int, v [2]uint8) {
	c := &s.mvdCache[l]
	for y := range h {
		row := c[idx+y*8 : idx+y*8+w]
		for x := range row {
			row[x] = v
		}
	}
}

// decodeSkip decodes a P_Skip or B_Skip macroblock.
func (d *Decoder) decodeSkip() {
	s := &d.s
	d.fillNeighbours()
	s.cbp, s.cbpHi = 0, 0
	s.transform8 = false
	s.chromaPred = 0
	s.lastDQ = 0
	d.clearNZ()
	if s.sh.nos == sliceB {
		s.typ = mbSkip | mbDirect2 | mbL0L1
		if s.mbField {
			s.typ |= mbInterlaced
		}
		d.predDirect(s.typ)
		s.typ = s.directType
	} else {
		s.typ = mb16x16 | mbP0L0 | mbSkip
		if s.mbField {
			s.typ |= mbInterlaced
		}
		d.predPSkip()
	}
	for l := range 2 {
		s.fillMVD(l, c8(0, 0), 4, 4, [2]uint8{})
	}
	d.reconstruct()
	d.writeBack()
}
