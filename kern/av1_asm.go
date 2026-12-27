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

// The motion compensation passes take w 4, 8 or a multiple of 16. av1MCH
// and av1MCUp read src from three samples before each row's first to
// up to 16 after its last.

//go:noescape
func av1MCH(dst *int16, src *byte, ss, w, rows int, f *[8]int8)

//go:noescape
func av1MCUp(dst *int16, src *byte, ss, w, rows int)

//go:noescape
func av1MCVPut(dst *byte, ds int, mid *int16, w, h int, f *[8]int8)

//go:noescape
func av1MCVPrep(dst *int16, mid *int16, w, h int, f *[8]int8)

//go:noescape
func av1MCPack(dst *byte, ds int, mid *int16, w, h int)

//go:noescape
func av1MCAvg(dst *byte, ds int, t0, t1 *int16, w, h int)

//go:noescape
func av1MCWAvg(dst *byte, ds int, t0, t1 *int16, w, h, fwd int)

// The Wiener passes take n columns, a multiple of 8, of rows w halfwords
// apart in mid: av1WienerH filters rows of src, ss halfwords apart, from
// the left of each window, av1WienerV the rows of mid from the top of
// each window.

//go:noescape
func av1WienerH(mid *int16, src *int16, ss, w, n, rows int, hf *[7]int16)

//go:noescape
func av1WienerV(dst *byte, ds int, mid *int16, w, n, h int, vf *[7]int16)

// av1CdefCost is av1CdefCostRef for the block at src.
//
//go:noescape
func av1CdefCost(src *byte, ss int, cost *[8]int32)
