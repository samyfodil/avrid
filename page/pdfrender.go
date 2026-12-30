package page

import (
	"errors"
	"sync"
	"time"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/pdf"
)

// The viewer's pages are drawn on a goroutine of their own, so that a
// page that takes long to draw does not hold up the page's goroutine,
// its input and its scrolling: the renderer opens the file again, draws
// into memory of its own and hands back bare pixels, which the page's
// goroutine copies into the tiles it keeps in page memory as it next
// paints. It never touches the page's memory or its document. Chrome's
// plugin draws progressively for the same reason (PDFiumEngine's
// ContinuePaint), showing a page white until it is drawn.

// PDFRenderWait is how long a paint of the viewer waits for the pages it
// asked to be drawn before it shows them white and goes on: about a
// frame, so that small pages show at once.
var PDFRenderWait = 16 * time.Millisecond

// pdfJob is a part of a page to draw: page's box x, y, w×h of its pw×ph
// pixels at zoom, turned rot quarter turns; or, for a thumbnail (thumb
// set), the page whole at scale.
type pdfJob struct {
	page, rot  int
	zoom       float64
	x, y, w, h int
	pw, ph     int
	thumb      bool
	noAnnots   bool
	scale      float64
	// gen is the form's changes the job was asked after, patch whether
	// it redraws a part of a tile they changed, and focus the focused
	// widget's rectangle.
	gen   uint64
	patch bool
	focus [4]float64
}

// pdfPatch is an object of the document as the view has it, for the
// renderer's: obj in place of object num, or, reset, the file's.
type pdfPatch struct {
	num   int
	obj   pdf.Object
	reset bool
	// over sets page's overlays.
	over     bool
	page     int
	overlays []pdf.Overlay
}

// pdfDone is a job drawn: its pixels, w×h rows of RGBA.
type pdfDone struct {
	job pdfJob
	pix []byte
	err error
}

type pdfRenderer struct {
	file []byte
	pw   string
	fc   *font.Cache

	mu      sync.Mutex
	cond    *sync.Cond
	jobs    []pdfJob
	patches []pdfPatch
	running *pdfJob
	done    []pdfDone
	free    [][]byte
	wake    func()
	quit    bool
	started bool
}

func newPDFRenderer(file []byte, password string, fc *font.Cache) *pdfRenderer {
	r := &pdfRenderer{file: file, pw: password, fc: fc}
	r.cond = sync.NewCond(&r.mu)
	return r
}

// want replaces the jobs waiting with jobs, in the order to draw them,
// leaving out any being drawn.
func (r *pdfRenderer) want(jobs []pdfJob) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs = r.jobs[:0]
	for _, j := range jobs {
		if r.running != nil && sameJob(*r.running, j) {
			continue
		}
		r.jobs = append(r.jobs, j)
	}
	if len(r.jobs) > 0 && !r.started {
		r.started = true
		panics.Go(r.run, func(error) {})
	}
	r.cond.Signal()
}

// patch has the renderer's document changed by ps before it draws the
// next job.
func (r *pdfRenderer) patch(ps []pdfPatch) {
	r.mu.Lock()
	r.patches = append(r.patches, ps...)
	r.mu.Unlock()
}

func sameJob(a, b pdfJob) bool {
	a.gen, b.gen = 0, 0
	return a == b
}

// busy reports whether a job waits, is being drawn or is drawn and not
// taken yet.
func (r *pdfRenderer) busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.jobs) > 0 || r.running != nil || len(r.done) > 0
}

// wait waits until no job waits or is being drawn, or until d passes.
func (r *pdfRenderer) wait(d time.Duration) {
	if d <= 0 {
		return
	}
	deadline := time.Now().Add(d)
	r.mu.Lock()
	defer r.mu.Unlock()
	for (len(r.jobs) > 0 || r.running != nil) && !r.quit {
		left := time.Until(deadline)
		if left <= 0 {
			return
		}
		t := time.AfterFunc(left, func() {
			r.mu.Lock()
			r.cond.Broadcast()
			r.mu.Unlock()
		})
		r.cond.Wait()
		t.Stop()
	}
}

// take hands the jobs drawn to fn, then keeps their pixels to draw into
// again.
func (r *pdfRenderer) take(fn func(pdfDone)) {
	r.mu.Lock()
	done := r.done
	r.done = nil
	r.mu.Unlock()
	for _, d := range done {
		fn(d)
	}
	r.mu.Lock()
	for _, d := range done {
		if d.pix != nil && len(r.free) < 4 {
			r.free = append(r.free, d.pix[:0])
		}
	}
	r.mu.Unlock()
}

func (r *pdfRenderer) close() {
	r.mu.Lock()
	r.quit, r.jobs = true, nil
	r.cond.Broadcast()
	r.mu.Unlock()
}

// run draws the jobs as they come, on the renderer's goroutine.
func (r *pdfRenderer) run() {
	mem, err := pagemem.New(1 << 30)
	if err != nil {
		r.fail(err)
		return
	}
	defer mem.Close()
	over := map[int][]pdf.Overlay{}
	doc, err := openPDF(r.file, r.pw)
	var s *canvas.Surface
	for {
		r.mu.Lock()
		for len(r.jobs) == 0 && !r.quit {
			r.cond.Wait()
		}
		if r.quit {
			r.mu.Unlock()
			if s != nil {
				s.Close()
			}
			return
		}
		j := r.jobs[0]
		r.jobs = append(r.jobs[:0], r.jobs[1:]...)
		r.running = &j
		patches := r.patches
		r.patches = nil
		var buf []byte
		if n := len(r.free); n > 0 {
			buf, r.free = r.free[n-1], r.free[:n-1]
		}
		r.mu.Unlock()

		if doc != nil {
			for _, p := range patches {
				if p.over {
					over[p.page] = p.overlays
					continue
				}
				if p.reset {
					doc.ResetObject(p.num)
				} else {
					doc.SetObject(p.num, p.obj)
				}
			}
		}
		d := pdfDone{job: j, err: err}
		if err == nil {
			if s == nil {
				s = canvas.NewSurface(mem, j.w, j.h)
			} else {
				s.Resize(j.w, j.h)
			}
			if s.W == j.w && s.H == j.h {
				v := pdf.View{Rotate: j.rot, X: float64(j.x), Y: float64(j.y), W: j.pw, H: j.ph, NoAnnotations: j.noAnnots, Focus: j.focus, Overlays: over[j.page]}
				if j.thumb {
					v = pdf.View{Scale: j.scale, Rotate: j.rot, NoAnnotations: j.noAnnots}
				}
				d.err = doc.RenderView(j.page, s, r.fc, mem, v)
				src, stride := s.Pix(), s.Stride()
				if cap(buf) < 4*j.w*j.h {
					buf = make([]byte, 0, 4*j.w*j.h)
				}
				buf = buf[:4*j.w*j.h]
				for y := range j.h {
					copy(buf[4*j.w*y:][:4*j.w], src[y*stride:][:4*j.w])
				}
				d.pix = buf
			}
		}

		r.mu.Lock()
		r.running = nil
		r.done = append(r.done, d)
		wake := r.wake
		r.cond.Broadcast()
		r.mu.Unlock()
		if wake != nil {
			wake()
		}
	}
}

func (r *pdfRenderer) fail(err error) {
	r.mu.Lock()
	for _, j := range r.jobs {
		r.done = append(r.done, pdfDone{job: j, err: err})
	}
	r.jobs, r.quit = nil, true
	r.cond.Broadcast()
	r.mu.Unlock()
}

// openPDF opens file, with password if it has one.
func openPDF(file []byte, password string) (*pdf.Document, error) {
	return pdf.Open(file, pdf.Limits{Decoded: 256 << 20, Password: password})
}

// pdfLocked reports whether err is openPDF's for a file that needs a
// password.
func pdfLocked(err error) bool { return errors.Is(err, pdf.ErrPassword) }
