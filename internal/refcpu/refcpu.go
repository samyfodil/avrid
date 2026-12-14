// Package refcpu tells tests whether this CPU computes as the one
// Chrome's references were made on did, where Skia leaves it to the CPU.
package refcpu

import (
	"encoding/binary"
	"hash/fnv"
	"math"

	"github.com/samyfodil/avrid/kern"
)

// intelRcp is the hash of the reciprocal estimates the Intel CPU the
// references were made on gives for the floats from 1 to 2 in steps of
// 2⁻¹⁶.
const intelRcp = 0x831cd0a49a81bfa5

// RcpHash is the hash of kern.RcpFast's estimates here for the floats
// from 1 to 2 in steps of 2⁻¹⁶.
func RcpHash() uint64 {
	h := fnv.New64a()
	var b [4]byte
	for i := range 1 << 16 {
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(kern.RcpFast(1+float32(i)/(1<<16))))
		h.Write(b[:])
	}
	return h.Sum64()
}

// IntelRcp reports whether kern.RcpFast, the CPU's estimate of a
// reciprocal as Skia's raster pipeline takes it, gives what it gave on the
// Intel CPU Chrome's references were drawn on. AMD's and Arm's estimates
// differ in their last bits, which turns some pixels of the color-dodge,
// color-burn and luminosity blend modes and of COLR glyphs a level.
func IntelRcp() bool { return RcpHash() == intelRcp }
