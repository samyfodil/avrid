package page

import (
	"os"
	"testing"
	"time"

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
