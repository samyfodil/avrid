//go:build amd64 || arm64

package kern

// Block kernels: n is a multiple of 4 (pixels or floats), or of 16 (scan bytes).

//go:noescape
func accumulate4(acc *float32, out *byte, n int, carry float32) float32

//go:noescape
func blend4(dst *byte, mask *byte, n int, c, ca uint32)

//go:noescape
func fill4(dst *byte, n int, color uint32)

// blit4 reads two only if mode is not 0.
//
//go:noescape
func blit4(dst, mask, two *byte, n int, pm, mode uint32)

//go:noescape
func span4(dst *byte, n int, pm uint32)

//go:noescape
func composite4(dst, src *byte, n int, alpha uint32)

//go:noescape
func restore4(dst, src *byte, n int, alpha uint32)

// The other restores take alpha+1, 1..256.
//
//go:noescape
func restoreSaved4(dst, src *byte, n int, scale uint32)

//go:noescape
func restoreSurface4(dst, src *byte, n int, scale uint32)

//go:noescape
func restoreScaled4(dst, src *byte, n int, scale uint32)

// scale1 handles any n.
//
//go:noescape
func scale1(dst, row0, row1 *byte, n, x, dx, fy int)

// affine1 handles any n.
//
//go:noescape
func affine1(dst, src *byte, n, stride, u, v, du, dv int)

//go:noescape
func indexAny2(p *byte, n int, c1, c2 byte) int

// stream64 copies n bytes, a multiple of 64, to a 64-byte aligned dst,
// and streamFill64 fills them with color; streamFence orders their stores
// before later ones.
//
//go:noescape
func stream64(dst, src *byte, n int)

//go:noescape
func streamFill64(dst *byte, n int, color uint32)

func streamFence()

// blendRect handles any w.
//
//go:noescape
func blendRect(dst *byte, dstride int, mask *byte, mstride, w, h int, c, ca uint32)

// colorMatrix1 handles any n; cols is the matrix by columns, then the
// offsets with the rounding.
//
//go:noescape
func colorMatrix1(px *byte, n int, cols *int32)

// colorMatrixBlock is colorMatrix1 for n a multiple of colorBlock, the
// channels of a block's pixels each in a vector. pairs, if not nil, has
// the coefficients in 16 bits: those of r and g, then of b and a, for
// each output channel.
//
//go:noescape
func colorMatrixBlock(px *byte, n int, cols *int32, pairs *uint32)

// boxRow1 handles any n, carrying the sums in sum.
//
//go:noescape
func boxRow1(dst, pad *byte, n, l, r int, k uint32, sum *[4]uint32)

// boxCol1 takes n bytes, a multiple of 16.
//
//go:noescape
func boxCol1(acc *uint32, in, old, out *byte, n int, k uint32)

// RcpFast is the CPU's estimate of 1/x, as Skia's raster pipeline takes it
// for rcp_fast: RCPSS on amd64, FRECPE refined by one FRECPS step on arm64.
func RcpFast(x float32) float32
