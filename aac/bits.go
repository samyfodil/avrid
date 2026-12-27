package aac

import "encoding/binary"

// bitReader reads a packet most significant bit first as FFmpeg's checked
// GetBitContext does: the bits past the end are the zero padding packets
// carry, and the position stops 8 bits past the end.
type bitReader struct {
	b    []byte
	pos  int
	size int // in bits
}

func (r *bitReader) init(b []byte) {
	r.b, r.pos, r.size = b, 0, len(b)*8
}

// word is the 32 bits from bit p on, zeros past the end.
func (r *bitReader) word(p int) uint32 {
	i := p >> 3
	var v uint64
	if i+8 <= len(r.b) {
		v = binary.BigEndian.Uint64(r.b[i:])
	} else {
		for k := 0; k < 8; k++ {
			v <<= 8
			if i+k < len(r.b) {
				v |= uint64(r.b[i+k])
			}
		}
	}
	return uint32(v << (p & 7) >> 32)
}

func (r *bitReader) skip(n int) {
	r.pos = max(0, min(r.pos+n, r.size+8))
}

// bits reads n bits, n at most 32.
func (r *bitReader) bits(n int) uint32 {
	if n == 0 {
		return 0
	}
	v := r.word(r.pos) >> (32 - n)
	r.skip(n)
	return v
}

func (r *bitReader) bit() uint32 { return r.bits(1) }

func (r *bitReader) flag() bool { return r.bits(1) != 0 }

// show is the next n bits, n at most 32, left where they are.
func (r *bitReader) show(n int) uint32 {
	if n == 0 {
		return 0
	}
	return r.word(r.pos) >> (32 - n)
}

func (r *bitReader) left() int { return r.size - r.pos }

func (r *bitReader) align() { r.skip(-r.pos & 7) }
