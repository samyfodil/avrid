package opus

import "math"

// innerProd is celt_inner_prod_sse: four lanes summed in steps of four,
// then folded as the SSE code folds them, then the tail.
func innerProd(x, y []float32, n int) float32 {
	var s0, s1, s2, s3 float32
	i := 0
	for ; i < n-3; i += 4 {
		s0 += float32(x[i] * y[i])
		s1 += float32(x[i+1] * y[i+1])
		s2 += float32(x[i+2] * y[i+2])
		s3 += float32(x[i+3] * y[i+3])
	}
	xy := (s0 + s2) + (s1 + s3)
	for ; i < n; i++ {
		xy += float32(x[i] * y[i])
	}
	return xy
}

// dualInnerProd is dual_inner_prod_sse: x·y1 and x·y2.
func dualInnerProd(x, y1, y2 []float32, n int) (float32, float32) {
	var a0, a1, a2, a3, b0, b1, b2, b3 float32
	i := 0
	for ; i < n-3; i += 4 {
		a0 += float32(x[i] * y1[i])
		a1 += float32(x[i+1] * y1[i+1])
		a2 += float32(x[i+2] * y1[i+2])
		a3 += float32(x[i+3] * y1[i+3])
		b0 += float32(x[i] * y2[i])
		b1 += float32(x[i+1] * y2[i+1])
		b2 += float32(x[i+2] * y2[i+2])
		b3 += float32(x[i+3] * y2[i+3])
	}
	xy1 := (a0 + a2) + (a1 + a3)
	xy2 := (b0 + b2) + (b1 + b3)
	for ; i < n; i++ {
		xy1 += float32(x[i] * y1[i])
		xy2 += float32(x[i] * y2[i])
	}
	return xy1, xy2
}

// xcorrKernel is xcorr_kernel_sse: sum[k] += Σ x[j]·y[j+k] for k < 4,
// in the SSE code's two accumulators.
func xcorrKernel(x, y []float32, sum *[4]float32, n int) {
	a := *sum
	var b [4]float32
	j := 0
	for ; j < n-3; j += 4 {
		for k := range 4 {
			a[k] += float32(x[j] * y[j+k])
		}
		for k := range 4 {
			b[k] += float32(x[j+1] * y[j+1+k])
		}
		for k := range 4 {
			a[k] += float32(x[j+2] * y[j+2+k])
		}
		for k := range 4 {
			b[k] += float32(x[j+3] * y[j+3+k])
		}
	}
	if j < n {
		for k := range 4 {
			a[k] += float32(x[j] * y[j+k])
		}
		if j++; j < n {
			for k := range 4 {
				b[k] += float32(x[j] * y[j+k])
			}
			if j++; j < n {
				for k := range 4 {
					a[k] += float32(x[j] * y[j+k])
				}
			}
		}
	}
	for k := range 4 {
		sum[k] = a[k] + b[k]
	}
}

// sqrtf is celt_sqrt: sqrt in double of a float, rounded to float.
func sqrtf(x float32) float32 { return float32(math.Sqrt(float64(x))) }

// rsqrt is celt_rsqrt (celt_rsqrt_norm in the float build).
func rsqrt(x float32) float32 { return 1 / sqrtf(x) }

// expRotation1 is exp_rotation1.
func expRotation1(x []float32, n, stride int, c, s float32) {
	ms := -s
	for i := 0; i < n-stride; i++ {
		x1, x2 := x[i], x[i+stride]
		x[i+stride] = float32(c*x2) + float32(s*x1)
		x[i] = float32(c*x1) + float32(ms*x2)
	}
	for i := n - 2*stride - 1; i >= 0; i-- {
		x1, x2 := x[i], x[i+stride]
		x[i+stride] = float32(c*x2) + float32(s*x1)
		x[i] = float32(c*x1) + float32(ms*x2)
	}
}

// expRotation is exp_rotation, the spreading rotation, here undone
// (dir < 0) as a decoder does.
func expRotation(x []float32, n, dir, stride, k, spread int) {
	if 2*k >= n || spread == spreadNone {
		return
	}
	factor := spreadFactor[spread-1]
	gain := float32(n) / float32(n+factor*k)
	theta := float32(.5 * float32(gain*gain))
	c := cosNorm(theta)
	s := cosNorm(1 - theta)
	stride2 := 0
	if n >= 8*stride {
		stride2 = 1
		for (stride2*stride2+stride2)*stride+(stride>>2) < n {
			stride2++
		}
	}
	n = udiv(n, stride)
	for i := range stride {
		b := x[i*n : i*n+n]
		if dir < 0 {
			if stride2 != 0 {
				expRotation1(b, n, stride2, s, c)
			}
			expRotation1(b, n, 1, c, s)
		} else {
			expRotation1(b, n, 1, c, -s)
			if stride2 != 0 {
				expRotation1(b, n, stride2, s, -c)
			}
		}
	}
}

// cosNorm is celt_cos_norm in the float build: cos((.5f*PI)*x), with
// the product rounded to float and the cosine taken in double.
func cosNorm(x float32) float32 {
	const halfPi = float32(.5) * float32(3.141592653)
	return float32(glibcCos(float64(float32(halfPi * x))))
}

// algUnquant is alg_unquant: k pulses of PVQ over x's n values, scaled
// to gain, returning the collapse mask of its b blocks.
func algUnquant(x []float32, n, k, spread, b int, rd *rangeDecoder, gain float32, iy []int) uint {
	iy = iy[:n]
	ryy := decodePulses(iy, n, k, rd)
	g := float32(rsqrt(ryy) * gain)
	for i := range n {
		x[i] = float32(g * float32(iy[i]))
	}
	expRotation(x, n, -1, b, k, spread)
	if b <= 1 {
		return 1
	}
	n0 := udiv(n, b)
	var mask uint
	for i := range b {
		t := 0
		for j := range n0 {
			t |= iy[i*n0+j]
		}
		if t != 0 {
			mask |= 1 << i
		}
	}
	return mask
}

// renormalise is renormalise_vector.
func renormalise(x []float32, n int, gain float32) {
	e := 1e-15 + innerProd(x, x, n)
	g := float32(rsqrt(e) * gain)
	for i := range n {
		x[i] = float32(g * x[i])
	}
}
