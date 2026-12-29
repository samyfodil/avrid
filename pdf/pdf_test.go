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
	w, h := int(math.Ceil(pw*scale)), int(math.Ceil(ph*scale))
	mem, err := pagemem.New(256 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	s := canvas.NewSurface(mem, w, h)
	if err := d.Render(i, s, fonts(t), mem, scale); err != nil {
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
// standard face until the CFF subset Ghostscript embeds is read.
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

// FuzzOpen opens and draws what it is given, which must not panic, hang
// or use memory past its limits.
func FuzzOpen(f *testing.F) {
	for _, name := range []string{"hello.pdf", "objstm.pdf", "sample.pdf", "encrypted.pdf"} {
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
		}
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
