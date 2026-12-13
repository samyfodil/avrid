package font

import (
	"encoding/binary"
	"math"
	"testing"
	"unicode/utf16"
)

// colrFont is a font a browser's sanitizer accepts, 1000 units per em,
// with 'A' a COLR glyph of two layers: 'B', a circle in opaque orange,
// over which 'C', a triangle in translucent blue. page/testdata/emoji/
// colr.html has this font as a data URL.
func colrFont() []byte {
	u16 := func(b []byte, v ...int) []byte {
		for _, x := range v {
			b = binary.BigEndian.AppendUint16(b, uint16(x))
		}
		return b
	}
	u32 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }
	// simple is a glyph of one contour of points, on curve where on is.
	simple := func(pts [][2]int, on []bool) []byte {
		x0, y0, x1, y1 := math.MaxInt, math.MaxInt, math.MinInt, math.MinInt
		for _, p := range pts {
			x0, y0, x1, y1 = min(x0, p[0]), min(y0, p[1]), max(x1, p[0]), max(y1, p[1])
		}
		g := u16(nil, 1, x0, y0, x1, y1, len(pts)-1, 0)
		for _, o := range on {
			if o {
				g = append(g, 1)
			} else {
				g = append(g, 0)
			}
		}
		px, py := 0, 0
		for _, p := range pts {
			g, px = u16(g, p[0]-px), p[0]
		}
		for _, p := range pts {
			g, py = u16(g, p[1]-py), p[1]
		}
		if len(g)%2 == 1 {
			g = append(g, 0)
		}
		return g
	}
	var circle [][2]int
	var off []bool
	for i := range 8 {
		a := float64(i) * math.Pi / 4
		r := 330 / math.Cos(math.Pi/8)
		circle = append(circle, [2]int{500 + int(math.Round(r*math.Cos(a))), 350 + int(math.Round(r*math.Sin(a)))})
		off = append(off, false)
	}
	glyphs := [][]byte{
		nil,
		simple([][2]int{{100, 0}, {100, 700}, {900, 700}, {900, 0}}, []bool{true, true, true, true}),
		simple(circle, off),
		simple([][2]int{{150, 50}, {500, 760}, {870, 120}}, []bool{true, true, true}),
	}
	n := len(glyphs)
	var hmtx, loca, glyf []byte
	for _, g := range glyphs {
		lsb := 0
		if len(g) > 2 {
			lsb = int(int16(binary.BigEndian.Uint16(g[2:])))
		}
		hmtx = u16(hmtx, 1000, lsb)
		loca = u32(loca, len(glyf))
		glyf = append(glyf, g...)
	}
	loca = u32(loca, len(glyf))

	head := u32(u32(u32(u32(nil, 0x10000), 0x10000), 0), 0x5f0f3cf5)
	head = u16(head, 0b1011, 1000)
	head = append(head, make([]byte, 16)...)
	head = u16(head, 0, -100, 1000, 800, 0, 8, 2, 1, 0)
	hhea := u16(u32(nil, 0x10000), 800, -200, 0, 1000, 0, 0, 1000, 1, 0, 0, 0, 0, 0, 0, 0, n)
	maxp := u16(u32(nil, 0x10000), n, 8, 1, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0)
	os2 := u16(nil, 4, 1000, 400, 5, 0, 650, 700, 0, 140, 650, 700, 0, 480, 50, 250)
	os2 = u16(os2, 0)
	os2 = append(os2, make([]byte, 26)...)
	os2 = append(os2, "none"...)
	os2 = u16(os2, 0x40, 'A', 'C', 800, -200, 0, 800, 200)
	os2 = append(os2, make([]byte, 8)...)
	os2 = u16(os2, 500, 700, 0, ' ', 0)
	post := u16(u32(u32(nil, 0x30000), 0), -100, 50)
	post = append(post, make([]byte, 20)...)
	cmap := u16(nil, 0, 1, 3, 1)
	cmap = u32(cmap, 12)
	cmap = u16(cmap, 4, 32, 0, 4, 4, 1, 0, 'C', 0xffff, 0, 'A', 0xffff, 1-'A', 1, 0, 0)
	var strs []byte
	var recs []byte
	for _, nm := range []struct {
		id int
		s  string
	}{{1, "ColrTest"}, {2, "Regular"}, {4, "ColrTest"}, {6, "ColrTest"}} {
		var b []byte
		for _, c := range utf16.Encode([]rune(nm.s)) {
			b = u16(b, int(c))
		}
		recs = u16(recs, 3, 1, 0x409, nm.id, len(b), len(strs))
		strs = append(strs, b...)
	}
	name := append(u16(nil, 0, 4, 6+len(recs)), recs...)
	name = append(name, strs...)
	colr := u16(nil, 0, 1)
	colr = u32(colr, 14)
	colr = u32(colr, 20)
	colr = u16(colr, 2, 1, 0, 2, 2, 0, 3, 1)
	cpal := u16(nil, 0, 2, 1, 2)
	cpal = u32(cpal, 14)
	cpal = u16(cpal, 0)
	cpal = append(cpal, 0x20, 0x8c, 0xf0, 0xff, 0xd0, 0x40, 0x10, 0x99)
	return assemble(map[string][]byte{"head": head, "hhea": hhea, "maxp": maxp, "OS/2": os2, "hmtx": hmtx,
		"loca": loca, "glyf": glyf, "cmap": cmap, "name": name, "post": post, "COLR": colr, "CPAL": cpal})
}

// TestCOLRv0 draws colrFont's 'A' and checks its layers' colors: orange
// where only the circle is, blue over orange where the triangle covers
// it, and nothing outside both.
func TestCOLRv0(t *testing.T) {
	f, err := Parse(colrFont())
	if err != nil {
		t.Fatal(err)
	}
	if !f.HasColor() {
		t.Fatal("no color table")
	}
	if got := f.colrLayers(1); len(got) != 8 {
		t.Fatalf("layers %x", got)
	}
	c, err := NewCache([]*Font{f}, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	gl := c.ByKey(Key(0, 1, 100, 0))
	if !gl.Color || gl.W == 0 {
		t.Fatalf("glyph %+v", gl)
	}
	px := c.mem.Slice(gl.Mask, uint32(4*int(gl.W)*int(gl.H)))
	at := func(x, y int) [4]byte {
		i := 4 * ((y-int(gl.Top))*int(gl.W) + x - int(gl.Left))
		return [4]byte(px[i : i+4])
	}
	for _, c := range []struct {
		x, y int
		want [4]byte
	}{
		{20, -35, [4]byte{0xf0, 0x8c, 0x20, 0xff}},
		{50, -40, [4]byte{0x0a + 0xf0*0x66/0xff, 0x26 + 0x8c*0x66/0xff, 0x7d + 0x20*0x66/0xff, 0xff}},
		{int(gl.Left), int(gl.Top), [4]byte{}},
	} {
		got := at(c.x, c.y)
		for i := range got {
			if d := int(got[i]) - int(c.want[i]); d < -2 || d > 2 {
				t.Errorf("(%d, %d): %v, want %v", c.x, c.y, got, c.want)
				break
			}
		}
	}
}
