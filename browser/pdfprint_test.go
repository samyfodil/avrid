package browser

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// fakePrinter takes the jobs it is handed, a page of each drawn at 300
// dpi on the goroutine Print runs on, as a print dialog would draw it.
type fakePrinter struct {
	jobs chan printed
}

type printed struct {
	job PrintJob
	img *image.RGBA
	err error
}

func (f *fakePrinter) Print(ctx context.Context, job PrintJob) error {
	r := job.Ranges()
	img, err := job.RenderPage(ctx, r[0][0], 300, 0)
	f.jobs <- printed{job, img, err}
	return nil
}

// TestPDFPrinter prints a PDF from the viewer's print button and with
// Ctrl+P to a Printer, which is handed the job: its title, its page and
// the page's size, the pages to print and the viewer's turn, and the page
// drawn at 300 dpi; and without a Printer the print button calls Print.
func TestPDFPrinter(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	ctx := context.Background()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	fp := &fakePrinter{jobs: make(chan printed, 4)}
	set := make(chan struct{})
	p.tab.Do(func(*page.Page) {
		p.tab.opt.Printer = fp
		close(set)
	})
	<-set
	if _, err := p.Goto(ctx, srv.URL+"/hello.pdf", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	wait := func(how string) printed {
		t.Helper()
		select {
		case j := <-fp.jobs:
			if j.err != nil {
				t.Fatalf("%s: %v", how, j.err)
			}
			return j
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: no job", how)
		}
		return printed{}
	}
	if err := p.Mouse().Click(ctx, 716, 28); err != nil {
		t.Fatal(err)
	}
	j := wait("print button")
	if w, h := j.job.PageSize(0); j.job.Title() != "hello.pdf" || j.job.PageCount() != 1 || w != 200 || h != 100 || j.job.Rotation() != 0 {
		t.Errorf("job %q, %d pages, %v×%v, turned %d", j.job.Title(), j.job.PageCount(), w, h, j.job.Rotation())
	}
	if r := j.job.Ranges(); len(r) != 1 || r[0] != [2]int{0, 0} {
		t.Errorf("ranges %v", r)
	}
	if b := j.img.Bounds(); b.Dx() != 833 || b.Dy() != 417 {
		t.Fatalf("page at 300 dpi is %v", b)
	}
	// "Hello" in 24-point Helvetica at 20, 40: dark ink in its box, white
	// around it.
	dark := 0
	for y := (100 - 60) * 300 / 72; y < (100-38)*300/72; y++ {
		for x := 20 * 300 / 72; x < 90*300/72; x++ {
			if c := j.img.RGBAAt(x, y); c.R < 100 {
				dark++
			}
		}
	}
	if c := j.img.RGBAAt(700, 50); dark < 1000 || c != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("page drawn: %d dark pixels in Hello, %v outside it", dark, c)
	}

	// Turned in the viewer, Ctrl+P.
	if err := p.Keyboard().Press(ctx, "Control+]"); err != nil {
		t.Fatal(err)
	}
	if err := p.Keyboard().Press(ctx, "Control+p"); err != nil {
		t.Fatal(err)
	}
	if j := wait("Ctrl+P"); j.job.Rotation() != 1 {
		t.Errorf("Ctrl+P: turned %d, want 1", j.job.Rotation())
	}

	// Without a Printer, Print is called.
	calls := make(chan struct{}, 4)
	p.tab.Do(func(*page.Page) {
		p.tab.opt.Printer = nil
		p.tab.opt.Print = func() { calls <- struct{}{} }
	})
	if _, err := p.Goto(ctx, srv.URL+"/hello.pdf", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.Mouse().Click(ctx, 716, 28); err != nil {
		t.Fatal(err)
	}
	select {
	case <-calls:
	case <-time.After(10 * time.Second):
		t.Error("Print not called")
	}
}
