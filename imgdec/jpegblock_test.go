package imgdec

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/samyfodil/avrid/kern"
)

// randJPEGTable builds a canonical table of random code lengths whose
// symbols come from sym, leaving codes unused where full is false.
func randJPEGTable(r *rand.Rand, full bool, sym func() uint8) *kern.JPEGTable {
	var counts [17]int
	var vals []uint8
	code, total := 0, 0
	for l := 1; l <= 16; l++ {
		room := 1<<l - code
		if !full || l < 16 {
			room--
		}
		n := 0
		if room > 0 && total < 256 {
			n = r.IntN(min(room, 256-total, 1+r.IntN(1<<min(l, 6))) + 1)
		}
		counts[l] = n
		for range n {
			vals = append(vals, sym())
		}
		code = (code + n) << 1
		total += n
	}
	return jpegTableOf(counts, vals)
}

// jpegTableOf is the table of the canonical code with counts[l] codes of
// each length l for vals, in order.
func jpegTableOf(counts [17]int, vals []uint8) *kern.JPEGTable {
	var c [16]uint8
	for l := 1; l <= 16; l++ {
		c[l-1] = uint8(counts[l])
	}
	t := &kern.JPEGTable{}
	if !t.Build(&c, vals) {
		panic("jpegTableOf: too many codes")
	}
	return t
}

// randJPEGScan is n bytes of random entropy-coded data, with stuffed 0xFF
// bytes and, where marks is set, a marker now and then.
func randJPEGScan(r *rand.Rand, n int, marks bool) []byte {
	b := make([]byte, 0, n+2)
	for len(b) < n {
		switch c := byte(r.Uint32()); {
		case r.IntN(20) == 0:
			b = append(b, 0xff, 0)
		case marks && r.IntN(200) == 0:
			b = append(b, 0xff, 0xd0+byte(r.IntN(8)))
		case c == 0xff:
			b = append(b, 0xff, 0)
		default:
			b = append(b, c)
		}
	}
	return b
}

// randACSymbol is mostly a coefficient after a short run or an end of
// block, now and then a run of 16 zeros or any byte.
func randACSymbol(r *rand.Rand) uint8 {
	switch r.IntN(16) {
	case 0, 1, 2:
		return 0
	case 3:
		return 0xf0
	case 4:
		return uint8(r.Uint32())
	}
	return uint8(r.IntN(2)<<4 | 1 + r.IntN(11))
}

// checkJPEGBlock decodes blocks of random data with random tables with
// kern.JPEGBlock and with the bit reader, which must agree on every block
// the kernel decodes.
func checkJPEGBlock(t *testing.T, r *rand.Rand, n int, marks, full bool) {
	t.Helper()
	dc := randJPEGTable(r, full, func() uint8 { return uint8(r.IntN(18)) })
	ac := randJPEGTable(r, full, func() uint8 { return randACSymbol(r) })
	src := randJPEGScan(r, n, marks)
	pos := r.IntN(min(len(src)+1, 16))
	j := &jpegDec{src: src, t: &jpegTabs{}}
	j.t.huff[0][0] = huffTable{JPEGTable: *dc, ok: true}
	j.t.huff[1][0] = huffTable{JPEGTable: *ac, ok: true}
	j.br = bitReader{src: src, pos: pos}
	c := &jpegComp{pred: int32(r.IntN(4096) - 2048)}
	s := kern.JPEGBits{Pos: pos}
	pred := c.pred
	for i := range 200 {
		var got, want [64]int16
		if !kern.JPEGBlock(&s, src, dc, ac, &pred, &got) {
			return
		}
		if err := j.baselineBits(c, &want); err != nil || j.br.bad || j.br.short() || j.br.marker && j.br.nb < j.br.pad {
			t.Fatalf("len %d block %d: the kernel decoded what the bit reader could not (%v)", len(src), i, err)
		}
		if got != want || pred != c.pred {
			t.Fatalf("len %d block %d: got %v pred %d, want %v pred %d", len(src), i, got, pred, want, c.pred)
		}
	}
}

func TestJPEGBlock(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 3000 {
		checkJPEGBlock(t, r, r.IntN(1<<min(i/100+3, 14)), i%3 == 0, i%2 == 0)
	}
}

func FuzzJPEGBlock(f *testing.F) {
	f.Add(uint64(1), uint16(100), false, true)
	f.Add(uint64(2), uint16(4000), true, true)
	f.Add(uint64(3), uint16(7), true, false)
	f.Fuzz(func(t *testing.T, seed uint64, n uint16, marks, full bool) {
		checkJPEGBlock(t, rand.New(rand.NewPCG(seed, 0)), int(n), marks, full)
	})
}

// jpegCoder is a canonical code for distinct symbols: 2^(l-3) of them of
// each length l from 3, in order.
type jpegCoder struct {
	t    *kern.JPEGTable
	code [256]uint32
	len  [256]uint8
}

func newJPEGCoder(syms []uint8) *jpegCoder {
	c := &jpegCoder{}
	var counts [17]int
	code, l, left := uint32(0), 3, 1
	for _, v := range syms {
		if left == 0 {
			code <<= 1
			l++
			left = 1 << (l - 3)
		}
		counts[l]++
		c.code[v], c.len[v] = code, uint8(l)
		code++
		left--
	}
	c.t = jpegTableOf(counts, syms)
	return c
}

// jpegWriter writes bits MSB first, stuffing each 0xFF with a 0.
type jpegWriter struct {
	b   []byte
	acc uint64
	n   uint
}

func (w *jpegWriter) put(v uint32, n uint) {
	w.acc = w.acc<<n | uint64(v)&(1<<n-1)
	w.n += n
	for w.n >= 8 {
		w.n -= 8
		c := byte(w.acc >> w.n)
		w.b = append(w.b, c)
		if c == 0xff {
			w.b = append(w.b, 0)
		}
	}
}

// coef writes a value of category s (F.1.2.1).
func (w *jpegWriter) coef(r *rand.Rand, s uint) {
	if s == 0 {
		return
	}
	v := uint32(1<<(s-1) + r.IntN(1<<(s-1)))
	if r.IntN(2) == 0 {
		v = ^v
	}
	w.put(v, s)
}

// randJPEGBlocks encodes n random blocks of dc and ac, with ac's runs of up
// to 3 zeros, ending each after about k coefficients.
func randJPEGBlocks(r *rand.Rand, n, k int, dc, ac *jpegCoder) []byte {
	w := &jpegWriter{}
	for range n {
		s := r.IntN(12)
		w.put(dc.code[s], uint(dc.len[s]))
		w.coef(r, uint(s))
		end := 1 + r.IntN(2*k)
		for i := 1; i < 64; {
			if i >= end {
				w.put(ac.code[0], uint(ac.len[0]))
				break
			}
			run := min(r.IntN(4), 63-i)
			s := 1 + r.IntN(8)
			sym := run<<4 | s
			w.put(ac.code[sym], uint(ac.len[sym]))
			w.coef(r, uint(s))
			i += run + 1
		}
	}
	w.put(0x7f, 7)
	return append(w.b, make([]byte, 16)...)
}

// benchJPEG decodes 4096 blocks of about 12 coefficients each.
func benchJPEG(b *testing.B, block func(*kern.JPEGBits, []byte, *kern.JPEGTable, *kern.JPEGTable, *int32, *[64]int16) bool) {
	r := rand.New(rand.NewPCG(7, 8))
	var dsyms, asyms []uint8
	for i := range 12 {
		dsyms = append(dsyms, uint8(i))
	}
	asyms = append(asyms, 0)
	for _, s := range r.Perm(32) {
		asyms = append(asyms, uint8(s/8<<4|1+s%8))
	}
	dc, ac := newJPEGCoder(dsyms), newJPEGCoder(asyms)
	const n = 4096
	src := randJPEGBlocks(r, n, 6, dc, ac)
	b.SetBytes(int64(len(src)))
	var blk [64]int16
	for b.Loop() {
		s := kern.JPEGBits{}
		var pred int32
		for i := range n {
			clear(blk[:])
			if !block(&s, src, dc.t, ac.t, &pred, &blk) {
				b.Fatalf("block %d of %d failed at %+v of %d", i, n, s, len(src))
			}
		}
	}
}
func BenchmarkJPEGBlock(b *testing.B) { benchJPEG(b, kern.JPEGBlock) }

// randProgSymbol is mostly what a progressive scan codes: a coefficient
// after a short run (of one bit in a refinement), an end-of-band run or a
// run of 16 zeros, now and then any byte.
func randProgSymbol(r *rand.Rand, refine bool) uint8 {
	switch r.IntN(16) {
	case 0, 1, 2:
		return uint8(r.IntN(15) << 4)
	case 3:
		return 0xf0
	case 4:
		return uint8(r.Uint32())
	}
	if refine {
		return uint8(r.IntN(4)<<4 | 1)
	}
	return uint8(r.IntN(3)<<4 | 1 + r.IntN(11))
}

// checkJPEGProgressive decodes a progressive scan of random blocks of one
// component from random data with random tables, as jpegDec.scan does, and
// with the bit reader alone, which must agree on the blocks, the end-of-
// band run, the prediction and the bits after them.
func checkJPEGProgressive(t *testing.T, r *rand.Rand, n int, marks, full bool) {
	t.Helper()
	ss, se, ah, al := 0, 0, uint(0), uint(r.IntN(14))
	if r.IntN(4) != 0 {
		ss = 1 + r.IntN(63)
		se = ss + r.IntN(64-ss)
		if r.IntN(2) == 0 {
			ah = al + 1
		}
	}
	var tab *kern.JPEGTable
	if ss == 0 {
		tab = randJPEGTable(r, full, func() uint8 { return uint8(r.IntN(18)) })
	} else {
		tab = randJPEGTable(r, full, func() uint8 { return randProgSymbol(r, ah > 0) })
	}
	src := randJPEGScan(r, n, marks)
	pos := r.IntN(min(len(src)+1, 16))
	nblk := 1 + r.IntN(300)
	coef := make([]int16, 64*nblk)
	if ah > 0 {
		for i := range coef {
			if r.IntN(3) == 0 {
				coef[i] = int16(r.IntN(9)-4) << (al + 1)
			}
			if r.IntN(50) == 0 {
				coef[i] = int16(r.Uint32())
			}
		}
	}
	pred := int32(r.IntN(4096) - 2048)
	eobrun := 0
	if r.IntN(4) == 0 {
		eobrun = r.IntN(2 * nblk)
	}
	ri := r.IntN(2) * (1 + r.IntN(40))
	dec := func(fast bool) (*jpegDec, *jpegComp, int, error) {
		j := &jpegDec{src: src, t: &jpegTabs{}, eobrun: eobrun}
		j.t.huff[0][0] = huffTable{JPEGTable: *tab, ok: true}
		j.t.huff[1][0] = huffTable{JPEGTable: *tab, ok: true}
		j.br = bitReader{src: src, pos: pos}
		c := &jpegComp{coef: slices.Clone(coef), pred: pred}
		b := 0
		for b < nblk {
			if fast {
				m := nblk - b
				if ri > 0 {
					m = min(m, ri-b%ri)
				}
				k := j.run(c, b, m, ss, se, ah, al)
				if b += k; k == m {
					continue
				}
			}
			blk := (*[64]int16)(c.coef[64*b:])
			var err error
			switch {
			case ss == 0 && fast:
				err = j.dcFirst(c, blk, al)
			case ss == 0:
				err = j.dcFirstBits(c, blk, al)
			case ah == 0:
				err = j.acFirst(c, blk, ss, se, al)
			default:
				err = j.acRefine(c, blk, ss, se, al)
			}
			if err != nil {
				return j, c, b, err
			}
			b++
		}
		return j, c, b, nil
	}
	js, cs, bs, errs := dec(false)
	jf, cf, bf, errf := dec(true)
	if bs != bf || errs != errf {
		t.Fatalf("len %d: the bit reader stopped at block %d (%v), the kernels at %d (%v)", len(src), bs, errs, bf, errf)
	}
	for i := range nblk {
		if got, want := cf.coef[64*i:64*i+64], cs.coef[64*i:64*i+64]; !slices.Equal(got, want) {
			t.Fatalf("len %d ss %d se %d ah %d al %d block %d: got %v, want %v", len(src), ss, se, ah, al, i, got, want)
		}
	}
	if jf.eobrun != js.eobrun || cf.pred != cs.pred {
		t.Fatalf("len %d: eobrun %d pred %d, want %d %d", len(src), jf.eobrun, cf.pred, js.eobrun, cs.pred)
	}
	for i := range 4 {
		if got, want := jf.br.take(16), js.br.take(16); got != want {
			t.Fatalf("len %d: next bits %d: %#x, want %#x", len(src), i, got, want)
		}
	}
}

func TestJPEGProgressive(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for i := range 4000 {
		checkJPEGProgressive(t, r, r.IntN(1<<min(i/100+3, 14)), i%3 == 0, i%2 == 0)
	}
}

func FuzzJPEGProgressive(f *testing.F) {
	f.Add(uint64(1), uint16(100), false, true)
	f.Add(uint64(2), uint16(4000), true, true)
	f.Add(uint64(3), uint16(7), true, false)
	f.Fuzz(func(t *testing.T, seed uint64, n uint16, marks, full bool) {
		checkJPEGProgressive(t, rand.New(rand.NewPCG(seed, 0)), int(n), marks, full)
	})
}
