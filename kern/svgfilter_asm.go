//go:build amd64 || arm64

package kern

const morphAsm = true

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
