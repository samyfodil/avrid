//go:build !amd64 && !arm64

package kern

const (
	lcdAsm   = false
	lcdBlock = 16
)

func blendLCDRows(dst *byte, dstride int, mask *byte, mstride, w, h int, color uint32, scale *[3][256]uint8) {
	panic("unreachable")
}
