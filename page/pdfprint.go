package page

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/pdf"
)

// PDFPrintJob is the PDF document the viewer prints, as Chrome's viewer
// hands it to print preview (PdfViewWebPlugin's PrintBegin and
// PrintPages): the file with the form's values and the strokes drawn in
// it, its pages as PDFium prints them. It is browser.PrintJob for a PDF.
// Its methods are safe from any goroutine: it holds no page memory, and
// draws a page, when asked, from its own reading of the file, as the
// viewer's renderer does, into memory of its own that it frees after.
type PDFPrintJob struct {
	title  string
	file   []byte
	pw     string
	fc     *font.Cache
	objs   map[int]pdf.Object
	ink    map[int][]pdf.InkStroke
	sizes  [][2]float64
	rot    int
	ranges [][2]int

	mu  sync.Mutex
	doc *pdf.Document
	err error
}

// maxPrintBytes bounds a page's pixels, 4 bytes each, as drawn for
// printing.
const maxPrintBytes = 512 << 20

// PrintJob is the document to print as it is now, titled title, the
// field being edited committed first as PDFiumEngine::PrintBegin has it,
// or nil if there is no document.
func (v *PDFView) PrintJob(title string) *PDFPrintJob {
	if v.doc == nil || v.r == nil {
		return nil
	}
	v.FormBlur()
	j := &PDFPrintJob{title: title, file: v.r.file, pw: v.r.pw, fc: v.r.fc, objs: map[int]pdf.Object{},
		ink: map[int][]pdf.InkStroke{}, rot: v.rot}
	for n := range v.form.edited {
		j.objs[n] = v.doc.Object(n)
	}
	n := v.doc.NumPages()
	for i := range n {
		if s := v.inkStrokes(i); len(s) > 0 {
			j.ink[i] = s
		}
		w, h := v.doc.PageSize(i)
		j.sizes = append(j.sizes, [2]float64{w, h})
	}
	j.ranges = printRanges(v.doc, n)
	return j
}

// printRanges are the pages the document asks to be printed, its
// viewer preferences' PrintPageRange, as PDFiumEngine's
// GetPrintPresetOptions reads them: all pages if it has none or any pair
// is not pages of it.
func printRanges(d *pdf.Document, n int) [][2]int {
	all := [][2]int{{0, n - 1}}
	cat, _ := d.Object(d.Root()).(pdf.Dict)
	vp, _ := d.Resolve(cat["ViewerPreferences"]).(pdf.Dict)
	a, _ := d.Resolve(vp["PrintPageRange"]).(pdf.Array)
	if len(a) == 0 || len(a)%2 != 0 {
		return all
	}
	var out [][2]int
	for k := 0; k < len(a); k += 2 {
		f, ok1 := d.Resolve(a[k]).(int64)
		l, ok2 := d.Resolve(a[k+1]).(int64)
		if !ok1 || !ok2 || f < 1 || f > l || l > int64(n) {
			return all
		}
		out = append(out, [2]int{int(f) - 1, int(l) - 1})
	}
	return out
}

// Title is the document's title, or its file's name, as the viewer's
// toolbar shows it.
func (j *PDFPrintJob) Title() string { return j.title }

// PageCount is how many pages the document has.
func (j *PDFPrintJob) PageCount() int { return len(j.sizes) }

// PageSize is page i's size in points, turned as its Rotate turns it, as
// it prints.
func (j *PDFPrintJob) PageSize(i int) (width, height float64) {
	if i < 0 || i >= len(j.sizes) {
		return 0, 0
	}
	return j.sizes[i][0], j.sizes[i][1]
}

// Ranges are the pages to print, first and last from 0: the document's
// PrintPageRange, else all of them.
func (j *PDFPrintJob) Ranges() [][2]int { return append([][2]int(nil), j.ranges...) }

// Rotation is the quarter turns clockwise the viewer shows the pages
// turned by, which a page prints with if RenderPage is asked for them.
// Chrome's print of a PDF does not turn its pages so (PDFiumPrint draws
// them as the file has them; not measured, print preview not showing
// headless).
func (j *PDFPrintJob) Rotation() int { return j.rot }

// RenderPage draws page i at dpi dots an inch, turned rotate quarter
// turns clockwise more than its Rotate turns it, on white, as PDFium
// prints it: the annotations flagged to print, the form fields untinted.
func (j *PDFPrintJob) RenderPage(ctx context.Context, i int, dpi float64, rotate int) (*image.RGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if i < 0 || i >= len(j.sizes) {
		return nil, fmt.Errorf("page: print: no page %d of %d", i, len(j.sizes))
	}
	if !(dpi > 0) {
		return nil, fmt.Errorf("page: print: %v dpi", dpi)
	}
	rotate = (rotate%4 + 4) % 4
	pw, ph := j.sizes[i][0], j.sizes[i][1]
	if rotate%2 == 1 {
		pw, ph = ph, pw
	}
	w, h := int(pw*dpi/72+0.5), int(ph*dpi/72+0.5)
	if w <= 0 || h <= 0 || 4*w*h > maxPrintBytes || w > 1<<15 || h > 1<<15 {
		return nil, fmt.Errorf("page: print: page %d is %d×%d pixels at %v dpi", i, w, h, dpi)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.doc == nil && j.err == nil {
		j.doc, j.err = j.open()
	}
	if j.err != nil {
		return nil, j.err
	}
	mem, err := pagemem.New(4*w*h + 256<<20)
	if err != nil {
		return nil, err
	}
	defer mem.Close()
	s := canvas.NewSurface(mem, w, h)
	defer s.Close()
	if s.W != w || s.H != h {
		return nil, errors.New("page: print: no memory for the page")
	}
	if err := j.doc.RenderView(i, s, j.fc, mem, pdf.View{Rotate: rotate, W: w, H: h, Print: true}); err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	src, stride := s.Pix(), s.Stride()
	for y := range h {
		copy(img.Pix[y*img.Stride:][:4*w], src[y*stride:][:4*w])
	}
	return img, ctx.Err()
}

// open reads the file again, with the form's values and the strokes.
func (j *PDFPrintJob) open() (*pdf.Document, error) {
	d, err := openPDF(j.file, j.pw)
	if err != nil {
		return nil, err
	}
	for n, o := range j.objs {
		d.SetObject(n, o)
	}
	for i, s := range j.ink {
		d.AddInk(i, s)
	}
	return d, nil
}
