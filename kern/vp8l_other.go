//go:build !amd64 && !arm64

package kern

import "unsafe"

func vp8lRGBA16(dst *byte, src *uint32, n int) {
	vp8lToRGBARef(unsafe.Slice(dst, 4*n), unsafe.Slice(src, n), true)
}

func vp8lPremul16(dst *byte, src *uint32, n int) {
	vp8lToRGBARef(unsafe.Slice(dst, 4*n), unsafe.Slice(src, n), false)
}

func vp8lAddGreen16(pix *uint32, n int) { vp8lAddGreenRef(unsafe.Slice(pix, n)) }

func vp8lUncross4(row, codes *uint32, n, bits int) {
	vp8lUncrossRef(unsafe.Slice(row, n), unsafe.Slice(codes, (n+1<<bits-1)>>bits), bits)
}
