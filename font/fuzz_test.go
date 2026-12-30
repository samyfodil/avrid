package font

import (
	"bytes"
	"compress/gzip"
	"image/color"
	"io"
	"os"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func goFont(t testing.TB, name string) []byte {
	z, err := os.ReadFile("testdata/gofont/Go-" + name + ".ttf.gz")
	if err != nil {
		t.Fatal(err)
	}
	r, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func FuzzParse(f *testing.F) {
	for _, name := range []string{"Regular", "Bold", "Italic", "Bold-Italic", "Mono", "Mono-Bold", "Mono-Italic", "Mono-Bold-Italic"} {
		f.Add(goFont(f, name))
	}
	f.Add(buildFont([][]byte{nil, squareGlyph(), compositeOf(1, 3), compositeOf(3, 2)}))
	f.Add(testCFFFont(false))
	f.Add(testCFFFont(true))
	f.Add(buildTTC(testCFFFont(true), testCFFFont(false)))
	f.Add(buildBitmapFont(f, 3, 5, color.NRGBA{10, 200, 30, 200}, 16, 109))
	f.Add(sbixFont(f))
	f.Add(morxFont(ligatureAB(), contextualAB(), morxSub{4, 1, be16(nil, 2, 6, 2, 6, 0, 6, 3, 2, 1, 0xffff, 0xffff, 0)}))
	if b, err := os.ReadFile("testdata/cff2var.otf"); err == nil {
		f.Add(b)
	}
	for _, name := range []string{"noto-r", "dejavu-r", "serif-b", "arabic-r"} {
		z, err := data.ReadFile("data/" + name + ".ttf.gz")
		if err != nil {
			f.Fatal(err)
		}
		r, err := gzip.NewReader(bytes.NewReader(z))
		if err != nil {
			f.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	if ahem, err := os.ReadFile("../testdata/wpt/fonts/Ahem.ttf"); err == nil {
		f.Add(ahem)
		f.Add(toWOFF(f, ahem))
	}
	for _, name := range []string{"Ahem.woff2", "goregular.woff2", "../../page/testdata/emoji/colr1.ttf", "../../page/testdata/emoji/colr1v.ttf"} {
		if b, err := os.ReadFile("testdata/" + name); err == nil {
			f.Add(b)
		}
	}
	c, err := NewCache(nil, 256<<20)
	if err != nil {
		f.Fatal(err)
	}
	m, err := pagemem.New(1 << 26)
	if err != nil {
		f.Fatal(err)
	}
	a := pagemem.NewArena(m)
	texts := [][]byte{[]byte("office AV T.\u0301 x\u0308\u0323 fi"), []byte("اللّٰه لا بـبَّ ١٢"),
		[]byte("שּׁ בְּ"), []byte("é‍‌A͏b️"), []byte("AABCAB")}
	f.Fuzz(func(t *testing.T, b []byte) {
		fn, err := Parse(b)
		if err != nil {
			return
		}
		var gs []uint16
		for _, r := range []rune{-1, 0, ' ', 'A', 'g', 0x7f, 0xe9, 0x20ac, 0xfffe, 0xffff, 0x1f600, 0x10ffff, 0x7fffffff} {
			gs = append(gs, fn.Index(r))
		}
		gs = append(gs, 1, 2, 3, uint16(fn.numGlyphs-1), uint16(fn.numGlyphs), 0xffff)
		for i, g := range gs {
			fn.Advance(g)
			fn.Kern(g, gs[(i+1)%len(gs)])
			fn.VerticalGlyph(g)
		}
		a.Reset()
		sh := NewShaper(a)
		for i, text := range texts {
			sh.Shape(fn, text, 0, len(text), ShapeOptions{Scale: 0.01, RTL: i == 1 || i == 2, Round: i == 3})
			sh.Shape(fn, text, 0, len(text), ShapeOptions{Scale: 1, NoLiga: true, NoKern: true})
		}
		c.faces[0], c.n = fn, max(c.n, 1)
		c.m = map[uint64]Glyph{}
		c.cm, c.uses = nil, nil
		c.arena.Reset()
		fn.ThemedPalette(true)
		pal := c.Palette(0, fn.Palettes()-1, []PaletteOverride{{0, [4]uint8{200, 10, 30, 128}}, {0xffff, [4]uint8{1, 2, 3, 4}}})
		for _, g := range gs[2:9] {
			for _, size := range []float32{16, 300} {
				gl := c.ByKey(Blurred(Key(0, g, size, 1), 3))
				if gl.W > 0 {
					c.mem.Slice(gl.Mask, uint32(gl.W)*uint32(gl.H))
				}
				c.ByKey(Synthetic(LCD(Key(0, g, size, 2)), SynthBold|SynthItalic))
				c.ByKeyColor(Key(0, g, size, 3), 0x80203040, pal)
			}
		}
	})
}

func FuzzShape(f *testing.F) {
	f.Add([]byte("office AV fi"), uint8(0))
	f.Add([]byte("اللّٰه لا بـبَّ"), uint8(1))
	f.Add([]byte("שָּׁ ẹ́‍"), uint8(2))
	faces, err := Builtin()
	if err != nil {
		f.Fatal(err)
	}
	m, err := pagemem.New(1 << 26)
	if err != nil {
		f.Fatal(err)
	}
	a := pagemem.NewArena(m)
	f.Fuzz(func(t *testing.T, text []byte, opt uint8) {
		a.Reset()
		sh := NewShaper(a)
		fn := faces[int(opt>>3)%len(faces)]
		o := ShapeOptions{Scale: 1, RTL: opt&1 != 0, NoLiga: opt&2 != 0, Round: opt&4 != 0}
		for _, g := range sh.Shape(fn, text, 0, len(text), o) {
			if g.Cluster < 0 || int(g.Cluster) >= len(text) {
				t.Fatalf("cluster %d out of %d bytes", g.Cluster, len(text))
			}
		}
	})
}
