//go:build !amd64 && !arm64

package kern

import "unsafe"

const vp8idctAsm = false

func fancy8(out, near, far *byte, n int) {
	fancyPairs(unsafe.Slice(back(out, 1), 2*n+1), unsafe.Slice(near, n+1), unsafe.Slice(far, n+1), 1, n)
}

func yuv8(dst, y, u, v *byte, n int) {
	yuvRef(unsafe.Slice(dst, 4*n), unsafe.Slice(y, n), unsafe.Slice(u, n), unsafe.Slice(v, n))
}

func vp8idct(dst *byte, stride int, c *[16]int16) { panic("unreachable") }

func vp8residuals(dst *byte, stride, n int, c *int16, ac, dc uint32) { panic("unreachable") }

func vp8pred(dst *byte, stride, n int, top *[16]byte, left *[16]int16) {
	vp8predRef(unsafe.Slice(dst, (n-1)*stride+n), stride, n, top, left)
}
