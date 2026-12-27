//go:build !amd64 && !arm64

package kern

func vp9MCAsm() bool { return false }

func vp9ConvH(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int) {
	panic("unreachable")
}

func vp9ConvV(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int) {
	panic("unreachable")
}
