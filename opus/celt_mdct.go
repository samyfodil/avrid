package opus

// fftState is one of libopus's static kiss_fft_state for the CELT
// mode: its size, twiddle stride and radix factors.
type fftState struct {
	nfft    int
	shift   int
	factors []int
	bitrev  []int16
}

var fftStates = [4]fftState{
	{480, 0, []int{5, 96, 3, 32, 4, 8, 2, 4, 4, 1}, fftBitrev480[:]},
	{240, 1, []int{5, 48, 3, 16, 4, 4, 4, 1}, fftBitrev240[:]},
	{120, 2, []int{5, 24, 3, 8, 2, 4, 4, 1}, fftBitrev120[:]},
	{60, 3, []int{5, 12, 3, 4, 4, 1}, fftBitrev60[:]},
}

func twr(i int) float32 { return real(fftTwiddles[i]) }
func twi(i int) float32 { return imag(fftTwiddles[i]) }

// fft is opus_fft_impl on the interleaved complex values of f, as the
// float build computes it.
func fft(st *fftState, f []float32) {
	var fstride [8]int
	fstride[0] = 1
	l := 0
	var m int
	for {
		p := st.factors[2*l]
		m = st.factors[2*l+1]
		fstride[l+1] = fstride[l] * p
		l++
		if m == 1 {
			break
		}
	}
	m = st.factors[2*l-1]
	for i := l - 1; i >= 0; i-- {
		m2 := 1
		if i != 0 {
			m2 = st.factors[2*i-1]
		}
		switch st.factors[2*i] {
		case 2:
			bfly2(f, fstride[i])
		case 4:
			bfly4(f, fstride[i]<<st.shift, m, fstride[i], m2)
		case 3:
			bfly3(f, fstride[i]<<st.shift, m, fstride[i], m2)
		case 5:
			bfly5(f, fstride[i]<<st.shift, m, fstride[i], m2)
		}
		m = m2
	}
}

// bfly2 is kf_bfly2 for m == 4, the only radix-2 stage of the mode.
func bfly2(f []float32, n int) {
	const tw = float32(0.7071067812)
	for i := range n {
		o := 16 * i
		a := f[o : o+8 : o+8]
		b := f[o+8 : o+16 : o+16]
		tr, ti := b[0], b[1]
		b[0], b[1] = a[0]-tr, a[1]-ti
		a[0], a[1] = a[0]+tr, a[1]+ti
		tr = float32((b[2] + b[3]) * tw)
		ti = float32((b[3] - b[2]) * tw)
		b[2], b[3] = a[2]-tr, a[3]-ti
		a[2], a[3] = a[2]+tr, a[3]+ti
		tr, ti = b[5], -b[4]
		b[4], b[5] = a[4]-tr, a[5]-ti
		a[4], a[5] = a[4]+tr, a[5]+ti
		tr = float32((b[7] - b[6]) * tw)
		ti = float32(-(b[7] + b[6]) * tw)
		b[6], b[7] = a[6]-tr, a[7]-ti
		a[6], a[7] = a[6]+tr, a[7]+ti
	}
}

// cmul is C_MUL of (ar, ai) by twiddle t.
func cmul(ar, ai float32, t int) (float32, float32) {
	br, bi := twr(t), twi(t)
	return float32(ar*br) - float32(ai*bi), float32(ar*bi) + float32(ai*br)
}

func bfly4(f []float32, fstride, m, n, mm int) {
	if m == 1 {
		for i := range n {
			o := 8 * i
			x := f[o : o+8 : o+8]
			s0r, s0i := x[0]-x[4], x[1]-x[5]
			x[0], x[1] = x[0]+x[4], x[1]+x[5]
			s1r, s1i := x[2]+x[6], x[3]+x[7]
			x[4], x[5] = x[0]-s1r, x[1]-s1i
			x[0], x[1] = x[0]+s1r, x[1]+s1i
			s1r, s1i = x[2]-x[6], x[3]-x[7]
			x[2], x[3] = s0r+s1i, s0i-s1r
			x[6], x[7] = s0r-s1i, s0i+s1r
		}
		return
	}
	m2, m3 := 2*m, 3*m
	for i := range n {
		base := i * mm
		for j := range m {
			k := 2 * (base + j)
			s0r, s0i := cmul(f[k+2*m], f[k+2*m+1], j*fstride)
			s1r, s1i := cmul(f[k+2*m2], f[k+2*m2+1], 2*j*fstride)
			s2r, s2i := cmul(f[k+2*m3], f[k+2*m3+1], 3*j*fstride)
			s5r, s5i := f[k]-s1r, f[k+1]-s1i
			f[k], f[k+1] = f[k]+s1r, f[k+1]+s1i
			s3r, s3i := s0r+s2r, s0i+s2i
			s4r, s4i := s0r-s2r, s0i-s2i
			f[k+2*m2], f[k+2*m2+1] = f[k]-s3r, f[k+1]-s3i
			f[k], f[k+1] = f[k]+s3r, f[k+1]+s3i
			f[k+2*m], f[k+2*m+1] = s5r+s4i, s5i-s4r
			f[k+2*m3], f[k+2*m3+1] = s5r-s4i, s5i+s4r
		}
	}
}

func bfly3(f []float32, fstride, m, n, mm int) {
	m2 := 2 * m
	epi3i := twi(fstride * m)
	for i := range n {
		base := i * mm
		for j := range m {
			k := 2 * (base + j)
			s1r, s1i := cmul(f[k+2*m], f[k+2*m+1], j*fstride)
			s2r, s2i := cmul(f[k+2*m2], f[k+2*m2+1], 2*j*fstride)
			s3r, s3i := s1r+s2r, s1i+s2i
			s0r, s0i := s1r-s2r, s1i-s2i
			fmr := f[k] - float32(s3r*.5)
			fmi := f[k+1] - float32(s3i*.5)
			s0r = float32(s0r * epi3i)
			s0i = float32(s0i * epi3i)
			f[k], f[k+1] = f[k]+s3r, f[k+1]+s3i
			f[k+2*m2], f[k+2*m2+1] = fmr+s0i, fmi-s0r
			f[k+2*m], f[k+2*m+1] = fmr-s0i, fmi+s0r
		}
	}
}

func bfly5(f []float32, fstride, m, n, mm int) {
	yar, yai := twr(fstride*m), twi(fstride*m)
	ybr, ybi := twr(fstride*2*m), twi(fstride*2*m)
	for i := range n {
		base := i * mm
		for u := range m {
			k0 := 2 * (base + u)
			k1, k2, k3, k4 := k0+2*m, k0+4*m, k0+6*m, k0+8*m
			s0r, s0i := f[k0], f[k0+1]
			s1r, s1i := cmul(f[k1], f[k1+1], u*fstride)
			s2r, s2i := cmul(f[k2], f[k2+1], 2*u*fstride)
			s3r, s3i := cmul(f[k3], f[k3+1], 3*u*fstride)
			s4r, s4i := cmul(f[k4], f[k4+1], 4*u*fstride)
			s7r, s7i := s1r+s4r, s1i+s4i
			s10r, s10i := s1r-s4r, s1i-s4i
			s8r, s8i := s2r+s3r, s2i+s3i
			s9r, s9i := s2r-s3r, s2i-s3i
			f[k0] = f[k0] + (s7r + s8r)
			f[k0+1] = f[k0+1] + (s7i + s8i)
			s5r := s0r + (float32(s7r*yar) + float32(s8r*ybr))
			s5i := s0i + (float32(s7i*yar) + float32(s8i*ybr))
			s6r := float32(s10i*yai) + float32(s9i*ybi)
			s6i := -(float32(s10r*yai) + float32(s9r*ybi))
			f[k1], f[k1+1] = s5r-s6r, s5i-s6i
			f[k4], f[k4+1] = s5r+s6r, s5i+s6i
			s11r := s0r + (float32(s7r*ybr) + float32(s8r*yar))
			s11i := s0i + (float32(s7i*ybr) + float32(s8i*yar))
			s12r := float32(s9i*yai) - float32(s10i*ybi)
			s12i := float32(s10r*ybi) - float32(s9r*yai)
			f[k2], f[k2+1] = s11r+s12r, s11i+s12i
			f[k3], f[k3+1] = s11r-s12r, s11i-s12i
		}
	}
}

// imdct is clt_mdct_backward_c: the inverse MDCT of the coefficients
// in[0], in[stride], … into out, windowed for TDAC.
func imdct(in []float32, out []float32, shift, stride int) {
	n := 1920
	trig := 0
	for range shift {
		n >>= 1
		trig += n
	}
	t := mdctTwiddles960[trig:]
	n2, n4 := n>>1, n>>2
	st := &fftStates[shift]
	yp := out[overlap>>1:]
	x1i, x2i := 0, stride*(n2-1)
	for i := range n4 {
		rev := int(st.bitrev[i])
		x1, x2 := in[x1i], in[x2i]
		yr := float32(x2*t[i]) + float32(x1*t[n4+i])
		yi := float32(x1*t[i]) - float32(x2*t[n4+i])
		yp[2*rev+1] = yr
		yp[2*rev] = yi
		x1i += 2 * stride
		x2i -= 2 * stride
	}
	fft(st, yp[:n2])
	p0, p1 := 0, n2-2
	for i := range (n4 + 1) >> 1 {
		re, im := yp[p0+1], yp[p0]
		t0, t1 := t[i], t[n4+i]
		yr := float32(re*t0) + float32(im*t1)
		yi := float32(re*t1) - float32(im*t0)
		re, im = yp[p1+1], yp[p1]
		yp[p0] = yr
		yp[p1+1] = yi
		t0, t1 = t[n4-i-1], t[n2-i-1]
		yr = float32(re*t0) + float32(im*t1)
		yi = float32(re*t1) - float32(im*t0)
		yp[p1] = yr
		yp[p0+1] = yi
		p0 += 2
		p1 -= 2
	}
	xp1, yp1 := overlap-1, 0
	for i := range overlap / 2 {
		x1, x2 := out[xp1], out[yp1]
		w1, w2 := window120[i], window120[overlap-1-i]
		out[yp1] = float32(x2*w2) - float32(x1*w1)
		out[xp1] = float32(x2*w1) + float32(x1*w2)
		yp1++
		xp1--
	}
}
