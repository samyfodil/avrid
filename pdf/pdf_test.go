package pdf

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"os"
	"testing"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
)

var testFonts *font.Cache

func fonts(t testing.TB) *font.Cache {
	if testFonts == nil {
		fc, err := font.NewBuiltinCache(64 << 20)
		if err != nil {
			t.Fatal(err)
		}
		testFonts = fc
	}
	return testFonts
}

// render draws page i of file at scale into an image.
func render(t testing.TB, file []byte, i int, scale float64) *image.RGBA {
	t.Helper()
	d, err := Open(file, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	pw, ph := d.PageSize(i)
	// Chrome's viewer sizes a page in whole pixels, rounded down.
	w, h := int(pw*scale), int(ph*scale)
	mem, err := pagemem.New(256 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	s := canvas.NewSurface(mem, w, h)
	// The page is stretched to that size, as FPDF_RenderPageBitmap fits it.
	if err := d.RenderView(i, s, fonts(t), mem, View{Scale: scale, W: w, H: h}); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	pix := s.Pix()
	for y := range h {
		copy(img.Pix[y*img.Stride:][:4*w], pix[y*s.Stride():])
	}
	return img
}

func TestHello(t *testing.T) {
	b, err := os.ReadFile("testdata/hello.pdf")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if n := d.NumPages(); n != 1 {
		t.Fatalf("%d pages, want 1", n)
	}
	if w, h := d.PageSize(0); w != 200 || h != 100 {
		t.Fatalf("page %vx%v, want 200x100", w, h)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"hello.png", img)
	}
	dark := 0
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			if img.Pix[y*img.Stride+4*x] < 128 {
				dark++
			}
		}
	}
	if dark < 200 {
		t.Errorf("%d dark pixels, want the word drawn", dark)
	}
}

// TestSample draws a page of text in two embedded TrueType fonts, a
// dashed curve, a translucent disc and a JPEG, as cairo writes them
// (pdf-notes/tools/mksample.py).
func TestSample(t *testing.T) {
	b, err := os.ReadFile("testdata/sample.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"sample.png", img)
	}
}

func writePNG(name string, img image.Image) {
	f, err := os.Create(name)
	if err != nil {
		return
	}
	png.Encode(f, img)
	f.Close()
}

// TestStructure reads hello.pdf's page from files whose structure
// differs: its dictionaries in an object stream behind a cross-reference
// stream with a predictor, junk before its header, and cross references
// that are wrong or gone, which the file's objects are found without, as
// PDFium's parser rebuilds them. Each draws as hello.pdf does.
func TestStructure(t *testing.T) {
	hello, err := os.ReadFile("testdata/hello.pdf")
	if err != nil {
		t.Fatal(err)
	}
	objstm, err := os.ReadFile("testdata/objstm.pdf")
	if err != nil {
		t.Fatal(err)
	}
	want := render(t, hello, 0, 1)
	x := bytes.Index(hello, []byte("xref"))
	for name, b := range map[string][]byte{
		"objstm":      objstm,
		"junk":        append([]byte("junk before the header\n"), hello...),
		"no xref":     hello[:x],
		"bad offsets": bytes.Replace(hello, []byte("0000000009 00000 n"), []byte("0000000300 00000 n"), 1),
		"bad startxref": bytes.Replace(hello, []byte("startxref\n"+string(hello[bytes.LastIndex(hello, []byte("startxref"))+10:])),
			[]byte("startxref\n12\n%%EOF\n"), 1),
	} {
		got := render(t, b, 0, 1)
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("%s: the page differs from hello.pdf's", name)
		}
	}
}

// TestEncrypted draws hello.pdf's page from a file Ghostscript encrypted
// with RC4 and an owner password, its user password empty, whose font
// program and content stream are encrypted: the word is drawn, in the
// CFF subset Ghostscript embeds.
func TestEncrypted(t *testing.T) {
	b, err := os.ReadFile("testdata/encrypted.pdf")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if d.crypt == nil {
		t.Fatal("the file is not read as encrypted")
	}
	img := render(t, b, 0, 1)
	dark := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] < 128 {
			dark++
		}
	}
	if dark < 100 {
		t.Errorf("%d dark pixels, want the word drawn", dark)
	}
}

// TestShadings draws the sh operator with axial, radial, function-based,
// free-form and lattice triangle mesh and Coons patch shadings, and
// shading and tiling patterns (colored, and uncolored in an RGB color)
// filling paths and text, against Chrome 143's viewer.
func TestShadings(t *testing.T) {
	b, err := os.ReadFile("testdata/shade.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"shade.pdf.png", img)
	}
	near, far := chromeDiff(t, img, "chrome-shade.png")
	t.Logf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", 100*near, 100*far)
	if near < 0.94 || far > 0.02 {
		t.Errorf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 94%% and at most 2%%", 100*near, 100*far)
	}
}

// TestAnnotations draws annotations' normal appearances over the page:
// a square, a checkbox in the state /AS picks, a text field, a stamp whose
// turned form is fitted to its rectangle; a hidden and a popup annotation
// are not drawn. Checked against Chrome 143's viewer.
func TestAnnotations(t *testing.T) {
	b, err := os.ReadFile("testdata/annot.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"annot.pdf.png", img)
	}
	near, far := chromeDiff(t, img, "chrome-annot.png")
	t.Logf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", 100*near, 100*far)
	if near < 0.97 || far > 0.01 {
		t.Errorf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 97%% and at most 1%%", 100*near, 100*far)
	}
}

// TestMarkupAppearances draws markup annotations that have no appearance
// stream as PDFium makes them: squares and circles with interior colors,
// dashes and opacity, highlights multiplied, underlines, squiggles, strike
// outs, ink, a note icon and free text in a fixed and a fitted size.
func TestMarkupAppearances(t *testing.T) {
	b, err := os.ReadFile("testdata/annotgen.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"annotgen.pdf.png", img)
	}
	near, far := chromeDiff(t, img, "chrome-annotgen.png")
	t.Logf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", 100*near, 100*far)
	if near < 0.97 || far > 0.004 {
		t.Errorf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 97%% and at most 0.4%%", 100*near, 100*far)
	}
}

// TestFieldAppearances draws form fields that have no appearance stream
// as Chrome's form filler makes them: text fields on one line, wrapped,
// in comb cells, hidden and turned; check boxes and radio buttons in
// each style; a combo box, a list box and a push button; and no field
// for a widget without a name.
func TestFieldAppearances(t *testing.T) {
	b, err := os.ReadFile("testdata/formgen.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"formgen.pdf.png", img)
	}
	near, far := chromeDiff(t, img, "chrome-formgen.png")
	t.Logf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", 100*near, 100*far)
	if near < 0.96 || far > 0.003 {
		t.Errorf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 96%% and at most 0.3%%", 100*near, 100*far)
	}
}

// TestText reads pages' text: from glyph names (built-in, custom and
// Differences encodings, Greek and the Symbol font's), from ToUnicode
// CMaps (bfchar, bfrange with array, ligature and surrogate targets)
// over an embedded encoding CMap of one- and two-byte codes, and none
// for an Identity font that names none; with each character's box.
func TestText(t *testing.T) {
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	for _, c := range []struct {
		file, text string
		chars      int
	}{
		{"hello.pdf", "Hello", 5},
		{"t1.pdf", "Hamburgefonstiv fiÁ\nHamburgefonstiv fiÁ\nαβγδ ∑", 42},
		{"type1c.pdf", "Hamburgefonstiv fi\nÉlŁve Quick 123\nαβγδπ∞√", 40},
		{"cmap.pdf", "HamXfi\U0001d400burg\nαβγδ ∑", 16},
		// Its CIDs have no characters: PDFium gives the codes.
		{"cidcff.pdf", "v\x7f\u0091\u0082ym\u008b\u0085\u0088jgps\u008e|", 15},
		// Chrome's has no line of U+E000 (a gap).
		{"lo.pdf", "日本語のテキスト 漢字\nNimbus Sans OTF text\n∑√\n\ue000\nDejaVu TrueType", 49},
		{"multi.pdf", "Page 1 of five\nThe quick brown fox jumps over the lazy dog 1.1\nquick brown fox jumps over the lazy dog while 1.2\nbrown fox jumps over the lazy dog while five 1.3\nfox jumps over the lazy dog while five boxing 1.4\njumps over the lazy dog while five boxing wizards 1.5\nover the lazy dog while five boxing wizards jump 1.6\nthe lazy dog while five boxing wizards jump quickly 1.7\nlazy dog while five boxing wizards jump quickly The 1.8\ndog while five boxing wizards jump quickly The quick 1.9\nwhile five boxing wizards jump quickly The quick brown 1.10\nfive boxing wizards jump quickly The quick brown fox 1.11\nboxing wizards jump quickly The quick brown fox jumps 1.12\nwizards jump quickly The quick brown fox jumps over 1.13\njump quickly The quick brown fox jumps over the 1.14\nquickly The quick brown fox jumps over the lazy 1.15\nThe quick brown fox jumps over the lazy dog 1.16\nquick brown fox jumps over the lazy dog while 1.17\nbrown fox jumps over the lazy dog while five 1.18\nfox jumps over the lazy dog while five boxing 1.19\njumps over the lazy dog while five boxing wizards 1.20\nA link to example.com\nA link to page three", 0},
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
		if got := txt.String(); got != c.text || c.chars > 0 && len(txt.Chars) != c.chars {
			t.Errorf("%s: %q in %d characters, want %q in %d", c.file, got, len(txt.Chars), c.text, c.chars)
		}
	}
	// hello.pdf's H: Helvetica 24 at (20, 40) on a page 100 high, its
	// box from the descriptor-less face's descent to its ascent.
	b, err := os.ReadFile("testdata/hello.pdf")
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
	h := txt.Chars[0]
	if h.X0 != 20 || math.Abs(float64(h.X1)-(20+0.722*24)) > 0.2 || h.Y1 < 60 || h.Y1 > 66 || h.Y0 < 36 || h.Y0 > 42 {
		t.Errorf("H's box is %+v", h)
	}
}

// FuzzOpen opens and draws what it is given, which must not panic, hang
// or use memory past its limits.
func FuzzOpen(f *testing.F) {
	for _, name := range []string{"hello.pdf", "objstm.pdf", "sample.pdf", "encrypted.pdf", "t1.pdf", "type1c.pdf", "cidcff.pdf", "cmap.pdf", "shade.pdf", "annot.pdf", "cjk.pdf", "cjkv.pdf", "annotgen.pdf", "formgen.pdf", "jpx.pdf"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		f.Fatal(err)
	}
	fc := fonts(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := Open(b, Limits{Decoded: 16 << 20, Objects: 1 << 16})
		if err != nil {
			return
		}
		for i := range min(d.NumPages(), 2) {
			s := canvas.NewSurface(mem, 64, 64)
			d.Render(i, s, fc, mem, 0.25)
			s.Close()
			d.Text(i, fc, mem)
		}
	})
}

// FuzzType1 reads Type 1 font programs and draws all their glyphs, which
// must not panic or hang.
func FuzzType1(f *testing.F) {
	b, err := os.ReadFile("testdata/t1.pdf")
	if err != nil {
		f.Fatal(err)
	}
	d, err := Open(b, Limits{})
	if err != nil {
		f.Fatal(err)
	}
	for n := range d.xref {
		if s, ok := d.resolve(Ref{Num: n}).(*Stream); ok && s.Dict["Length1"] != nil {
			p, err := d.decode(s)
			if err != nil {
				f.Fatal(err)
			}
			f.Add(p, 0)
		}
	}
	mem, err := pagemem.New(16 << 20)
	if err != nil {
		f.Fatal(err)
	}
	a := pagemem.NewArena(mem)
	f.Fuzz(func(t *testing.T, b []byte, n1 int) {
		p, err := parseType1(b, n1)
		if err != nil {
			return
		}
		o := font.NewOutliner(a)
		for g := range min(len(p.strings), 512) {
			o.Segs.Truncate(0)
			p.outline(uint16(g), &o)
			p.advance(uint16(g))
		}
		a.Reset()
	})
}

// BenchmarkSample opens sample.pdf and draws its page at Chrome's 100%
// zoom, 96 pixels an inch.
func BenchmarkSample(b *testing.B) {
	file, err := os.ReadFile("testdata/sample.pdf")
	if err != nil {
		b.Fatal(err)
	}
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		b.Fatal(err)
	}
	fc := fonts(b)
	s := canvas.NewSurface(mem, 400, 267)
	b.ReportAllocs()
	for b.Loop() {
		d, err := Open(file, Limits{})
		if err != nil {
			b.Fatal(err)
		}
		if err := d.Render(0, s, fc, mem, 96.0/72); err != nil {
			b.Fatal(err)
		}
	}
}

// chromeDiff compares img with Chrome 143's rendering of the same page
// at 100% zoom (testdata/chrome-*.png, cropped from its viewer by
// pdf-notes/tools/chromepage.sh), in luminance, where the color fringes
// of Chrome's LCD text mostly cancel: the share of pixels within 8
// levels, and of those more than 64 levels off, which antialiasing alone
// does not make.
func chromeDiff(t *testing.T, img *image.RGBA, name string) (near, far float64) {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := want.Bounds()
	if b.Dx() != img.Rect.Dx() || b.Dy() != img.Rect.Dy() {
		t.Fatalf("%s is %dx%d, the page %dx%d", name, b.Dx(), b.Dy(), img.Rect.Dx(), img.Rect.Dy())
	}
	n, nNear, nFar := 0, 0, 0
	for y := range b.Dy() {
		for x := range b.Dx() {
			r, g, bl, _ := want.At(b.Min.X+x, b.Min.Y+y).RGBA()
			p := img.Pix[y*img.Stride+4*x:]
			d := absDiff(luma(int(r>>8), int(g>>8), int(bl>>8)), luma(int(p[0]), int(p[1]), int(p[2])))
			n++
			if d <= 8 {
				nNear++
			}
			if d > 64 {
				nFar++
			}
		}
	}
	return float64(nNear) / float64(n), float64(nFar) / float64(n)
}

func luma(r, g, b int) int { return (299*r + 587*g + 114*b) / 1000 }

func absDiff(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// TestFontPrograms draws pages whose fonts are embedded programs avrid
// reads itself, against Chrome 143's renderings of them: Type 1 (built-in
// and custom encodings, hexadecimal eexec, flex and hint replacement, a
// seac accent, widths from the program).
func TestFontPrograms(t *testing.T) {
	for _, c := range []struct {
		file, chrome string
		// substitute is the font the file does not embed, drawn in a
		// built-in face where Chrome has Foxit's, and far the share of
		// pixels allowed more than 64 levels off.
		substitute Name
		far        float64
	}{
		{file: "t1.pdf", chrome: "chrome-t1.png"},
		{file: "type1c.pdf", chrome: "chrome-type1c.png"},
		{file: "lo.pdf", chrome: "chrome-lo.png"},
		{file: "skia.pdf", chrome: "chrome-skia.png"},
		{file: "cidcff.pdf", chrome: "chrome-cidcff.png"},
		{file: "cmap.pdf", chrome: "chrome-cmap.png", substitute: "F2", far: 0.045},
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
		if c.far == 0 {
			c.far = 0.02
		}
		if near < 0.92 || far > c.far {
			t.Errorf("%s: %.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 92%% and at most %.1f%%",
				c.file, 100*near, 100*far, 100*c.far)
		}
		d, err := Open(b, Limits{})
		if err != nil {
			t.Fatal(err)
		}
		res, _ := d.resolve(d.pages[0]["Resources"]).(Dict)
		fd, _ := d.resolve(res["Font"]).(Dict)
		for name, o := range fd {
			if f := d.loadFont(d.resolveDict(o), fonts(t)); !f.embedded && f.type3 == nil && name != c.substitute {
				t.Errorf("%s: font %s is not drawn in its own program", c.file, name)
			}
		}
	}
}

// BenchmarkPages opens each test file and draws its first page at
// Chrome's 100% zoom: embedded Type 1 and CFF fonts, a CMap, shadings and
// patterns, annotations.
func BenchmarkPages(b *testing.B) {
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		b.Fatal(err)
	}
	fc := fonts(b)
	for _, name := range []string{"t1.pdf", "type1c.pdf", "lo.pdf", "cmap.pdf", "shade.pdf", "annot.pdf"} {
		file, err := os.ReadFile("testdata/" + name)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(name, func(b *testing.B) {
			d, err := Open(file, Limits{})
			if err != nil {
				b.Fatal(err)
			}
			pw, ph := d.PageSize(0)
			s := canvas.NewSurface(mem, int(pw*96/72), int(ph*96/72))
			defer s.Close()
			b.ReportAllocs()
			for b.Loop() {
				d, err := Open(file, Limits{})
				if err != nil {
					b.Fatal(err)
				}
				if err := d.Render(0, s, fc, mem, 96.0/72); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestTransparency draws soft masks (luminosity over a shading, alpha,
// over a backdrop color with a transfer function; masking a path, text
// and an image) and transparency groups (a group's alpha applying to it
// as a whole, a form that is not a group, Multiply, an isolated group),
// against Chrome 143's viewer.
func TestTransparency(t *testing.T) {
	b, err := os.ReadFile("testdata/transp.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"transp.pdf.png", img)
	}
	near, far := chromeDiff(t, img, "chrome-transp.png")
	t.Logf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", 100*near, 100*far)
	if near < 0.98 || far > 0.01 {
		t.Errorf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 98%% and at most 1%%", 100*near, 100*far)
	}
}

// TestPatterns draws tiling patterns as PDFium tiles them (a cell at
// fractional device steps, turned, smaller than 16 pixels, with a BBox
// smaller than its step) and pattern strokes (tiling, uncolored in the
// fill's color, shading, and text stroked with a shading), against
// Chrome 143's viewer.
func TestPatterns(t *testing.T) {
	b, err := os.ReadFile("testdata/pat.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"pat.pdf.png", img)
	}
	near, far := chromeDiff(t, img, "chrome-pat.png")
	t.Logf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", 100*near, 100*far)
	if near < 0.96 || far > 0.02 {
		t.Errorf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 96%% and at most 2%%", 100*near, 100*far)
	}
}

// TestType3SoleImagePattern draws PDFium's bug_40721524: a Type 3 glyph
// that is only an image mask, shown with a pattern fill, which Chrome 143
// draws as a mask in the fill color a pattern lacks, so not at all.
func TestType3SoleImagePattern(t *testing.T) {
	b, err := os.ReadFile("testdata/pdfium/bug_40721524.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 4)
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 255 || img.Pix[i+1] != 255 || img.Pix[i+2] != 255 {
			t.Fatalf("pixel %d is %v, want white", i/4, img.Pix[i:i+4])
		}
	}
}
