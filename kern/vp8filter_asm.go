//go:build amd64 || arm64

package kern

const vp8FilterAsm = true

// vp8FilterY is VP8FilterLuma's kernel, for thresholds vp8FilterFits passes.
//
//go:noescape
func vp8FilterY(p *byte, stride, edges, limit, ilevel, hev int)

// vp8FilterUV is VP8FilterChroma's kernel, filtering u and v together.
//
//go:noescape
func vp8FilterUV(u, v *byte, stride, edges, limit, ilevel, hev int)
