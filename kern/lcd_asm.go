//go:build amd64 || arm64

package kern

// blendLCDRows is BlendLCD's kernel for h rows of w pixels, for weights
// 0..32 and scales that leave pixels with no coverage as they are.
// It reads each row's last block of lcdBlock pixels whole.
//
//go:noescape
func blendLCDRows(dst *byte, dstride int, mask *byte, mstride, w, h int, color uint32, scale *[3][256]uint8)
