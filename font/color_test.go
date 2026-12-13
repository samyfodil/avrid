package font

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
)

// buildBitmapFont is a font with no outlines whose glyph 1, for 'A', is a
// w×h PNG of c in each of strikes ppems, bearings (1, h-1) and advance
// w+2 strike pixels, as CBLC index subtable format 1 and CBDT image format
// 17 have them.
func buildBitmapFont(t testing.TB, w, h int, c color.NRGBA, ppems ...int) []byte {
	u8 := func(b []byte, v int) []byte { return append(b, byte(v)) }
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var p bytes.Buffer
	if err := png.Encode(&p, m); err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 54)
	binary.BigEndian.PutUint16(head[18:], 2048)
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint16(hhea[4:], 1900)
	binary.BigEndian.PutUint16(hhea[6:], uint16(0x10000-500))
	binary.BigEndian.PutUint16(hhea[34:], 2)
	cmap := u32(u16(u16(u16(u16(nil, 0), 1), 3), 1), 12)
	for _, v := range []int{4, 32, 0, 4, 0, 0, 0, 'A', 0xffff, 0, 'A', 0xffff, 1 - 'A', 1, 0, 0} {
		cmap = u16(cmap, v)
	}
	img := 9 + p.Len()
	cbdt := u32(nil, 0x30000)
	cblc := u32(u32(nil, 0x30000), len(ppems))
	for i, ppem := range ppems {
		cbdt = u32(u8(u8(u8(u8(u8(cbdt, h), w), 1), h-1), w+2), p.Len())
		cbdt = append(cbdt, p.Bytes()...)
		cblc = u32(u32(u32(u32(cblc, 8+48*len(ppems)+24*i), 24), 1), 0)
		cblc = append(cblc, make([]byte, 24)...)
		cblc = u8(u8(u8(u8(u16(u16(cblc, 1), 1), ppem), ppem), 32), 1)
	}
	for i := range ppems {
		cblc = u32(u16(u16(cblc, 1), 1), 8)
		cblc = u32(u32(u32(u16(u16(cblc, 1), 17), 4+i*img), 0), img)
	}
	return assemble(map[string][]byte{"head": head, "hhea": hhea, "maxp": u16(u32(nil, 0x5000), 2),
		"hmtx": u16(u16(u16(u16(nil, 1024), 0), 2550), 0), "cmap": cmap, "CBLC": cblc, "CBDT": cbdt})
}

func TestColorBitmap(t *testing.T) {
	f, err := Parse(buildBitmapFont(t, 4, 4, color.NRGBA{255, 0, 0, 128}, 20, 8))
	if err != nil {
		t.Fatal(err)
	}
	g := f.Index('A')
	if !f.HasColor() || g != 1 {
		t.Fatalf("HasColor %v, glyph %d", f.HasColor(), g)
	}
	// Fontations draws from the smallest strike not smaller than the size,
	// else the largest.
	for _, c := range []struct{ size, ppem float32 }{{4, 8}, {8, 8}, {9, 20}, {20, 20}, {64, 20}} {
		bm, ok := f.bitmap(g, c.size)
		if !ok || bm.ppem != c.ppem || bm.bx != 1 || bm.by != 3 || bm.adv != 6 {
			t.Errorf("at %v: %+v %v, want strike %v", c.size, bm, ok, c.ppem)
		}
	}
	if adv := f.GlyphAdvance(g, 40.0/2048, false); adv != 12 {
		t.Errorf("advance at 40px %v, want the bitmap's, 6 × 40/20", adv)
	}
	c, err := NewCache([]*Font{f}, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	gl := c.Glyph(0, g, 40, 0)
	if !gl.Color || gl.W != 8 || gl.H != 8 || gl.Left != 2 || gl.Top != -6 {
		t.Fatalf("glyph %+v, want 8×8 color at (2, -6)", gl)
	}
	px := c.mem.Slice(gl.Mask, 4*8*8)
	if got := px[4*(3*8+3) : 4*(3*8+4)]; !bytes.Equal(got, []byte{128, 0, 0, 128}) {
		t.Errorf("pixel %v, want premultiplied half red", got)
	}
	if gl := c.Glyph(0, 0, 40, 0); gl.Color || gl.W != 0 {
		t.Errorf("glyph 0 %+v, want none", gl)
	}
	if b := c.ByKey(Blurred(Key(0, g, 40, 0), 2)); b.Color || b.W <= gl.W {
		t.Errorf("blurred %+v, want a coverage mask", b)
	}
}

// TestNotoColorEmoji checks the metrics and size of an emoji of the
// system's Noto Color Emoji, its one strike of 109 pixels per em scaled
// as Chrome scales it: 16px text advances by 136 × 16/109 px.
func TestNotoColorEmoji(t *testing.T) {
	b, err := os.ReadFile("/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf")
	if err != nil {
		t.Skip("no Noto Color Emoji:", err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	g := f.Index(0x1f60a)
	bm, ok := f.bitmap(g, 16)
	if !ok || bm.ppem != 109 || bm.bx != 0 || bm.by != 101 || bm.adv != 136 {
		t.Fatalf("bitmap %+v %v", bm, ok)
	}
	if adv := f.GlyphAdvance(g, 16/f.UnitsPerEm, false); adv != float32(136)*(float32(16)/109) {
		t.Errorf("advance %v", adv)
	}
	c, err := NewCache([]*Font{f}, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	for sub, w := range []int16{20, 21, 21, 21} {
		if gl := c.Glyph(0, g, 16, sub); !gl.Color || gl.W != w || gl.H != 19 || gl.Left != 0 || gl.Top != -15 {
			t.Errorf("step %d: %+v", sub, gl)
		}
	}
}
