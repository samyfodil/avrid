package pdf

import (
	"fmt"
	"os"
	"testing"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/pagemem"
)

// onePagePDF is a PDF file of one page whose annotations are objects 5
// on, with the form and resources form dict and a Helvetica font as the
// last object.
func onePagePDF(form string, annots ...string) []byte {
	n := 5 + len(annots)
	refs := ""
	for i := range annots {
		refs += fmt.Sprintf("%d 0 R ", 5+i)
	}
	objs := []string{
		fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [%s] /DR << /Font << /Helv %d 0 R >> >> %s >> >>", refs, n, form),
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Contents 4 0 R /Annots [%s] >>", refs),
		"<< /Length 0 >>\nstream\n\nendstream",
	}
	objs = append(objs, annots...)
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	b := []byte("%PDF-1.7\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = len(b)
		b = fmt.Appendf(b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := len(b)
	b = fmt.Appendf(b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		b = fmt.Appendf(b, "%010d 00000 n \n", o)
	}
	return fmt.Appendf(b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
}

// FuzzAppearances makes and draws the appearances of a field and a
// markup annotation built from what it is given: default appearance,
// value, flags, size, kinds and any other entries. That must not panic,
// hang or grow past its bounds.
func FuzzAppearances(f *testing.F) {
	f.Add("/Helv 0 Tf 0 g", []byte("Hello world, a value long enough to wrap"), 4096, 0, 1, "Tx", 120.0, 40.0, "Square", "/MK << /BC [0 0 0] /BG [1 1 0] >>")
	f.Add("/Helv 12 Tf 1 0 0 rg", []byte("\xfe\xff\x00A\x00\n\x00B"), 1<<24, 5, 2, "Tx", 80.0, 20.0, "FreeText", "/MK << /R 90 >> /BS << /S /B >>")
	f.Add("/ZaDb 0 Tf 0 g", []byte("Yes"), 0, 0, 0, "Btn", 20.0, 20.0, "Ink", "/AS /Yes /MK << /CA (H) >> /InkList [[1 2 3 4]]")
	f.Add("/F1 9 Tf", []byte("b"), 1<<17, 0, 0, "Ch", 100.0, 60.0, "Highlight", "/Opt [(a) [(b) (Bee)]] /I [1] /QuadPoints [0 0 1 1 2 2 3 3]")
	f.Add("", []byte(""), 1<<16, 0, 0, "Btn", 0.0, -5.0, "Text", "/MK << /CA (Push) /IF << /FB true >> >>")
	mem, err := pagemem.New(32 << 20)
	if err != nil {
		f.Fatal(err)
	}
	fc := fonts(f)
	f.Fuzz(func(t *testing.T, da string, value []byte, flags, maxLen, q int, ft string, w, h float64, sub, extra string) {
		hex := func(b []byte) string { return fmt.Sprintf("<%x>", b) }
		field := fmt.Sprintf("<< /Type /Annot /Subtype /Widget /T (f) /Rect [10 10 %g %g] /FT /%s /Ff %d /MaxLen %d /Q %d /DA %s /V %s %s >>",
			10+w, 10+h, ft, flags, maxLen, q, hex([]byte(da)), hex(value), extra)
		markup := fmt.Sprintf("<< /Type /Annot /Subtype /%s /Rect [20 20 %g %g] /DA %s /Contents %s %s >>",
			sub, 20+w, 20+h, hex([]byte(da)), hex(value), extra)
		d, err := Open(onePagePDF("/NeedAppearances true", field, markup), Limits{Decoded: 16 << 20, Objects: 1 << 12})
		if err != nil {
			return
		}
		s := canvas.NewSurface(mem, 64, 64)
		d.Render(0, s, fc, mem, 0.25)
		s.Close()
	})
}

// BenchmarkFieldAppearances makes the appearances of formgen.pdf's
// fields and draws them.
func BenchmarkFieldAppearances(b *testing.B) {
	file, err := os.ReadFile("testdata/formgen.pdf")
	if err != nil {
		b.Fatal(err)
	}
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		b.Fatal(err)
	}
	fc := fonts(b)
	d, err := Open(file, Limits{})
	if err != nil {
		b.Fatal(err)
	}
	s := canvas.NewSurface(mem, 667, 533)
	defer s.Close()
	b.ReportAllocs()
	for b.Loop() {
		d.genAP = nil
		if err := d.Render(0, s, fc, mem, 96.0/72); err != nil {
			b.Fatal(err)
		}
	}
}
