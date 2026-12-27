package kern

// VP8's subpixel filters by eighth of a sample: the six-tap ones
// (libvpx's vp8_sub_pel_filters) and the bilinear ones
// (vp8_bilinear_filters).
var (
	vp8SixTaps = [8][6]int32{
		{0, 0, 128, 0, 0, 0},
		{0, -6, 123, 12, -1, 0},
		{2, -11, 108, 36, -8, 1},
		{0, -9, 93, 50, -6, 0},
		{3, -16, 77, 77, -16, 3},
		{0, -6, 50, 93, -9, 0},
		{1, -8, 36, 108, -11, 2},
		{0, -1, 12, 123, -6, 0},
	}
	vp8BilinearTaps = [8][2]int32{
		{128, 0}, {112, 16}, {96, 32}, {80, 48}, {64, 64}, {48, 80}, {32, 96}, {16, 112},
	}
)

// VP8InterTmp is the size of the scratch VP8SixTap and VP8Bilinear take:
// the rows of a 16×16 block's horizontal pass.
const VP8InterTmp = 21 * 16

// VP8SixTap sets the w×h block at dst, rows ds apart, to the block at
// src[so], rows ss apart, moved fx/8 of a sample right and fy/8 down by
// VP8's six-tap filters, as libvpx's vp8_sixtap_predict16x16_c and its
// 8x8, 8x4 and 4x4 versions do: a horizontal pass over the h+5 rows from
// two above the block to three below it into tmp, each sample rounded and
// clamped to 8 bits, then a vertical pass. A pass whose offset is 0, the
// identity, is skipped, and with both 0 the block is copied. w is 4, 8 or
// 16 and h from 1 to 16; src holds the samples from two rows above and two
// columns left of the block to three rows below and three columns right of
// it, and dst does not overlap src.
func VP8SixTap(dst []byte, ds int, src []byte, so, ss, fx, fy, w, h int, tmp *[VP8InterTmp]byte) {
	if !vp8InterInside(len(dst), ds, len(src), so, ss, w, h, 2, 3) || uint(fx) > 7 || uint(fy) > 7 {
		panic("kern: VP8SixTap outside its buffers")
	}
	switch {
	case fx == 0 && fy == 0:
		vp8copy(&dst[0], ds, &src[so], ss, w, h)
	case vp8InterAsm():
		vp8sixtap(&dst[0], ds, &src[so], ss, fx, fy, w, h, &tmp[0])
	default:
		vp8SixTapRef(dst, ds, src, so, ss, fx, fy, w, h, tmp)
	}
}

// VP8Bilinear is VP8SixTap with VP8's bilinear filters, as libvpx's
// vp8_bilinear_predict16x16_c and its smaller versions: the horizontal
// pass covers the h+1 rows from the block's first, and src needs the
// samples from the block to one row below and one column right of it.
func VP8Bilinear(dst []byte, ds int, src []byte, so, ss, fx, fy, w, h int, tmp *[VP8InterTmp]byte) {
	if !vp8InterInside(len(dst), ds, len(src), so, ss, w, h, 0, 1) || uint(fx) > 7 || uint(fy) > 7 {
		panic("kern: VP8Bilinear outside its buffers")
	}
	switch {
	case fx == 0 && fy == 0:
		vp8copy(&dst[0], ds, &src[so], ss, w, h)
	case vp8InterAsm():
		vp8bilinear(&dst[0], ds, &src[so], ss, fx, fy, w, h, &tmp[0])
	default:
		vp8BilinearRef(dst, ds, src, so, ss, fx, fy, w, h, tmp)
	}
}

// vp8InterInside reports whether a w×h block fits in dst and, with the
// before rows and columns before it and after after it, in src.
func vp8InterInside(nd, ds, ns, so, ss, w, h, before, after int) bool {
	ok := (w == 4 || w == 8 || w == 16) && uint(h-1) < 16 && ds >= w && uint(ss-1) < uint(ns) && uint(so) <= uint(ns)
	return ok && (h == 1 || ds <= nd) && (h-1)*ds+w <= nd && so >= before*ss+before && so+(h-1+after)*ss+w+after <= ns
}

func vp8SixTapRef(dst []byte, ds int, src []byte, so, ss, fx, fy, w, h int, tmp *[VP8InterTmp]byte) {
	if fy == 0 {
		vp8SixTapH(dst, ds, src, so, ss, &vp8SixTaps[fx], w, h)
		return
	}
	if fx == 0 {
		vp8SixTapV(dst, ds, src, so, ss, &vp8SixTaps[fy], w, h)
		return
	}
	t := tmp[:(h+5)*w]
	vp8SixTapH(t, w, src, so-2*ss, ss, &vp8SixTaps[fx], w, h+5)
	vp8SixTapV(dst, ds, t, 2*w, w, &vp8SixTaps[fy], w, h)
}

func vp8SixTapH(dst []byte, ds int, src []byte, so, ss int, f *[6]int32, w, h int) {
	for j := range h {
		s := src[so+j*ss-2 : so+j*ss+w+3]
		o := dst[j*ds : j*ds+w]
		for i := range o {
			t := int32(s[i])*f[0] + int32(s[i+1])*f[1] + int32(s[i+2])*f[2] +
				int32(s[i+3])*f[3] + int32(s[i+4])*f[4] + int32(s[i+5])*f[5]
			o[i] = clamp255((t + 64) >> 7)
		}
	}
}

func vp8SixTapV(dst []byte, ds int, src []byte, so, ss int, f *[6]int32, w, h int) {
	for j := range h {
		o := dst[j*ds : j*ds+w]
		b := so + j*ss
		for i := range o {
			t := int32(src[b+i-2*ss])*f[0] + int32(src[b+i-ss])*f[1] + int32(src[b+i])*f[2] +
				int32(src[b+i+ss])*f[3] + int32(src[b+i+2*ss])*f[4] + int32(src[b+i+3*ss])*f[5]
			o[i] = clamp255((t + 64) >> 7)
		}
	}
}

func vp8BilinearRef(dst []byte, ds int, src []byte, so, ss, fx, fy, w, h int, tmp *[VP8InterTmp]byte) {
	hf, vf := &vp8BilinearTaps[fx], &vp8BilinearTaps[fy]
	if fy == 0 {
		vp8BilinearH(dst, ds, src, so, ss, hf, w, h)
		return
	}
	if fx == 0 {
		vp8BilinearV(dst, ds, src, so, ss, vf, w, h)
		return
	}
	t := tmp[:(h+1)*w]
	vp8BilinearH(t, w, src, so, ss, hf, w, h+1)
	vp8BilinearV(dst, ds, t, 0, w, vf, w, h)
}

func vp8BilinearH(dst []byte, ds int, src []byte, so, ss int, f *[2]int32, w, h int) {
	for j := range h {
		s := src[so+j*ss : so+j*ss+w+1]
		o := dst[j*ds : j*ds+w]
		for i := range o {
			o[i] = uint8((int32(s[i])*f[0] + int32(s[i+1])*f[1] + 64) >> 7)
		}
	}
}

func vp8BilinearV(dst []byte, ds int, src []byte, so, ss int, f *[2]int32, w, h int) {
	for j := range h {
		a := src[so+j*ss : so+j*ss+w]
		b := src[so+(j+1)*ss : so+(j+1)*ss+w]
		o := dst[j*ds : j*ds+w]
		for i := range o {
			o[i] = uint8((int32(a[i])*f[0] + int32(b[i])*f[1] + 64) >> 7)
		}
	}
}
