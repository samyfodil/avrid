package kern

import "encoding/binary"

// DEFLATE's Huffman tables, as package inflate builds them, are indexed by
// the next InflateLitRoot (literal/length) or InflateDistRoot (distance)
// bits of input, LSB first, and hold InflateLitSize and InflateDistSize
// entries: past the root, the subtables. An entry's low byte is the bits
// it takes: its code's, plus the extra bits of a length or distance, or
// both codes of two literals. Bits 8-11 are the code's own length (the
// first literal's, for two), or a link's subtable index width. The flags
// are in bits 12-15 and the value in the top half: a literal byte (and
// the second literal above it), a length or distance base, or a link's
// subtable offset. An InflateExc entry without InflateLink is the end of
// block when its value is 1 and a code that does not exist when it is 0.
// As in DEFLATE, a length with its extra bits is at most 258.
const (
	InflateLink = 1 << 12
	InflateExc  = 1 << 13
	InflatePair = 1 << 14
	InflateLit  = 1 << 15
	InflateEOB  = InflateExc | 1<<16

	InflateLitRoot  = 11
	InflateDistRoot = 8
	InflateLitSize  = 1 << 12
	InflateDistSize = 1 << 10
)

// InflateFast's results.
const (
	// InflateMore: less input or output room is left than a step may
	// need, and the caller finishes the block.
	InflateMore = iota
	// InflateEnd: the end-of-block code was decoded.
	InflateEnd
	// InflateCorrupt: a code that does not exist, or a distance before the
	// start of out. The state is then unspecified.
	InflateCorrupt
)

// InflateState is a DEFLATE decoder's position: Bits holds NB (at most 63)
// bits of input, LSB first, and above them zeros or the input bits that
// follow; Pos is the next byte of input to load and Op the next byte of
// output.
type InflateState struct {
	Bits uint64
	NB   uint
	Pos  int
	Op   int
}

// InflateRoom is the output room a step needs: two literals and a 258-byte
// match copied 16 bytes at a time.
const InflateRoom = 4 + 272 + 4

const inflateChunk = 16 << 10

// InflateFast decodes the literal/length and distance codes of a DEFLATE
// block from in into out, from s, with the tables lit and dist. out also
// holds the window: a match copies from before s.Op. Each step tops s.Bits
// up as package inflate does: it ORs in the 8 bytes at s.Pos shifted left
// by s.NB, advances s.Pos by (63-s.NB)/8 and sets s.NB to s.NB|56; then it
// decodes up to three literals, or a length and distance after one or two
// of them, refilling once more before those. It stops before a step when
// fewer than 8 bytes of in are left at s.Pos or fewer than InflateRoom
// bytes of out at s.Op, and returns InflateMore; the caller decodes the
// rest. Bytes of out past s.Op may be overwritten.
func InflateFast(s *InflateState, in, out []byte, lit *[InflateLitSize]uint32, dist *[InflateDistSize]uint32) int {
	if s.NB > 63 || s.Pos < 0 || s.Op < 0 || s.Pos > len(in) {
		panic("kern: bad inflate state")
	}
	end := len(out) - InflateRoom
	if !inflateAsm {
		return inflateFastRef(s, in, out, lit, dist, end)
	}
	for {
		if s.Pos > len(in)-8 || s.Op > end {
			return InflateMore
		}
		if r := inflateKernel(s, in, out, lit, dist, min(end, s.Op+inflateChunk)); r != InflateMore {
			return r
		}
	}
}

// For a distance d under 8, repeatWord[d] repeats a d-byte value across a
// word by multiplication. A word of the repeating pattern shifted right
// and left by rotateWord[d][0] and [1] bits and joined is the word after
// it, and by [2] and [3] the word 16 bytes on.
var (
	repeatWord = [8]uint64{1: 0x0101010101010101, 2: 0x0001000100010001, 3: 0x0001000001000001, 4: 0x0000000100000001, 5: 1<<40 | 1, 6: 1<<48 | 1, 7: 1<<56 | 1}
	rotateWord = func() (t [8][4]uint8) {
		for d := 1; d < 8; d++ {
			r8, r16 := 8%d, 16%d
			t[d] = [4]uint8{uint8(8 * r8), uint8(8 * (d - r8)), uint8(8 * r16), uint8(8 * (d - r16))}
		}
		return t
	}()
)

// inflateFastRef is the kernel's reference: InflateFast for as long as
// s.Pos <= len(in)-8 and s.Op <= end before each step, with end at most
// len(out)-InflateRoom.
func inflateFastRef(s *InflateState, in, out []byte, lit *[InflateLitSize]uint32, dist *[InflateDistSize]uint32, end int) int {
	bits, nb, op := s.Bits, s.NB, s.Op
	in0 := in
	in = in[s.Pos:]
	r := InflateMore
	for len(in) >= 8 && op <= end {
		// At least 56 bits after a refill: three literals of at most
		// InflateLitRoot bits each, or a length and a distance with their extra
		// bits, 48 at most.
		bits |= binary.LittleEndian.Uint64(in) << (nb & 63)
		in = in[(63-nb)>>3:]
		nb |= 56
		e := lit[bits&(1<<InflateLitRoot-1)]
		if e&InflateLit != 0 {
			bits >>= e & 63
			nb -= uint(e & 63)
			binary.LittleEndian.PutUint16(out[op:], uint16(e>>16))
			op += 1 + int(e>>14&1)
			e = lit[bits&(1<<InflateLitRoot-1)]
			if e&InflateLit != 0 {
				bits >>= e & 63
				nb -= uint(e & 63)
				binary.LittleEndian.PutUint16(out[op:], uint16(e>>16))
				op += 1 + int(e>>14&1)
				e = lit[bits&(1<<InflateLitRoot-1)]
				if e&InflateLit != 0 {
					bits >>= e & 63
					nb -= uint(e & 63)
					binary.LittleEndian.PutUint16(out[op:], uint16(e>>16))
					op += 1 + int(e>>14&1)
					continue
				}
			}
			// The refill keeps the low bits, so e stays the entry.
			if len(in) < 8 {
				break
			}
			bits |= binary.LittleEndian.Uint64(in) << (nb & 63)
			in = in[(63-nb)>>3:]
			nb |= 56
		}
		if e&InflateExc != 0 {
			if e&InflateLink == 0 {
				if e != InflateEOB|e&0xfff {
					return InflateCorrupt
				}
				bits >>= e & 63
				nb -= uint(e & 63)
				r = InflateEnd
				break
			}
			bits >>= InflateLitRoot
			nb -= InflateLitRoot
			e = lit[(e>>16+uint32(bits)&(1<<(e>>8&15)-1))&(InflateLitSize-1)]
			if e&InflateLit != 0 {
				bits >>= e & 63
				nb -= uint(e & 63)
				out[op] = byte(e >> 16)
				op++
				continue
			}
			if e&InflateExc != 0 {
				if e != InflateEOB|e&0xfff {
					return InflateCorrupt
				}
				bits >>= e & 63
				nb -= uint(e & 63)
				r = InflateEnd
				break
			}
		}
		saved := bits
		bits >>= e & 63
		nb -= uint(e & 63)
		length := int(e>>16) + int(saved&(1<<(e&63)-1)>>(e>>8&15))

		d := dist[bits&(1<<InflateDistRoot-1)]
		if d&InflateExc != 0 {
			if d&InflateLink == 0 {
				return InflateCorrupt
			}
			bits >>= InflateDistRoot
			nb -= InflateDistRoot
			d = dist[(d>>16+uint32(bits)&(1<<(d>>8&15)-1))&(InflateDistSize-1)]
			if d&InflateExc != 0 {
				return InflateCorrupt
			}
		}
		saved = bits
		bits >>= d & 63
		nb -= uint(d & 63)
		dd := int(d>>16) + int(saved&(1<<(d&63)-1)>>(d>>8&15))
		if dd > op {
			return InflateCorrupt
		}
		src := op - dd
		switch {
		case dd >= 16:
			binary.LittleEndian.PutUint64(out[op:], binary.LittleEndian.Uint64(out[src:]))
			for i := 8; i < length; i += 16 {
				binary.LittleEndian.PutUint64(out[op+i:], binary.LittleEndian.Uint64(out[src+i:]))
				binary.LittleEndian.PutUint64(out[op+i+8:], binary.LittleEndian.Uint64(out[src+i+8:]))
			}
		case dd >= 8:
			for i := 0; i < length; i += 8 {
				binary.LittleEndian.PutUint64(out[op+i:], binary.LittleEndian.Uint64(out[src+i:]))
			}
		default:
			// The distance's bytes repeated to a word. When 8 is not a
			// multiple of the distance, the next word and the one 16
			// bytes on are rotations of the pattern: the word shifted
			// right and left by rotateWord's bits and joined.
			w := (binary.LittleEndian.Uint64(out[src:]) & (1<<(8*dd) - 1)) * repeatWord[dd]
			binary.LittleEndian.PutUint64(out[op:], w)
			if 8%dd == 0 {
				for i := 8; i < length; i += 16 {
					binary.LittleEndian.PutUint64(out[op+i:], w)
					binary.LittleEndian.PutUint64(out[op+i+8:], w)
				}
				break
			}
			t := &rotateWord[dd]
			r8, l8, r16, l16 := uint(t[0]), uint(t[1]), uint(t[2]), uint(t[3])
			w1, w2 := w>>r8|w<<l8, w>>r16|w<<l16
			for i := 8; i < length; i += 16 {
				binary.LittleEndian.PutUint64(out[op+i:], w1)
				binary.LittleEndian.PutUint64(out[op+i+8:], w2)
				w1, w2 = w1>>r16|w1<<l16, w2>>r16|w2<<l16
			}
		}
		op += length
	}
	s.Bits, s.NB, s.Pos, s.Op = bits, nb, len(in0)-len(in), op
	return r
}
