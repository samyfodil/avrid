package vp8

import (
	"encoding/binary"
	"math/bits"
)

// boolDec is VP8's boolean entropy decoder (RFC 6386 section 7), reading
// as libwebp's does: seven bytes at a time while eight remain, then byte by
// byte, then zeros past the end, as libvpx's vp8dx_bool_decoder_fill.
type boolDec struct {
	buf   []byte
	pos   int // past len(buf) by the zero bytes read past the end
	value uint64
	rng   uint32 // range - 1
	bits  int    // the bits of value below the 8 being decoded
}

func (b *boolDec) init(buf []byte) {
	*b = boolDec{buf: buf, rng: 254, bits: -8}
	b.load()
}

func (b *boolDec) load() {
	b.value, b.pos, b.bits = fill(b.buf, b.pos, b.value, b.bits)
}

// fill is load for a decoder whose state is held apart.
func fill(buf []byte, pos int, value uint64, nb int) (uint64, int, int) {
	if pos+8 <= len(buf) {
		return value<<56 | binary.BigEndian.Uint64(buf[pos:])>>8, pos + 7, nb + 56
	}
	var x byte
	if uint(pos) < uint(len(buf)) {
		x = buf[pos]
	}
	return value<<8 | uint64(x), pos + 1, nb + 8
}

// eof reports whether the decoder read a zero byte past the end of its
// data, as libwebp's VP8LoadFinalBytes sets eof_.
func (b *boolDec) eof() bool {
	return b.pos > len(b.buf)
}

// overrun reports whether the decoder read bits past the end of its data,
// which libvpx's vp8dx_bool_error takes as corruption.
func (b *boolDec) overrun() bool {
	return 8*(b.pos-len(b.buf)) > b.bits+8
}

func (b *boolDec) bit(prob uint8) bool {
	if b.bits < 0 {
		b.load()
	}
	var bit bool
	b.value, b.rng, b.bits, bit = decide(b.value, b.rng, b.bits, prob)
	return bit
}

// decide is the bit of probability prob/256 of being 0 that a decoder
// with value, rng and nb bits below the 8 being decoded, nb >= 0, reads,
// and its state after it, as libwebp's VP8GetBit.
func decide(value uint64, rng uint32, nb int, prob uint8) (uint64, uint32, int, bool) {
	pos := uint(nb) & 63
	split := rng * uint32(prob) >> 8
	bit := uint32(value>>pos) > split
	if bit {
		rng -= split
		value -= uint64(split+1) << pos
	} else {
		rng = split + 1
	}
	// rng is now from 1 to 255.
	shift := uint(bits.LeadingZeros32(rng)-24) & 7
	return value, rng<<shift - 1, nb - int(shift), bit
}

// signed is v, or -v where the bit of probability one half read next is
// set, with the decoder's state after it, as libwebp's VP8GetSigned. It
// needs rng < 254, as it is after any bit.
func signed(value uint64, rng uint32, nb int, v int32) (uint64, uint32, int, int32) {
	pos := uint(nb) & 63
	split := rng >> 1
	mask := int32(split-uint32(value>>pos)) >> 31
	value -= uint64((split+1)&uint32(mask)) << pos
	return value, (rng + uint32(mask)) | 1, nb - 1, (v ^ mask) - mask
}

// refill is load for a decoder whose value and bits are held apart.
func (b *boolDec) refill(value uint64, nb int) (uint64, int) {
	value, b.pos, nb = fill(b.buf, b.pos, value, nb)
	return value, nb
}

// lit reads an n-bit unsigned literal, most significant bit first.
func (b *boolDec) lit(n int) int {
	v := 0
	for range n {
		v <<= 1
		if b.bit(128) {
			v |= 1
		}
	}
	return v
}

// opt reads a flag and, if it is set, an n-bit magnitude and its sign.
func (b *boolDec) opt(n int) int {
	if !b.bit(128) {
		return 0
	}
	v := b.lit(n)
	if b.bit(128) {
		return -v
	}
	return v
}

func bit01(b bool) int {
	if b {
		return 1
	}
	return 0
}
