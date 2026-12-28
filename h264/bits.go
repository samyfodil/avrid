package h264

import (
	"bytes"
	"encoding/binary"
	"math/bits"
)

// bitReader reads an RBSP, its emulation prevention bytes removed, most
// significant bit first, as FFmpeg's checked GetBitContext does: the
// position stops 8 bits past the end, and reads there see the bytes that
// follow the RBSP in b, then zeros. Reads past the end are seen by over.
type bitReader struct {
	b   []byte
	pos int // in bits
	end int // the bits there are
	lim int // end+8, where the position stops
}

func (r *bitReader) init(b []byte) { r.b, r.pos = b, 0; r.setEnd(len(b) * 8) }

func (r *bitReader) setEnd(n int) { r.end, r.lim = n, n+8 }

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
	r.pos = min(r.pos+n, r.lim)
	return v
}

func (r *bitReader) u1() uint32 {
	p := r.pos >> 3
	var v uint32
	if p < len(r.b) {
		v = uint32(r.b[p]>>(7-r.pos&7)) & 1
	}
	r.pos = min(r.pos+1, r.lim)
	return v
}

func (r *bitReader) flag() bool { return r.u1() != 0 }

func (r *bitReader) skip(n int) { r.pos = min(r.pos+n, r.lim) }

// ue reads an Exp-Golomb code (9.1), up to 2^32-2; a longer one reads as
// that and puts the reader past its end.
func (r *bitReader) ue() uint32 {
	v := r.peek32()
	if v >= 1<<16 {
		lz := bits.LeadingZeros32(v)
		r.pos = min(r.pos+2*lz+1, r.lim)
		return v>>(31-2*lz) - 1
	}
	lz := bits.LeadingZeros32(v)
	if lz >= 32 {
		r.pos = r.end + 1
		return 1<<32 - 2
	}
	r.pos = min(r.pos+lz, r.lim)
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

// unescape gives a NAL unit's payload without its emulation prevention
// bytes (7.4.1): src itself if it has none, else a copy in *buf. It
// removes the trailing zeros (cabac_zero_words) and gives the bit length
// up to the stop bit.
func unescape(buf *[]byte, src []byte) ([]byte, int) {
	dst := src
	if i := bytes.Index(src, emulation); i >= 0 {
		dst = (*buf)[:0]
		for ; i >= 0; i = bytes.Index(src, emulation) {
			dst = append(dst, src[:i+2]...)
			src = src[i+3:]
		}
		dst = append(dst, src...)
		*buf = dst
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

var emulation = []byte{0, 0, 3}
