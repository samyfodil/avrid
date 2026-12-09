package style

import (
	"slices"
	"testing"
	"unicode"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

func TestWebFamilies(t *testing.T) {
	s := styledWith(t, `<!doctype html><style>
#a { font-family: Ahem, serif } #b { font-family: serif, Ahem } #c { font-family: "Open Sans", monospace }
#d { font-family: open   sans } #e { font: italic bold 10px nope, "ahem" } #g { font-family: monospace }
</style><div id=a><i id=f></i></div><p id=b></p><p id=c></p><p id=d></p><p id=e></p><p id=g></p>`,
		[]Family{{Name: []byte("ahem")}, {Name: []byte("open sans")}})
	for _, c := range []struct {
		id   string
		face uint8
	}{
		{"a", 1 << FamilyShift}, {"b", 0}, {"c", 2 << FamilyShift}, {"d", 2 << FamilyShift},
		{"e", 1<<FamilyShift | bold | italic}, {"f", 1<<FamilyShift | italic}, {"g", mono},
	} {
		if f := s(c.id).Face; f != c.face {
			t.Errorf("#%s: face %#x, want %#x", c.id, f, c.face)
		}
	}
}

func TestFamilyList(t *testing.T) {
	s := styledWith(t, `<!doctype html><style>
#a { font-family: A, B, C, serif } #b { font-family: A, sans-serif, B } #c { font-family: Arial, A }
#d { font-family: A, B, Arial } #e { font-family: Courier New, A } #f { font-family: A, A, B }
</style><p id=a></p><p id=b></p><p id=c></p><p id=d></p><p id=e></p><p id=f><i id=g></i></p>`,
		[]Family{{Name: []byte("a")}, {Name: []byte("b")}, {Name: []byte("c")}})
	for _, c := range []struct {
		id   string
		face uint8
		more [2]uint8
		gen  uint8
	}{
		{"a", 1 << FamilyShift, [2]uint8{2, 3}, GenSerif},
		{"b", 1 << FamilyShift, [2]uint8{}, GenSans},
		{"c", 0, [2]uint8{}, GenSans},
		{"d", 1 << FamilyShift, [2]uint8{2, 0}, GenSans},
		{"e", mono, [2]uint8{}, GenMono},
		{"f", 1 << FamilyShift, [2]uint8{2, 0}, GenSerif},
		{"g", 1<<FamilyShift | italic, [2]uint8{2, 0}, GenSerif},
	} {
		if st := s(c.id); st.Face != c.face || st.MoreFaces != c.more || st.Gen != c.gen {
			t.Errorf("#%s: face %#x more %v gen %d, want %#x %v %d", c.id, st.Face, st.MoreFaces, st.Gen, c.face, c.more, c.gen)
		}
	}
}

func TestReadFontFace(t *testing.T) {
	m, err := pagemem.New(16 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	sh := css.NewSheet(pagemem.NewArena(m), css.Media{Width: 800, Height: 600}, Props)
	sh.Add([]byte(`
@font-face { font-family: My Font; src: local(x), url(a.woff2) format("woff2"), url("b.ttf") format(truetype), url(c.otf), url(d.woff) format("woff") tech(variations); font-weight: 300 bold; font-style: oblique 10deg }
@font-face { font-family: x; font-weight: heavy; src: url(d.ttf) }
@font-face { src: url(e.ttf) }
@media print { @font-face { font-family: p; src: url(p.ttf) } }
@font-face { font-family: y; src: url(y.ttf); font-style: italic }
@font-face { font-family: z; font-weight: auto; src: url(z.ttf); unicode-range: U+41 }`), "")
	if n := sh.Fonts.Len(); n != 4 {
		t.Fatalf("%d rules, want 4", n)
	}
	ff, ok := ReadFontFace(sh, sh.Fonts.At(0))
	if !ok || string(ff.Family) != "My Font" || ff.WeightLo != 300 || ff.WeightHi != 700 || ff.WeightAuto || !ff.Italic {
		t.Errorf("descriptors: %q %v-%v auto %v italic %v ok %v", ff.Family, ff.WeightLo, ff.WeightHi, ff.WeightAuto, ff.Italic, ok)
	}
	for i, italic := range []bool{true, false} {
		ff, ok := ReadFontFace(sh, sh.Fonts.At(2+i))
		if !ok || !ff.WeightAuto || ff.WeightLo != 400 || ff.WeightHi != 400 || ff.Italic != italic || italic == (ff.Ranges != nil) {
			t.Errorf("rule %d: weight %v-%v auto %v italic %v ranges %v ok %v", 2+i, ff.WeightLo, ff.WeightHi, ff.WeightAuto, ff.Italic, ff.Ranges, ok)
		}
	}
	var urls []string
	for u := range FontSources(sh, sh.Fonts.At(0)) {
		urls = append(urls, string(u))
	}
	if !slices.Equal(urls, []string{"a.woff2", "b.ttf", "c.otf", "d.woff"}) {
		t.Errorf("sources %q", urls)
	}
	if _, ok := ReadFontFace(sh, sh.Fonts.At(1)); ok {
		t.Errorf("invalid font-weight accepted")
	}
}

func TestUnicodeRange(t *testing.T) {
	m, err := pagemem.New(16 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	cases := []struct {
		v    string
		want []rune
	}{
		{"U+0041-005A", []rune{0x41, 0x5a}},
		{"u+1E00-1E9F, U+1EF2-1EFF", []rune{0x1e00, 0x1e9f, 0x1ef2, 0x1eff}},
		{"U+4??", []rune{0x400, 0x4ff}},
		{"U+A5, u+0-7F", []rune{0xa5, 0xa5, 0, 0x7f}},
		{"U+0025-00FF", []rune{0x25, 0xff}},
		{"U+1e3", []rune{0x1e3, 0x1e3}},
		{"U+??????", []rune{0, unicode.MaxRune}},
		{"U+0-10FFFFF", nil},
		{"U+5-3", nil},
		{"U+4?5", nil},
		{"U + 41", nil},
	}
	sh := css.NewSheet(pagemem.NewArena(m), css.Media{Width: 800, Height: 600}, Props)
	var src []byte
	for _, c := range cases {
		src = append(src, "@font-face { font-family: f; src: url(f.ttf); unicode-range: "+c.v+" }\n"...)
	}
	sh.Add(src, "")
	for i, c := range cases {
		ff, ok := ReadFontFace(sh, sh.Fonts.At(i))
		if !ok || !slices.Equal(ff.Ranges, c.want) {
			t.Errorf("%s: %x, want %x", c.v, ff.Ranges, c.want)
		}
	}
}
