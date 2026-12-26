//go:build amd64 || arm64

package kern

// Image kernels. The unfilter kernels take n whole pixels of bpp bytes in
// {3, 4, 6, 8} after the first of a row; premul8 takes n pixels, a multiple
// of 8; upsampling takes a multiple of 16 inputs, ycc8 of 8 pixels, and
// idct8 n blocks with a 512-byte workspace.

//go:noescape
func unfilterUp16(row, prev *byte, n int)

//go:noescape
func unfilterSub1(row *byte, n, bpp int)

//go:noescape
func unfilterAvg1(row, prev *byte, n, bpp int)

//go:noescape
func unfilterPaeth1(row, prev *byte, n, bpp int)

//go:noescape
func premul8(px *byte, n int)

//go:noescape
func idct8(dst *byte, stride int, coef *int16, q *[64]uint16, n int, ws *[256]int16)

//go:noescape
func upH2(dst, src *byte, n int)

//go:noescape
func upV2(dst, near, far *byte, n, bias int)

//go:noescape
func upH2V2(dst, near, far *byte, n int)

//go:noescape
func ycc8(dst, y, cb, cr *byte, n int)

// expandRGB16 takes n pixels, a multiple of 16.
//
//go:noescape
func expandRGB16(dst, src *byte, n int)
