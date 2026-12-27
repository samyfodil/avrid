package kern

// VP9Idct adds the inverse DCT of coef, the n×n dequantized coefficients
// of an 8-bit block in raster order, n 4 or 8, to the n×n samples at
// dst[o:], rows stride apart, as vpx_idct4x4_16_add_c and
// vpx_idct8x8_64_add_c do: rows, then columns, each rounded by 4 bits (4×4)
// or 5 (8×8) and added to the samples clamped to bytes. Where those cast to
// 16 bits, coefficients and rounded products here saturate and sums wrap,
// which agrees with them on every block a valid stream has.
func VP9Idct(dst []byte, o, stride int, coef []int32, n int) {
	if n != 4 && n != 8 || len(coef) < n*n || stride < n || o < 0 || o+(n-1)*stride+n > len(dst) {
		panic("kern: VP9Idct arguments")
	}
	switch {
	case !vp9IdctAsm():
		vp9IdctRef(dst[o:], stride, coef, n)
	case n == 4:
		vp9Idct4(&dst[o], stride, &coef[0])
	default:
		vp9Idct8(&dst[o], stride, &coef[0])
	}
}

// The cosines of libvpx's txfm_common.h, cospi_k_64, in 14 bits.
const (
	vp9C4  = 16069
	vp9C8  = 15137
	vp9C12 = 13623
	vp9C16 = 11585
	vp9C20 = 9102
	vp9C24 = 6270
	vp9C28 = 3196
)

func wrap16(x int32) int32 { return int32(int16(x)) }

// mul14 is a·ca + b·cb rounded by 14 bits, dct_const_round_shift,
// saturated to 16 bits.
func mul14(a, ca, b, cb int32) int32 { return int32(sat16((a*ca + b*cb + 1<<13) >> 14)) }

// vp9Idct4Ref is idct4_c on x[0:4].
func vp9Idct4Ref(x *[8]int32) {
	s0 := mul14(x[0], vp9C16, x[2], vp9C16)
	s1 := mul14(x[0], vp9C16, x[2], -vp9C16)
	s2 := mul14(x[1], vp9C24, x[3], -vp9C8)
	s3 := mul14(x[1], vp9C8, x[3], vp9C24)
	x[0], x[1], x[2], x[3] = wrap16(s0+s3), wrap16(s1+s2), wrap16(s1-s2), wrap16(s0-s3)
}

// vp9Idct8Ref is idct8_c on x.
func vp9Idct8Ref(x *[8]int32) {
	s4 := mul14(x[1], vp9C28, x[7], -vp9C4)
	s7 := mul14(x[1], vp9C4, x[7], vp9C28)
	s5 := mul14(x[5], vp9C12, x[3], -vp9C20)
	s6 := mul14(x[5], vp9C20, x[3], vp9C12)
	e0 := mul14(x[0], vp9C16, x[4], vp9C16)
	e1 := mul14(x[0], vp9C16, x[4], -vp9C16)
	e2 := mul14(x[2], vp9C24, x[6], -vp9C8)
	e3 := mul14(x[2], vp9C8, x[6], vp9C24)
	t4, t5 := wrap16(s4+s5), wrap16(s4-s5)
	t6, t7 := wrap16(s7-s6), wrap16(s6+s7)
	f0, f1 := wrap16(e0+e3), wrap16(e1+e2)
	f2, f3 := wrap16(e1-e2), wrap16(e0-e3)
	u5 := mul14(t6, vp9C16, t5, -vp9C16)
	u6 := mul14(t5, vp9C16, t6, vp9C16)
	x[0], x[1], x[2], x[3] = wrap16(f0+t7), wrap16(f1+u6), wrap16(f2+u5), wrap16(f3+t4)
	x[4], x[5], x[6], x[7] = wrap16(f3-t4), wrap16(f2-u5), wrap16(f1-u6), wrap16(f0-t7)
}

func vp9IdctRef(dst []byte, stride int, coef []int32, n int) {
	shift := uint(4)
	if n == 8 {
		shift = 5
	}
	var m [8][8]int32
	for i := range n {
		var x [8]int32
		for j := range n {
			x[j] = int32(sat16(coef[i*n+j]))
		}
		if n == 8 {
			vp9Idct8Ref(&x)
		} else {
			vp9Idct4Ref(&x)
		}
		for j := range n {
			m[j][i] = x[j]
		}
	}
	for i := range n {
		x := m[i]
		if n == 8 {
			vp9Idct8Ref(&x)
		} else {
			vp9Idct4Ref(&x)
		}
		for j := range n {
			p := &dst[j*stride+i]
			*p = byte(min(max(int32(*p)+(x[j]+1<<(shift-1))>>shift, 0), 255))
		}
	}
}
