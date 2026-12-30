package browser

import (
	"context"
	"image"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
)

// A PrintJob is a document to print, as a Printer is handed it: its
// title, its pages and each one's size in points (1/72 inch), the pages
// to print, first and last from 0, as the document asks for them (all,
// unless a PDF's viewer preferences name some, as Chrome's print preview
// starts with them), the quarter turns clockwise the viewer shows its
// pages turned by, and each page drawn when asked, at dpi dots an inch
// and turned rotate quarter turns clockwise, on white. Its methods are
// safe to call from any goroutine; RenderPage draws on the caller's,
// from the job's own copy of the document and into memory of its own,
// keeping nothing but the image it returns, and fails for a page too
// large to draw (512 MB of pixels). The PDFs avrid's viewer prints are
// such jobs (page.PDFPrintJob); a web page's print may later be one too.
type PrintJob interface {
	Title() string
	PageCount() int
	PageSize(i int) (width, height float64)
	Ranges() [][2]int
	Rotation() int
	RenderPage(ctx context.Context, i int, dpi float64, rotate int) (*image.RGBA, error)
}

// A Printer prints the documents a tab's pages print, as a system's
// print dialog and spooler do: Print is handed each job, on a goroutine
// of its own, the page going on meanwhile, and returns once it has
// printed it or given up; ctx is done if the tab closes first. An error
// goes to Options.Error.
type Printer interface {
	Print(ctx context.Context, job PrintJob) error
}

// printPDF is js.Options.PrintPDF: the tab's Printer handed the job of
// the PDF a viewer prints, or nil to have Print called.
func (b *Tab) printPDF() func(*page.PDFPrintJob) {
	pr := b.opt.Printer
	if pr == nil {
		return nil
	}
	return func(job *page.PDFPrintJob) {
		ctx, cancel := context.WithCancel(context.Background())
		stop := b.stop
		go func() {
			select {
			case <-stop:
			case <-ctx.Done():
			}
			cancel()
		}()
		panics.Go(func() {
			defer cancel()
			if err := pr.Print(ctx, job); err != nil {
				b.logError(err)
			}
		}, b.logError)
	}
}
