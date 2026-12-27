package h264

// leftRows is FFmpeg's left_block_options: for each way the left pair can
// border the macroblock, the row of 4×4 blocks of the left neighbour next
// to each row of the macroblock, rows 0 and 1 taken from s.left and rows
// 2 and 3 from s.leftBot.
var leftRows = [4][4]int{{0, 1, 2, 3}, {2, 2, 3, 3}, {0, 0, 1, 1}, {0, 2, 0, 2}}

// leftRowsC is the same for the two rows of 4:2:0 chroma blocks.
var leftRowsC = [4][2]int{{0, 1}, {1, 1}, {0, 0}, {0, 0}}

// fillNeighboursMBAFF is fill_decode_neighbors for a macroblock of an
// MBAFF frame, whose neighbours depend on which pairs are field pairs
// (6.4.10).
func (d *Decoder) fillNeighboursMBAFF() {
	s := &d.s
	w := d.mbW
	a := s.addr
	x := s.mbX
	typ := d.cur.mbType
	frame := func(n int) bool { return n < 0 || typ[n]&mbInterlaced == 0 }
	top := a - w
	if s.mbField {
		top -= w
	}
	topLeft, topRight := top-1, top+1
	left, leftBot := a-1, a-1
	leftField := x > 0 && !frame(a-1)
	opt := 0
	s.topLeftMid = false
	if s.mbY&1 == 1 {
		if leftField != s.mbField {
			left, leftBot = a-w-1, a-w-1
			if s.mbField {
				leftBot += w
				opt = 3
			} else {
				topLeft += w
				s.topLeftMid = true
				opt = 1
			}
		}
	} else {
		if s.mbField {
			if frame(top - 1) {
				topLeft += w
			}
			if frame(top + 1) {
				topRight += w
			}
			if frame(top) {
				top += w
			}
		}
		if leftField != s.mbField {
			if s.mbField {
				leftBot += w
				opt = 3
			} else {
				opt = 2
			}
		}
	}
	avail := func(n int) int {
		if n >= 0 && d.sliceTable[n] == s.num {
			return n
		}
		return -1
	}
	s.left, s.leftBot, s.topLeft, s.topRight = -1, -1, -1, -1
	if x > 0 {
		if s.left = avail(left); s.left >= 0 {
			s.leftBot = leftBot
		}
		s.topLeft = avail(topLeft)
	}
	s.top = avail(top)
	if x < w-1 {
		s.topRight = avail(topRight)
	}
	s.leftOpt = opt
	s.leftBlock = [2]int{leftRows[opt][0] &^ 1, leftRows[opt][2] &^ 1}
	d.loadCaches()
}

// mapF2F is the MAP_F2F of fill_decode_caches: the motion of the
// neighbours of an MBAFF macroblock taken to the frame or field units of
// the macroblock.
func (s *slice) mapF2F(l int) {
	rc, mc, md := &s.refCache[l], &s.mvCache[l], &s.mvdCache[l]
	types := [10]uint32{s.topLeftType, s.topType, s.topType, s.topType, s.topType, s.topRightType,
		s.leftType, s.leftType, s.leftBotType, s.leftBotType}
	idxs := [10]int{c8(-1, -1), c8(0, -1), c8(1, -1), c8(2, -1), c8(3, -1), c8(4, -1),
		c8(-1, 0), c8(-1, 1), c8(-1, 2), c8(-1, 3)}
	for i, idx := range idxs {
		if rc[idx] < 0 || (types[i]&mbInterlaced != 0) == s.mbField {
			continue
		}
		if s.mbField {
			rc[idx] *= 2
			mc[idx][1] /= 2
			md[idx][1] >>= 1
		} else {
			rc[idx] >>= 1
			mc[idx][1] *= 2
			md[idx][1] <<= 1
		}
	}
}

// diagonalMBAFF is the MBAFF part of fetch_diagonal_mv: a partition at
// the left edge, below the top row, whose top-right block is not
// available takes in place of it a block of the left pair when that pair
// is not coded as this macroblock is.
func (s *slice) diagonalMBAFF(idx, part, l int) (int8, mvec, bool) {
	if s.refCache[l][idx-8+part] != refNA || idx < c8(0, 1) || idx&7 != 4 || s.refCache[l][c8(-1, 0)] == refNA {
		return 0, mvec{}, false
	}
	leftField := s.leftType&mbInterlaced != 0
	var n, y4 int
	switch {
	case !s.mbField && leftField:
		n = s.left + s.mbW
		y4 = (s.mbY&1)*2 + idx>>5
	case s.mbField && !leftField:
		n = s.left
		if idx >= c8(0, 3) {
			n = s.leftBot
		}
		y4 = (idx >> 2) & 3
	default:
		return 0, mvec{}, false
	}
	p := s.pic
	if !listUsed(p.mbType[n], l) {
		return refUnused, mvec{}, true
	}
	mv := p.mv[l][n*16+y4*4+3]
	r := p.ref[l][n*4+1+y4&^1]
	if s.mbField {
		mv[1] /= 2
		r *= 2
	} else {
		mv[1] *= 2
		r >>= 1
	}
	return r, mv, true
}
