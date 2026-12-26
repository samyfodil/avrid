//go:build !amd64 && !arm64

package kern

import "unsafe"

func back(p *byte, n int) *byte { return (*byte)(unsafe.Add(unsafe.Pointer(p), -n)) }

func unfilterUp16(row, prev *byte, n int) {
	r, p := unsafe.Slice(row, n), unsafe.Slice(prev, n)
	for i := range r {
		r[i] += p[i]
	}
}

func unfilterSub1(row *byte, n, bpp int) {
	subRef(unsafe.Slice(back(row, bpp), (n+1)*bpp), bpp, bpp)
}

func unfilterAvg1(row, prev *byte, n, bpp int) {
	m := (n + 1) * bpp
	avgRef(unsafe.Slice(back(row, bpp), m), unsafe.Slice(back(prev, bpp), m), bpp, bpp, m)
}

func unfilterPaeth1(row, prev *byte, n, bpp int) {
	m := (n + 1) * bpp
	paethRef(unsafe.Slice(back(row, bpp), m), unsafe.Slice(back(prev, bpp), m), bpp, bpp, m)
}

func premul8(px *byte, n int) { premulRef(unsafe.Slice(px, 4*n)) }

func idct8(dst *byte, stride int, coef *int16, q *[64]uint16, n int, ws *[256]int16) {
	c := unsafe.Slice(coef, 64*n)
	for i := range n {
		idctRef(unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(dst), 8*i)), 7*stride+8), stride, c[64*i:64*i+64], q)
	}
}

func upH2(dst, src *byte, n int) {
	upH2Ref(unsafe.Slice(back(dst, 2), 2*n+2), unsafe.Slice(back(src, 1), n+2), 1, n+1)
}

func upV2(dst, near, far *byte, n, bias int) {
	upV2Ref(unsafe.Slice(dst, n), unsafe.Slice(near, n), unsafe.Slice(far, n), bias)
}

func upH2V2(dst, near, far *byte, n int) {
	upH2V2Ref(unsafe.Slice(back(dst, 2), 2*n+2), unsafe.Slice(back(near, 1), n+2), unsafe.Slice(back(far, 1), n+2), 1, n+1)
}

func ycc8(dst, y, cb, cr *byte, n int) {
	yccRef(unsafe.Slice(dst, 4*n), unsafe.Slice(y, n), unsafe.Slice(cb, n), unsafe.Slice(cr, n))
}

const expandAsm = false

func expandRGB16(dst, src *byte, n int) { panic("unreachable") }
