package imgdec

import (
	"encoding/binary"
	"math/bits"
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
	split := b.rng * uint32(prob) >> 8
	var rng uint32
	bit := uint32(b.value>>uint(b.bits)) > split
	if bit {
		rng = b.rng - split
		b.value -= uint64(split+1) << uint(b.bits)
	} else {
		rng = split + 1
	}
	shift := 8 - bits.Len32(rng)
	b.rng = rng<<shift - 1
	b.bits -= shift
	return bit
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

// coeffs reads a block's coefficients into c, dequantized, and reports
// whether it has any.
func (v *vp8Dec) coeffs(r *boolDec, plane int, ctx uint8, q [2]int32, first int, c []int16) uint8 {
	prob := &v.t.prob[plane]
	n := first
	p := &prob[vp8Bands[n]][ctx]
	if !r.bit(p[0]) {
		return 0
	}
	for n != 16 {
		n++
		if !r.bit(p[1]) {
			p = &prob[vp8Bands[n]][0]
			continue
		}
		var x int32
		if !r.bit(p[2]) {
			x = 1
			p = &prob[vp8Bands[n]][1]
		} else {
			switch {
			case !r.bit(p[3]):
				if !r.bit(p[4]) {
					x = 2
				} else {
					x = 3 + int32(bit01(r.bit(p[5])))
				}
			case !r.bit(p[6]):
				if !r.bit(p[7]) {
					x = 5 + int32(bit01(r.bit(159)))
				} else {
					x = 7 + 2*int32(bit01(r.bit(165)))
					x += int32(bit01(r.bit(145)))
				}
			default:
				b1 := bit01(r.bit(p[8]))
				b0 := bit01(r.bit(p[9+b1]))
				cat := 2*b1 + b0
				for _, pr := range vp8Cat3456[cat] {
					if pr == 0 {
						break
					}
					x = 2*x + int32(bit01(r.bit(pr)))
				}
				x += 3 + 8<<cat
			}
			p = &prob[vp8Bands[n]][2]
		}
		z := vp8Zigzag[n-1]
		x *= q[bit01(z > 0)]
		if r.bit(128) {
			x = -x
		}
		c[z] = int16(x)
		if n == 16 || !r.bit(p[0]) {
			return 1
		}
	}
	return 1
}

// residuals reads the macroblock's coefficients and reports whether all
// are zero.
func (v *vp8Dec) residuals(mbx int, r *boolDec) bool {
	t := v.t
	q := &v.quant[v.segment]
	plane, first := 3, 0
	if v.y16 {
		nz := v.coeffs(r, 1, v.leftNzY2+v.upNzY2[mbx], q[1], 0, t.coeff[384:400])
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
			nz := v.coeffs(r, plane, l+(unz>>x&1), q[0], first, t.coeff[off:off+16])
			unz = unz&^(1<<x) | nz<<x
			l = nz
			nzAC |= uint32(nz) << (4*y + x)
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
				nz := v.coeffs(r, 2, l+(unz>>(4+c+x)&1), q[2], 0, t.coeff[off:off+16])
				unz = unz&^(1<<(4+c+x)) | nz<<(4+c+x)
				l = nz
				bit := uint32(16 + 2*c + 2*y + x)
				nzAC |= uint32(nz) << bit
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
	const c1, c2 = 85627, 35468
	b := &v.t.ybr
	var m [4][4]int32
	for i := range 4 {
		a := int32(c[i]) + int32(c[8+i])
		bb := int32(c[i]) - int32(c[8+i])
		cc := int32(c[4+i])*c2>>16 - int32(c[12+i])*c1>>16
		d := int32(c[4+i])*c1>>16 + int32(c[12+i])*c2>>16
		m[i] = [4]int32{a + d, bb + cc, bb - cc, a - d}
	}
	for j := range 4 {
		dc := m[0][j] + 4
		a := dc + m[2][j]
		bb := dc - m[2][j]
		cc := m[1][j]*c2>>16 - m[3][j]*c1>>16
		d := m[1][j]*c1>>16 + m[3][j]*c2>>16
		r := b[y+j][x : x+4 : x+4]
		r[0] = clip8(int32(r[0]) + (a+d)>>3)
		r[1] = clip8(int32(r[1]) + (bb+cc)>>3)
		r[2] = clip8(int32(r[2]) + (bb-cc)>>3)
		r[3] = clip8(int32(r[3]) + (a-d)>>3)
	}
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
	fill := func(c uint8) {
		for j := range n {
			r := b[y+j][x : x+n]
			for i := range r {
				r[i] = c
			}
		}
	}
	shift := bits.Len(uint(n)) - 1
	switch mode {
	case predDC, predDCNoLeft, predDCNoTop:
		sum, k := 0, shift-1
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
		fill(uint8((sum + 1<<(k-1)) >> k))
	case predDCNone:
		fill(128)
	case predTM:
		tl := int32(b[y-1][x-1])
		for j := range n {
			l := int32(b[y+j][x-1]) - tl
			r := b[y+j][x : x+n]
			for i := range r {
				r[i] = clip8(l + int32(b[y-1][x+i]))
			}
		}
	case predVE:
		for j := range n {
			copy(b[y+j][x:x+n], b[y-1][x:x+n])
		}
	case predHE:
		for j := range n {
			r := b[y+j][x : x+n]
			for i := range r {
				r[i] = b[y+j][x-1]
			}
		}
	}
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
		s := 4 + int(B) + int(C) + int(D) + int(E) + int(P) + int(Q) + int(R) + int(S)
		for i := range o {
			o[i] = uint8(s >> 3)
		}
	case predTM:
		top := [4]uint8{B, C, D, E}
		left := [4]uint8{P, Q, R, S}
		for j := range 4 {
			l := int32(left[j]) - int32(A)
			for i := range 4 {
				o[4*j+i] = clip8(l + int32(top[i]))
			}
		}
	case predVE:
		r := [4]uint8{avg3(A, B, C), avg3(B, C, D), avg3(C, D, E), avg3(D, E, F)}
		for j := range 4 {
			copy(o[4*j:], r[:])
		}
	case predHE:
		r := [4]uint8{avg3(A, P, Q), avg3(P, Q, R), avg3(Q, R, S), avg3(R, S, S)}
		for j := range 4 {
			for i := range 4 {
				o[4*j+i] = r[j]
			}
		}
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
			if mbx > 0 {
				filter246(v.y, 16, l+4, il, hl, yi, v.ys, 1, false)
				filter246(v.u, 8, l+4, il, hl, ci, v.cs, 1, false)
				filter246(v.v, 8, l+4, il, hl, ci, v.cs, 1, false)
			}
			if f.inner {
				for k := 4; k < 16; k += 4 {
					filter246(v.y, 16, l, il, hl, yi+k, v.ys, 1, true)
				}
				filter246(v.u, 8, l, il, hl, ci+4, v.cs, 1, true)
				filter246(v.v, 8, l, il, hl, ci+4, v.cs, 1, true)
			}
			if mby > 0 {
				filter246(v.y, 16, l+4, il, hl, yi, 1, v.ys, false)
				filter246(v.u, 8, l+4, il, hl, ci, 1, v.cs, false)
				filter246(v.v, 8, l+4, il, hl, ci, 1, v.cs, false)
			}
			if f.inner {
				for k := 4; k < 16; k += 4 {
					filter246(v.y, 16, l, il, hl, yi+k*v.ys, 1, v.ys, true)
				}
				filter246(v.u, 8, l, il, hl, ci+4*v.cs, 1, v.cs, true)
				filter246(v.v, 8, l, il, hl, ci+4*v.cs, 1, v.cs, true)
			}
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

// filter246 is the normal filter: inner edges change up to four pixels,
// macroblock edges six, and high edge variance only two.
func filter246(pix []byte, n, limit, ilevel, hev, index, iStep, jStep int, inner bool) {
	for ; n > 0; n, index = n-1, index+iStep {
		p3, p2 := int(pix[index-4*jStep]), int(pix[index-3*jStep])
		p1, p0 := int(pix[index-2*jStep]), int(pix[index-jStep])
		q0, q1 := int(pix[index]), int(pix[index+jStep])
		q2, q3 := int(pix[index+2*jStep]), int(pix[index+3*jStep])
		if 4*iabs(p0-q0)+iabs(p1-q1) > 2*limit+1 {
			continue
		}
		if iabs(p3-p2) > ilevel || iabs(p2-p1) > ilevel || iabs(p1-p0) > ilevel ||
			iabs(q1-q0) > ilevel || iabs(q2-q1) > ilevel || iabs(q3-q2) > ilevel {
			continue
		}
		switch {
		case iabs(p1-p0) > hev || iabs(q1-q0) > hev:
			a := 3*(q0-p0) + sclamp(p1-q1, -128, 127)
			a1, a2 := sclamp((a+4)>>3, -16, 15), sclamp((a+3)>>3, -16, 15)
			pix[index-jStep] = clamp255(p0 + a2)
			pix[index] = clamp255(q0 - a1)
		case inner:
			a := 3 * (q0 - p0)
			a1, a2 := sclamp((a+4)>>3, -16, 15), sclamp((a+3)>>3, -16, 15)
			a3 := (a1 + 1) >> 1
			pix[index-2*jStep] = clamp255(p1 + a3)
			pix[index-jStep] = clamp255(p0 + a2)
			pix[index] = clamp255(q0 - a1)
			pix[index+jStep] = clamp255(q1 - a3)
		default:
			a := sclamp(3*(q0-p0)+sclamp(p1-q1, -128, 127), -128, 127)
			a1, a2, a3 := (27*a+63)>>7, (18*a+63)>>7, (9*a+63)>>7
			pix[index-3*jStep] = clamp255(p2 + a3)
			pix[index-2*jStep] = clamp255(p1 + a2)
			pix[index-jStep] = clamp255(p0 + a1)
			pix[index] = clamp255(q0 - a1)
			pix[index+jStep] = clamp255(q1 - a2)
			pix[index+2*jStep] = clamp255(q2 - a3)
		}
	}
}
