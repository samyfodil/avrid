package vorbis

import "encoding/binary"

// reader reads bits least significant first, as FFmpeg's checked
// little-endian GetBitContext does: a read past the end gives the bytes
// that follow in mem, zeros past those, and the position stops eight bits
// past the end.
type reader struct {
	mem  []byte
	size int // bits
	pos  int
}

func newReader(mem []byte, size int) reader { return reader{mem: mem, size: size} }

// word is the 32 bits of mem from byte i on, zero past its end.
func (r *reader) word(i int) uint32 {
	if i+4 <= len(r.mem) {
		return binary.LittleEndian.Uint32(r.mem[i:])
	}
	var w uint32
	for k := 3; k >= 0; k-- {
		w <<= 8
		if i+k < len(r.mem) {
			w |= uint32(r.mem[i+k])
		}
	}
	return w
}

func (r *reader) peek(n int) uint32 {
	return r.word(r.pos>>3) >> (r.pos & 7) & (1<<n - 1)
}

func (r *reader) skip(n int) { r.pos = min(r.pos+n, r.size+8) }

// bits is get_bits, for n up to 25.
func (r *reader) bits(n int) uint32 {
	v := r.peek(n)
	r.skip(n)
	return v
}

// long is get_bits_long, for n up to 32.
func (r *reader) long(n int) uint32 {
	if n <= 25 {
		return r.bits(n)
	}
	v := r.bits(16)
	return v | r.bits(n-16)<<16
}

func (r *reader) bits64(n int) uint64 {
	if n <= 32 {
		return uint64(r.long(n))
	}
	v := uint64(r.long(32))
	return v | uint64(r.long(n-32))<<32
}

func (r *reader) bit() bool {
	var b byte
	if i := r.pos >> 3; i < len(r.mem) {
		b = r.mem[i] >> (r.pos & 7) & 1
	}
	if r.pos < r.size+8 {
		r.pos++
	}
	return b != 0
}

func (r *reader) left() int { return r.size - r.pos }

// vlc decodes a codeword of b as get_vlc2 does with a depth of three:
// the entry's symbol, or -1 for bits that start no codeword.
func (r *reader) vlc(b *book) int {
	nb := b.bits
	e := b.table[r.peek(nb)]
	code, n := int(e.sym), int(e.len)
	for depth := 1; depth < 3 && n < 0; depth++ {
		r.skip(nb)
		nb = -n
		e = b.table[int(r.peek(nb))+code]
		code, n = int(e.sym), int(e.len)
	}
	r.skip(n)
	return code
}

// ilog is the bits needed to hold v, as vorbis.h's ilog.
func ilog(v uint32) int {
	n := 0
	for ; v > 0; v >>= 1 {
		n++
	}
	return n
}
