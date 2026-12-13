//go:build !amd64 && !arm64

package kern

import "unsafe"

const unindexAsm = false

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

func vp8lPredictUp(row, up *uint32, n, mode int) {
	vp8lPredictRef(unsafe.Slice(row, n), unsafe.Slice(up, n+2), 0, mode)
}

func vp8lPredictLeft(row, up *uint32, n, mode int, left uint32) {
	vp8lPredictRef(unsafe.Slice(row, n), unsafe.Slice(up, n+2), left, mode)
}

func vp8lUnindex16(dst, src *uint32, pal *[256]uint32, n, bits int) { panic("unreachable") }

const selectAsm = true
