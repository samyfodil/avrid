//go:build !amd64 && !arm64

package kern

const (
	lcdAsm     = false
	lcdBlock   = 16
	glyphAsm   = false
	glyphBlock = 16

	lcdScaleAsm = false
)

func lcdScale256(s, t *[256]uint8, a uint32) { panic("unreachable") }

func blendLCDRows(dst *byte, dstride int, mask *byte, mstride, w, h int, color uint32, scale *[3][256]uint8) {
	panic("unreachable")
}

func blendGlyphRows(dst *byte, dstride int, mask *byte, mstride, w, h int, s uint32, gamma *[256 + 4]byte) {
	panic("unreachable")
}
