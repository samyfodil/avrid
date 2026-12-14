// Package inflate decodes zlib (RFC 1950), DEFLATE (RFC 1951) and gzip
// (RFC 1952) streams into a buffer of known size.
package inflate

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"

	"github.com/samyfodil/avrid/kern"
)

// The output buffer is the LZ77 window, so nothing is copied twice.

var (
	errZlibHeader = errors.New("inflate: bad zlib header")
	errDeflate    = errors.New("inflate: corrupt deflate data")
	errAdler      = errors.New("inflate: zlib checksum mismatch")
	errGzipHeader = errors.New("inflate: bad gzip header")
	errGzipCheck  = errors.New("inflate: gzip checksum or size mismatch")
	errTruncated  = errors.New("inflate: truncated data")
	errTooMuch    = errors.New("inflate: more data than the output holds")
	errTooLittle  = errors.New("inflate: less data than the output holds")
)

// Huffman tables are indexed by the next root bits of input (DEFLATE packs
// codes LSB first, so codes are stored bit-reversed). An entry is
// value<<16 | flags: the low 4 bits are the code length to consume, hufLink
// marks a link to a subtable at value whose index width is in bits 5-8, and
// hufBad marks a code that does not exist.
const (
	hufLink = kern.InflateLink
	hufBad  = kern.InflateBad

	litRoot  = kern.InflateLitRoot
	distRoot = kern.InflateDistRoot
	clRoot   = 7
	// Each code longer than the root can add at most one subtable of
	// 2^(15-root) entries.
	litTabSize  = 1<<litRoot + 288<<(15-litRoot)
	distTabSize = 1<<distRoot + 32<<(15-distRoot)
)

// Tables is the decoder's table space, about 90 KB: callers keep it in
// scratch memory.
type Tables struct {
	lit  [litTabSize]uint32
	dist [distTabSize]uint32
	cl   [1 << clRoot]uint32
	lens [288 + 32]uint8
}

// buildHuffman fills tab for the code lengths in lens (0: unused symbol).
// Over-subscribed codes are rejected; codes left incomplete decode their
// missing codes to hufBad.
func buildHuffman(tab []uint32, lens []uint8, root uint) error {
	var count [16]uint16
	maxLen := uint(0)
	for _, l := range lens {
		count[l]++
		if uint(l) > maxLen {
			maxLen = uint(l)
		}
	}
	count[0] = 0
	left := 1
	for l := 1; l <= 15; l++ {
		left = left<<1 - int(count[l])
		if left < 0 {
			return errDeflate
		}
	}
	var next [16]uint16
	code := uint16(0)
	for l := 1; l <= 15; l++ {
		code = (code + count[l-1]) << 1
		next[l] = code
	}
	rootSize := 1 << root
	for i := range rootSize {
		tab[i] = hufBad
	}
	// Subtable widths: the longest code under each root prefix.
	used := rootSize
	if maxLen > root {
		var width [1 << litRoot]uint8
		c := next
		for _, l := range lens {
			if uint(l) <= root {
				if l > 0 {
					c[l]++
				}
				continue
			}
			r := reverse(c[l], uint(l))
			c[l]++
			p := r & (1<<root - 1)
			width[p] = max(width[p], l-uint8(root))
		}
		for p := range rootSize {
			if w := width[p]; w > 0 {
				size := 1 << w
				if used+size > len(tab) {
					return errDeflate
				}
				tab[p] = uint32(used)<<16 | uint32(w)<<5 | hufLink | uint32(root)
				for i := range size {
					tab[used+i] = hufBad
				}
				used += size
			}
		}
	}
	for sym, l := range lens {
		if l == 0 {
			continue
		}
		r := uint32(reverse(next[l], uint(l)))
		next[l]++
		if uint(l) <= root {
			for i := r; i < uint32(rootSize); i += 1 << l {
				tab[i] = uint32(sym)<<16 | uint32(l)
			}
			continue
		}
		link := tab[r&(1<<root-1)]
		sub, w := link>>16, (link>>5)&15
		sl := uint(l) - root
		for i := r >> root; i < 1<<w; i += 1 << sl {
			tab[sub+i] = uint32(sym)<<16 | uint32(sl)
		}
	}
	return nil
}

func reverse(code uint16, n uint) uint16 {
	var r uint16
	for range n {
		r = r<<1 | code&1
		code >>= 1
	}
	return r
}

var (
	lenBase  = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	lenExtra = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	distBase = [30]uint32{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
	distExtr = [30]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
	clOrder  = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
)

type inflater struct {
	in   []byte
	pos  int
	bits uint64
	nb   uint // valid bits in bits
	pad  uint // zero bits appended past the end of in
	out  []byte
	op   int
	t    *Tables
}

// refill tops the bit buffer up to at least 56 bits, appending zeros past
// the end of the input (counted in pad).
func (f *inflater) refill() {
	if f.pos+8 <= len(f.in) {
		f.bits |= binary.LittleEndian.Uint64(f.in[f.pos:]) << f.nb
		f.pos += int(63-f.nb) >> 3
		f.nb |= 56
		return
	}
	for f.nb <= 56 {
		if f.pos < len(f.in) {
			f.bits |= uint64(f.in[f.pos]) << f.nb
			f.pos++
		} else {
			f.pad += 8
		}
		f.nb += 8
	}
}

// overrun reports whether decoding has consumed bits past the input.
func (f *inflater) overrun() bool { return f.nb < f.pad }

func (f *inflater) take(n uint) uint32 {
	v := uint32(f.bits & (1<<n - 1))
	f.bits >>= n
	f.nb -= n
	return v
}

// decodeSym reads one symbol with tab (root bits wide). The caller has
// refilled.
func (f *inflater) decodeSym(tab []uint32, root uint) (uint32, bool) {
	e := tab[f.bits&(1<<root-1)]
	if e&hufLink != 0 {
		f.bits >>= root
		f.nb -= root
		e = tab[e>>16+uint32(f.bits&(1<<((e>>5)&15)-1))]
	}
	if e&hufBad != 0 {
		return 0, false
	}
	n := uint(e & 15)
	f.bits >>= n
	f.nb -= n
	return e >> 16, true
}

// Zlib decompresses the zlib stream in into out, which it must fill
// exactly.
func Zlib(in, out []byte, t *Tables) error {
	if len(in) < 2 {
		return errTruncated
	}
	cmf, flg := in[0], in[1]
	if cmf&15 != 8 || cmf>>4 > 7 || (uint(cmf)<<8|uint(flg))%31 != 0 || flg&0x20 != 0 {
		return errZlibHeader
	}
	f := inflater{in: in, pos: 2, out: out, t: t}
	if err := f.inflate(); err != nil {
		return err
	}
	// The Adler-32 trailer starts at the next byte boundary.
	f.take(f.nb & 7)
	var sum [4]byte
	for i := range sum {
		f.refill()
		sum[i] = byte(f.take(8))
	}
	if f.overrun() {
		return errTruncated
	}
	if binary.BigEndian.Uint32(sum[:]) != kern.Adler32(1, out) {
		return errAdler
	}
	return nil
}

// Gzip decompresses the gzip member in, which nothing follows, into out,
// which it must fill exactly.
func Gzip(in, out []byte, t *Tables) error {
	if len(in) < 18 {
		return errTruncated
	}
	flg := in[3]
	if in[0] != 0x1f || in[1] != 0x8b || in[2] != 8 || flg&0xe0 != 0 {
		return errGzipHeader
	}
	pos := 10
	if flg&4 != 0 {
		pos += 2 + int(binary.LittleEndian.Uint16(in[pos:]))
	}
	// The file name and comment end with a zero byte.
	for _, bit := range []byte{8, 16} {
		if flg&bit == 0 {
			continue
		}
		if pos > len(in) {
			return errTruncated
		}
		i := bytes.IndexByte(in[pos:], 0)
		if i < 0 {
			return errTruncated
		}
		pos += i + 1
	}
	if flg&2 != 0 {
		pos += 2
	}
	if pos > len(in) {
		return errTruncated
	}
	f := inflater{in: in, pos: pos, out: out, t: t}
	if err := f.inflate(); err != nil {
		return err
	}
	// The CRC-32 and size trailer starts at the next byte boundary.
	f.take(f.nb & 7)
	var tr [8]byte
	for i := range tr {
		f.refill()
		tr[i] = byte(f.take(8))
	}
	if f.overrun() || f.pos < len(in) || f.nb > f.pad {
		return errTruncated
	}
	if binary.LittleEndian.Uint32(tr[:]) != crc32.ChecksumIEEE(out) || binary.LittleEndian.Uint32(tr[4:]) != uint32(len(out)) {
		return errGzipCheck
	}
	return nil
}

func (f *inflater) inflate() error {
	for {
		f.refill()
		final, typ := f.take(1), f.take(2)
		var err error
		switch typ {
		case 0:
			err = f.stored()
		case 1:
			err = f.fixed()
		case 2:
			err = f.dynamic()
		default:
			err = errDeflate
		}
		if err != nil {
			return err
		}
		if f.overrun() {
			return errTruncated
		}
		if final == 1 {
			break
		}
	}
	if f.op != len(f.out) {
		return errTooLittle
	}
	return nil
}

func (f *inflater) stored() error {
	f.take(f.nb & 7)
	f.refill()
	n, nn := f.take(16), f.take(16)
	if f.overrun() {
		return errTruncated
	}
	if n != ^nn&0xffff {
		return errDeflate
	}
	// Drain whole bytes still buffered, then copy straight from the input.
	for n > 0 && f.nb >= 8 {
		if f.op == len(f.out) {
			return errTooMuch
		}
		f.out[f.op] = byte(f.take(8))
		f.op++
		n--
	}
	if n == 0 {
		return nil
	}
	if f.nb != 0 || f.pad != 0 {
		return errTruncated
	}
	if f.pos+int(n) > len(f.in) {
		return errTruncated
	}
	if f.op+int(n) > len(f.out) {
		return errTooMuch
	}
	f.op += copy(f.out[f.op:], f.in[f.pos:f.pos+int(n)])
	f.pos += int(n)
	f.bits = 0
	return nil
}

func (f *inflater) fixed() error {
	l := f.t.lens[:288]
	for i := range l {
		switch {
		case i < 144:
			l[i] = 8
		case i < 256:
			l[i] = 9
		case i < 280:
			l[i] = 7
		default:
			l[i] = 8
		}
	}
	if err := buildHuffman(f.t.lit[:], l, litRoot); err != nil {
		return err
	}
	d := f.t.lens[288:]
	for i := range d {
		d[i] = 5
	}
	if err := buildHuffman(f.t.dist[:], d[:30], distRoot); err != nil {
		return err
	}
	return f.codes()
}

func (f *inflater) dynamic() error {
	f.refill()
	nlit, ndist, ncl := int(f.take(5))+257, int(f.take(5))+1, int(f.take(4))+4
	if nlit > 286 || ndist > 30 {
		return errDeflate
	}
	var cl [19]uint8
	for i := range ncl {
		f.refill()
		cl[clOrder[i]] = uint8(f.take(3))
	}
	if err := buildHuffman(f.t.cl[:], cl[:], clRoot); err != nil {
		return err
	}
	lens := f.t.lens[:nlit+ndist]
	for i := 0; i < len(lens); {
		f.refill()
		sym, ok := f.decodeSym(f.t.cl[:], clRoot)
		if !ok || f.overrun() {
			return errDeflate
		}
		if sym < 16 {
			lens[i] = uint8(sym)
			i++
			continue
		}
		var rep int
		var v uint8
		switch sym {
		case 16:
			if i == 0 {
				return errDeflate
			}
			v, rep = lens[i-1], 3+int(f.take(2))
		case 17:
			rep = 3 + int(f.take(3))
		default:
			rep = 11 + int(f.take(7))
		}
		if i+rep > len(lens) {
			return errDeflate
		}
		for range rep {
			lens[i] = v
			i++
		}
	}
	if lens[256] == 0 {
		return errDeflate
	}
	if err := buildHuffman(f.t.lit[:], lens[:nlit], litRoot); err != nil {
		return err
	}
	if err := buildHuffman(f.t.dist[:], lens[nlit:], distRoot); err != nil {
		return err
	}
	return f.codes()
}

// codes decodes one block of literal/length and distance codes: with
// kern.InflateCodes while input and output room last, then here.
func (f *inflater) codes() error {
	lit, dist := f.t.lit[:], f.t.dist[:]
	s := kern.InflateState{Bits: f.bits, NB: f.nb, Pos: f.pos, Op: f.op}
	r := kern.InflateCodes(&s, f.in, f.out, lit, dist)
	if r == kern.InflateCorrupt {
		return errDeflate
	}
	f.bits, f.nb, f.pos, f.op = s.Bits, s.NB, s.Pos, s.Op
	if r == kern.InflateEnd {
		return nil
	}
	out, op := f.out, f.op
	for {
		f.refill()
		e := lit[f.bits&(1<<litRoot-1)]
		if e&hufLink != 0 {
			f.bits >>= litRoot
			f.nb -= litRoot
			e = lit[e>>16+uint32(f.bits&(1<<((e>>5)&15)-1))]
		}
		if e&hufBad != 0 {
			return errDeflate
		}
		n := uint(e & 15)
		f.bits >>= n
		f.nb -= n
		sym := e >> 16
		if sym < 256 {
			if op == len(out) {
				return errTooMuch
			}
			out[op] = byte(sym)
			op++
			continue
		}
		if sym == 256 {
			f.op = op
			return nil
		}
		sym -= 257
		if sym >= 29 {
			return errDeflate
		}
		length := int(lenBase[sym]) + int(f.take(uint(lenExtra[sym])))
		ds, ok := f.decodeSym(dist, distRoot)
		if !ok || ds >= 30 {
			return errDeflate
		}
		d := int(distBase[ds]) + int(f.take(uint(distExtr[ds])))
		if f.overrun() {
			return errTruncated
		}
		if d > op {
			return errDeflate
		}
		if op+length > len(out) {
			return errTooMuch
		}
		src := op - d
		if d >= length {
			copy(out[op:op+length], out[src:src+length])
		} else if d >= 8 && op+length+8 <= cap(out) {
			o := out[:cap(out)]
			for i := 0; i < length; i += 8 {
				binary.LittleEndian.PutUint64(o[op+i:], binary.LittleEndian.Uint64(o[src+i:]))
			}
		} else {
			for i := range length {
				out[op+i] = out[src+i]
			}
		}
		op += length
	}
}
