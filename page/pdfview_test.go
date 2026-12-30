package page

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/samyfodil/avrid/canvas"
)

func pdfViewOf(t *testing.T, file string) (*Page, *PDFView) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open([]byte(`<!doctype html>`), Options{Width: 800, Height: 600, PDFView: b})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	v := p.PDFView()
	if v.Err() != nil {
		t.Fatal(v.Err())
	}
	return p, v
}

// paintSettled paints v onto s until its renderer has drawn all it asked
// for.
func paintSettled(t *testing.T, v *PDFView, s *canvas.Surface) {
	t.Helper()
	for range 500 {
		v.Paint(s)
		if !v.Pending() {
			v.Paint(s)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the pages are never drawn")
}

// TestPDFViewScale draws the view at device pixel ratios 1 and 2, as
// Chrome's plugin draws at its device scale: the page boxes are the same
// in CSS pixels (Chrome 143: page 1 of multi.pdf at 58.51,1.4,381.97×494.32
// at 800×600 at ratios 1, 1.5 and 2, pdf-notes/v2/A/facts.md), the image
// twice as large, its pixels the same where the page is flat.
func TestPDFViewScale(t *testing.T) {
	p, v := pdfViewOf(t, "../pdf/testdata/multi.pdf")
	v.Resize(500, 544, 1)
	page1, _, _ := v.pageBox(0)
	s1 := canvas.NewSurface(p.mem, 500, 544)
	defer s1.Close()
	paintSettled(t, v, s1)

	v.Resize(500, 544, 2)
	page2, _, _ := v.pageBox(0)
	near := func(a, b int) bool { return a-b <= 2 && b-a <= 2 }
	if !near(page2.x, 2*page1.x) || !near(page2.y, 2*page1.y) || !near(page2.w, 2*page1.w) || !near(page2.h, 2*page1.h) {
		t.Errorf("page box at 2 %+v, at 1 %+v", page2, page1)
	}
	if z := v.Zoom(); z != 500.0/float64(v.docW) {
		t.Errorf("zoom %v at 2", z)
	}
	s2 := canvas.NewSurface(p.mem, 1000, 1088)
	defer s2.Close()
	paintSettled(t, v, s2)
	// The background and the page's blank corner are alike at both.
	for _, pt := range [][2]int{{4, 4}, {page1.x + 4, page1.y + 4}, {page1.x + page1.w - 10, page1.y + page1.h - 10}} {
		a := s1.Pix()[pt[1]*s1.Stride()+4*pt[0]:][:3]
		b := s2.Pix()[2*pt[1]*s2.Stride()+8*pt[0]:][:3]
		if a[0] != b[0] || a[1] != b[1] || a[2] != b[2] {
			t.Errorf("at %v: %v at 1, %v at 2", pt, a, b)
		}
	}
	// A click selects by CSS pixels at any ratio.
	v.Select(float64(page1.x+60), float64(page1.y+40), 2, false)
	if got := v.SelectedText(); got == "" {
		t.Error("no word selected at ratio 2")
	}
	w, h := v.thumbPixels(0)
	if w != 216 || h != 280 {
		t.Errorf("thumbnail canvas %dx%d at 2, want Chrome's 216x280", w, h)
	}
}

// TestPDFViewAsync draws a page on the renderer's goroutine without
// waiting for it: the paint shows the page white, then, once drawn, as a
// paint that waits for it does.
func TestPDFViewAsync(t *testing.T) {
	p, v := pdfViewOf(t, "../pdf/testdata/multi.pdf")
	v.Resize(500, 544, 1)
	s := canvas.NewSurface(p.mem, 500, 544)
	defer s.Close()
	wait := PDFRenderWait
	PDFRenderWait = 0
	defer func() { PDFRenderWait = wait }()
	v.Paint(s)
	_, _, pg := v.pageBox(0)
	ink := func() int {
		n := 0
		for y := pg.y; y < pg.y+pg.h; y++ {
			for x := pg.x; x < pg.x+pg.w; x++ {
				if s.Pix()[y*s.Stride()+4*x] != 255 {
					n++
				}
			}
		}
		return n
	}
	if n := ink(); n != 0 {
		if v.Pending() {
			t.Fatalf("%d pixels of a page not drawn yet are not white", n)
		}
		t.Skip("the renderer drew the page before the paint looked")
	}
	paintSettled(t, v, s)
	if ink() == 0 {
		t.Error("the page drawn is blank")
	}
}

// TestPDFProperties formats the values of the properties dialog as
// Chrome 143's (pdf-notes/v2/A/facts.md, its time zone America/Chicago).
func TestPDFProperties(t *testing.T) {
	for _, c := range []struct {
		n    int
		want string
	}{{579, "579 B"}, {1221, "1,221 B"}, {1879, "1,879 B"}, {3955, "3.9 KB"}, {24063, "23.5 KB"}, {1300975, "1,270 KB"}} {
		if got := formatBytes(c.n); got != c.want {
			t.Errorf("formatBytes(%d) = %q, want %q", c.n, got, c.want)
		}
	}
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct{ in, want string }{
		{"D:20240315143005+02'00'", "3/15/24, 7:30:05\u202fAM"},
		{"D:19990101000000Z", "12/31/98, 6:00:00\u202fPM"},
		{"D:20251201090807Z", "12/1/25, 3:08:07\u202fAM"},
	} {
		d, ok := pdfDate(c.in)
		if got := d.In(chicago).Format("1/2/06, 3:04:05\u202fPM"); !ok || got != c.want {
			t.Errorf("%s: %q, want %q", c.in, got, c.want)
		}
	}
	_, v := pdfViewOf(t, "../pdf/testdata/outline.pdf")
	got := fmt.Sprint(v.Properties("outline.pdf"))
	for _, want := range []string{"[File name: outline.pdf]", "[File size: 3.9 KB]", "[Title: Outline Test Doc]", "[PDF version: 1.7]",
		"[Page count: 6]", "[Page size: 8.50 × 11.00 in (portrait)]", "[Fast web view: No]", "[Application: mkpdfs.py creator]"} {
		if !strings.Contains(got, want) {
			t.Errorf("properties %s lack %s", got, want)
		}
	}
}

// TestPDFViewTwoUp lays multi.pdf out two pages a row, as Chrome 143's
// plugin reports its page boxes (pdf-notes/v2/A/facts.md), and draws a
// page without its annotations once they are turned off.
func TestPDFViewTwoUp(t *testing.T) {
	_, v := pdfViewOf(t, "../pdf/testdata/multi.pdf")
	v.Resize(499, 544, 1)
	v.SetTwoUp(true)
	got := fmt.Sprint(v.rect, " ", v.docW, "x", v.docH)
	want := "[{240 0 822 1066 5 1} {1062 0 822 1066 1 5} {240 1066 822 1066 5 1} {1062 1066 1062 826 1 5} {236 2132 826 1066 5 5}] 2124x3198"
	if got != want {
		t.Errorf("two-up boxes %s, want Chrome's %s", got, want)
	}
	if x, _ := v.Position(); math.Round(x) != 112 {
		t.Errorf("scrolled to x %v, want Chrome's 112", x)
	}
	v.SetTwoUp(false)
	if got := fmt.Sprint(v.rect[1], " ", v.docW, "x", v.docH); got != "{120 1070 826 1066 5 5} 1066x5106" {
		t.Errorf("one-up again: %s", got)
	}

	p, v := pdfViewOf(t, "../pdf/testdata/annot.pdf")
	v.Resize(499, 544, 1)
	s := canvas.NewSurface(p.mem, 499, 544)
	defer s.Close()
	paintSettled(t, v, s)
	with := slices.Clone(s.Pix())
	v.SetAnnotations(false)
	paintSettled(t, v, s)
	if slices.Equal(with, s.Pix()) {
		t.Error("the page is drawn the same without its annotations")
	}
}

// TestPDFViewTextInPageMemory checks that the text the view keeps for
// find and selection is in the page's memory, and that find reads it.
func TestPDFViewTextInPageMemory(t *testing.T) {
	p, v := pdfViewOf(t, "../pdf/testdata/multi.pdf")
	v.Resize(499, 544, 1)
	if _, n := v.Find("quick brown", 0); n == 0 {
		t.Fatal("find found nothing")
	}
	mem := p.mem.Bytes()
	lo, hi := uintptr(unsafe.Pointer(&mem[0])), uintptr(unsafe.Pointer(&mem[len(mem)-1]))
	for i := range v.Pages() {
		tx := v.text(i)
		if len(tx.Chars) == 0 || len(tx.Runes) == 0 {
			t.Fatalf("page %d has no text", i)
		}
		for _, at := range []uintptr{uintptr(unsafe.Pointer(&tx.Chars[0])), uintptr(unsafe.Pointer(&tx.Runes[0]))} {
			if at < lo || at > hi {
				t.Errorf("page %d's text is not in page memory", i)
			}
		}
	}
}
