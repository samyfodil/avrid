//go:build !amd64 && !arm64

package kern

func av1Asm() bool { return false }

func av1Cdef8(dst *byte, ds int, tmp *int16, w, h int, off *[6]int, pri, sec uint64) {
	panic("unreachable")
}

func av1MCH(dst *int16, src *byte, ss, w, rows int, f *[8]int8) { panic("unreachable") }

func av1MCUp(dst *int16, src *byte, ss, w, rows int) { panic("unreachable") }

func av1MCVPut(dst *byte, ds int, mid *int16, w, h int, f *[8]int8) { panic("unreachable") }

func av1MCVPrep(dst *int16, mid *int16, w, h int, f *[8]int8) { panic("unreachable") }

func av1MCPack(dst *byte, ds int, mid *int16, w, h int) { panic("unreachable") }

func av1MCAvg(dst *byte, ds int, t0, t1 *int16, w, h int) { panic("unreachable") }

func av1MCWAvg(dst *byte, ds int, t0, t1 *int16, w, h, fwd int) { panic("unreachable") }

func av1WienerH(mid *int16, src *int16, ss, w, n, rows int, hf *[7]int16) { panic("unreachable") }

func av1WienerV(dst *byte, ds int, mid *int16, w, n, h int, vf *[7]int16) { panic("unreachable") }

func av1CdefCost(src *byte, ss int, cost *[8]int32) { panic("unreachable") }
