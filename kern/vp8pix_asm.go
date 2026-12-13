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

// vp8idct needs SSE4.1 on amd64.
//
//go:noescape
func vp8idct(dst *byte, stride int, c *[16]int16)

//go:noescape
func vp8pred(dst *byte, stride, n int, top *[16]byte, left *[16]int16)
