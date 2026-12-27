package vorbis

import (
	"math"
	"sync"

	"github.com/samyfodil/avrid/kern"
)

// imdct is the half-length inverse MDCT av_tx gives vorbisdec.c for n
// coefficients and a scale of -1 on an x86-64 CPU with AVX2 and FMA3:
// mdct_inv_float_avx2 around fft16_asm_float_fma3 (n = 32),
// fft32_asm_float_fma3 (n = 64) or fft_sr_asm_float_avx2 (n of 128 and
// up). It computes in their order and rounding, fusing where they fuse,
// so its output is the same on every CPU.
type imdct struct {
	n   int
	exp []float32 // n/2 twiddles, re and im
	pos []int32   // where each pre-twiddled value goes in buf
	buf []float32 // the FFT's n/2 values, re and im
}

func newIMDCT(n int) *imdct {
	t := &imdct{n: n, exp: make([]float32, n), pos: make([]int32, n/2), buf: make([]float32, n)}
	// ff_tx_mdct_gen_exp: a negative scale turns the angles by π/2.
	m := n / 2
	theta := float64(m) + 1.0/8
	for i := range m {
		a := math.Pi / 2 * (float64(i) + theta) / float64(m)
		t.exp[2*i], t.exp[2*i+1] = float32(math.Cos(a)), float32(math.Sin(a))
	}
	// The FFT computes the inverse transform of x as the forward one of
	// y[k] = x[-k], so x[k] goes where y[-k] does.
	at := make([]int32, m)
	splitRadixOrder(at, 0, m, 0, 1, m)
	for k := range m {
		t.pos[k] = at[(m-k)%m]
	}
	return t
}

// splitRadixOrder lays out the l values y[a+d·j mod m] of a sub-transform
// from p on as fft reads them: the half of even j, then the quarters of
// j = 4i+1 and j = 4i-1, down to the 16- and 8-point leaves, which take
// theirs in order.
func splitRadixOrder(at []int32, p, l, a, d, m int) {
	if l <= 16 {
		for j := range l {
			at[((a+d*j)%m+m)%m] = int32(p + j)
		}
		return
	}
	splitRadixOrder(at, p, l/2, a, 2*d, m)
	splitRadixOrder(at, p+l/2, l/4, a+d, 4*d, m)
	splitRadixOrder(at, p+3*l/4, l/4, a-d, 4*d, m)
}

// transform takes the n coefficients in to the n samples out.
func (t *imdct) transform(out, in []float32) {
	n, m := t.n, t.n/2
	in, out = in[:n], out[:n]
	exp, buf := t.exp[:n], t.buf[:n]
	// mdct_inv_float_avx2's pre-rotation, stride 4.
	for k := range m {
		a, b := in[n-1-2*k], in[2*k]
		c, s := exp[2*k], exp[2*k+1]
		p := 2 * int(t.pos[k])
		buf[p] = kern.FMA32(a, c, -float32(b*s))
		buf[p+1] = kern.FMA32(a, s, float32(b*c))
	}
	fft(buf, m)
	for i := range m {
		c, s := exp[2*i], exp[2*i+1]
		out[2*i] = kern.FMA32(s, buf[2*i+1], -float32(c*buf[2*i]))
		j := m - 1 - i
		out[2*i+1] = kern.FMA32(exp[2*j+1], buf[2*j], float32(exp[2*j]*buf[2*j+1]))
	}
}

// fft is the split-radix forward FFT of the l complex values in d (re,
// im), in splitRadixOrder, leaving them in natural order.
func fft(d []float32, l int) {
	switch l {
	case 16:
		fft16(d[:32])
		return
	case 8:
		fft8(d[:16])
		return
	}
	fft(d[:l], l/2)
	fft(d[l:l+l/2], l/4)
	fft(d[l+l/2:2*l], l/4)
	combine(d[:2*l], l)
}

// combine is SPLIT_RADIX_COMBINE: the half's X[k] and X[k+l/4] with the
// quarters' Z1[k] and Z3[k], times e^∓2πik/l from tab_l.
func combine(d []float32, l int) {
	q := l / 4
	tab := cosTable(l)
	for k := range q {
		c, s := tab[k], tab[q-k]
		u0, u1, z1, z3 := 2*k, 2*(k+q), 2*(k+2*q), 2*(k+3*q)
		z1r, z1i, z3r, z3i := d[z1], d[z1+1], d[z3], d[z3+1]
		wr := kern.FMA32(z1r, c, float32(z1i*s))
		wi := kern.FMA32(z1i, c, -float32(z1r*s))
		jr := kern.FMA32(z3r, c, -float32(z3i*s))
		ji := kern.FMA32(z3i, c, float32(z3r*s))
		tr, ti := wr+jr, wi+ji
		rr, ri := wi-ji, -(wr - jr)
		a, b := d[u0], d[u0+1]
		d[u0], d[u0+1] = a+tr, b+ti
		d[z1], d[z1+1] = a-tr, b-ti
		a, b = d[u1], d[u1+1]
		d[u1], d[u1+1] = a+rr, b+ri
		d[z3], d[z3+1] = a-rr, b-ri
	}
}

var cosTables [12]struct {
	once sync.Once
	t    []float32
}

// cosTable is ff_tx_tab_l: cos(2πi/l) for i up to l/4, then 0.
func cosTable(l int) []float32 {
	b := 0
	for 1<<b < l {
		b++
	}
	t := &cosTables[b]
	t.once.Do(func() {
		t.t = make([]float32, l/4+1)
		f := 2 * math.Pi / float64(l)
		for i := range l / 4 {
			t.t[i] = float32(math.Cos(float64(i) * f))
		}
	})
	return t.t
}

const sqrt1_2 = float32(0.707106781186547524401)

// fft8 is the FFT8 macro's 8-point transform of d, in order.
func fft8(d []float32) {
	d = d[:16]
	p0r, p0i, m0r, m0i := d[0]+d[8], d[1]+d[9], d[0]-d[8], d[1]-d[9]
	p2r, p2i, m2r, m2i := d[4]+d[12], d[5]+d[13], d[4]-d[12], d[5]-d[13]
	p1r, p1i, m1r, m1i := d[2]+d[10], d[3]+d[11], d[2]-d[10], d[3]-d[11]
	p7r, p7i, m7r, m7i := d[14]+d[6], d[15]+d[7], d[14]-d[6], d[15]-d[7]

	ar, ai := p0r+p2r, p0i+p2i
	br, bi := p7r+p1r, p1i+p7i
	cr, ci := p0r-p2r, p0i-p2i
	er, ei := p1i-p7i, p7r-p1r

	r7r, r7i := float32(m7r*sqrt1_2), float32(m7i*sqrt1_2)
	r1r, r1i := float32(m1r*sqrt1_2), float32(m1i*sqrt1_2)
	a1 := r7i - r7r
	b1 := r1r + r1i
	c1 := -r7r - r7i
	d1 := r1r - r1i
	e0, e1 := m0r+m2i, m0i-m2r
	e2, e3 := m0r-m2i, m0i+m2r
	f0, f1 := a1-b1, c1+d1
	f2, f3 := d1-c1, b1+a1

	d[0], d[1] = ar+br, ai+bi
	d[8], d[9] = ar-br, ai-bi
	d[4], d[5] = cr+er, ci+ei
	d[12], d[13] = cr-er, ci-ei
	d[2], d[3] = e0-f0, e1-f1
	d[10], d[11] = e0+f0, e1+f1
	d[6], d[7] = e2-f2, e3-f3
	d[14], d[15] = e2+f2, e3+f3
}

// cos16_1 and cos16_3 are tx_float.asm's COS16_1 and COS16_3, floats.
const (
	cos16_1 = float32(0.92387950420379638671875)
	cos16_3 = float32(0.3826834261417388916015625)
)

// fft16 is the FFT16 macro's 16-point transform of d, in order, as its
// FMA3 build computes it: FFT8_AVX on the even values, FFT4 on the odd,
// and their combination with fused multiply-adds.
func fft16(d []float32) {
	d = d[:32]
	y := func(i int) (float32, float32) { return d[2*i], d[2*i+1] }
	sum := func(i, j int) (pr, pi, mr, mi float32) {
		ar, ai := y(i)
		br, bi := y(j)
		return ar + br, ai + bi, ar - br, ai - bi
	}
	p0r, p0i, m0r, m0i := sum(0, 8)
	p4r, p4i, m4r, m4i := sum(4, 12)
	p2r, p2i, m2r, m2i := sum(2, 10)
	p14r, p14i, m14r, m14i := sum(14, 6)
	q1r, q1i, n1r, n1i := sum(1, 9)
	q5r, q5i, n5r, n5i := sum(5, 13)
	q15r, q15i, n15r, n15i := sum(15, 7)
	q3r, q3i, n3r, n3i := sum(3, 11)

	// X0, X4, X8, X12. The odd half's imaginary sums gain a +0, which
	// makes a -0 +0, from the zero lanes FFT16 adds in.
	par, pai := p0r+p4r, p0i+p4i
	pbr, pbi := p2r+p14r, p2i+p14i
	qar, qai := q1r+q5r, q1i+q5i+0
	qbr, qbi := q15r+q3r, q15i+q3i+0
	e0r, e0i := pbr+par, pbi+pai
	e4r, e4i := par-pbr, pai-pbi
	o0r, o0i := qar+qbr, qai+qbi
	o4r, o4i := qai-qbi, qbr-qar

	// X2, X6, X10, X14.
	e2r, e2i := (p2i-p14i)+(p0r-p4r), (p0i-p4i)-(p2r-p14r)
	e6r, e6i := (p0r-p4r)-(p2i-p14i), (p0i-p4i)+(p2r-p14r)
	d1r, d1i := q1r-q5r, q1i-q5i
	d2r, d2i := q15r-q3r, q15i-q3i
	u1 := float32((d1r + d1i) * sqrt1_2)
	u2 := float32((d2r - d2i) * sqrt1_2)
	u3 := float32((d1i - d1r) * sqrt1_2)
	u4 := float32((d2i + d2r) * sqrt1_2)
	o2r, o2i := u1+u2, u3+u4
	o6r, o6i := u3-u4, u2-u1

	// X1, X5, X9, X13 and X3, X7, X11, X15.
	a14, a2 := float32((m14r-m14i)*sqrt1_2), float32((m2r+m2i)*sqrt1_2)
	b14, b2 := float32((m14r+m14i)*sqrt1_2), float32((m2r-m2i)*sqrt1_2)
	w, v := a14+a2, b14-b2
	w3, v3 := b14+b2, a14-a2
	e1r, em := m0r+m4i, -(m4r - m0i)
	e3r, e3i := m0r-m4i, m4r+m0i
	e1, e5 := [2]float32{e1r + w, em + v}, [2]float32{e1r - w, em - v}
	e3, e7 := [2]float32{e3r - w3, e3i + v3}, [2]float32{e3r + w3, e3i - v3}

	g1, h1 := n1r+n5i, n1i-n5r
	g2, h2 := n15r+n3i, n15i-n3r
	G1 := kern.FMA32(h1, cos16_3, float32(g1*cos16_1))
	G2 := kern.FMA32(h2, -cos16_3, float32(g2*cos16_1))
	F1 := kern.FMA32(g1, -cos16_3, float32(h1*cos16_1))
	F2 := kern.FMA32(g2, -cos16_3, -float32(h2*cos16_1))
	o1, o5 := [2]float32{G1 + G2, F1 - F2}, [2]float32{F2 + F1, G2 - G1}

	g3, h3 := n1r-n5i, n1i+n5r
	g4, h4 := n15r-n3i, n15i+n3r
	H1 := kern.FMA32(h3, cos16_1, float32(g3*cos16_3))
	H2 := kern.FMA32(h4, -cos16_1, float32(g4*cos16_3))
	K1 := kern.FMA32(g3, -cos16_1, float32(h3*cos16_3))
	K2 := kern.FMA32(g4, -cos16_1, -float32(h4*cos16_3))
	o3, o7 := [2]float32{H1 + H2, K1 - K2}, [2]float32{K2 + K1, H2 - H1}

	put := func(k int, er, ei, or, oi float32) {
		d[2*k], d[2*k+1] = er+or, ei+oi
		d[2*k+16], d[2*k+17] = er-or, ei-oi
	}
	put(0, e0r, e0i, o0r, o0i)
	put(4, e4r, e4i, o4r, o4i)
	put(2, e2r, e2i, o2r, o2i)
	put(6, e6r, e6i, o6r, o6i)
	put(1, e1[0], e1[1], o1[0], o1[1])
	put(5, e5[0], e5[1], o5[0], o5[1])
	put(3, e3[0], e3[1], o3[0], o3[1])
	put(7, e7[0], e7[1], o7[0], o7[1])
}
