//go:build amd64 || arm64

package kern

const paethRowsAsm = true

// unfilterPaeth4 runs n steps of UnfilterPaethRows' kernel. Step i
// reverses Paeth on the pixel at r0+i*bpp, the one above it at prev+i*bpp,
// and the pixels at r1, r2 and r3 plus i*bpp, each a pixel left of the
// one before and in the row under it. Rows from rows on stay where they
// are.
//
//go:noescape
func unfilterPaeth4(r0, r1, r2, r3, prev *byte, rows, n, bpp int)
