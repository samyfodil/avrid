//go:build amd64 || arm64

package kern

// resampleRow is Resample's row between its first and last pixel, for n
// at least resampleBlock: d[x] from a[x], a[x+1], b[x] and b[x+1], with
// w0 the weights of a[x] and a[x+1] in its low and high 16 bits, and w1
// those of b. Their weights sum to 256 at most.
//
//go:noescape
func resampleRow(d, a, b *byte, n int, w0, w1 uint32)

// evenAlpha reports whether the alpha of every pixel in the n bytes at p
// is a; n is a multiple of 4, at least evenAlphaBlock.
//
//go:noescape
func evenAlpha(p *byte, n int, a byte) bool

// blendLowp is BlendMaskLowp for n pixels, a multiple of lowpBlock, and
// the premultiplied color s, its channels no more than its alpha.
//
//go:noescape
func blendLowp(dst, mask *byte, n int, s uint32)
