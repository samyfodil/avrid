package vp9

// The inverse transforms, as libvpx's C ones in vpx_dsp/inv_txfm.c and
// vp9/common/vp9_idct.c compute them with CONFIG_VP9_HIGHBITDEPTH, which
// Chrome builds: 64-bit products, 32-bit coefficients.

const (
	cospi1  = 16364
	cospi2  = 16305
	cospi3  = 16207
	cospi4  = 16069
	cospi5  = 15893
	cospi6  = 15679
	cospi7  = 15426
	cospi8  = 15137
	cospi9  = 14811
	cospi10 = 14449
	cospi11 = 14053
	cospi12 = 13623
	cospi13 = 13160
	cospi14 = 12665
	cospi15 = 12140
	cospi16 = 11585
	cospi17 = 11003
	cospi18 = 10394
	cospi19 = 9760
	cospi20 = 9102
	cospi21 = 8423
	cospi22 = 7723
	cospi23 = 7005
	cospi24 = 6270
	cospi25 = 5520
	cospi26 = 4756
	cospi27 = 3981
	cospi28 = 3196
	cospi29 = 2404
	cospi30 = 1606
	cospi31 = 804

	sinpi1 = 5283
	sinpi2 = 9929
	sinpi3 = 13377
	sinpi4 = 15212
)

func wrap(x int) int { return int(int32(x)) }

func round14(x int) int { return (x + 1<<13) >> 14 }

type tx1d func(input, output []int32)

// tx2d is libvpx's transform_2d: the vertical then the horizontal
// transform of each type, DCT_DCT, ADST_DCT, DCT_ADST and ADST_ADST.
var tx2d = [3][4][2]tx1d{
	{{idct4, idct4}, {iadst4, idct4}, {idct4, iadst4}, {iadst4, iadst4}},
	{{idct8, idct8}, {iadst8, idct8}, {idct8, iadst8}, {iadst8, iadst8}},
	{{idct16, idct16}, {iadst16, idct16}, {idct16, iadst16}, {iadst16, iadst16}},
}

// txScratch is inverseTransform's scratch: the row transforms' output
// and a column's input and output.
type txScratch struct {
	out         [32 * 32]int32
	in, colDone [32]int32
}

// inverseTransform adds the inverse transform of coef, n×n coefficients
// in raster order, to dst, as vp9_iht*_add and vpx_idct*_add do. Only
// coef's first k rows may be nonzero.
func inverseTransform[T pixel](dst []T, stride int, coef []int32, txSize, txType, k, bd int, tmp *txScratch) {
	n := 4 << txSize
	var cols, rows tx1d
	if txSize == 3 {
		cols, rows = idct32, idct32
	} else {
		f := &tx2d[txSize][txType]
		cols, rows = f[0], f[1]
	}
	out := tmp.out[:n*n]
	for i := 0; i < k; i++ {
		in := coef[i*n : i*n+n]
		var nz int32
		for _, c := range in {
			nz |= c
		}
		if nz == 0 {
			clear(out[i*n : i*n+n])
			continue
		}
		rows(in, out[i*n:i*n+n])
	}
	shift := uint(4 + min(txSize, 2))
	hi := 1<<bd - 1
	colIn, colOut := tmp.in[:n], tmp.colDone[:n]
	clear(colIn[k:])
	for i := 0; i < n; i++ {
		for j := range colIn[:k] {
			colIn[j] = out[j*n+i]
		}
		cols(colIn, colOut)
		for j, c := range colOut {
			p := &dst[j*stride+i]
			v := int(*p) + (int(c)+1<<(shift-1))>>shift
			*p = T(min(max(v, 0), hi))
		}
	}
}

// txRows is how many of a transform block's first rows may have nonzero
// coefficients, eob coefficients into its scan: vp9_idct*_add take the
// first 4, 8 or 16 for DCT_DCT blocks with few coefficients.
func txRows(tx, txType, eob int) int {
	if txType == 0 || tx == 3 {
		switch {
		case tx == 1 && eob <= 12, tx == 2 && eob <= 10:
			return 4
		case tx == 2 && eob <= 38, tx == 3 && eob <= 34:
			return 8
		case tx == 3 && eob <= 135:
			return 16
		}
	}
	return 4 << tx
}

// inverseDC adds the inverse DCT of a block whose only coefficient is
// its DC to dst, as vpx_idct*_1_add and vpx_highbd_idct*_1_add do.
func inverseDC[T pixel](dst []T, stride int, dc int32, txSize, bd int) {
	c := int(dc)
	if bd == 8 {
		c = int(int16(dc))
	}
	out := wrap(round14(c * cospi16))
	out = wrap(round14(out * cospi16))
	shift := uint(4 + min(txSize, 2))
	a := (out + 1<<(shift-1)) >> shift
	n := 4 << txSize
	hi := 1<<bd - 1
	for j := range n {
		row := dst[j*stride : j*stride+n]
		for i, v := range row {
			row[i] = T(min(max(int(v)+a, 0), hi))
		}
	}
}

// iwht4x4 is vpx_iwht4x4_16_add, the lossless transform.
func iwht4x4[T pixel](dst []T, stride int, coef []int32, bd int) {
	var out [16]int32
	for i := range 4 {
		ip := coef[i*4 : i*4+4]
		a1 := int(ip[0]) >> 2
		c1 := int(ip[1]) >> 2
		d1 := int(ip[2]) >> 2
		b1 := int(ip[3]) >> 2
		a1 += c1
		d1 -= b1
		e1 := (a1 - d1) >> 1
		b1 = e1 - b1
		c1 = e1 - c1
		a1 -= b1
		d1 += c1
		out[i*4], out[i*4+1], out[i*4+2], out[i*4+3] = int32(a1), int32(b1), int32(c1), int32(d1)
	}
	hi := 1<<bd - 1
	for i := range 4 {
		a1 := int(out[i])
		c1 := int(out[4+i])
		d1 := int(out[8+i])
		b1 := int(out[12+i])
		a1 += c1
		d1 -= b1
		e1 := (a1 - d1) >> 1
		b1 = e1 - b1
		c1 = e1 - c1
		a1 -= b1
		d1 += c1
		for j, v := range [4]int{a1, b1, c1, d1} {
			p := &dst[j*stride+i]
			*p = T(min(max(int(*p)+wrap(v), 0), hi))
		}
	}
}
func iadst4(input, output []int32) {
	var s0, s1, s2, s3, s4, s5, s6, s7 int
	x0 := int(input[0])
	x1 := int(input[1])
	x2 := int(input[2])
	x3 := int(input[3])
	s0 = sinpi1 * x0
	s1 = sinpi2 * x0
	s2 = sinpi3 * x1
	s3 = sinpi4 * x2
	s4 = sinpi1 * x2
	s5 = sinpi2 * x3
	s6 = sinpi4 * x3
	s7 = wrap(x0 - x2 + x3)
	s0 = s0 + s3 + s5
	s1 = s1 - s4 - s6
	s3 = s2
	s2 = sinpi3 * s7
	output[0] = int32(round14(s0 + s3))
	output[1] = int32(round14(s1 + s3))
	output[2] = int32(round14(s2))
	output[3] = int32(round14(s0 + s1 - s3))
}

func idct4(input, output []int32) {
	var step [4]int32
	var temp1, temp2 int
	temp1 = (int(input[0]) + int(input[2])) * cospi16
	temp2 = (int(input[0]) - int(input[2])) * cospi16
	step[0] = int32(round14(temp1))
	step[1] = int32(round14(temp2))
	temp1 = int(input[1])*cospi24 - int(input[3])*cospi8
	temp2 = int(input[1])*cospi8 + int(input[3])*cospi24
	step[2] = int32(round14(temp1))
	step[3] = int32(round14(temp2))
	output[0] = int32(int(step[0]) + int(step[3]))
	output[1] = int32(int(step[1]) + int(step[2]))
	output[2] = int32(int(step[1]) - int(step[2]))
	output[3] = int32(int(step[0]) - int(step[3]))
}

func iadst8(input, output []int32) {
	var s0, s1, s2, s3, s4, s5, s6, s7 int
	x0 := int(input[7])
	x1 := int(input[0])
	x2 := int(input[5])
	x3 := int(input[2])
	x4 := int(input[3])
	x5 := int(input[4])
	x6 := int(input[1])
	x7 := int(input[6])
	s0 = cospi2*x0 + cospi30*x1
	s1 = cospi30*x0 - cospi2*x1
	s2 = cospi10*x2 + cospi22*x3
	s3 = cospi22*x2 - cospi10*x3
	s4 = cospi18*x4 + cospi14*x5
	s5 = cospi14*x4 - cospi18*x5
	s6 = cospi26*x6 + cospi6*x7
	s7 = cospi6*x6 - cospi26*x7
	x0 = wrap(round14(s0 + s4))
	x1 = wrap(round14(s1 + s5))
	x2 = wrap(round14(s2 + s6))
	x3 = wrap(round14(s3 + s7))
	x4 = wrap(round14(s0 - s4))
	x5 = wrap(round14(s1 - s5))
	x6 = wrap(round14(s2 - s6))
	x7 = wrap(round14(s3 - s7))
	s0 = x0
	s1 = x1
	s2 = x2
	s3 = x3
	s4 = cospi8*x4 + cospi24*x5
	s5 = cospi24*x4 - cospi8*x5
	s6 = (-cospi24)*x6 + cospi8*x7
	s7 = cospi8*x6 + cospi24*x7
	x0 = wrap(s0 + s2)
	x1 = wrap(s1 + s3)
	x2 = wrap(s0 - s2)
	x3 = wrap(s1 - s3)
	x4 = wrap(round14(s4 + s6))
	x5 = wrap(round14(s5 + s7))
	x6 = wrap(round14(s4 - s6))
	x7 = wrap(round14(s5 - s7))
	s2 = cospi16 * (x2 + x3)
	s3 = cospi16 * (x2 - x3)
	s6 = cospi16 * (x6 + x7)
	s7 = cospi16 * (x6 - x7)
	x2 = wrap(round14(s2))
	x3 = wrap(round14(s3))
	x6 = wrap(round14(s6))
	x7 = wrap(round14(s7))
	output[0] = int32(x0)
	output[1] = int32(-x4)
	output[2] = int32(x6)
	output[3] = int32(-x2)
	output[4] = int32(x3)
	output[5] = int32(-x7)
	output[6] = int32(x5)
	output[7] = int32(-x1)
}

func idct8(input, output []int32) {
	var step1 [8]int32
	var step2 [8]int32
	var temp1, temp2 int
	step1[0] = int32(int(input[0]))
	step1[2] = int32(int(input[4]))
	step1[1] = int32(int(input[2]))
	step1[3] = int32(int(input[6]))
	temp1 = int(input[1])*cospi28 - int(input[7])*cospi4
	temp2 = int(input[1])*cospi4 + int(input[7])*cospi28
	step1[4] = int32(round14(temp1))
	step1[7] = int32(round14(temp2))
	temp1 = int(input[5])*cospi12 - int(input[3])*cospi20
	temp2 = int(input[5])*cospi20 + int(input[3])*cospi12
	step1[5] = int32(round14(temp1))
	step1[6] = int32(round14(temp2))
	idct4(step1[:], step1[:])
	step2[4] = int32(int(step1[4]) + int(step1[5]))
	step2[5] = int32(int(step1[4]) - int(step1[5]))
	step2[6] = int32(-int(step1[6]) + int(step1[7]))
	step2[7] = int32(int(step1[6]) + int(step1[7]))
	step1[4] = int32(int(step2[4]))
	temp1 = (int(step2[6]) - int(step2[5])) * cospi16
	temp2 = (int(step2[5]) + int(step2[6])) * cospi16
	step1[5] = int32(round14(temp1))
	step1[6] = int32(round14(temp2))
	step1[7] = int32(int(step2[7]))
	output[0] = int32(int(step1[0]) + int(step1[7]))
	output[1] = int32(int(step1[1]) + int(step1[6]))
	output[2] = int32(int(step1[2]) + int(step1[5]))
	output[3] = int32(int(step1[3]) + int(step1[4]))
	output[4] = int32(int(step1[3]) - int(step1[4]))
	output[5] = int32(int(step1[2]) - int(step1[5]))
	output[6] = int32(int(step1[1]) - int(step1[6]))
	output[7] = int32(int(step1[0]) - int(step1[7]))
}

func iadst16(input, output []int32) {
	var s0, s1, s2, s3, s4, s5, s6, s7, s8 int
	var s9, s10, s11, s12, s13, s14, s15 int
	x0 := int(input[15])
	x1 := int(input[0])
	x2 := int(input[13])
	x3 := int(input[2])
	x4 := int(input[11])
	x5 := int(input[4])
	x6 := int(input[9])
	x7 := int(input[6])
	x8 := int(input[7])
	x9 := int(input[8])
	x10 := int(input[5])
	x11 := int(input[10])
	x12 := int(input[3])
	x13 := int(input[12])
	x14 := int(input[1])
	x15 := int(input[14])
	s0 = x0*cospi1 + x1*cospi31
	s1 = x0*cospi31 - x1*cospi1
	s2 = x2*cospi5 + x3*cospi27
	s3 = x2*cospi27 - x3*cospi5
	s4 = x4*cospi9 + x5*cospi23
	s5 = x4*cospi23 - x5*cospi9
	s6 = x6*cospi13 + x7*cospi19
	s7 = x6*cospi19 - x7*cospi13
	s8 = x8*cospi17 + x9*cospi15
	s9 = x8*cospi15 - x9*cospi17
	s10 = x10*cospi21 + x11*cospi11
	s11 = x10*cospi11 - x11*cospi21
	s12 = x12*cospi25 + x13*cospi7
	s13 = x12*cospi7 - x13*cospi25
	s14 = x14*cospi29 + x15*cospi3
	s15 = x14*cospi3 - x15*cospi29
	x0 = wrap(round14(s0 + s8))
	x1 = wrap(round14(s1 + s9))
	x2 = wrap(round14(s2 + s10))
	x3 = wrap(round14(s3 + s11))
	x4 = wrap(round14(s4 + s12))
	x5 = wrap(round14(s5 + s13))
	x6 = wrap(round14(s6 + s14))
	x7 = wrap(round14(s7 + s15))
	x8 = wrap(round14(s0 - s8))
	x9 = wrap(round14(s1 - s9))
	x10 = wrap(round14(s2 - s10))
	x11 = wrap(round14(s3 - s11))
	x12 = wrap(round14(s4 - s12))
	x13 = wrap(round14(s5 - s13))
	x14 = wrap(round14(s6 - s14))
	x15 = wrap(round14(s7 - s15))
	s0 = x0
	s1 = x1
	s2 = x2
	s3 = x3
	s4 = x4
	s5 = x5
	s6 = x6
	s7 = x7
	s8 = x8*cospi4 + x9*cospi28
	s9 = x8*cospi28 - x9*cospi4
	s10 = x10*cospi20 + x11*cospi12
	s11 = x10*cospi12 - x11*cospi20
	s12 = -x12*cospi28 + x13*cospi4
	s13 = x12*cospi4 + x13*cospi28
	s14 = -x14*cospi12 + x15*cospi20
	s15 = x14*cospi20 + x15*cospi12
	x0 = wrap(s0 + s4)
	x1 = wrap(s1 + s5)
	x2 = wrap(s2 + s6)
	x3 = wrap(s3 + s7)
	x4 = wrap(s0 - s4)
	x5 = wrap(s1 - s5)
	x6 = wrap(s2 - s6)
	x7 = wrap(s3 - s7)
	x8 = wrap(round14(s8 + s12))
	x9 = wrap(round14(s9 + s13))
	x10 = wrap(round14(s10 + s14))
	x11 = wrap(round14(s11 + s15))
	x12 = wrap(round14(s8 - s12))
	x13 = wrap(round14(s9 - s13))
	x14 = wrap(round14(s10 - s14))
	x15 = wrap(round14(s11 - s15))
	s0 = x0
	s1 = x1
	s2 = x2
	s3 = x3
	s4 = x4*cospi8 + x5*cospi24
	s5 = x4*cospi24 - x5*cospi8
	s6 = -x6*cospi24 + x7*cospi8
	s7 = x6*cospi8 + x7*cospi24
	s8 = x8
	s9 = x9
	s10 = x10
	s11 = x11
	s12 = x12*cospi8 + x13*cospi24
	s13 = x12*cospi24 - x13*cospi8
	s14 = -x14*cospi24 + x15*cospi8
	s15 = x14*cospi8 + x15*cospi24
	x0 = wrap(s0 + s2)
	x1 = wrap(s1 + s3)
	x2 = wrap(s0 - s2)
	x3 = wrap(s1 - s3)
	x4 = wrap(round14(s4 + s6))
	x5 = wrap(round14(s5 + s7))
	x6 = wrap(round14(s4 - s6))
	x7 = wrap(round14(s5 - s7))
	x8 = wrap(s8 + s10)
	x9 = wrap(s9 + s11)
	x10 = wrap(s8 - s10)
	x11 = wrap(s9 - s11)
	x12 = wrap(round14(s12 + s14))
	x13 = wrap(round14(s13 + s15))
	x14 = wrap(round14(s12 - s14))
	x15 = wrap(round14(s13 - s15))
	s2 = (-cospi16) * (x2 + x3)
	s3 = cospi16 * (x2 - x3)
	s6 = cospi16 * (x6 + x7)
	s7 = cospi16 * (-x6 + x7)
	s10 = cospi16 * (x10 + x11)
	s11 = cospi16 * (-x10 + x11)
	s14 = (-cospi16) * (x14 + x15)
	s15 = cospi16 * (x14 - x15)
	x2 = wrap(round14(s2))
	x3 = wrap(round14(s3))
	x6 = wrap(round14(s6))
	x7 = wrap(round14(s7))
	x10 = wrap(round14(s10))
	x11 = wrap(round14(s11))
	x14 = wrap(round14(s14))
	x15 = wrap(round14(s15))
	output[0] = int32(x0)
	output[1] = int32(-x8)
	output[2] = int32(x12)
	output[3] = int32(-x4)
	output[4] = int32(x6)
	output[5] = int32(x14)
	output[6] = int32(x10)
	output[7] = int32(x2)
	output[8] = int32(x3)
	output[9] = int32(x11)
	output[10] = int32(x15)
	output[11] = int32(x7)
	output[12] = int32(x5)
	output[13] = int32(-x13)
	output[14] = int32(x9)
	output[15] = int32(-x1)
}

func idct16(input, output []int32) {
	var step1 [16]int32
	var step2 [16]int32
	var temp1, temp2 int
	step1[0] = int32(int(input[0]))
	step1[1] = int32(int(input[8]))
	step1[2] = int32(int(input[4]))
	step1[3] = int32(int(input[12]))
	step1[4] = int32(int(input[2]))
	step1[5] = int32(int(input[10]))
	step1[6] = int32(int(input[6]))
	step1[7] = int32(int(input[14]))
	step1[8] = int32(int(input[1]))
	step1[9] = int32(int(input[9]))
	step1[10] = int32(int(input[5]))
	step1[11] = int32(int(input[13]))
	step1[12] = int32(int(input[3]))
	step1[13] = int32(int(input[11]))
	step1[14] = int32(int(input[7]))
	step1[15] = int32(int(input[15]))
	step2[0] = int32(int(step1[0]))
	step2[1] = int32(int(step1[1]))
	step2[2] = int32(int(step1[2]))
	step2[3] = int32(int(step1[3]))
	step2[4] = int32(int(step1[4]))
	step2[5] = int32(int(step1[5]))
	step2[6] = int32(int(step1[6]))
	step2[7] = int32(int(step1[7]))
	temp1 = int(step1[8])*cospi30 - int(step1[15])*cospi2
	temp2 = int(step1[8])*cospi2 + int(step1[15])*cospi30
	step2[8] = int32(round14(temp1))
	step2[15] = int32(round14(temp2))
	temp1 = int(step1[9])*cospi14 - int(step1[14])*cospi18
	temp2 = int(step1[9])*cospi18 + int(step1[14])*cospi14
	step2[9] = int32(round14(temp1))
	step2[14] = int32(round14(temp2))
	temp1 = int(step1[10])*cospi22 - int(step1[13])*cospi10
	temp2 = int(step1[10])*cospi10 + int(step1[13])*cospi22
	step2[10] = int32(round14(temp1))
	step2[13] = int32(round14(temp2))
	temp1 = int(step1[11])*cospi6 - int(step1[12])*cospi26
	temp2 = int(step1[11])*cospi26 + int(step1[12])*cospi6
	step2[11] = int32(round14(temp1))
	step2[12] = int32(round14(temp2))
	step1[0] = int32(int(step2[0]))
	step1[1] = int32(int(step2[1]))
	step1[2] = int32(int(step2[2]))
	step1[3] = int32(int(step2[3]))
	temp1 = int(step2[4])*cospi28 - int(step2[7])*cospi4
	temp2 = int(step2[4])*cospi4 + int(step2[7])*cospi28
	step1[4] = int32(round14(temp1))
	step1[7] = int32(round14(temp2))
	temp1 = int(step2[5])*cospi12 - int(step2[6])*cospi20
	temp2 = int(step2[5])*cospi20 + int(step2[6])*cospi12
	step1[5] = int32(round14(temp1))
	step1[6] = int32(round14(temp2))
	step1[8] = int32(int(step2[8]) + int(step2[9]))
	step1[9] = int32(int(step2[8]) - int(step2[9]))
	step1[10] = int32(-int(step2[10]) + int(step2[11]))
	step1[11] = int32(int(step2[10]) + int(step2[11]))
	step1[12] = int32(int(step2[12]) + int(step2[13]))
	step1[13] = int32(int(step2[12]) - int(step2[13]))
	step1[14] = int32(-int(step2[14]) + int(step2[15]))
	step1[15] = int32(int(step2[14]) + int(step2[15]))
	temp1 = (int(step1[0]) + int(step1[1])) * cospi16
	temp2 = (int(step1[0]) - int(step1[1])) * cospi16
	step2[0] = int32(round14(temp1))
	step2[1] = int32(round14(temp2))
	temp1 = int(step1[2])*cospi24 - int(step1[3])*cospi8
	temp2 = int(step1[2])*cospi8 + int(step1[3])*cospi24
	step2[2] = int32(round14(temp1))
	step2[3] = int32(round14(temp2))
	step2[4] = int32(int(step1[4]) + int(step1[5]))
	step2[5] = int32(int(step1[4]) - int(step1[5]))
	step2[6] = int32(-int(step1[6]) + int(step1[7]))
	step2[7] = int32(int(step1[6]) + int(step1[7]))
	step2[8] = int32(int(step1[8]))
	step2[15] = int32(int(step1[15]))
	temp1 = -int(step1[9])*cospi8 + int(step1[14])*cospi24
	temp2 = int(step1[9])*cospi24 + int(step1[14])*cospi8
	step2[9] = int32(round14(temp1))
	step2[14] = int32(round14(temp2))
	temp1 = -int(step1[10])*cospi24 - int(step1[13])*cospi8
	temp2 = -int(step1[10])*cospi8 + int(step1[13])*cospi24
	step2[10] = int32(round14(temp1))
	step2[13] = int32(round14(temp2))
	step2[11] = int32(int(step1[11]))
	step2[12] = int32(int(step1[12]))
	step1[0] = int32(int(step2[0]) + int(step2[3]))
	step1[1] = int32(int(step2[1]) + int(step2[2]))
	step1[2] = int32(int(step2[1]) - int(step2[2]))
	step1[3] = int32(int(step2[0]) - int(step2[3]))
	step1[4] = int32(int(step2[4]))
	temp1 = (int(step2[6]) - int(step2[5])) * cospi16
	temp2 = (int(step2[5]) + int(step2[6])) * cospi16
	step1[5] = int32(round14(temp1))
	step1[6] = int32(round14(temp2))
	step1[7] = int32(int(step2[7]))
	step1[8] = int32(int(step2[8]) + int(step2[11]))
	step1[9] = int32(int(step2[9]) + int(step2[10]))
	step1[10] = int32(int(step2[9]) - int(step2[10]))
	step1[11] = int32(int(step2[8]) - int(step2[11]))
	step1[12] = int32(-int(step2[12]) + int(step2[15]))
	step1[13] = int32(-int(step2[13]) + int(step2[14]))
	step1[14] = int32(int(step2[13]) + int(step2[14]))
	step1[15] = int32(int(step2[12]) + int(step2[15]))
	step2[0] = int32(int(step1[0]) + int(step1[7]))
	step2[1] = int32(int(step1[1]) + int(step1[6]))
	step2[2] = int32(int(step1[2]) + int(step1[5]))
	step2[3] = int32(int(step1[3]) + int(step1[4]))
	step2[4] = int32(int(step1[3]) - int(step1[4]))
	step2[5] = int32(int(step1[2]) - int(step1[5]))
	step2[6] = int32(int(step1[1]) - int(step1[6]))
	step2[7] = int32(int(step1[0]) - int(step1[7]))
	step2[8] = int32(int(step1[8]))
	step2[9] = int32(int(step1[9]))
	temp1 = (-int(step1[10]) + int(step1[13])) * cospi16
	temp2 = (int(step1[10]) + int(step1[13])) * cospi16
	step2[10] = int32(round14(temp1))
	step2[13] = int32(round14(temp2))
	temp1 = (-int(step1[11]) + int(step1[12])) * cospi16
	temp2 = (int(step1[11]) + int(step1[12])) * cospi16
	step2[11] = int32(round14(temp1))
	step2[12] = int32(round14(temp2))
	step2[14] = int32(int(step1[14]))
	step2[15] = int32(int(step1[15]))
	output[0] = int32(int(step2[0]) + int(step2[15]))
	output[1] = int32(int(step2[1]) + int(step2[14]))
	output[2] = int32(int(step2[2]) + int(step2[13]))
	output[3] = int32(int(step2[3]) + int(step2[12]))
	output[4] = int32(int(step2[4]) + int(step2[11]))
	output[5] = int32(int(step2[5]) + int(step2[10]))
	output[6] = int32(int(step2[6]) + int(step2[9]))
	output[7] = int32(int(step2[7]) + int(step2[8]))
	output[8] = int32(int(step2[7]) - int(step2[8]))
	output[9] = int32(int(step2[6]) - int(step2[9]))
	output[10] = int32(int(step2[5]) - int(step2[10]))
	output[11] = int32(int(step2[4]) - int(step2[11]))
	output[12] = int32(int(step2[3]) - int(step2[12]))
	output[13] = int32(int(step2[2]) - int(step2[13]))
	output[14] = int32(int(step2[1]) - int(step2[14]))
	output[15] = int32(int(step2[0]) - int(step2[15]))
}

func idct32(input, output []int32) {
	var step1 [32]int32
	var step2 [32]int32
	var temp1, temp2 int
	step1[0] = int32(int(input[0]))
	step1[1] = int32(int(input[16]))
	step1[2] = int32(int(input[8]))
	step1[3] = int32(int(input[24]))
	step1[4] = int32(int(input[4]))
	step1[5] = int32(int(input[20]))
	step1[6] = int32(int(input[12]))
	step1[7] = int32(int(input[28]))
	step1[8] = int32(int(input[2]))
	step1[9] = int32(int(input[18]))
	step1[10] = int32(int(input[10]))
	step1[11] = int32(int(input[26]))
	step1[12] = int32(int(input[6]))
	step1[13] = int32(int(input[22]))
	step1[14] = int32(int(input[14]))
	step1[15] = int32(int(input[30]))
	temp1 = int(input[1])*cospi31 - int(input[31])*cospi1
	temp2 = int(input[1])*cospi1 + int(input[31])*cospi31
	step1[16] = int32(round14(temp1))
	step1[31] = int32(round14(temp2))
	temp1 = int(input[17])*cospi15 - int(input[15])*cospi17
	temp2 = int(input[17])*cospi17 + int(input[15])*cospi15
	step1[17] = int32(round14(temp1))
	step1[30] = int32(round14(temp2))
	temp1 = int(input[9])*cospi23 - int(input[23])*cospi9
	temp2 = int(input[9])*cospi9 + int(input[23])*cospi23
	step1[18] = int32(round14(temp1))
	step1[29] = int32(round14(temp2))
	temp1 = int(input[25])*cospi7 - int(input[7])*cospi25
	temp2 = int(input[25])*cospi25 + int(input[7])*cospi7
	step1[19] = int32(round14(temp1))
	step1[28] = int32(round14(temp2))
	temp1 = int(input[5])*cospi27 - int(input[27])*cospi5
	temp2 = int(input[5])*cospi5 + int(input[27])*cospi27
	step1[20] = int32(round14(temp1))
	step1[27] = int32(round14(temp2))
	temp1 = int(input[21])*cospi11 - int(input[11])*cospi21
	temp2 = int(input[21])*cospi21 + int(input[11])*cospi11
	step1[21] = int32(round14(temp1))
	step1[26] = int32(round14(temp2))
	temp1 = int(input[13])*cospi19 - int(input[19])*cospi13
	temp2 = int(input[13])*cospi13 + int(input[19])*cospi19
	step1[22] = int32(round14(temp1))
	step1[25] = int32(round14(temp2))
	temp1 = int(input[29])*cospi3 - int(input[3])*cospi29
	temp2 = int(input[29])*cospi29 + int(input[3])*cospi3
	step1[23] = int32(round14(temp1))
	step1[24] = int32(round14(temp2))
	step2[0] = int32(int(step1[0]))
	step2[1] = int32(int(step1[1]))
	step2[2] = int32(int(step1[2]))
	step2[3] = int32(int(step1[3]))
	step2[4] = int32(int(step1[4]))
	step2[5] = int32(int(step1[5]))
	step2[6] = int32(int(step1[6]))
	step2[7] = int32(int(step1[7]))
	temp1 = int(step1[8])*cospi30 - int(step1[15])*cospi2
	temp2 = int(step1[8])*cospi2 + int(step1[15])*cospi30
	step2[8] = int32(round14(temp1))
	step2[15] = int32(round14(temp2))
	temp1 = int(step1[9])*cospi14 - int(step1[14])*cospi18
	temp2 = int(step1[9])*cospi18 + int(step1[14])*cospi14
	step2[9] = int32(round14(temp1))
	step2[14] = int32(round14(temp2))
	temp1 = int(step1[10])*cospi22 - int(step1[13])*cospi10
	temp2 = int(step1[10])*cospi10 + int(step1[13])*cospi22
	step2[10] = int32(round14(temp1))
	step2[13] = int32(round14(temp2))
	temp1 = int(step1[11])*cospi6 - int(step1[12])*cospi26
	temp2 = int(step1[11])*cospi26 + int(step1[12])*cospi6
	step2[11] = int32(round14(temp1))
	step2[12] = int32(round14(temp2))
	step2[16] = int32(int(step1[16]) + int(step1[17]))
	step2[17] = int32(int(step1[16]) - int(step1[17]))
	step2[18] = int32(-int(step1[18]) + int(step1[19]))
	step2[19] = int32(int(step1[18]) + int(step1[19]))
	step2[20] = int32(int(step1[20]) + int(step1[21]))
	step2[21] = int32(int(step1[20]) - int(step1[21]))
	step2[22] = int32(-int(step1[22]) + int(step1[23]))
	step2[23] = int32(int(step1[22]) + int(step1[23]))
	step2[24] = int32(int(step1[24]) + int(step1[25]))
	step2[25] = int32(int(step1[24]) - int(step1[25]))
	step2[26] = int32(-int(step1[26]) + int(step1[27]))
	step2[27] = int32(int(step1[26]) + int(step1[27]))
	step2[28] = int32(int(step1[28]) + int(step1[29]))
	step2[29] = int32(int(step1[28]) - int(step1[29]))
	step2[30] = int32(-int(step1[30]) + int(step1[31]))
	step2[31] = int32(int(step1[30]) + int(step1[31]))
	step1[0] = int32(int(step2[0]))
	step1[1] = int32(int(step2[1]))
	step1[2] = int32(int(step2[2]))
	step1[3] = int32(int(step2[3]))
	temp1 = int(step2[4])*cospi28 - int(step2[7])*cospi4
	temp2 = int(step2[4])*cospi4 + int(step2[7])*cospi28
	step1[4] = int32(round14(temp1))
	step1[7] = int32(round14(temp2))
	temp1 = int(step2[5])*cospi12 - int(step2[6])*cospi20
	temp2 = int(step2[5])*cospi20 + int(step2[6])*cospi12
	step1[5] = int32(round14(temp1))
	step1[6] = int32(round14(temp2))
	step1[8] = int32(int(step2[8]) + int(step2[9]))
	step1[9] = int32(int(step2[8]) - int(step2[9]))
	step1[10] = int32(-int(step2[10]) + int(step2[11]))
	step1[11] = int32(int(step2[10]) + int(step2[11]))
	step1[12] = int32(int(step2[12]) + int(step2[13]))
	step1[13] = int32(int(step2[12]) - int(step2[13]))
	step1[14] = int32(-int(step2[14]) + int(step2[15]))
	step1[15] = int32(int(step2[14]) + int(step2[15]))
	step1[16] = int32(int(step2[16]))
	step1[31] = int32(int(step2[31]))
	temp1 = -int(step2[17])*cospi4 + int(step2[30])*cospi28
	temp2 = int(step2[17])*cospi28 + int(step2[30])*cospi4
	step1[17] = int32(round14(temp1))
	step1[30] = int32(round14(temp2))
	temp1 = -int(step2[18])*cospi28 - int(step2[29])*cospi4
	temp2 = -int(step2[18])*cospi4 + int(step2[29])*cospi28
	step1[18] = int32(round14(temp1))
	step1[29] = int32(round14(temp2))
	step1[19] = int32(int(step2[19]))
	step1[20] = int32(int(step2[20]))
	temp1 = -int(step2[21])*cospi20 + int(step2[26])*cospi12
	temp2 = int(step2[21])*cospi12 + int(step2[26])*cospi20
	step1[21] = int32(round14(temp1))
	step1[26] = int32(round14(temp2))
	temp1 = -int(step2[22])*cospi12 - int(step2[25])*cospi20
	temp2 = -int(step2[22])*cospi20 + int(step2[25])*cospi12
	step1[22] = int32(round14(temp1))
	step1[25] = int32(round14(temp2))
	step1[23] = int32(int(step2[23]))
	step1[24] = int32(int(step2[24]))
	step1[27] = int32(int(step2[27]))
	step1[28] = int32(int(step2[28]))
	temp1 = (int(step1[0]) + int(step1[1])) * cospi16
	temp2 = (int(step1[0]) - int(step1[1])) * cospi16
	step2[0] = int32(round14(temp1))
	step2[1] = int32(round14(temp2))
	temp1 = int(step1[2])*cospi24 - int(step1[3])*cospi8
	temp2 = int(step1[2])*cospi8 + int(step1[3])*cospi24
	step2[2] = int32(round14(temp1))
	step2[3] = int32(round14(temp2))
	step2[4] = int32(int(step1[4]) + int(step1[5]))
	step2[5] = int32(int(step1[4]) - int(step1[5]))
	step2[6] = int32(-int(step1[6]) + int(step1[7]))
	step2[7] = int32(int(step1[6]) + int(step1[7]))
	step2[8] = int32(int(step1[8]))
	step2[15] = int32(int(step1[15]))
	temp1 = -int(step1[9])*cospi8 + int(step1[14])*cospi24
	temp2 = int(step1[9])*cospi24 + int(step1[14])*cospi8
	step2[9] = int32(round14(temp1))
	step2[14] = int32(round14(temp2))
	temp1 = -int(step1[10])*cospi24 - int(step1[13])*cospi8
	temp2 = -int(step1[10])*cospi8 + int(step1[13])*cospi24
	step2[10] = int32(round14(temp1))
	step2[13] = int32(round14(temp2))
	step2[11] = int32(int(step1[11]))
	step2[12] = int32(int(step1[12]))
	step2[16] = int32(int(step1[16]) + int(step1[19]))
	step2[17] = int32(int(step1[17]) + int(step1[18]))
	step2[18] = int32(int(step1[17]) - int(step1[18]))
	step2[19] = int32(int(step1[16]) - int(step1[19]))
	step2[20] = int32(-int(step1[20]) + int(step1[23]))
	step2[21] = int32(-int(step1[21]) + int(step1[22]))
	step2[22] = int32(int(step1[21]) + int(step1[22]))
	step2[23] = int32(int(step1[20]) + int(step1[23]))
	step2[24] = int32(int(step1[24]) + int(step1[27]))
	step2[25] = int32(int(step1[25]) + int(step1[26]))
	step2[26] = int32(int(step1[25]) - int(step1[26]))
	step2[27] = int32(int(step1[24]) - int(step1[27]))
	step2[28] = int32(-int(step1[28]) + int(step1[31]))
	step2[29] = int32(-int(step1[29]) + int(step1[30]))
	step2[30] = int32(int(step1[29]) + int(step1[30]))
	step2[31] = int32(int(step1[28]) + int(step1[31]))
	step1[0] = int32(int(step2[0]) + int(step2[3]))
	step1[1] = int32(int(step2[1]) + int(step2[2]))
	step1[2] = int32(int(step2[1]) - int(step2[2]))
	step1[3] = int32(int(step2[0]) - int(step2[3]))
	step1[4] = int32(int(step2[4]))
	temp1 = (int(step2[6]) - int(step2[5])) * cospi16
	temp2 = (int(step2[5]) + int(step2[6])) * cospi16
	step1[5] = int32(round14(temp1))
	step1[6] = int32(round14(temp2))
	step1[7] = int32(int(step2[7]))
	step1[8] = int32(int(step2[8]) + int(step2[11]))
	step1[9] = int32(int(step2[9]) + int(step2[10]))
	step1[10] = int32(int(step2[9]) - int(step2[10]))
	step1[11] = int32(int(step2[8]) - int(step2[11]))
	step1[12] = int32(-int(step2[12]) + int(step2[15]))
	step1[13] = int32(-int(step2[13]) + int(step2[14]))
	step1[14] = int32(int(step2[13]) + int(step2[14]))
	step1[15] = int32(int(step2[12]) + int(step2[15]))
	step1[16] = int32(int(step2[16]))
	step1[17] = int32(int(step2[17]))
	temp1 = -int(step2[18])*cospi8 + int(step2[29])*cospi24
	temp2 = int(step2[18])*cospi24 + int(step2[29])*cospi8
	step1[18] = int32(round14(temp1))
	step1[29] = int32(round14(temp2))
	temp1 = -int(step2[19])*cospi8 + int(step2[28])*cospi24
	temp2 = int(step2[19])*cospi24 + int(step2[28])*cospi8
	step1[19] = int32(round14(temp1))
	step1[28] = int32(round14(temp2))
	temp1 = -int(step2[20])*cospi24 - int(step2[27])*cospi8
	temp2 = -int(step2[20])*cospi8 + int(step2[27])*cospi24
	step1[20] = int32(round14(temp1))
	step1[27] = int32(round14(temp2))
	temp1 = -int(step2[21])*cospi24 - int(step2[26])*cospi8
	temp2 = -int(step2[21])*cospi8 + int(step2[26])*cospi24
	step1[21] = int32(round14(temp1))
	step1[26] = int32(round14(temp2))
	step1[22] = int32(int(step2[22]))
	step1[23] = int32(int(step2[23]))
	step1[24] = int32(int(step2[24]))
	step1[25] = int32(int(step2[25]))
	step1[30] = int32(int(step2[30]))
	step1[31] = int32(int(step2[31]))
	step2[0] = int32(int(step1[0]) + int(step1[7]))
	step2[1] = int32(int(step1[1]) + int(step1[6]))
	step2[2] = int32(int(step1[2]) + int(step1[5]))
	step2[3] = int32(int(step1[3]) + int(step1[4]))
	step2[4] = int32(int(step1[3]) - int(step1[4]))
	step2[5] = int32(int(step1[2]) - int(step1[5]))
	step2[6] = int32(int(step1[1]) - int(step1[6]))
	step2[7] = int32(int(step1[0]) - int(step1[7]))
	step2[8] = int32(int(step1[8]))
	step2[9] = int32(int(step1[9]))
	temp1 = (-int(step1[10]) + int(step1[13])) * cospi16
	temp2 = (int(step1[10]) + int(step1[13])) * cospi16
	step2[10] = int32(round14(temp1))
	step2[13] = int32(round14(temp2))
	temp1 = (-int(step1[11]) + int(step1[12])) * cospi16
	temp2 = (int(step1[11]) + int(step1[12])) * cospi16
	step2[11] = int32(round14(temp1))
	step2[12] = int32(round14(temp2))
	step2[14] = int32(int(step1[14]))
	step2[15] = int32(int(step1[15]))
	step2[16] = int32(int(step1[16]) + int(step1[23]))
	step2[17] = int32(int(step1[17]) + int(step1[22]))
	step2[18] = int32(int(step1[18]) + int(step1[21]))
	step2[19] = int32(int(step1[19]) + int(step1[20]))
	step2[20] = int32(int(step1[19]) - int(step1[20]))
	step2[21] = int32(int(step1[18]) - int(step1[21]))
	step2[22] = int32(int(step1[17]) - int(step1[22]))
	step2[23] = int32(int(step1[16]) - int(step1[23]))
	step2[24] = int32(-int(step1[24]) + int(step1[31]))
	step2[25] = int32(-int(step1[25]) + int(step1[30]))
	step2[26] = int32(-int(step1[26]) + int(step1[29]))
	step2[27] = int32(-int(step1[27]) + int(step1[28]))
	step2[28] = int32(int(step1[27]) + int(step1[28]))
	step2[29] = int32(int(step1[26]) + int(step1[29]))
	step2[30] = int32(int(step1[25]) + int(step1[30]))
	step2[31] = int32(int(step1[24]) + int(step1[31]))
	step1[0] = int32(int(step2[0]) + int(step2[15]))
	step1[1] = int32(int(step2[1]) + int(step2[14]))
	step1[2] = int32(int(step2[2]) + int(step2[13]))
	step1[3] = int32(int(step2[3]) + int(step2[12]))
	step1[4] = int32(int(step2[4]) + int(step2[11]))
	step1[5] = int32(int(step2[5]) + int(step2[10]))
	step1[6] = int32(int(step2[6]) + int(step2[9]))
	step1[7] = int32(int(step2[7]) + int(step2[8]))
	step1[8] = int32(int(step2[7]) - int(step2[8]))
	step1[9] = int32(int(step2[6]) - int(step2[9]))
	step1[10] = int32(int(step2[5]) - int(step2[10]))
	step1[11] = int32(int(step2[4]) - int(step2[11]))
	step1[12] = int32(int(step2[3]) - int(step2[12]))
	step1[13] = int32(int(step2[2]) - int(step2[13]))
	step1[14] = int32(int(step2[1]) - int(step2[14]))
	step1[15] = int32(int(step2[0]) - int(step2[15]))
	step1[16] = int32(int(step2[16]))
	step1[17] = int32(int(step2[17]))
	step1[18] = int32(int(step2[18]))
	step1[19] = int32(int(step2[19]))
	temp1 = (-int(step2[20]) + int(step2[27])) * cospi16
	temp2 = (int(step2[20]) + int(step2[27])) * cospi16
	step1[20] = int32(round14(temp1))
	step1[27] = int32(round14(temp2))
	temp1 = (-int(step2[21]) + int(step2[26])) * cospi16
	temp2 = (int(step2[21]) + int(step2[26])) * cospi16
	step1[21] = int32(round14(temp1))
	step1[26] = int32(round14(temp2))
	temp1 = (-int(step2[22]) + int(step2[25])) * cospi16
	temp2 = (int(step2[22]) + int(step2[25])) * cospi16
	step1[22] = int32(round14(temp1))
	step1[25] = int32(round14(temp2))
	temp1 = (-int(step2[23]) + int(step2[24])) * cospi16
	temp2 = (int(step2[23]) + int(step2[24])) * cospi16
	step1[23] = int32(round14(temp1))
	step1[24] = int32(round14(temp2))
	step1[28] = int32(int(step2[28]))
	step1[29] = int32(int(step2[29]))
	step1[30] = int32(int(step2[30]))
	step1[31] = int32(int(step2[31]))
	output[0] = int32(int(step1[0]) + int(step1[31]))
	output[1] = int32(int(step1[1]) + int(step1[30]))
	output[2] = int32(int(step1[2]) + int(step1[29]))
	output[3] = int32(int(step1[3]) + int(step1[28]))
	output[4] = int32(int(step1[4]) + int(step1[27]))
	output[5] = int32(int(step1[5]) + int(step1[26]))
	output[6] = int32(int(step1[6]) + int(step1[25]))
	output[7] = int32(int(step1[7]) + int(step1[24]))
	output[8] = int32(int(step1[8]) + int(step1[23]))
	output[9] = int32(int(step1[9]) + int(step1[22]))
	output[10] = int32(int(step1[10]) + int(step1[21]))
	output[11] = int32(int(step1[11]) + int(step1[20]))
	output[12] = int32(int(step1[12]) + int(step1[19]))
	output[13] = int32(int(step1[13]) + int(step1[18]))
	output[14] = int32(int(step1[14]) + int(step1[17]))
	output[15] = int32(int(step1[15]) + int(step1[16]))
	output[16] = int32(int(step1[15]) - int(step1[16]))
	output[17] = int32(int(step1[14]) - int(step1[17]))
	output[18] = int32(int(step1[13]) - int(step1[18]))
	output[19] = int32(int(step1[12]) - int(step1[19]))
	output[20] = int32(int(step1[11]) - int(step1[20]))
	output[21] = int32(int(step1[10]) - int(step1[21]))
	output[22] = int32(int(step1[9]) - int(step1[22]))
	output[23] = int32(int(step1[8]) - int(step1[23]))
	output[24] = int32(int(step1[7]) - int(step1[24]))
	output[25] = int32(int(step1[6]) - int(step1[25]))
	output[26] = int32(int(step1[5]) - int(step1[26]))
	output[27] = int32(int(step1[4]) - int(step1[27]))
	output[28] = int32(int(step1[3]) - int(step1[28]))
	output[29] = int32(int(step1[2]) - int(step1[29]))
	output[30] = int32(int(step1[1]) - int(step1[30]))
	output[31] = int32(int(step1[0]) - int(step1[31]))
}
