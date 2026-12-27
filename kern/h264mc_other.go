//go:build !amd64 && !arm64

package kern

func h264MCAsm() bool { return false }

func h264LumaH(dst *byte, ds int, src *byte, ss, w, h int) { panic("unreachable") }

func h264LumaV(dst *byte, ds int, src *byte, ss, w, h int) { panic("unreachable") }

func h264LumaHV(dst *byte, ds int, src *byte, ss, w, h int) { panic("unreachable") }

func h264Avg(dst *byte, ds int, a *byte, as int, b *byte, bs, w, h int) { panic("unreachable") }

func h264ChromaMC(dst *byte, ds int, src *byte, ss, w, h, abcd int) { panic("unreachable") }

func h264Weight(dst *byte, ds int, p *byte, ps, w, h, wt, round, denom, o int) {
	panic("unreachable")
}

func h264Biweight(dst *byte, ds int, a *byte, as int, b *byte, bs, w, h, w0, w1, denom, o int) {
	panic("unreachable")
}
