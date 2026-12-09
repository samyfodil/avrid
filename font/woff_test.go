package font

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"os"
	"testing"
)

// toWOFF packs TrueType file b as WOFF 1.0, compressing the tables that
// shrink.
func toWOFF(t testing.TB, b []byte) []byte {
	n := int(binary.BigEndian.Uint16(b[4:]))
	head := make([]byte, 44+20*n)
	copy(head, "wOFF")
	copy(head[4:], b[:4])
	binary.BigEndian.PutUint16(head[12:], uint16(n))
	var body []byte
	for i := range n {
		rec := b[12+16*i:]
		off, ln := binary.BigEndian.Uint32(rec[8:]), binary.BigEndian.Uint32(rec[12:])
		data := b[off : off+ln]
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if z.Len() < len(data) {
			data = z.Bytes()
		}
		e := head[44+20*i:]
		copy(e, rec[:4])
		binary.BigEndian.PutUint32(e[4:], uint32(len(head)+len(body)))
		binary.BigEndian.PutUint32(e[8:], uint32(len(data)))
		binary.BigEndian.PutUint32(e[12:], ln)
		binary.BigEndian.PutUint32(e[16:], binary.BigEndian.Uint32(rec[4:]))
		body = append(body, data...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	out := append(head, body...)
	binary.BigEndian.PutUint32(out[8:], uint32(len(out)))
	size := 12 + 16*n
	for i := range n {
		size += int(binary.BigEndian.Uint32(b[12+16*i+12:])+3) &^ 3
	}
	binary.BigEndian.PutUint32(out[16:], uint32(size))
	return out
}

func TestWOFF(t *testing.T) {
	ttf, err := os.ReadFile("../testdata/wpt/fonts/Ahem.ttf")
	if err != nil {
		t.Fatal(err)
	}
	woff := toWOFF(t, ttf)
	if len(woff) >= len(ttf) {
		t.Errorf("WOFF is %d bytes, the font %d: nothing was compressed", len(woff), len(ttf))
	}
	a, err := Parse(ttf)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse(woff)
	if err != nil {
		t.Fatal(err)
	}
	if a.UnitsPerEm != b.UnitsPerEm || a.Ascent != b.Ascent || a.XHeight != b.XHeight || a.numGlyphs != b.numGlyphs {
		t.Fatalf("metrics differ: %+v vs %+v", a, b)
	}
	c, err := NewCache([]*Font{a, b}, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range "Xpé0" {
		ga, gb := c.Glyph(0, a.Index(r), 20, 0), c.Glyph(1, b.Index(r), 20, 0)
		ma := c.mem.Slice(ga.Mask, uint32(ga.W)*uint32(ga.H))
		mb := c.mem.Slice(gb.Mask, uint32(gb.W)*uint32(gb.H))
		if ga.W != gb.W || ga.H != gb.H || !bytes.Equal(ma, mb) {
			t.Errorf("%q renders differently", r)
		}
	}
	for _, bad := range [][]byte{woff[:43], woff[:len(woff)/2], append(append([]byte{}, woff[:44]...), make([]byte, 20)...)} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("truncated WOFF of %d bytes parsed", len(bad))
		}
	}
	// Chrome refuses a file whose header gives another length.
	long := append(append([]byte{}, woff...), 0, 0, 0, 0)
	if _, err := Parse(long); err == nil {
		t.Error("WOFF longer than its header says parsed")
	}
}
