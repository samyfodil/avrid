//go:build !amd64 && !arm64

package kern

func av1Asm() bool { return false }

func av1Cdef8(dst *byte, ds int, tmp *int16, w, h int, off *[6]int, pri, sec uint64) {
	panic("unreachable")
}
