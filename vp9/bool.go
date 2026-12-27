package vp9

import (
	"encoding/binary"
	"math/bits"
)

// bitReader reads the uncompressed header, most significant bit first,
// and zeros past its end as libvpx's vpx_read_bit_buffer gives errors
// there.
type bitReader struct {
	buf []byte
	pos int // in bits
	err bool
}

func (r *bitReader) bit() int {
	p := r.pos >> 3
	if p >= len(r.buf) {
		r.err = true
		return 0
	}
	b := int(r.buf[p]>>(7-uint(r.pos&7))) & 1
	r.pos++
	return b
}

func (r *bitReader) lit(n int) int {
	v := 0
	for range n {
		v = v<<1 | r.bit()
	}
	return v
}

// signed is vpx_rb_read_signed_literal: a magnitude, then its sign.
func (r *bitReader) signed(n int) int {
	v := r.lit(n)
	if r.bit() != 0 {
		return -v
	}
	return v
}

func (r *bitReader) bytes() int { return (r.pos + 7) >> 3 }

// boolDec is VP9's boolean decoder, libvpx's vpx_reader, kept as it
// keeps its state so that it ends and fails where vpx_reader does.
type boolDec struct {
	buf   []byte
	pos   int
	value uint64
	count int
	rng   uint64
}

const lotsOfBits = 0x40000000

// init is vpx_reader_init: it is false if the marker bit is set.
func (b *boolDec) init(buf []byte) bool {
	*b = boolDec{buf: buf, count: -8, rng: 255}
	b.fill()
	return !b.bit(128)
}

// fill is vpx_reader_fill.
func (b *boolDec) fill() {
	left := len(b.buf) - b.pos
	shift := 48 - b.count
	if left > 8 {
		n := shift&^7 + 8
		v := binary.BigEndian.Uint64(b.buf[b.pos:]) >> (64 - uint(n))
		b.count += n
		b.pos += n >> 3
		b.value |= v << uint(shift&7)
		return
	}
	over := shift + 8 - left*8
	end := 0
	if over >= 0 {
		b.count += lotsOfBits
		end = over
	}
	if over < 0 || left > 0 {
		for ; shift >= end; shift -= 8 {
			b.count += 8
			b.value |= uint64(b.buf[b.pos]) << uint(shift)
			b.pos++
		}
	}
}

// overrun is vpx_reader_has_error: whether the decoder read past the end
// of its data.
func (b *boolDec) overrun() bool { return b.count > 64 && b.count < lotsOfBits }

// end is vpx_reader_find_end: where the data the decoder read ends.
func (b *boolDec) end() int {
	p, c := b.pos, b.count
	for c > 8 && c < 64 {
		c -= 8
		p--
	}
	return p
}

func (b *boolDec) bit(prob uint8) bool {
	if b.count < 0 {
		b.fill()
	}
	r, bit := b.reader().read(prob)
	b.set(r)
	return bit
}

// reader is a boolDec's value, count and range, held in locals as
// decode_coefs holds vpx_reader's: while count is negative it must be
// refilled before it reads.
type reader struct {
	value uint64
	count int
	rng   uint64
}

func (b *boolDec) reader() reader { return reader{b.value, b.count, b.rng} }

func (b *boolDec) set(r reader) { b.value, b.count, b.rng = r.value, r.count, r.rng }

// refill is vpx_reader_fill for r.
func (b *boolDec) refill(r reader) reader {
	b.set(r)
	b.fill()
	return b.reader()
}

// read is vpx_read without its fill. Its split, (rng*prob + 256 -
// prob) >> 8, is the same as (rng-1)*prob >> 8 + 1.
func (r reader) read(prob uint8) (reader, bool) {
	rng := (r.rng-1)*uint64(prob)>>8 + 1
	big := rng << 56
	bit := r.value >= big
	if bit {
		rng = r.rng - rng
		r.value -= big
	}
	shift := uint(bits.LeadingZeros8(uint8(rng)))
	r.rng = rng << shift
	r.value <<= shift
	r.count -= int(shift)
	return r, bit
}

// sign reads a bit at probability 128, as read does, as 0 or -1,
// without branching on it, which is as likely set as not. With rng in
// [128, 255], what is left of it is in [64, 128], and needs a shift of 1
// unless it is 128.
func (r reader) sign() (reader, int) {
	split := (r.rng-1)>>1 + 1
	big := split << 56
	var set uint64
	if r.value >= big {
		set = ^set
	}
	r.value -= big & set
	rng := split + (r.rng-2*split)&set
	shift := 1 &^ (rng >> 7)
	r.rng = rng << shift
	r.value <<= shift
	r.count -= int(shift)
	return r, int(set)
}

func (b *boolDec) bitInt(prob uint8) int {
	if b.bit(prob) {
		return 1
	}
	return 0
}

// lit reads an n-bit unsigned literal, most significant bit first.
func (b *boolDec) lit(n int) int {
	v := 0
	for range n {
		v = v<<1 | b.bitInt(128)
	}
	return v
}

// tree reads a symbol of tree t, vpx_read_tree: a node's children are at
// t[i] and t[i+1], leaves are the symbol negated.
func (b *boolDec) tree(t []int8, probs []uint8) int {
	i := 0
	for {
		i = int(t[i+b.bitInt(probs[i>>1])])
		if i <= 0 {
			return -i
		}
	}
}
