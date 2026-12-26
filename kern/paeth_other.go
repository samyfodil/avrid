//go:build !amd64 && !arm64

package kern

const paethRowsAsm = false

func unfilterPaeth4(r0, r1, r2, r3, prev *byte, rows, n, bpp int) { panic("unreachable") }
