package kern

// VP8 and WebP pixel kernels, each computing exactly what libwebp's C code
// does.

// FancyUpsample doubles the chroma row near to len(out) samples as libwebp's
// fancy upsampler does, far being the chroma row on the other side of the
// output row (near itself at the top and bottom of the image). Inner samples
// mix the four nearest chroma samples 9:3:3:1 in libwebp's two rounding
// steps; the first and, for an even width, the last take 3:1 of near and
// far. near and far need (len(out)+1)/2 samples.
func FancyUpsample(out, near, far []byte) {
	w := len(out)
	if w == 0 {
		return
	}
	h := (w + 1) / 2
	near, far = near[:h], far[:h]
	fancyEdges(out, near, far)
	pairs := (w - 1) >> 1
	m := pairs &^ 7
	for k := 0; k < m; k += chunk {
		fancy8(&out[2*k+1], &near[k], &far[k], min(chunk, m-k))
	}
	fancyPairs(out, near, far, m+1, pairs)
}

func fancyRef(out, near, far []byte) {
	if len(out) == 0 {
		return
	}
	fancyEdges(out, near, far)
	fancyPairs(out, near, far, 1, (len(out)-1)>>1)
}

func fancyEdges(out, near, far []byte) {
	w := len(out)
	out[0] = uint8((3*int(near[0]) + int(far[0]) + 2) >> 2)
	if w&1 == 0 {
		l := w/2 - 1
		out[w-1] = uint8((3*int(near[l]) + int(far[l]) + 2) >> 2)
	}
}

// fancyPairs sets out[2k-1] and out[2k] for k from first to last.
func fancyPairs(out, near, far []byte, first, last int) {
	for k := first; k <= last; k++ {
		n0, n1, f0, f1 := int(near[k-1]), int(near[k]), int(far[k-1]), int(far[k])
		avg := n0 + n1 + f0 + f1 + 8
		d12 := (avg + 2*(n1+f0)) >> 3
		d03 := (avg + 2*(n0+f1)) >> 3
		out[2*k-1] = uint8((d12 + n0) >> 1)
		out[2*k] = uint8((d03 + n1) >> 1)
	}
}

// YUVToRGBA sets the pixels of out to the colors of the samples y, u and v,
// converted as libwebp's VP8YuvToRgb does (BT.601 in 14-bit fixed point),
// with alpha 255. u and v need len(y) samples and out 4*len(y) bytes.
func YUVToRGBA(out, y, u, v []byte) {
	n := len(y)
	out, u, v = out[:4*n], u[:n], v[:n]
	m := n &^ 7
	for i := 0; i < m; i += chunk {
		yuv8(&out[4*i], &y[i], &u[i], &v[i], min(chunk, m-i))
	}
	yuvRef(out[4*m:], y[m:], u[m:], v[m:])
}

func yuvRef(out, y, u, v []byte) {
	for i := range y {
		yy := int(y[i]) * 19077 >> 8
		uu, vv := int(u[i]), int(v[i])
		out[4*i] = yuvClip(yy + vv*26149>>8 - 14234)
		out[4*i+1] = yuvClip(yy - uu*6419>>8 - vv*13320>>8 + 8708)
		out[4*i+2] = yuvClip(yy + uu*33050>>8 - 17685)
		out[4*i+3] = 255
	}
}

func yuvClip(v int) uint8 { return uint8(max(0, min(255, v>>6))) }

// VP8IDCT adds the inverse transform of the 4x4 coefficients c to the 4x4
// samples at dst, rows stride apart, clamping to 0..255: libwebp's
// TransformOne, a vertical then a horizontal pass in int32 arithmetic that
// wraps as Go's does. stride is at least 4.
func VP8IDCT(dst []byte, stride int, c *[16]int16) {
	if stride < 4 || stride > len(dst) {
		panic("kern: VP8IDCT rows overlap or leave dst")
	}
	dst = dst[:3*stride+4]
	if vp8idctAsm {
		vp8idct(&dst[0], stride, c)
		return
	}
	vp8idctRef(dst, stride, c)
}

func vp8idctRef(dst []byte, stride int, c *[16]int16) {
	const c1, c2 = 85627, 35468
	var m [4][4]int32
	for i := range 4 {
		a := int32(c[i]) + int32(c[8+i])
		b := int32(c[i]) - int32(c[8+i])
		cc := int32(c[4+i])*c2>>16 - int32(c[12+i])*c1>>16
		d := int32(c[4+i])*c1>>16 + int32(c[12+i])*c2>>16
		m[i] = [4]int32{a + d, b + cc, b - cc, a - d}
	}
	for j := range 4 {
		dc := m[0][j] + 4
		a := dc + m[2][j]
		b := dc - m[2][j]
		cc := m[1][j]*c2>>16 - m[3][j]*c1>>16
		d := m[1][j]*c1>>16 + m[3][j]*c2>>16
		r := dst[j*stride : j*stride+4 : j*stride+4]
		r[0] = clamp255(int32(r[0]) + (a+d)>>3)
		r[1] = clamp255(int32(r[1]) + (b+cc)>>3)
		r[2] = clamp255(int32(r[2]) + (b-cc)>>3)
		r[3] = clamp255(int32(r[3]) + (a-d)>>3)
	}
}

// VP8AddResiduals adds to the n×n samples at dst, rows stride apart (n 4,
// 8 or 16), the residuals of its 4x4 blocks, which c holds in raster order,
// 16 coefficients a block: a block whose bit in ac is set takes VP8IDCT's
// transform, one whose bit in dc alone is set only its DC term, (c[0]+4)>>3
// added to every sample and clamped as libvpx's vp8_dc_only_idct_add_c
// does, and the others nothing. stride is at least n.
func VP8AddResiduals(dst []byte, stride, n int, c []int16, ac, dc uint32) {
	if n != 4 && n != 8 && n != 16 || stride < n || stride > len(dst) || (n-1)*stride+n > len(dst) || len(c) < n*n {
		panic("kern: VP8AddResiduals outside its buffers")
	}
	if vp8idctAsm {
		vp8residuals(&dst[0], stride, n, &c[0], ac, dc)
		return
	}
	vp8residualsRef(dst, stride, n, c, ac, dc)
}

func vp8residualsRef(dst []byte, stride, n int, c []int16, ac, dc uint32) {
	k := 0
	for y := 0; y < n; y += 4 {
		for x := 0; x < n; x += 4 {
			o := y*stride + x
			switch {
			case ac>>k&1 != 0:
				vp8idctRef(dst[o:], stride, (*[16]int16)(c[16*k:]))
			case dc>>k&1 != 0:
				d := (int32(c[16*k]) + 4) >> 3
				for j := range 4 {
					r := dst[o+j*stride : o+j*stride+4]
					for i := range r {
						r[i] = clamp255(int32(r[i]) + d)
					}
				}
			}
			k++
		}
	}
}

// VP8Predict sets the n×n block at dst, rows stride apart, to
// clamp(top[i] + left[j]) at column i and row j, n being 4, 8 or 16. That is
// VP8's TrueMotion prediction when left holds the left column minus the
// corner, and its vertical, horizontal and DC predictions when one of top
// and left is zero.
func VP8Predict(dst []byte, stride, n int, top *[16]byte, left *[16]int16) {
	if n != 4 && n != 8 && n != 16 || stride < n || stride > len(dst) {
		panic("kern: VP8Predict block size")
	}
	vp8pred(&dst[:(n-1)*stride+n][0], stride, n, top, left)
}

func vp8predRef(dst []byte, stride, n int, top *[16]byte, left *[16]int16) {
	for j := range n {
		r := dst[j*stride : j*stride+n]
		for i := range r {
			r[i] = clamp255(int32(top[i]) + int32(left[j]))
		}
	}
}
