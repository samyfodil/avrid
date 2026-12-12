//go:build amd64 || arm64

package kern

// adler32Blocks sums n blocks of 32 bytes, n at most adlerMax/32:
// sums[0] is their bytes', sums[1] that of each block's bytes before it,
// and sums[2] that of each byte times 32 less its place in its block.
//
//go:noescape
func adler32Blocks(p *byte, n int, sums *[3]uint32)
