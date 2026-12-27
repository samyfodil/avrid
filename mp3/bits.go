package mp3

// bitReader is FFmpeg's GetBitContext with the safe reader: the index
// stops 8 bits past the end, and reads past it see the bytes that follow,
// which buf must hold.
type bitReader struct {
	buf   []byte
	size  int // bits
	index int
	ok    bool // buffer != NULL
}

func (b *bitReader) init(buf []byte, bits int) {
	*b = bitReader{buf: buf, size: bits, ok: true}
}

func (b *bitReader) show(n uint) uint32 {
	p := b.buf[b.index>>3:]
	v := uint32(p[0])<<24 | uint32(p[1])<<16 | uint32(p[2])<<8 | uint32(p[3])
	return v << (b.index & 7) >> (32 - n)
}

func (b *bitReader) skip(n int) { b.index = min(b.size+8, b.index+n) }

func (b *bitReader) bits(n uint) int {
	v := b.show(n)
	b.skip(int(n))
	return int(v)
}

// bitsz is get_bitsz: no bits for n 0.
func (b *bitReader) bitsz(n uint) int {
	if n == 0 {
		return 0
	}
	return b.bits(n)
}

func (b *bitReader) bit() int {
	v := int(b.buf[b.index>>3]<<(b.index&7)) >> 7
	if b.index < b.size+8 {
		b.index++
	}
	return v
}

// skipLong is skip_bits_long.
func (b *bitReader) skipLong(n int) { b.index += min(max(n, -b.index), b.size+8-b.index) }

func (b *bitReader) left() int { return b.size - b.index }

func (b *bitReader) align() {
	if n := -b.index & 7; n != 0 {
		b.skip(n)
	}
}

type vlcElem struct {
	sym int16
	len int8
}

type vlcCode struct {
	bits int
	code uint32
	sym  int16
}

// vlc is get_vlc2.
func (b *bitReader) vlc(t []vlcElem, bits uint, depth int) int {
	e := t[b.show(bits)]
	code, n := int(e.sym), int(e.len)
	if depth > 1 && n < 0 {
		b.skip(int(bits))
		nb := uint(-n)
		e = t[int(b.show(nb))+code]
		code, n = int(e.sym), int(e.len)
		if depth > 2 && n < 0 {
			b.skip(int(nb))
			nb = uint(-n)
			e = t[int(b.show(nb))+code]
			code, n = int(e.sym), int(e.len)
		}
	}
	b.skip(n)
	return code
}

// vlcFromLengths is ff_vlc_init_tables_from_lengths: codes in order of
// their lengths.
func vlcFromLengths(nbBits int, lens []uint8, syms []int16) []vlcElem {
	codes := make([]vlcCode, 0, len(lens))
	var code uint64
	for i, l := range lens {
		n := int(l)
		codes = append(codes, vlcCode{bits: n, code: uint32(code), sym: syms[i]})
		code += 1 << (32 - n)
	}
	var t []vlcElem
	buildTable(&t, nbBits, codes)
	return t
}

// buildTable is vlc.c's build_table: a table of 1<<nbBits entries, and
// subtables for the codes longer.
func buildTable(t *[]vlcElem, nbBits int, codes []vlcCode) int {
	size := 1 << nbBits
	idx := len(*t)
	*t = append(*t, make([]vlcElem, size)...)
	for i := 0; i < len(codes); i++ {
		n, code, sym := codes[i].bits, codes[i].code, codes[i].sym
		if n <= nbBits {
			j := int(code >> (32 - nbBits))
			for k := 0; k < 1<<(nbBits-n); k++ {
				(*t)[idx+j+k] = vlcElem{sym, int8(n)}
			}
			continue
		}
		n -= nbBits
		prefix := code >> (32 - nbBits)
		sub := n
		codes[i].bits, codes[i].code = n, code<<nbBits
		k := i + 1
		for ; k < len(codes); k++ {
			n = codes[k].bits - nbBits
			if n <= 0 || codes[k].code>>(32-nbBits) != prefix {
				break
			}
			codes[k].bits, codes[k].code = n, codes[k].code<<nbBits
			sub = max(sub, n)
		}
		sub = min(sub, nbBits)
		(*t)[idx+int(prefix)].len = int8(-sub)
		(*t)[idx+int(prefix)].sym = int16(buildTable(t, sub, codes[i:k]))
		i = k - 1
	}
	for i := idx; i < idx+size; i++ {
		if (*t)[i].len == 0 {
			(*t)[i].sym = -1
		}
	}
	return idx
}
