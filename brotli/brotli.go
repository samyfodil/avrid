// Package brotli decodes Brotli (RFC 7932) streams into a buffer of known
// size.
package brotli

import (
	"encoding/binary"
	"errors"
)

// The output buffer is the sliding window, so nothing is copied twice.

var (
	errFormat    = errors.New("brotli: corrupt stream")
	errTruncated = errors.New("brotli: truncated stream")
	errTooMuch   = errors.New("brotli: more data than the output holds")
)

type bitReader struct {
	in   []byte
	pos  int
	bits uint64
	nb   uint // valid bits in bits
	pad  uint // zero bits appended past the end of in
}

// refill tops the bit buffer up to at least 56 bits, appending zeros past
// the end of the input (counted in pad).
func (r *bitReader) refill() {
	if r.pos+8 <= len(r.in) {
		r.bits |= binary.LittleEndian.Uint64(r.in[r.pos:]) << r.nb
		r.pos += int(63-r.nb) >> 3
		r.nb |= 56
		return
	}
	for r.nb <= 56 {
		if r.pos < len(r.in) {
			r.bits |= uint64(r.in[r.pos]) << r.nb
			r.pos++
		} else {
			r.pad += 8
		}
		r.nb += 8
	}
}

// overrun reports whether decoding has consumed bits past the input.
func (r *bitReader) overrun() bool { return r.nb < r.pad }

func (r *bitReader) take(n uint) uint32 {
	v := uint32(r.bits & (1<<n - 1))
	r.bits >>= n
	r.nb -= n
	return v
}

// align skips to the next byte boundary and reports whether the bits
// skipped were zero.
func (r *bitReader) align() bool { return r.take(r.nb&7) == 0 }

// bytes reads n whole bytes into dst, or skips them if dst is nil. The
// reader is byte aligned.
func (r *bitReader) bytes(dst []byte, n int) bool {
	for n > 0 && r.nb >= 8 {
		b := byte(r.take(8))
		if dst != nil {
			dst[0] = b
			dst = dst[1:]
		}
		n--
	}
	if r.overrun() {
		return false
	}
	if n == 0 {
		return true
	}
	if r.pos+n > len(r.in) {
		return false
	}
	if dst != nil {
		copy(dst, r.in[r.pos:r.pos+n])
	}
	r.pos += n
	r.bits = 0
	return true
}

// A block category: literals, insert-and-copy commands or distances.
type blocks struct {
	n         int // block types
	cur, prev int
	count     int // left in the current block
	types     code
	counts    code
}

const (
	catLit = iota
	catCmd
	catDist
)

type decoder struct {
	r   bitReader
	out []byte
	pos int
	// limit, if not 0, is how far out may grow to take what the stream
	// holds.
	limit  int
	window int
	dist   [4]int // last distances, most recent first
	cat    [3]blocks
	pool   []uint32 // the tables of the current meta-block's codes
	lens   [704]uint8
	sorted [704]uint16
	modes  [256]uint8
	cmapL  [64 * 256]uint8
	cmapD  [4 * 256]uint8
	trees  []code
}

// Decode decompresses the Brotli stream in into out and returns the number
// of bytes written. A stream that would write past the end of out is an
// error; input after the end of the stream is ignored.
func Decode(in, out []byte) (int, error) {
	d := &decoder{r: bitReader{in: in}, out: out, dist: [4]int{4, 11, 15, 16}}
	err := d.decode()
	return d.pos, err
}

// DecodeAll decompresses the Brotli stream in, of at most limit bytes
// decompressed.
func DecodeAll(in []byte, limit int) ([]byte, error) {
	d := &decoder{r: bitReader{in: in}, out: make([]byte, min(4*len(in)+64, limit)), dist: [4]int{4, 11, 15, 16}, limit: limit}
	err := d.decode()
	return d.out[:d.pos], err
}

func (d *decoder) decode() error {
	r := &d.r
	r.refill()
	wbits := 16
	if r.take(1) == 1 {
		if n := r.take(3); n != 0 {
			wbits = 17 + int(n)
		} else {
			switch m := r.take(3); m {
			case 0:
				wbits = 17
			case 1:
				return errFormat
			default:
				wbits = 8 + int(m)
			}
		}
	}
	d.window = 1<<wbits - 16
	for {
		r.refill()
		last := r.take(1) == 1
		if last && r.take(1) == 1 {
			break
		}
		nibbles := r.take(2) + 4
		if nibbles == 7 {
			if r.take(1) != 0 {
				return errFormat
			}
			nb := int(r.take(2))
			skip := 0
			for i := range nb {
				b := int(r.take(8))
				if i == nb-1 && nb > 1 && b == 0 {
					return errFormat
				}
				skip |= b << (8 * i)
			}
			if nb > 0 {
				skip++
			}
			if !r.align() {
				return errFormat
			}
			if !r.bytes(nil, skip) {
				return errTruncated
			}
			if last {
				break
			}
			continue
		}
		mlen := 0
		for i := range nibbles {
			v := int(r.take(4))
			if i == nibbles-1 && nibbles > 4 && v == 0 {
				return errFormat
			}
			mlen |= v << (4 * i)
		}
		mlen++
		if mlen > len(d.out)-d.pos {
			if d.pos+mlen > d.limit {
				return errTooMuch
			}
			d.out = append(d.out, make([]byte, min(max(d.pos+mlen, 2*len(d.out)), d.limit)-len(d.out))...)
		}
		if !last && r.take(1) == 1 {
			if !r.align() {
				return errFormat
			}
			if !r.bytes(d.out[d.pos:d.pos+mlen], mlen) {
				return errTruncated
			}
			d.pos += mlen
			continue
		}
		if r.overrun() {
			return errTruncated
		}
		if err := d.metaBlock(d.pos + mlen); err != nil {
			return err
		}
		if last {
			break
		}
	}
	if r.overrun() {
		return errTruncated
	}
	if !r.align() {
		return errFormat
	}
	return nil
}

// readCount reads a 1..11 bit count: NBLTYPES or NTREES.
func (r *bitReader) readCount() int {
	r.refill()
	if r.take(1) == 0 {
		return 1
	}
	n := uint(r.take(3))
	if n == 0 {
		return 2
	}
	return 1<<n + int(r.take(n)) + 1
}

var (
	countBase  = [26]int{1, 5, 9, 13, 17, 25, 33, 41, 49, 65, 81, 97, 113, 145, 177, 209, 241, 305, 369, 497, 753, 1265, 2289, 4337, 8433, 16625}
	countExtra = [26]uint8{2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 7, 8, 9, 10, 11, 12, 13, 24}
	insBase    = [24]int{0, 1, 2, 3, 4, 5, 6, 8, 10, 14, 18, 26, 34, 50, 66, 98, 130, 194, 322, 578, 1090, 2114, 6210, 22594}
	insExtra   = [24]uint8{0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 12, 14, 24}
	copyBase   = [24]int{2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 14, 18, 22, 30, 38, 54, 70, 102, 134, 198, 326, 582, 1094, 2118}
	copyExtra  = [24]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 24}
	// The insert and copy length code ranges of each 64-symbol cell of the
	// insert-and-copy alphabet.
	cellIns  = [11]uint32{0, 0, 0, 0, 8, 8, 0, 16, 8, 16, 16}
	cellCopy = [11]uint32{0, 8, 0, 8, 0, 8, 16, 0, 16, 8, 16}
	// Distance short codes 0..15: which last distance, and the delta.
	shortIdx   = [16]uint8{0, 1, 2, 3, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1}
	shortDelta = [16]int{0, 0, 0, 0, -1, 1, -2, 2, -3, 3, -1, 1, -2, 2, -3, 3}
)

// blockCount reads a block count with c. The caller has refilled.
func (r *bitReader) blockCount(c *code) int {
	s := r.sym(c)
	return countBase[s] + int(r.take(uint(countExtra[s])))
}

func (d *decoder) readBlocks(b *blocks) error {
	b.n = d.r.readCount()
	b.cur, b.prev, b.count = 0, 1, 1<<24
	if b.n < 2 {
		return nil
	}
	var err error
	if b.types, err = d.readCode(b.n + 2); err != nil {
		return err
	}
	if b.counts, err = d.readCode(26); err != nil {
		return err
	}
	d.r.refill()
	b.count = d.r.blockCount(&b.counts)
	return nil
}

// switchBlock starts the next block of b.
func (r *bitReader) switchBlock(b *blocks) {
	r.refill()
	t := int(r.sym(&b.types))
	switch t {
	case 0:
		t = b.prev
	case 1:
		t = b.cur + 1
		if t == b.n {
			t = 0
		}
	default:
		t -= 2
	}
	b.prev, b.cur = b.cur, t
	b.count = r.blockCount(&b.counts)
}

func (d *decoder) readContextMap(m []uint8, ntrees int) error {
	if ntrees < 2 {
		clear(m)
		return nil
	}
	r := &d.r
	r.refill()
	rle := uint32(0)
	if r.take(1) == 1 {
		rle = r.take(4) + 1
	}
	c, err := d.readCode(ntrees + int(rle))
	if err != nil {
		return err
	}
	for i := 0; i < len(m); {
		r.refill()
		s := r.sym(&c)
		switch {
		case s == 0:
			m[i] = 0
			i++
		case s <= rle:
			run := 1<<s + int(r.take(uint(s)))
			if i+run > len(m) {
				return errFormat
			}
			clear(m[i : i+run])
			i += run
		default:
			m[i] = uint8(s - rle)
			i++
		}
	}
	if r.take(1) == 1 {
		var mtf [256]uint8
		for i := range mtf {
			mtf[i] = uint8(i)
		}
		for i, v := range m {
			x := mtf[v]
			m[i] = x
			copy(mtf[1:int(v)+1], mtf[:v])
			mtf[0] = x
		}
	}
	d.pool = d.pool[:len(d.pool)-len(c.tab)]
	if r.overrun() {
		return errTruncated
	}
	return nil
}

// readTrees appends n prefix codes over an alphabet of size symbols.
func (d *decoder) readTrees(n, size int) error {
	for range n {
		c, err := d.readCode(size)
		if err != nil {
			return err
		}
		d.trees = append(d.trees, c)
	}
	return nil
}

// metaBlock decodes the compressed meta-block that ends at output offset end.
func (d *decoder) metaBlock(end int) error {
	d.pool = d.pool[:0]
	d.trees = d.trees[:0]
	r := &d.r
	for i := range d.cat {
		if err := d.readBlocks(&d.cat[i]); err != nil {
			return err
		}
	}
	lit, cmd, dst := &d.cat[catLit], &d.cat[catCmd], &d.cat[catDist]
	r.refill()
	npostfix := uint(r.take(2))
	ndirect := uint32(r.take(4)) << npostfix
	for i := range lit.n {
		if i%16 == 0 {
			r.refill()
		}
		d.modes[i] = uint8(r.take(2))
	}
	ntreesL := r.readCount()
	cmapL := d.cmapL[:64*lit.n]
	if err := d.readContextMap(cmapL, ntreesL); err != nil {
		return err
	}
	ntreesD := r.readCount()
	cmapD := d.cmapD[:4*dst.n]
	if err := d.readContextMap(cmapD, ntreesD); err != nil {
		return err
	}
	if err := d.readTrees(ntreesL, 256); err != nil {
		return err
	}
	if err := d.readTrees(cmd.n, 704); err != nil {
		return err
	}
	if err := d.readTrees(ntreesD, 16+int(ndirect)+48<<npostfix); err != nil {
		return err
	}
	litTrees := d.trees[:ntreesL]
	cmdTrees := d.trees[ntreesL : ntreesL+cmd.n]
	distTrees := d.trees[ntreesL+cmd.n:]
	if r.overrun() {
		return errTruncated
	}

	out, pos := d.out, d.pos
	mode := d.modes[lit.cur]
	ctxL := cmapL[64*lit.cur:][:64]
	for pos < end {
		r.refill()
		if cmd.count == 0 {
			r.switchBlock(cmd)
			r.refill()
		}
		cmd.count--
		c := r.sym(&cmdTrees[cmd.cur])
		cell := c >> 6
		ic, cc := cellIns[cell]+c>>3&7, cellCopy[cell]+c&7
		ilen := insBase[ic] + int(r.take(uint(insExtra[ic])))
		r.refill()
		clen := copyBase[cc] + int(r.take(uint(copyExtra[cc])))
		if ilen > end-pos {
			return errFormat
		}
		for range ilen {
			r.refill()
			if lit.count == 0 {
				r.switchBlock(lit)
				r.refill()
				mode = d.modes[lit.cur]
				ctxL = cmapL[64*lit.cur:][:64]
			}
			lit.count--
			var p1, p2 uint8
			if pos > 1 {
				p1, p2 = out[pos-1], out[pos-2]
			} else if pos == 1 {
				p1 = out[0]
			}
			var ctx uint8
			switch mode {
			case 0:
				ctx = p1 & 0x3f
			case 1:
				ctx = p1 >> 2
			case 2:
				ctx = lut0[p1] | lut1[p2]
			default:
				ctx = lut2[p1]<<3 | lut2[p2]
			}
			out[pos] = byte(r.sym(&litTrees[ctxL[ctx]]))
			pos++
		}
		if pos == end {
			break
		}
		dist, push := d.dist[0], false
		if c >= 128 {
			if dst.count == 0 {
				r.switchBlock(dst)
			}
			dst.count--
			r.refill()
			ds := r.sym(&distTrees[cmapD[4*dst.cur+min(clen, 5)-2]])
			switch {
			case ds < 16:
				dist = d.dist[shortIdx[ds]] + shortDelta[ds]
				if dist <= 0 {
					return errFormat
				}
				push = ds != 0
			case ds < 16+ndirect:
				dist, push = int(ds-15), true
			default:
				x := ds - ndirect - 16
				nbits := uint(1 + x>>(npostfix+1))
				offset := (2+int(x>>npostfix&1))<<nbits - 4
				dist = (offset+int(r.take(nbits)))<<npostfix + int(x&(1<<npostfix-1)) + int(ndirect) + 1
				push = true
			}
		}
		if r.overrun() {
			return errTruncated
		}
		if maxDist := min(pos, d.window); dist > maxDist {
			n, ok := word(out[pos:end], clen, dist-maxDist-1)
			if !ok {
				return errFormat
			}
			pos += n
			continue
		}
		if push {
			d.dist = [4]int{dist, d.dist[0], d.dist[1], d.dist[2]}
		}
		if clen > end-pos {
			return errFormat
		}
		src := pos - dist
		if dist >= clen {
			copy(out[pos:pos+clen], out[src:src+clen])
		} else {
			for i := range clen {
				out[pos+i] = out[src+i]
			}
		}
		pos += clen
	}
	d.pos = pos
	return nil
}

// word writes static dictionary word id of length n, transformed, to dst
// and returns its length.
func word(dst []byte, n, id int) (int, bool) {
	if n < 4 || n > 24 {
		return 0, false
	}
	nb := dictBits[n]
	t := id >> nb
	if t >= len(transforms) {
		return 0, false
	}
	off := dictOffset[n] + id&(1<<nb-1)*n
	w := dictionary[off : off+n]
	tr := &transforms[t]
	switch op := int(tr.op); {
	case op > omitLast:
		w = w[:max(0, n-(op-omitLast))]
	case op > omitFirst:
		w = w[min(n, op-omitFirst):]
	}
	size := len(tr.prefix) + len(w) + len(tr.suffix)
	if size > len(dst) {
		return 0, false
	}
	copy(dst, tr.prefix)
	b := dst[len(tr.prefix) : len(tr.prefix)+len(w)]
	copy(b, w)
	copy(dst[len(tr.prefix)+len(w):], tr.suffix)
	switch tr.op {
	case fermentFirst:
		if len(b) > 0 {
			ferment(b)
		}
	case fermentAll:
		for len(b) > 0 {
			b = b[min(len(b), ferment(b)):]
		}
	}
	return size, true
}

// ferment upper-cases the character at the start of b and returns its
// length in bytes.
func ferment(b []byte) int {
	switch {
	case b[0] < 192:
		if b[0] >= 'a' && b[0] <= 'z' {
			b[0] ^= 32
		}
		return 1
	case b[0] < 224:
		if len(b) > 1 {
			b[1] ^= 32
		}
		return 2
	default:
		if len(b) > 2 {
			b[2] ^= 5
		}
		return 3
	}
}
