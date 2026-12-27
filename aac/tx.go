package aac

import (
	"math"
	"sync"

	"github.com/samyfodil/avrid/kern"
)

// mdct is FFmpeg's av_tx AV_TX_FLOAT_MDCT at the lengths the AAC decoder
// uses, with the codelets av_tx_init picks on an x86-64 CPU with AVX2 and
// FMA3 and their float32 operation order. The inverse is
// ff_tx_mdct_inv_float_avx2 (len coefficients to len samples, imdct_half)
// over ff_tx_fft_sr_asm_float_avx2, ff_tx_fft32_asm_float_fma3 or
// ff_tx_fft_pfa_15xM_asm_float_avx2; the forward is ff_tx_mdct_fwd_float_c
// (2*len samples to len coefficients) over ff_tx_fft_sr_ns_float_avx2.
type mdct struct {
	*mdctPlan
	tmp []float32
}

// mdctPlan is the part of an mdct that does not change, which every
// decoder shares.
type mdctPlan struct {
	n       int
	inverse bool
	fft     int     // sub-FFT length in complex points
	pfaM    int     // length of the PFA's second transform, 0 without PFA
	lut     []int32 // inverse: scatter of the pre-rotation; forward: s->map
	exp     []float32
	pfaOut  []int32 // PFA output gather map
	pfaSub  []int32 // PFA scatter into the second transforms' inputs
}

type planKey struct {
	n       int
	inverse bool
	scale   float32
}

var (
	plansMu sync.Mutex
	plans   = map[planKey]*mdctPlan{}
)

func newMDCT(n int, inverse bool, scale float32) *mdct {
	initTxTables()
	plansMu.Lock()
	p := plans[planKey{n, inverse, scale}]
	if p == nil {
		p = newPlan(n, inverse, scale)
		plans[planKey{n, inverse, scale}] = p
	}
	plansMu.Unlock()
	m := &mdct{mdctPlan: p}
	if p.pfaM != 0 {
		m.tmp = make([]float32, n)
	}
	return m
}

func newPlan(n int, inverse bool, scale float32) *mdctPlan {
	m := &mdctPlan{n: n, inverse: inverse, fft: n / 2}
	len2 := n / 2
	var fmap []int32
	switch {
	case !inverse && n == 1024:
		fmap = splitRadixRevtab(len2, false, false, 8, 2)
	case inverse && (n == 64 || n == 128 || n == 512 || n == 1024):
		fmap = splitRadixRevtab(len2, true, true, 8, 2)
	case inverse && (n == 120 || n == 480 || n == 960):
		m.pfaM = len2 / 15
		dual := 2
		if m.pfaM == 4 {
			dual = 0
		}
		m.pfaSub = splitRadixRevtab(m.pfaM, true, false, 8, dual)
		fmap = pfaMap(len2, m.pfaM)
		m.pfaOut = fmap[len2:]
		fmap = fmap[:len2]
	default:
		panic("aac: unsupported MDCT")
	}
	if inverse {
		m.lut = make([]int32, len2)
		for i, v := range fmap {
			m.lut[v] = int32(i)
		}
	} else {
		m.lut = fmap
	}
	m.exp = mdctExp(n, scale)
	return m
}

// transform runs the MDCT. Inverse: len(src) == len(dst) == n. Forward:
// len(src) == 2n, len(dst) == n. dst and src must not overlap.
func (m *mdct) transform(dst, src []float32) {
	if m.inverse {
		m.imdct(dst[:m.n], src[:m.n])
	} else {
		m.mdctFwd(dst[:m.n], src[:2*m.n])
	}
}

func (m *mdct) subFFT(z []float32) {
	switch {
	case m.pfaM != 0:
		m.pfa15(z)
	case m.fft == 32:
		fft32Asm(z, 0)
	default:
		fftSR(z, m.fft)
	}
}

// imdct follows ff_tx_mdct_inv_float_avx2's stride-4 path.
func (m *mdct) imdct(dst, src []float32) {
	n := m.n
	exp := m.exp
	lut := m.lut
	for k, t2 := 0, 2*n-16; t2 >= 0; k, t2 = k+1, t2-32 {
		a := vld(src, 8*k)
		b := vld(src, n-8-8*k)
		r1 := movsldup(a)
		r0 := movshdup(b)
		a = movshdup(a)
		b = movsldup(b)
		e0 := vld(exp, 8*k)
		e1 := vld(exp, n-8-8*k)
		r0 = vpermpd(r0, q0123)
		r7 := shufps(e0, e0, q2301)
		a = vpermpd(a, q0123)
		r8 := shufps(e1, e1, q2301)
		r1 = vmul(r1, r7)
		b = vmul(b, r8)
		r0 = fmaddsub(r0, e0, r1)
		a = fmaddsub(a, e1, b)
		l := 4 * k
		for q := 0; q < 4; q++ {
			vst2(dst, 2*int(lut[l+q]), r0, q)
		}
		l = n/2 - 4 - 4*k
		for q := 0; q < 4; q++ {
			vst2(dst, 2*int(lut[l+q]), a, q)
		}
	}

	m.subFFT(dst)

	for k, left := 0, n; left > 0; k, left = k+1, left-16 {
		t1, t2 := 8*k, n-8-8*k
		eh := vld(exp, t2)
		el := vld(exp, t1)
		r0 := vld(dst, t2)
		r1 := vld(dst, t1)
		r4 := movshdup(eh)
		r5 := movshdup(el)
		r6 := movsldup(eh)
		r7 := movsldup(el)
		r2 := shufps(r0, r0, q2301)
		r3 := shufps(r1, r1, q2301)
		r6 = vmul(r6, r0)
		r7 = vmul(r7, r1)
		r4 = fmaddsub(r4, r2, r6)
		r5 = fmaddsub(r5, r3, r7)
		r3 = vpermpd(r5, q0123)
		r2 = vpermpd(r4, q0123)
		r1 = blendps(r2, r5, 0x55)
		r0 = blendps(r3, r4, 0x55)
		vst(dst, t2, r0)
		vst(dst, t1, r1)
	}
}

// mdctFwd follows ff_tx_mdct_fwd_float_c, as built without FMA.
func (m *mdct) mdctFwd(dst, src []float32) {
	n := m.n
	len2, len4, len3 := n>>1, n>>2, (n>>1)*3
	exp := m.exp
	for i := 0; i < len2; i++ {
		k := 2 * i
		idx := 2 * int(m.lut[i])
		var re, im float32
		if k < len2 {
			re = -src[len2+k] + src[len2-1-k]
			im = -src[len3+k] + -src[len3-1-k]
		} else {
			re = -src[len2+k] + -src[5*len2-1-k]
			im = src[-len2+k] + -src[len3-1-k]
		}
		er, ei := exp[2*i], exp[2*i+1]
		dst[idx+1] = float32(re*er) - float32(im*ei)
		dst[idx] = float32(re*ei) + float32(im*er)
	}

	fftSR(dst, len2)

	for i := 0; i < len4; i++ {
		i0, i1 := len4+i, len4-i-1
		s1r, s1i := dst[2*i1], dst[2*i1+1]
		s0r, s0i := dst[2*i0], dst[2*i0+1]
		e0r, e0i := exp[2*i0], exp[2*i0+1]
		e1r, e1i := exp[2*i1], exp[2*i1+1]
		dst[2*i1+1] = float32(s0r*e0i) - float32(s0i*e0r)
		dst[2*i0] = float32(s0r*e0r) + float32(s0i*e0i)
		dst[2*i0+1] = float32(s1r*e1i) - float32(s1i*e1r)
		dst[2*i1] = float32(s1r*e1r) + float32(s1i*e1i)
	}
}

// pfa15 follows ff_tx_fft_pfa_15xM_asm_float_avx2 on preshuffled input,
// in place in z.
func (m *mdct) pfa15(z []float32) {
	M := m.pfaM
	tmp := m.tmp
	s := 2 * M
	var r ymmRegs
	r[11] = maskMMPPMMMM
	r[10] = vld(tab53[:], 0)
	r[9] = vlo(vld4(tab53[:], 8))
	r[9] = vpermpd(r[9], q1110)
	r[8] = s15Perm
	in := 0
	for j := 0; j < M; j++ {
		t := 2 * int(m.pfaSub[j])
		r[0] = vlo(vld4(z, in))
		r[5] = vlo(movddup(vld4(z, in+4)))
		r[2] = vld(z, in+6)
		r[3] = vld(z, in+14)
		r[4] = vld(z, in+22)
		r.fft15()
		vst2(tmp, t, r[14], 1)
		vst2(tmp, t+5*s, r[15], 1)
		vst2(tmp, t+10*s, r[15], 0)
		r[3] = vhi(r[0])
		r[4] = vhi(r[1])
		r[5] = vhi(r[2])
		vst2(tmp, t+1*s, r[1], 0)
		vst2(tmp, t+2*s, r[2], 1)
		vst2(tmp, t+3*s, r[3], 0)
		vst2(tmp, t+4*s, r[4], 1)
		vst2(tmp, t+6*s, r[0], 0)
		vst2(tmp, t+8*s, r[5], 0)
		vst2(tmp, t+12*s, r[0], 1)
		vst2(tmp, t+7*s, r[1], 1)
		vst2(tmp, t+9*s, r[3], 1)
		vst2(tmp, t+11*s, r[2], 0)
		vst2(tmp, t+13*s, r[4], 0)
		vst2(tmp, t+14*s, r[5], 1)
		in += 30
	}
	for k := 0; k < 15; k++ {
		switch M {
		case 4:
			fft4Asm(tmp, k*s)
		case 16:
			fft16Asm(tmp, k*s)
		default:
			fft32Asm(tmp, k*s)
		}
	}
	for i, c := range m.pfaOut[:m.fft] {
		z[2*i] = tmp[2*c]
		z[2*i+1] = tmp[2*c+1]
	}
}

// fft15 is the FFT15 macro of libavutil/x86/tx_float.asm on its fixed
// registers.
func (r *ymmRegs) fft15() {
	r[1] = vlo(shufps(r[0], r[0], q3223))
	r[0] = vlo(shufps(r[0], r[0], q1001))
	r[1] = vlo(vxor(r[1], r[11]))
	r[1] = vlo(vadd(r[1], r[0]))
	r[0] = vlo(shufps(r[1], r[1], q3232))
	r[0] = vlo(vadd(r[0], r[5]))
	r[1] = vlo(vmul(r[1], r[9]))
	r[6] = vlo(shufpd(r[1], r[1], 1))
	r[1] = vlo(vxor(r[1], r[11]))
	r[1] = vlo(vadd(r[1], r[6]))
	r[1] = vlo(addsub(r[5], r[1]))

	r[7] = vsub(r[2], r[3])
	r[6] = vadd(r[2], r[3])
	r[7] = shufps(r[7], r[7], q2301)
	r[5] = vadd(r[4], r[6])
	r[14] = vperm2f128(r[9], r[9], 0x11)
	r[15] = vbroadcastsd(r[9])
	r[6] = vmul(r[6], r[14])
	r[7] = vmul(r[7], r[15])
	r[2] = vsub(r[6], r[7])
	r[3] = vadd(r[6], r[7])
	r[12] = shufps(r[11], r[11], q3232)
	r[6] = addsub(r[4], r[2])
	r[7] = addsub(r[4], r[3])

	r[2] = vpermpd(r[5], q0123)
	r[3] = vpermpd(r[6], q0123)
	r[4] = vpermpd(r[7], q0123)
	r[5] = vxor(r[5], r[12])
	r[6] = vxor(r[6], r[12])
	r[7] = vxor(r[7], r[12])
	r[2] = vadd(r[2], r[5])
	r[3] = vadd(r[3], r[6])
	r[4] = vadd(r[4], r[7])

	r[14] = vlo(unpcklpd(r[14], r[2]))
	r[15] = vlo(unpcklpd(r[3], r[4]))
	r[5] = vlo(unpckhpd(r[3], r[4]))
	r[14] = vlo(vadd(r[14], r[2]))
	r[15] = vlo(vadd(r[15], r[5]))
	r[14] = vlo(vadd(r[14], r[0]))
	r[15] = vlo(vadd(r[15], r[1]))

	r[12] = shufps(r[10], r[10], q3232)
	r[13] = shufps(r[10], r[10], q1010)
	r[5] = vmul(r[2], r[12])
	r[6] = vmul(r[3], r[12])
	r[7] = vmul(r[4], r[12])
	r[2] = vmul(r[2], r[13])
	r[3] = vmul(r[3], r[13])
	r[4] = vmul(r[4], r[13])
	r[5] = shufps(r[5], r[5], q1032)
	r[6] = shufps(r[6], r[6], q1032)
	r[7] = shufps(r[7], r[7], q1032)
	r[13] = vperm2f128(r[11], r[11], 0x01)
	r[12] = shufps(r[11], r[11], q3232)
	r[5] = vxor(r[5], r[13])
	r[6] = vxor(r[6], r[13])
	r[7] = vxor(r[7], r[13])
	r[2] = vadd(r[2], r[5])
	r[3] = vadd(r[3], r[6])
	r[4] = vadd(r[4], r[7])
	r[5] = shufps(r[2], r[2], q2301)
	r[6] = shufps(r[3], r[3], q2301)
	r[7] = shufps(r[4], r[4], q2301)
	r[2] = vxor(r[2], r[12])
	r[3] = vxor(r[3], r[12])
	r[4] = vxor(r[4], r[12])
	r[5] = vpermpd(r[5], q0123)
	r[6] = vpermpd(r[6], q0123)
	r[7] = vpermpd(r[7], q0123)
	r[5] = vadd(r[5], r[2])
	r[6] = vadd(r[6], r[3])
	r[7] = vadd(r[7], r[4])
	r[5] = vpermps(r[8], r[5])
	r[6] = vpermps(r[8], r[6])
	r[7] = vpermps(r[8], r[7])

	r[0] = vbroadcastsd(r[0])
	r[2] = vpermpd(r[1], q1111)
	r[1] = vbroadcastsd(r[1])
	r[0] = vadd(r[0], r[5])
	r[1] = vadd(r[1], r[6])
	r[2] = vadd(r[2], r[7])
}

// fft4Asm is ff_tx_fft4_fwd_asm_float_sse2, in place at z[o:].
func fft4Asm(z []float32, o int) {
	a := vlo(vld4(z, o))
	b := vlo(vld4(z, o+4))
	var t ymm
	fft4m(&a, &b, &t)
	t = unpcklpd(a, b)
	a = unpckhpd(a, b)
	copy(z[o:o+4], t[:4])
	copy(z[o+4:o+8], a[:4])
}

// fft16Asm is ff_tx_fft16_asm_float_fma3, in place at z[o:].
func fft16Asm(z []float32, o int) {
	var r ymmRegs
	for i := 0; i < 4; i++ {
		r[i] = vld(z, o+8*i)
	}
	fft16m(&r[0], &r[1], &r[2], &r[3], &r[4], &r[5], &r[6], &r[7])
	r[5] = unpcklpd(r[1], r[3])
	r[4] = unpcklpd(r[0], r[2])
	r[1] = unpckhpd(r[1], r[3])
	r[0] = unpckhpd(r[0], r[2])
	for i, v := range [8]struct{ r, h int }{{4, 0}, {0, 0}, {4, 1}, {0, 1}, {5, 0}, {1, 0}, {5, 1}, {1, 1}} {
		vst4(z, o+4*i, r[v.r], v.h)
	}
}

// fft32Asm is ff_tx_fft32_asm_float_fma3, in place at z[o:].
func fft32Asm(z []float32, o int) {
	var r ymmRegs
	fft32core(&r, z, o)
	r[9] = unpcklpd(r[1], r[3])
	r[10] = unpcklpd(r[5], r[7])
	r[8] = unpcklpd(r[0], r[2])
	r[11] = unpcklpd(r[4], r[6])
	r[1] = unpckhpd(r[1], r[3])
	r[5] = unpckhpd(r[5], r[7])
	r[0] = unpckhpd(r[0], r[2])
	r[4] = unpckhpd(r[4], r[6])
	for i, v := range [16]struct{ r, h int }{
		{8, 0}, {0, 0}, {8, 1}, {0, 1}, {9, 0}, {1, 0}, {9, 1}, {1, 1},
		{11, 0}, {4, 0}, {11, 1}, {4, 1}, {10, 0}, {5, 0}, {10, 1}, {5, 1},
	} {
		vst4(z, o+4*i, r[v.r], v.h)
	}
}

// fft32core is the 32-point part shared by fft32_asm and fft_sr_asm's
// .32pt, reading 32 points at z[in:].
func fft32core(r *ymmRegs, z []float32, in int) {
	for i := 4; i < 8; i++ {
		r[i] = vld(z, in+8*i)
	}
	fft8m(&r[4], &r[5], &r[6], &r[7], &r[8], &r[9])
	for i := 0; i < 4; i++ {
		r[i] = vld(z, in+8*i)
	}
	r[8] = vld(srTab32, 0)
	r[9] = swapHalves(vld(srTab32, 1))
	fft16m(&r[0], &r[1], &r[2], &r[3], &r[10], &r[11], &r[12], &r[13])
	srCombine(true, &r[0], &r[1], &r[2], &r[3], &r[4], &r[5], &r[6], &r[7], &r[8], &r[9],
		&r[10], &r[11], &r[12], &r[13], &r[14], &r[15])
}

// srFFT is the state of ff_tx_fft_sr_asm_float_avx2 running in place on z.
type srFFT struct {
	r          ymmRegs
	z          []float32
	in, out    int
	tgt        int
	tab        []float32
	rtab, itab int
}

func fftSR(z []float32, n int) {
	var s srFFT
	s.z = z
	s.tgt = n
	s.pt32(n)
}

func (s *srFFT) pt32(n int) {
	r := &s.r
	fft32core(r, s.z, s.in)
	vst(s.z, s.out+8, r[1])
	vst(s.z, s.out+24, r[3])
	vst(s.z, s.out+40, r[5])
	vst(s.z, s.out+56, r[7])
	s.in += 64
	if n > 32 {
		s.pt64(n)
		return
	}
	vst(s.z, s.out, r[0])
	vst(s.z, s.out+16, r[2])
	vst(s.z, s.out+32, r[4])
	vst(s.z, s.out+48, r[6])
}

func (s *srFFT) pt64(n int) {
	r := &s.r
	z := s.z
	r[4], r[1] = r[1], r[4]
	r[6], r[3] = r[3], r[6]
	for i := 0; i < 4; i++ {
		r[4+i] = vld(z, s.in+8*i)
	}
	fft16m(&r[4], &r[5], &r[6], &r[7], &r[12], &r[13], &r[10], &r[11])
	for i := 0; i < 4; i++ {
		r[8+i] = vld(z, s.in+32+8*i)
	}
	fft16m(&r[8], &r[9], &r[10], &r[11], &r[14], &r[15], &r[12], &r[13])
	r[12] = vld(srTab64, 0)
	r[13] = swapHalves(vld(srTab64, 9))
	s.in += 64
	if s.tgt == 64 {
		s.deint64()
		return
	}
	s.combine64()
	if n > 64 {
		s.ptN(128, n)
	}
}

func (s *srFFT) combine64() {
	r := &s.r
	z, o := s.z, s.out
	srCombineLite(true, &r[0], &r[1], &r[4], &r[8], &r[12], &r[13], &r[14], &r[15])
	vst(z, o+0, r[0])
	vst(z, o+32, r[1])
	vst(z, o+64, r[4])
	vst(z, o+96, r[8])
	srCombineHalf(false, &r[2], &r[3], &r[6], &r[10], &r[12], &r[13], &r[14], &r[15], &r[0])
	vst(z, o+16, r[2])
	vst(z, o+48, r[3])
	vst(z, o+80, r[6])
	vst(z, o+112, r[10])
	r[12] = vld(srTab64, 8)
	r[13] = swapHalves(vld(srTab64, 1))
	r[0] = vld(z, o+8)
	r[1] = vld(z, o+24)
	r[2] = vld(z, o+40)
	r[3] = vld(z, o+56)
	srCombine(false, &r[0], &r[2], &r[1], &r[3], &r[5], &r[9], &r[7], &r[11], &r[12], &r[13],
		&r[14], &r[15], &r[10], &r[6], &r[8], &r[4])
	vst(z, o+8, r[0])
	vst(z, o+24, r[1])
	vst(z, o+40, r[2])
	vst(z, o+56, r[3])
	vst(z, o+72, r[5])
	vst(z, o+88, r[7])
	vst(z, o+104, r[9])
	vst(z, o+120, r[11])
}

func (s *srFFT) deint64() {
	r := &s.r
	z, o := s.z, s.out
	srCombineLite(true, &r[0], &r[1], &r[4], &r[8], &r[12], &r[13], &r[14], &r[15])
	srCombineHalf(false, &r[2], &r[3], &r[6], &r[10], &r[12], &r[13], &r[14], &r[15], &r[12])
	r[14] = unpcklpd(r[0], r[2])
	r[15] = unpcklpd(r[1], r[3])
	r[13] = unpcklpd(r[4], r[6])
	r[12] = unpcklpd(r[8], r[10])
	r[0] = unpckhpd(r[0], r[2])
	r[1] = unpckhpd(r[1], r[3])
	r[4] = unpckhpd(r[4], r[6])
	r[8] = unpckhpd(r[8], r[10])
	vst4(z, o+0, r[14], 0)
	vst4(z, o+4, r[0], 0)
	vst4(z, o+32, r[15], 0)
	vst4(z, o+36, r[1], 0)
	vst4(z, o+64, r[13], 0)
	vst4(z, o+68, r[4], 0)
	vst4(z, o+72, r[13], 1)
	vst4(z, o+76, r[4], 1)
	r[14] = vperm2f128(r[14], r[0], 0x31)
	r[15] = vperm2f128(r[15], r[1], 0x31)
	vst4(z, o+96, r[12], 0)
	vst4(z, o+100, r[8], 0)
	vst4(z, o+104, r[12], 1)
	vst4(z, o+108, r[8], 1)
	r[12] = vld(srTab64, 8)
	r[13] = swapHalves(vld(srTab64, 1))
	r[0] = vld(z, o+8)
	r[1] = vld(z, o+24)
	r[2] = vld(z, o+40)
	r[3] = vld(z, o+56)
	vst(z, o+8, r[14])
	vst(z, o+40, r[15])
	srCombine(false, &r[0], &r[2], &r[1], &r[3], &r[5], &r[9], &r[7], &r[11], &r[12], &r[13],
		&r[14], &r[15], &r[10], &r[6], &r[8], &r[4])
	r[14] = unpcklpd(r[0], r[1])
	r[15] = unpcklpd(r[2], r[3])
	r[12] = unpcklpd(r[5], r[7])
	r[13] = unpcklpd(r[9], r[11])
	r[0] = unpckhpd(r[0], r[1])
	r[2] = unpckhpd(r[2], r[3])
	r[5] = unpckhpd(r[5], r[7])
	r[9] = unpckhpd(r[9], r[11])
	for _, v := range [4]struct{ o, a, b int }{
		{16, 14, 0}, {48, 15, 2}, {80, 12, 5}, {112, 13, 9},
	} {
		vst4(z, o+v.o, r[v.a], 0)
		vst4(z, o+v.o+4, r[v.b], 0)
		vst4(z, o+v.o+8, r[v.a], 1)
		vst4(z, o+v.o+12, r[v.b], 1)
	}
}

// ptN is fft_sr_asm's .Npt for N = 128, 256 and 512.
func (s *srFFT) ptN(N, n int) {
	s.out += N
	s.pt32(N / 4)
	s.out += N / 2
	s.pt32(N / 4)
	s.out -= 3 * N / 2
	s.tab = srTabs[N]
	s.rtab = 0
	s.itab = N/4 - 7
	if s.tgt == N {
		s.deinterleave(N)
		return
	}
	switch N {
	case 128:
		s.loadCombineFull(N, 0, 0, 0)
	case 256:
		s.loadCombineFull(N, 0, 0, 0)
		s.loadCombineFull(N, 64, 32, -32)
	}
	if n > N {
		s.ptN(2*N, n)
	}
}

func (s *srFFT) loadCombineFull(N, oc, or, oi int) {
	q := N / 2
	for _, v := range [4][2]int{{0, 0}, {1, 1}, {4, 2}, {5, 3}} {
		s.loadCombine4(q, v[0], v[1], oc, or, oi)
	}
}

// loadCombine4 is SPLIT_RADIX_LOAD_COMBINE_4 with offsets in floats.
func (s *srFFT) loadCombine4(q, a, t, oc, or, oi int) {
	r := &s.r
	z := s.z
	o := s.out + a*8 + oc
	r[8] = vld(s.tab, s.rtab+t*8+or)
	r[9] = swapHalves(vld(s.tab, s.itab-t*8+oi))
	r[0] = vld(z, o)
	r[2] = vld(z, o+16)
	r[1] = vld(z, o+q)
	r[3] = vld(z, o+q+16)
	r[4] = vld(z, o+2*q)
	r[6] = vld(z, o+2*q+16)
	r[5] = vld(z, o+3*q)
	r[7] = vld(z, o+3*q+16)
	srCombine(false, &r[0], &r[1], &r[2], &r[3], &r[4], &r[5], &r[6], &r[7], &r[8], &r[9],
		&r[10], &r[11], &r[12], &r[13], &r[14], &r[15])
	vst(z, o, r[0])
	vst(z, o+16, r[2])
	vst(z, o+q, r[1])
	vst(z, o+q+16, r[3])
	vst(z, o+2*q, r[4])
	vst(z, o+2*q+16, r[6])
	vst(z, o+3*q, r[5])
	vst(z, o+3*q+16, r[7])
}

func (s *srFFT) deinterleave(N int) {
	q := N / 2
	for left := N; left > 0; left -= 128 {
		s.combineDeinterleave2(0, 0, q)
		s.combineDeinterleave2(4, 2, q)
		s.out += 64
		s.rtab += 32
		s.itab -= 32
	}
}

// combineDeinterleave2 is SPLIT_RADIX_COMBINE_DEINTERLEAVE_2 with offsets
// in floats.
func (s *srFFT) combineDeinterleave2(a, t, q int) {
	r := &s.r
	z := s.z
	o := s.out + a*8
	r[8] = vld(s.tab, s.rtab+t*8)
	r[9] = swapHalves(vld(s.tab, s.itab-t*8))
	r[0] = vld(z, o)
	r[2] = vld(z, o+16)
	r[1] = vld(z, o+q)
	r[3] = vld(z, o+q+16)
	r[4] = vld(z, o+2*q)
	r[6] = vld(z, o+2*q+16)
	r[5] = vld(z, o+3*q)
	r[7] = vld(z, o+3*q+16)
	srCombine(false, &r[0], &r[1], &r[2], &r[3], &r[4], &r[5], &r[6], &r[7], &r[8], &r[9],
		&r[10], &r[11], &r[12], &r[13], &r[14], &r[15])
	r[10] = unpckhpd(r[0], r[2])
	r[11] = unpckhpd(r[1], r[3])
	r[12] = unpckhpd(r[4], r[6])
	r[13] = unpckhpd(r[5], r[7])
	r[0] = unpcklpd(r[0], r[2])
	r[1] = unpcklpd(r[1], r[3])
	r[4] = unpcklpd(r[4], r[6])
	r[5] = unpcklpd(r[5], r[7])
	vst4(z, o, r[0], 0)
	vst4(z, o+4, r[10], 0)
	vst4(z, o+q, r[1], 0)
	vst4(z, o+q+4, r[11], 0)
	vst4(z, o+2*q, r[4], 0)
	vst4(z, o+2*q+4, r[12], 0)
	vst4(z, o+3*q, r[5], 0)
	vst4(z, o+3*q+4, r[13], 0)
	r[10] = vperm2f128(r[10], r[0], 0x13)
	r[11] = vperm2f128(r[11], r[1], 0x13)
	r[12] = vperm2f128(r[12], r[4], 0x13)
	r[13] = vperm2f128(r[13], r[5], 0x13)
	r[8] = vld(s.tab, s.rtab+(1+t)*8)
	r[9] = swapHalves(vld(s.tab, s.itab-(1+t)*8))
	o1 := o + 8
	r[0] = vld(z, o1)
	r[2] = vld(z, o1+16)
	r[1] = vld(z, o1+q)
	r[3] = vld(z, o1+q+16)
	vst(z, o1, r[10])
	vst(z, o1+q, r[11])
	r[4] = vld(z, o1+2*q)
	r[6] = vld(z, o1+2*q+16)
	r[5] = vld(z, o1+3*q)
	r[7] = vld(z, o1+3*q+16)
	vst(z, o1+2*q, r[12])
	vst(z, o1+3*q, r[13])
	srCombine(false, &r[0], &r[1], &r[2], &r[3], &r[4], &r[5], &r[6], &r[7], &r[8], &r[9],
		&r[10], &r[11], &r[12], &r[13], &r[14], &r[15])
	r[8] = unpcklpd(r[0], r[2])
	r[9] = unpcklpd(r[1], r[3])
	r[10] = unpcklpd(r[4], r[6])
	r[11] = unpcklpd(r[5], r[7])
	r[0] = unpckhpd(r[0], r[2])
	r[1] = unpckhpd(r[1], r[3])
	r[4] = unpckhpd(r[4], r[6])
	r[5] = unpckhpd(r[5], r[7])
	o2 := o + 16
	for i, v := range [4][2]int{{8, 0}, {9, 1}, {10, 4}, {11, 5}} {
		b := o2 + i*q
		vst4(z, b, r[v[0]], 0)
		vst4(z, b+4, r[v[1]], 0)
		vst4(z, b+8, r[v[0]], 1)
		vst4(z, b+12, r[v[1]], 1)
	}
}

// fft4m is the FFT4 macro.
func fft4m(a, b, t *ymm) {
	*t = vsub(*a, *b)
	*a = vadd(*a, *b)
	*b = shufps(*a, *t, q1010)
	*a = shufps(*a, *t, q2332)
	*t = vsub(*b, *a)
	*b = vadd(*b, *a)
	*a = shufps(*b, *t, q1010)
	*b = shufps(*b, *t, q2332)
	*b = shufps(*b, *b, q1320)
}

// fft8m is the FFT8 macro (two 8-point transforms in a ymm).
func fft8m(a1, a2, a3, a4, t5, t6 *ymm) {
	*t5 = vadd(*a1, *a3)
	*t6 = vadd(*a2, *a4)
	*a1 = vsub(*a1, *a3)
	*a2 = vsub(*a2, *a4)
	*a4 = shufps(*a1, *a1, q2323)
	*a3 = shufps(*t5, *t6, q3032)
	*a1 = shufps(*a1, *a1, q1010)
	*t5 = shufps(*t5, *t6, q1210)
	*a4 = vxor(*a4, maskPMMPPMMP)
	*t6 = vadd(*t5, *a3)
	*a2 = vmul(*a2, d8MultOdd)
	*t5 = vsub(*t5, *a3)
	*a3 = vadd(*a1, *a4)
	*a1 = unpcklpd(*t6, *t5)
	*a4 = shufps(*a2, *a2, q2301)
	*t6 = shufps(*t6, *t5, q2332)
	*a2 = addsub(*a2, *a4)
	*t5 = shufps(*a2, *a2, q0123)
	*t5 = addsub(*t5, *a2)
	*a2 = vsub(*a1, *t6)
	*a4 = vsub(*a3, *t5)
	*a1 = vadd(*a1, *t6)
	*a3 = vadd(*a3, *t5)
}

// fft8avx is the FFT8_AVX macro.
func fft8avx(a1, a2, t3, t4 *ymm) {
	*t3 = vsub(*a1, *a2)
	*a1 = vadd(*a1, *a2)
	*a2 = vpermilps(*t3, s8PermOdd1)
	*t4 = shufps(*a1, *a1, q3322)
	*t3 = movsldup(*t3)
	*a1 = shufps(*a1, *a1, q1100)
	*t3 = addsub(*t3, *a2)
	*a1 = addsub(*a1, *t4)
	*t3 = vmul(*t3, s8MultOdd)
	*a1 = vpermilps(*a1, s8PermEven)
	*a2 = shufps(*t3, *t3, q2332)
	*t4 = vxor(*a1, maskMMMMPPPM)
	*t3 = vpermilps(*t3, s8PermOdd2)
	*a1 = vperm2f128(*a1, *t4, 0x03)
	*a2 = addsub(*a2, *t3)
	*a1 = vsub(*a1, *t4)
	*a2 = vperm2f128(*a2, *a2, 0x11)
	*t3 = vperm2f128(*t3, *t3, 0x00)
	*a2 = vxor(*a2, maskPPMPMMPM)
	*a2 = vadd(*t3, *a2)
}

// fft16m is the FFT16 macro with 8 arguments, FMA3 version.
func fft16m(a1, a2, a3, a4, t5, t6, t7, t8 *ymm) {
	fft4m(a3, a4, t5)
	fft8avx(a1, a2, t6, t7)
	*t8 = maskMPMPPMPM
	*t7 = s16Perm
	*t5 = ymm{}
	*t6 = shufps(*a4, *a4, q2301)
	*t5 = shufps(*t5, *a3, q2301)
	*a4 = vmul(*a4, s16MultOdd1)
	*t5 = vxor(*t5, maskMPPMMPMP)
	*t6 = fmadd(*t6, s16MultOdd2, *a4)
	*t5 = vadd(*a3, *t5)
	*t5 = vmul(*t5, s16MultEven)
	*a4 = vxor(*t6, *t8)
	*a3 = vxor(*t5, *t8)
	*a4 = vperm2f128(*a4, *a4, 0x01)
	*a3 = vperm2f128(*a3, *a3, 0x01)
	*t6 = vadd(*t6, *a4)
	*t5 = vadd(*t5, *a3)
	*t6 = vpermilps(*t6, *t7)
	*t5 = vpermilps(*t5, *t7)
	*a4 = vsub(*a2, *t6)
	*a3 = vadd(*a2, *t6)
	*a2 = vsub(*a1, *t5)
	*a1 = vadd(*a1, *t5)
}

// srCombine is SPLIT_RADIX_COMBINE, FMA3 version.
func srCombine(full bool, p2, p3, p4, p5, p6, p7, p8, p9, p10, p11, p12, p13, p14, p15, p16, p17 *ymm) {
	if full {
		*p14 = vperm2f128(*p6, *p7, 0x20)
		*p16 = vperm2f128(*p9, *p8, 0x20)
		*p15 = vperm2f128(*p6, *p7, 0x31)
		*p17 = vperm2f128(*p9, *p8, 0x31)
	}
	*p12 = shufps(*p10, *p10, q2200)
	*p13 = shufps(*p11, *p11, q1133)
	*p10 = movshdup(*p10)
	*p11 = shufps(*p11, *p11, q0022)
	if full {
		*p6 = shufps(*p14, *p14, q2301)
		*p8 = shufps(*p16, *p16, q2301)
		*p7 = shufps(*p15, *p15, q2301)
		*p9 = shufps(*p17, *p17, q2301)
		*p14 = vmul(*p14, *p13)
		*p16 = vmul(*p16, *p11)
		*p15 = vmul(*p15, *p13)
		*p17 = vmul(*p17, *p11)
	} else {
		*p14 = vmul(*p6, *p13)
		*p16 = vmul(*p8, *p11)
		*p15 = vmul(*p7, *p13)
		*p17 = vmul(*p9, *p11)
		*p6 = shufps(*p6, *p6, q2301)
		*p8 = shufps(*p8, *p8, q2301)
		*p7 = shufps(*p7, *p7, q2301)
		*p9 = shufps(*p9, *p9, q2301)
	}
	*p6 = fmaddsub(*p6, *p12, *p14)
	*p8 = fmaddsub(*p8, *p10, *p16)
	*p7 = fmsubadd(*p7, *p12, *p15)
	*p9 = fmsubadd(*p9, *p10, *p17)
	*p13 = maskPMPMPMPM
	*p14 = vadd(*p6, *p7)
	*p16 = vadd(*p8, *p9)
	*p15 = vsub(*p6, *p7)
	*p17 = vsub(*p8, *p9)
	*p14 = shufps(*p14, *p14, q2301)
	*p16 = shufps(*p16, *p16, q2301)
	*p15 = vxor(*p15, *p13)
	*p17 = vxor(*p17, *p13)
	*p6 = vsub(*p2, *p14)
	*p8 = vsub(*p4, *p16)
	*p7 = vsub(*p3, *p15)
	*p9 = vsub(*p5, *p17)
	*p2 = vadd(*p2, *p14)
	*p4 = vadd(*p4, *p16)
	*p3 = vadd(*p3, *p15)
	*p5 = vadd(*p5, *p17)
}

// srCombineHalf is SPLIT_RADIX_COMBINE_HALF, FMA3 version.
func srCombineHalf(even bool, p2, p3, p4, p5, p6, p7, p8, p9, p10 *ymm) {
	if even {
		*p8 = shufps(*p6, *p6, q2200)
		*p9 = shufps(*p7, *p7, q1133)
	} else {
		*p8 = shufps(*p6, *p6, q3311)
		*p9 = shufps(*p7, *p7, q0022)
	}
	*p10 = vmul(*p4, *p9)
	*p9 = vmul(*p9, *p5)
	*p4 = shufps(*p4, *p4, q2301)
	*p5 = shufps(*p5, *p5, q2301)
	*p4 = fmaddsub(*p4, *p8, *p10)
	*p5 = fmsubadd(*p5, *p8, *p9)
	*p10 = maskPMPMPMPM
	*p8 = vadd(*p4, *p5)
	*p9 = vsub(*p4, *p5)
	*p8 = shufps(*p8, *p8, q2301)
	*p9 = vxor(*p9, *p10)
	*p4 = vsub(*p2, *p8)
	*p5 = vsub(*p3, *p9)
	*p2 = vadd(*p2, *p8)
	*p3 = vadd(*p3, *p9)
}

// srCombineLite is SPLIT_RADIX_COMBINE_LITE, FMA3 version.
func srCombineLite(even bool, p2, p3, p4, p5, p6, p7, p8, p9 *ymm) {
	if even {
		*p8 = shufps(*p6, *p6, q2200)
		*p9 = shufps(*p7, *p7, q1133)
	} else {
		*p8 = shufps(*p6, *p6, q3311)
		*p9 = shufps(*p7, *p7, q0022)
	}
	*p9 = vmul(*p9, *p4)
	*p4 = shufps(*p4, *p4, q2301)
	*p4 = fmaddsub(*p4, *p8, *p9)
	if even {
		*p9 = shufps(*p7, *p7, q1133)
	} else {
		*p9 = shufps(*p7, *p7, q0022)
	}
	*p9 = vmul(*p9, *p5)
	*p5 = shufps(*p5, *p5, q2301)
	*p5 = fmsubadd(*p5, *p8, *p9)
	*p8 = vadd(*p4, *p5)
	*p9 = vsub(*p4, *p5)
	*p8 = shufps(*p8, *p8, q2301)
	*p9 = vxor(*p9, maskPMPMPMPM)
	*p4 = vsub(*p2, *p8)
	*p5 = vsub(*p3, *p9)
	*p2 = vadd(*p2, *p8)
	*p3 = vadd(*p3, *p9)
}

// ymm is one AVX register of floats; the helpers below are the
// instructions tx_float.asm uses, lane for lane.
type ymm [8]float32

type ymmRegs [16]ymm

const (
	q0022 = 0<<6 | 0<<4 | 2<<2 | 2
	q0123 = 0<<6 | 1<<4 | 2<<2 | 3
	q1001 = 1<<6 | 0<<4 | 0<<2 | 1
	q1010 = 1<<6 | 0<<4 | 1<<2 | 0
	q1032 = 1<<6 | 0<<4 | 3<<2 | 2
	q1100 = 1<<6 | 1<<4 | 0<<2 | 0
	q1110 = 1<<6 | 1<<4 | 1<<2 | 0
	q1111 = 1<<6 | 1<<4 | 1<<2 | 1
	q1133 = 1<<6 | 1<<4 | 3<<2 | 3
	q1210 = 1<<6 | 2<<4 | 1<<2 | 0
	q1320 = 1<<6 | 3<<4 | 2<<2 | 0
	q2200 = 2<<6 | 2<<4 | 0<<2 | 0
	q2301 = 2<<6 | 3<<4 | 0<<2 | 1
	q2323 = 2<<6 | 3<<4 | 2<<2 | 3
	q2332 = 2<<6 | 3<<4 | 3<<2 | 2
	q3032 = 3<<6 | 0<<4 | 3<<2 | 2
	q3223 = 3<<6 | 2<<4 | 2<<2 | 3
	q3232 = 3<<6 | 2<<4 | 3<<2 | 2
	q3311 = 3<<6 | 3<<4 | 1<<2 | 1
	q3322 = 3<<6 | 3<<4 | 2<<2 | 2
)

func vld(z []float32, o int) ymm { return ymm(z[o : o+8]) }

func vld4(z []float32, o int) (v ymm) {
	copy(v[:4], z[o:o+4])
	return v
}

func vst(z []float32, o int, v ymm) { *(*ymm)(z[o : o+8]) = v }

func vst4(z []float32, o int, v ymm, h int) { copy(z[o:o+4], v[4*h:4*h+4]) }

func vst2(z []float32, o int, v ymm, q int) {
	z[o] = v[2*q]
	z[o+1] = v[2*q+1]
}

func vlo(a ymm) ymm {
	a[4], a[5], a[6], a[7] = 0, 0, 0, 0
	return a
}

func vhi(a ymm) (d ymm) {
	copy(d[:4], a[4:])
	return d
}

func vadd(a, b ymm) ymm {
	for i := range a {
		a[i] += b[i]
	}
	return a
}

func vsub(a, b ymm) ymm {
	for i := range a {
		a[i] -= b[i]
	}
	return a
}

func vmul(a, b ymm) ymm {
	for i := range a {
		a[i] = float32(a[i] * b[i])
	}
	return a
}

func addsub(a, b ymm) ymm {
	for i := 0; i < 8; i += 2 {
		a[i] -= b[i]
		a[i+1] += b[i+1]
	}
	return a
}

func fmadd(a, b, c ymm) ymm {
	for i := range a {
		a[i] = kern.FMA32(a[i], b[i], c[i])
	}
	return a
}

func fmaddsub(a, b, c ymm) ymm {
	for i := 0; i < 8; i += 2 {
		a[i] = kern.FMA32(a[i], b[i], -c[i])
		a[i+1] = kern.FMA32(a[i+1], b[i+1], c[i+1])
	}
	return a
}

func fmsubadd(a, b, c ymm) ymm {
	for i := 0; i < 8; i += 2 {
		a[i] = kern.FMA32(a[i], b[i], c[i])
		a[i+1] = kern.FMA32(a[i+1], b[i+1], -c[i+1])
	}
	return a
}

func vxor(a, b ymm) ymm {
	for i := range a {
		a[i] = math.Float32frombits(math.Float32bits(a[i]) ^ math.Float32bits(b[i]))
	}
	return a
}

func shufps(a, b ymm, imm uint8) (d ymm) {
	for l := 0; l < 8; l += 4 {
		d[l] = a[l+int(imm&3)]
		d[l+1] = a[l+int(imm>>2&3)]
		d[l+2] = b[l+int(imm>>4&3)]
		d[l+3] = b[l+int(imm>>6&3)]
	}
	return d
}

func shufpd(a, b ymm, imm uint8) (d ymm) {
	for l := 0; l < 8; l += 4 {
		x := l + 2*int(imm>>(l/2)&1)
		y := l + 2*int(imm>>(l/2+1)&1)
		d[l], d[l+1] = a[x], a[x+1]
		d[l+2], d[l+3] = b[y], b[y+1]
	}
	return d
}

func movsldup(a ymm) ymm {
	for i := 0; i < 8; i += 2 {
		a[i+1] = a[i]
	}
	return a
}

func movshdup(a ymm) ymm {
	for i := 0; i < 8; i += 2 {
		a[i] = a[i+1]
	}
	return a
}

func movddup(a ymm) ymm {
	a[2], a[3], a[6], a[7] = a[0], a[1], a[4], a[5]
	return a
}

func unpcklpd(a, b ymm) ymm {
	return ymm{a[0], a[1], b[0], b[1], a[4], a[5], b[4], b[5]}
}

func unpckhpd(a, b ymm) ymm {
	return ymm{a[2], a[3], b[2], b[3], a[6], a[7], b[6], b[7]}
}

func vperm2f128(a, b ymm, imm uint8) (d ymm) {
	for h := 0; h < 2; h++ {
		c := imm >> (4 * h)
		if c&8 != 0 {
			continue
		}
		src := a
		if c&2 != 0 {
			src = b
		}
		copy(d[4*h:4*h+4], src[4*int(c&1):4*int(c&1)+4])
	}
	return d
}

func swapHalves(a ymm) ymm { return vperm2f128(a, a, 0x01) }

func vpermilps(a, ctl ymm) (d ymm) {
	for i := range d {
		d[i] = a[i&4+int(math.Float32bits(ctl[i])&3)]
	}
	return d
}

func vpermps(idx, a ymm) (d ymm) {
	for i := range d {
		d[i] = a[math.Float32bits(idx[i])&7]
	}
	return d
}

func vpermpd(a ymm, imm uint8) (d ymm) {
	for i := 0; i < 4; i++ {
		s := int(imm >> (2 * i) & 3)
		d[2*i], d[2*i+1] = a[2*s], a[2*s+1]
	}
	return d
}

func vbroadcastsd(a ymm) ymm {
	return ymm{a[0], a[1], a[0], a[1], a[0], a[1], a[0], a[1]}
}

func blendps(a, b ymm, imm uint8) ymm {
	for i := range a {
		if imm>>i&1 != 0 {
			a[i] = b[i]
		}
	}
	return a
}

func ymmSigns(neg ...int) (v ymm) {
	for i, n := range neg {
		if n != 0 {
			v[i] = float32(math.Copysign(0, -1))
		}
	}
	return v
}

func ymmInts(x ...uint32) (v ymm) {
	for i, n := range x {
		v[i] = math.Float32frombits(n)
	}
	return v
}

const (
	txSqrt1_2 = 0.707106781186547524401
	txCos16_1 = 0.92387950420379638671875
	txCos16_3 = 0.3826834261417388916015625
)

// The constants of libavutil/x86/tx_float.asm.
var (
	d8MultOdd   = ymm{txSqrt1_2, -txSqrt1_2, -txSqrt1_2, txSqrt1_2, txSqrt1_2, -txSqrt1_2, -txSqrt1_2, txSqrt1_2}
	s8MultOdd   = ymm{1, 1, -1, 1, -txSqrt1_2, -txSqrt1_2, txSqrt1_2, txSqrt1_2}
	s8PermEven  = ymmInts(1, 3, 0, 2, 1, 3, 2, 0)
	s8PermOdd1  = ymmInts(3, 3, 1, 1, 1, 1, 3, 3)
	s8PermOdd2  = ymmInts(1, 2, 0, 3, 1, 0, 0, 1)
	s16MultEven = ymm{1, 1, txSqrt1_2, txSqrt1_2, 1, -1, txSqrt1_2, -txSqrt1_2}
	s16MultOdd1 = ymm{txCos16_1, txCos16_1, txCos16_3, txCos16_3, txCos16_1, -txCos16_1, txCos16_3, -txCos16_3}
	s16MultOdd2 = ymm{txCos16_3, -txCos16_3, txCos16_1, -txCos16_1, -txCos16_3, -txCos16_3, -txCos16_1, -txCos16_1}
	s16Perm     = ymmInts(0, 1, 2, 3, 1, 0, 3, 2)
	s15Perm     = ymmInts(0, 6, 5, 3, 2, 4, 7, 1)

	maskMMPPMMMM = ymmSigns(1, 1, 0, 0, 1, 1, 1, 1)
	maskMMMMPPPM = ymmSigns(1, 1, 1, 1, 0, 0, 0, 1)
	maskPPMPMMPM = ymmSigns(0, 0, 1, 0, 1, 1, 0, 1)
	maskMPPMMPMP = ymmSigns(1, 0, 0, 1, 1, 0, 1, 0)
	maskMPMPPMPM = ymmSigns(1, 0, 1, 0, 0, 1, 0, 1)
	maskPMMPPMMP = ymmSigns(0, 1, 1, 0, 0, 1, 1, 0)
	maskPMPMPMPM = ymmSigns(0, 1, 0, 1, 0, 1, 0, 1)
)

// Tables of libavutil/tx_template.c: ff_tx_tab_N[i] = cos(2*pi*i/N) for
// i < N/4, then 0 (ff_tx_init_tab_N), and ff_tx_tab_53.
var (
	txOnce  sync.Once
	srTabs  map[int][]float32
	srTab32 []float32
	srTab64 []float32
	tab53   [12]float32
)

func initTxTables() {
	txOnce.Do(func() {
		srTabs = map[int][]float32{32: srTab(32), 64: srTab(64), 128: srTab(128), 256: srTab(256), 512: srTab(512)}
		srTab32, srTab64 = srTabs[32], srTabs[64]
		tab53 = makeTab53()
	})
}

func srTab(n int) []float32 {
	t := make([]float32, n/4+1)
	freq := 2 * math.Pi / float64(n)
	for i := range n / 4 {
		c, _ := cosSin(float64(float64(i) * freq))
		t[i] = float32(c)
	}
	return t
}

func makeTab53() (t [12]float32) {
	pi := math.Pi
	tau := 2 * pi
	c5, s5 := cosSin(tau / 5)
	c10, s10 := cosSin(tau / 10)
	c12, _ := cosSin(tau / 12)
	c6, _ := cosSin(tau / 6)
	c86, _ := cosSin(8 * pi / 6)
	return [12]float32{
		float32(c5), float32(c5), float32(c10), float32(c10),
		float32(s5), float32(s5), float32(s10), float32(s10),
		float32(c12), float32(c12), float32(c6), float32(c86),
	}
}

// mdctExp is ff_tx_mdct_gen_exp_float in natural order.
func mdctExp(n int, scale float32) []float32 {
	len4 := n >> 1
	sd := float64(scale)
	theta := 1.0 / 8.0
	if sd < 0 {
		theta += float64(len4)
	}
	s := math.Sqrt(math.Abs(sd))
	exp := make([]float32, 2*len4)
	for i := range len4 {
		alpha := math.Pi / 2 * (float64(i) + theta) / float64(len4)
		c, sn := cosSin(alpha)
		exp[2*i] = float32(c * s)
		exp[2*i+1] = float32(sn * s)
	}
	return exp
}

// cosSin is cos(x) and sin(x) for 0 <= x < 2*pi, summed in double-double
// and rounded once, the same on every CPU. FFmpeg's tables come from glibc's
// cos and sin, which give these doubles at every argument used here where
// Go's math.Cos is a bit off at a quarter of them.
func cosSin(x float64) (float64, float64) {
	const pio2hi, pio2lo = 1.5707963267948966, 6.123233995736766e-17
	k := math.Round(x / pio2hi)
	ph, pl := twoProd(k, pio2hi)
	pl += float64(k * pio2lo)
	yh, yl := ddAdd(x, 0, -ph, -pl)
	y2h, y2l := ddMul(yh, yl, yh, yl)
	ch, cl, th, tl := 1.0, 0.0, 1.0, 0.0
	sh, sl, uh, ul := yh, yl, yh, yl
	for j := 1; j <= 14; j++ {
		th, tl = ddMul(th, tl, y2h, y2l)
		th, tl = ddDiv(th, tl, float64(-(2*j-1)*(2*j)))
		ch, cl = ddAdd(ch, cl, th, tl)
		uh, ul = ddMul(uh, ul, y2h, y2l)
		uh, ul = ddDiv(uh, ul, float64(-(2*j)*(2*j+1)))
		sh, sl = ddAdd(sh, sl, uh, ul)
	}
	switch int(k) & 3 {
	case 1:
		return -sh, ch
	case 2:
		return -ch, -sh
	case 3:
		return sh, -ch
	}
	return ch, sh
}

func twoSum(a, b float64) (float64, float64) {
	s := a + b
	bb := s - a
	return s, (a - (s - bb)) + (b - bb)
}

func quickTwoSum(a, b float64) (float64, float64) {
	s := a + b
	return s, b - (s - a)
}

func twoProd(a, b float64) (float64, float64) {
	p := float64(a * b)
	return p, math.FMA(a, b, -p)
}

func ddAdd(ah, al, bh, bl float64) (float64, float64) {
	s, e := twoSum(ah, bh)
	t, f := twoSum(al, bl)
	s, e = quickTwoSum(s, e+t)
	return quickTwoSum(s, e+f)
}

func ddMul(ah, al, bh, bl float64) (float64, float64) {
	p, e := twoProd(ah, bh)
	return quickTwoSum(p, e+(float64(ah*bl)+float64(al*bh)))
}

func ddDiv(ah, al, d float64) (float64, float64) {
	q := ah / d
	p, pe := twoProd(q, d)
	rh, _ := ddAdd(ah, al, -p, -pe)
	return quickTwoSum(q, rh/d)
}

// splitRadixPermutation matches libavutil/tx.c's split_radix_permutation.
func splitRadixPermutation(i, n int, inv bool) int {
	n >>= 1
	if n <= 1 {
		return i & 1
	}
	if i&n == 0 {
		return splitRadixPermutation(i, n, inv) * 2
	}
	n >>= 1
	b := 0
	if i&n == 0 {
		b = 1
	}
	if inv {
		b ^= 1
	}
	return splitRadixPermutation(i, n, inv)*4 + 1 - 2*b
}

// splitRadixRevtab is ff_tx_gen_split_radix_parity_revtab: a gather map if
// gather, else a scatter map.
func splitRadixRevtab(n int, inv, gather bool, basis, dualStride int) []int32 {
	t := make([]int32, n)
	parityRevtab(t, n, inv, 0, false, false, n, basis>>1, dualStride, gather)
	return t
}

func parityRevtab(t []int32, n int, inv bool, offset int, isDual, dualHigh bool, l, basis, dualStride int, gather bool) {
	l >>= 1
	if l <= basis {
		isDual = isDual && dualStride != 0
		dualHigh = isDual && dualHigh
		stride := 0
		if isDual {
			stride = min(dualStride, l)
		}
		even := offset
		if dualHigh {
			even += stride - 2*l
		}
		odd := even + l
		if isDual && !dualHigh || dualHigh {
			odd += l
		}
		for i := range l {
			k1 := -splitRadixPermutation(offset+2*i, n, inv) & (n - 1)
			k2 := -splitRadixPermutation(offset+2*i+1, n, inv) & (n - 1)
			if gather {
				t[even] = int32(k1)
				t[odd] = int32(k2)
			} else {
				t[k1] = int32(even)
				t[k2] = int32(odd)
			}
			even++
			odd++
			if stride != 0 && (i+1)%stride == 0 {
				even += stride
				odd += stride
			}
		}
		return
	}
	parityRevtab(t, n, inv, offset, false, false, l, basis, dualStride, gather)
	parityRevtab(t, n, inv, offset+l, true, false, l>>1, basis, dualStride, gather)
	parityRevtab(t, n, inv, offset+l+l>>1, true, true, l>>1, basis, dualStride, gather)
}

// pfaMap is the map fft_pfa_init in libavutil/x86/tx_float_init.c builds
// for an inverse 15xM transform asked for as a gather map: the input map
// with the 15-point transform's own input map and load order folded in,
// then the output map.
func pfaMap(l, m int) []int32 {
	const n = 15
	t := make([]int32, 2*l)
	in, out := t[:l], t[l:]
	mInv, nInv := pfaMulInv(m, n), pfaMulInv(n, m)
	for j := range m {
		for i := range n {
			in[j*n+i] = int32((i*m + j*n) % l)
			out[(i*m*mInv+j*n*nInv)%l] = int32(i*m + j)
		}
	}
	for i := range m {
		b := in[i*n+1:]
		for j := 0; j < (n-1)>>1; j++ {
			b[j], b[n-j-2] = b[n-j-2], b[j]
		}
	}
	var tmp [n]int32
	for k := 0; k < l; k += n {
		copy(tmp[:], in[k:k+n])
		for a := range 5 {
			for b := range 3 {
				in[k+a*3+b] = tmp[(a*3+b*5)%n]
			}
		}
	}
	for k := 0; k < l; k += n {
		blk := in[k : k+n]
		copy(tmp[:], blk)
		c := 0
		for s := 1; s <= 3; s++ {
			for i := s % 3; i < n; i += 3 {
				blk[c] = tmp[i]
				c++
			}
		}
		copy(blk[7:11], blk[6:10])
		copy(blk[3:7], blk[1:5])
		blk[1] = tmp[2]
		blk[2] = tmp[0]
	}
	return t
}

func pfaMulInv(n, m int) int {
	n %= m
	for x := 1; x < m; x++ {
		if n*x%m == 1 {
			return x
		}
	}
	panic("aac: no modular inverse")
}
