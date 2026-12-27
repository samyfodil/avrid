package kern

// The AV1 motion compensation kernels predict a block of an 8-bit plane
// from a reference at a constant subpixel position, as dav1d's put_8tap_c,
// prep_8tap_c, put_c and prep_c do: in two passes through mid, a filter
// across into halfwords and one down. Their results are the arrays pred of
// the block inter prediction process of the AV1 specification (7.11.3.4)
// for steps of 1024, with the rounding of 8-bit samples (InterRound0 3,
// InterRound1 11 for a single prediction and 7 for a compound one).

// AV1Filters is Subpel_Filters of the AV1 specification halved, as dav1d's
// dav1d_mc_subpel_filters: every tap is even. The first index is the
// specification's interpolation filter, the second the position in 1/16
// sample.
var AV1Filters = [6][16][8]int8{
	{
		{0, 0, 0, 64, 0, 0, 0, 0},
		{0, 1, -3, 63, 4, -1, 0, 0},
		{0, 1, -5, 61, 9, -2, 0, 0},
		{0, 1, -6, 58, 14, -4, 1, 0},
		{0, 1, -7, 55, 19, -5, 1, 0},
		{0, 1, -7, 51, 24, -6, 1, 0},
		{0, 1, -8, 47, 29, -6, 1, 0},
		{0, 1, -7, 42, 33, -6, 1, 0},
		{0, 1, -7, 38, 38, -7, 1, 0},
		{0, 1, -6, 33, 42, -7, 1, 0},
		{0, 1, -6, 29, 47, -8, 1, 0},
		{0, 1, -6, 24, 51, -7, 1, 0},
		{0, 1, -5, 19, 55, -7, 1, 0},
		{0, 1, -4, 14, 58, -6, 1, 0},
		{0, 0, -2, 9, 61, -5, 1, 0},
		{0, 0, -1, 4, 63, -3, 1, 0},
	},
	{
		{0, 0, 0, 64, 0, 0, 0, 0},
		{0, 1, 14, 31, 17, 1, 0, 0},
		{0, 0, 13, 31, 18, 2, 0, 0},
		{0, 0, 11, 31, 20, 2, 0, 0},
		{0, 0, 10, 30, 21, 3, 0, 0},
		{0, 0, 9, 29, 22, 4, 0, 0},
		{0, 0, 8, 28, 23, 5, 0, 0},
		{0, -1, 8, 27, 24, 6, 0, 0},
		{0, -1, 7, 26, 26, 7, -1, 0},
		{0, 0, 6, 24, 27, 8, -1, 0},
		{0, 0, 5, 23, 28, 8, 0, 0},
		{0, 0, 4, 22, 29, 9, 0, 0},
		{0, 0, 3, 21, 30, 10, 0, 0},
		{0, 0, 2, 20, 31, 11, 0, 0},
		{0, 0, 2, 18, 31, 13, 0, 0},
		{0, 0, 1, 17, 31, 14, 1, 0},
	},
	{
		{0, 0, 0, 64, 0, 0, 0, 0},
		{-1, 1, -3, 63, 4, -1, 1, 0},
		{-1, 3, -6, 62, 8, -3, 2, -1},
		{-1, 4, -9, 60, 13, -5, 3, -1},
		{-2, 5, -11, 58, 19, -7, 3, -1},
		{-2, 5, -11, 54, 24, -9, 4, -1},
		{-2, 5, -12, 50, 30, -10, 4, -1},
		{-2, 5, -12, 45, 35, -11, 5, -1},
		{-2, 6, -12, 40, 40, -12, 6, -2},
		{-1, 5, -11, 35, 45, -12, 5, -2},
		{-1, 4, -10, 30, 50, -12, 5, -2},
		{-1, 4, -9, 24, 54, -11, 5, -2},
		{-1, 3, -7, 19, 58, -11, 5, -2},
		{-1, 3, -5, 13, 60, -9, 4, -1},
		{-1, 2, -3, 8, 62, -6, 3, -1},
		{0, 1, -1, 4, 63, -3, 1, -1},
	},
	{
		{0, 0, 0, 64, 0, 0, 0, 0},
		{0, 0, 0, 60, 4, 0, 0, 0},
		{0, 0, 0, 56, 8, 0, 0, 0},
		{0, 0, 0, 52, 12, 0, 0, 0},
		{0, 0, 0, 48, 16, 0, 0, 0},
		{0, 0, 0, 44, 20, 0, 0, 0},
		{0, 0, 0, 40, 24, 0, 0, 0},
		{0, 0, 0, 36, 28, 0, 0, 0},
		{0, 0, 0, 32, 32, 0, 0, 0},
		{0, 0, 0, 28, 36, 0, 0, 0},
		{0, 0, 0, 24, 40, 0, 0, 0},
		{0, 0, 0, 20, 44, 0, 0, 0},
		{0, 0, 0, 16, 48, 0, 0, 0},
		{0, 0, 0, 12, 52, 0, 0, 0},
		{0, 0, 0, 8, 56, 0, 0, 0},
		{0, 0, 0, 4, 60, 0, 0, 0},
	},
	{
		{0, 0, 0, 64, 0, 0, 0, 0},
		{0, 0, -2, 63, 4, -1, 0, 0},
		{0, 0, -4, 61, 9, -2, 0, 0},
		{0, 0, -5, 58, 14, -3, 0, 0},
		{0, 0, -6, 55, 19, -4, 0, 0},
		{0, 0, -6, 51, 24, -5, 0, 0},
		{0, 0, -7, 47, 29, -5, 0, 0},
		{0, 0, -6, 42, 33, -5, 0, 0},
		{0, 0, -6, 38, 38, -6, 0, 0},
		{0, 0, -5, 33, 42, -6, 0, 0},
		{0, 0, -5, 29, 47, -7, 0, 0},
		{0, 0, -5, 24, 51, -6, 0, 0},
		{0, 0, -4, 19, 55, -6, 0, 0},
		{0, 0, -3, 14, 58, -5, 0, 0},
		{0, 0, -2, 9, 61, -4, 0, 0},
		{0, 0, -1, 4, 63, -2, 0, 0},
	},
	{
		{0, 0, 0, 64, 0, 0, 0, 0},
		{0, 0, 15, 31, 17, 1, 0, 0},
		{0, 0, 13, 31, 18, 2, 0, 0},
		{0, 0, 11, 31, 20, 2, 0, 0},
		{0, 0, 10, 30, 21, 3, 0, 0},
		{0, 0, 9, 29, 22, 4, 0, 0},
		{0, 0, 8, 28, 23, 5, 0, 0},
		{0, 0, 7, 27, 24, 6, 0, 0},
		{0, 0, 6, 26, 26, 6, 0, 0},
		{0, 0, 6, 24, 27, 7, 0, 0},
		{0, 0, 5, 23, 28, 8, 0, 0},
		{0, 0, 4, 22, 29, 9, 0, 0},
		{0, 0, 3, 21, 30, 10, 0, 0},
		{0, 0, 2, 20, 31, 11, 0, 0},
		{0, 0, 2, 18, 31, 13, 0, 0},
		{0, 0, 1, 17, 31, 15, 0, 0},
	},
}

// AV1MidLen is the length of the mid AV1Put and AV1Prep take: room for
// the 135 rows of 128 halfwords a 128×128 block filters.
const AV1MidLen = 135 * 128

// AV1Put writes the w×h single prediction (w and h at most 128) at
// dst[do:], rows ds apart, of the block whose first sample is src[so:],
// rows ss apart, at (mx, my) 1/16 sample past it, filtered with the
// interpolation filters fx across and fy down: clip(Round2(pred, 0)) of
// 7.11.3.4, which reads three samples before and four after the block in
// each direction it filters.
func AV1Put(dst []byte, do, ds int, src []byte, so, ss, w, h, mx, my, fx, fy int, mid []int16) {
	av1MCCheck(len(src), so, ss, w, h, mx, my, fx, fy, len(mid))
	if !av1Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) {
		panic("kern: AV1Put outside its buffers")
	}
	av1Put(dst, do, ds, src, so, ss, w, h, mx, my, fx, fy, mid, av1Asm())
}

func av1Put(dst []byte, do, ds int, src []byte, so, ss, w, h, mx, my, fx, fy int, mid []int16, asm bool) {
	switch {
	case mx == 0 && my == 0:
		for r := range h {
			copy(dst[do+r*ds:do+r*ds+w], src[so+r*ss:so+r*ss+w])
		}
	case my == 0:
		av1H(mid, src, so, ss, w, h, &AV1Filters[fx][mx], asm)
		av1Pack(dst, do, ds, mid, w, h, asm)
	default:
		av1First(mid, src, so-3*ss, ss, w, h+7, mx, fx, asm)
		av1VPut(dst, do, ds, mid, w, h, &AV1Filters[fy][my], asm)
	}
}

// AV1Prep writes the w×h compound prediction of AV1Put's block to tmp,
// rows w apart: pred of 7.11.3.4 before its Round2 by InterPostRound,
// which the compound blends make.
func AV1Prep(tmp []int16, src []byte, so, ss, w, h, mx, my, fx, fy int, mid []int16) {
	av1MCCheck(len(src), so, ss, w, h, mx, my, fx, fy, len(mid))
	if len(tmp) < w*h {
		panic("kern: AV1Prep outside its buffers")
	}
	av1Prep(tmp, src, so, ss, w, h, mx, my, fx, fy, mid, av1Asm())
}

func av1Prep(tmp []int16, src []byte, so, ss, w, h, mx, my, fx, fy int, mid []int16, asm bool) {
	if my == 0 {
		av1First(tmp, src, so, ss, w, h, mx, fx, asm)
		return
	}
	av1First(mid, src, so-3*ss, ss, w, h+7, mx, fx, asm)
	av1VPrep(tmp, mid, w, h, &AV1Filters[fy][my], asm)
}

func av1MCCheck(n, so, ss, w, h, mx, my, fx, fy, midLen int) {
	if w <= 0 || h <= 0 || w > 128 || h > 128 || uint(mx) > 15 || uint(my) > 15 ||
		uint(fx) > 5 || uint(fy) > 5 || midLen < AV1MidLen {
		panic("kern: AV1 motion compensation arguments")
	}
	before, after, above, below := 0, 0, 0, 0
	if mx != 0 {
		before, after = 3, 4
	}
	if my != 0 {
		above, below = 3, 4
	}
	if !av1Inside(n, so, ss, w, h, before, after, above, below) {
		panic("kern: AV1 motion compensation outside its buffers")
	}
}

// av1Inside reports whether a w×h block at b[o:], rows stride apart, and
// reach samples before and after each row and rows above and below it,
// lies inside b.
func av1Inside(n, o, stride, w, h, before, after, above, below int) bool {
	if stride < 0 {
		return false
	}
	first := o - above*stride - before
	last := o + (h-1+below)*stride + w + after
	return first >= 0 && last <= n
}

// av1First filters rows of src across into dst, or scales them up by 16
// where mx is 0, the identity filter of 8-bit samples.
func av1First(dst []int16, src []byte, so, ss, w, rows, mx, fx int, asm bool) {
	if mx == 0 {
		av1Up(dst, src, so, ss, w, rows, asm)
	} else {
		av1H(dst, src, so, ss, w, rows, &AV1Filters[fx][mx], asm)
	}
}

// av1H filters rows of src across with f: Round2(sum, 2) of the halved
// taps, InterRound0 of the full ones.
func av1H(dst []int16, src []byte, so, ss, w, rows int, f *[8]int8, asm bool) {
	if asm && w%4 == 0 && av1Inside(len(src), so, ss, w, rows, 3, 16, 0, 0) {
		n := av1ChunkRows(w)
		for r := 0; r < rows; r += n {
			av1MCH(&dst[r*w], &src[so+r*ss], ss, w, min(n, rows-r), f)
		}
		return
	}
	av1HRef(dst, src, so, ss, w, rows, f)
}

// av1ChunkRows is how many rows of w samples a kernel call takes.
func av1ChunkRows(w int) int {
	return max(1, 4096/w)
}

func av1HRef(dst []int16, src []byte, so, ss, w, rows int, f *[8]int8) {
	f0, f1, f2, f3 := int(f[0]), int(f[1]), int(f[2]), int(f[3])
	f4, f5, f6, f7 := int(f[4]), int(f[5]), int(f[6]), int(f[7])
	for r := range rows {
		s := src[so+r*ss-3:][:w+7]
		d := dst[r*w:][:w]
		for c := range d {
			x := s[c : c+8 : c+8]
			sum := int(x[0])*f0 + int(x[1])*f1 + int(x[2])*f2 + int(x[3])*f3 +
				int(x[4])*f4 + int(x[5])*f5 + int(x[6])*f6 + int(x[7])*f7
			d[c] = int16((sum + 2) >> 2)
		}
	}
}

// av1Up scales rows of src up by 16.
func av1Up(dst []int16, src []byte, so, ss, w, rows int, asm bool) {
	if asm && w%4 == 0 && av1Inside(len(src), so, ss, w, rows, 0, 16, 0, 0) {
		n := av1ChunkRows(w)
		for r := 0; r < rows; r += n {
			av1MCUp(&dst[r*w], &src[so+r*ss], ss, w, min(n, rows-r))
		}
		return
	}
	av1UpRef(dst, src, so, ss, w, rows)
}

func av1UpRef(dst []int16, src []byte, so, ss, w, rows int) {
	for r := range rows {
		s := src[so+r*ss:][:w]
		d := dst[r*w:][:w]
		for c := range d {
			d[c] = int16(s[c]) << 4
		}
	}
}

// av1Pack writes clip(Round2(mid, 4)).
func av1Pack(dst []byte, do, ds int, mid []int16, w, h int, asm bool) {
	if asm && w%4 == 0 {
		n := av1ChunkRows(w)
		for r := 0; r < h; r += n {
			av1MCPack(&dst[do+r*ds], ds, &mid[r*w], w, min(n, h-r))
		}
		return
	}
	av1PackRef(dst, do, ds, mid, w, h)
}

func av1PackRef(dst []byte, do, ds int, mid []int16, w, h int) {
	for r := range h {
		m := mid[r*w:][:w]
		d := dst[do+r*ds:][:w]
		for c := range d {
			d[c] = av1Clip8((int(m[c]) + 8) >> 4)
		}
	}
}

// av1VPut filters the h+7 rows of mid down with f into dst:
// clip(Round2(sum, 10)) of the halved taps.
func av1VPut(dst []byte, do, ds int, mid []int16, w, h int, f *[8]int8, asm bool) {
	if asm && w%4 == 0 {
		n := av1ChunkRows(8 * w)
		for r := 0; r < h; r += n {
			av1MCVPut(&dst[do+r*ds], ds, &mid[r*w], w, min(n, h-r), f)
		}
		return
	}
	av1VPutRef(dst, do, ds, mid, w, h, f)
}

func av1VPutRef(dst []byte, do, ds int, mid []int16, w, h int, f *[8]int8) {
	f0, f1, f2, f3 := int(f[0]), int(f[1]), int(f[2]), int(f[3])
	f4, f5, f6, f7 := int(f[4]), int(f[5]), int(f[6]), int(f[7])
	for r := range h {
		m := mid[r*w:][:8*w]
		d := dst[do+r*ds:][:w]
		for c := range d {
			sum := int(m[c])*f0 + int(m[w+c])*f1 + int(m[2*w+c])*f2 + int(m[3*w+c])*f3 +
				int(m[4*w+c])*f4 + int(m[5*w+c])*f5 + int(m[6*w+c])*f6 + int(m[7*w+c])*f7
			d[c] = av1Clip8((sum + 512) >> 10)
		}
	}
}

// av1VPrep filters the h+7 rows of mid down with f into tmp: Round2(sum,
// 6) of the halved taps.
func av1VPrep(tmp []int16, mid []int16, w, h int, f *[8]int8, asm bool) {
	if asm && w%4 == 0 {
		n := av1ChunkRows(8 * w)
		for r := 0; r < h; r += n {
			av1MCVPrep(&tmp[r*w], &mid[r*w], w, min(n, h-r), f)
		}
		return
	}
	av1VPrepRef(tmp, mid, w, h, f)
}

func av1VPrepRef(tmp []int16, mid []int16, w, h int, f *[8]int8) {
	f0, f1, f2, f3 := int(f[0]), int(f[1]), int(f[2]), int(f[3])
	f4, f5, f6, f7 := int(f[4]), int(f[5]), int(f[6]), int(f[7])
	for r := range h {
		m := mid[r*w:][:8*w]
		d := tmp[r*w:][:w]
		for c := range d {
			sum := int(m[c])*f0 + int(m[w+c])*f1 + int(m[2*w+c])*f2 + int(m[3*w+c])*f3 +
				int(m[4*w+c])*f4 + int(m[5*w+c])*f5 + int(m[6*w+c])*f6 + int(m[7*w+c])*f7
			d[c] = int16((sum + 32) >> 6)
		}
	}
}

// AV1Avg writes the w×h COMPOUND_AVERAGE blend of the compound
// predictions t0 and t1, rows w apart, at dst[do:], rows ds apart:
// clip(Round2(t0 + t1, 5)) (7.11.3.1), as dav1d's avg_c.
func AV1Avg(dst []byte, do, ds int, t0, t1 []int16, w, h int) {
	if w <= 0 || h <= 0 || len(t0) < w*h || len(t1) < w*h || !av1Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) {
		panic("kern: AV1Avg outside its buffers")
	}
	av1Avg(dst, do, ds, t0, t1, w, h, av1Asm())
}

func av1Avg(dst []byte, do, ds int, t0, t1 []int16, w, h int, asm bool) {
	if asm && w%4 == 0 {
		n := av1ChunkRows(w)
		for r := 0; r < h; r += n {
			av1MCAvg(&dst[do+r*ds], ds, &t0[r*w], &t1[r*w], w, min(n, h-r))
		}
		return
	}
	av1AvgRef(dst, do, ds, t0, t1, w, h)
}

func av1AvgRef(dst []byte, do, ds int, t0, t1 []int16, w, h int) {
	for r := range h {
		a := t0[r*w:][:w]
		b := t1[r*w:][:w]
		d := dst[do+r*ds:][:w]
		for c := range d {
			d[c] = av1Clip8((int(a[c]) + int(b[c]) + 16) >> 5)
		}
	}
}

// AV1WAvg writes the COMPOUND_DISTANCE blend of t0 and t1 with FwdWeight
// fwd and BckWeight 16 - fwd: clip(Round2(fwd·t0 + (16-fwd)·t1, 8))
// (7.11.3.1), as dav1d's w_avg_c.
func AV1WAvg(dst []byte, do, ds int, t0, t1 []int16, w, h, fwd int) {
	if w <= 0 || h <= 0 || uint(fwd) > 16 || len(t0) < w*h || len(t1) < w*h || !av1Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) {
		panic("kern: AV1WAvg outside its buffers")
	}
	av1WAvg(dst, do, ds, t0, t1, w, h, fwd, av1Asm())
}

func av1WAvg(dst []byte, do, ds int, t0, t1 []int16, w, h, fwd int, asm bool) {
	if asm && w%4 == 0 {
		n := av1ChunkRows(w)
		for r := 0; r < h; r += n {
			av1MCWAvg(&dst[do+r*ds], ds, &t0[r*w], &t1[r*w], w, min(n, h-r), fwd)
		}
		return
	}
	av1WAvgRef(dst, do, ds, t0, t1, w, h, fwd)
}

func av1WAvgRef(dst []byte, do, ds int, t0, t1 []int16, w, h, fwd int) {
	bck := 16 - fwd
	for r := range h {
		a := t0[r*w:][:w]
		b := t1[r*w:][:w]
		d := dst[do+r*ds:][:w]
		for c := range d {
			d[c] = av1Clip8((int(a[c])*fwd + int(b[c])*bck + 128) >> 8)
		}
	}
}

func av1Clip8(v int) byte {
	return byte(min(max(v, 0), 255))
}
