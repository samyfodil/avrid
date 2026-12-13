//go:build !amd64 && !arm64

package kern

const (
	resampleAsm    = false
	resampleBlock  = 16
	evenAlphaAsm   = false
	evenAlphaBlock = 16
	lowpAsm        = false
	lowpBlock      = 4
)

func resampleRow(d, a, b *byte, n int, w0, w1 uint32) { panic("unreachable") }

func evenAlpha(p *byte, n int, a byte) bool { panic("unreachable") }

func blendLowp(dst, mask *byte, n int, s uint32) { panic("unreachable") }
