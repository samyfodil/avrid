package vorbis

import (
	"math"
	"slices"
)

// book is a codebook: its codewords' decoding table and, for a vector
// lookup book, the vectors of its used entries.
type book struct {
	dims    int
	lookup  int
	vectors []float32
	bits    int
	table   []entry
}

// entry is a VLCElem: a symbol and length, or a subtable's offset and
// the negated bits it indexes; -1 and 0 where no codeword starts.
type entry struct{ sym, len int16 }

const maxEntries = 1 << 16

// parseBook reads codebook setup data as vorbis_parse_setup_hdr_codebooks
// does for one book. lens and mults are scratch of maxEntries each.
func parseBook(r *reader, b *book, lens []uint8, mults []uint16) bool {
	if r.bits(24) != 0x564342 {
		return false
	}
	b.dims = int(uint8(r.bits(16)))
	if b.dims == 0 || b.dims > 16 {
		return false
	}
	entries := int(r.bits(24))
	if entries > maxEntries {
		return false
	}
	used := 0
	if !r.bit() {
		if r.bit() {
			for i := range entries {
				lens[i] = 0
				if r.bit() {
					lens[i] = uint8(r.bits(5) + 1)
					used++
				}
			}
		} else {
			used = entries
			for i := range entries {
				lens[i] = uint8(r.bits(5) + 1)
			}
		}
	} else {
		used = entries
		cur := 0
		for l := int(r.bits(5)) + 1; cur < entries && l <= 32; l++ {
			n := int(r.bits(ilog(uint32(entries - cur))))
			for i := cur; i < cur+n && i < entries; i++ {
				lens[i] = uint8(l)
			}
			cur += n
		}
		if cur > entries {
			return false
		}
	}
	b.lookup = int(r.bits(4))
	switch {
	case b.lookup == 1:
		values := nthRoot(uint32(entries), uint32(b.dims))
		lo := vorbisFloat(r.long(32))
		delta := vorbisFloat(r.long(32))
		vbits := int(r.bits(4)) + 1
		seq := r.bit()
		if math.IsInf(float64(lo), 0) || math.IsNaN(float64(lo)) || math.IsInf(float64(delta), 0) || math.IsNaN(float64(delta)) {
			return false
		}
		for i := range values {
			mults[i] = uint16(r.bits(vbits))
		}
		b.vectors = nil
		if used > 0 {
			b.vectors = make([]float32, used*b.dims)
		}
		j := 0
		for i := range entries {
			if lens[i] == 0 {
				continue
			}
			var last float32
			off := uint32(i)
			for k := range b.dims {
				// The product is rounded before the sums, as C evaluates
				// float expressions on x86-64.
				v := float32(float32(mults[off%values])*delta) + lo + last
				b.vectors[j*b.dims+k] = v
				if seq {
					last = v
				}
				off /= values
			}
			lens[j] = lens[i]
			j++
		}
		if j != used {
			return false
		}
		entries = used
	case b.lookup >= 2:
		return false
	}
	codes, ok := lengthsToCodes(lens[:entries])
	if !ok {
		return false
	}
	depth := 0
	for _, l := range lens[:entries] {
		depth = max(depth, int(l))
	}
	b.bits = 8
	if depth > 24 {
		b.bits = 11
	}
	return b.build(lens[:entries], codes)
}

// vorbisFloat is vorbisfloat2float: the Vorbis I 32-bit float format.
func vorbisFloat(v uint32) float32 {
	m := float32(v & 0x1fffff)
	if v&0x80000000 != 0 {
		m = -m
	}
	return float32(math.Ldexp(float64(m), int(v&0x7fe00000>>21)-20-768))
}

// nthRoot is ff_vorbis_nth_root: the largest r with r**n <= x.
func nthRoot(x, n uint32) uint32 {
	r := uint32(0)
	for {
		r++
		j := r
		for i := uint32(1); i < n; i++ {
			j *= r
		}
		if j > x {
			return r - 1
		}
	}
}

// lengthsToCodes gives each used entry its codeword, read first bit
// lowest, as ff_vorbis_len2vlc does; it fails for a tree that is over or
// under full, except one of a single codeword.
func lengthsToCodes(lens []uint8) ([]uint32, bool) {
	codes := make([]uint32, len(lens))
	var exits [33]uint32
	exits[0] = 404
	p := 0
	for p < len(lens) && lens[p] == 0 {
		p++
	}
	if p == len(lens) {
		return codes, true
	}
	if lens[p] > 32 {
		return nil, false
	}
	for i := range int(lens[p]) {
		exits[i+1] = 1 << i
	}
	p++
	i := p
	for i < len(lens) && lens[i] == 0 {
		i++
	}
	if i == len(lens) {
		return codes, true
	}
	for ; p < len(lens); p++ {
		l := int(lens[p])
		if l > 32 {
			return nil, false
		}
		if l == 0 {
			continue
		}
		i := l
		for i > 0 && exits[i] == 0 {
			i--
		}
		if i == 0 {
			return nil, false
		}
		code := exits[i]
		exits[i] = 0
		for j := i + 1; j <= l; j++ {
			exits[j] = code + 1<<(j-1)
		}
		codes[p] = code
	}
	for _, e := range exits[1:] {
		if e != 0 {
			return nil, false
		}
	}
	return codes, true
}

// code is a VLCcode: a codeword aligned to the top of 32 bits, first bit
// highest, its remaining length and its symbol.
type code struct {
	bits int
	code uint32
	sym  int
}

// build makes the decoding table vlc_init makes with VLC_INIT_LE: a first
// table of b.bits and, depth first in the order of their prefixes,
// subtables for longer codewords. Symbols and offsets are int16, as in
// VLCElem: a symbol past 32767 reads back negative, and a subtable past
// that offset fails as build_table does.
func (b *book) build(lens []uint8, codes []uint32) bool {
	var long, short []code
	for i, l := range lens {
		if l == 0 {
			continue
		}
		if int(l) > 3*b.bits {
			return false
		}
		c := code{int(l), reverse32(codes[i]), i}
		if int(l) > b.bits {
			long = append(long, c)
		} else {
			short = append(short, c)
		}
	}
	slices.SortFunc(long, func(x, y code) int { return int(x.code>>1) - int(y.code>>1) })
	all := append(long, short...)
	b.table = b.table[:0]
	_, ok := b.subtable(b.bits, all)
	return ok
}

func (b *book) subtable(bits int, codes []code) (int, bool) {
	at := len(b.table)
	b.table = append(b.table, make([]entry, 1<<bits)...)
	t := b.table[at:]
	for i := 0; i < len(codes); i++ {
		n, c := codes[i].bits, codes[i].code
		if n <= bits {
			j := int(reverse32(c))
			for k := 0; k < 1<<(bits-n); k++ {
				if e := t[j]; (e.len != 0 || e.sym != 0) && (int(e.len) != n || int(e.sym) != codes[i].sym) {
					return 0, false
				}
				t[j] = entry{int16(codes[i].sym), int16(n)}
				j += 1 << n
			}
			continue
		}
		prefix := c >> (32 - bits)
		sub := n - bits
		codes[i].bits, codes[i].code = sub, c<<bits
		k := i + 1
		for ; k < len(codes); k++ {
			m := codes[k].bits - bits
			if m <= 0 || codes[k].code>>(32-bits) != prefix {
				break
			}
			codes[k].bits, codes[k].code = m, codes[k].code<<bits
			sub = max(sub, m)
		}
		sub = min(sub, bits)
		j := int(reverse32(prefix) >> (32 - bits))
		t[j].len = int16(-sub)
		off, ok := b.subtable(sub, codes[i:k])
		if !ok {
			return 0, false
		}
		t = b.table[at:]
		if off > math.MaxInt16 {
			return 0, false
		}
		t[j].sym = int16(off)
		i = k - 1
	}
	for i := range t[:1<<bits] {
		if t[i].len == 0 {
			t[i].sym = -1
		}
	}
	return at, true
}

func reverse32(v uint32) uint32 {
	v = v>>1&0x55555555 | v&0x55555555<<1
	v = v>>2&0x33333333 | v&0x33333333<<2
	v = v>>4&0x0f0f0f0f | v&0x0f0f0f0f<<4
	v = v>>8&0x00ff00ff | v&0x00ff00ff<<8
	return v>>16 | v<<16
}
