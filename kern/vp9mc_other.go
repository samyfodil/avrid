//go:build !amd64 && !arm64

package kern

func vp9MCAsm() bool { return false }

func vp9ConvH(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int) {
	panic("unreachable")
}

func vp9ConvV(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int) {
	panic("unreachable")
}

func vp9LFAsm() bool { return false }

func vp9LF(s *byte, across, along, kind int, thr uint64, scratch *byte) { panic("unreachable") }
func vp9LF16(s *uint16, across, along, kind int, thr uint64, scratch *byte, bd int) {
	panic("unreachable")
}

func vp9IdctAsm() bool { return false }

func vp9Idct4(dst *byte, stride int, coef *int32) { panic("unreachable") }

func vp9Idct8(dst *byte, stride int, coef *int32) { panic("unreachable") }

func vp9IdctHi4(dst *uint16, stride int, coef *int32, top int) { panic("unreachable") }

func vp9IdctHi8(dst *uint16, stride int, coef *int32, top int) { panic("unreachable") }

func vp9ConvH16(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, avg, max int) {
	panic("unreachable")
}

func vp9ConvV16(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, avg, max int) {
	panic("unreachable")
}
