//go:build amd64 || arm64

package kern

// VP8L kernels. The conversions and add-green take n pixels, a multiple of
// 16; vp8lUncross4 takes a multiple of 4 and the codes from the first
// pixel's on. The predictors take n >= 1 pixels and up from the first
// pixel's top-left on: vp8lPredictUp the modes that read only the row above,
// vp8lPredictLeft the others. vp8lUnindex16 takes n a multiple of 16 and
// bits 1 to 3, reading the first 16 colors of pal.

//go:noescape
func vp8lRGBA16(dst *byte, src *uint32, n int)

//go:noescape
func vp8lPremul16(dst *byte, src *uint32, n int)

//go:noescape
func vp8lAddGreen16(pix *uint32, n int)

//go:noescape
func vp8lUncross4(row, codes *uint32, n, bits int)

//go:noescape
func vp8lPredictUp(row, up *uint32, n, mode int)

//go:noescape
func vp8lPredictLeft(row, up *uint32, n, mode int, left uint32)

//go:noescape
func vp8lUnindex16(dst, src *uint32, pal *[256]uint32, n, bits int)
