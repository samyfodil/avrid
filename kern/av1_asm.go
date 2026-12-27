//go:build amd64 || arm64

package kern

// av1Cdef8 is AV1Cdef's filter: tmp points at the block's first sample,
// off holds the byte offsets in tmp of the primary taps and the two
// secondary directions' (p0, p1, s00, s01, s10, s11), pri the primary
// strength, shift and two taps a halfword each, sec the secondary
// strength and shift.
//
//go:noescape
func av1Cdef8(dst *byte, ds int, tmp *int16, w, h int, off *[6]int, pri, sec uint64)
