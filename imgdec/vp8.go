package imgdec

import (
	"encoding/binary"
	"math/bits"
	"unsafe"

	"github.com/samyfodil/avrid/kern"
)

// boolDec is VP8's boolean entropy decoder (RFC 6386 section 7), reading
// as libwebp's does: seven bytes at a time while eight remain, then byte by
// byte, and one zero byte past the end before it reports eof.
type boolDec struct {
	buf   []byte
	pos   int
	value uint64
	rng   uint32 // range - 1
	bits  int    // the bits of value below the 8 being decoded
	eof   bool
}

func (b *boolDec) init(buf []byte) {
	*b = boolDec{buf: buf, rng: 254, bits: -8}
	b.load()
}

func (b *boolDec) load() {
	if b.pos+8 <= len(b.buf) {
		b.value = b.value<<56 | binary.BigEndian.Uint64(b.buf[b.pos:])>>8
		b.pos += 7
		b.bits += 56
		return
	}
	switch {
	case b.pos < len(b.buf):
		b.value = b.value<<8 | uint64(b.buf[b.pos])
		b.pos++
		b.bits += 8
	case !b.eof:
		b.value <<= 8
		b.bits += 8
		b.eof = true
	default:
		b.bits = 0
	}
}

func (b *boolDec) bit(prob uint8) bool {
	if b.bits < 0 {
		b.load()
	}
	var bit bool
	b.value, b.rng, b.bits, bit = decide(b.value, b.rng, b.bits, prob)
	return bit
}

// decide is the bit of probability prob/256 of being 0 that a decoder
// with value, rng and nb bits below the 8 being decoded, nb >= 0, reads,
// and its state after it, as libwebp's VP8GetBit.
func decide(value uint64, rng uint32, nb int, prob uint8) (uint64, uint32, int, bool) {
	split := rng * uint32(prob) >> 8
	bit := uint32(value>>uint(nb)) > split
	if bit {
		rng -= split
		value -= uint64(split+1) << uint(nb)
	} else {
		rng = split + 1
	}
	shift := 8 - bits.Len32(rng)
	return value, rng<<shift - 1, nb - shift, bit
}

// signed is v, or -v where the bit of probability one half read next is
// set, with the decoder's state after it, as libwebp's VP8GetSigned. It
// needs rng < 254, as it is after any bit.
func signed(value uint64, rng uint32, nb int, v int32) (uint64, uint32, int, int32) {
	split := rng >> 1
	mask := int32(split-uint32(value>>uint(nb))) >> 31
	value -= uint64((split+1)&uint32(mask)) << uint(nb)
	return value, (rng + uint32(mask)) | 1, nb - 1, (v ^ mask) - mask
}

// refill is load for a decoder whose value and bits are held apart.
func (b *boolDec) refill(value uint64, nb int) (uint64, int) {
	b.value, b.bits = value, nb
	b.load()
	return b.value, b.bits
}

// lit reads an n-bit unsigned literal, most significant bit first.
func (b *boolDec) lit(n int) int {
	v := 0
	for range n {
		v <<= 1
		if b.bit(128) {
			v |= 1
		}
	}
	return v
}

// opt reads a flag and, if it is set, an n-bit magnitude and its sign.
func (b *boolDec) opt(n int) int {
	if !b.bit(128) {
		return 0
	}
	v := b.lit(n)
	if b.bit(128) {
		return -v
	}
	return v
}

func bit01(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Intra prediction modes, in the order the mode probabilities index them.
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

type vp8Filter struct {
	limit, ilevel, hev uint8
	inner              bool
}

// vp8Work is the decoder's fixed-size working state.
type vp8Work struct {
	prob [4][8][3][11]uint8
	// coeff holds a macroblock's 16 Y, 4 U and 4 V blocks, then Y2.
	coeff [16*16 + 2*4*16 + 16]int16
	// ybr is a macroblock's samples with the row above and the column to
	// the left: Y at rows 1-16, columns 8-23 (and four more above for the
	// top-right), U at rows 18-25, columns 8-15, V at columns 24-31.
	ybr [26][32]uint8
}

// at is ybr from row y, column x on, its rows 32 bytes apart.
func (t *vp8Work) at(y, x int) []byte {
	return unsafe.Slice(&t.ybr[0][0], len(t.ybr)*32)[32*y+x:]
}

// vp8Dec decodes a VP8 key frame into Y, U and V planes in scratch.
type vp8Dec struct {
	t        *vp8Work
	w, h     int
	mbw, mbh int
	fp       boolDec
	op       [8]boolDec
	nOP      int

	useSeg, updateMap, absDelta bool
	segQ, segLF                 [4]int
	segProb                     [3]uint8

	simple        bool
	level, sharp  int
	useLFDelta    bool
	refLF, modeLF [4]int
	fparams       [4][2]vp8Filter
	filt          []vp8Filter

	quant    [4][3][2]int32 // segment, Y1/Y2/UV, DC/AC
	useSkip  bool
	skipProb uint8

	segment              int
	leftPred             [4]uint8
	leftNz, leftNzY2     uint8
	upPred, upNz, upNzY2 []uint8
	nzDC, nzAC           uint32
	y16                  bool
	predY16, predC8      uint8
	predY4               [4][4]uint8
	y, u, v              []byte
	ys, cs               int
}

// header parses a VP8 frame's tag and size.
func (v *vp8Dec) header(b []byte) error {
	if len(b) < 10 {
		return errTruncated
	}
	tag := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
	if tag&1 != 0 || (tag>>1)&7 > 3 || (tag>>4)&1 == 0 || b[3] != 0x9d || b[4] != 0x01 || b[5] != 0x2a {
		return errFormat
	}
	v.w = int(binary.LittleEndian.Uint16(b[6:]) & 0x3fff)
	v.h = int(binary.LittleEndian.Uint16(b[8:]) & 0x3fff)
	if v.w == 0 || v.h == 0 {
		return errFormat
	}
	return nil
}

// decode decodes the frame whose header has been parsed.
func (v *vp8Dec) decode(b []byte, d *dst) error {
	part := int(uint32(b[0])>>5 | uint32(b[1])<<3 | uint32(b[2])<<11)
	b = b[10:]
	if part > len(b) {
		return errTruncated
	}
	v.t = scratchOf[vp8Work](d)
	v.t.prob = vp8DefaultProb
	v.mbw, v.mbh = (v.w+15)>>4, (v.h+15)>>4
	v.ys, v.cs = 16*v.mbw, 8*v.mbw
	v.y = d.bytes(v.ys*16*v.mbh, 0)
	v.u = d.bytes(v.cs*8*v.mbh, 0)
	v.v = d.bytes(v.cs*8*v.mbh, 0)
	v.upPred = d.bytes(4*v.mbw, 0)
	v.upNz = d.bytes(v.mbw, 0)
	v.upNzY2 = d.bytes(v.mbw, 0)
	if err := v.headers(b[:part], b[part:]); err != nil {
		return err
	}
	if v.level != 0 {
		v.filt = scratchSlice[vp8Filter](d, v.mbw*v.mbh)
	}
	for mby := range v.mbh {
		v.leftPred = [4]uint8{}
		v.leftNz, v.leftNzY2 = 0, 0
		tok := &v.op[mby&(v.nOP-1)]
		for mbx := range v.mbw {
			skip := v.macroblock(mbx, mby, tok)
			if v.filt != nil {
				f := v.fparams[v.segment][bit01(!v.y16)]
				f.inner = f.inner || !skip
				v.filt[mby*v.mbw+mbx] = f
			}
		}
		if v.fp.eof || tok.eof {
			return errTruncated
		}
	}
	if v.filt != nil {
		v.loopFilter()
	}
	return nil
}

func (v *vp8Dec) headers(first, rest []byte) error {
	fp := &v.fp
	fp.init(first)
	fp.bit(128) // color space
	fp.bit(128) // clamping
	if v.useSeg = fp.bit(128); v.useSeg {
		v.updateMap = fp.bit(128)
		if fp.bit(128) {
			v.absDelta = fp.bit(128)
			for i := range v.segQ {
				v.segQ[i] = fp.opt(7)
			}
			for i := range v.segLF {
				v.segLF[i] = fp.opt(6)
			}
		}
		if v.updateMap {
			for i := range v.segProb {
				v.segProb[i] = 255
				if fp.bit(128) {
					v.segProb[i] = uint8(fp.lit(8))
				}
			}
		}
	}
	v.simple = fp.bit(128)
	v.level = fp.lit(6)
	v.sharp = fp.lit(3)
	if v.useLFDelta = fp.bit(128); v.useLFDelta && fp.bit(128) {
		for i := range v.refLF {
			v.refLF[i] = fp.opt(6)
		}
		for i := range v.modeLF {
			v.modeLF[i] = fp.opt(6)
		}
	}
	v.nOP = 1 << fp.lit(2)
	n := 3 * (v.nOP - 1)
	if len(rest) < n {
		return errTruncated
	}
	sizes, data := rest[:n], rest[n:]
	for i := range v.nOP - 1 {
		ps := min(int(sizes[3*i])|int(sizes[3*i+1])<<8|int(sizes[3*i+2])<<16, len(data))
		v.op[i].init(data[:ps])
		data = data[ps:]
	}
	if len(data) == 0 {
		return errTruncated
	}
	v.op[v.nOP-1].init(data)

	base := fp.lit(7)
	var dq [5]int // Y1 DC, Y2 DC, Y2 AC, UV DC, UV AC
	for i := range dq {
		dq[i] = fp.opt(4)
	}
	for s := range v.quant {
		q := base
		if v.useSeg {
			q = v.segQ[s]
			if !v.absDelta {
				q += base
			}
		}
		at := func(t *[128]uint16, i, hi int) int32 { return int32(t[max(0, min(q+i, hi))]) }
		m := &v.quant[s]
		m[0] = [2]int32{at(&vp8DCQ, dq[0], 127), at(&vp8ACQ, 0, 127)}
		m[1] = [2]int32{2 * at(&vp8DCQ, dq[1], 127), max(8, at(&vp8ACQ, dq[2], 127)*101581>>16)}
		m[2] = [2]int32{at(&vp8DCQ, dq[3], 117), at(&vp8ACQ, dq[4], 127)}
	}
	fp.bit(128) // refresh entropy probabilities: only for later frames
	for i := range v.t.prob {
		for j := range v.t.prob[i] {
			for k := range v.t.prob[i][j] {
				for l := range v.t.prob[i][j][k] {
					if fp.bit(vp8ProbUpdate[i][j][k][l]) {
						v.t.prob[i][j][k][l] = uint8(fp.lit(8))
					}
				}
			}
		}
	}
	if v.useSkip = fp.bit(128); v.useSkip {
		v.skipProb = uint8(fp.lit(8))
	}
	if fp.eof {
		return errTruncated
	}
	if v.level != 0 {
		v.filterParams()
	}
	return nil
}

func (v *vp8Dec) filterParams() {
	for s := range v.fparams {
		base := v.level
		if v.useSeg {
			base = v.segLF[s]
			if !v.absDelta {
				base += v.level
			}
		}
		for i4 := range 2 {
			lv := base
			if v.useLFDelta {
				lv += v.refLF[0]
				if i4 == 1 {
					lv += v.modeLF[0]
				}
			}
			lv = max(0, min(lv, 63))
			f := vp8Filter{inner: i4 == 1}
			if lv > 0 {
				il := lv
				if v.sharp > 0 {
					if v.sharp > 4 {
						il >>= 2
					} else {
						il >>= 1
					}
					il = min(il, 9-v.sharp)
				}
				il = max(il, 1)
				f.limit, f.ilevel = uint8(2*lv+il), uint8(il)
				switch {
				case lv >= 40:
					f.hev = 2
				case lv >= 15:
					f.hev = 1
				}
			}
			v.fparams[s][i4] = f
		}
	}
}

// macroblock decodes one macroblock and reports whether it has no
// non-zero coefficients.
func (v *vp8Dec) macroblock(mbx, mby int, tok *boolDec) bool {
	fp, t := &v.fp, v.t
	if v.updateMap {
		if !fp.bit(v.segProb[0]) {
			v.segment = bit01(fp.bit(v.segProb[1]))
		} else {
			v.segment = 2 + bit01(fp.bit(v.segProb[2]))
		}
	}
	skip := v.useSkip && fp.bit(v.skipProb)
	clear(t.coeff[:])
	v.prepare(mbx, mby)
	up := v.upPred[4*mbx : 4*mbx+4]
	if v.y16 = fp.bit(145); v.y16 {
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
		v.predY16 = p
		for i := range 4 {
			up[i], v.leftPred[i] = p, p
		}
	} else {
		for j := range 4 {
			p := v.leftPred[j]
			for i := range 4 {
				pr := &vp8ModeProb[up[i]][p]
				switch {
				case !fp.bit(pr[0]):
					p = predDC
				case !fp.bit(pr[1]):
					p = predTM
				case !fp.bit(pr[2]):
					p = predVE
				case !fp.bit(pr[3]):
					switch {
					case !fp.bit(pr[4]):
						p = predHE
					case !fp.bit(pr[5]):
						p = predRD
					default:
						p = predVR
					}
				case !fp.bit(pr[6]):
					p = predLD
				case !fp.bit(pr[7]):
					p = predVL
				case !fp.bit(pr[8]):
					p = predHD
				default:
					p = predHU
				}
				v.predY4[j][i] = p
				up[i] = p
			}
			v.leftPred[j] = p
		}
	}
	switch {
	case !fp.bit(142):
		v.predC8 = predDC
	case !fp.bit(114):
		v.predC8 = predVE
	case !fp.bit(183):
		v.predC8 = predHE
	default:
		v.predC8 = predTM
	}
	if !skip {
		skip = v.residuals(mbx, tok)
	} else {
		if v.y16 {
			v.leftNzY2, v.upNzY2[mbx] = 0, 0
		}
		v.leftNz, v.upNz[mbx] = 0, 0
		v.nzDC, v.nzAC = 0, 0
	}
	v.reconstruct(mbx, mby)
	for i, y := mby*16*v.ys+mbx*16, 0; y < 16; i, y = i+v.ys, y+1 {
		copy(v.y[i:i+16], t.ybr[1+y][8:24])
	}
	for i, y := mby*8*v.cs+mbx*8, 0; y < 8; i, y = i+v.cs, y+1 {
		copy(v.u[i:i+8], t.ybr[18+y][8:16])
		copy(v.v[i:i+8], t.ybr[18+y][24:32])
	}
	return skip
}

// prepare fills the row above and the column left of the macroblock in
// ybr: 127 above the image, 129 left of it, else the unfiltered samples
// decoded so far.
func (v *vp8Dec) prepare(mbx, mby int) {
	b := &v.t.ybr
	if mbx == 0 {
		for y := range 17 {
			b[y][7] = 129
		}
		for y := 17; y < 26; y++ {
			b[y][7], b[y][23] = 129, 129
		}
	} else {
		for y := range 17 {
			b[y][7] = b[y][23]
		}
		for y := 17; y < 26; y++ {
			b[y][7], b[y][23] = b[y][15], b[y][31]
		}
	}
	if mby == 0 {
		for x := 7; x < 28; x++ {
			b[0][x] = 127
		}
		for x := 7; x < 16; x++ {
			b[17][x] = 127
		}
		for x := 23; x < 32; x++ {
			b[17][x] = 127
		}
	} else {
		yo := (16*mby-1)*v.ys + 16*mbx
		copy(b[0][8:24], v.y[yo:yo+16])
		if mbx == v.mbw-1 {
			for x := 24; x < 28; x++ {
				b[0][x] = v.y[yo+15]
			}
		} else {
			copy(b[0][24:28], v.y[yo+16:yo+20])
		}
		co := (8*mby-1)*v.cs + 8*mbx
		copy(b[17][8:16], v.u[co:co+8])
		copy(b[17][24:32], v.v[co:co+8])
	}
	for y := 4; y < 16; y += 4 {
		copy(b[y][24:28], b[0][24:28])
	}
}

var (
	vp8Bands   = [17]uint8{0, 1, 2, 3, 6, 4, 5, 6, 6, 6, 6, 6, 6, 6, 6, 7, 0}
	vp8Zigzag  = [16]uint8{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}
	vp8Cat3456 = [4][12]uint8{
		{173, 148, 140},
		{176, 155, 140, 135},
		{180, 157, 141, 134, 130},
		{254, 254, 243, 230, 196, 177, 153, 140, 133, 130, 129},
	}
)

// coeffs reads a block's coefficients from first on into c, dequantized,
// as libwebp's GetCoeffsFast, and returns the position in zigzag order
// after the last it read, first if it read none.
func (v *vp8Dec) coeffs(r *boolDec, plane int, ctx uint8, q [2]int32, first int, c []int16) int {
	prob := &v.t.prob[plane]
	value, rng, nb := r.value, r.rng, r.bits
	var bit bool
	p := &prob[vp8Bands[first]][ctx]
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
			p = &prob[vp8Bands[n]][0]
		}
		if nb < 0 {
			value, nb = r.refill(value, nb)
		}
		x := int32(1)
		if value, rng, nb, bit = decide(value, rng, nb, p[2]); !bit {
			p = &prob[vp8Bands[n+1]][1]
		} else {
			r.value, r.rng, r.bits = value, rng, nb
			x = r.large(p)
			value, rng, nb = r.value, r.rng, r.bits
			p = &prob[vp8Bands[n+1]][2]
		}
		if nb < 0 {
			value, nb = r.refill(value, nb)
		}
		value, rng, nb, x = signed(value, rng, nb, x)
		c[vp8Zigzag[n]] = int16(x * q[bit01(n > 0)])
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
	for _, pr := range vp8Cat3456[cat] {
		if pr == 0 {
			break
		}
		x = 2*x + int32(bit01(b.bit(pr)))
	}
	return x + 3 + 8<<cat
}

// residuals reads the macroblock's coefficients and reports whether all
// are zero.
func (v *vp8Dec) residuals(mbx int, r *boolDec) bool {
	t := v.t
	q := &v.quant[v.segment]
	plane, first := 3, 0
	if v.y16 {
		nz := uint8(bit01(v.coeffs(r, 1, v.leftNzY2+v.upNzY2[mbx], q[1], 0, t.coeff[384:400]) > 0))
		v.leftNzY2, v.upNzY2[mbx] = nz, nz
		v.wht()
		plane, first = 0, 1
	}
	var nzDC, nzAC uint32
	lnz, unz := v.leftNz, v.upNz[mbx]
	off := 0
	for y := range 4 {
		l := lnz >> y & 1
		for x := range 4 {
			end := v.coeffs(r, plane, l+(unz>>x&1), q[0], first, t.coeff[off:off+16])
			nz := uint8(bit01(end > first))
			unz = unz&^(1<<x) | nz<<x
			l = nz
			nzAC |= uint32(bit01(end > 1)) << (4*y + x)
			if t.coeff[off] != 0 {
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
				end := v.coeffs(r, 2, l+(unz>>(4+c+x)&1), q[2], 0, t.coeff[off:off+16])
				nz := uint8(bit01(end > 0))
				unz = unz&^(1<<(4+c+x)) | nz<<(4+c+x)
				l = nz
				bit := uint32(16 + 2*c + 2*y + x)
				nzAC |= uint32(bit01(end > 1)) << bit
				if t.coeff[off] != 0 {
					nzDC |= 1 << bit
				}
				off += 16
			}
			lnz = lnz&^(1<<(4+c+y)) | l<<(4+c+y)
		}
	}
	v.leftNz, v.upNz[mbx] = lnz, unz
	v.nzDC, v.nzAC = nzDC, nzAC
	return nzDC == 0 && nzAC == 0
}

// wht inverts the Walsh-Hadamard transform of the Y2 block into the DC
// coefficients of the 16 Y blocks.
func (v *vp8Dec) wht() {
	c := &v.t.coeff
	var m [16]int32
	for i := range 4 {
		a0 := int32(c[384+i]) + int32(c[384+12+i])
		a1 := int32(c[384+4+i]) + int32(c[384+8+i])
		a2 := int32(c[384+4+i]) - int32(c[384+8+i])
		a3 := int32(c[384+i]) - int32(c[384+12+i])
		m[i], m[8+i], m[4+i], m[12+i] = a0+a1, a0-a1, a3+a2, a3-a2
	}
	for i := range 4 {
		dc := m[4*i] + 3
		a0 := dc + m[4*i+3]
		a1 := m[4*i+1] + m[4*i+2]
		a2 := m[4*i+1] - m[4*i+2]
		a3 := dc - m[4*i+3]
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

// idct adds block c's inverse DCT to the 4x4 samples at (y, x).
func (v *vp8Dec) idct(y, x int, c []int16) {
	kern.VP8IDCT(v.t.at(y, x), 32, (*[16]int16)(c))
}

func (v *vp8Dec) idctDC(y, x int, c []int16) {
	dc := (int32(c[0]) + 4) >> 3
	b := &v.t.ybr
	for j := range 4 {
		r := b[y+j][x : x+4 : x+4]
		for i := range r {
			r[i] = clip8(int32(r[i]) + dc)
		}
	}
}

func (v *vp8Dec) block(y, x, n int, c []int16) {
	switch {
	case v.nzAC>>n&1 != 0:
		v.idct(y, x, c)
	case v.nzDC>>n&1 != 0:
		v.idctDC(y, x, c)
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

func (v *vp8Dec) reconstruct(mbx, mby int) {
	t := v.t
	if v.y16 {
		v.predBig(1, 8, 16, edgeMode(mbx, mby, v.predY16))
		for n := range 16 {
			v.block(1+4*(n/4), 8+4*(n%4), n, t.coeff[16*n:16*n+16])
		}
	} else {
		for n := range 16 {
			y, x := 1+4*(n/4), 8+4*(n%4)
			v.pred4(y, x, v.predY4[n/4][n%4])
			v.block(y, x, n, t.coeff[16*n:16*n+16])
		}
	}
	p := edgeMode(mbx, mby, v.predC8)
	for c := range 2 {
		x := 8 + 16*c
		v.predBig(18, x, 8, p)
		for n := range 4 {
			v.block(18+4*(n/2), x+4*(n%2), 16+4*c+n, t.coeff[256+64*c+16*n:256+64*c+16*n+16])
		}
	}
}

// predBig predicts an n×n block (16 for luma, 8 for chroma) at (y, x).
func (v *vp8Dec) predBig(y, x, n int, mode uint8) {
	b := &v.t.ybr
	var top [16]uint8
	var left [16]int16
	switch mode {
	case predDC, predDCNoLeft, predDCNoTop:
		sum, k := 0, bits.Len(uint(n))-2
		if mode != predDCNoTop {
			for i := range n {
				sum += int(b[y-1][x+i])
			}
			k++
		}
		if mode != predDCNoLeft {
			for j := range n {
				sum += int(b[y+j][x-1])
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
		copy(top[:], b[y-1][x:x+n])
		tl := int16(b[y-1][x-1])
		for j := range n {
			left[j] = int16(b[y+j][x-1]) - tl
		}
	case predVE:
		copy(top[:], b[y-1][x:x+n])
	case predHE:
		for j := range n {
			left[j] = int16(b[y+j][x-1])
		}
	}
	kern.VP8Predict(v.t.at(y, x), 32, n, &top, &left)
}

func avg3(a, b, c uint8) uint8 { return uint8((int(a) + 2*int(b) + int(c) + 2) >> 2) }
func avg2(a, b uint8) uint8    { return uint8((int(a) + int(b) + 1) >> 1) }

// pred4 predicts a 4×4 luma block at (y, x). A is the top-left sample,
// B-I the row above and its top-right, P-S the column to the left.
func (v *vp8Dec) pred4(y, x int, mode uint8) {
	b := &v.t.ybr
	P, Q, R, S := b[y][x-1], b[y+1][x-1], b[y+2][x-1], b[y+3][x-1]
	A := b[y-1][x-1]
	B, C, D, E := b[y-1][x], b[y-1][x+1], b[y-1][x+2], b[y-1][x+3]
	F, G, H, I := b[y-1][x+4], b[y-1][x+5], b[y-1][x+6], b[y-1][x+7]
	var o [16]uint8
	switch mode {
	case predDC:
		dc := int16((4 + int(B) + int(C) + int(D) + int(E) + int(P) + int(Q) + int(R) + int(S)) >> 3)
		kern.VP8Predict(v.t.at(y, x), 32, 4, &[16]uint8{}, &[16]int16{dc, dc, dc, dc})
		return
	case predTM:
		a := int16(A)
		kern.VP8Predict(v.t.at(y, x), 32, 4, &[16]uint8{B, C, D, E}, &[16]int16{int16(P) - a, int16(Q) - a, int16(R) - a, int16(S) - a})
		return
	case predVE:
		top := [16]uint8{avg3(A, B, C), avg3(B, C, D), avg3(C, D, E), avg3(D, E, F)}
		kern.VP8Predict(v.t.at(y, x), 32, 4, &top, &[16]int16{})
		return
	case predHE:
		left := [16]int16{int16(avg3(A, P, Q)), int16(avg3(P, Q, R)), int16(avg3(Q, R, S)), int16(avg3(R, S, S))}
		kern.VP8Predict(v.t.at(y, x), 32, 4, &[16]uint8{}, &left)
		return
	case predRD:
		srq, rqp, qpa, pab := avg3(S, R, Q), avg3(R, Q, P), avg3(Q, P, A), avg3(P, A, B)
		abc, bcd, cde := avg3(A, B, C), avg3(B, C, D), avg3(C, D, E)
		o = [16]uint8{
			pab, abc, bcd, cde,
			qpa, pab, abc, bcd,
			rqp, qpa, pab, abc,
			srq, rqp, qpa, pab,
		}
	case predVR:
		ab, bc, cd, de := avg2(A, B), avg2(B, C), avg2(C, D), avg2(D, E)
		rqp, qpa, pab := avg3(R, Q, P), avg3(Q, P, A), avg3(P, A, B)
		abc, bcd, cde := avg3(A, B, C), avg3(B, C, D), avg3(C, D, E)
		o = [16]uint8{
			ab, bc, cd, de,
			pab, abc, bcd, cde,
			qpa, ab, bc, cd,
			rqp, pab, abc, bcd,
		}
	case predLD:
		bcd, cde, def, efg := avg3(B, C, D), avg3(C, D, E), avg3(D, E, F), avg3(E, F, G)
		fgh, ghi, hii := avg3(F, G, H), avg3(G, H, I), avg3(H, I, I)
		o = [16]uint8{
			bcd, cde, def, efg,
			cde, def, efg, fgh,
			def, efg, fgh, ghi,
			efg, fgh, ghi, hii,
		}
	case predVL:
		bc, cd, de, ef := avg2(B, C), avg2(C, D), avg2(D, E), avg2(E, F)
		bcd, cde, def, efg := avg3(B, C, D), avg3(C, D, E), avg3(D, E, F), avg3(E, F, G)
		fgh, ghi := avg3(F, G, H), avg3(G, H, I)
		o = [16]uint8{
			bc, cd, de, ef,
			bcd, cde, def, efg,
			cd, de, ef, fgh,
			cde, def, efg, ghi,
		}
	case predHD:
		sr, rq, qp, pa := avg2(S, R), avg2(R, Q), avg2(Q, P), avg2(P, A)
		srq, rqp, qpa, pab := avg3(S, R, Q), avg3(R, Q, P), avg3(Q, P, A), avg3(P, A, B)
		abc, bcd := avg3(A, B, C), avg3(B, C, D)
		o = [16]uint8{
			pa, pab, abc, bcd,
			qp, qpa, pa, pab,
			rq, rqp, qp, qpa,
			sr, srq, rq, rqp,
		}
	case predHU:
		pq, qr, rs := avg2(P, Q), avg2(Q, R), avg2(R, S)
		pqr, qrs, rss := avg3(P, Q, R), avg3(Q, R, S), avg3(R, S, S)
		o = [16]uint8{
			pq, pqr, qr, qrs,
			qr, qrs, rs, rss,
			rs, rss, S, S,
			S, S, S, S,
		}
	}
	for j := range 4 {
		copy(b[y+j][x:x+4], o[4*j:4*j+4])
	}
}

func (v *vp8Dec) loopFilter() {
	for mby := range v.mbh {
		for mbx := range v.mbw {
			f := v.filt[mby*v.mbw+mbx]
			if f.limit == 0 {
				continue
			}
			l, il, hl := int(f.limit), int(f.ilevel), int(f.hev)
			yi := 16*mby*v.ys + 16*mbx
			ci := 8*mby*v.cs + 8*mbx
			if v.simple {
				if mbx > 0 {
					filter2(v.y, l+4, yi, v.ys, 1)
				}
				if f.inner {
					for k := 4; k < 16; k += 4 {
						filter2(v.y, l, yi+k, v.ys, 1)
					}
				}
				if mby > 0 {
					filter2(v.y, l+4, yi, 1, v.ys)
				}
				if f.inner {
					for k := 4; k < 16; k += 4 {
						filter2(v.y, l, yi+k*v.ys, 1, v.ys)
					}
				}
				continue
			}
			e := 0
			if mbx > 0 {
				e |= kern.VP8Left
			}
			if mby > 0 {
				e |= kern.VP8Top
			}
			if f.inner {
				e |= kern.VP8Inner
			}
			kern.VP8FilterLuma(v.y, yi, v.ys, e, l, il, hl)
			kern.VP8FilterChroma(v.u, v.v, ci, v.cs, e, l, il, hl)
		}
	}
}

func iabs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func sclamp(x, lo, hi int) int { return max(lo, min(x, hi)) }

func clamp255(x int) uint8 { return uint8(max(0, min(x, 255))) }

// filter2 is the simple filter across the 16 edge pixels from index,
// iStep apart, with jStep across the edge.
func filter2(pix []byte, limit, index, iStep, jStep int) {
	for n := 16; n > 0; n, index = n-1, index+iStep {
		p1, p0 := int(pix[index-2*jStep]), int(pix[index-jStep])
		q0, q1 := int(pix[index]), int(pix[index+jStep])
		if 4*iabs(p0-q0)+iabs(p1-q1) > 2*limit+1 {
			continue
		}
		a := 3*(q0-p0) + sclamp(p1-q1, -128, 127)
		a1, a2 := sclamp((a+4)>>3, -16, 15), sclamp((a+3)>>3, -16, 15)
		pix[index-jStep] = clamp255(p0 + a2)
		pix[index] = clamp255(q0 - a1)
	}
}
