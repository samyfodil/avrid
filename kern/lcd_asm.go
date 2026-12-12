//go:build amd64 || arm64

package kern

// blendLCDRows is BlendLCD's kernel for h rows of w pixels, for weights
// 0..32 and scales that leave pixels with no coverage as they are.
// It reads each row's last block of lcdBlock pixels whole.
//
//go:noescape
func lcdScale256(s, t *[256]uint8, a uint32)

//go:noescape
func blendLCDRows(dst *byte, dstride int, mask *byte, mstride, w, h int, color uint32, scale *[3][256]uint8)

// blendGlyphRows is BlendGlyph's kernel for h rows of w pixels, with s the
// premultiplied color and gamma mapping 0 to 0. It reads each row's last
// block of glyphBlock pixels whole, and 4 bytes from each entry of gamma.
//
//go:noescape
func blendGlyphRows(dst *byte, dstride int, mask *byte, mstride, w, h int, s uint32, gamma *[256 + 4]byte)
