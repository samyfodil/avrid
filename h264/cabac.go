package h264

import "math/bits"

// cabac is the arithmetic decoding engine of 9.3.1.2 and 9.3.3.2. val
// holds codIOffset followed by the k bits read ahead of it.
//
// Chrome's FFmpeg reads with its checked reader (Chromium leaves
// UNCHECKED_BITSTREAM_READER off in h264_cabac.c): after its first two or
// three bytes it fetches two at a time and stops advancing at the end of
// the slice data, so a slice that runs past its end reads the same two
// bytes over and over. Where the pairs start, and so where it stops,
// depends on the parity of the data's address.
type cabac struct {
	b    []byte // the slice data, then what follows it in FFmpeg's memory
	end  int    // bytes of the slice data, without the trailing bits
	stop int    // the pair the reader stops at
	odd  int    // the parity of b's address
	pos  int
	rng  uint32
	k    uint
	val  uint64
}

// States are kept as FFmpeg keeps them: 2*pStateIdx + valMPS.
// cabacNext[s] is the state after the MPS, cabacNext[256+s] after the
// LPS; cabacRangeLPS[s<<2|q] is codIRangeLPS for quantized range q.
var (
	cabacNext     [512]uint8
	cabacRangeLPS [1024]uint8
	// cabacTab[s<<2|q] holds codIRangeLPS, then the states after the MPS
	// and after the LPS, a byte each.
	cabacTab [1024]uint32
)

func init() {
	for s := range 128 {
		p, m := s>>1, s&1
		cabacNext[s] = uint8(2*int(transIdxMPS[p]) + m)
		if p == 0 {
			m ^= 1
		}
		cabacNext[256+s] = uint8(2*int(transIdxLPS[p]) + m)
		for q := range 4 {
			cabacRangeLPS[s<<2|q] = rangeTabLPS[p][q]
			cabacTab[s<<2|q] = uint32(rangeTabLPS[p][q]) | uint32(cabacNext[s])<<8 | uint32(cabacNext[256+s])<<16
		}
	}
}

func (c *cabac) fill() {
	for c.k <= 48 {
		i := c.pos
		if i >= c.stop {
			i = c.stop + (i-c.stop)&1
		}
		var v byte
		if i < len(c.b) {
			v = c.b[i]
		}
		c.pos++
		c.val = c.val<<8 | uint64(v)
		c.k += 8
	}
}

// init starts decoding at b, of end bytes of slice data at an address of
// parity odd, as ff_init_cabac_decoder does, refusing an initial
// codIOffset of 510 or 511.
func (c *cabac) init(b []byte, end, odd int) bool {
	c.b, c.end, c.odd, c.pos, c.val, c.k = b, end, odd, 0, 0, 0
	c.stop = 2 + odd
	if end > c.stop {
		c.stop = end + (end-c.stop)&1
	}
	c.fill()
	c.k -= 9
	c.rng = 510
	return c.val>>c.k < 510
}

func (c *cabac) decide(st *uint8) int {
	s := uint(*st)
	lps := uint32(cabacRangeLPS[(s<<2|uint(c.rng>>6)&3)&1023])
	rng := c.rng - lps
	r := uint64(rng) << c.k
	_, borrow := bits.Sub64(c.val, r, 0)
	m := borrow - 1 // all ones for the LPS
	c.val -= r & m
	rng ^= (rng ^ lps) & uint32(m)
	l := uint(m & 1)
	*st = cabacNext[(l<<8|s)&511]
	n := uint(9 - bits.Len32(rng))
	c.rng = rng << n
	c.k -= n
	if c.k < 16 {
		c.fill()
	}
	return int((s ^ l) & 1)
}

// decideIn is decide on an engine held in registers, leaving the refill
// to the caller.
func decideIn(val uint64, rng uint32, k uint, st *uint8) (uint64, uint32, uint, int) {
	s := uint32(*st)
	e := cabacTab[s<<2|rng>>6&3]
	lps := e & 0xff
	rng -= lps
	r := uint64(rng) << k
	b := int(s & 1)
	*st = uint8(e >> 8)
	if val >= r {
		val -= r
		rng = lps
		*st = uint8(e >> 16)
		b ^= 1
	}
	n := uint(9 - bits.Len32(rng))
	return val, rng << n, k - n, b
}

func (c *cabac) refill(val uint64, k uint) (uint64, uint) {
	c.val, c.k = val, k
	c.fill()
	return c.val, c.k
}

func (c *cabac) bypass() int {
	c.k--
	r := uint64(c.rng) << c.k
	_, borrow := bits.Sub64(c.val, r, 0)
	c.val -= r & (borrow - 1)
	if c.k < 16 {
		c.fill()
	}
	return int(borrow ^ 1)
}

// terminate decodes end_of_slice_flag, or the bin of mb_type that marks
// I_PCM.
func (c *cabac) terminate() bool {
	c.rng -= 2
	if c.val >= uint64(c.rng)<<c.k {
		return true
	}
	if c.rng < 256 {
		c.rng <<= 1
		c.k--
		if c.k < 16 {
			c.fill()
		}
	}
	return false
}

// read is the bytes the engine has consumed: those whose bits are in
// codIOffset or before it.
func (c *cabac) read() int {
	return (c.pos*8 - int(c.k) + 7) / 8
}

func (d *Decoder) cabacStart(r *bitReader) bool {
	s := &d.s
	r.pos = (r.pos + 7) &^ 7
	if r.pos/8 > len(r.b) || !s.cab.init(r.b[r.pos/8:], (r.end+7)/8-r.pos/8, (d.nalOdd+1+r.pos/8)&1) {
		return false
	}
	// ff_h264_init_cabac_states.
	qp := min(max(s.qp-6*(d.bitDepth-8), 0), 51)
	tab := &cabacInit[0]
	if s.sh.nos != sliceI {
		tab = &cabacInit[1+s.sh.cabacInit]
	}
	for i := range s.ctx {
		pre := 2*((int(tab[i][0])*qp)>>4+int(tab[i][1])) - 127
		pre ^= pre >> 31
		if pre > 124 {
			pre = 124 + pre&1
		}
		s.ctx[i] = uint8(pre)
	}
	return true
}

func (s *slice) bin(i int) int { return s.cab.decide(&s.ctx[i]) }

// decodeMBCabac reads a macroblock of a CABAC slice, as FFmpeg's
// ff_h264_decode_mb_cabac does.
func (d *Decoder) decodeMBCabac() bool {
	s := &d.s
	sh := &s.sh
	s.typ, s.cbp, s.cbpHi = 0, 0, 0
	if sh.nos != sliceI {
		var skip bool
		if s.mbaff && s.mbY&1 == 1 && s.prevSkip {
			skip = s.nextSkip
		} else {
			skip = d.cabacSkip(s.mbX, s.mbY)
		}
		if skip {
			if s.mbaff && s.mbY&1 == 0 {
				d.cur.mbType[s.addr] = mbSkip
				s.nextSkip = d.cabacSkip(s.mbX, s.mbY+1)
				if !s.nextSkip {
					s.mbField = d.cabacFieldFlag()
				}
			}
			d.decodeSkip()
			s.prevSkip = true
			return true
		}
	}
	if s.mbaff && s.mbY&1 == 0 {
		s.mbField = d.cabacFieldFlag()
	}
	s.prevSkip = false
	d.fillNeighbours()

	var typ uint32
	parts := 0
	t := 0
	switch sh.nos {
	case sliceB:
		ctx := 0
		if s.leftType != 0 && s.leftType&mbDirect2 == 0 {
			ctx++
		}
		if s.topType != 0 && s.topType&mbDirect2 == 0 {
			ctx++
		}
		switch {
		case s.bin(27+ctx) == 0:
			t = 0
		case s.bin(30) == 0:
			t = 1 + s.bin(32)
		default:
			b := s.bin(31) << 3
			b |= s.bin(32) << 2
			b |= s.bin(32) << 1
			b |= s.bin(32)
			switch {
			case b < 8:
				t = b + 3
			case b == 13:
				t = d.cabacIntraType(32, false)
				goto intra
			case b == 14:
				t = 11
			case b == 15:
				t = 22
			default:
				t = (b<<1 | s.bin(32)) - 4
			}
		}
		typ, parts = bMbTypes[t].typ, bMbTypes[t].parts
		goto decoded
	case sliceP:
		if s.bin(14) == 0 {
			if s.bin(15) == 0 {
				t = 3 * s.bin(16)
			} else {
				t = 2 - s.bin(17)
			}
			typ, parts = pMbTypes[t].typ, pMbTypes[t].parts
			goto decoded
		}
		t = d.cabacIntraType(17, false)
	default:
		t = d.cabacIntraType(3, true)
		if sh.typ == sliceSI && t > 0 {
			t--
		}
	}
intra:
	typ = d.intraType(t)
decoded:
	if s.mbField {
		typ |= mbInterlaced
	}
	s.typ = typ
	if typ&mbIntraPCM != 0 {
		return d.cabacPCM()
	}
	d.cabacCaches(typ)
	return d.mbBody(nil, typ, parts, true)
}

// cabacIntraType is decode_cabac_intra_mb_type: the I slice mb_type of an
// intra macroblock, with its contexts from base.
func (d *Decoder) cabacIntraType(base int, islice bool) int {
	s := &d.s
	st := base
	if islice {
		ctx := 0
		if s.leftType&(mbIntra16x16|mbIntraPCM) != 0 {
			ctx++
		}
		if s.topType&(mbIntra16x16|mbIntraPCM) != 0 {
			ctx++
		}
		if s.bin(st+ctx) == 0 {
			return 0
		}
		st += 2
	} else if s.bin(st) == 0 {
		return 0
	}
	if s.cab.terminate() {
		return 25
	}
	i := 0
	if islice {
		i = 1
	}
	t := 1 + 12*s.bin(st+1)
	if s.bin(st+2) == 1 {
		t += 4 + 4*s.bin(st+2+i)
	}
	t += 2 * s.bin(st+3+i)
	t += s.bin(st + 3 + 2*i)
	return t
}

// cabacSkip is decode_cabac_mb_skip: mb_skip_flag of the macroblock at
// (x, y).
func (d *Decoder) cabacSkip(x, y int) bool {
	s := &d.s
	w := d.mbW
	mba, mbb := -1, -1
	if s.mbaff {
		a := x + (y&^1)*w
		if x > 0 {
			mba = a - 1
			if y&1 == 1 && d.sliceTable[mba] == s.num && s.mbField == (d.cur.mbType[mba]&mbInterlaced != 0) {
				mba += w
			}
		}
		if s.mbField {
			mbb = a - w
			if y&1 == 0 && mbb >= 0 && d.sliceTable[mbb] == s.num && d.cur.mbType[mbb]&mbInterlaced != 0 {
				mbb -= w
			}
		} else {
			mbb = x + (y-1)*w
		}
	} else {
		a := x + y*w
		if x > 0 {
			mba = a - 1
		}
		mbb = a - w
		if d.structure != picFrame {
			mbb -= w
		}
	}
	ctx := 0
	if mba >= 0 && d.sliceTable[mba] == s.num && d.cur.mbType[mba]&mbSkip == 0 {
		ctx++
	}
	if mbb >= 0 && d.sliceTable[mbb] == s.num && d.cur.mbType[mbb]&mbSkip == 0 {
		ctx++
	}
	if s.sh.nos == sliceB {
		ctx += 13
	}
	return s.bin(11+ctx) == 1
}

// cabacFieldFlag is decode_cabac_field_decoding_flag.
func (d *Decoder) cabacFieldFlag() bool {
	s := &d.s
	ctx := 0
	if s.mbField && s.mbX > 0 {
		ctx++
	}
	if b := s.addr - 2*d.mbW; b >= 0 && d.sliceTable[b] == s.num && d.cur.mbType[b]&mbInterlaced != 0 {
		ctx++
	}
	return s.bin(70+ctx) == 1
}

// cabacPCM reads the samples of an I_PCM macroblock and restarts the
// engine after them.
func (d *Decoder) cabacPCM() bool {
	s := &d.s
	c := &s.cab
	start := c.read()
	n := 256
	switch d.chroma {
	case 1:
		n += 128
	case 2:
		n += 256
	case 3:
		n += 512
	}
	n = n * d.bitDepth / 8
	if start > c.end || c.end-start < n {
		return false
	}
	var r bitReader
	r.init(c.b[start : start+n])
	d.pcm(&r)
	if !c.init(c.b[start+n:], c.end-start-n, (c.odd+start+n)&1) {
		return false
	}
	for p := range 3 {
		for i := range s.nzCache[p] {
			s.nzCache[p][i] = 16
		}
	}
	s.cbp, s.cbpHi = 0x1ef, 0xf7ef
	s.chromaPred = 0
	s.lastDQ = 0
	d.writeBackPCM()
	return true
}

// cabacCaches completes for CABAC what fill_decode_caches loads once the
// macroblock type is known.
func (d *Decoder) cabacCaches(typ uint32) {
	s := &d.s
	intra := typ&mbIntra != 0
	if !intra {
		planes := 3
		if d.chroma == 0 {
			planes = 1
		}
		for p := range planes {
			if s.top < 0 {
				for x := range 4 {
					s.nzCache[p][c8(x, -1)] = 0
				}
			}
			if s.left < 0 {
				for y := range 4 {
					s.nzCache[p][c8(-1, y)] = 0
				}
			}
		}
	}
	unavail := 0x00f
	if intra {
		unavail = 0x7cf
	}
	s.topCBP, s.leftCBP = unavail, unavail
	if s.topType != 0 {
		s.topCBP = int(d.cbpTab[s.top])
	}
	if s.leftType != 0 {
		l := int(d.cbpTab[s.left])
		lb := l
		if s.leftBot >= 0 {
			lb = int(d.cbpTab[s.leftBot])
		}
		s.leftCBP = l&0x7f0 | (l>>s.leftBlock[0])&2 | ((lb>>s.leftBlock[1])&2)<<2
	}
	s.nbTransform = 0
	if s.topType&mb8x8DCT != 0 {
		s.nbTransform++
	}
	if s.leftType&mb8x8DCT != 0 {
		s.nbTransform++
	}
}

// cabac444NZ is the adjustment ff_h264_decode_mb_cabac makes to the
// coefficient counts next to a 4:4:4 macroblock with the 8×8 transform,
// as x264 before build 151 encoded it or as later builds do.
func (d *Decoder) cabac444NZ(typ uint32) {
	s := &d.s
	old := d.x264Build >= 0 && d.x264Build < 151
	if s.left >= 0 && s.leftType&mb8x8DCT == 0 {
		var v uint8
		if old && typ&mbIntra != 0 || !old && s.leftType&mbIntraPCM != 0 {
			v = 64
		}
		for p := range 3 {
			for y := range 4 {
				s.nzCache[p][c8(-1, y)] = v
			}
		}
	}
	if s.top >= 0 && s.topType&mb8x8DCT == 0 {
		var v uint8
		if old && typ&mbIntra != 0 || !old && s.topType&mbIntraPCM != 0 {
			v = 64
		}
		for p := range 3 {
			for x := range 4 {
				s.nzCache[p][c8(x, -1)] = v
			}
		}
	}
}

func (d *Decoder) cabacTransform8x8() bool {
	return d.s.bin(399+d.s.nbTransform) == 1
}

// cabacQPDelta reads mb_qp_delta.
func (d *Decoder) cabacQPDelta() int {
	s := &d.s
	ctx := 0
	if s.lastDQ != 0 {
		ctx = 1
	}
	if s.bin(60+ctx) == 0 {
		return 0
	}
	v := 1
	maxQP := 51 + 6*(d.bitDepth-8)
	for ctx = 2; s.bin(60+ctx) == 1; ctx = 3 {
		v++
		if v > 2*maxQP {
			return noQPDelta
		}
	}
	if v&1 == 1 {
		return (v + 1) >> 1
	}
	return -((v + 1) >> 1)
}

// cabacPredMode reads prev_intra4x4_pred_mode_flag and
// rem_intra4x4_pred_mode: -1 for the predicted mode, else rem.
func (d *Decoder) cabacPredMode() int {
	s := &d.s
	if s.bin(68) == 1 {
		return -1
	}
	m := s.bin(69)
	m |= s.bin(69) << 1
	m |= s.bin(69) << 2
	return m
}

func (d *Decoder) cabacChromaPred() int {
	s := &d.s
	ctx := 0
	if s.leftType != 0 && d.chromaTab[s.left] != 0 {
		ctx++
	}
	if s.topType != 0 && d.chromaTab[s.top] != 0 {
		ctx++
	}
	if s.bin(64+ctx) == 0 {
		return 0
	}
	if s.bin(67) == 0 {
		return 1
	}
	if s.bin(67) == 0 {
		return 2
	}
	return 3
}

func (d *Decoder) cabacSubType() int {
	s := &d.s
	if s.sh.nos != sliceB {
		switch {
		case s.bin(21) == 1:
			return 0
		case s.bin(22) == 0:
			return 1
		case s.bin(23) == 1:
			return 2
		}
		return 3
	}
	if s.bin(36) == 0 {
		return 0
	}
	if s.bin(37) == 0 {
		return 1 + s.bin(39)
	}
	t := 3
	if s.bin(38) == 1 {
		if s.bin(39) == 1 {
			return 11 + s.bin(39)
		}
		t += 4
	}
	t += 2 * s.bin(39)
	t += s.bin(39)
	return t
}

// cabacRefIdx reads ref_idx_lX of the partition whose first block is at
// cache index idx.
func (d *Decoder) cabacRefIdx(l, idx int) int {
	s := &d.s
	ra, rb := s.refCache[l][idx-1], s.refCache[l][idx-8]
	ctx := 0
	if s.sh.nos == sliceB {
		if ra > 0 && s.dirCache[idx-1] == 0 {
			ctx++
		}
		if rb > 0 && s.dirCache[idx-8] == 0 {
			ctx += 2
		}
	} else {
		if ra > 0 {
			ctx++
		}
		if rb > 0 {
			ctx += 2
		}
	}
	ref := 0
	for s.bin(54+ctx) == 1 {
		ref++
		ctx = ctx>>2 + 4
		if ref >= 32 {
			return -1
		}
	}
	return ref
}

// cabacMVD reads mvd_lX of the partition whose first block is at cache
// index idx.
func (d *Decoder) cabacMVD(l, idx int) (int, int, bool) {
	s := &d.s
	a, b := s.mvdCache[l][idx-1], s.mvdCache[l][idx-8]
	x, ok := d.cabacMVDComp(40, int(a[0])+int(b[0]))
	if !ok {
		return 0, 0, false
	}
	y, ok := d.cabacMVDComp(47, int(a[1])+int(b[1]))
	return x, y, ok
}

func (d *Decoder) cabacMVDComp(base, amvd int) (int, bool) {
	s := &d.s
	ctx := base
	if amvd > 2 {
		ctx++
	}
	if amvd > 32 {
		ctx++
	}
	if s.bin(ctx) == 0 {
		return 0, true
	}
	v := 1
	ctx = base + 3
	for v < 9 && s.bin(ctx) == 1 {
		if v < 4 {
			ctx++
		}
		v++
	}
	if v >= 9 {
		k := 3
		for s.cab.bypass() == 1 {
			v += 1 << k
			k++
			if k > 24 {
				return 0, false
			}
		}
		for k > 0 {
			k--
			v += s.cab.bypass() << k
		}
	}
	if s.cab.bypass() == 1 {
		return -v, true
	}
	return v, true
}

func (d *Decoder) cabacCBP() int {
	s := &d.s
	a, b := s.leftCBP, s.topCBP
	ctx := nb(a&2 == 0) + 2*nb(b&4 == 0)
	cbp := s.bin(73 + ctx)
	ctx = nb(cbp&1 == 0) + 2*nb(b&8 == 0)
	cbp |= s.bin(73+ctx) << 1
	ctx = nb(a&8 == 0) + 2*nb(cbp&1 == 0)
	cbp |= s.bin(73+ctx) << 2
	ctx = nb(cbp&4 == 0) + 2*nb(cbp&2 == 0)
	cbp |= s.bin(73+ctx) << 3
	if d.chroma != 1 && d.chroma != 2 {
		return cbp
	}
	ca, cb := (a>>4)&3, (b>>4)&3
	ctx = nb(ca > 0) + 2*nb(cb > 0)
	if s.bin(77+ctx) == 0 {
		return cbp
	}
	ctx = 4 + nb(ca == 2) + 2*nb(cb == 2)
	return cbp | (1+s.bin(77+ctx))<<4
}

func nb(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Context offsets of the residual blocks of each ctxBlockCat, frame coded
// then field coded, as decode_cabac_residual_internal has them.
var (
	sigOff = [2][14]int{
		{105 + 0, 105 + 15, 105 + 29, 105 + 44, 105 + 47, 402, 484 + 0, 484 + 15, 484 + 29, 660, 528 + 0, 528 + 15, 528 + 29, 718},
		{277 + 0, 277 + 15, 277 + 29, 277 + 44, 277 + 47, 436, 776 + 0, 776 + 15, 776 + 29, 675, 820 + 0, 820 + 15, 820 + 29, 733},
	}
	lastOff = [2][14]int{
		{166 + 0, 166 + 15, 166 + 29, 166 + 44, 166 + 47, 417, 572 + 0, 572 + 15, 572 + 29, 690, 616 + 0, 616 + 15, 616 + 29, 748},
		{338 + 0, 338 + 15, 338 + 29, 338 + 44, 338 + 47, 451, 864 + 0, 864 + 15, 864 + 29, 699, 908 + 0, 908 + 15, 908 + 29, 757},
	}
	absOff  = [14]int{227 + 0, 227 + 10, 227 + 20, 227 + 30, 227 + 39, 426, 952 + 0, 952 + 10, 952 + 20, 708, 982 + 0, 982 + 10, 982 + 20, 766}
	cbfBase = [14]int{85, 89, 93, 97, 101, 1012, 460, 464, 468, 1016, 472, 476, 480, 1020}
	sigOff8 = [2][63]uint8{
		{0, 1, 2, 3, 4, 5, 5, 4, 4, 3, 3, 4, 4, 4, 5, 5,
			4, 4, 4, 4, 3, 3, 6, 7, 7, 7, 8, 9, 10, 9, 8, 7,
			7, 6, 11, 12, 13, 11, 6, 7, 8, 9, 14, 10, 9, 8, 6, 11,
			12, 13, 11, 6, 9, 14, 10, 9, 11, 12, 13, 11, 14, 10, 12},
		{0, 1, 1, 2, 2, 3, 3, 4, 5, 6, 7, 7, 7, 8, 4, 5,
			6, 9, 10, 10, 8, 11, 12, 11, 9, 9, 10, 10, 8, 11, 12, 11,
			9, 9, 10, 10, 8, 11, 12, 11, 9, 9, 10, 10, 8, 13, 13, 9,
			9, 10, 10, 8, 13, 13, 9, 9, 10, 10, 14, 14, 14, 14, 14},
	}
	lastOff8 = [63]uint8{
		0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
		2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
		3, 3, 3, 3, 3, 3, 3, 3, 4, 4, 4, 4, 4, 4, 4, 4,
		5, 5, 5, 5, 6, 6, 6, 6, 7, 7, 7, 7, 8, 8, 8,
	}
	sigDC422       = [7]uint8{0, 0, 1, 1, 2, 2, 2}
	absLevel1Ctx   = [8]uint8{1, 2, 3, 4, 0, 0, 0, 0}
	absLevelGt1Ctx = [2][8]uint8{{5, 5, 5, 5, 6, 7, 8, 9}, {5, 5, 5, 5, 6, 7, 8, 8}}
	absTransition  = [2][8]uint8{{1, 2, 3, 3, 4, 5, 6, 7}, {4, 4, 4, 4, 5, 6, 7, 7}}
	// ctxCat is the ctxBlockCat of DC, AC, 4×4 and 8×8 luma blocks of
	// each colour plane.
	ctxCat  = [4][3]int{{0, 6, 10}, {1, 7, 11}, {2, 8, 12}, {5, 9, 13}}
	dcScan2 = [4]uint8{0, 1, 2, 3}
)

const (
	catChromaDC = 3
	catChromaAC = 4
)

// cbf reads the coded_block_flag of the non-DC block of plane p at cache
// index idx.
func (d *Decoder) cbf(cat, p, idx int) bool {
	s := &d.s
	ctx := cbfBase[cat]
	if s.nzCache[p][idx-1] > 0 {
		ctx++
	}
	if s.nzCache[p][idx-8] > 0 {
		ctx += 2
	}
	return s.bin(ctx) == 1
}

// cbfDC reads the coded_block_flag of the luma DC block of plane p, or,
// when chroma, of the chroma DC block of plane p.
func (d *Decoder) cbfDC(cat, p int, chroma bool) bool {
	s := &d.s
	var a, b int
	if chroma {
		a, b = (s.leftCBP>>(5+p))&1, (s.topCBP>>(5+p))&1
	} else {
		a, b = s.leftCBP&(0x100<<p), s.topCBP&(0x100<<p)
	}
	ctx := cbfBase[cat]
	if a > 0 {
		ctx++
	}
	if b > 0 {
		ctx += 2
	}
	return s.bin(ctx) == 1
}

// cabacBlock decodes the significance map and levels of a block whose
// coded_block_flag is 1 (7.3.5.3.3), storing the levels of a DC block, or
// else the scaled coefficients, at out[scan[i]]. It gives how many
// coefficients there are.
func (d *Decoder) cabacBlock(out []int32, cat int, scan []uint8, qmul []int32, maxCoeff int, dc, dc422 bool) int {
	s := &d.s
	c := &s.cab
	fld := 0
	if s.mbField {
		fld = 1
	}
	sig, last := sigOff[fld][cat], lastOff[fld][cat]
	var index [64]uint8
	n := 0
	switch {
	case !dc && maxCoeff == 64:
		so := &sigOff8[fld]
		i := 0
		val, rng, k := c.val, c.rng, c.k
		var bit int
		for ; i < 63; i++ {
			val, rng, k, bit = decideIn(val, rng, k, &s.ctx[sig+int(so[i])])
			if k < 16 {
				val, k = c.refill(val, k)
			}
			if bit == 1 {
				index[n] = uint8(i)
				n++
				val, rng, k, bit = decideIn(val, rng, k, &s.ctx[last+int(lastOff8[i])])
				if k < 16 {
					val, k = c.refill(val, k)
				}
				if bit == 1 {
					break
				}
			}
		}
		c.val, c.rng, c.k = val, rng, k
		if i == 63 {
			index[n] = 63
			n++
		}
	case dc422:
		i := 0
		for ; i < 7; i++ {
			if c.decide(&s.ctx[sig+int(sigDC422[i])]) == 1 {
				index[n] = uint8(i)
				n++
				if c.decide(&s.ctx[last+int(sigDC422[i])]) == 1 {
					break
				}
			}
		}
		if i == 7 {
			index[n] = 7
			n++
		}
	default:
		i := 0
		val, rng, k := c.val, c.rng, c.k
		var bit int
		for ; i < maxCoeff-1; i++ {
			val, rng, k, bit = decideIn(val, rng, k, &s.ctx[sig+i])
			if k < 16 {
				val, k = c.refill(val, k)
			}
			if bit == 1 {
				index[n] = uint8(i)
				n++
				val, rng, k, bit = decideIn(val, rng, k, &s.ctx[last+i])
				if k < 16 {
					val, k = c.refill(val, k)
				}
				if bit == 1 {
					break
				}
			}
		}
		c.val, c.rng, c.k = val, rng, k
		if i == maxCoeff-1 {
			index[n] = uint8(i)
			n++
		}
	}
	count := n
	abs := absOff[cat]
	g := 0
	if dc422 {
		g = 1
	}
	node := uint8(0)
	val, rng, k := c.val, c.rng, c.k
	for n > 0 {
		n--
		j := scan[index[n]]
		var v int32
		var bit int
		val, rng, k, bit = decideIn(val, rng, k, &s.ctx[abs+int(absLevel1Ctx[node])])
		if k < 16 {
			val, k = c.refill(val, k)
		}
		if bit == 0 {
			node = absTransition[0][node]
			v = 1
		} else {
			ctx := abs + int(absLevelGt1Ctx[g][node])
			node = absTransition[1][node]
			a := uint32(2)
			for a < 15 {
				val, rng, k, bit = decideIn(val, rng, k, &s.ctx[ctx])
				if k < 16 {
					val, k = c.refill(val, k)
				}
				if bit == 0 {
					break
				}
				a++
			}
			if a >= 15 {
				c.val, c.rng, c.k = val, rng, k
				e := 0
				for c.bypass() == 1 && e < 16+7 {
					e++
				}
				a = 1
				for ; e > 0; e-- {
					a += a + uint32(c.bypass())
				}
				a += 14
				val, rng, k = c.val, c.rng, c.k
			}
			v = int32(a)
		}
		k--
		if r := uint64(rng) << k; val >= r {
			val -= r
			v = -v
		}
		if k < 16 {
			val, k = c.refill(val, k)
		}
		if dc {
			out[j] = v
		} else {
			out[j] = (v*qmul[j] + 32) >> 6
		}
	}
	c.val, c.rng, c.k = val, rng, k
	return count
}

// cabacResidual reads the residual of a macroblock of a CABAC slice.
func (d *Decoder) cabacResidual() bool {
	s := &d.s
	scan, scan8x8 := d.scans()
	d.cabacLuma(0, s.qp, scan, scan8x8)
	switch d.chroma {
	case 3:
		d.cabacLuma(1, s.qpc[0], scan, scan8x8)
		d.cabacLuma(2, s.qpc[1], scan, scan8x8)
	case 1, 2:
		d.cabacChroma(scan)
	}
	return true
}

// cabacLuma is decode_cabac_luma_residual for plane p.
func (d *Decoder) cabacLuma(p, qp int, scan *[16]uint8, scan8x8 *[64]uint8) {
	s := &d.s
	coef := &s.coef[p]
	nz := &s.nzCache[p]
	if s.typ&mbIntra16x16 != 0 {
		dc := &s.dc[p]
		*dc = [16]int32{}
		s.dcNZ[p] = 0
		if d.cbfDC(ctxCat[0][p], p, false) {
			s.dcNZ[p] = d.cabacBlock(dc[:], ctxCat[0][p], scan[:], nil, 16, true, false)
			s.cbpHi |= 0x100 << p
		}
		dq := d.dq.dq4[p][qp][:]
		for i := range 16 {
			blk := coef[i*16 : i*16+16]
			clear(blk)
			idx := int(scan8[i])
			nz[idx] = 0
			if s.cbp&15 != 0 && d.cbf(ctxCat[1][p], p, idx) {
				nz[idx] = uint8(d.cabacBlock(blk, ctxCat[1][p], scan[1:], dq, 15, false, false))
			}
		}
		return
	}
	list := s.listOf(p)
	for i8 := range 4 {
		b := int(scan8[4*i8])
		if s.cbp&(1<<i8) == 0 {
			nz[b], nz[b+1], nz[b+8], nz[b+9] = 0, 0, 0, 0
			continue
		}
		if s.typ&mb8x8DCT != 0 {
			blk := coef[i8*64 : i8*64+64]
			clear(blk)
			var n uint8
			if d.chroma != 3 || d.cbf(ctxCat[3][p], p, b) {
				n = uint8(d.cabacBlock(blk, ctxCat[3][p], scan8x8[:], d.dq.dq8[list][qp][:], 64, false, false))
			}
			nz[b], nz[b+1], nz[b+8], nz[b+9] = n, n, n, n
			continue
		}
		dq := d.dq.dq4[list][qp][:]
		for i := range 4 {
			k := 4*i8 + i
			blk := coef[k*16 : k*16+16]
			clear(blk)
			idx := int(scan8[k])
			nz[idx] = 0
			if d.cbf(ctxCat[2][p], p, idx) {
				nz[idx] = uint8(d.cabacBlock(blk, ctxCat[2][p], scan[:], dq, 16, false, false))
			}
		}
	}
}

// cabacChroma reads the chroma DC and AC residuals of 4:2:0 and 4:2:2.
func (d *Decoder) cabacChroma(scan *[16]uint8) {
	s := &d.s
	nb := 4
	dcScan := dcScan2[:]
	if d.chroma == 2 {
		nb = 8
		dcScan = chroma422DCScan[:]
	}
	for c := range 2 {
		dc := &s.dc[1+c]
		*dc = [16]int32{}
		s.dcNZ[1+c] = 0
		if s.cbp&0x30 != 0 && d.cbfDC(catChromaDC, 1+c, true) {
			s.dcNZ[1+c] = d.cabacBlock(dc[:], catChromaDC, dcScan, nil, nb, true, d.chroma == 2)
			s.cbpHi |= 0x40 << c
		}
	}
	for c := range 2 {
		list := s.listOf(1 + c)
		dq := d.dq.dq4[list][s.qpc[c]][:]
		coef := &s.coef[1+c]
		nz := &s.nzCache[1+c]
		for b := range nb {
			blk := coef[b*16 : b*16+16]
			clear(blk)
			idx := c8(b&1, b>>1)
			nz[idx] = 0
			if s.cbp&0x20 != 0 && d.cbf(catChromaAC, 1+c, idx) {
				nz[idx] = uint8(d.cabacBlock(blk, catChromaAC, scan[1:], dq, 15, false, false))
			}
		}
	}
}
