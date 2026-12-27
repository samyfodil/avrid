package h264

import (
	"encoding/binary"
	"math/bits"
)

// bitReader reads an RBSP, its emulation prevention bytes removed, most
// significant bit first. Reads past the end give zeros and are seen by
// over.
type bitReader struct {
	b   []byte
	pos int // in bits
	end int // the bits there are
}

func (r *bitReader) init(b []byte) {
	r.b, r.pos, r.end = b, 0, len(b)*8
}

func (r *bitReader) over() bool { return r.pos > r.end }
func (r *bitReader) left() int  { return r.end - r.pos }

// peek32 gives the next 32 bits.
func (r *bitReader) peek32() uint32 {
	p := r.pos >> 3
	if p+8 <= len(r.b) {
		return uint32(binary.BigEndian.Uint64(r.b[p:]) << (r.pos & 7) >> 32)
	}
	var v uint64
	for i := range 8 {
		v <<= 8
		if p+i < len(r.b) && p+i >= 0 {
			v |= uint64(r.b[p+i])
		}
	}
	return uint32(v << (r.pos & 7) >> 32)
}

func (r *bitReader) u(n int) uint32 {
	if n == 0 {
		return 0
	}
	v := r.peek32() >> (32 - n)
	r.pos += n
	return v
}

func (r *bitReader) u1() uint32 {
	p := r.pos >> 3
	var v uint32
	if p < len(r.b) {
		v = uint32(r.b[p]>>(7-r.pos&7)) & 1
	}
	r.pos++
	return v
}

func (r *bitReader) flag() bool { return r.u1() != 0 }

func (r *bitReader) skip(n int) { r.pos += n }

// ue reads an Exp-Golomb code (9.1), up to 2^32-2; a longer one reads as
// that and puts the reader past its end.
func (r *bitReader) ue() uint32 {
	v := r.peek32()
	if v >= 1<<16 {
		lz := bits.LeadingZeros32(v)
		r.pos += 2*lz + 1
		return v>>(31-2*lz) - 1
	}
	lz := bits.LeadingZeros32(v)
	if lz >= 32 {
		r.pos = r.end + 1
		return 1<<32 - 2
	}
	r.pos += lz
	v = r.u(lz + 1)
	return v - 1
}

// se reads a signed Exp-Golomb code (9.1.1).
func (r *bitReader) se() int32 {
	k := r.ue()
	if k&1 != 0 {
		return int32((k + 1) >> 1)
	}
	return -int32(k >> 1)
}

// te reads a truncated Exp-Golomb code whose range is 0..max (9.1.2).
func (r *bitReader) te(max int) uint32 {
	if max > 1 {
		return r.ue()
	}
	return r.u1() ^ 1
}

// moreRBSP is more_rbsp_data(): whether anything but the stop bit and
// the zeros after it is left.
func (r *bitReader) moreRBSP() bool { return r.pos < r.end-1 }

func (r *bitReader) aligned() bool { return r.pos&7 == 0 }

// unescape copies a NAL unit's payload to dst without its emulation
// prevention bytes (7.4.1) and returns it with the trailing zeros
// (cabac_zero_words) removed, and the bit length up to its stop bit.
func unescape(dst, src []byte) ([]byte, int) {
	dst = dst[:0]
	zeros := 0
	for i := 0; i < len(src); i++ {
		c := src[i]
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		dst = append(dst, c)
	}
	n := len(dst)
	for n > 0 && dst[n-1] == 0 {
		n--
	}
	dst = dst[:n]
	if n == 0 {
		return dst, 0
	}
	return dst, n*8 - bits.TrailingZeros8(dst[n-1]) - 1
}
