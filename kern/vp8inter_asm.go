//go:build amd64 || arm64

package kern

// vp8sixtap is VP8SixTap's kernel for a block not copied, src at the
// block's top-left sample.
//
//go:noescape
func vp8sixtap(dst *byte, ds int, src *byte, ss, fx, fy, w, h int, tmp *byte)

// vp8bilinear is VP8Bilinear's.
//
//go:noescape
func vp8bilinear(dst *byte, ds int, src *byte, ss, fx, fy, w, h int, tmp *byte)

// vp8copy copies a w×h block for VP8SixTap and VP8Bilinear.
//
//go:noescape
func vp8copy(dst *byte, ds int, src *byte, ss, w, h int)
