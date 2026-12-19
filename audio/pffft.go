package audio

import "math"

// The real FFT Chrome's FFTFrame runs: PFFFT with SSE, whose 4-lane
// vectors are v4 here, each lane an IEEE float operation as SSE does it,
// so that every output matches Chrome's bit for bit. Only the power-of-two
// sizes Web Audio uses (radix 4 and 2) are here.

type v4 [4]float32

func vadd4(a, b v4) v4 { return v4{a[0] + b[0], a[1] + b[1], a[2] + b[2], a[3] + b[3]} }
func vsub4(a, b v4) v4 { return v4{a[0] - b[0], a[1] - b[1], a[2] - b[2], a[3] - b[3]} }
func vmul4(a, b v4) v4 {
	return v4{float32(a[0] * b[0]), float32(a[1] * b[1]), float32(a[2] * b[2]), float32(a[3] * b[3])}
}
func splat(f float32) v4 { return v4{f, f, f, f} }

// cplxMul is VCPLXMUL: (ar, ai) times (br, bi).
func cplxMul(ar, ai, br, bi v4) (v4, v4) {
	tmp := vmul4(ar, bi)
	r := vsub4(vmul4(ar, br), vmul4(ai, bi))
	i := vadd4(vmul4(ai, br), tmp)
	return r, i
}

// cplxMulConj is VCPLXMULCONJ: (ar, ai) times the conjugate of (br, bi).
func cplxMulConj(ar, ai, br, bi v4) (v4, v4) {
	tmp := vmul4(ar, bi)
	r := vadd4(vmul4(ar, br), vmul4(ai, bi))
	i := vsub4(vmul4(ai, br), tmp)
	return r, i
}

func interleave2(a, b v4) (v4, v4) {
	return v4{a[0], b[0], a[1], b[1]}, v4{a[2], b[2], a[3], b[3]}
}

func uninterleave2(a, b v4) (v4, v4) {
	return v4{a[0], a[2], b[0], b[2]}, v4{a[1], a[3], b[1], b[3]}
}

// swapHL is VSWAPHL: a's low half replaced by b's.
func swapHL(a, b v4) v4 { return v4{b[0], b[1], a[2], a[3]} }

func transpose4(x0, x1, x2, x3 *v4) {
	a, b, c, d := *x0, *x1, *x2, *x3
	*x0 = v4{a[0], b[0], c[0], d[0]}
	*x1 = v4{a[1], b[1], c[1], d[1]}
	*x2 = v4{a[2], b[2], c[2], d[2]}
	*x3 = v4{a[3], b[3], c[3], d[3]}
}

// An fft is a PFFFT_Setup for a real transform of n floats.
type fft struct {
	n       int
	ncvec   int
	ifac    []int
	e       []v4
	twiddle []float32
	in, w1  []v4
	w2      []v4
}

var fftCache = map[int]*fft{}

// newFFT is pffft_new_setup(n, PFFFT_REAL), n a power of two from 32.
func newFFT(n int) *fft {
	if f := fftCache[n]; f != nil {
		return f
	}
	f := &fft{n: n, ncvec: n / 2 / 4}
	e := make([]float32, f.ncvec/4*3*2*4+12)
	for k := range f.ncvec {
		i, j := k/4, k%4
		for m := range 3 {
			a := float32(-2 * math.Pi * float64(m+1) * float64(k) / float64(n))
			e[(2*(i*3+m)+0)*4+j] = float32(math.Cos(float64(a)))
			e[(2*(i*3+m)+1)*4+j] = float32(math.Sin(float64(a)))
		}
	}
	f.e = make([]v4, len(e)/4)
	for i := range f.e {
		f.e[i] = v4{e[4*i], e[4*i+1], e[4*i+2], e[4*i+3]}
	}
	f.twiddle, f.ifac = rffti(n / 4)
	f.in = make([]v4, 2*f.ncvec)
	f.w1 = make([]v4, 2*f.ncvec)
	f.w2 = make([]v4, 2*f.ncvec)
	fftCache[n] = f
	return f
}

func decompose(n int) []int {
	var fac []int
	nl := n
	for _, ntry := range []int{4, 2, 3, 5} {
		for nl != 1 {
			if nl%ntry != 0 {
				break
			}
			fac = append(fac, ntry)
			nl /= ntry
			if ntry == 2 && len(fac) != 1 {
				copy(fac[1:], fac[:len(fac)-1])
				fac[0] = 2
			}
		}
	}
	return fac
}

// rffti is rffti1_ps: the factors of n and their twiddles.
func rffti(n int) ([]float32, []int) {
	wa := make([]float32, n)
	fac := decompose(n)
	argh := float32(2 * math.Pi / float64(n))
	is, l1 := 0, 1
	for k1 := 0; k1 < len(fac)-1; k1++ {
		ip := fac[k1]
		ld := 0
		l2 := l1 * ip
		ido := n / l2
		for j := 1; j < ip; j++ {
			i, fi := is, 0
			ld += l1
			argld := float32(float32(ld) * argh)
			for ii := 3; ii <= ido; ii += 2 {
				i += 2
				fi++
				x := float64(float32(float32(fi) * argld))
				wa[i-2] = float32(math.Cos(x))
				wa[i-1] = float32(math.Sin(x))
			}
			is += ido
		}
		l1 = l2
	}
	return wa, fac
}

func radf2(ido, l1 int, cc, ch []v4, wa []float32) {
	l1ido := l1 * ido
	for k := 0; k < l1ido; k += ido {
		a, b := cc[k], cc[k+l1ido]
		ch[2*k] = vadd4(a, b)
		ch[2*(k+ido)-1] = vsub4(a, b)
	}
	if ido < 2 {
		return
	}
	if ido != 2 {
		for k := 0; k < l1ido; k += ido {
			for i := 2; i < ido; i += 2 {
				tr2, ti2 := cc[i-1+k+l1ido], cc[i+k+l1ido]
				br, bi := cc[i-1+k], cc[i+k]
				tr2, ti2 = cplxMulConj(tr2, ti2, splat(wa[i-2]), splat(wa[i-1]))
				ch[i+2*k] = vadd4(bi, ti2)
				ch[2*(k+ido)-i] = vsub4(ti2, bi)
				ch[i-1+2*k] = vadd4(br, tr2)
				ch[2*(k+ido)-i-1] = vsub4(br, tr2)
			}
		}
		if ido%2 == 1 {
			return
		}
	}
	for k := 0; k < l1ido; k += ido {
		ch[2*k+ido] = vmul4(splat(-1), cc[ido-1+k+l1ido])
		ch[2*k+ido-1] = cc[k+ido-1]
	}
}

func radb2(ido, l1 int, cc, ch []v4, wa []float32) {
	l1ido := l1 * ido
	for k := 0; k < l1ido; k += ido {
		a, b := cc[2*k], cc[2*(k+ido)-1]
		ch[k] = vadd4(a, b)
		ch[k+l1ido] = vsub4(a, b)
	}
	if ido < 2 {
		return
	}
	if ido != 2 {
		for k := 0; k < l1ido; k += ido {
			for i := 2; i < ido; i += 2 {
				a, b := cc[i-1+2*k], cc[2*(k+ido)-i-1]
				c, d := cc[i+2*k], cc[2*(k+ido)-i]
				ch[i-1+k] = vadd4(a, b)
				tr2 := vsub4(a, b)
				ch[i+k] = vsub4(c, d)
				ti2 := vadd4(c, d)
				tr2, ti2 = cplxMul(tr2, ti2, splat(wa[i-2]), splat(wa[i-1]))
				ch[i-1+k+l1ido] = tr2
				ch[i+k+l1ido] = ti2
			}
		}
		if ido%2 == 1 {
			return
		}
	}
	for k := 0; k < l1ido; k += ido {
		a, b := cc[2*k+ido-1], cc[2*k+ido]
		ch[k+ido-1] = vadd4(a, a)
		ch[k+ido-1+l1ido] = vmul4(splat(-2), b)
	}
}

func radf4(ido, l1 int, cc, ch []v4, wa1, wa2, wa3 []float32) {
	l1ido := l1 * ido
	const minusHsqt2 = float32(-0.7071067811865475)
	for c, h := 0, 0; c < l1ido; c, h = c+ido, h+4*ido {
		a0, a1 := cc[c], cc[c+l1ido]
		a2, a3 := cc[c+2*l1ido], cc[c+3*l1ido]
		tr1 := vadd4(a1, a3)
		tr2 := vadd4(a0, a2)
		ch[h+2*ido-1] = vsub4(a0, a2)
		ch[h+2*ido] = vsub4(a3, a1)
		ch[h] = vadd4(tr1, tr2)
		ch[h+4*ido-1] = vsub4(tr2, tr1)
	}
	if ido < 2 {
		return
	}
	if ido != 2 {
		for k := 0; k < l1ido; k += ido {
			pc := 1 + k
			for i := 2; i < ido; i, pc = i+2, pc+2 {
				ic := ido - i
				cr2, ci2 := cplxMulConj(cc[pc+l1ido], cc[pc+l1ido+1], splat(wa1[i-2]), splat(wa1[i-1]))
				cr3, ci3 := cplxMulConj(cc[pc+2*l1ido], cc[pc+2*l1ido+1], splat(wa2[i-2]), splat(wa2[i-1]))
				cr4, ci4 := cplxMulConj(cc[pc+3*l1ido], cc[pc+3*l1ido+1], splat(wa3[i-2]), splat(wa3[i-1]))
				tr1 := vadd4(cr2, cr4)
				tr4 := vsub4(cr4, cr2)
				tr2 := vadd4(cc[pc], cr3)
				tr3 := vsub4(cc[pc], cr3)
				ch[i-1+4*k] = vadd4(tr1, tr2)
				ch[ic-1+4*k+3*ido] = vsub4(tr2, tr1)
				ti1 := vadd4(ci2, ci4)
				ti4 := vsub4(ci2, ci4)
				ch[i-1+4*k+2*ido] = vadd4(ti4, tr3)
				ch[ic-1+4*k+1*ido] = vsub4(tr3, ti4)
				ti2 := vadd4(cc[pc+1], ci3)
				ti3 := vsub4(cc[pc+1], ci3)
				ch[i+4*k] = vadd4(ti1, ti2)
				ch[ic+4*k+3*ido] = vsub4(ti1, ti2)
				ch[i+4*k+2*ido] = vadd4(tr4, ti3)
				ch[ic+4*k+1*ido] = vsub4(tr4, ti3)
			}
		}
		if ido%2 == 1 {
			return
		}
	}
	for k := 0; k < l1ido; k += ido {
		a, b := cc[ido-1+k+l1ido], cc[ido-1+k+3*l1ido]
		c, d := cc[ido-1+k], cc[ido-1+k+2*l1ido]
		ti1 := vmul4(splat(minusHsqt2), vadd4(a, b))
		tr1 := vmul4(splat(minusHsqt2), vsub4(b, a))
		ch[ido-1+4*k] = vadd4(tr1, c)
		ch[ido-1+4*k+2*ido] = vsub4(c, tr1)
		ch[4*k+1*ido] = vsub4(ti1, d)
		ch[4*k+3*ido] = vadd4(ti1, d)
	}
}

func radb4(ido, l1 int, cc, ch []v4, wa1, wa2, wa3 []float32) {
	l1ido := l1 * ido
	const minusSqrt2 = float32(-1.414213562373095)
	for c, h := 0, 0; h < l1ido; c, h = c+4*ido, h+ido {
		a, b := cc[c], cc[c+4*ido-1]
		cv, d := cc[c+2*ido], cc[c+2*ido-1]
		tr3 := vmul4(splat(2), d)
		tr2 := vadd4(a, b)
		tr1 := vsub4(a, b)
		tr4 := vmul4(splat(2), cv)
		ch[h] = vadd4(tr2, tr3)
		ch[h+2*l1ido] = vsub4(tr2, tr3)
		ch[h+l1ido] = vsub4(tr1, tr4)
		ch[h+3*l1ido] = vadd4(tr1, tr4)
	}
	if ido < 2 {
		return
	}
	if ido != 2 {
		for k := 0; k < l1ido; k += ido {
			pc := -1 + 4*k
			ph := k + 1
			for i := 2; i < ido; i += 2 {
				tr1 := vsub4(cc[pc+i], cc[pc+4*ido-i])
				tr2 := vadd4(cc[pc+i], cc[pc+4*ido-i])
				ti4 := vsub4(cc[pc+2*ido+i], cc[pc+2*ido-i])
				tr3 := vadd4(cc[pc+2*ido+i], cc[pc+2*ido-i])
				ch[ph] = vadd4(tr2, tr3)
				cr3 := vsub4(tr2, tr3)
				ti3 := vsub4(cc[pc+2*ido+i+1], cc[pc+2*ido-i+1])
				tr4 := vadd4(cc[pc+2*ido+i+1], cc[pc+2*ido-i+1])
				cr2 := vsub4(tr1, tr4)
				cr4 := vadd4(tr1, tr4)
				ti1 := vadd4(cc[pc+i+1], cc[pc+4*ido-i+1])
				ti2 := vsub4(cc[pc+i+1], cc[pc+4*ido-i+1])
				ch[ph+1] = vadd4(ti2, ti3)
				ph += l1ido
				ci3 := vsub4(ti2, ti3)
				ci2 := vadd4(ti1, ti4)
				ci4 := vsub4(ti1, ti4)
				cr2, ci2 = cplxMul(cr2, ci2, splat(wa1[i-2]), splat(wa1[i-1]))
				ch[ph], ch[ph+1] = cr2, ci2
				ph += l1ido
				cr3, ci3 = cplxMul(cr3, ci3, splat(wa2[i-2]), splat(wa2[i-1]))
				ch[ph], ch[ph+1] = cr3, ci3
				ph += l1ido
				cr4, ci4 = cplxMul(cr4, ci4, splat(wa3[i-2]), splat(wa3[i-1]))
				ch[ph], ch[ph+1] = cr4, ci4
				ph = ph - 3*l1ido + 2
			}
		}
		if ido%2 == 1 {
			return
		}
	}
	for k := 0; k < l1ido; k += ido {
		i0 := 4*k + ido
		c, d := cc[i0-1], cc[i0+2*ido-1]
		a, b := cc[i0], cc[i0+2*ido]
		tr1 := vsub4(c, d)
		tr2 := vadd4(c, d)
		ti1 := vadd4(b, a)
		ti2 := vsub4(b, a)
		ch[ido-1+k] = vadd4(tr2, tr2)
		ch[ido-1+k+l1ido] = vmul4(splat(minusSqrt2), vsub4(ti1, tr1))
		ch[ido-1+k+2*l1ido] = vadd4(ti2, ti2)
		ch[ido-1+k+3*l1ido] = vmul4(splat(minusSqrt2), vadd4(ti1, tr1))
	}
}

// rfftf is rfftf1_ps; it returns the buffer holding the result.
func (f *fft) rfftf(in []v4) []v4 {
	n := f.ncvec * 2
	out, other := f.w1, f.w2
	l2, iw := n, n-1
	for k1 := 1; k1 <= len(f.ifac); k1++ {
		ip := f.ifac[len(f.ifac)-k1]
		l1 := l2 / ip
		ido := n / l2
		iw -= (ip - 1) * ido
		wa := f.twiddle
		switch ip {
		case 4:
			radf4(ido, l1, in, out, wa[iw:], wa[iw+ido:], wa[iw+2*ido:])
		case 2:
			radf2(ido, l1, in, out, wa[iw:])
		}
		l2 = l1
		in, out, other = out, other, out
	}
	return in
}

// rfftb is rfftb1_ps; it returns the buffer holding the result.
func (f *fft) rfftb(in []v4) []v4 {
	n := f.ncvec * 2
	out, other := f.w1, f.w2
	l1, iw := 1, 0
	for _, ip := range f.ifac {
		l2 := ip * l1
		ido := n / l2
		wa := f.twiddle
		switch ip {
		case 4:
			radb4(ido, l1, in, out, wa[iw:], wa[iw+ido:], wa[iw+2*ido:])
		case 2:
			radb2(ido, l1, in, out, wa[iw:])
		}
		l1 = l2
		iw += (ip - 1) * ido
		in, out, other = out, other, out
	}
	return in
}

func realFinalize4x4(in0, in1 v4, in []v4, e []v4, out []v4) {
	r0, i0 := in0, in1
	r1, i1, r2, i2, r3, i3 := in[0], in[1], in[2], in[3], in[4], in[5]
	transpose4(&r0, &r1, &r2, &r3)
	transpose4(&i0, &i1, &i2, &i3)
	r1, i1 = cplxMul(r1, i1, e[0], e[1])
	r2, i2 = cplxMul(r2, i2, e[2], e[3])
	r3, i3 = cplxMul(r3, i3, e[4], e[5])
	sr0, dr0 := vadd4(r0, r2), vsub4(r0, r2)
	sr1, dr1 := vadd4(r1, r3), vsub4(r3, r1)
	si0, di0 := vadd4(i0, i2), vsub4(i0, i2)
	si1, di1 := vadd4(i1, i3), vsub4(i3, i1)
	out[0] = vadd4(sr0, sr1)
	out[1] = vadd4(si0, si1)
	out[2] = vadd4(dr0, di1)
	out[3] = vsub4(dr1, di0)
	out[4] = vsub4(dr0, di1)
	out[5] = vadd4(dr1, di0)
	out[6] = vsub4(sr0, sr1)
	out[7] = vsub4(si1, si0)
}

func (f *fft) realFinalize(in, out []v4) {
	ncvec := f.ncvec
	dk := ncvec / 4
	save := in[7]
	cr, ci := in[0], in[ncvec*2-1]
	realFinalize4x4(v4{}, v4{}, in[1:], f.e, out)
	s := float32(math.Sqrt2 / 2)
	out[0][0] = (cr[0] + cr[2]) + (cr[1] + cr[3])
	out[1][0] = (cr[0] + cr[2]) - (cr[1] + cr[3])
	out[4][0] = cr[0] - cr[2]
	out[5][0] = cr[3] - cr[1]
	out[2][0] = ci[0] + float32(s*(ci[1]-ci[3]))
	out[3][0] = -ci[2] - float32(s*(ci[1]+ci[3]))
	out[6][0] = ci[0] - float32(s*(ci[1]-ci[3]))
	out[7][0] = ci[2] - float32(s*(ci[1]+ci[3]))
	for k := 1; k < dk; k++ {
		next := in[8*k+7]
		realFinalize4x4(save, in[8*k], in[8*k+1:], f.e[k*6:], out[k*8:])
		save = next
	}
}

func realPreprocess4x4(in, e []v4, out []v4, first bool) {
	r0, i0, r1, i1, r2, i2, r3, i3 := in[0], in[1], in[2], in[3], in[4], in[5], in[6], in[7]
	sr0, dr0 := vadd4(r0, r3), vsub4(r0, r3)
	sr1, dr1 := vadd4(r1, r2), vsub4(r1, r2)
	si0, di0 := vadd4(i0, i3), vsub4(i0, i3)
	si1, di1 := vadd4(i1, i2), vsub4(i1, i2)
	r0 = vadd4(sr0, sr1)
	r2 = vsub4(sr0, sr1)
	r1 = vsub4(dr0, si1)
	r3 = vadd4(dr0, si1)
	i0 = vsub4(di0, di1)
	i2 = vadd4(di0, di1)
	i1 = vsub4(si0, dr1)
	i3 = vadd4(si0, dr1)
	r1, i1 = cplxMulConj(r1, i1, e[0], e[1])
	r2, i2 = cplxMulConj(r2, i2, e[2], e[3])
	r3, i3 = cplxMulConj(r3, i3, e[4], e[5])
	transpose4(&r0, &r1, &r2, &r3)
	transpose4(&i0, &i1, &i2, &i3)
	if !first {
		out[0], out[1] = r0, i0
		out = out[2:]
	}
	out[0], out[1], out[2], out[3], out[4], out[5] = r1, i1, r2, i2, r3, i3
}

// realPreprocess writes out[0:]; the first block starts at out[1].
func (f *fft) realPreprocess(in, out []v4) {
	ncvec := f.ncvec
	dk := ncvec / 4
	var xr, xi v4
	for k := range 4 {
		xr[k] = in[2*k][0]
		xi[k] = in[2*k+1][0]
	}
	realPreprocess4x4(in, f.e, out[1:], true)
	for k := 1; k < dk; k++ {
		realPreprocess4x4(in[8*k:], f.e[k*6:], out[k*8-1:], false)
	}
	s := float32(math.Sqrt2)
	out[0][0] = (xr[0] + xi[0]) + 2*xr[2]
	out[0][1] = (xr[0] - xi[0]) - 2*xi[2]
	out[0][2] = (xr[0] + xi[0]) - 2*xr[2]
	out[0][3] = (xr[0] - xi[0]) + 2*xi[2]
	last := 2*ncvec - 1
	out[last][0] = 2 * (xr[1] + xr[3])
	out[last][1] = float32(s*(xr[1]-xr[3])) - float32(s*(xi[1]+xi[3]))
	out[last][2] = 2 * (xi[3] - xi[1])
	out[last][3] = float32(-s*(xr[1]-xr[3])) - float32(s*(xi[1]+xi[3]))
}

func reversedCopy(n int, in []v4, stride int, out []v4, end int) {
	g0, g1 := interleave2(in[0], in[1])
	at := stride
	end--
	out[end] = swapHL(g0, g1)
	for k := 1; k < n; k++ {
		h0, h1 := interleave2(in[at], in[at+1])
		at += stride
		end--
		out[end] = swapHL(g1, h0)
		end--
		out[end] = swapHL(h0, h1)
		g1 = h1
	}
	end--
	out[end] = swapHL(g1, g0)
}

func unreversedCopy(n int, in []v4, out []v4, at, stride int) {
	g0, g1 := in[0], in[0]
	in = in[1:]
	for k := 1; k < n; k++ {
		h0, h1 := in[0], in[1]
		in = in[2:]
		g1 = swapHL(g1, h0)
		h0 = swapHL(h0, h1)
		out[at], out[at+1] = uninterleave2(h0, g1)
		at += stride
		g1 = h1
	}
	h0, h1 := in[0], g0
	g1 = swapHL(g1, h0)
	h0 = swapHL(h0, h1)
	out[at], out[at+1] = uninterleave2(h0, g1)
}

// zreorder is pffft_zreorder for a real transform.
func (f *fft) zreorder(in, out []v4, forward bool) {
	n := f.n
	dk := n / 32
	if forward {
		for k := range dk {
			out[2*k], out[2*k+1] = interleave2(in[k*8], in[k*8+1])
			out[2*(2*dk+k)], out[2*(2*dk+k)+1] = interleave2(in[k*8+4], in[k*8+5])
		}
		reversedCopy(dk, in[2:], 8, out, n/2/4)
		reversedCopy(dk, in[6:], 8, out, n/4)
		return
	}
	for k := range dk {
		out[k*8], out[k*8+1] = uninterleave2(in[2*k], in[2*k+1])
		out[k*8+4], out[k*8+5] = uninterleave2(in[2*(2*dk+k)], in[2*(2*dk+k)+1])
	}
	unreversedCopy(dk, in[n/4/4:], out, (n-6*4)/4, -8)
	unreversedCopy(dk, in[3*n/4/4:], out, (n-2*4)/4, -8)
}

func (f *fft) load(src []float32) []v4 {
	for i := range f.in {
		f.in[i] = v4{src[4*i], src[4*i+1], src[4*i+2], src[4*i+3]}
	}
	return f.in
}

func store(dst []float32, v []v4) {
	for i, x := range v {
		copy(dst[4*i:4*i+4], x[:])
	}
}

// forward is pffft_transform_ordered forward: n samples to n/2 complex
// values, DC and Nyquist sharing the first.
func (f *fft) forward(src, dst []float32) {
	tmp := make([]v4, len(f.in))
	res := f.rfftf(f.load(src))
	fin := make([]v4, len(f.in))
	copy(tmp, res)
	f.realFinalize(tmp, fin)
	out := make([]v4, len(f.in))
	f.zreorder(fin, out, true)
	store(dst, out)
}

// backward is pffft_transform_ordered backward, unscaled.
func (f *fft) backward(src, dst []float32) {
	in := f.load(src)
	ord := make([]v4, len(in))
	f.zreorder(in, ord, false)
	pre := make([]v4, len(in))
	f.realPreprocess(ord, pre)
	store(dst, f.rfftb(pre))
}
