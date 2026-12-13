//go:build amd64 || arm64

package kern

// fancy8 sets n output pairs, n a multiple of 8, with near and far at the
// chroma sample left of the first pair.
//
//go:noescape
func fancy8(out, near, far *byte, n int)

// yuv8 converts n pixels, a multiple of 8.
//
//go:noescape
func yuv8(dst, y, u, v *byte, n int)
