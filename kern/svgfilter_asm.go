//go:build amd64 || arm64

package kern

const (
	morphAsm = true
	arithAsm = true

	convolveAsm = true
	turbAsm     = true
	pdAsm       = true
	transferAsm = true
	displaceAsm = true
	lightAsm    = true
	blendAsm    = true
)

// morphRun sets n pixels of dst, dstep bytes apart, each to the extreme
// of the pixel before it in dst and its pixel of src, sstep bytes apart;
// or, where c is 0, to its pixel of src alone, c then starting again at
// k-1 and counting down a pixel. It reads the pixel before dst's first
// at dst-dstep.
//
//go:noescape
func morphRun(dst *byte, dstep int, src *byte, sstep int, n, c, k int, dilate uint32)

// morphPick sets n pixels of dst, dstep bytes apart, to the extremes of
// the pixels of a and b.
//
//go:noescape
func morphPick(dst *byte, dstep int, a, b *byte, n int, dilate uint32)

// arithmetic4 is Arithmetic for n pixels, t being unit255.
//
//go:noescape
func arithmetic4(out, a, b *byte, n int, k *[4]float64, t *[256]float64)

// convolve4 is ConvolveRow for n pixels, its colors straight if straight
// is 1, when pre is read.
//
//go:noescape
func convolve4(out, src, pre *byte, n, stride, ow, oh int, k *float32, div, bias float64, straight uint32)

// turbRow is TurbulenceRow for n pixels from x with lattice lat and
// gradients grad, for octaves 0..64; flags has 1 if fractal, 2 if
// stitched by st.
//
//go:noescape
func turbRow(out *byte, n, x int, ox, py float64, lat *int32, grad *float64, fx, fy float64, octaves int, flags uint32, st *[4]int)

// porterDuff4 is PorterDuff for n pixels, a multiple of 4, with weights
// (alpha & m) ^ c.
//
//go:noescape
func porterDuff4(out, a, b *byte, n int, ma, ca, mb, cb uint32)

// transfer1 is Transfer for n pixels, one at a time, with r recip.
//
//go:noescape
func transfer1(b *byte, n int, lut *[1024]byte, r *[256]uint64)

// displace4 is DisplaceRow for n pixels, a multiple of 4, from x, with
// x+n and y under 2²⁴ and scale finite.
//
//go:noescape
func displace4(out, m, src *byte, n, x, y, w, h int, scale float32, xc, yc int)

// light1 is lightRow for n pixels, one at a time, with numbers within 2⁵⁰⁰;
// flags are 1 for a point light, 2 for specular, raising to e.
//
//go:noescape
func light1(out, src *byte, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, flags uint32, e int)

// feBlend4 is Blend for n pixels, a multiple of 4, by k, a row of blendKs.
//
//go:noescape
func feBlend4(out, a, b *byte, n int, k *[10]int32)
