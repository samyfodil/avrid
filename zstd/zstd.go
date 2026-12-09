// Package zstd decompresses Zstandard data, RFC 8878, as the zstd content
// coding of HTTP carries it: frames without dictionaries, one after
// another, with skippable frames among them.
package zstd

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

var (
	errFormat    = errors.New("zstd: corrupt data")
	errTruncated = errors.New("zstd: truncated data")
	errTooMuch   = errors.New("zstd: more data than the limit")
	errWindow    = errors.New("zstd: window larger than the limit")
	errDict      = errors.New("zstd: frame needs a dictionary")
	errChecksum  = errors.New("zstd: checksum mismatch")
)

const (
	frameMagic = 0xFD2FB528
	skipMagic  = 0x184D2A50 // the first of 16
	maxBlock   = 128 << 10
)

// decoder decodes frames into out.
type decoder struct {
	out       []byte
	limit     int
	maxWindow int

	// The state of the frame being decoded: where its output starts, its
	// window, repeated offsets, and the Huffman and FSE tables later
	// blocks may reuse.
	start      int
	window     int
	rep        [3]int
	huf        huffTable
	ll, of, ml *fseTable
	own        [3]fseTable
	lits       []byte
	norm       [256]int16
}

// DecodeAll decompresses the Zstandard frames in, of at most limit bytes
// decompressed, and fails on a frame whose window is larger than maxWindow
// unless that is 0.
func DecodeAll(in []byte, limit, maxWindow int) ([]byte, error) {
	d := &decoder{limit: limit, maxWindow: maxWindow}
	for len(in) > 0 {
		if len(in) < 4 {
			return d.out, errTruncated
		}
		switch m := binary.LittleEndian.Uint32(in); {
		case m&^0xF == skipMagic:
			if len(in) < 8 {
				return d.out, errTruncated
			}
			n := uint64(binary.LittleEndian.Uint32(in[4:]))
			if n > uint64(len(in)-8) {
				return d.out, errTruncated
			}
			in = in[8+n:]
		case m == frameMagic:
			rest, err := d.frame(in[4:])
			if err != nil {
				return d.out, err
			}
			in = rest
		default:
			return d.out, errFormat
		}
	}
	return d.out, nil
}

// frame decodes the frame in starts with, after its magic number, and
// gives what follows it.
func (d *decoder) frame(in []byte) ([]byte, error) {
	if len(in) < 1 {
		return nil, errTruncated
	}
	fhd := in[0]
	in = in[1:]
	if fhd&0x08 != 0 {
		return nil, errFormat
	}
	single, checksum := fhd&0x20 != 0, fhd&0x04 != 0
	didSize := [...]int{0, 1, 2, 4}[fhd&3]
	fcsSize := [...]int{0, 2, 4, 8}[fhd>>6]
	if single && fcsSize == 0 {
		fcsSize = 1
	}
	window := uint64(0)
	if !single {
		if len(in) < 1 {
			return nil, errTruncated
		}
		base := uint64(1) << (10 + in[0]>>3)
		window = base + base/8*uint64(in[0]&7)
		in = in[1:]
	}
	if len(in) < didSize+fcsSize {
		return nil, errTruncated
	}
	for _, b := range in[:didSize] {
		if b != 0 {
			return nil, errDict
		}
	}
	in = in[didSize:]
	var fcs uint64
	switch fcsSize {
	case 1:
		fcs = uint64(in[0])
	case 2:
		fcs = uint64(binary.LittleEndian.Uint16(in)) + 256
	case 4:
		fcs = uint64(binary.LittleEndian.Uint32(in))
	case 8:
		fcs = binary.LittleEndian.Uint64(in)
	}
	in = in[fcsSize:]
	if single {
		window = fcs
	}
	if d.maxWindow > 0 && window > uint64(d.maxWindow) {
		return nil, errWindow
	}
	if fcsSize > 0 && fcs > uint64(d.limit-len(d.out)) {
		return nil, errTooMuch
	}
	if fcsSize > 0 && uint64(cap(d.out)-len(d.out)) < fcs {
		out := make([]byte, len(d.out), len(d.out)+int(fcs))
		copy(out, d.out)
		d.out = out
	}
	d.start, d.window, d.rep = len(d.out), int(min(window, 1<<62)), [3]int{1, 4, 8}
	d.huf.ok, d.ll, d.of, d.ml = false, nil, nil, nil
	blockMax := min(d.window, maxBlock)
	for last := false; !last; {
		if len(in) < 3 {
			return nil, errTruncated
		}
		h := uint32(in[0]) | uint32(in[1])<<8 | uint32(in[2])<<16
		in = in[3:]
		last = h&1 != 0
		size := int(h >> 3)
		switch h >> 1 & 3 {
		case 0:
			if size > blockMax {
				return nil, errFormat
			}
			if len(in) < size {
				return nil, errTruncated
			}
			if err := d.room(size); err != nil {
				return nil, err
			}
			d.out = append(d.out, in[:size]...)
			in = in[size:]
		case 1:
			if size > blockMax {
				return nil, errFormat
			}
			if len(in) < 1 {
				return nil, errTruncated
			}
			if err := d.room(size); err != nil {
				return nil, err
			}
			n := len(d.out)
			d.out = d.out[:n+size]
			for i := range d.out[n:] {
				d.out[n+i] = in[0]
			}
			in = in[1:]
		case 2:
			if size > blockMax {
				return nil, errFormat
			}
			if len(in) < size {
				return nil, errTruncated
			}
			n := len(d.out)
			if err := d.block(in[:size]); err != nil {
				return nil, err
			}
			if len(d.out)-n > blockMax {
				return nil, errFormat
			}
			in = in[size:]
		default:
			return nil, errFormat
		}
	}
	if fcsSize > 0 && uint64(len(d.out)-d.start) != fcs {
		return nil, errFormat
	}
	if checksum {
		if len(in) < 4 {
			return nil, errTruncated
		}
		if uint32(xxh64(d.out[d.start:])) != binary.LittleEndian.Uint32(in) {
			return nil, errChecksum
		}
		in = in[4:]
	}
	return in, nil
}

// room makes room in out for n more bytes, within the limit.
func (d *decoder) room(n int) error {
	if n > d.limit-len(d.out) {
		return errTooMuch
	}
	if cap(d.out)-len(d.out) < n {
		out := make([]byte, len(d.out), max(2*cap(d.out), len(d.out)+n, 4096))
		copy(out, d.out)
		d.out = out
	}
	return nil
}

// block decodes a compressed block: its literals, then its sequences.
func (d *decoder) block(in []byte) error {
	lits, in, err := d.literals(in)
	if err != nil {
		return err
	}
	return d.sequences(in, lits)
}

// literals decodes the literals section in starts with and gives the
// literals and what follows the section.
func (d *decoder) literals(in []byte) ([]byte, []byte, error) {
	if len(in) < 1 {
		return nil, nil, errTruncated
	}
	typ, format := in[0]&3, in[0]>>2&3
	if typ < 2 {
		var size, n int
		switch format {
		case 0, 2:
			size, n = int(in[0]>>3), 1
		case 1:
			if len(in) < 2 {
				return nil, nil, errTruncated
			}
			size, n = int(in[0]>>4)|int(in[1])<<4, 2
		case 3:
			if len(in) < 3 {
				return nil, nil, errTruncated
			}
			size, n = int(in[0]>>4)|int(in[1])<<4|int(in[2])<<12, 3
		}
		if size > maxBlock {
			return nil, nil, errFormat
		}
		in = in[n:]
		if typ == 0 {
			if len(in) < size {
				return nil, nil, errTruncated
			}
			return in[:size], in[size:], nil
		}
		if len(in) < 1 {
			return nil, nil, errTruncated
		}
		lits := d.litBuf(size)
		for i := range lits {
			lits[i] = in[0]
		}
		return lits, in[1:], nil
	}
	var regen, comp, n int
	streams := 4
	switch format {
	case 0, 1:
		if len(in) < 3 {
			return nil, nil, errTruncated
		}
		h := uint32(in[0]) | uint32(in[1])<<8 | uint32(in[2])<<16
		regen, comp, n = int(h>>4&0x3FF), int(h>>14&0x3FF), 3
		if format == 0 {
			streams = 1
		}
	case 2:
		if len(in) < 4 {
			return nil, nil, errTruncated
		}
		h := binary.LittleEndian.Uint32(in)
		regen, comp, n = int(h>>4&0x3FFF), int(h>>18&0x3FFF), 4
	case 3:
		if len(in) < 5 {
			return nil, nil, errTruncated
		}
		h := uint64(binary.LittleEndian.Uint32(in)) | uint64(in[4])<<32
		regen, comp, n = int(h>>4&0x3FFFF), int(h>>22&0x3FFFF), 5
	}
	if regen > maxBlock {
		return nil, nil, errFormat
	}
	in = in[n:]
	if len(in) < comp {
		return nil, nil, errTruncated
	}
	data, rest := in[:comp], in[comp:]
	if typ == 2 {
		used, err := d.huf.read(data)
		if err != nil {
			return nil, nil, err
		}
		data = data[used:]
	} else if !d.huf.ok {
		return nil, nil, errFormat
	}
	lits := d.litBuf(regen)
	if err := d.huf.decode(lits, data, streams); err != nil {
		return nil, nil, err
	}
	return lits, rest, nil
}

func (d *decoder) litBuf(n int) []byte {
	if cap(d.lits) < n {
		d.lits = make([]byte, n, max(n, 4096))
	}
	return d.lits[:n]
}

// The baselines and extra bits of literal length and match length codes.
var (
	llBase = [36]uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
		16, 18, 20, 22, 24, 28, 32, 40, 48, 64, 0x80, 0x100, 0x200, 0x400, 0x800, 0x1000,
		0x2000, 0x4000, 0x8000, 0x10000}
	llBits = [36]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		1, 1, 1, 1, 2, 2, 3, 3, 4, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	mlBase = [53]uint32{3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18,
		19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34,
		35, 37, 39, 41, 43, 47, 51, 59, 67, 83, 99, 0x83, 0x103, 0x203, 0x403, 0x803,
		0x1003, 0x2003, 0x4003, 0x8003, 0x10003}
	mlBits = [53]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		1, 1, 1, 1, 2, 2, 3, 3, 4, 4, 5, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
)

// The predefined distributions of literal length, offset and match length
// codes, and their tables.
var (
	llDefault = []int16{4, 3, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1,
		2, 2, 2, 2, 2, 2, 2, 2, 2, 3, 2, 1, 1, 1, 1, 1, -1, -1, -1, -1}
	ofDefault = []int16{1, 1, 1, 1, 1, 1, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1,
		1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1}
	mlDefault = []int16{1, 4, 3, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1,
		1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
		1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1, -1, -1}
	llPredef, ofPredef, mlPredef fseTable
)

func init() {
	for _, p := range [...]struct {
		t    *fseTable
		norm []int16
		log  uint
	}{{&llPredef, llDefault, 6}, {&ofPredef, ofDefault, 5}, {&mlPredef, mlDefault, 6}} {
		if err := p.t.build(p.norm, p.log); err != nil {
			panic(err)
		}
	}
}

// sequences decodes the sequences section in holds and carries out its
// sequences, copying lits and matches to out.
func (d *decoder) sequences(in, lits []byte) error {
	if len(in) < 1 {
		return errTruncated
	}
	n := int(in[0])
	switch {
	case n == 0:
		if len(in) != 1 {
			return errFormat
		}
		return d.literal(lits)
	case n < 128:
		in = in[1:]
	case n < 255:
		if len(in) < 2 {
			return errTruncated
		}
		n, in = (n-128)<<8|int(in[1]), in[2:]
	default:
		if len(in) < 3 {
			return errTruncated
		}
		n, in = int(in[1])|int(in[2])<<8+0x7F00, in[3:]
	}
	if len(in) < 1 {
		return errTruncated
	}
	modes := in[0]
	in = in[1:]
	if modes&3 != 0 {
		return errFormat
	}
	for i, t := range [...]struct {
		cur    **fseTable
		predef *fseTable
		maxSym int
		maxLog uint
	}{{&d.ll, &llPredef, 35, 9}, {&d.of, &ofPredef, 31, 8}, {&d.ml, &mlPredef, 52, 9}} {
		switch modes >> (6 - 2*i) & 3 {
		case 0:
			*t.cur = t.predef
		case 1:
			if len(in) < 1 {
				return errTruncated
			}
			if int(in[0]) > t.maxSym {
				return errFormat
			}
			d.own[i].rle(in[0])
			*t.cur, in = &d.own[i], in[1:]
		case 2:
			syms, log, used, err := readCounts(in, d.norm[:t.maxSym+1], t.maxLog)
			if err != nil {
				return err
			}
			if err := d.own[i].build(d.norm[:syms], log); err != nil {
				return err
			}
			*t.cur, in = &d.own[i], in[used:]
		case 3:
			if *t.cur == nil {
				return errFormat
			}
		}
	}
	r, err := newReverse(in)
	if err != nil {
		return err
	}
	ll, of, ml := d.ll.t, d.of.t, d.ml.t
	lls, ofs, mls := r.read(d.ll.log), r.read(d.of.log), r.read(d.ml.log)
	window := d.window
	for i := range n {
		le, oe, me := ll[lls], of[ofs], ml[mls]
		if oe.sym > 31 || le.sym > 35 || me.sym > 52 {
			return errFormat
		}
		ov := 1<<oe.sym + int(r.read(uint(oe.sym)))
		mlen := int(mlBase[me.sym]) + int(r.read(uint(mlBits[me.sym])))
		llen := int(llBase[le.sym]) + int(r.read(uint(llBits[le.sym])))
		var off int
		if ov > 3 {
			off = ov - 3
			d.rep[2], d.rep[1], d.rep[0] = d.rep[1], d.rep[0], off
		} else {
			// A repeated offset: with no literals before the match, the
			// second, the third, or the first less one.
			k := ov - 1
			if llen == 0 {
				k++
			}
			if k == 3 {
				off = d.rep[0] - 1
			} else {
				off = d.rep[k]
			}
			if off == 0 {
				return errFormat
			}
			if k != 0 {
				if k != 1 {
					d.rep[2] = d.rep[1]
				}
				d.rep[1], d.rep[0] = d.rep[0], off
			}
		}
		if i < n-1 {
			lls = int(le.base) + int(r.read(uint(le.nb)))
			mls = int(me.base) + int(r.read(uint(me.nb)))
			ofs = int(oe.base) + int(r.read(uint(oe.nb)))
		}
		if llen > len(lits) {
			return errFormat
		}
		if err := d.literal(lits[:llen]); err != nil {
			return err
		}
		lits = lits[llen:]
		pos := len(d.out)
		if off > pos-d.start || off > window {
			return errFormat
		}
		if err := d.room(mlen); err != nil {
			return err
		}
		d.out = d.out[:pos+mlen]
		src := pos - off
		if off >= mlen {
			copy(d.out[pos:], d.out[src:src+mlen])
		} else {
			for j := range mlen {
				d.out[pos+j] = d.out[src+j]
			}
		}
	}
	if r.pos != 0 {
		return errFormat
	}
	return d.literal(lits)
}

func (d *decoder) literal(b []byte) error {
	if err := d.room(len(b)); err != nil {
		return err
	}
	d.out = append(d.out, b...)
	return nil
}

// huffTable is a Huffman code's decoding table: each entry, indexed by the
// next maxBits bits, holds a symbol and its code's length.
type huffTable struct {
	ok      bool
	maxBits uint
	t       []uint16
}

// read reads a Huffman tree description and gives its size.
func (h *huffTable) read(in []byte) (int, error) {
	if len(in) < 1 {
		return 0, errTruncated
	}
	var w [256]uint8
	n, used := 0, 1
	if hb := int(in[0]); hb >= 128 {
		n = hb - 127
		used += (n + 1) / 2
		if len(in) < used {
			return 0, errTruncated
		}
		for i := range n {
			w[i] = in[1+i/2] >> (4 * (1 - i&1)) & 15
		}
	} else {
		used += hb
		if len(in) < used {
			return 0, errTruncated
		}
		var err error
		if n, err = fseWeights(in[1:used], w[:255]); err != nil {
			return 0, err
		}
	}
	total := 0
	for _, x := range w[:n] {
		if x > 11 {
			return 0, errFormat
		}
		if x > 0 {
			total += 1 << (x - 1)
		}
	}
	if total == 0 {
		return 0, errFormat
	}
	maxBits := uint(bits.Len(uint(total)))
	rest := 1<<maxBits - total
	if maxBits > 11 || rest&(rest-1) != 0 {
		return 0, errFormat
	}
	w[n] = uint8(bits.Len(uint(rest)))
	n++
	size := 1 << maxBits
	if cap(h.t) < size {
		h.t = make([]uint16, size, 1<<11)
	}
	h.t = h.t[:size]
	// Codes go to symbols by weight, the lightest first, then by symbol.
	pos := 0
	for x := uint8(1); uint(x) <= maxBits; x++ {
		for s, sw := range w[:n] {
			if sw != x {
				continue
			}
			e := uint16(s)<<8 | uint16(maxBits+1-uint(x))
			for k := range 1 << (x - 1) {
				h.t[pos+k] = e
			}
			pos += 1 << (x - 1)
		}
	}
	h.maxBits, h.ok = maxBits, true
	return used, nil
}

// fseWeights decodes Huffman weights compressed with FSE into w, as two
// states take turns on one stream, and gives how many there are.
func fseWeights(in []byte, w []uint8) (int, error) {
	var norm [256]int16
	syms, log, used, err := readCounts(in, norm[:], 6)
	if err != nil {
		return 0, err
	}
	var t fseTable
	if err := t.build(norm[:syms], log); err != nil {
		return 0, err
	}
	r, err := newReverse(in[used:])
	if err != nil {
		return 0, err
	}
	s := [2]int{r.read(log), r.read(log)}
	for n := 0; ; n++ {
		if n+2 > len(w) {
			return 0, errFormat
		}
		e := t.t[s[n&1]]
		w[n] = e.sym
		s[n&1] = int(e.base) + int(r.read(uint(e.nb)))
		if r.pos < 0 {
			w[n+1] = t.t[s[(n+1)&1]].sym
			return n + 2, nil
		}
	}
}

// decode decodes lits from in, a Huffman code's one stream or four.
func (h *huffTable) decode(lits, in []byte, streams int) error {
	if streams == 1 {
		return h.stream(lits, in)
	}
	if len(in) < 6 {
		return errFormat
	}
	s1, s2, s3 := int(binary.LittleEndian.Uint16(in)), int(binary.LittleEndian.Uint16(in[2:])), int(binary.LittleEndian.Uint16(in[4:]))
	in = in[6:]
	seg := (len(lits) + 3) / 4
	if s1+s2+s3 > len(in) || 3*seg > len(lits) {
		return errFormat
	}
	for i, part := range [4][2]int{{0, s1}, {s1, s1 + s2}, {s1 + s2, s1 + s2 + s3}, {s1 + s2 + s3, len(in)}} {
		out := lits[i*seg : min((i+1)*seg, len(lits))]
		if i == 3 {
			out = lits[3*seg:]
		}
		if err := h.stream(out, in[part[0]:part[1]]); err != nil {
			return err
		}
	}
	return nil
}

func (h *huffTable) stream(out, in []byte) error {
	r, err := newReverse(in)
	if err != nil {
		return err
	}
	t, mb := h.t, h.maxBits
	for i := range out {
		e := t[r.peek(mb)]
		out[i] = byte(e >> 8)
		r.pos -= int(e & 0xFF)
	}
	if r.pos != 0 {
		return errFormat
	}
	return nil
}

// fseTable is an FSE decoding table: each state's symbol, and how many
// bits to read, added to base, give the next state.
type fseTable struct {
	log uint
	t   []fseEntry
}

type fseEntry struct {
	sym, nb uint8
	base    uint16
}

// rle makes t the table of one symbol, which takes no bits.
func (t *fseTable) rle(sym uint8) {
	t.log = 0
	t.t = append(t.t[:0], fseEntry{sym: sym})
}

// build makes t the table of normalized counts norm, of accuracy log.
func (t *fseTable) build(norm []int16, log uint) error {
	size := 1 << log
	if cap(t.t) < size {
		t.t = make([]fseEntry, size, max(size, 512))
	}
	t.t, t.log = t.t[:size], log
	var next [256]uint16
	high := size - 1
	for s, c := range norm {
		switch {
		case c == -1:
			t.t[high].sym = uint8(s)
			high--
			next[s] = 1
		case c > 0:
			next[s] = uint16(c)
		}
	}
	step, mask, pos := size>>1+size>>3+3, size-1, 0
	for s, c := range norm {
		for range int(c) {
			t.t[pos].sym = uint8(s)
			for pos = (pos + step) & mask; pos > high; pos = (pos + step) & mask {
			}
		}
	}
	if pos != 0 {
		return errFormat
	}
	for u := range t.t {
		s := t.t[u].sym
		ns := next[s]
		next[s]++
		nb := log + 1 - uint(bits.Len16(ns))
		t.t[u].nb, t.t[u].base = uint8(nb), uint16(int(ns)<<nb-size)
	}
	return nil
}

// readCounts reads an FSE table description into norm, of at most maxLog,
// and gives how many symbols it has counts for, its accuracy log and its
// size.
func readCounts(in []byte, norm []int16, maxLog uint) (syms int, log uint, used int, err error) {
	r := forward{b: in}
	log = uint(r.read(4)) + 5
	if log > maxLog {
		return 0, 0, 0, errFormat
	}
	remaining, threshold := 1<<log+1, 1<<log
	nb := log + 1
	for remaining > 1 && syms < len(norm) {
		v := int(r.peek(nb))
		limit := 2*threshold - 1 - remaining
		var c int
		if v&(threshold-1) < limit {
			c = v & (threshold - 1)
			r.pos += int(nb) - 1
		} else {
			c = v & (2*threshold - 1)
			if c >= threshold {
				c -= limit
			}
			r.pos += int(nb)
		}
		c--
		if c < 0 {
			remaining += c
		} else {
			remaining -= c
		}
		norm[syms] = int16(c)
		syms++
		if remaining <= 1 {
			break
		}
		if c == 0 {
			// A run of more symbols without counts, three at a time.
			for {
				n := int(r.read(2))
				if syms+n > len(norm) {
					return 0, 0, 0, errFormat
				}
				for range n {
					norm[syms] = 0
					syms++
				}
				if n != 3 {
					break
				}
			}
		}
		for remaining < threshold {
			nb--
			threshold >>= 1
		}
	}
	used = (r.pos + 7) / 8
	if remaining != 1 || used > len(in) {
		return 0, 0, 0, errFormat
	}
	return syms, log, used, nil
}

// forward reads bits from the start of b, the lowest bit of each byte
// first; bits past its end are zero.
type forward struct {
	b   []byte
	pos int
}

func (r *forward) peek(n uint) uint64 {
	return load(r.b, r.pos>>3) >> (r.pos & 7) & (1<<n - 1)
}

func (r *forward) read(n uint) uint64 {
	v := r.peek(n)
	r.pos += int(n)
	return v
}

// reverse reads bits from the end of a stream back, from below the
// highest set bit of its last byte; bits before its start are zero, and
// pos goes below 0 once they are read.
type reverse struct {
	b   []byte
	pos int // bits left; the next is bit pos-1
}

func newReverse(b []byte) (reverse, error) {
	if len(b) == 0 || b[len(b)-1] == 0 {
		return reverse{}, errFormat
	}
	return reverse{b: b, pos: 8*(len(b)-1) + bits.Len8(b[len(b)-1]) - 1}, nil
}

// peek gives the next n bits, n at most 56, the first the highest.
func (r *reverse) peek(n uint) uint64 {
	if lo := r.pos - int(n); lo >= 0 {
		return load(r.b, lo>>3) >> (lo & 7) & (1<<n - 1)
	}
	if r.pos <= 0 {
		return 0
	}
	return load(r.b, 0) & (1<<r.pos - 1) << (int(n) - r.pos)
}

func (r *reverse) read(n uint) int {
	v := r.peek(n)
	r.pos -= int(n)
	return int(v)
}

// load reads 8 bytes of b at i, little-endian, those past its end zero.
func load(b []byte, i int) uint64 {
	if i+8 <= len(b) {
		return binary.LittleEndian.Uint64(b[i:])
	}
	var v uint64
	for j := len(b) - 1; j >= i; j-- {
		v = v<<8 | uint64(b[j])
	}
	return v
}
