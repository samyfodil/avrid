package aac

import "math"

// The SBRDSPContext functions ff_sbrdsp_init_x86 picks on a CPU with SSE3,
// in their lanes' operation order: products are rounded before they are
// added.

// sumSquare is ff_sbr_sum_square_sse: the energy of n complex values, n
// even, summed in two 4-lane accumulators.
func sumSquare(x [][2]float32, n int) float32 {
	var a, b [4]float32
	x = x[:n]
	i := 0
	for ; i+8 <= n; i += 8 {
		for l := 0; l < 4; l++ {
			p, q := x[i+l>>1][l&1], x[i+2+l>>1][l&1]
			a[l] += float32(p * p)
			b[l] += float32(q * q)
		}
		for l := 0; l < 4; l++ {
			p, q := x[i+4+l>>1][l&1], x[i+6+l>>1][l&1]
			a[l] += float32(p * p)
			b[l] += float32(q * q)
		}
	}
	for ; i < n; i += 2 {
		for l := 0; l < 4; l++ {
			p := x[i+l>>1][l&1]
			a[l] += float32(p * p)
		}
	}
	for l := range a {
		a[l] += b[l]
	}
	return (a[1] + a[3]) + (a[0] + a[2])
}

// sum64x5 is ff_sbr_sum64x5_sse.
func sum64x5(z []float32) {
	z = z[:320]
	for k := 0; k < 64; k++ {
		z[k] = ((z[k] + z[k+128]) + z[k+256]) + (z[k+64] + z[k+192])
	}
}

func negf(x float32) float32 { return math.Float32frombits(math.Float32bits(x) ^ 1<<31) }

// qmfPreShuffle is sbr_qmf_pre_shuffle.
func qmfPreShuffle(z []float32) {
	z = z[:128]
	z[64], z[65] = z[0], z[1]
	for k := 1; k < 31; k += 2 {
		z[64+2*k] = negf(z[64-k])
		z[64+2*k+1] = z[k+1]
		z[64+2*k+2] = negf(z[63-k])
		z[64+2*k+3] = z[k+2]
	}
	z[64+2*31] = negf(z[64-31])
	z[64+2*31+1] = z[31+1]
}

// qmfPostShuffle is sbr_qmf_post_shuffle.
func qmfPostShuffle(w *[32][2]float32, z []float32) {
	z = z[:64]
	for k := 0; k < 32; k += 2 {
		w[k][0] = negf(z[63-k])
		w[k][1] = z[k]
		w[k+1][0] = negf(z[62-k])
		w[k+1][1] = z[k+1]
	}
}

// qmfDeintNeg is sbr_qmf_deint_neg.
func qmfDeintNeg(v, src []float32) {
	v, src = v[:64], src[:64]
	for i := 0; i < 32; i++ {
		v[i] = src[63-2*i]
		v[63-i] = negf(src[63-2*i-1])
	}
}

// qmfDeintBfly is sbr_qmf_deint_bfly.
func qmfDeintBfly(v, src0, src1 []float32) {
	v, src0, src1 = v[:128], src0[:64], src1[:64]
	for i := 0; i < 64; i++ {
		v[i] = src0[i] - src1[63-i]
		v[127-i] = src0[i] + src1[63-i]
	}
}

// negOdd64 is sbr_neg_odd_64.
func negOdd64(x []float32) {
	x = x[:64]
	for i := 1; i < 64; i += 2 {
		x[i] = negf(x[i])
	}
}

// autocorrelate is ff_sbr_autocorrelate_sse3: phi[2-lag] of x[0..39] in
// lanes of x[i][0]*y[0], x[i][1]*y[1], x[i][0]*y[1], x[i][1]*y[0], each
// summed on its own from i = 1, the edges added last.
func autocorrelate(x *[40][2]float32, phi *[3][2][2]float32) {
	lanes := func(a, b [2]float32) [4]float32 {
		return [4]float32{float32(a[0] * b[0]), float32(a[1] * b[1]), float32(a[0] * b[1]), float32(a[1] * b[0])}
	}
	add := func(s *[4]float32, p [4]float32) {
		for l := range s {
			s[l] += p[l]
		}
	}
	first := lanes(x[0], x[1])
	sq0 := lanes(x[0], x[0])
	s2 := lanes(x[0], x[2])
	s1 := lanes(x[1], x[2])
	add(&s2, lanes(x[1], x[3]))
	s0 := lanes(x[1], x[1])
	for i := 2; i <= 37; i++ {
		add(&s1, lanes(x[i], x[i+1]))
		add(&s2, lanes(x[i], x[i+2]))
		add(&s0, lanes(x[i], x[i]))
	}
	last := lanes(x[38], x[39])
	sq38 := lanes(x[38], x[38])
	var e1, e0 [4]float32
	for l := range e1 {
		e1[l] = last[l] + s1[l]
		e0[l] = sq38[l] + s0[l]
		s1[l] += first[l]
		s0[l] += sq0[l]
	}
	phi[0][0][0] = e1[0] + e1[1]
	phi[0][0][1] = e1[2] + negf(e1[3])
	phi[0][1][0] = s2[0] + s2[1]
	phi[0][1][1] = s2[2] + negf(s2[3])
	phi[1][1][0] = s1[0] + s1[1]
	phi[1][1][1] = s1[2] + negf(s1[3])
	phi[2][1][0] = s0[0] + s0[1]
	phi[1][0][0] = e0[0] + e0[1]
}

// hfGen is ff_sbr_hf_gen_sse: X_high[i+2] from X_low[i..i+2] for start <=
// i < end.
func hfGen(xHigh, xLow *[40][2]float32, alpha0, alpha1 [2]float32, bw float32, start, end int) {
	al0 := float32(float32(alpha1[0]*bw) * bw)
	al1 := float32(float32(alpha1[1]*bw) * bw)
	al2 := float32(alpha0[0] * bw)
	al3 := float32(alpha0[1] * bw)
	for i := start; i < end; i++ {
		a, b, c := xLow[i], xLow[i+1], xLow[i+2]
		re := (float32(b[1]*-al3) + float32(a[1]*-al1)) + c[0]
		im := (float32(b[0]*al3) + float32(a[0]*al1)) + c[1]
		xHigh[i+2][0] = re + (float32(a[0]*al0) + float32(b[0]*al2))
		xHigh[i+2][1] = im + (float32(a[1]*al0) + float32(b[1]*al2))
	}
}

// hfGFilt is ff_sbr_hf_g_filt_sse.
func hfGFilt(y [][2]float32, xHigh *[64][40][2]float32, kx int, g []float32, mMax, ixh int) {
	for m := 0; m < mMax; m++ {
		x := xHigh[kx+m][ixh]
		y[m][0] = float32(x[0] * g[m])
		y[m][1] = float32(x[1] * g[m])
	}
}

// hfApplyNoise is ff_sbr_hf_apply_noise_[0123]_sse2: a sinusoid where
// s_m's bits are not zero, noise where they are, summed with the other's
// zero before it is added to y.
func hfApplyNoise(y [][2]float32, sm, qf []float32, noise, kx, mMax, phase int) {
	var phi [2][2]float32
	switch phase {
	case 0:
		phi = [2][2]float32{{1, 0}, {1, 0}}
	case 2:
		phi = [2][2]float32{{-1, 0}, {-1, 0}}
	default:
		s := float32(1 - 2*(kx&1))
		if phase == 3 {
			s = -s
		}
		phi = [2][2]float32{{0, s}, {0, -s}}
	}
	for m := 0; m < mMax; m++ {
		noise = (noise + 1) & 0x1ff
		p := &phi[m&1]
		t0, t1 := float32(sm[m]*p[0]), float32(sm[m]*p[1])
		var n0, n1 float32
		if math.Float32bits(sm[m]) == 0 {
			n0, n1 = float32(qf[m]*sbrNoiseTable[noise][0]), float32(qf[m]*sbrNoiseTable[noise][1])
		}
		y[m][0] += t0 + n0
		y[m][1] += t1 + n1
	}
}
