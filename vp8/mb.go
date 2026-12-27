package vp8

import (
	"math/bits"

	"github.com/samyfodil/avrid/kern"
)

// Subblock intra modes, in the order the mode probabilities index them;
// the first four are also the 16×16 and chroma modes.
const (
	predDC = iota
	predTM
	predVE
	predHE
	predRD
	predVR
	predLD
	predVL
	predHD
	predHU
	predDCNoLeft // DC from the top row alone
	predDCNoTop  // DC from the left column alone
	predDCNone   // 128
)

// mbState is the state of the macroblock being decoded.
type mbState struct {
	leftNz, leftNzY2 uint8
	leftPred         [4]uint8
	y16              bool // the luma has a Y2 block: neither B_PRED nor split
	predY16, predC8  uint8
	predY4           [16]uint8
	nzDC, nzAC       uint32
	tokens           bool // some block had a token past its first EOB
}

// frameRows decodes the frame's macroblocks into the current picture.
func (d *Decoder) frameRows() {
	p := &d.pics[d.cur]
	d.intraEdges(p)
	clear(d.upNz)
	clear(d.upNzY2)
	clear(d.upPred)
	var m mbState
	for mby := range d.mbh {
		tok := &d.op[mby&(d.f.nPart-1)]
		m.leftNz, m.leftNzY2 = 0, 0
		m.leftPred = [4]uint8{}
		for mbx := range d.mbw {
			d.macroblock(p, &m, mbx, mby, tok)
		}
		// vp8_extend_mb_row: the last macroblock of the next row takes
		// this row's last sample as its top-right.
		r := p.y.off + (16*mby+15)*p.y.stride + p.y.w
		for i := range 4 {
			p.y.buf[r+i] = p.y.buf[r-1]
		}
		if d.WebP && (d.fp.eof || tok.eof) {
			d.err = ErrTruncated
			return
		}
	}
	if d.WebP || d.keyed {
		return
	}
	// libvpx starts a stream only from a key frame it decoded whole.
	over := d.fp.overrun()
	for i := range d.f.nPart {
		over = over || d.op[i].overrun()
	}
	if over {
		d.err = ErrTruncated
	}
}

// intraEdges sets the samples intra prediction takes above and left of
// the frame, as vp8_setup_intra_recon: 127 above, 129 left.
func (d *Decoder) intraEdges(p *picture) {
	for _, pl := range [3]*plane{&p.y, &p.u, &p.v} {
		row := pl.buf[pl.off-pl.stride-1 : pl.off-pl.stride+pl.w+4]
		for i := range row {
			row[i] = 127
		}
		for y := range pl.h {
			pl.buf[pl.off+y*pl.stride-1] = 129
		}
	}
}

func (d *Decoder) macroblock(p *picture, m *mbState, mbx, mby int, tok *boolDec) {
	f, fp := &d.f, &d.fp
	mi := &d.mbs[(mby+1)*(d.mbw+1)+mbx+1]
	seg := &d.segMap[mby*d.mbw+mbx]
	if d.seg.updateMap {
		if !fp.bit(d.seg.prob[0]) {
			*seg = uint8(bit01(fp.bit(d.seg.prob[1])))
		} else {
			*seg = 2 + uint8(bit01(fp.bit(d.seg.prob[2])))
		}
	} else if f.key {
		*seg = 0
	}
	skip := f.useSkip && fp.bit(f.skipProb)
	sub := d.subs[16*(mby*d.mbw+mbx):][:16]
	if f.key || !fp.bit(f.intraProb) {
		d.intraModes(m, mi, mbx)
	} else {
		d.interModes(mi, sub, mbx, mby)
		m.y16 = mi.mode != modeSplit
	}
	w := d.w
	if !skip {
		clear(w.coeff[:])
		d.residuals(m, mbx, *seg, tok)
	} else {
		if m.y16 {
			m.leftNzY2, d.upNzY2[mbx] = 0, 0
		}
		m.leftNz, d.upNz[mbx] = 0, 0
		m.nzDC, m.nzAC, m.tokens = 0, 0, false
	}
	if mi.ref == refIntra {
		d.intraRecon(p, m, mbx, mby)
	} else {
		d.interPredict(p, mi, sub, mbx, mby)
		d.addResiduals(p, m, mbx, mby)
	}
	if f.level != 0 {
		ref, mode := int(mi.ref), 1
		switch mi.mode {
		case modeB:
			mode = 0
		case modeNearest, modeNear, modeNew:
			mode = 2
		case modeSplit:
			mode = 3
		}
		mi.lf = f.filters[*seg][ref][mode]
		if d.WebP {
			mi.inner = mi.mode == modeB || !skip && (m.nzDC != 0 || m.nzAC != 0)
		} else {
			mi.inner = mi.mode == modeB || mi.mode == modeSplit || !skip && m.tokens
		}
	}
}

// intraModes reads an intra macroblock's modes: with the key frames'
// probabilities and contexts, or an inter frame's.
func (d *Decoder) intraModes(m *mbState, mi *mbInfo, mbx int) {
	fp := &d.fp
	mi.ref, mi.mv, mi.split = refIntra, mvec{}, false
	up := d.upPred[4*mbx : 4*mbx+4]
	if d.f.key {
		if m.y16 = fp.bit(145); m.y16 {
			p := uint8(predDC)
			switch {
			case !fp.bit(156):
				if fp.bit(163) {
					p = predVE
				}
			case !fp.bit(128):
				p = predHE
			default:
				p = predTM
			}
			m.predY16 = p
			mi.mode = p
			for i := range 4 {
				up[i], m.leftPred[i] = p, p
			}
		} else {
			mi.mode = modeB
			for j := range 4 {
				p := m.leftPred[j]
				for i := range 4 {
					p = readBMode(fp, &kfBModeProb[up[i]][p])
					m.predY4[4*j+i] = p
					up[i] = p
				}
				m.leftPred[j] = p
			}
		}
		switch {
		case !fp.bit(142):
			m.predC8 = predDC
		case !fp.bit(114):
			m.predC8 = predVE
		case !fp.bit(183):
			m.predC8 = predHE
		default:
			m.predC8 = predTM
		}
		return
	}
	pr := &d.fc.ymode
	switch {
	case !fp.bit(pr[0]):
		mi.mode = modeDC
	case !fp.bit(pr[1]):
		mi.mode = modeV
		if fp.bit(pr[2]) {
			mi.mode = modeH
		}
	case !fp.bit(pr[3]):
		mi.mode = modeTM
	default:
		mi.mode = modeB
	}
	m.y16 = mi.mode != modeB
	if m.y16 {
		m.predY16 = mi.mode
	} else {
		for i := range m.predY4 {
			m.predY4[i] = readBMode(fp, &bModeProb)
		}
	}
	uv := &d.fc.uvmode
	switch {
	case !fp.bit(uv[0]):
		m.predC8 = predDC
	case !fp.bit(uv[1]):
		m.predC8 = predVE
	case !fp.bit(uv[2]):
		m.predC8 = predHE
	default:
		m.predC8 = predTM
	}
}

// readBMode reads a subblock mode with the tree of RFC 6386 section 11.2.
func readBMode(fp *boolDec, pr *[9]uint8) uint8 {
	switch {
	case !fp.bit(pr[0]):
		return predDC
	case !fp.bit(pr[1]):
		return predTM
	case !fp.bit(pr[2]):
		return predVE
	case !fp.bit(pr[3]):
		switch {
		case !fp.bit(pr[4]):
			return predHE
		case !fp.bit(pr[5]):
			return predRD
		}
		return predVR
	case !fp.bit(pr[6]):
		return predLD
	case !fp.bit(pr[7]):
		return predVL
	case !fp.bit(pr[8]):
		return predHD
	}
	return predHU
}

// interModes reads an inter macroblock's reference, mode and vectors
// (RFC 6386 section 16.3, libvpx's read_mb_modes).
func (d *Decoder) interModes(mi *mbInfo, sub []mvec, mbx, mby int) {
	fp, f := &d.fp, &d.f
	mi.ref = refLast
	if fp.bit(f.lastProb) {
		mi.ref = refGolden + uint8(bit01(fp.bit(f.goldenProb)))
	}
	mi.split = false
	ms := d.mbw + 1
	i := (mby+1)*ms + mbx + 1
	above, left, aboveLeft := &d.mbs[i-ms], &d.mbs[i-1], &d.mbs[i-ms-1]

	// find_near_mvs
	var mvs [4]mvec
	var cnt [4]int
	k := 0
	for n, nb := range [3]*mbInfo{above, left, aboveLeft} {
		if nb.ref == refIntra {
			continue
		}
		weight := 2
		if n == 2 {
			weight = 1
		}
		if nb.mv == (mvec{}) {
			cnt[0] += weight
			continue
		}
		v := nb.mv
		if d.signBias[nb.ref] != d.signBias[mi.ref] {
			v = mvec{-v.y, -v.x}
		}
		if v != mvs[k] {
			k++
			mvs[k] = v
		}
		cnt[k] += weight
	}
	if cnt[3] > 0 && mvs[k] == mvs[1] {
		cnt[1]++
	}
	cnt[3] = 2*(bit01(above.mode == modeSplit)+bit01(left.mode == modeSplit)) + bit01(aboveLeft.mode == modeSplit)
	if cnt[2] > cnt[1] {
		cnt[1], cnt[2] = cnt[2], cnt[1]
		mvs[1], mvs[2] = mvs[2], mvs[1]
	}
	if cnt[1] >= cnt[0] {
		mvs[0] = mvs[1]
	}

	switch {
	case !fp.bit(modeContexts[cnt[0]][0]):
		mi.mode, mi.mv = modeZero, mvec{}
	case !fp.bit(modeContexts[cnt[1]][1]):
		mi.mode, mi.mv = modeNearest, d.clampMV(mvs[1], mbx, mby)
	case !fp.bit(modeContexts[cnt[2]][2]):
		mi.mode, mi.mv = modeNear, d.clampMV(mvs[2], mbx, mby)
	case !fp.bit(modeContexts[cnt[3]][3]):
		best := d.clampMV(mvs[0], mbx, mby)
		mi.mode, mi.mv = modeNew, d.readMV(best)
	default:
		best := d.clampMV(mvs[0], mbx, mby)
		d.splitMVs(sub, best, left, above, mbx, mby)
		mi.mode, mi.mv, mi.split = modeSplit, sub[15], true
	}
}

// clampMV is vp8_clamp_mv2: v kept within 16 samples beyond the frame's
// edges for the macroblock at (mbx, mby).
func (d *Decoder) clampMV(v mvec, mbx, mby int) mvec {
	l, r := -(mbx*16+16)<<3, ((d.mbw-1-mbx)*16+16)<<3
	t, b := -(mby*16+16)<<3, ((d.mbh-1-mby)*16+16)<<3
	return mvec{int16(max(t, min(int(v.y), b))), int16(max(l, min(int(v.x), r)))}
}

// readMV reads a vector and adds it to base, as read_mv does, its
// components in quarter samples doubled.
func (d *Decoder) readMV(base mvec) mvec {
	y := int16(2 * d.mvComponent(&d.fc.mv[0]))
	x := int16(2 * d.mvComponent(&d.fc.mv[1]))
	return mvec{base.y + y, base.x + x}
}

// mvComponent is read_mvcomponent.
func (d *Decoder) mvComponent(p *[mvProbs]uint8) int {
	fp := &d.fp
	x := 0
	if fp.bit(p[mvIsShort]) {
		for i := range 3 {
			x += bit01(fp.bit(p[mvLong+i])) << i
		}
		for i := mvLongBits - 1; i > 3; i-- {
			x += bit01(fp.bit(p[mvLong+i])) << i
		}
		if x&0xfff0 == 0 || fp.bit(p[mvLong+3]) {
			x += 8
		}
	} else {
		s := p[mvShort:]
		if !fp.bit(s[0]) {
			if !fp.bit(s[1]) {
				x = bit01(fp.bit(s[2]))
			} else {
				x = 2 + bit01(fp.bit(s[3]))
			}
		} else if !fp.bit(s[4]) {
			x = 4 + bit01(fp.bit(s[5]))
		} else {
			x = 6 + bit01(fp.bit(s[6]))
		}
	}
	if x != 0 && fp.bit(p[mvSign]) {
		x = -x
	}
	return x
}

// splitMVs reads a split macroblock's partitions and their vectors into
// sub, as decode_split_mv.
func (d *Decoder) splitMVs(sub []mvec, best mvec, left, above *mbInfo, mbx, mby int) {
	fp := &d.fp
	s := 3
	if fp.bit(110) {
		s = 2
		if fp.bit(111) {
			s = bit01(fp.bit(150))
		}
	}
	var leftSub, aboveSub []mvec
	if left.split {
		leftSub = d.subs[16*(mby*d.mbw+mbx-1):][:16]
	}
	if above.split {
		aboveSub = d.subs[16*((mby-1)*d.mbw+mbx):][:16]
	}
	for j := range splitCount[s] {
		k := int(splitFirst[s][j])
		var lv, av mvec
		switch {
		case k&3 != 0:
			lv = sub[k-1]
		case leftSub != nil:
			lv = leftSub[k+3]
		default:
			lv = left.mv
		}
		switch {
		case k>>2 != 0:
			av = sub[k-4]
		case aboveSub != nil:
			av = aboveSub[k+12]
		default:
			av = above.mv
		}
		lz, az := lv == (mvec{}), av == (mvec{})
		var pr *[3]uint8
		switch {
		case lv == av && az:
			pr = &subMVRefProb[3]
		case lv == av:
			pr = &subMVRefProb[1]
		case az:
			pr = &subMVRefProb[4]
		case lz:
			pr = &subMVRefProb[2]
		default:
			pr = &subMVRefProb[0]
		}
		var v mvec
		switch {
		case !fp.bit(pr[0]):
			v = lv
		case !fp.bit(pr[1]):
			v = av
		case !fp.bit(pr[2]):
		default:
			v = d.readMV(best)
		}
		for b, part := range splitFill[s] {
			if int(part) == j {
				sub[b] = v
			}
		}
	}
}

var (
	bands   = [17]uint8{0, 1, 2, 3, 6, 4, 5, 6, 6, 6, 6, 6, 6, 6, 6, 7, 0}
	zigzag  = [16]uint8{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}
	cat3456 = [4][12]uint8{
		{173, 148, 140},
		{176, 155, 140, 135},
		{180, 157, 141, 134, 130},
		{254, 254, 243, 230, 196, 177, 153, 140, 133, 130, 129},
	}
)

// coeffs reads a block's coefficients from first on into c, dequantized,
// as libwebp's GetCoeffsFast, and returns the position in zigzag order
// after the last it read, first if it read none.
func (d *Decoder) coeffs(r *boolDec, plane int, ctx uint8, q [2]int32, first int, c []int16) int {
	prob := &d.fc.coef[plane]
	value, rng, nb := r.value, r.rng, r.bits
	var bit bool
	p := &prob[bands[first]][ctx]
	n := first
	for ; n < 16; n++ {
		if nb < 0 {
			value, nb = r.refill(value, nb)
		}
		if value, rng, nb, bit = decide(value, rng, nb, p[0]); !bit {
			break
		}
		for {
			if nb < 0 {
				value, nb = r.refill(value, nb)
			}
			if value, rng, nb, bit = decide(value, rng, nb, p[1]); bit {
				break
			}
			if n++; n == 16 {
				r.value, r.rng, r.bits = value, rng, nb
				return 16
			}
			p = &prob[bands[n]][0]
		}
		if nb < 0 {
			value, nb = r.refill(value, nb)
		}
		x := int32(1)
		if value, rng, nb, bit = decide(value, rng, nb, p[2]); !bit {
			p = &prob[bands[n+1]][1]
		} else {
			r.value, r.rng, r.bits = value, rng, nb
			x = r.large(p)
			value, rng, nb = r.value, r.rng, r.bits
			p = &prob[bands[n+1]][2]
		}
		if nb < 0 {
			value, nb = r.refill(value, nb)
		}
		value, rng, nb, x = signed(value, rng, nb, x)
		c[zigzag[n]] = int16(x * q[bit01(n > 0)])
	}
	r.value, r.rng, r.bits = value, rng, nb
	return n
}

// large reads the magnitude of a coefficient of more than 1 whose
// probabilities are p, as libwebp's GetLargeValue.
func (b *boolDec) large(p *[11]uint8) int32 {
	switch {
	case !b.bit(p[3]):
		if !b.bit(p[4]) {
			return 2
		}
		return 3 + int32(bit01(b.bit(p[5])))
	case !b.bit(p[6]):
		if !b.bit(p[7]) {
			return 5 + int32(bit01(b.bit(159)))
		}
		x := 7 + 2*int32(bit01(b.bit(165)))
		return x + int32(bit01(b.bit(145)))
	}
	b1 := bit01(b.bit(p[8]))
	b0 := bit01(b.bit(p[9+b1]))
	cat := 2*b1 + b0
	x := int32(0)
	for _, pr := range cat3456[cat] {
		if pr == 0 {
			break
		}
		x = 2*x + int32(bit01(b.bit(pr)))
	}
	return x + 3 + 8<<cat
}

// residuals reads the macroblock's coefficients.
func (d *Decoder) residuals(m *mbState, mbx int, seg uint8, r *boolDec) {
	w := d.w
	q := &d.f.quant[seg&3]
	plane, first := 3, 0
	m.tokens = false
	if m.y16 {
		end := d.coeffs(r, 1, m.leftNzY2+d.upNzY2[mbx], q[1], 0, w.coeff[384:400])
		nz := uint8(bit01(end > 0))
		m.leftNzY2, d.upNzY2[mbx] = nz, nz
		m.tokens = end > 0
		wht(&w.coeff)
		plane, first = 0, 1
	}
	var nzDC, nzAC uint32
	lnz, unz := m.leftNz, d.upNz[mbx]
	off := 0
	for y := range 4 {
		l := lnz >> y & 1
		for x := range 4 {
			end := d.coeffs(r, plane, l+(unz>>x&1), q[0], first, w.coeff[off:off+16])
			nz := uint8(bit01(end > first))
			unz = unz&^(1<<x) | nz<<x
			l = nz
			m.tokens = m.tokens || end > first
			nzAC |= uint32(bit01(end > 1)) << (4*y + x)
			if w.coeff[off] != 0 {
				nzDC |= 1 << (4*y + x)
			}
			off += 16
		}
		lnz = lnz&^(1<<y) | l<<y
	}
	for c := 0; c < 4; c += 2 {
		for y := range 2 {
			l := lnz >> (4 + c + y) & 1
			for x := range 2 {
				end := d.coeffs(r, 2, l+(unz>>(4+c+x)&1), q[2], 0, w.coeff[off:off+16])
				nz := uint8(bit01(end > 0))
				unz = unz&^(1<<(4+c+x)) | nz<<(4+c+x)
				l = nz
				m.tokens = m.tokens || end > 0
				bit := uint32(16 + 2*c + 2*y + x)
				nzAC |= uint32(bit01(end > 1)) << bit
				if w.coeff[off] != 0 {
					nzDC |= 1 << bit
				}
				off += 16
			}
			lnz = lnz&^(1<<(4+c+y)) | l<<(4+c+y)
		}
	}
	m.leftNz, d.upNz[mbx] = lnz, unz
	m.nzDC, m.nzAC = nzDC, nzAC
}

// wht inverts the Walsh-Hadamard transform of the Y2 block into the DC
// coefficients of the 16 Y blocks, as vp8_short_inv_walsh4x4_c with its
// first pass kept in 16 bits.
func wht(c *[25 * 16]int16) {
	var m [16]int16
	for i := range 4 {
		a0 := int32(c[384+i]) + int32(c[384+12+i])
		a1 := int32(c[384+4+i]) + int32(c[384+8+i])
		a2 := int32(c[384+4+i]) - int32(c[384+8+i])
		a3 := int32(c[384+i]) - int32(c[384+12+i])
		m[i], m[8+i], m[4+i], m[12+i] = int16(a0+a1), int16(a0-a1), int16(a3+a2), int16(a3-a2)
	}
	for i := range 4 {
		dc := int32(m[4*i]) + 3
		a0 := dc + int32(m[4*i+3])
		a1 := int32(m[4*i+1]) + int32(m[4*i+2])
		a2 := int32(m[4*i+1]) - int32(m[4*i+2])
		a3 := dc - int32(m[4*i+3])
		o := 64 * i
		c[o], c[o+16], c[o+32], c[o+48] = int16((a0+a1)>>3), int16((a3+a2)>>3), int16((a0-a1)>>3), int16((a3-a2)>>3)
	}
}

func clip8(x int32) uint8 {
	if uint32(x) > 255 {
		if x < 0 {
			return 0
		}
		return 255
	}
	return uint8(x)
}

// block adds the residual of block n, coefficients c, to the 4×4 samples
// at buf[o], rows stride apart: its inverse DCT, or for a block with only
// a DC coefficient that over 8, rounded.
func block(buf []byte, o, stride int, m *mbState, n int, c []int16) {
	switch {
	case m.nzAC>>n&1 != 0:
		kern.VP8IDCT(buf[o:], stride, (*[16]int16)(c))
	case m.nzDC>>n&1 != 0:
		dc := (int32(c[0]) + 4) >> 3
		for j := range 4 {
			r := buf[o+j*stride : o+j*stride+4 : o+j*stride+4]
			for i := range r {
				r[i] = clip8(int32(r[i]) + dc)
			}
		}
	}
}

// addResiduals adds an inter macroblock's residuals to its prediction.
func (d *Decoder) addResiduals(p *picture, m *mbState, mbx, mby int) {
	if m.nzDC == 0 && m.nzAC == 0 {
		return
	}
	c := d.w.coeff[:]
	yo := p.y.off + 16*mby*p.y.stride + 16*mbx
	for n := range 16 {
		block(p.y.buf, yo+4*(n/4)*p.y.stride+4*(n%4), p.y.stride, m, n, c[16*n:16*n+16])
	}
	co := p.u.off + 8*mby*p.u.stride + 8*mbx
	for i, pl := range [2]*plane{&p.u, &p.v} {
		for n := range 4 {
			k := 16 + 4*i + n
			block(pl.buf, co+4*(n/2)*pl.stride+4*(n%2), pl.stride, m, k, c[16*k:16*k+16])
		}
	}
}

func edgeMode(mbx, mby int, p uint8) uint8 {
	if p != predDC {
		return p
	}
	switch {
	case mbx == 0 && mby == 0:
		return predDCNone
	case mbx == 0:
		return predDCNoLeft
	case mby == 0:
		return predDCNoTop
	}
	return predDC
}

// intraRecon predicts an intra macroblock from the samples around it and
// adds its residuals.
func (d *Decoder) intraRecon(p *picture, m *mbState, mbx, mby int) {
	c := d.w.coeff[:]
	ys := p.y.stride
	yo := p.y.off + 16*mby*ys + 16*mbx
	if m.y16 {
		predBig(p.y.buf, yo, ys, 16, edgeMode(mbx, mby, m.predY16))
		for n := range 16 {
			block(p.y.buf, yo+4*(n/4)*ys+4*(n%4), ys, m, n, c[16*n:16*n+16])
		}
	} else {
		// The subblocks of the right column below the first take the
		// macroblock's top-right, as intra_prediction_down_copy gives it.
		var tr [4]uint8
		copy(tr[:], p.y.buf[yo-ys+16:yo-ys+20])
		for n := range 16 {
			o := yo + 4*(n/4)*ys + 4*(n%4)
			var right []byte
			if n%4 == 3 && n > 3 {
				right = tr[:]
			} else {
				right = p.y.buf[o-ys+4 : o-ys+8]
			}
			pred4(p.y.buf, o, ys, right, m.predY4[n])
			block(p.y.buf, o, ys, m, n, c[16*n:16*n+16])
		}
	}
	mode := edgeMode(mbx, mby, m.predC8)
	co := p.u.off + 8*mby*p.u.stride + 8*mbx
	for i, pl := range [2]*plane{&p.u, &p.v} {
		predBig(pl.buf, co, pl.stride, 8, mode)
		for n := range 4 {
			k := 16 + 4*i + n
			block(pl.buf, co+4*(n/2)*pl.stride+4*(n%2), pl.stride, m, k, c[16*k:16*k+16])
		}
	}
}

// predBig predicts the n×n block (16 for luma, 8 for chroma) at buf[o],
// rows stride apart, from the row above it and the column left of it.
func predBig(buf []byte, o, stride, n int, mode uint8) {
	var top [16]uint8
	var left [16]int16
	above := buf[o-stride : o-stride+n]
	switch mode {
	case predDC, predDCNoLeft, predDCNoTop:
		sum, k := 0, bits.Len(uint(n))-2
		if mode != predDCNoTop {
			for _, v := range above {
				sum += int(v)
			}
			k++
		}
		if mode != predDCNoLeft {
			for j := range n {
				sum += int(buf[o+j*stride-1])
			}
			k++
		}
		dc := int16((sum + 1<<(k-1)) >> k)
		for j := range n {
			left[j] = dc
		}
	case predDCNone:
		for j := range n {
			left[j] = 128
		}
	case predTM:
		copy(top[:], above)
		tl := int16(buf[o-stride-1])
		for j := range n {
			left[j] = int16(buf[o+j*stride-1]) - tl
		}
	case predVE:
		copy(top[:], above)
	case predHE:
		for j := range n {
			left[j] = int16(buf[o+j*stride-1])
		}
	}
	kern.VP8Predict(buf[o:], stride, n, &top, &left)
}

func avg3(a, b, c uint8) uint8 { return uint8((int(a) + 2*int(b) + int(c) + 2) >> 2) }
func avg2(a, b uint8) uint8    { return uint8((int(a) + int(b) + 1) >> 1) }

// pred4 predicts the 4×4 luma block at buf[o], rows stride apart, whose
// top-right four samples are right. A is the top-left sample, B-I the row
// above and its top-right, P-S the column to the left.
func pred4(buf []byte, o, stride int, right []byte, mode uint8) {
	P, Q, R, S := buf[o-1], buf[o+stride-1], buf[o+2*stride-1], buf[o+3*stride-1]
	a := buf[o-stride-1 : o-stride+4]
	A, B, C, D, E := a[0], a[1], a[2], a[3], a[4]
	F, G, H, I := right[0], right[1], right[2], right[3]
	var out [16]uint8
	switch mode {
	case predDC:
		dc := int16((4 + int(B) + int(C) + int(D) + int(E) + int(P) + int(Q) + int(R) + int(S)) >> 3)
		kern.VP8Predict(buf[o:], stride, 4, &[16]uint8{}, &[16]int16{dc, dc, dc, dc})
		return
	case predTM:
		t := int16(A)
		kern.VP8Predict(buf[o:], stride, 4, &[16]uint8{B, C, D, E}, &[16]int16{int16(P) - t, int16(Q) - t, int16(R) - t, int16(S) - t})
		return
	case predVE:
		top := [16]uint8{avg3(A, B, C), avg3(B, C, D), avg3(C, D, E), avg3(D, E, F)}
		kern.VP8Predict(buf[o:], stride, 4, &top, &[16]int16{})
		return
	case predHE:
		left := [16]int16{int16(avg3(A, P, Q)), int16(avg3(P, Q, R)), int16(avg3(Q, R, S)), int16(avg3(R, S, S))}
		kern.VP8Predict(buf[o:], stride, 4, &[16]uint8{}, &left)
		return
	case predRD:
		srq, rqp, qpa, pab := avg3(S, R, Q), avg3(R, Q, P), avg3(Q, P, A), avg3(P, A, B)
		abc, bcd, cde := avg3(A, B, C), avg3(B, C, D), avg3(C, D, E)
		out = [16]uint8{
			pab, abc, bcd, cde,
			qpa, pab, abc, bcd,
			rqp, qpa, pab, abc,
			srq, rqp, qpa, pab,
		}
	case predVR:
		ab, bc, cd, de := avg2(A, B), avg2(B, C), avg2(C, D), avg2(D, E)
		rqp, qpa, pab := avg3(R, Q, P), avg3(Q, P, A), avg3(P, A, B)
		abc, bcd, cde := avg3(A, B, C), avg3(B, C, D), avg3(C, D, E)
		out = [16]uint8{
			ab, bc, cd, de,
			pab, abc, bcd, cde,
			qpa, ab, bc, cd,
			rqp, pab, abc, bcd,
		}
	case predLD:
		bcd, cde, def, efg := avg3(B, C, D), avg3(C, D, E), avg3(D, E, F), avg3(E, F, G)
		fgh, ghi, hii := avg3(F, G, H), avg3(G, H, I), avg3(H, I, I)
		out = [16]uint8{
			bcd, cde, def, efg,
			cde, def, efg, fgh,
			def, efg, fgh, ghi,
			efg, fgh, ghi, hii,
		}
	case predVL:
		bc, cd, de, ef := avg2(B, C), avg2(C, D), avg2(D, E), avg2(E, F)
		bcd, cde, def, efg := avg3(B, C, D), avg3(C, D, E), avg3(D, E, F), avg3(E, F, G)
		fgh, ghi := avg3(F, G, H), avg3(G, H, I)
		out = [16]uint8{
			bc, cd, de, ef,
			bcd, cde, def, efg,
			cd, de, ef, fgh,
			cde, def, efg, ghi,
		}
	case predHD:
		sr, rq, qp, pa := avg2(S, R), avg2(R, Q), avg2(Q, P), avg2(P, A)
		srq, rqp, qpa, pab := avg3(S, R, Q), avg3(R, Q, P), avg3(Q, P, A), avg3(P, A, B)
		abc, bcd := avg3(A, B, C), avg3(B, C, D)
		out = [16]uint8{
			pa, pab, abc, bcd,
			qp, qpa, pa, pab,
			rq, rqp, qp, qpa,
			sr, srq, rq, rqp,
		}
	case predHU:
		pq, qr, rs := avg2(P, Q), avg2(Q, R), avg2(R, S)
		pqr, qrs, rss := avg3(P, Q, R), avg3(Q, R, S), avg3(R, S, S)
		out = [16]uint8{
			pq, pqr, qr, qrs,
			qr, qrs, rs, rss,
			rs, rss, S, S,
			S, S, S, S,
		}
	}
	for j := range 4 {
		copy(buf[o+j*stride:o+j*stride+4], out[4*j:4*j+4])
	}
}
