//go:build amd64 || arm64

package kern

// The H.264 motion compensation kernels take the block's first sample in
// dst and in each source, rows a stride apart, and read exactly what the
// references read. All but h264ChromaMC take w 4, 8 or 16.

//go:noescape
func h264LumaH(dst *byte, ds int, src *byte, ss, w, h int)

//go:noescape
func h264LumaV(dst *byte, ds int, src *byte, ss, w, h int)

//go:noescape
func h264LumaHV(dst *byte, ds int, src *byte, ss, w, h int)

//go:noescape
func h264Avg(dst *byte, ds int, a *byte, as int, b *byte, bs, w, h int)

// h264ChromaMC takes the four weights in the bytes of abcd, A first.
//
//go:noescape
func h264ChromaMC(dst *byte, ds int, src *byte, ss, w, h, abcd int)

//go:noescape
func h264Weight(dst *byte, ds int, p *byte, ps, w, h, wt, round, denom, o int)

//go:noescape
func h264Biweight(dst *byte, ds int, a *byte, as int, b *byte, bs, w, h, w0, w1, denom, o int)
