//go:build amd64 || arm64

package kern

// VP8L kernels. The conversions and add-green take n pixels, a multiple of
// 16; vp8lUncross4 takes a multiple of 4 and the codes from the first
// pixel's on.

//go:noescape
func vp8lRGBA16(dst *byte, src *uint32, n int)

//go:noescape
func vp8lPremul16(dst *byte, src *uint32, n int)

//go:noescape
func vp8lAddGreen16(pix *uint32, n int)

//go:noescape
func vp8lUncross4(row, codes *uint32, n, bits int)
