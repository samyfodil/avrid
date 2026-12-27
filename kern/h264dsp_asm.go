//go:build amd64 || arm64

package kern

// The deblocking kernels filter the 16 luma or 8 chroma lines of an edge
// whose first sample after it is at p: the H kernels a horizontal edge,
// its lines consecutive and xs between the rows across it, the V kernels
// a vertical one, its lines ys apart. alpha and beta lie in 1..256, as
// deblockAsm gives them, and alpha2 is the luma intra filter's alpha>>2+2,
// clamped likewise.

//go:noescape
func h264DeblockLumaH(p *byte, xs, alpha, beta int, tc0 *[4]int8)

//go:noescape
func h264DeblockLumaV(p *byte, ys, alpha, beta int, tc0 *[4]int8)

//go:noescape
func h264DeblockLumaIntraH(p *byte, xs, alpha, beta, alpha2 int)

//go:noescape
func h264DeblockLumaIntraV(p *byte, ys, alpha, beta, alpha2 int)

//go:noescape
func h264DeblockChromaH(p *byte, xs, alpha, beta int, tc0 *[4]int8)

//go:noescape
func h264DeblockChromaV(p *byte, ys, alpha, beta int, tc0 *[4]int8)

//go:noescape
func h264DeblockChromaIntraH(p *byte, xs, alpha, beta int)

//go:noescape
func h264DeblockChromaIntraV(p *byte, ys, alpha, beta int)

// h264IDCT4 and h264IDCT8 are H264IDCT4Add and H264IDCT8Add on the block
// at dst, its rows stride apart, at least its width.
//
//go:noescape
func h264IDCT4(dst *byte, stride int, c *[16]int32)

//go:noescape
func h264IDCT8(dst *byte, stride int, c *[64]int32)
