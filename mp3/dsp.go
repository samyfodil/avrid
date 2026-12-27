package mp3

// The fixed-point DSP of mpegaudiodsp_template.c, dct32_template.c and
// mpegaudiodec_template.c. int32 wraps as their SUINT arithmetic does.

func mulh(a, b int32) int32 { return int32(int64(a) * int64(b) >> 32) }

func mull(a, b int32, s uint) int32 { return int32(int64(a) * int64(b) >> s) }

// dct32 is ff_dct32_fixed.
func dct32(out []int32, tab []int32) {
	out, tab = out[:32], tab[:32]
	var v [32]int32
	bf0 := func(a, b int, c int32, s uint) {
		t0, t1 := tab[a]+tab[b], tab[a]-tab[b]
		v[a], v[b] = t0, mulh(t1<<s, c)
	}
	bf := func(a, b int, c int32, s uint) {
		t0, t1 := v[a]+v[b], v[a]-v[b]
		v[a], v[b] = t0, mulh(t1<<s, c)
	}
	bf1 := func(a, b, c, d int) {
		bf(a, b, cos4_0, 1)
		bf(c, d, -cos4_0, 1)
		v[c] += v[d]
	}
	bf2 := func(a, b, c, d int) {
		bf(a, b, cos4_0, 1)
		bf(c, d, -cos4_0, 1)
		v[c] += v[d]
		v[a] += v[c]
		v[c] += v[b]
		v[b] += v[d]
	}

	bf0(0, 31, cos0_0, 1)
	bf0(15, 16, cos0_15, 5)
	bf(0, 15, cos1_0, 1)
	bf(16, 31, -cos1_0, 1)
	bf0(7, 24, cos0_7, 1)
	bf0(8, 23, cos0_8, 1)
	bf(7, 8, cos1_7, 4)
	bf(23, 24, -cos1_7, 4)
	bf(0, 7, cos2_0, 1)
	bf(8, 15, -cos2_0, 1)
	bf(16, 23, cos2_0, 1)
	bf(24, 31, -cos2_0, 1)
	bf0(3, 28, cos0_3, 1)
	bf0(12, 19, cos0_12, 2)
	bf(3, 12, cos1_3, 1)
	bf(19, 28, -cos1_3, 1)
	bf0(4, 27, cos0_4, 1)
	bf0(11, 20, cos0_11, 2)
	bf(4, 11, cos1_4, 1)
	bf(20, 27, -cos1_4, 1)
	bf(3, 4, cos2_3, 3)
	bf(11, 12, -cos2_3, 3)
	bf(19, 20, cos2_3, 3)
	bf(27, 28, -cos2_3, 3)
	bf(0, 3, cos3_0, 1)
	bf(4, 7, -cos3_0, 1)
	bf(8, 11, cos3_0, 1)
	bf(12, 15, -cos3_0, 1)
	bf(16, 19, cos3_0, 1)
	bf(20, 23, -cos3_0, 1)
	bf(24, 27, cos3_0, 1)
	bf(28, 31, -cos3_0, 1)

	bf0(1, 30, cos0_1, 1)
	bf0(14, 17, cos0_14, 3)
	bf(1, 14, cos1_1, 1)
	bf(17, 30, -cos1_1, 1)
	bf0(6, 25, cos0_6, 1)
	bf0(9, 22, cos0_9, 1)
	bf(6, 9, cos1_6, 2)
	bf(22, 25, -cos1_6, 2)
	bf(1, 6, cos2_1, 1)
	bf(9, 14, -cos2_1, 1)
	bf(17, 22, cos2_1, 1)
	bf(25, 30, -cos2_1, 1)
	bf0(2, 29, cos0_2, 1)
	bf0(13, 18, cos0_13, 3)
	bf(2, 13, cos1_2, 1)
	bf(18, 29, -cos1_2, 1)
	bf0(5, 26, cos0_5, 1)
	bf0(10, 21, cos0_10, 1)
	bf(5, 10, cos1_5, 2)
	bf(21, 26, -cos1_5, 2)
	bf(2, 5, cos2_2, 1)
	bf(10, 13, -cos2_2, 1)
	bf(18, 21, cos2_2, 1)
	bf(26, 29, -cos2_2, 1)
	bf(1, 2, cos3_1, 2)
	bf(5, 6, -cos3_1, 2)
	bf(9, 10, cos3_1, 2)
	bf(13, 14, -cos3_1, 2)
	bf(17, 18, cos3_1, 2)
	bf(21, 22, -cos3_1, 2)
	bf(25, 26, cos3_1, 2)
	bf(29, 30, -cos3_1, 2)

	bf1(0, 1, 2, 3)
	bf2(4, 5, 6, 7)
	bf1(8, 9, 10, 11)
	bf2(12, 13, 14, 15)
	bf1(16, 17, 18, 19)
	bf2(20, 21, 22, 23)
	bf1(24, 25, 26, 27)
	bf2(28, 29, 30, 31)

	v[8] += v[12]
	v[12] += v[10]
	v[10] += v[14]
	v[14] += v[9]
	v[9] += v[13]
	v[13] += v[11]
	v[11] += v[15]

	out[0] = v[0]
	out[16] = v[1]
	out[8] = v[2]
	out[24] = v[3]
	out[4] = v[4]
	out[20] = v[5]
	out[12] = v[6]
	out[28] = v[7]
	out[2] = v[8]
	out[18] = v[9]
	out[10] = v[10]
	out[26] = v[11]
	out[6] = v[12]
	out[22] = v[13]
	out[14] = v[14]
	out[30] = v[15]

	v[24] += v[28]
	v[28] += v[26]
	v[26] += v[30]
	v[30] += v[25]
	v[25] += v[29]
	v[29] += v[27]
	v[27] += v[31]

	out[1] = v[16] + v[24]
	out[17] = v[17] + v[25]
	out[9] = v[18] + v[26]
	out[25] = v[19] + v[27]
	out[5] = v[20] + v[28]
	out[21] = v[21] + v[29]
	out[13] = v[22] + v[30]
	out[29] = v[23] + v[31]
	out[3] = v[24] + v[20]
	out[19] = v[25] + v[21]
	out[11] = v[26] + v[22]
	out[27] = v[27] + v[23]
	out[7] = v[28] + v[18]
	out[23] = v[29] + v[19]
	out[15] = v[30] + v[17]
	out[31] = v[31]
}

func roundSample(sum *int64) int16 {
	s := int32(*sum >> 24)
	*sum &= 1<<24 - 1
	return int16(min(max(s, -32768), 32767))
}

// applyWindow is ff_mpadsp_apply_window_fixed.
func applyWindow(sb []int32, dither *int32, out []int16, incr int) {
	sb = sb[:544]
	w := &synthWindow
	copy(sb[512:], sb[:32])
	si, si2 := 0, 31*incr
	sum := int64(*dither)
	for k := 0; k < 512; k += 64 {
		sum += int64(w[k]) * int64(sb[16+k])
	}
	for k := 0; k < 512; k += 64 {
		sum -= int64(w[32+k]) * int64(sb[48+k])
	}
	out[si] = roundSample(&sum)
	si += incr
	for j := 1; j < 16; j++ {
		var sum2 int64
		for k := 0; k < 512; k += 64 {
			t := int64(sb[16+j+k])
			sum += int64(w[j+k]) * t
			sum2 -= int64(w[32-j+k]) * t
		}
		for k := 0; k < 512; k += 64 {
			t := int64(sb[48-j+k])
			sum -= int64(w[32+j+k]) * t
			sum2 -= int64(w[64-j+k]) * t
		}
		out[si] = roundSample(&sum)
		si += incr
		sum += sum2
		out[si2] = roundSample(&sum)
		si2 -= incr
	}
	for k := 0; k < 512; k += 64 {
		sum -= int64(w[48+k]) * int64(sb[32+k])
	}
	out[si] = roundSample(&sum)
	*dither = int32(sum)
}

// imdct36 is mpegaudiodsp_template.c's: in is changed, out has a stride of
// sbLimit and buf one of 4.
func imdct36(out, buf, in []int32, win *[mdctBuf]int32) {
	in = in[:18]
	for i := 17; i >= 1; i-- {
		in[i] += in[i-1]
	}
	for i := 17; i >= 3; i -= 2 {
		in[i] += in[i-2]
	}
	var tmp [18]int32
	for j := 0; j < 2; j++ {
		in1 := in[j:]
		t2 := in1[8] + in1[16] - in1[4]
		t3 := in1[0] + in1[12]>>1
		t1 := in1[0] - in1[12]
		tmp[j+6] = t1 - t2>>1
		tmp[j+16] = t1 + t2

		t0 := mulh(2*(in1[4]+in1[8]), c2)
		t1 = mulh(in1[8]-in1[16], -2*c8)
		t2 = mulh(2*(in1[4]+in1[16]), -c4)

		tmp[j+10] = t3 - t0 - t2
		tmp[j+2] = t3 + t0 + t1
		tmp[j+14] = t3 + t2 - t1

		tmp[j+4] = mulh(2*(in1[10]+in1[14]-in1[2]), -c3)
		t2 = mulh(2*(in1[2]+in1[10]), c1)
		t3 = mulh(in1[10]-in1[14], -2*c7)
		t0 = mulh(2*in1[6], c3)

		t1 = mulh(2*(in1[2]+in1[14]), -c5)

		tmp[j+0] = t2 + t3 + t0
		tmp[j+12] = t2 + t1 - t0
		tmp[j+8] = t3 - t1 - t0
	}

	const h = mdctBuf / 2
	for j, i := 0, 0; j < 4; j, i = j+1, i+4 {
		t0, t1 := tmp[i], tmp[i+2]
		s0, s2 := t1+t0, t1-t0
		t2, t3 := tmp[i+1], tmp[i+3]
		s1 := mulh(2*(t3+t2), icos36h[j])
		s3 := mull(t3-t2, icos36[8-j], fracBits)

		t0, t1 = s0+s1, s0-s1
		out[(9+j)*sbLimit] = mulh(t1, win[9+j]) + buf[4*(9+j)]
		out[(8-j)*sbLimit] = mulh(t1, win[8-j]) + buf[4*(8-j)]
		buf[4*(9+j)] = mulh(t0, win[h+9+j])
		buf[4*(8-j)] = mulh(t0, win[h+8-j])

		t0, t1 = s2+s3, s2-s3
		out[(17-j)*sbLimit] = mulh(t1, win[17-j]) + buf[4*(17-j)]
		out[j*sbLimit] = mulh(t1, win[j]) + buf[4*j]
		buf[4*(17-j)] = mulh(t0, win[h+17-j])
		buf[4*j] = mulh(t0, win[h+j])
	}

	s0 := tmp[16]
	s1 := mulh(2*tmp[17], icos36h[4])
	t0, t1 := s0+s1, s0-s1
	out[13*sbLimit] = mulh(t1, win[13]) + buf[4*13]
	out[4*sbLimit] = mulh(t1, win[4]) + buf[4*4]
	buf[4*13] = mulh(t0, win[h+13])
	buf[4*4] = mulh(t0, win[h+4])
}

// imdct36Blocks is ff_imdct36_blocks_fixed.
func imdct36Blocks(out, buf, in []int32, count int, switchPoint bool, blockType int) {
	for j := 0; j < count; j++ {
		w := blockType
		if switchPoint && j < 2 {
			w = 0
		}
		imdct36(out[j:], buf, in[18*j:], &mdctWin[w+4&-(j&1)])
		if j&3 != 3 {
			buf = buf[1:]
		} else {
			buf = buf[72-3:]
		}
	}
}

// imdct12 has in with a stride of 3.
func imdct12(out *[12]int32, in []int32) {
	in = in[:16]
	in0 := in[0]
	in1 := in[3] + in[0]
	in2 := in[6] + in[3]
	in3 := in[9] + in[6]
	in4 := in[12] + in[9]
	in5 := in[15] + in[12]
	in5 += in3
	in3 += in1

	in2 = mulh(2*in2, i12c3)
	in3 = mulh(4*in3, i12c3)

	t1 := in0 - in4
	t2 := mulh(2*(in1-in5), i12c4)

	out[7], out[10] = t1+t2, t1+t2
	out[1], out[4] = t1-t2, t1-t2

	in0 += in4 >> 1
	in4 = in0 + in2
	in5 += 2 * in1
	in1 = mulh(in5+in3, i12c5)
	out[8], out[9] = in4+in1, in4+in1
	out[2], out[3] = in4-in1, in4-in1

	in0 -= in2
	in5 = mulh(2*(in5-in3), i12c6)
	out[0], out[5] = in0-in5, in0-in5
	out[6], out[11] = in0+in5, in0+in5
}
