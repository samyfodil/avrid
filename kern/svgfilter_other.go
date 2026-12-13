//go:build !amd64 && !arm64

package kern

const morphAsm = false

func morphRun(dst *byte, dstep int, src *byte, sstep int, n, c, k int, dilate uint32) {
	panic("unreachable")
}

func morphPick(dst *byte, dstep int, a, b *byte, n int, dilate uint32) { panic("unreachable") }
