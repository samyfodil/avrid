package aac

import "github.com/samyfodil/avrid/kern"

// The float_dsp functions FFmpeg's x86 build picks on a CPU with AVX2 and
// FMA3 (ff_float_dsp_init_x86): products are rounded before they are
// added, except where the FMA3 kernels fuse them.

// vectorFmul is vector_fmul: dst[i] = a[i]*b[i].
func vectorFmul(dst, a, b []float32) {
	b = b[:len(dst)]
	a = a[:len(dst)]
	for i := range dst {
		dst[i] = a[i] * b[i]
	}
}

// vectorFmulScalar is vector_fmul_scalar: dst[i] = src[i]*m.
func vectorFmulScalar(dst, src []float32, m float32) {
	src = src[:len(dst)]
	for i := range dst {
		dst[i] = src[i] * m
	}
}

// vectorFmacScalar is ff_vector_fmac_scalar_fma3: dst[i] += src[i]*m,
// fused.
func vectorFmacScalar(dst, src []float32, m float32) {
	src = src[:len(dst)]
	for i := range dst {
		dst[i] = kern.FMA32(src[i], m, dst[i])
	}
}

// vectorFmulAdd is ff_vector_fmul_add_fma3: dst[i] = a[i]*b[i] + c[i],
// fused.
func vectorFmulAdd(dst, a, b, c []float32) {
	a, b, c = a[:len(dst)], b[:len(dst)], c[:len(dst)]
	for i := range dst {
		dst[i] = kern.FMA32(a[i], b[i], c[i])
	}
}

// vectorFmulReverse is vector_fmul_reverse: dst[i] = a[i]*b[n-1-i].
func vectorFmulReverse(dst, a, b []float32) {
	n := len(dst)
	a, b = a[:n], b[:n]
	for i := range dst {
		dst[i] = a[i] * b[n-1-i]
	}
}

// vectorFmulWindow is vector_fmul_window: the overlap of src0 and the
// reversed src1 through win, 2n samples into dst.
func vectorFmulWindow(dst, src0, src1, win []float32, n int) {
	dst, src0, src1, win = dst[:2*n], src0[:n], src1[:n], win[:2*n]
	for i := 0; i < n; i++ {
		j := 2*n - 1 - i
		s0, s1 := src0[i], src1[n-1-i]
		wi, wj := win[i], win[j]
		dst[i] = float32(s0*wj) - float32(s1*wi)
		dst[j] = float32(s0*wi) + float32(s1*wj)
	}
}

// butterflies is butterflies_float: a, b = a+b, a-b.
func butterflies(a, b []float32) {
	b = b[:len(a)]
	for i := range a {
		x, y := a[i], b[i]
		a[i], b[i] = x+y, x-y
	}
}

// scalarProduct is ff_scalarproduct_float_fma3, n a multiple of 4: fused
// sums in four, two or one 8-lane accumulators by the length's high
// bits, folded in to 4 lanes, then 4-lane sums of products rounded on
// their own, then the lanes added as the kernel adds them.
func scalarProduct(a, b []float32, n int) float32 {
	var acc [4][8]float32
	i := 0
	bytes := n * 4
	fold8 := func() {
		for k := 0; k < 8; k++ {
			acc[0][k] += acc[1][k]
		}
	}
	tail := func() float32 {
		var x [4]float32
		for k := 0; k < 4; k++ {
			x[k] = acc[0][k] + acc[0][k+4]
		}
		for ; i < n; i += 4 {
			for k := 0; k < 4; k++ {
				x[k] += float32(a[i+k] * b[i+k])
			}
		}
		lo, hi := x[0]+x[2], x[1]+x[3]
		return lo + hi
	}
	loop := func(lanes, end int) {
		for ; i < end; i += lanes * 8 {
			for l := 0; l < lanes; l++ {
				for k := 0; k < 8; k++ {
					p := i + l*8 + k
					acc[l][k] = kern.FMA32(a[p], b[p], acc[l][k])
				}
			}
		}
	}
	switch {
	case bytes < 32:
		var x [4]float32
		for ; i < n; i += 4 {
			for k := 0; k < 4; k++ {
				x[k] += float32(a[i+k] * b[i+k])
			}
		}
		return (x[0] + x[2]) + (x[1] + x[3])
	case bytes < 64:
		loop(1, n&^7)
		return tail()
	case bytes < 128:
		loop(2, n&^15)
		fold8()
		if n&15 >= 8 {
			loop(1, n&^7)
		}
		return tail()
	}
	loop(4, n&^31)
	for k := 0; k < 8; k++ {
		acc[0][k] += acc[2][k]
		acc[1][k] += acc[3][k]
	}
	if r := n & 31; r >= 16 {
		loop(2, n&^15)
		fold8()
	} else {
		fold8()
	}
	if n&15 >= 8 {
		loop(1, n&^7)
	}
	return tail()
}
