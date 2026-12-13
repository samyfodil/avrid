package kern

import "encoding/binary"

// DEFLATE's Huffman tables, as package inflate builds them, are indexed by
// the next InflateLitRoot (literal/length) or InflateDistRoot (distance) bits
// of input, LSB first. An entry is value<<16 | flags: the low 4 bits are the
// bits the code takes, InflateLink marks a link to the subtable at value,
// indexed by as many more bits as bits 5-8 say, and InflateBad marks a code
// that does not exist.
const (
	InflateLink     = 1 << 4
	InflateBad      = 1 << 9
	InflateLitRoot  = 10
	InflateDistRoot = 8
)

// InflateCodes' results.
const (
	// InflateMore: less input or output room is left than a code may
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

const (
	// inflateRoom is the output room a code needs: a 258-byte match, and a
	// 16-byte store from its last byte.
	inflateRoom  = 258 + 16
	inflateChunk = 16 << 10
)

var (
	inflateLenBase   = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	inflateLenExtra  = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	inflateDistBase  = [30]uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
	inflateDistExtra = [30]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
)

// InflateCodes decodes the literal/length and distance codes of a DEFLATE
// block from in into out, from s, with the tables lit and dist, whose codes
// take at most 15 bits as DEFLATE's do. out also holds the window: a match
// copies from before s.Op. Before each code, it tops s.Bits up as package
// inflate does: it ORs in the 8 bytes at s.Pos shifted left by s.NB,
// advances s.Pos by (63-s.NB)/8 and sets s.NB to s.NB|56. It stops before
// a code when fewer than 8 bytes of in are left at s.Pos or fewer than 274
// bytes of out at s.Op, and returns InflateMore; the caller decodes the
// rest. Bytes of out past s.Op may be overwritten.
func InflateCodes(s *InflateState, in, out []byte, lit, dist []uint32) int {
	if len(lit) < 1<<InflateLitRoot || len(dist) < 1<<InflateDistRoot {
		panic("kern: inflate tables too small")
	}
	if s.NB > 63 || s.Pos < 0 || s.Op < 0 {
		panic("kern: bad inflate state")
	}
	for {
		end := len(out) - inflateRoom
		if s.Pos > len(in)-8 || s.Op > end {
			return InflateMore
		}
		if r := inflateKernel(s, in, out, lit, dist, min(end, s.Op+inflateChunk)); r != InflateMore {
			return r
		}
	}
}

// inflateCodesRef is the kernel's reference: InflateCodes for as long as
// s.Pos <= len(in)-8 and s.Op <= end, with end at most len(out)-274. With
// end len(out)-274, it is InflateCodes.
func inflateCodesRef(s *InflateState, in, out []byte, lit, dist []uint32, end int) int {
	bits, nb, pos, op := s.Bits, s.NB, s.Pos, s.Op
	r := InflateMore
	for pos <= len(in)-8 && op <= end {
		bits |= binary.LittleEndian.Uint64(in[pos:]) << nb
		pos += int(63-nb) >> 3
		nb |= 56

		e := lit[bits&(1<<InflateLitRoot-1)]
		if e&InflateLink != 0 {
			bits >>= InflateLitRoot
			nb -= InflateLitRoot
			i := int(e>>16) + int(bits&(1<<((e>>5)&15)-1))
			if i >= len(lit) {
				return InflateCorrupt
			}
			e = lit[i]
		}
		if e&InflateBad != 0 {
			return InflateCorrupt
		}
		n := uint(e & 15)
		bits >>= n
		nb -= n
		sym := e >> 16
		if sym < 256 {
			out[op] = byte(sym)
			op++
			continue
		}
		if sym == 256 {
			r = InflateEnd
			break
		}
		sym -= 257
		if sym >= 29 {
			return InflateCorrupt
		}
		n = uint(inflateLenExtra[sym])
		length := int(inflateLenBase[sym]) + int(bits&(1<<n-1))
		bits >>= n
		nb -= n

		e = dist[bits&(1<<InflateDistRoot-1)]
		if e&InflateLink != 0 {
			bits >>= InflateDistRoot
			nb -= InflateDistRoot
			i := int(e>>16) + int(bits&(1<<((e>>5)&15)-1))
			if i >= len(dist) {
				return InflateCorrupt
			}
			e = dist[i]
		}
		if e&InflateBad != 0 {
			return InflateCorrupt
		}
		n = uint(e & 15)
		bits >>= n
		nb -= n
		ds := e >> 16
		if ds >= 30 {
			return InflateCorrupt
		}
		n = uint(inflateDistExtra[ds])
		d := int(inflateDistBase[ds]) + int(bits&(1<<n-1))
		bits >>= n
		nb -= n
		if d > op {
			return InflateCorrupt
		}
		for i := range length {
			out[op+i] = out[op-d+i]
		}
		op += length
	}
	s.Bits, s.NB, s.Pos, s.Op = bits, nb, pos, op
	return r
}
