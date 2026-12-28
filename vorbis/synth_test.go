package vorbis

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// bitWriter writes bits least significant first, as Vorbis packs them.
type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) put(v uint64, bits int) {
	for i := range bits {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		if v>>i&1 != 0 {
			w.b[w.n/8] |= 1 << (w.n % 8)
		}
		w.n++
	}
}

func (w *bitWriter) flag(b bool) {
	if b {
		w.put(1, 1)
	} else {
		w.put(0, 1)
	}
}

func (w *bitWriter) magic(typ byte) {
	w.put(uint64(typ), 8)
	for _, c := range []byte("vorbis") {
		w.put(uint64(c), 8)
	}
}

// vfloat packs m·2^-k in Vorbis's 32-bit float format.
func vfloat(m int, k int) uint64 {
	v := uint64(788-k) << 21
	if m < 0 {
		v |= 1 << 31
		m = -m
	}
	return v | uint64(m)
}

// synthBook is a codebook to write: lens gives each entry's length, 0
// for an unused one; ordered writes them as runs of lengths.
type synthBook struct {
	dims      int
	lens      []int
	ordered   bool
	lookup    bool
	min, step [2]int // m and k of vfloat
	vbits     int
	seq       bool
}

func lengths(n, l int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = l
	}
	return s
}

func (b synthBook) write(w *bitWriter) {
	w.put(0x564342, 24)
	w.put(uint64(b.dims), 16)
	w.put(uint64(len(b.lens)), 24)
	sparse := false
	for _, l := range b.lens {
		sparse = sparse || l == 0
	}
	w.flag(b.ordered)
	switch {
	case b.ordered:
		w.put(uint64(b.lens[0]-1), 5)
		cur := 0
		for l := b.lens[0]; cur < len(b.lens); l++ {
			n := 0
			for cur+n < len(b.lens) && b.lens[cur+n] == l {
				n++
			}
			w.put(uint64(n), ilog(uint32(len(b.lens)-cur)))
			cur += n
		}
	case sparse:
		w.flag(true)
		for _, l := range b.lens {
			w.flag(l != 0)
			if l != 0 {
				w.put(uint64(l-1), 5)
			}
		}
	default:
		w.flag(false)
		for _, l := range b.lens {
			w.put(uint64(l-1), 5)
		}
	}
	if !b.lookup {
		w.put(0, 4)
		return
	}
	w.put(1, 4)
	w.put(vfloat(b.min[0], b.min[1]), 32)
	w.put(vfloat(b.step[0], b.step[1]), 32)
	w.put(uint64(b.vbits-1), 4)
	w.flag(b.seq)
	values := int(nthRoot(uint32(len(b.lens)), uint32(b.dims)))
	for i := range values {
		w.put(uint64(i%(1<<b.vbits)), b.vbits)
	}
}

type synthFloor0 struct {
	order, rate, bark, ampBits, ampOffset int
	books                                 []int
}

type synthFloor1 struct {
	classes  []int // of each partition
	dims     []int
	subs     []int
	master   []int
	subBooks [][]int // book+1, 0 for none
	mult     int
	rangeBit int
	xs       []int
}

type synthResidue struct {
	typ, begin, end, partSize int
	classBook                 int
	books                     [][8]int // -1 for none, per class and pass
}

type synthMapping struct {
	mux            []int // nil for one submap
	coupling       [][2]int
	floors, resids []int
}

type synthMode struct {
	long    bool
	mapping int
}

type synthStream struct {
	name     string
	ch, rate int
	bl       [2]int
	books    []synthBook
	floors   []any
	residues []synthResidue
	mappings []synthMapping
	modes    []synthMode
	packets  int
	seed     uint32
}

func (s *synthStream) headers() [3][]byte {
	var id, com, set bitWriter
	id.magic(1)
	id.put(0, 32)
	id.put(uint64(s.ch), 8)
	id.put(uint64(s.rate), 32)
	id.put(0, 32)
	id.put(128000, 32)
	id.put(0, 32)
	id.put(uint64(s.bl[0]), 4)
	id.put(uint64(s.bl[1]), 4)
	id.flag(true)

	com.magic(3)
	vendor := "avrid synth"
	com.put(uint64(len(vendor)), 32)
	for _, c := range []byte(vendor) {
		com.put(uint64(c), 8)
	}
	com.put(0, 32)
	com.flag(true)

	w := &set
	w.magic(5)
	w.put(uint64(len(s.books)-1), 8)
	for _, b := range s.books {
		b.write(w)
	}
	w.put(0, 6)
	w.put(0, 16)
	w.put(uint64(len(s.floors)-1), 6)
	for _, f := range s.floors {
		switch f := f.(type) {
		case synthFloor0:
			w.put(0, 16)
			w.put(uint64(f.order), 8)
			w.put(uint64(f.rate), 16)
			w.put(uint64(f.bark), 16)
			w.put(uint64(f.ampBits), 6)
			w.put(uint64(f.ampOffset), 8)
			w.put(uint64(len(f.books)-1), 4)
			for _, b := range f.books {
				w.put(uint64(b), 8)
			}
		case synthFloor1:
			w.put(1, 16)
			w.put(uint64(len(f.classes)), 5)
			for _, c := range f.classes {
				w.put(uint64(c), 4)
			}
			for c := range f.dims {
				w.put(uint64(f.dims[c]-1), 3)
				w.put(uint64(f.subs[c]), 2)
				if f.subs[c] != 0 {
					w.put(uint64(f.master[c]), 8)
				}
				for k := range 1 << f.subs[c] {
					w.put(uint64(f.subBooks[c][k]), 8)
				}
			}
			w.put(uint64(f.mult-1), 2)
			w.put(uint64(f.rangeBit), 4)
			for _, x := range f.xs {
				w.put(uint64(x), f.rangeBit)
			}
		}
	}
	w.put(uint64(len(s.residues)-1), 6)
	for _, r := range s.residues {
		w.put(uint64(r.typ), 16)
		w.put(uint64(r.begin), 24)
		w.put(uint64(r.end), 24)
		w.put(uint64(r.partSize-1), 24)
		w.put(uint64(len(r.books)-1), 6)
		w.put(uint64(r.classBook), 8)
		for _, c := range r.books {
			cascade := 0
			for k, b := range c {
				if b >= 0 {
					cascade |= 1 << k
				}
			}
			w.put(uint64(cascade&7), 3)
			w.flag(cascade > 7)
			if cascade > 7 {
				w.put(uint64(cascade>>3), 5)
			}
		}
		for _, c := range r.books {
			for _, b := range c {
				if b >= 0 {
					w.put(uint64(b), 8)
				}
			}
		}
	}
	w.put(uint64(len(s.mappings)-1), 6)
	chBits := ilog(uint32(s.ch - 1))
	for _, m := range s.mappings {
		w.put(0, 16)
		w.flag(m.mux != nil)
		if m.mux != nil {
			w.put(uint64(len(m.floors)-1), 4)
		}
		w.flag(m.coupling != nil)
		if m.coupling != nil {
			w.put(uint64(len(m.coupling)-1), 8)
			for _, c := range m.coupling {
				w.put(uint64(c[0]), chBits)
				w.put(uint64(c[1]), chBits)
			}
		}
		w.put(0, 2)
		for _, x := range m.mux {
			w.put(uint64(x), 4)
		}
		for i := range m.floors {
			w.put(0, 8)
			w.put(uint64(m.floors[i]), 8)
			w.put(uint64(m.resids[i]), 8)
		}
	}
	w.put(uint64(len(s.modes)-1), 6)
	for _, m := range s.modes {
		w.flag(m.long)
		w.put(0, 16)
		w.put(0, 16)
		w.put(uint64(m.mapping), 8)
	}
	w.flag(true)
	return [3][]byte{id.b, com.b, set.b}
}

// private laces the headers as Ogg's demuxer gives them.
func private(h [3][]byte) []byte {
	p := []byte{2}
	for _, x := range h[:2] {
		n := len(x)
		for ; n >= 255; n -= 255 {
			p = append(p, 255)
		}
		p = append(p, byte(n))
	}
	return append(append(append(p, h[0]...), h[1]...), h[2]...)
}

// audioPackets are random audio packets: every bit decodes, as the
// books' codewords fill their trees.
func (s *synthStream) audioPackets() [][]byte {
	x := s.seed
	rnd := func() uint32 {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		return x
	}
	var pkts [][]byte
	for range s.packets {
		p := make([]byte, 8+rnd()%600)
		for i := range p {
			p[i] = byte(rnd())
		}
		p[0] &^= 1
		pkts = append(pkts, p)
	}
	return pkts
}

// synthStreams are streams libvorbis makes none like: floor 0 of even
// and odd orders, residue type 0, blocks of 64, 128, 4096 and 8192
// samples, sparse, ordered and sequence codebooks, two submaps, a
// residue type 2 of two channels writing past them, coupling across
// submaps and the overlong residue libvorbis_bug takes.
func synthStreams() []synthStream {
	none := [8]int{-1, -1, -1, -1, -1, -1, -1, -1}
	pass := func(b ...int) [8]int {
		c := none
		for k, v := range b {
			c[k] = v
		}
		return c
	}
	modes := []synthMode{{false, 0}, {true, 1}}
	books := []synthBook{
		{dims: 1, lens: lengths(16, 4), lookup: true, min: [2]int{11, 6}, step: [2]int{1, 7}, vbits: 4},
		{dims: 2, lens: lengths(64, 6), lookup: true, min: [2]int{-1, 1}, step: [2]int{1, 3}, vbits: 3},
		{dims: 1, lens: lengths(4, 2)},
		{dims: 4, lens: lengths(256, 8), ordered: true, lookup: true, min: [2]int{11, 6}, step: [2]int{1, 6}, vbits: 2, seq: true},
		{dims: 2, lens: []int{2, 0, 2, 0, 0, 2, 0, 2}},
		{dims: 1, lens: lengths(32, 5)},
		{dims: 3, lens: append(lengths(5, 4), lengths(22, 5)...), lookup: true, min: [2]int{-3, 3}, step: [2]int{1, 3}, vbits: 2},
	}
	return []synthStream{
		{
			name: "floor0", ch: 1, rate: 22050, bl: [2]int{6, 13}, books: books,
			floors: []any{
				synthFloor0{order: 8, rate: 22050, bark: 128, ampBits: 4, ampOffset: 2, books: []int{0}},
				synthFloor0{order: 9, rate: 11025, bark: 300, ampBits: 5, ampOffset: 2, books: []int{0, 3}},
			},
			residues: []synthResidue{
				{typ: 0, begin: 0, end: 32, partSize: 8, classBook: 2, books: [][8]int{none, pass(1), pass(1, 3), pass(-1, -1, 1)}},
				{typ: 0, begin: 100, end: 4096 + 64, partSize: 64, classBook: 4, books: [][8]int{pass(1), pass(3, 1), none}},
			},
			mappings: []synthMapping{{floors: []int{0}, resids: []int{0}}, {floors: []int{1}, resids: []int{1}}},
			modes:    modes, packets: 40, seed: 1,
		},
		{
			name: "submaps", ch: 3, rate: 44100, bl: [2]int{7, 12}, books: books,
			floors: []any{
				synthFloor0{order: 10, rate: 44100, bark: 256, ampBits: 4, ampOffset: 2, books: []int{0}},
				synthFloor1{
					classes: []int{0, 1}, dims: []int{3, 2}, subs: []int{1, 0}, master: []int{2, 0},
					subBooks: [][]int{{0, 6}, {6}}, mult: 2, rangeBit: 7, xs: []int{10, 40, 70, 90, 20},
				},
			},
			residues: []synthResidue{
				{typ: 2, begin: 0, end: 144, partSize: 16, classBook: 2, books: [][8]int{pass(1), pass(3), pass(1, 1), none}},
				{typ: 1, begin: 8, end: 64, partSize: 8, classBook: 2, books: [][8]int{pass(1), pass(6), none, pass(3)}},
				{typ: 2, begin: 0, end: 4096, partSize: 32, classBook: 4, books: [][8]int{pass(1), pass(3, -1, 1), none}},
				{typ: 1, begin: 0, end: 1500, partSize: 20, classBook: 2, books: [][8]int{pass(6), pass(1), pass(6, 1), none}},
			},
			mappings: []synthMapping{
				{mux: []int{0, 1, 0}, coupling: [][2]int{{0, 2}, {1, 0}}, floors: []int{0, 1}, resids: []int{0, 1}},
				{mux: []int{0, 1, 0}, coupling: [][2]int{{0, 2}, {1, 0}}, floors: []int{0, 1}, resids: []int{2, 3}},
			},
			modes: modes, packets: 40, seed: 2,
		},
	}
}

// TestSynthChrome decodes synthStreams and checks every sample against
// Chrome 143's decodeAudioData of them in Ogg files: testdata/synth.txt
// holds each stream's length and the SHA-256 of each channel's floats.
func TestSynthChrome(t *testing.T) {
	f, err := os.Open("testdata/synth.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[string][]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		w := strings.Fields(sc.Text())
		want[w[0]] = w[1:]
	}
	for _, s := range synthStreams() {
		d, err := NewDecoder(private(s.headers()))
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		hs := make([]hash.Hash, s.ch)
		for c := range hs {
			hs[c] = sha256.New()
		}
		n := 0
		for _, p := range s.audioPackets() {
			planes, err := d.Decode(p)
			if err != nil {
				t.Fatalf("%s: %v", s.name, err)
			}
			for c, pl := range planes {
				for _, v := range pl {
					hs[c].Write(binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)))
				}
			}
			if len(planes) > 0 {
				n += len(planes[0])
			}
		}
		got := []string{strconv.Itoa(n)}
		for _, h := range hs {
			got = append(got, hex.EncodeToString(h.Sum(nil)))
		}
		if strings.Join(got, " ") != strings.Join(want[s.name], " ") {
			t.Errorf("%s: decodes to %v, want %v", s.name, got, want[s.name])
		}
	}
}
