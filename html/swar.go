package html

import "math/bits"

// Byte-parallel tests on eight bytes packed in a uint64, first byte lowest.
// A mask has the high bit of each matching byte set; only the lowest one is
// reliable, as bits above it can be set by the borrow it causes.

const (
	ones  = 0x0101010101010101
	highs = 0x8080808080808080
)

// eqMask marks the bytes of w equal to c.
func eqMask(w uint64, c byte) uint64 {
	x := w ^ ones*uint64(c)
	return (x - ones) &^ x & highs
}

// ltMask marks the bytes of w below c, which must be at most 0x80.
func ltMask(w uint64, c byte) uint64 { return (w - ones*uint64(c)) &^ w & highs }

// firstByte is the index of the lowest marked byte of a nonzero mask.
func firstByte(m uint64) int { return bits.TrailingZeros64(m) >> 3 }
