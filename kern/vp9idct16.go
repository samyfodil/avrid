package kern

// VP9Idct16 is VP9Idct on samples of bd bits, as
// vpx_highbd_idct4x4_16_add_c and vpx_highbd_idct8x8_64_add_c compute it:
// 64-bit products rounded to 32 bits, sums that wrap at 32 bits and the
// sums clamped to the samples, without their check for coefficients of
// 2^25 or more, which no valid stream has.
func VP9Idct16(dst []uint16, o, stride int, coef []int32, n, bd int) {
	if n != 4 && n != 8 || len(coef) < n*n || stride < n || o < 0 || o+(n-1)*stride+n > len(dst) || bd < 8 || bd > 16 {
		panic("kern: VP9Idct16 arguments")
	}
	top := 1<<bd - 1
	switch {
	case !vp9IdctAsm():
		vp9IdctHiRef(dst[o:], stride, coef, n, top)
	case n == 4:
		vp9IdctHi4(&dst[o], stride, &coef[0], top)
	default:
		vp9IdctHi8(&dst[o], stride, &coef[0], top)
	}
}

// mul14w is a·ca + b·cb rounded by 14 bits, highbd_dct_const_round_shift,
// cut to 32 bits.
func mul14w(a int32, ca int64, b int32, cb int64) int32 {
	return int32((int64(a)*ca + int64(b)*cb + 1<<13) >> 14)
}

// vp9IdctHi4Ref is vpx_highbd_idct4_c on x[0:4].
func vp9IdctHi4Ref(x *[8]int32) {
	s0 := mul14w(x[0], vp9C16, x[2], vp9C16)
	s1 := mul14w(x[0], vp9C16, x[2], -vp9C16)
	s2 := mul14w(x[1], vp9C24, x[3], -vp9C8)
	s3 := mul14w(x[1], vp9C8, x[3], vp9C24)
	x[0], x[1], x[2], x[3] = s0+s3, s1+s2, s1-s2, s0-s3
}

// vp9IdctHi8Ref is vpx_highbd_idct8_c on x.
func vp9IdctHi8Ref(x *[8]int32) {
	s4 := mul14w(x[1], vp9C28, x[7], -vp9C4)
	s7 := mul14w(x[1], vp9C4, x[7], vp9C28)
	s5 := mul14w(x[5], vp9C12, x[3], -vp9C20)
	s6 := mul14w(x[5], vp9C20, x[3], vp9C12)
	e0 := mul14w(x[0], vp9C16, x[4], vp9C16)
	e1 := mul14w(x[0], vp9C16, x[4], -vp9C16)
	e2 := mul14w(x[2], vp9C24, x[6], -vp9C8)
	e3 := mul14w(x[2], vp9C8, x[6], vp9C24)
	t4, t5, t6, t7 := s4+s5, s4-s5, s7-s6, s6+s7
	f0, f1, f2, f3 := e0+e3, e1+e2, e1-e2, e0-e3
	u5 := mul14w(t6, vp9C16, t5, -vp9C16)
	u6 := mul14w(t5, vp9C16, t6, vp9C16)
	x[0], x[1], x[2], x[3] = f0+t7, f1+u6, f2+u5, f3+t4
	x[4], x[5], x[6], x[7] = f3-t4, f2-u5, f1-u6, f0-t7
}

func vp9IdctHiRef(dst []uint16, stride int, coef []int32, n, top int) {
	shift := uint(4)
	if n == 8 {
		shift = 5
	}
	var m [8][8]int32
	for i := range n {
		var x [8]int32
		copy(x[:n], coef[i*n:i*n+n])
		if n == 8 {
			vp9IdctHi8Ref(&x)
		} else {
			vp9IdctHi4Ref(&x)
		}
		for j := range n {
			m[j][i] = x[j]
		}
	}
	for i := range n {
		x := m[i]
		if n == 8 {
			vp9IdctHi8Ref(&x)
		} else {
			vp9IdctHi4Ref(&x)
		}
		for j := range n {
			p := &dst[j*stride+i]
			*p = uint16(min(max(int(*p)+(int(x[j])+1<<(shift-1))>>shift, 0), top))
		}
	}
}
