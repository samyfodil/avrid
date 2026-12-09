package font

import (
	"bytes"
	"os"
	"slices"
	"testing"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

// The WOFF2 fixtures were made with fontTools' woff2 compressor: Ahem and
// Go Regular with the glyf, loca and hmtx transforms, Go Mono with none.
func woff2Pairs(t testing.TB) [][2][]byte {
	ahem, err := os.ReadFile("../testdata/wpt/fonts/Ahem.ttf")
	if err != nil {
		t.Fatal(err)
	}
	var pairs [][2][]byte
	for _, p := range []struct {
		ttf  []byte
		file string
	}{{ahem, "Ahem.woff2"}, {goFont(t, "Regular"), "goregular.woff2"}, {goFont(t, "Mono"), "gomono-untransformed.woff2"}} {
		w, err := os.ReadFile("testdata/" + p.file)
		if err != nil {
			t.Fatal(err)
		}
		pairs = append(pairs, [2][]byte{p.ttf, w})
	}
	return pairs
}

func TestWOFF2(t *testing.T) {
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ar := pagemem.NewArena(m)
	for i, p := range woff2Pairs(t) {
		a, err := Parse(p[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := Parse(p[1])
		if err != nil {
			t.Fatalf("pair %d: %v", i, err)
		}
		if a.UnitsPerEm != b.UnitsPerEm || a.Ascent != b.Ascent || a.Descent != b.Descent || a.LineGap != b.LineGap ||
			a.XHeight != b.XHeight || a.CapHeight != b.CapHeight || a.AvgWidth != b.AvgWidth || a.MaxAdvance != b.MaxAdvance ||
			a.numGlyphs != b.numGlyphs || a.numHMetrics != b.numHMetrics || a.ascii != b.ascii {
			t.Fatalf("pair %d: metrics differ", i)
		}
		if !bytes.Equal(a.hmtx, b.hmtx) {
			t.Errorf("pair %d: hmtx differs", i)
		}
		for g := range uint16(a.numGlyphs) {
			da, db := a.glyphData(g), b.glyphData(g)
			if len(da) >= 10 != (len(db) >= 10) || len(da) >= 10 && !bytes.Equal(da[:10], db[:10]) {
				t.Fatalf("pair %d: glyph %d header differs", i, g)
			}
			ar.Reset()
			oa, ob := NewOutliner(ar), NewOutliner(ar)
			a.Outline(g, &oa)
			b.Outline(g, &ob)
			if !slices.Equal(oa.Segs.Slice(), ob.Segs.Slice()) {
				t.Fatalf("pair %d: glyph %d outline differs", i, g)
			}
		}
	}
}

func TestWOFF2Corrupt(t *testing.T) {
	w := woff2Pairs(t)[0][1]
	for _, n := range []int{47, 60, len(w) / 2, len(w) - 8} {
		if _, err := Parse(w[:n]); err == nil {
			t.Errorf("WOFF2 cut to %d bytes parsed", n)
		}
	}
	ttc := slices.Clone(w)
	copy(ttc[4:], "ttcf")
	if _, err := Parse(ttc); err == nil {
		t.Error("WOFF2 collection parsed")
	}
}

// FuzzUnGlyf fuzzes the glyf and hmtx reconstruction behind the Brotli
// stream, which mutations of whole WOFF2 files rarely get through.
func FuzzUnGlyf(f *testing.F) {
	for _, p := range woff2Pairs(f) {
		tabs, err := woff2Tables(p[1])
		if err != nil {
			f.Fatal(err)
		}
		var glyf, hmtx []byte
		for _, t := range tabs {
			switch {
			case t.tag == "glyf" && t.transformed:
				glyf = t.data
			case t.tag == "hmtx" && t.transformed:
				hmtx = t.data
			}
		}
		// Large seeds slow the fuzzer down far more than they add coverage.
		if glyf != nil && len(glyf) < 16<<10 {
			f.Add(glyf, hmtx, uint16(4))
		}
	}
	f.Fuzz(func(t *testing.T, glyf, hmtx []byte, numHMetrics uint16) {
		if len(glyf) < 8 {
			return
		}
		locaLen := (2 + 2*uint32(be.Uint16(glyf[6:])&1)) * (uint32(be.Uint16(glyf[4:])) + 1)
		g, loca, xMins, err := unGlyf(glyf, locaLen)
		if err != nil {
			return
		}
		if len(loca) != 4*(len(xMins)+1) || int(be.Uint32(loca[len(loca)-4:])) != len(g) {
			t.Fatalf("loca of %d bytes for %d glyphs, glyf of %d", len(loca), len(xMins), len(g))
		}
		unHmtx(hmtx, int(numHMetrics), xMins)
	})
}

// TestAddWebFontKeepsOnlyWhatItUnpacks checks that a web font added to a cache counts, and keeps, only
// the font it unpacks to, not its file as well, and that adding the same file again, from another
// buffer, gives the face it gave first. The font is kept in the cache's memory, outside the Go heap.
func TestAddWebFontKeepsOnlyWhatItUnpacks(t *testing.T) {
	w, err := os.ReadFile("testdata/goregular.woff2")
	if err != nil {
		t.Fatal(err)
	}
	unpacked, err := unWOFF2(w)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCache(nil, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	k, err := c.Add(w)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Face(int(k)).size; got != len(unpacked) {
		t.Fatalf("the face keeps %d bytes, want the %d it unpacked to", got, len(unpacked))
	}
	if m, d := c.mem.Bytes(), c.Face(int(k)).data; len(m) == 0 || uintptr(unsafe.Pointer(&d[0])) < uintptr(unsafe.Pointer(&m[0])) ||
		uintptr(unsafe.Pointer(&d[len(d)-1])) >= uintptr(unsafe.Pointer(&m[0]))+uintptr(len(m)) {
		t.Fatal("the face's font file is not in the cache's memory")
	}
	if c.kept != len(unpacked) {
		t.Fatalf("the cache counts %d bytes kept, want %d", c.kept, len(unpacked))
	}
	again, err := c.Add(append([]byte(nil), w...))
	if err != nil || again != k {
		t.Fatalf("adding the file again gave face %d (%v), want %d", again, err, k)
	}
}
