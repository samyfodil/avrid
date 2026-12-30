package pdf

import (
	"os"
	"testing"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
)

// cjkFonts gives the test cache Noto Sans CJK, regular and bold, as an
// embedder gives a page's, if the machine has them.
func cjkFonts(t testing.TB) bool { return addCJKFonts(t, fonts(t)) }

func addCJKFonts(t testing.TB, fc *font.Cache) bool {
	t.Helper()
	if fc.CJK(0) != 0 {
		return true
	}
	for i, name := range []string{"NotoSansCJK-Regular.ttc", "NotoSansCJK-Bold.ttc"} {
		b, err := os.ReadFile("/usr/share/fonts/opentype/noto/" + name)
		if err != nil {
			return false
		}
		k, err := fc.AddFace(b, 0)
		if err != nil {
			t.Fatal(err)
		}
		fc.SetCJK(i*font.CJKBold, int(k)+1)
	}
	return true
}

// TestCJKText checks the text of composite fonts the files do not embed,
// coded through predefined CMaps (Shift-JIS, GBK, UCS-2, Big5) and
// Identity CIDs of Adobe-Japan1, horizontal and vertical, against Chrome
// 143's select-all text of the same files; vertical lines in content
// order, where Chrome orders them right to left.
func TestCJKText(t *testing.T) {
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	for _, c := range []struct {
		file, text string
	}{
		{"cjk.pdf", "日本語のテキスト ABC\n中文测试 GBK\n한국어 텍스트\n繁體中文\nあいうえお漢字ABC\nゴシック体、漢字。"},
		{"cjkv.pdf", "縦書き、テキスト。\nあいう「漢字」ー\nあい う、\n文字間"},
	} {
		b, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		d, err := Open(b, Limits{})
		if err != nil {
			t.Fatal(err)
		}
		txt, err := d.Text(0, fonts(t), mem)
		if err != nil {
			t.Fatal(err)
		}
		if got := txt.String(); got != c.text {
			t.Errorf("%s: %q, want %q", c.file, got, c.text)
		}
	}
}

// TestCJKRender draws the same files against Chrome 143's renderings, in
// Noto Sans CJK as Chrome on Linux draws them.
func TestCJKRender(t *testing.T) {
	if !cjkFonts(t) {
		t.Skip("no Noto Sans CJK in /usr/share/fonts/opentype/noto")
	}
	for _, c := range []struct{ file, chrome string }{
		{"cjk.pdf", "chrome-cjk.png"},
		{"cjkv.pdf", "chrome-cjkv.png"},
	} {
		b, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		img := render(t, b, 0, 96.0/72)
		if out := os.Getenv("ZZ_OUT"); out != "" {
			writePNG(out+c.file+".png", img)
		}
		near, far := chromeDiff(t, img, c.chrome)
		t.Logf("%s: %.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", c.file, 100*near, 100*far)
		// Stretched to Chrome's whole-pixel page, as render does, cjk.pdf's
		// rows sit up to a third of a pixel off: 1.5% far.
		if near < 0.92 || far > 0.02 {
			t.Errorf("%s: %.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 92%% and at most 2%%", c.file, 100*near, 100*far)
		}
	}
}

// TestPredefinedCMaps checks codes through predefined CMaps against the
// CIDs Adobe's tables give them, and CIDs to Unicode.
func TestPredefinedCMaps(t *testing.T) {
	for _, c := range []struct {
		cmap  string
		code  []byte
		cid   uint32
		vert  bool
		chars rune
	}{
		{"90ms-RKSJ-H", []byte{0x82, 0xa0}, 843, false, 'あ'},
		{"90ms-RKSJ-H", []byte{0x41}, 264, false, 'A'},
		{"90ms-RKSJ-V", []byte{0x81, 0x41}, 7887, true, '、'},
		{"90ms-RKSJ-V", []byte{0x82, 0xa0}, 843, true, 'あ'},
		{"GBK-EUC-H", []byte{0xd6, 0xd0}, 0, false, '中'},
		{"UniGB-UCS2-H", []byte{0x4e, 0x2d}, 0, false, '中'},
		{"UniJIS-UTF16-H", []byte{0x30, 0x42}, 843, false, 'あ'},
		{"ETen-B5-H", []byte{0xa4, 0xa4}, 0, false, '中'},
		{"UniKS-UCS2-H", []byte{0xd5, 0x5c}, 0, false, '한'},
		{"KSCms-UHC-H", []byte{0xc7, 0xd1}, 0, false, '한'},
		{"H", []byte{0x24, 0x22}, 843, false, 'あ'},
	} {
		m := predefinedCMap(c.cmap)
		code, n := m.next(c.code)
		if n != len(c.code) {
			t.Errorf("%s: %x read as %d bytes", c.cmap, c.code, n)
		}
		cid := m.cid(code, n)
		if c.cid != 0 && cid != c.cid {
			t.Errorf("%s: %x is CID %d, want %d", c.cmap, c.code, cid, c.cid)
		}
		if m.vertical != c.vert {
			t.Errorf("%s: vertical %v", c.cmap, m.vertical)
		}
		if u := cidUnicode(m.cs, cid); u != c.chars {
			t.Errorf("%s: CID %d is %q, want %q", c.cmap, cid, u, c.chars)
		}
	}
	// Names PDFium has no table for read two-byte codes as CIDs.
	m := predefinedCMap("UniJIS-UTF8-H")
	if code, n := m.next([]byte{1, 2, 3}); n != 2 || m.cid(code, n) != 0x102 {
		t.Errorf("UniJIS-UTF8-H: %x of %d bytes", code, n)
	}
}

// FuzzCMap reads CMap programs and strings of codes through them and
// through predefined CMaps, which must not panic or hang.
func FuzzCMap(f *testing.F) {
	f.Add([]byte("/CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 2 >> def /WMode 1 def\n"+
		"2 begincodespacerange <00> <80> <8140> <9ffc> endcodespacerange\n1 begincidrange <8140> <817e> 633 endcidrange\n"+
		"1 begincidchar <41> 34 endcidchar\n1 beginbfrange <8140> <8142> [<3042> <30443046> <>] endbfrange"), []byte("\x81\x40A\x82\xa0\x00\xff"))
	names := []string{"90ms-RKSJ-V", "UniJIS-UCS2-H", "GBK-EUC-H", "ETen-B5-V", "KSCms-UHC-H", "EUC-H", "Identity-V", "UniCNS-UTF16-H", "x"}
	f.Fuzz(func(t *testing.T, prog, s []byte) {
		c := &cmap{}
		c.parse(prog, &Document{})
		c.index()
		cms := []*cmap{c}
		for _, n := range names {
			cms = append(cms, predefinedCMap(n))
		}
		var rs []rune
		for _, m := range cms {
			for i := 0; i < len(s); {
				code, n := m.next(s[i:])
				if n <= 0 {
					t.Fatalf("%x: no progress", s[i:])
				}
				i += n
				cid := m.cid(code, n)
				cidUnicode(m.cs, cid)
				rs, _ = m.unicode(rs[:0], code)
			}
		}
	})
}

// BenchmarkCMapFirstUse decodes what a Japanese document's first use of
// the tables decodes, once a process: Adobe-Japan1's CIDs to Unicode,
// UniJIS-UCS2-H and 90ms-RKSJ-H.
func BenchmarkCMapFirstUse(b *testing.B) {
	japan1, uni, rksj := findMember("Japan1"), findMember("UniJIS-UCS2-H"), findMember("90ms-RKSJ-H")
	b.ReportAllocs()
	for b.Loop() {
		u, _ := decodeCollection(japan1.data)
		if t, _ := decodeTable(uni.data, u); t == nil {
			b.Fatal("UniJIS-UCS2-H")
		}
		if t, _ := decodeTable(rksj.data, u); t == nil {
			b.Fatal("90ms-RKSJ-H")
		}
	}
}
