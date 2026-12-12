//go:build !amd64 && !arm64

package kern

const adlerAsm = false

func adler32Blocks(p *byte, n int, sums *[3]uint32) { panic("unreachable") }
