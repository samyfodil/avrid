package aac

import "sync"

// vlc decodes a complete prefix code in two table lookups: the first
// root bits index the root table, whose entries for longer codes point at
// a subtable indexed by the bits after them.
type vlc struct {
	root int
	tab  []vlcEntry
}

// vlcEntry is a symbol and its code length, or, with sub set, the offset
// and index bits of a subtable.
type vlcEntry struct {
	sym  uint16
	n    uint8
	sub  bool
	bits uint8
}

func newVLC(codes []uint32, lens []uint8, root int) *vlc {
	v := &vlc{root: root, tab: make([]vlcEntry, 1<<root)}
	need := map[uint32]int{}
	for i, n := range lens {
		if int(n) > root {
			p := codes[i] >> (int(n) - root)
			need[p] = max(need[p], int(n)-root)
		}
	}
	for p := uint32(0); p < 1<<root; p++ {
		if b, ok := need[p]; ok {
			v.tab[p] = vlcEntry{sym: uint16(len(v.tab)), sub: true, bits: uint8(b)}
			v.tab = append(v.tab, make([]vlcEntry, 1<<b)...)
		}
	}
	for i, n := range lens {
		c := codes[i]
		if int(n) <= root {
			span := 1 << (root - int(n))
			for k := range span {
				v.tab[int(c)<<(root-int(n))+k] = vlcEntry{sym: uint16(i), n: n}
			}
			continue
		}
		e := v.tab[c>>(int(n)-root)]
		rest := int(n) - root
		low := int(c & (1<<rest - 1))
		span := 1 << (int(e.bits) - rest)
		for k := range span {
			v.tab[int(e.sym)+low<<(int(e.bits)-rest)+k] = vlcEntry{sym: uint16(i), n: n}
		}
	}
	return v
}

// decode reads one codeword and gives its symbol.
func (v *vlc) decode(r *bitReader) int {
	w := r.word(r.pos)
	e := v.tab[w>>(32-v.root)]
	if e.sub {
		e = v.tab[int(e.sym)+int(w<<v.root>>(32-int(e.bits)))]
	}
	r.skip(int(e.n))
	return int(e.sym)
}

var (
	vlcOnce        sync.Once
	scalefactorVLC *vlc
	spectralVLC    [11]*vlc
)

func initVLC() {
	vlcOnce.Do(func() {
		scalefactorVLC = newVLC(scalefactorCodes[:], scalefactorBits[:], 8)
		for i := range spectralVLC {
			c := make([]uint32, len(spectralCodes[i]))
			for k, x := range spectralCodes[i] {
				c[k] = uint32(x)
			}
			spectralVLC[i] = newVLC(c, spectralBits[i], 8)
		}
	})
}
