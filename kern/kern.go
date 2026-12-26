// Package kern holds the renderer's data-parallel kernels. Each one has a
// hand-written assembly version for amd64 and arm64 and a pure-Go reference
// that defines its exact result: the reference is the fallback on other
// architectures and the oracle the fuzz tests hold the assembly to.
//
// Go cannot preempt assembly, so a kernel call that ran long would hold up
// every stop-the-world, GC included. The exported functions therefore split
// work into bounded chunks and loop in Go between calls; a single assembly call
// never touches more than chunk elements. Kernels are leaf functions that never
// call Go and never store Go pointers.
package kern

import (
	"math"
	"math/bits"
	"unsafe"
)

// chunk bounds the elements one assembly call processes (a few µs of work).
const chunk = 4096

// scanChunk bounds the bytes one scan call reads.
const scanChunk = 64 << 10

// Accumulate turns one row of signed coverage deltas into 8-bit alpha:
// out[i] = |acc[0] + ... + acc[i]|, clamped to 1 and scaled to 0..255.
// len(out) must be at least len(acc).
func Accumulate(acc []float32, out []byte) {
	out = out[:len(acc)]
	var carry float32
	n := len(acc) &^ 3
	for i := 0; i < n; i += chunk {
		m := min(chunk, n-i)
		carry = accumulate4(&acc[i], &out[i], m, carry)
	}
	accumulateTail(acc[n:], out[n:], carry)
}

// BlendMask composites color (straight-alpha RGBA, r in the low byte) through
// an 8-bit mask onto opaque-or-not RGBA pixels: len(dst) == 4*len(mask).
func BlendMask(dst, mask []byte, color uint32) {
	dst = dst[:4*len(mask)]
	c, ca := color|0xff000000, color>>24
	n := len(mask) &^ 3
	for i := 0; i < n; i += chunk {
		m := min(chunk, n-i)
		blend4(&dst[4*i], &mask[i], m, c, ca)
	}
	if t := len(mask) - n; t > 0 {
		// Glyph rows are short, so the 1-3 pixel tail is common: run the
		// kernel on a padded copy rather than falling back to Go.
		var px [16]byte
		var mk [4]byte
		copy(px[:], dst[4*n:])
		copy(mk[:], mask[n:])
		blend4(&px[0], &mk[0], 4, c, ca)
		copy(dst[4*n:], px[:4*t])
	}
}

// BlendRect is BlendMask over a w×h block of pixels: row y of the block
// starts at dst[y*dstStride] and its mask at mask[y*maskStride]. A mask
// stride of 0 blends every row through the same mask row.
func BlendRect(dst []byte, dstStride int, mask []byte, maskStride, w, h int, color uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	if dstStride < 0 || maskStride < 0 || (h-1)*dstStride+4*w > len(dst) || (h-1)*maskStride+w > len(mask) {
		panic("kern: BlendRect outside its buffers")
	}
	if w > chunk {
		for y := range h {
			BlendMask(dst[y*dstStride:y*dstStride+4*w], mask[y*maskStride:y*maskStride+w], color)
		}
		return
	}
	c, ca := color|0xff000000, color>>24
	rows := chunk / w
	for y := 0; y < h; y += rows {
		blendRect(&dst[y*dstStride], dstStride, &mask[y*maskStride], maskStride, w, min(rows, h-y), c, ca)
	}
}

// Fill sets every RGBA pixel of dst to color. len(dst) is a multiple of 4.
func Fill(dst []byte, color uint32) {
	px := len(dst) / 4
	n := px &^ 3
	for i := 0; i < n; i += chunk {
		m := min(chunk, n-i)
		fill4(&dst[4*i], m, color)
	}
	fillRef(dst[4*n:4*px], color)
}

// StreamRows writes the len(dst)/stride rows of dst, at most 64, with
// stores that bypass the cache where the CPU has them: for output nothing
// reads again soon, so writing it costs no read of the lines it replaces.
// Row y is src's if bit y of rows is set, and color's pixels if not; src
// has as many rows as dst.
func StreamRows(dst, src []byte, stride int, rows uint64, color uint32) {
	if stride <= 0 || stride%4 != 0 || len(dst)%stride != 0 || len(dst)/stride > 64 || len(src) != len(dst) {
		panic("kern: StreamRows sizes")
	}
	n := len(dst) / stride
	if n < 64 {
		rows &= 1<<n - 1
	}
	for y := 0; y < n; {
		set := rows>>y&1 != 0
		run := bits.TrailingZeros64(rows >> y)
		if set {
			run = bits.TrailingZeros64(^(rows >> y))
		}
		e := min(y+run, n)
		if a, b := y*stride, e*stride; set {
			streamCopy(dst[a:b], src[a:b])
		} else {
			streamFill(dst[a:b], color)
		}
		y = e
	}
	streamFence()
}

// streamCopy streams the whole cache lines of dst and stores the rest.
func streamCopy(dst, src []byte) {
	head := min(len(dst), int(-uintptr(unsafe.Pointer(unsafe.SliceData(dst)))&63))
	copy(dst[:head], src)
	end := head + (len(dst)-head)&^63
	for i := head; i < end; i += 4 * chunk {
		stream64(&dst[i], &src[i], min(4*chunk, end-i))
	}
	copy(dst[end:], src[end:])
}

// streamFill is streamCopy of color's pixels.
func streamFill(dst []byte, color uint32) {
	head := min(len(dst), int(-uintptr(unsafe.Pointer(unsafe.SliceData(dst)))&63))
	if head%4 != 0 {
		Fill(dst, color)
		return
	}
	Fill(dst[:head], color)
	end := head + (len(dst)-head)&^63
	for i := head; i < end; i += 4 * chunk {
		streamFill64(&dst[i], min(4*chunk, end-i), color)
	}
	Fill(dst[end:], color)
}

// streamRowsRef is StreamRows with plain stores.
func streamRowsRef(dst, src []byte, stride int, rows uint64, color uint32) {
	for y := 0; y < len(dst)/stride; y++ {
		if rows>>y&1 != 0 {
			copy(dst[y*stride:(y+1)*stride], src[y*stride:])
		} else {
			fillRef(dst[y*stride:(y+1)*stride], color)
		}
	}
}

// ScaleRow composites len(dst)/4 pixels of a bilinearly scaled image onto
// dst. row0 and row1 are adjacent premultiplied RGBA source rows and fy, in
// 0..127, is the weight of row1 in 128ths. Pixel i samples the rows at the
// 16.16 fixed-point column x + i*dx, blending source pixels sx and sx+1, so
// the rows must hold one pixel past the last sample.
func ScaleRow(dst, row0, row1 []byte, x, dx, fy int) {
	n := len(dst) / 4
	if n == 0 {
		return
	}
	last := (x + (n-1)*dx) >> 16
	if x < 0 || dx < 0 || 4*(last+2) > len(row0) || 4*(last+2) > len(row1) {
		panic("kern: ScaleRow samples outside the source rows")
	}
	fy &= 127
	for i := 0; i < n; i += chunk {
		m := min(chunk, n-i)
		scale1(&dst[4*i], &row0[0], &row1[0], m, x+i*dx, dx, fy)
	}
}

// SampleAffine writes to dst len(dst)/4 premultiplied RGBA pixels sampled
// bilinearly from src, an image of rows stride bytes apart: pixel i
// samples at the 16.16 fixed-point point (u + i*du, v + i*dv), blending
// the four source pixels around it with 7-bit weights, rounded as
// ScaleRow does. Every sample must have its four pixels inside src.
func SampleAffine(dst, src []byte, stride, u, v, du, dv int) {
	n := len(dst) / 4
	if n == 0 {
		return
	}
	ue, ve := u+(n-1)*du, v+(n-1)*dv
	x0, x1 := min(u, ue)>>16, max(u, ue)>>16
	y0, y1 := min(v, ve)>>16, max(v, ve)>>16
	if x0 < 0 || y0 < 0 || 4*(x1+2) > stride || (y1+1)*stride+4*(x1+2) > len(src) {
		panic("kern: SampleAffine samples outside the source")
	}
	for i := 0; i < n; i += chunk {
		m := min(chunk, n-i)
		affine1(&dst[4*i], &src[0], m, stride, u+i*du, v+i*dv, du, dv)
	}
}

// Composite draws premultiplied RGBA pixels src over dst with opacity alpha
// (0..255): dst = src*alpha + dst*(1 - srcAlpha*alpha), each product
// rounded to a byte and the sum saturated. len(dst) == len(src), a multiple
// of 4.
func Composite(dst, src []byte, alpha uint32) {
	px := len(dst) / 4
	src = src[:4*px]
	alpha &= 0xff
	n := px &^ 3
	for i := 0; i < n; i += chunk {
		m := min(chunk, n-i)
		composite4(&dst[4*i], &src[4*i], m, alpha)
	}
	compositeRef(dst[4*n:4*px], src[4*n:], alpha)
}

// IndexAny2 is the index of the first byte of b equal to c1 or c2, or -1.
func IndexAny2(b []byte, c1, c2 byte) int {
	n := len(b) &^ 15
	for i := 0; i < n; i += scanChunk {
		m := min(scanChunk, n-i)
		if j := indexAny2(&b[i], m, c1, c2); j >= 0 {
			return i + j
		}
	}
	if j := indexAny2Ref(b[n:], c1, c2); j >= 0 {
		return n + j
	}
	return -1
}

// ── references ─────────────────────────────────────────────────────────────

// accumulateRef is the exact definition Accumulate implements, including the
// order of the float additions: blocks of four are summed the way a 4-lane
// prefix sum adds them (lane-shift by one, then by two), then the running carry
// is added. Explicit float32 conversions stop the compiler fusing a multiply
// and add, which would round differently from the assembly.
func accumulateRef(acc []float32, out []byte) {
	var carry float32
	n := len(acc) &^ 3
	for i := 0; i < n; i += 4 {
		a, b, c, d := acc[i], acc[i+1], acc[i+2], acc[i+3]
		p0, p1, p2, p3 := a, float32(a+b), float32(b+c), float32(c+d)
		p2, p3 = float32(p2+p0), float32(p3+p1)
		out[i] = alpha(float32(p0 + carry))
		out[i+1] = alpha(float32(p1 + carry))
		out[i+2] = alpha(float32(p2 + carry))
		s := float32(p3 + carry)
		out[i+3] = alpha(s)
		carry = s
	}
	accumulateTail(acc[n:], out[n:], carry)
}

func accumulateTail(acc []float32, out []byte, carry float32) {
	for i, v := range acc {
		carry = float32(carry + v)
		out[i] = alpha(carry)
	}
}

func alpha(s float32) byte {
	v := float32(math.Abs(float64(s)))
	if v > 1 {
		v = 1
	}
	return byte(uint32(float32(float32(v*255) + 0.5)))
}

// div255 is round(x/255) for x <= 65025, exactly.
func div255(x uint32) uint32 {
	x += 128
	return (x + x>>8) >> 8
}

func blendRef(dst, mask []byte, c, ca uint32) {
	for i, m := range mask {
		a := div255(uint32(m) * ca)
		inv := 255 - a
		p := dst[4*i : 4*i+4 : 4*i+4]
		for k := range 4 {
			p[k] = byte(div255(((c>>(8*k))&0xff)*a + uint32(p[k])*inv))
		}
	}
}

func fillRef(dst []byte, color uint32) {
	for i := 0; i+4 <= len(dst); i += 4 {
		*(*uint32)(unsafe.Pointer(&dst[i])) = color
	}
}

// scaleRef is the exact definition ScaleRow implements: 7-bit weights,
// horizontal then vertical blend each rounded to a byte, then source over
// destination with the destination scaled by round((255-a)/255).
func scaleRef(dst, row0, row1 []byte, x, dx, fy int) {
	wy1 := uint32(fy & 127)
	wy0 := 128 - wy1
	for i := 0; i+4 <= len(dst); i += 4 {
		sx := 4 * (x >> 16)
		wx1 := uint32(x>>9) & 127
		wx0 := 128 - wx1
		var s [4]uint32
		for k := range 4 {
			h0 := (uint32(row0[sx+k])*wx0 + uint32(row0[sx+4+k])*wx1 + 64) >> 7
			h1 := (uint32(row1[sx+k])*wx0 + uint32(row1[sx+4+k])*wx1 + 64) >> 7
			s[k] = (h0*wy0 + h1*wy1 + 64) >> 7
		}
		inv := 255 - s[3]
		for k := range 4 {
			dst[i+k] = byte(min(255, s[k]+div255(uint32(dst[i+k])*inv)))
		}
		x += dx
	}
}

func affineRef(dst, src []byte, stride, u, v, du, dv int) {
	for i := 0; i+4 <= len(dst); i += 4 {
		p := (v>>16)*stride + 4*(u>>16)
		wx1, wy1 := uint32(u>>9)&127, uint32(v>>9)&127
		wx0, wy0 := 128-wx1, 128-wy1
		for k := range 4 {
			h0 := (uint32(src[p+k])*wx0 + uint32(src[p+4+k])*wx1 + 64) >> 7
			h1 := (uint32(src[p+stride+k])*wx0 + uint32(src[p+stride+4+k])*wx1 + 64) >> 7
			dst[i+k] = byte((h0*wy0 + h1*wy1 + 64) >> 7)
		}
		u += du
		v += dv
	}
}

func compositeRef(dst, src []byte, alpha uint32) {
	for i := 0; i+4 <= len(dst); i += 4 {
		inv := 255 - div255(uint32(src[i+3])*alpha)
		for k := range 4 {
			dst[i+k] = byte(min(255, div255(uint32(src[i+k])*alpha)+div255(uint32(dst[i+k])*inv)))
		}
	}
}

func indexAny2Ref(b []byte, c1, c2 byte) int {
	for i, x := range b {
		if x == c1 || x == c2 {
			return i
		}
	}
	return -1
}
