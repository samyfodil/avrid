//go:build !amd64 && !arm64

package kern

import "unsafe"

func accumulate4(acc *float32, out *byte, n int, carry float32) float32 {
	a := unsafe.Slice(acc, n)
	o := unsafe.Slice(out, n)
	for i := 0; i < n; i += 4 {
		x, y, z, w := a[i], a[i+1], a[i+2], a[i+3]
		p0, p1, p2, p3 := x, float32(x+y), float32(y+z), float32(z+w)
		p2, p3 = float32(p2+p0), float32(p3+p1)
		o[i] = alpha(float32(p0 + carry))
		o[i+1] = alpha(float32(p1 + carry))
		o[i+2] = alpha(float32(p2 + carry))
		carry = float32(p3 + carry)
		o[i+3] = alpha(carry)
	}
	return carry
}

func blend4(dst *byte, mask *byte, n int, c, ca uint32) {
	blendRef(unsafe.Slice(dst, 4*n), unsafe.Slice(mask, n), c, ca)
}

func blendRect(dst *byte, dstride int, mask *byte, mstride, w, h int, c, ca uint32) {
	d := unsafe.Slice(dst, (h-1)*dstride+4*w)
	m := unsafe.Slice(mask, (h-1)*mstride+w)
	for y := range h {
		blendRef(d[y*dstride:y*dstride+4*w], m[y*mstride:y*mstride+w], c, ca)
	}
}

func fill4(dst *byte, n int, color uint32) { fillRef(unsafe.Slice(dst, 4*n), color) }

func blit4(dst, mask, two *byte, n int, pm, mode uint32) {
	var t []byte
	if mode != 0 {
		t = unsafe.Slice(two, n)
	}
	blitRef(unsafe.Slice(dst, 4*n), unsafe.Slice(mask, n), t, pm, mode)
}

func span4(dst *byte, n int, pm uint32) { spanRef(unsafe.Slice(dst, 4*n), pm) }

func stream64(dst, src *byte, n int) { copy(unsafe.Slice(dst, n), unsafe.Slice(src, n)) }

func streamFill64(dst *byte, n int, color uint32) { fillRef(unsafe.Slice(dst, n), color) }

func streamFence() {}

func composite4(dst, src *byte, n int, alpha uint32) {
	compositeRef(unsafe.Slice(dst, 4*n), unsafe.Slice(src, 4*n), alpha)
}

func restore4(dst, src *byte, n int, alpha uint32) {
	restoreRef(unsafe.Slice(dst, 4*n), unsafe.Slice(src, 4*n), alpha)
}

func restoreSaved4(dst, src *byte, n int, scale uint32) {
	restoreSavedRef(unsafe.Slice(dst, 4*n), unsafe.Slice(src, 4*n), scale)
}

func restoreSurface4(dst, src *byte, n int, scale uint32) {
	restoreSurfaceRef(unsafe.Slice(dst, 4*n), unsafe.Slice(src, 4*n), scale)
}

func restoreScaled4(dst, src *byte, n int, scale uint32) {
	restoreScaledRef(unsafe.Slice(dst, 4*n), unsafe.Slice(src, 4*n), scale)
}

func scale1(dst, row0, row1 *byte, n, x, dx, fy int) {
	m := 4 * ((x+(n-1)*dx)>>16 + 2)
	scaleRef(unsafe.Slice(dst, 4*n), unsafe.Slice(row0, m), unsafe.Slice(row1, m), x, dx, fy)
}

func indexAny2(p *byte, n int, c1, c2 byte) int {
	return indexAny2Ref(unsafe.Slice(p, n), c1, c2)
}

func affine1(dst, src *byte, n, stride, u, v, du, dv int) {
	ue, ve := u+(n-1)*du, v+(n-1)*dv
	size := (max(v, ve)>>16+1)*stride + 4*(max(u, ue)>>16+2)
	affineRef(unsafe.Slice(dst, 4*n), unsafe.Slice(src, size), stride, u, v, du, dv)
}

const colorAsm = false

func colorMatrix1(px *byte, n int, cols *int32) { panic("kern: no color matrix kernel") }

const (
	colorWide  = false
	colorBlock = 4
)

func colorMatrixBlock(px *byte, n int, cols *int32, pairs *uint32) {
	panic("kern: no color matrix kernel")
}

func boxRow1(dst, pad *byte, n, l, r int, k uint32, sum *[4]uint32) {
	boxRowRef(unsafe.Slice(dst, 4*n), unsafe.Slice(pad, 4*(l+1+n+r)), n, l, r, k, sum)
}

func boxCol1(acc *uint32, in, old, out *byte, n int, k uint32) {
	boxColRef(unsafe.Slice(acc, n), unsafe.Slice(in, n), unsafe.Slice(old, n), unsafe.Slice(out, n), k)
}

// RcpFast is 1/x, which Skia's portable raster pipeline takes for
// rcp_fast.
func RcpFast(x float32) float32 { return 1 / x }
