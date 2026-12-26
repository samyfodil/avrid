package kern

// Image decoding kernels: PNG unfiltering, premultiplication, the JPEG
// inverse DCT, chroma upsampling and YCbCr to RGBA conversion.

// UnfilterUp reverses PNG filter type 2 in place: row[i] += prev[i].
func UnfilterUp(row, prev []byte) {
	prev = prev[:len(row)]
	n := len(row) &^ 15
	for i := 0; i < n; i += 16 * chunk {
		unfilterUp16(&row[i], &prev[i], min(16*chunk, n-i))
	}
	for i := n; i < len(row); i++ {
		row[i] += prev[i]
	}
}

// Sub, Average and Paeth depend on the reconstructed pixel to the left, so
// they run one pixel at a time with the pixel's channels in parallel. The
// kernels take whole pixels of 3, 4, 6 or 8 bytes after the first and before
// the last, loading 4 or 8 bytes at a time (so they may read into the next
// pixel, never past the row) and storing exactly bpp bytes.

func vectorBpp(bpp int) bool { return bpp == 3 || bpp == 4 || bpp == 6 || bpp == 8 }

// innerPixels is the range [1, last) of pixels a kernel handles in a row of
// n bytes, or 0 if the row is too short to bother.
func innerPixels(n, bpp int) int {
	if !vectorBpp(bpp) || n < 4*bpp {
		return 0
	}
	return n/bpp - 2
}

// UnfilterSub reverses PNG filter type 1 in place: row[i] += row[i-bpp].
func UnfilterSub(row []byte, bpp int) {
	start := bpp
	if m := innerPixels(len(row), bpp); m > 0 {
		for i := 0; i < m; i += chunk {
			unfilterSub1(&row[(1+i)*bpp], min(chunk, m-i), bpp)
		}
		start = (1 + m) * bpp
	}
	subRef(row, bpp, start)
}

// UnfilterAverage reverses PNG filter type 3 in place:
// row[i] += (row[i-bpp] + prev[i]) / 2.
func UnfilterAverage(row, prev []byte, bpp int) {
	prev = prev[:len(row)]
	start := 0
	if m := innerPixels(len(row), bpp); m > 0 {
		avgRef(row, prev, bpp, 0, bpp)
		for i := 0; i < m; i += chunk {
			unfilterAvg1(&row[(1+i)*bpp], &prev[(1+i)*bpp], min(chunk, m-i), bpp)
		}
		start = (1 + m) * bpp
	}
	avgRef(row, prev, bpp, start, len(row))
}

// UnfilterPaeth reverses PNG filter type 4 in place.
func UnfilterPaeth(row, prev []byte, bpp int) {
	prev = prev[:len(row)]
	start := 0
	if m := innerPixels(len(row), bpp); m > 0 {
		paethRef(row, prev, bpp, 0, bpp)
		for i := 0; i < m; i += chunk {
			unfilterPaeth1(&row[(1+i)*bpp], &prev[(1+i)*bpp], min(chunk, m-i), bpp)
		}
		start = (1 + m) * bpp
	}
	paethRef(row, prev, bpp, start, len(row))
}

// Premultiply scales the color of straight-alpha RGBA pixels by their alpha,
// round(c*a/255).
func Premultiply(px []byte) {
	n := len(px) / 32 * 8
	for i := 0; i < n; i += chunk {
		premul8(&px[4*i], min(chunk, n-i))
	}
	premulRef(px[4*n:])
}

// IDCT dequantizes len(coef)/64 8x8 blocks of DCT coefficients (natural
// order) by q, inverse transforms them and writes block i's samples, level
// shifted and clamped to 0..255, to the 8x8 bytes at dst[8*i:] with rows
// stride apart. It gives what libjpeg's accurate integer IDCT gives (jidctint,
// the Loeffler-Ligtenberg-Moschytz algorithm with 13-bit constants), computed in
// 16-bit lanes with 32-bit products: identical to libjpeg for valid input,
// and wrapping or saturating where idctRef says for invalid input.
func IDCT(dst []byte, stride int, coef []int16, q *[64]uint16) {
	n := len(coef) / 64
	if n == 0 {
		return
	}
	if stride < 8*n || len(dst) < 7*stride+8*n {
		panic("kern: IDCT output outside dst")
	}
	var ws [256]int16
	for i := 0; i < n; i += chunk / 64 {
		idct8(&dst[8*i], stride, &coef[64*i], q, min(chunk/64, n-i), &ws)
	}
}

// UpsampleH2 doubles a row of chroma horizontally with libjpeg's fancy
// (triangle) filter, each output 3/4 the nearer sample and 1/4 the farther,
// the edge samples repeated: len(dst) == 2*len(src).
func UpsampleH2(dst, src []byte) {
	n := len(src)
	dst = dst[:2*n]
	if n == 0 {
		return
	}
	upH2Ref(dst, src, 0, 1)
	m := 0
	if n >= 18 {
		m = (n - 2) &^ 15
		for i := 0; i < m; i += chunk {
			upH2(&dst[2+2*i], &src[1+i], min(chunk, m-i))
		}
	}
	upH2Ref(dst, src, 1+m, n)
}

// UpsampleV2 doubles chroma vertically: dst[i] = (3*near[i] + far[i] + bias) >> 2,
// where near is the closer input row; libjpeg's bias is 1 for the upper
// output row and 2 for the lower.
func UpsampleV2(dst, near, far []byte, bias int) {
	n := len(dst)
	near, far = near[:n], far[:n]
	m := n &^ 15
	for i := 0; i < m; i += chunk {
		upV2(&dst[i], &near[i], &far[i], min(chunk, m-i), bias&3)
	}
	upV2Ref(dst[m:], near[m:], far[m:], bias&3)
}

// UpsampleH2V2 doubles chroma both ways with libjpeg's fancy filter: column
// sums c = 3*near + far, then dst[2i] = (3c[i] + c[i-1] + 8) >> 4 and
// dst[2i+1] = (3c[i] + c[i+1] + 7) >> 4, edges repeated.
// len(dst) == 2*len(near).
func UpsampleH2V2(dst, near, far []byte) {
	n := len(near)
	dst, far = dst[:2*n], far[:n]
	if n == 0 {
		return
	}
	upH2V2Ref(dst, near, far, 0, 1)
	m := 0
	if n >= 18 {
		m = (n - 2) &^ 15
		for i := 0; i < m; i += chunk {
			upH2V2(&dst[2+2*i], &near[1+i], &far[1+i], min(chunk, m-i))
		}
	}
	upH2V2Ref(dst, near, far, 1+m, n)
}

// YCbCrToRGBA converts full-resolution rows of JPEG YCbCr to opaque RGBA
// with libjpeg's 16-bit fixed-point arithmetic: len(dst) == 4*len(y).
func YCbCrToRGBA(dst, y, cb, cr []byte) {
	n := len(y)
	dst, cb, cr = dst[:4*n], cb[:n], cr[:n]
	m := n &^ 7
	for i := 0; i < m; i += chunk {
		ycc8(&dst[4*i], &y[i], &cb[i], &cr[i], min(chunk, m-i))
	}
	yccRef(dst[4*m:], y[m:], cb[m:], cr[m:])
}

// ExpandRGB sets the pixels of dst to the RGB triples of src, with alpha
// 255: len(dst) == 4*len(src)/3.
func ExpandRGB(dst, src []byte) {
	n := len(src) / 3
	dst, src = dst[:4*n], src[:3*n]
	m := 0
	if expandAsm {
		m = n &^ 15
		for i := 0; i < m; i += chunk {
			expandRGB16(&dst[4*i], &src[3*i], min(chunk, m-i))
		}
	}
	expandRGBRef(dst[4*m:], src[3*m:])
}

// ── references ─────────────────────────────────────────────────────────────

func expandRGBRef(dst, src []byte) {
	for i := 0; 3*i+2 < len(src); i++ {
		dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = src[3*i], src[3*i+1], src[3*i+2], 255
	}
}

// subRef reverses Sub from byte start on.
func subRef(row []byte, bpp, start int) {
	for i := max(start, bpp); i < len(row); i++ {
		row[i] += row[i-bpp]
	}
}

// avgRef reverses Average on bytes [start, end).
func avgRef(row, prev []byte, bpp, start, end int) {
	for i := start; i < end; i++ {
		var a int
		if i >= bpp {
			a = int(row[i-bpp])
		}
		row[i] += byte((a + int(prev[i])) >> 1)
	}
}

// paethRef reverses Paeth on bytes [start, end).
func paethRef(row, prev []byte, bpp, start, end int) {
	for i := start; i < end; i++ {
		var a, c int
		if i >= bpp {
			a, c = int(row[i-bpp]), int(prev[i-bpp])
		}
		b := int(prev[i])
		pa, pb, pc := abs(b-c), abs(a-c), abs(a+b-2*c)
		switch {
		case pa <= pb && pa <= pc:
		case pb <= pc:
			a = b
		default:
			a = c
		}
		row[i] += byte(a)
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func premulRef(px []byte) {
	for i := 0; i+4 <= len(px); i += 4 {
		a := uint32(px[i+3])
		px[i] = byte(div255(uint32(px[i]) * a))
		px[i+1] = byte(div255(uint32(px[i+1]) * a))
		px[i+2] = byte(div255(uint32(px[i+2]) * a))
	}
}

// Fixed-point constants of the islow IDCT (13 fractional bits).
const (
	fix0298 = 2446
	fix0390 = 3196
	fix0541 = 4433
	fix0765 = 6270
	fix0899 = 7373
	fix1175 = 9633
	fix1501 = 12299
	fix1847 = 15137
	fix1961 = 16069
	fix2053 = 16819
	fix2562 = 20995
	fix3072 = 25172
)

func sat16(x int32) int16 { return int16(max(-32768, min(32767, x))) }

// idct1D is one 8-point pass over in (16-bit lanes), returning the eight
// 32-bit sums before descaling. The sums of two inputs that the vector
// kernels form in 16-bit lanes wrap the same way here.
func idct1D(in *[8]int16) [8]int32 {
	m := func(a, b int16, ka, kb int32) int32 { return int32(a)*ka + int32(b)*kb }
	tmp3 := m(in[2], in[6], fix0541+fix0765, fix0541)
	tmp2 := m(in[2], in[6], fix0541, fix0541-fix1847)
	tmp0 := m(in[0], in[4], 8192, 8192)
	tmp1 := m(in[0], in[4], 8192, -8192)
	t10, t13 := tmp0+tmp3, tmp0-tmp3
	t11, t12 := tmp1+tmp2, tmp1-tmp2

	z3, z4 := in[7]+in[3], in[5]+in[1]
	z3m := m(z3, z4, fix1175-fix1961, fix1175)
	z4m := m(z3, z4, fix1175, fix1175-fix0390)
	o0 := m(in[7], in[1], fix0298-fix0899, -fix0899) + z3m
	o3 := m(in[7], in[1], -fix0899, fix1501-fix0899) + z4m
	o1 := m(in[5], in[3], fix2053-fix2562, -fix2562) + z4m
	o2 := m(in[5], in[3], -fix2562, fix3072-fix2562) + z3m
	return [8]int32{t10 + o3, t11 + o2, t12 + o1, t13 + o0, t13 - o0, t12 - o1, t11 - o2, t10 - o3}
}

// idctRef is the exact definition IDCT implements for one block: products
// q*coef wrap to 16 bits, the column pass rounds and saturates to 16 bits,
// the row pass rounds, and the sample saturates to 0..255.
func idctRef(dst []byte, stride int, coef []int16, q *[64]uint16) {
	var ws [64]int16
	for x := range 8 {
		var col [8]int16
		for y := range 8 {
			col[y] = int16(uint16(coef[8*y+x]) * q[8*y+x])
		}
		out := idct1D(&col)
		for y := range 8 {
			ws[8*y+x] = sat16((out[y] + 1<<10) >> 11)
		}
	}
	for y := range 8 {
		out := idct1D((*[8]int16)(ws[8*y:]))
		for x := range 8 {
			v := int32(sat16((out[x]+1<<17)>>18)) + 128
			dst[y*stride+x] = byte(max(0, min(255, v)))
		}
	}
}

// upH2Ref writes output pixels 2i and 2i+1 for i in [start, end).
func upH2Ref(dst, src []byte, start, end int) {
	n := len(src)
	for i := start; i < end; i++ {
		l, r := src[max(i-1, 0)], src[min(i+1, n-1)]
		s := 3 * int(src[i])
		dst[2*i] = byte((s + int(l) + 1) >> 2)
		dst[2*i+1] = byte((s + int(r) + 2) >> 2)
	}
}

func upV2Ref(dst, near, far []byte, bias int) {
	for i := range dst {
		dst[i] = byte((3*int(near[i]) + int(far[i]) + bias) >> 2)
	}
}

// upH2V2Ref writes output pixels 2i and 2i+1 for i in [start, end).
func upH2V2Ref(dst, near, far []byte, start, end int) {
	n := len(near)
	col := func(i int) int {
		i = max(0, min(n-1, i))
		return 3*int(near[i]) + int(far[i])
	}
	for i := start; i < end; i++ {
		c := 3 * col(i)
		dst[2*i] = byte((c + col(i-1) + 8) >> 4)
		dst[2*i+1] = byte((c + col(i+1) + 7) >> 4)
	}
}

func clamp255(v int32) byte { return byte(max(0, min(255, v))) }

func yccRef(dst, y, cb, cr []byte) {
	for i := range y {
		yy := int32(y[i])
		b, r := int32(cb[i])-128, int32(cr[i])-128
		dst[4*i] = clamp255(yy + (91881*r+32768)>>16)
		dst[4*i+1] = clamp255(yy + (-22554*b-46802*r+32768)>>16)
		dst[4*i+2] = clamp255(yy + (116130*b+32768)>>16)
		dst[4*i+3] = 255
	}
}
