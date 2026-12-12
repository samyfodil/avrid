package kern

// MatrixOne is 1 in ColorMatrix's fixed point, and MatrixMax the largest
// coefficient or offset (in levels) it takes.
const (
	MatrixOne = 1 << 12
	MatrixMax = 255
)

// invAlpha[a] is 255/a in 16.16 fixed point, for unpremultiplying.
var invAlpha = func() (t [256]uint32) {
	for a := 1; a < 256; a++ {
		t[a] = uint32((255<<16 + a/2) / a)
	}
	return t
}()

// ColorMatrix transforms premultiplied RGBA pixels by color matrix m,
// which works on straight color in levels: rows r, g, b and a of four
// coefficients and an offset, each times MatrixOne and within
// ±MatrixMax*MatrixOne. Each pixel is unpremultiplied, transformed, rounded
// and clamped to a level, and premultiplied. len(px) is a multiple of 4.
func ColorMatrix(px []byte, m *[20]int32) {
	n := len(px) / 4
	if !colorAsm || n == 0 {
		colorMatrixRef(px, m)
		return
	}
	// The kernel takes the matrix by columns, the rounding in the offsets.
	var cols [20]int32
	for k := range 4 {
		for j := range 4 {
			cols[4*j+k] = min(max(m[5*k+j], -MatrixMax*MatrixOne), MatrixMax*MatrixOne)
		}
		cols[16+k] = min(max(m[5*k+4], -MatrixMax*MatrixOne), MatrixMax*MatrixOne) + MatrixOne/2
	}
	i := 0
	if colorWide {
		var pc [8]uint32
		pairs := &pc[0]
		for k := range 4 {
			for j := range 4 {
				if c := cols[4*j+k]; c != int32(int16(c)) {
					pairs = nil
				}
			}
			pc[k] = uint32(uint16(cols[k])) | uint32(cols[4+k])<<16
			pc[4+k] = uint32(uint16(cols[8+k])) | uint32(cols[12+k])<<16
		}
		m := n &^ (colorBlock - 1)
		for ; i < m; i += chunk {
			colorMatrixBlock(&px[4*i], min(chunk, m-i), &cols[0], pairs)
		}
		i = m
	}
	for ; i < n; i += chunk {
		colorMatrix1(&px[4*i], min(chunk, n-i), &cols[0])
	}
}

func colorMatrixRef(px []byte, m *[20]int32) {
	var mc [20]int32
	for i, v := range m {
		mc[i] = min(max(v, -MatrixMax*MatrixOne), MatrixMax*MatrixOne)
	}
	for i := 0; i+4 <= len(px); i += 4 {
		a := uint32(px[i+3])
		c := [4]int32{3: int32(a)}
		for k := range 3 {
			c[k] = min(int32((uint32(px[i+k])*invAlpha[a]+1<<15)>>16), 255)
		}
		var o [4]uint32
		for k := range 4 {
			r := mc[5*k : 5*k+5]
			v := (r[0]*c[0] + r[1]*c[1] + r[2]*c[2] + r[3]*c[3] + r[4] + MatrixOne/2) >> 12
			o[k] = uint32(min(max(v, 0), 255))
		}
		for k := range 3 {
			px[i+k] = byte(div255(o[k] * o[3]))
		}
		px[i+3] = byte(o[3])
	}
}

// MaxBox is the largest box BoxRow and BoxColumns take: l + r + 1.
const MaxBox = 2049

// boxScale is the 8.24 fixed-point reciprocal of a box of size d. A sum
// of d levels times it, plus the rounding, stays within 32 bits.
func boxScale(d int) uint32 { return uint32((1<<24 + d/2) / d) }

// BoxRow blurs a row of RGBA pixels src into dst with a box from l pixels
// left of each to r right of it, transparent past the ends: each channel
// is the box's sum times the 8.24 reciprocal of its size, rounded. pad is
// scratch of at least BoxPad(len(src)/4, l, r) bytes.
func BoxRow(dst, src, pad []byte, l, r int) {
	n := len(src) / 4
	need := BoxPad(n, l, r)
	if l < 0 || r < 0 || l+r+1 > MaxBox || len(dst) < 4*n || len(pad) < need {
		panic("kern: BoxRow outside its limits")
	}
	// The row with l+1 transparent pixels before it and r after: pixel x
	// adds p[l+1+x+r] and then drops p[x+1].
	p := pad[:need]
	clear(p[:4*(l+1)])
	copy(p[4*(l+1):], src[:4*n])
	clear(p[4*(l+1+n):])
	k := boxScale(l + r + 1)
	var sum [4]uint32
	for x := range min(r, n) {
		for c := range 4 {
			sum[c] += uint32(src[4*x+c])
		}
	}
	for x := 0; x < n; x += chunk {
		boxRow1(&dst[4*x], &p[4*x], min(chunk, n-x), l, r, k, &sum)
	}
}

// BoxPad is the scratch BoxRow needs for a row of n pixels.
func BoxPad(n, l, r int) int { return 4 * (l + 1 + n + r) }

func boxRowRef(dst, p []byte, n, l, r int, k uint32, sum *[4]uint32) {
	for x := range n {
		in, old := 4*(l+1+x+r), 4*(x+1)
		for c := range 4 {
			sum[c] += uint32(p[in+c])
			dst[4*x+c] = byte((sum[c]*k + 1<<23) >> 24)
			sum[c] -= uint32(p[old+c])
		}
	}
}

// zeros is a transparent row segment for BoxColumns past the image.
var zeros [chunk]byte

// BoxColumns blurs bytes x0..x1 of each of the h rows, stride bytes apart,
// of an RGBA image src into dst down their columns, as BoxRow does along
// rows: from l rows above each pixel to r below. acc is scratch of x1-x0
// sums.
func BoxColumns(dst, src []byte, stride, x0, x1, h, l, r int, acc []uint32) {
	if l < 0 || r < 0 || l+r+1 > MaxBox || x0 < 0 || x1 < x0 || x1 > stride || h > 0 && (len(src) < stride*(h-1)+x1 || len(dst) < stride*(h-1)+x1) || len(acc) < x1-x0 {
		panic("kern: BoxColumns outside its limits")
	}
	k := boxScale(l + r + 1)
	acc = acc[:x1-x0]
	clear(acc)
	row := func(b []byte, y int) []byte { return b[stride*y+x0 : stride*y+x1] }
	// The first r rows only add up: what they write to dst is written
	// again below.
	for y := range min(r, h) {
		boxColumnStep(acc, row(src, y), nil, row(dst, y), k)
	}
	for y := range h {
		var in, old []byte
		if y+r < h {
			in = row(src, y+r)
		}
		if y-l >= 0 {
			old = row(src, y-l)
		}
		boxColumnStep(acc, in, old, row(dst, y), k)
	}
}

// boxColumnStep adds row in (nil: transparent) to the sums, writes them
// scaled by k to out and takes row old from them.
func boxColumnStep(acc []uint32, in, old, out []byte, k uint32) {
	n := len(out)
	body := n &^ 15
	for i := 0; i < body; i += chunk {
		m := min(chunk, body-i)
		ip, op := &zeros[0], &zeros[0]
		if in != nil {
			ip = &in[i]
		}
		if old != nil {
			op = &old[i]
		}
		boxCol1(&acc[i], ip, op, &out[i], m, k)
	}
	if body < n {
		z := zeros[:n-body]
		ib, ob := z, z
		if in != nil {
			ib = in[body:]
		}
		if old != nil {
			ob = old[body:]
		}
		boxColRef(acc[body:n], ib, ob, out[body:], k)
	}
}

func boxColRef(acc []uint32, in, old, out []byte, k uint32) {
	for i := range out {
		acc[i] += uint32(in[i])
		out[i] = byte((acc[i]*k + 1<<23) >> 24)
		acc[i] -= uint32(old[i])
	}
}
