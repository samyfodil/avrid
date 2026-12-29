package font

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"maps"
	"slices"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func be16(b []byte, v ...int) []byte {
	for _, x := range v {
		b = binary.BigEndian.AppendUint16(b, uint16(x))
	}
	return b
}

func be32(b []byte, v ...int) []byte {
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, uint32(x))
	}
	return b
}

// morxClasses is a format 8 class lookup giving A, B and C classes 4, 5
// and 6.
var morxClasses = be16(nil, 8, 1, 3, 4, 5, 6)

// stateBody is an extended state table of 7 classes, its states rows of
// entry indexes, its entries newState, flags and data words, followed by
// the subtable's own offsets to tails, each relative to the table.
func stateBody(states [][]int, entries [][]int, tails ...[]byte) []byte {
	h := 16 + 4*len(tails)
	var st, en []byte
	for _, s := range states {
		st = be16(st, s...)
	}
	for _, e := range entries {
		en = be16(en, e...)
	}
	cls := h
	sa := cls + len(morxClasses)
	ea := sa + len(st)
	b := be32(nil, 7, cls, sa, ea)
	off := ea + len(en)
	for _, t := range tails {
		b = be32(b, off)
		off += len(t)
	}
	b = append(append(append(b, morxClasses...), st...), en...)
	for _, t := range tails {
		b = append(b, t...)
	}
	return b
}

type morxSub struct {
	kind, flags int
	body        []byte
}

// morxFont is buildFont's font of glyphs A, B and C with one morx chain
// of default flags 1 running subs.
func morxFont(subs ...morxSub) []byte {
	sq := squareGlyph()
	f := buildFont([][]byte{nil, sq, sq, sq})
	var ch []byte
	for _, s := range subs {
		ch = be32(ch, 12+len(s.body), 0x20000000|s.kind, s.flags)
		ch = append(ch, s.body...)
	}
	m := be32(be16(nil, 2, 0), 1)
	m = be32(m, 1, 16+len(ch), 0, len(subs))
	return withTables(f, map[string][]byte{"morx": append(m, ch...)})
}

// withTables is font f with tables added or replaced.
func withTables(f []byte, add map[string][]byte) []byte {
	tables := map[string][]byte{}
	for i := range int(binary.BigEndian.Uint16(f[4:])) {
		e := f[12+16*i:]
		off, ln := binary.BigEndian.Uint32(e[8:]), binary.BigEndian.Uint32(e[12:])
		tables[string(e[:4])] = f[off : off+ln]
	}
	maps.Copy(tables, add)
	return assemble(tables)
}

// sbixFont is buildFont's font of glyphs A, B and C with an sbix table of
// strikes at 20 and 40 pixels per em: A an opaque red square the em wide,
// its bottom left 2 pixels left of the origin and 3 below at 20, B a dupe
// of A, C none.
func sbixFont(t testing.TB) []byte {
	sq := squareGlyph()
	f := buildFont([][]byte{nil, sq, sq, sq})
	ppems := []int{40, 20}
	sb := be32(be16(nil, 1, 1), len(ppems))
	off := 8 + 4*len(ppems)
	var strikes []byte
	for _, ppem := range ppems {
		m := image.NewNRGBA(image.Rect(0, 0, ppem, ppem))
		for i := 0; i < len(m.Pix); i += 4 {
			m.Pix[i], m.Pix[i+3] = 255, 255
		}
		var p bytes.Buffer
		if err := png.Encode(&p, m); err != nil {
			t.Fatal(err)
		}
		a := be16(nil, -2*ppem/20, -3*ppem/20)
		a = append(append(a, "png "...), p.Bytes()...)
		dupe := append([]byte("\x00\x00\x00\x00dupe"), 0, 1)
		data := 4 + 4*5
		st := be32(be16(nil, ppem, 72), data, data, data+len(a), data+len(a)+len(dupe), data+len(a)+len(dupe))
		st = append(append(st, a...), dupe...)
		sb = be32(sb, off+len(strikes))
		strikes = append(strikes, st...)
	}
	return withTables(f, map[string][]byte{"sbix": append(sb, strikes...)})
}

// ligatureAB forms C of A then B.
func ligatureAB() morxSub {
	start := []int{0, 0, 0, 0, 1, 0, 0}
	return morxSub{2, 1, stateBody([][]int{start, start, {0, 0, 0, 0, 1, 2, 0}},
		[][]int{{0, 0, 0}, {2, 0x8000, 0}, {0, 0xa000, 0}},
		be32(nil, 0, 0x80000000), be16(nil, 0, 0, 0, 0), be16(nil, 3))}
}

// contextualAB makes an A followed by B a C.
func contextualAB() morxSub {
	start := []int{0, 0, 0, 0, 1, 0, 0}
	return morxSub{1, 1, stateBody([][]int{start, start, {0, 0, 0, 0, 1, 2, 0}},
		[][]int{{0, 0, 0xffff, 0xffff}, {2, 0x8000, 0xffff, 0xffff}, {0, 0, 0, 0xffff}},
		append(be32(nil, 4), be16(nil, 8, 1, 1, 3)...))}
}

func shapeIDs(t *testing.T, f *Font, s string) [][2]int {
	t.Helper()
	mem, err := pagemem.New(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	sh := NewShaper(pagemem.NewArena(mem))
	var gs [][2]int
	for _, g := range sh.Shape(f, []byte(s), 0, len(s), ShapeOptions{Scale: 1}) {
		gs = append(gs, [2]int{int(g.ID), int(g.Cluster)})
	}
	return gs
}

// TestMorx shapes text in fonts whose morx tables form ligatures and
// substitute in and out of context, as HarfBuzz runs them: glyphs and
// clusters.
func TestMorx(t *testing.T) {
	// A segment lookup (format 2) of B and C to A, its last unit the
	// terminator.
	seg := be16(nil, 2, 6, 2, 6, 0, 6, 3, 2, 1, 0xffff, 0xffff, 0)
	for _, c := range []struct {
		name string
		subs []morxSub
		text string
		want [][2]int
	}{
		{"ligature", []morxSub{ligatureAB()}, "AB", [][2]int{{3, 0}}},
		{"ligature after A", []morxSub{ligatureAB()}, "AAB", [][2]int{{1, 0}, {3, 1}}},
		{"no ligature", []morxSub{ligatureAB()}, "BA", [][2]int{{2, 0}, {1, 1}}},
		{"two ligatures", []morxSub{ligatureAB()}, "ABAB", [][2]int{{3, 0}, {3, 2}}},
		{"contextual", []morxSub{contextualAB()}, "ABA", [][2]int{{3, 0}, {2, 1}, {1, 2}}},
		{"noncontextual", []morxSub{{4, 1, seg}}, "ABC", [][2]int{{1, 0}, {1, 1}, {1, 2}}},
		{"flags off", []morxSub{{4, 2, seg}}, "ABC", [][2]int{{1, 0}, {2, 1}, {3, 2}}},
		{"in turn", []morxSub{ligatureAB(), {4, 1, seg}}, "AB", [][2]int{{1, 0}}},
	} {
		f, err := Parse(morxFont(c.subs...))
		if err != nil {
			t.Fatal(err)
		}
		if got := shapeIDs(t, f, c.text); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q: %v, want %v", c.name, c.text, got, c.want)
		}
	}
}

// TestAATLookup finds glyphs in each lookup format.
func TestAATLookup(t *testing.T) {
	for _, c := range []struct {
		name string
		t    []byte
		want map[int]int
	}{
		{"simple", be16(nil, 0, 7, 8, 9), map[int]int{0: 7, 2: 9, 3: -1}},
		{"segments", be16(nil, 2, 6, 2, 6, 0, 6, 5, 3, 40, 9, 8, 41), map[int]int{2: -1, 3: 40, 5: 40, 8: 41, 10: -1}},
		{"arrays", append(be16(nil, 4, 6, 1, 6, 0, 0, 5, 3, 18), be16(nil, 50, 51, 52)...), map[int]int{3: 50, 5: 52, 6: -1}},
		{"singles", be16(nil, 6, 4, 3, 4, 0, 0, 3, 30, 7, 70, 0xffff, 0), map[int]int{3: 30, 7: 70, 5: -1}},
		{"trimmed", be16(nil, 8, 4, 2, 60, 61), map[int]int{4: 60, 5: 61, 6: -1, 3: -1}},
	} {
		for g, want := range c.want {
			v, ok := aatLookup(c.t, g, 3)
			if got := int(v); !ok {
				got = -1
			} else if got != want {
				t.Errorf("%s: glyph %d: %d, want %d", c.name, g, got, want)
			}
			if !ok && want != -1 {
				t.Errorf("%s: glyph %d: none, want %d", c.name, g, want)
			}
		}
	}
}

// TestSbix draws glyphs from a built sbix font: from the smallest strike
// not smaller than the size, else the largest, as for CBDT, placed at the
// image's origin offset, a dupe drawn as the glyph it names.
func TestSbix(t *testing.T) {
	f, err := Parse(sbixFont(t))
	if err != nil {
		t.Fatal(err)
	}
	if !f.HasColor() {
		t.Fatal("no color glyphs")
	}
	for _, c := range []struct{ size, ppem float32 }{{10, 20}, {20, 20}, {21, 40}, {40, 40}, {80, 40}} {
		for _, g := range []uint16{1, 2} {
			bm, ok := f.sbixBitmap(g, c.size)
			if !ok || bm.ppem != c.ppem || bm.bx != -2*c.ppem/20 || bm.by != 17*c.ppem/20 || bm.adv != 0.6*c.ppem {
				t.Errorf("glyph %d at %v: %+v %v, want strike %v", g, c.size, bm, ok, c.ppem)
			}
		}
	}
	if _, ok := f.sbixBitmap(3, 20); ok {
		t.Error("glyph 3 has a bitmap")
	}
	c, err := NewCache([]*Font{f}, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []uint16{1, 2} {
		gl := c.Glyph(0, g, 40, 0)
		if !gl.Color || gl.W != 40 || gl.H != 40 || gl.Left != -4 || gl.Top != -34 {
			t.Fatalf("glyph %d %+v, want 40×40 color at (-4, -34)", g, gl)
		}
		px := c.mem.Slice(gl.Mask, 4*40*40)
		if got := px[4*(20*40+20) : 4*(20*40+21)]; !bytes.Equal(got, []byte{255, 0, 0, 255}) {
			t.Errorf("glyph %d pixel %v, want red", g, got)
		}
	}
	if gl := c.Glyph(0, 3, 40, 0); gl.Color {
		t.Errorf("glyph 3 %+v is in color", gl)
	}
}

// TestAppleColorEmoji draws emoji sequences from macOS's Apple Color Emoji,
// where it has it: each sequence, as HarfBuzz shapes it, one glyph or two
// in one cluster, and the glyph an sbix PNG drawn in color.
func TestAppleColorEmoji(t *testing.T) {
	b, err := mapFile("/System/Library/Fonts/Apple Color Emoji.ttc")
	if err != nil {
		t.Skip("no Apple Color Emoji:", err)
	}
	f, err := parseFace(b, 0, maxMapped, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		s string
		n int
	}{
		{"\U0001f600", 1}, {"\U0001f44d\U0001f3fd", 1}, {"\U0001f1eb\U0001f1f7", 1},
		{"\U0001f468‍\U0001f469‍\U0001f467‍\U0001f466", 1}, {"❤️‍\U0001f525", 1},
		{"1️⃣", 1}, {"\U0001f3f4\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f", 1},
		{"\U0001f3f3️‍\U0001f308", 1}, {"\U0001f937\U0001f3fd‍♀️", 1},
		{"\U0001f469‍❤️‍\U0001f48b‍\U0001f468", 2},
	} {
		gs := shapeIDs(t, f, c.s)
		if len(gs) != c.n {
			t.Errorf("%q: %v, want %d glyphs", c.s, gs, c.n)
			continue
		}
		for _, g := range gs {
			if _, ok := f.sbixBitmap(uint16(g[0]), 32); !ok || g[1] != 0 {
				t.Errorf("%q: glyph %v has no bitmap or is not in cluster 0", c.s, g)
			}
		}
	}
	c, err := NewCache(nil, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	k, err := c.addMapped(b, 0)
	if err != nil {
		t.Fatal(err)
	}
	if gl := c.Glyph(int(k), f.Index(0x1f600), 32, 0); !gl.Color || gl.W != 32 || gl.H != 32 || gl.Top != -32 {
		t.Errorf("glyph %+v", gl)
	}
}

// TestSystemEmoji maps the system's emoji font, where it has one, and
// draws a color glyph from it.
func TestSystemEmoji(t *testing.T) {
	c, err := NewCache(nil, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	k := c.Emoji()
	if k < 0 {
		t.Skip("no system emoji font")
	}
	f := c.Face(k)
	if !f.HasColor() {
		t.Fatal("the system's emoji font has no color glyphs")
	}
	if gl := c.Glyph(k, f.Index(0x1f600), 32, 0); !gl.Color || gl.W < 24 || gl.H < 24 {
		t.Errorf("glyph %+v", gl)
	}
}
