package font

import (
	"encoding/binary"
	"math/bits"
	"sort"
	"testing"
	"time"
)

// buildFont assembles a minimal TrueType font from raw glyf records, with a
// format 4 cmap sending 'A' + i to glyph i+1.
func buildFont(glyphs [][]byte) []byte {
	n := len(glyphs)
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }

	head := make([]byte, 54)
	binary.BigEndian.PutUint16(head[18:], 1000)
	binary.BigEndian.PutUint16(head[50:], 1)
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint16(hhea[4:], 800)
	binary.BigEndian.PutUint16(hhea[6:], uint16(0x10000-200))
	binary.BigEndian.PutUint16(hhea[34:], uint16(n))
	maxp := u16(u32(nil, 0x5000), n)
	var hmtx, loca, glyf []byte
	for _, g := range glyphs {
		hmtx = u16(u16(hmtx, 600), 0)
		loca = u32(loca, len(glyf))
		glyf = append(glyf, g...)
	}
	loca = u32(loca, len(glyf))
	last := 'A' + n - 2
	cmap := u32(u16(u16(u16(u16(nil, 0), 1), 3), 1), 12)
	for _, v := range []int{4, 32, 0, 4, 0, 0, 0, last, 0xffff, 0, 'A', 0xffff, 1 - 'A', 1, 0, 0} {
		cmap = u16(cmap, v)
	}

	return assemble(map[string][]byte{"head": head, "hhea": hhea, "maxp": maxp, "hmtx": hmtx, "loca": loca, "glyf": glyf, "cmap": cmap})
}

// assemble is a font file of tables, each starting on four bytes, with
// the search fields a sanitizer checks.
func assemble(tables map[string][]byte) []byte {
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	sel := bits.Len(uint(len(tags))) - 1
	b := u16(u16(u16(u16(u32(nil, 0x10000), len(tags)), 16<<sel), sel), 16*len(tags)-16<<sel)
	off := 12 + 16*len(tags)
	for _, t := range tags {
		b = u32(u32(u32(append(b, t...), 0), off), len(tables[t]))
		off += (len(tables[t]) + 3) &^ 3
	}
	for _, t := range tags {
		b = append(b, tables[t]...)
		b = append(b, make([]byte, -len(b)&3)...)
	}
	return b
}

func squareGlyph() []byte {
	g := []byte{0, 1, 0, 0, 0, 0, 0x01, 0xf4, 0x01, 0xf4, 0, 3, 0, 0, 1, 1, 1, 1}
	for _, v := range []int16{0, 500, 0, -500, 0, 0, 500, 0} {
		g = binary.BigEndian.AppendUint16(g, uint16(v))
	}
	return g
}

// compositeOf is a composite glyph of n copies of glyph g.
func compositeOf(g uint16, n int) []byte {
	d := []byte{0xff, 0xff, 0, 0, 0, 0, 0, 0, 0, 0}
	for i := range n {
		flags := uint16(1 | 2) // word args, xy offsets
		if i < n-1 {
			flags |= 1 << 5
		}
		d = binary.BigEndian.AppendUint16(d, flags)
		d = binary.BigEndian.AppendUint16(d, g)
		d = append(d, 0, 0, 0, 0)
	}
	return d
}

func TestBuiltFont(t *testing.T) {
	f, err := Parse(buildFont([][]byte{nil, squareGlyph(), compositeOf(1, 3)}))
	if err != nil {
		t.Fatal(err)
	}
	if f.Index('A') != 1 || f.Index('B') != 2 || f.Index('C') != 0 {
		t.Fatalf("cmap: A=%d B=%d C=%d", f.Index('A'), f.Index('B'), f.Index('C'))
	}
	c, err := NewCache([]*Font{f}, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Memory().Close()
	if g := c.Glyph(0, 2, 20, 0); g.W != 12 || g.H != 10 {
		t.Fatalf("composite square at 20px: %+v", g)
	}
}

// A composite whose components are itself would recurse 4096^8 times
// without the per-outline budget.
func TestCompositeBomb(t *testing.T) {
	f, err := Parse(buildFont([][]byte{nil, squareGlyph(), compositeOf(2, 4096)}))
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCache([]*Font{f}, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Memory().Close()
	start := time.Now()
	c.Glyph(0, 2, 20, 0)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("composite bomb took %v", d)
	}
}
