package kern

// VP9ConvH writes the w×h block at dst[do:], rows ds apart, filtered
// across with the eight taps f as vpx_convolve8_horiz_c does: each sample
// is clip((src[x-3]·f[0] + … + src[x+4]·f[7] + 64) >> 7) of the samples
// around the same position at src[so:], rows ss apart. With avg it is
// averaged into dst, rounding up, as vpx_convolve8_avg_horiz_c does. dst
// must not overlap src.
func VP9ConvH(dst []byte, do, ds int, src []byte, so, ss int, f *[8]int16, w, h int, avg bool) {
	if !vp9Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !vp9Inside(len(src), so, ss, w, h, 3, 4, 0, 0) {
		panic("kern: VP9ConvH outside its buffers")
	}
	if taps, ok := vp9Taps(f); ok && vp9MCAsm() && (w == 4 || w == 8 || w%16 == 0) && vp9Inside(len(src), so, ss, w, h, 3, 16, 0, 0) {
		vp9ConvH(&dst[do], ds, &src[so], ss, w, h, taps, vp9Avg(avg))
		return
	}
	vp9ConvHRef(dst, do, ds, src, so, ss, f, w, h, avg)
}

// VP9ConvV is VP9ConvH down the columns (vpx_convolve8_vert_c and
// vpx_convolve8_avg_vert_c), from three rows above each sample to four
// below it.
func VP9ConvV(dst []byte, do, ds int, src []byte, so, ss int, f *[8]int16, w, h int, avg bool) {
	if !vp9Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !vp9Inside(len(src), so, ss, w, h, 0, 0, 3, 4) {
		panic("kern: VP9ConvV outside its buffers")
	}
	if taps, ok := vp9Taps(f); ok && vp9MCAsm() && (w == 4 || w == 8 || w%16 == 0) && vp9Inside(len(src), so, ss, max(w, 8), h, 0, 0, 3, 4) {
		vp9ConvV(&dst[do], ds, &src[so], ss, w, h, taps, vp9Avg(avg))
		return
	}
	vp9ConvVRef(dst, do, ds, src, so, ss, f, w, h, avg)
}

// vp9Inside reports whether a w×h block at b[o:], rows stride apart, and
// reach samples before and after each row and rows above and below it,
// lies inside b.
func vp9Inside(n, o, stride, w, h, before, after, above, below int) bool {
	if w <= 0 || h <= 0 || w > 64 || h > 135 || stride < 0 {
		return false
	}
	first := o - above*stride - before
	last := o + (h-1+below)*stride + w + after
	return first >= 0 && last <= n
}

// vp9Taps packs f into bytes, tap 0 lowest, if the kernels can take it:
// every tap a signed byte, and the middle two, which the kernels add
// last, saturating, not negative. All of VP9's filters but the copy one
// are.
func vp9Taps(f *[8]int16) (uint64, bool) {
	var t uint64
	for i, v := range f {
		if v < -128 || v > 127 {
			return 0, false
		}
		t |= uint64(uint8(v)) << (8 * i)
	}
	return t, f[3] >= 0 && f[4] >= 0
}

func vp9Avg(avg bool) int {
	if avg {
		return 1
	}
	return 0
}

func vp9ConvHRef(dst []byte, do, ds int, src []byte, so, ss int, f *[8]int16, w, h int, avg bool) {
	f0, f1, f2, f3 := int(f[0]), int(f[1]), int(f[2]), int(f[3])
	f4, f5, f6, f7 := int(f[4]), int(f[5]), int(f[6]), int(f[7])
	for r := range h {
		s := src[so+r*ss-3:][:w+7]
		d := dst[do+r*ds:][:w]
		for c := range d {
			x := s[c : c+8 : c+8]
			d[c] = vp9Put(d[c], int(x[0])*f0+int(x[1])*f1+int(x[2])*f2+int(x[3])*f3+
				int(x[4])*f4+int(x[5])*f5+int(x[6])*f6+int(x[7])*f7, avg)
		}
	}
}

func vp9ConvVRef(dst []byte, do, ds int, src []byte, so, ss int, f *[8]int16, w, h int, avg bool) {
	f0, f1, f2, f3 := int(f[0]), int(f[1]), int(f[2]), int(f[3])
	f4, f5, f6, f7 := int(f[4]), int(f[5]), int(f[6]), int(f[7])
	for r := range h {
		o := so + (r-3)*ss
		d := dst[do+r*ds:][:w]
		n := len(d)
		s0, s1, s2, s3 := src[o:][:n], src[o+ss:][:n], src[o+2*ss:][:n], src[o+3*ss:][:n]
		s4, s5, s6, s7 := src[o+4*ss:][:n], src[o+5*ss:][:n], src[o+6*ss:][:n], src[o+7*ss:][:n]
		for c := range d {
			d[c] = vp9Put(d[c], int(s0[c])*f0+int(s1[c])*f1+int(s2[c])*f2+int(s3[c])*f3+
				int(s4[c])*f4+int(s5[c])*f5+int(s6[c])*f6+int(s7[c])*f7, avg)
		}
	}
}

func vp9Put(d byte, sum int, avg bool) byte {
	v := min(max((sum+64)>>7, 0), 255)
	if avg {
		v = (int(d) + v + 1) >> 1
	}
	return byte(v)
}
