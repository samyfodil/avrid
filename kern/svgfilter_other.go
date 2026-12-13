//go:build !amd64 && !arm64

package kern

const (
	morphAsm = false
	arithAsm = false

	convolveAsm = false
	turbAsm     = false
	pdAsm       = false
	transferAsm = false
	displaceAsm = false
	lightAsm    = false
	blendAsm    = false
)

func morphRun(dst *byte, dstep int, src *byte, sstep int, n, c, k int, dilate uint32) {
	panic("unreachable")
}

func morphPick(dst *byte, dstep int, a, b *byte, n int, dilate uint32) { panic("unreachable") }

func arithmetic4(out, a, b *byte, n int, k *[4]float64, t *[256]float64) { panic("unreachable") }

func convolve4(out, src, pre *byte, n, stride, ow, oh int, k *float32, div, bias float64, straight uint32) {
	panic("unreachable")
}

func turbRow(out *byte, n, x int, ox, py float64, lat *int32, grad *float64, fx, fy float64, octaves int, flags uint32, st *[4]int) {
	panic("unreachable")
}

func porterDuff4(out, a, b *byte, n int, ma, ca, mb, cb uint32) { panic("unreachable") }

func transfer1(b *byte, n int, lut *[1024]byte, r *[256]uint64) { panic("unreachable") }

func displace4(out, m, src *byte, n, x, y, w, h int, scale float32, xc, yc int) {
	panic("unreachable")
}

func light1(out, src *byte, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, flags uint32, e int) {
	panic("unreachable")
}

func feBlend4(out, a, b *byte, n int, k *[10]int32) {
	panic("unreachable")
}
