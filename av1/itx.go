package av1

// dcQ is dc_q( qindex + delta ) of spec 7.12.2. With qindex equal to
// get_qindex( 0, segment_id ) and delta the plane's DeltaQYDc, DeltaQUDc or
// DeltaQVDc it is get_dc_quant( plane ).
func dcQ(qindex, delta, bitDepth int) int32 {
	return int32(dcQlookup[(bitDepth-8)>>1][min(max(qindex+delta, 0), 255)])
}

// acQ is ac_q( qindex + delta ) of spec 7.12.2. With qindex equal to
// get_qindex( 0, segment_id ) and delta 0 for luma, DeltaQUAc or DeltaQVAc
// for chroma it is get_ac_quant( plane ).
func acQ(qindex, delta, bitDepth int) int32 {
	return int32(acQlookup[(bitDepth-8)>>1][min(max(qindex+delta, 0), 255)])
}

// txParams holds the inputs of the reconstruct process (spec 7.12.3) other
// than the coefficients, fixed for one plane of a block.
type txParams struct {
	dcQ, acQ     int32 // get_dc_quant( plane ), get_ac_quant( plane )
	qmLevel      int   // SegQMLevel[ plane ][ segment_id ]
	usingQmatrix bool  // using_qmatrix
	chroma       bool  // plane > 0
	lossless     bool  // Lossless
	bitDepth     int   // BitDepth
}

// itx is the working storage of reconstruct, one per goroutine. The zero
// value is ready to use.
type itx struct {
	res [64 * 64]int32 // Residual, row-major with stride w
	col [64]int32
}

// 1D transform kinds of the row (horizontal) and column (vertical) passes of
// spec 7.13.3, indexed by PlaneTxType.
const (
	itxDct = iota
	itxAdst
	itxIdentity
)

var (
	itxRowKind = [txTypes]uint8{
		dctDct: itxDct, adstDct: itxDct, flipadstDct: itxDct, hDct: itxDct,
		dctAdst: itxAdst, adstAdst: itxAdst, dctFlipadst: itxAdst, flipadstFlipadst: itxAdst,
		adstFlipadst: itxAdst, flipadstAdst: itxAdst, hAdst: itxAdst, hFlipadst: itxAdst,
		idtx: itxIdentity, vDct: itxIdentity, vAdst: itxIdentity, vFlipadst: itxIdentity,
	}
	itxColKind = [txTypes]uint8{
		dctDct: itxDct, dctAdst: itxDct, dctFlipadst: itxDct, vDct: itxDct,
		adstDct: itxAdst, adstAdst: itxAdst, flipadstDct: itxAdst, flipadstFlipadst: itxAdst,
		adstFlipadst: itxAdst, flipadstAdst: itxAdst, vAdst: itxAdst, vFlipadst: itxAdst,
		idtx: itxIdentity, hDct: itxIdentity, hAdst: itxIdentity, hFlipadst: itxIdentity,
	}
	itxFlipUD = [txTypes]bool{flipadstDct: true, flipadstAdst: true, vFlipadst: true, flipadstFlipadst: true}
	itxFlipLR = [txTypes]bool{dctFlipadst: true, adstFlipadst: true, hFlipadst: true, flipadstFlipadst: true}
)

// reconstruct is the reconstruct process of spec 7.12.3: it dequantizes coef,
// applies the 2D inverse transform of spec 7.13.3 and adds the residual to
// dst with Clip1.
//
// dst holds the transform block's top-left sample at dst[0], rows stride
// samples apart. coef is the spec's Quant array: coef[i*tw+j] is the
// coefficient of row i (vertical frequency) and column j (horizontal
// frequency), tw = Min( 32, w ), for i < Min( 32, h ); 64-point transforms
// only have these top-left 32x32 coefficients. reconstruct zeroes the entries
// it reads so the buffer can be reused.
//
// eob is the number of coefficients coded (the spec's eob): 0 leaves dst
// unchanged and 1 means only coef[0] may be nonzero, as every scan starts
// there. Other values are not relied on.
//
// Like dav1d's inv_txfm_add_c, rows of zero coefficients skip the row
// transform and a DC-only DCT_DCT block is reduced to one value; both give
// the spec's result exactly.
func reconstruct[T pixel](s *itx, dst []T, stride int, coef []int32, eob, txSz, txType int, p *txParams) {
	if eob <= 0 {
		return
	}
	log2W, log2H := int(txWidthLog2[txSz]), int(txHeightLog2[txSz])
	w, h := 1<<log2W, 1<<log2H
	tw, th := min(32, w), min(32, h)
	bd := p.bitDepth

	var qm []uint8
	if p.usingQmatrix && txType < idtx && p.qmLevel < 15 {
		c := 0
		if p.chroma {
			c = 1
		}
		off := int(qmOffset[txSz])
		qm = quantizerMatrix[p.qmLevel][c][off : off+tw*th]
	}
	dqShift := 0
	switch txSz {
	case tx32x32, tx16x32, tx32x16, tx16x64, tx64x16:
		dqShift = 1
	case tx64x64, tx32x64, tx64x32:
		dqShift = 2
	}
	dqMax := int64(1)<<(7+bd) - 1
	dqMin := -dqMax - 1

	res := s.res[:w*h]
	rows, cols := th, tw
	if eob == 1 {
		rows, cols = 1, 1
	}
	lastRow, lastCol := -1, -1
	for i := 0; i < rows; i++ {
		row := res[i*w : i*w+w]
		cr := coef[i*tw : i*tw+cols]
		for j, c := range cr {
			if c == 0 {
				row[j] = 0
				continue
			}
			cr[j] = 0
			q := int64(p.acQ)
			if i == 0 && j == 0 {
				q = int64(p.dcQ)
			}
			if qm != nil {
				q = (q*int64(qm[i*tw+j]) + 16) >> 5
			}
			dq := int64(c) * q
			if dq < 0 {
				dq = -((-dq & 0xFFFFFF) >> dqShift)
			} else {
				dq = (dq & 0xFFFFFF) >> dqShift
			}
			row[j] = int32(min(max(dq, dqMin), dqMax))
			lastRow = i
			lastCol = max(lastCol, j)
		}
		clear(row[cols:])
	}
	if lastRow < 0 {
		return
	}

	rowShift, colShift := int(transformRowShift[txSz]), 4
	if p.lossless {
		rowShift, colShift = 0, 0
	}
	rect2 := log2W-log2H == 1 || log2H-log2W == 1
	colR := max(bd+6, 16)
	colMin, colMax := int32(-1)<<(colR-1), int32(1)<<(colR-1)-1

	if lastRow == 0 && lastCol == 0 && txType == dctDct && !p.lossless {
		v := int64(res[0])
		if rect2 {
			v = (v*2896 + 2048) >> 12
		}
		v = (v*2896 + 2048) >> 12
		if rowShift > 0 {
			v = (v + 1<<(rowShift-1)) >> rowShift
		}
		v = min(max(v, int64(colMin)), int64(colMax))
		v = (v*2896 + 2048) >> 12
		itxAddConst(dst, stride, w, h, int32((v+8)>>4), bd)
		return
	}

	rowMin, rowMax := int32(-1)<<(bd+7), int32(1)<<(bd+7)-1
	rowKind, colKind := itxRowKind[txType], itxColKind[txType]
	for i := 0; i <= lastRow; i++ {
		row := res[i*w : i*w+w]
		if rect2 {
			for j, v := range row[:tw] {
				row[j] = int32((int64(v)*2896 + 2048) >> 12)
			}
		}
		switch {
		case p.lossless:
			itxWHT(row, 2)
		case rowKind == itxDct:
			itxDCT(row, log2W, rowMin, rowMax)
		case rowKind == itxAdst:
			itxADST(row, log2W, rowMin, rowMax)
		default:
			itxIdent(row, log2W)
		}
		if rowShift > 0 {
			rnd := int32(1) << (rowShift - 1)
			for j, v := range row {
				row[j] = min(max((v+rnd)>>rowShift, colMin), colMax)
			}
		} else {
			for j, v := range row {
				row[j] = min(max(v, colMin), colMax)
			}
		}
	}
	clear(res[(lastRow+1)*w:])

	t := s.col[:h]
	for j := 0; j < w; j++ {
		for i := range t {
			t[i] = res[i*w+j]
		}
		switch {
		case p.lossless:
			itxWHT(t, 0)
		case colKind == itxDct:
			itxDCT(t, log2H, colMin, colMax)
		case colKind == itxAdst:
			itxADST(t, log2H, colMin, colMax)
		default:
			itxIdent(t, log2H)
		}
		if colShift > 0 {
			rnd := int32(1) << (colShift - 1)
			for i, v := range t {
				res[i*w+j] = (v + rnd) >> colShift
			}
		} else {
			for i, v := range t {
				res[i*w+j] = v
			}
		}
	}

	flipUD, flipLR := itxFlipUD[txType], itxFlipLR[txType]
	maxPix := int32(1)<<bd - 1
	for i := 0; i < h; i++ {
		yy := i
		if flipUD {
			yy = h - 1 - i
		}
		d := dst[yy*stride : yy*stride+w]
		r := res[i*w : i*w+w]
		if flipLR {
			for j, v := range r {
				xx := w - 1 - j
				d[xx] = T(min(max(int32(d[xx])+v, 0), maxPix))
			}
		} else {
			for j, v := range r {
				d[j] = T(min(max(int32(d[j])+v, 0), maxPix))
			}
		}
	}
}

func itxAddConst[T pixel](dst []T, stride, w, h int, v int32, bd int) {
	maxPix := int32(1)<<bd - 1
	for i := 0; i < h; i++ {
		d := dst[i*stride : i*stride+w]
		for j := range d {
			d[j] = T(min(max(int32(d[j])+v, 0), maxPix))
		}
	}
}

// itxCos128 is cos128( angle ) of spec 7.13.2.1 for angle & 255; sin128( angle )
// is itxCos128[ (angle - 64) & 255 ].
var itxCos128 = func() (t [256]int32) {
	for a := range t {
		switch {
		case a <= 64:
			t[a] = int32(cos128Lookup[a])
		case a <= 128:
			t[a] = -int32(cos128Lookup[128-a])
		case a <= 192:
			t[a] = -int32(cos128Lookup[a-128])
		default:
			t[a] = int32(cos128Lookup[256-a])
		}
	}
	return
}()

// itxBrev is brev( numBits, x ) of spec 7.13.2.1, for numBits up to 6.
func itxBrev(numBits, x int) int {
	return int(itxBrevs[numBits&7][x&63])
}

var itxBrevs = func() (b [8][64]uint8) {
	for n := range 7 {
		for x := range 1 << n {
			t := 0
			for i := range n {
				t |= (x >> i & 1) << (n - 1 - i)
			}
			b[n][x] = uint8(t)
		}
	}
	return
}()

// itxB is the butterfly rotation B( a, b, angle, flip ) of spec 7.13.2.1.
func itxB(t []int32, a, b, angle int, flip bool) {
	c := int64(itxCos128[angle&255])
	s := int64(itxCos128[(angle-64)&255])
	ta, tb := int64(t[a]), int64(t[b])
	x := int32((ta*c - tb*s + 2048) >> 12)
	y := int32((ta*s + tb*c + 2048) >> 12)
	if flip {
		x, y = y, x
	}
	t[a], t[b] = x, y
}

// itxH is the Hadamard rotation H( a, b, flip, r ) of spec 7.13.2.1, with lo
// and hi the bounds of an r-bit signed integer.
func itxH(t []int32, a, b int, flip bool, lo, hi int32) {
	if flip {
		a, b = b, a
	}
	x, y := t[a], t[b]
	t[a] = min(max(x+y, lo), hi)
	t[b] = min(max(x-y, lo), hi)
}

// itxDCT is the inverse DCT process of spec 7.13.2.3 on t[:1<<n], including
// the permutation of 7.13.2.2.
func itxDCT(t []int32, n int, lo, hi int32) {
	switch n {
	case 2:
		itxDCT4(t, int64(lo), int64(hi))
	case 3:
		itxDCT8(t, int64(lo), int64(hi))
	case 4:
		itxDCT16(t, int64(lo), int64(hi))
	case 5:
		itxDCT32(t, int64(lo), int64(hi))
	default:
		itxDCTSpec(t, n, lo, hi)
	}
}

// itxDCTSpec is itxDCT as the specification writes it.
func itxDCTSpec(t []int32, n int, lo, hi int32) {
	n0 := 1 << n
	var cp [64]int32
	copy(cp[:n0], t)
	for i := 0; i < n0; i++ {
		t[i] = cp[itxBrev(n, i)]
	}
	if n == 6 {
		for i := 0; i < 16; i++ {
			itxB(t, 32+i, 63-i, 63-4*itxBrev(4, i), false)
		}
	}
	if n >= 5 {
		for i := 0; i < 8; i++ {
			itxB(t, 16+i, 31-i, 6+(itxBrev(3, 7-i)<<3), false)
		}
	}
	if n == 6 {
		for i := 0; i < 16; i++ {
			itxH(t, 32+i*2, 33+i*2, i&1 != 0, lo, hi)
		}
	}
	if n >= 4 {
		for i := 0; i < 4; i++ {
			itxB(t, 8+i, 15-i, 12+(itxBrev(2, 3-i)<<4), false)
		}
	}
	if n >= 5 {
		for i := 0; i < 8; i++ {
			itxH(t, 16+2*i, 17+2*i, i&1 != 0, lo, hi)
		}
	}
	if n == 6 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				itxB(t, 62-i*4-j, 33+i*4+j, 60-16*itxBrev(2, i)+64*j, true)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < 2; i++ {
			itxB(t, 4+i, 7-i, 56-32*i, false)
		}
	}
	if n >= 4 {
		for i := 0; i < 4; i++ {
			itxH(t, 8+2*i, 9+2*i, i&1 != 0, lo, hi)
		}
	}
	if n >= 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				itxB(t, 30-4*i-j, 17+4*i+j, 24+(j<<6)+((1-i)<<5), true)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			for j := 0; j < 2; j++ {
				itxH(t, 32+i*4+j, 35+i*4-j, i&1 != 0, lo, hi)
			}
		}
	}
	for i := 0; i < 2; i++ {
		itxB(t, 2*i, 2*i+1, 32+16*i, i == 0)
	}
	if n >= 3 {
		for i := 0; i < 2; i++ {
			itxH(t, 4+2*i, 5+2*i, i != 0, lo, hi)
		}
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			itxB(t, 14-i, 9+i, 48+64*i, true)
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				itxH(t, 16+4*i+j, 19+4*i-j, i&1 != 0, lo, hi)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				itxB(t, 61-i*8-j, 34+i*8+j, 56-i*32+(j>>1)*64, true)
			}
		}
	}
	for i := 0; i < 2; i++ {
		itxH(t, i, 3-i, false, lo, hi)
	}
	if n >= 3 {
		itxB(t, 6, 5, 32, true)
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				itxH(t, 8+4*i+j, 11+4*i-j, i != 0, lo, hi)
			}
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			itxB(t, 29-i, 18+i, 48+(i>>1)*64, true)
		}
	}
	if n == 6 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				itxH(t, 32+8*i+j, 39+8*i-j, i&1 != 0, lo, hi)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < 4; i++ {
			itxH(t, i, 7-i, false, lo, hi)
		}
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			itxB(t, 13-i, 10+i, 32, true)
		}
	}
	if n >= 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				itxH(t, 16+i*8+j, 23+i*8-j, i != 0, lo, hi)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			angle := 48
			if i >= 4 {
				angle = 112
			}
			itxB(t, 59-i, 36+i, angle, true)
		}
	}
	if n >= 4 {
		for i := 0; i < 8; i++ {
			itxH(t, i, 15-i, false, lo, hi)
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			itxB(t, 27-i, 20+i, 32, true)
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			itxH(t, 32+i, 47-i, false, lo, hi)
			itxH(t, 48+i, 63-i, true, lo, hi)
		}
	}
	if n >= 5 {
		for i := 0; i < 16; i++ {
			itxH(t, i, 31-i, false, lo, hi)
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			itxB(t, 55-i, 40+i, 32, true)
		}
		for i := 0; i < 32; i++ {
			itxH(t, i, 63-i, false, lo, hi)
		}
	}
}

// itxADST is the inverse ADST process of spec 7.13.2.9 on t[:1<<n], 2 <= n <= 4.
func itxADST(t []int32, n int, lo, hi int32) {
	switch n {
	case 2:
		itxADST4(t)
	case 3:
		itxADST8Fast(t, int64(lo), int64(hi))
	default:
		itxADST16Fast(t, int64(lo), int64(hi))
	}
}

// itxADST4 is the inverse ADST4 process of spec 7.13.2.6.
func itxADST4(t []int32) {
	const sinpi19, sinpi29, sinpi39, sinpi49 = 1321, 2482, 3344, 3803
	t0, t1, t2, t3 := int64(t[0]), int64(t[1]), int64(t[2]), int64(t[3])
	s0 := sinpi19 * t0
	s1 := sinpi29 * t0
	s2 := sinpi39 * t1
	s3 := sinpi49 * t2
	s4 := sinpi19 * t2
	s5 := sinpi29 * t3
	s6 := sinpi49 * t3
	b7 := t0 - t2 + t3

	s0 += s3
	s1 -= s4
	s3 = s2
	s2 = sinpi39 * b7

	s0 += s5
	s1 -= s6

	x0 := s0 + s3
	x1 := s1 + s3
	x2 := s2
	x3 := s0 + s1 - s3

	t[0] = int32((x0 + 2048) >> 12)
	t[1] = int32((x1 + 2048) >> 12)
	t[2] = int32((x2 + 2048) >> 12)
	t[3] = int32((x3 + 2048) >> 12)
}

// itxADSTInPerm is the inverse ADST input array permutation of spec 7.13.2.4.
func itxADSTInPerm(t []int32, n int) {
	n0 := 1 << n
	var cp [16]int32
	copy(cp[:n0], t)
	for i := 0; i < n0; i++ {
		if i&1 != 0 {
			t[i] = cp[i-1]
		} else {
			t[i] = cp[n0-i-1]
		}
	}
}

// itxADSTOutPerm is the inverse ADST output array permutation of spec 7.13.2.5.
func itxADSTOutPerm(t []int32, n int) {
	n0 := 1 << n
	var cp [16]int32
	copy(cp[:n0], t)
	for i := 0; i < n0; i++ {
		a := i >> 3 & 1
		b := (i >> 2 & 1) ^ (i >> 3 & 1)
		c := (i >> 1 & 1) ^ (i >> 2 & 1)
		d := (i & 1) ^ (i >> 1 & 1)
		idx := (d<<3 | c<<2 | b<<1 | a) >> (4 - n)
		if i&1 != 0 {
			t[i] = -cp[idx]
		} else {
			t[i] = cp[idx]
		}
	}
}

// itxADST8 is the inverse ADST8 process of spec 7.13.2.7.
func itxADST8(t []int32, lo, hi int32) {
	itxADSTInPerm(t, 3)
	for i := 0; i < 4; i++ {
		itxB(t, 2*i, 2*i+1, 60-16*i, true)
	}
	for i := 0; i < 4; i++ {
		itxH(t, i, 4+i, false, lo, hi)
	}
	for i := 0; i < 2; i++ {
		itxB(t, 4+3*i, 5+i, 48-32*i, true)
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			itxH(t, 4*j+i, 2+4*j+i, false, lo, hi)
		}
	}
	for i := 0; i < 2; i++ {
		itxB(t, 2+4*i, 3+4*i, 32, true)
	}
	itxADSTOutPerm(t, 3)
}

// itxADST16 is the inverse ADST16 process of spec 7.13.2.8.
func itxADST16(t []int32, lo, hi int32) {
	itxADSTInPerm(t, 4)
	for i := 0; i < 8; i++ {
		itxB(t, 2*i, 2*i+1, 62-8*i, true)
	}
	for i := 0; i < 8; i++ {
		itxH(t, i, 8+i, false, lo, hi)
	}
	for i := 0; i < 2; i++ {
		itxB(t, 8+2*i, 9+2*i, 56-32*i, true)
		itxB(t, 13+2*i, 12+2*i, 8+32*i, true)
	}
	for i := 0; i < 4; i++ {
		for j := 0; j < 2; j++ {
			itxH(t, 8*j+i, 4+8*j+i, false, lo, hi)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			itxB(t, 4+8*j+3*i, 5+8*j+i, 48-32*i, true)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 4; j++ {
			itxH(t, 4*j+i, 2+4*j+i, false, lo, hi)
		}
	}
	for i := 0; i < 4; i++ {
		itxB(t, 2+4*i, 3+4*i, 32, true)
	}
	itxADSTOutPerm(t, 4)
}

// itxIdent is the inverse identity transform process of spec 7.13.2.15 on
// t[:1<<n], 2 <= n <= 5.
func itxIdent(t []int32, n int) {
	t = t[:1<<n]
	switch n {
	case 2:
		for i, v := range t {
			t[i] = int32((int64(v)*5793 + 2048) >> 12)
		}
	case 3:
		for i, v := range t {
			t[i] = v * 2
		}
	case 4:
		for i, v := range t {
			t[i] = int32((int64(v)*11586 + 2048) >> 12)
		}
	default:
		for i, v := range t {
			t[i] = v * 4
		}
	}
}

// itxWHT is the inverse Walsh-Hadamard transform process of spec 7.13.2.10
// on t[:4].
func itxWHT(t []int32, shift int) {
	a := t[0] >> shift
	c := t[1] >> shift
	d := t[2] >> shift
	b := t[3] >> shift
	a += c
	d -= b
	e := (a - d) >> 1
	b = e - b
	c = e - c
	a -= b
	d += c
	t[0], t[1], t[2], t[3] = a, b, c, d
}
