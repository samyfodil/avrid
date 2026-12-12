package desktop

import (
	"errors"
	"fmt"
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// frame is a window of the app as its browser sees it: titled, sized and
// moved by the app rather than by the page, on the window's goroutine,
// which the app wakes for it, and closed once the app lets it. The
// windows NewWindow asks for open there too.
type frame struct {
	browser.Window
	w *Window
}

// sizer is what the app asks of its window besides what the browser
// does, as a *window.Window does it. A window that is not one, as a
// test's, does none of it.
type sizer interface {
	SetSize(width, height int) error
	SetMinSize(width, height int) error
	SetMaxSize(width, height int) error
	Position() (x, y int, err error)
	SetPosition(x, y int) error
	Center() error
}

var _ sizer = (*window.Window)(nil)

// start notes the window's size and position as it opens.
func (f *frame) start() {
	w := f.w
	width, height := f.Window.Size()
	w.app.mu.Lock()
	defer w.app.mu.Unlock()
	w.size = [2]int{width, height}
	if s, ok := f.Window.(sizer); ok {
		if x, y, err := s.Position(); err == nil {
			w.at, w.atKnown = [2]int{x, y}, true
		}
	}
}

func (f *frame) Poll(timeout time.Duration) []window.Event {
	f.w.app.open()
	f.retitle()
	f.apply()
	evs := f.Window.Poll(timeout)
	f.retitle()
	f.apply()
	return f.look(evs)
}

// apply does what the app asked of the window since it last did.
func (f *frame) apply() {
	w := f.w
	w.app.mu.Lock()
	ops := w.ops
	w.ops = nil
	w.app.mu.Unlock()
	s, ok := f.Window.(sizer)
	if !ok {
		return
	}
	for _, op := range ops {
		if err := op(s); err != nil && !errors.Is(err, window.ErrUnsupported) {
			w.app.report(fmt.Errorf("desktop: window: %w", err))
		}
	}
}

// look notes the window's new size and position and asks OnBeforeClose
// whether it closes as the user asks, leaving out the Close if not.
func (f *frame) look(evs []window.Event) []window.Event {
	w := f.w
	mu := &w.app.mu
	out := evs[:0]
	for _, e := range evs {
		switch e.Kind {
		case window.Close:
			if ask := w.opt.OnBeforeClose; ask != nil {
				// The page's goroutine asks, once at a time, while the
				// window goes on.
				mu.Lock()
				asking := w.asking
				w.asking = true
				mu.Unlock()
				if !asking {
					w.Do(func(*page.Page) {
						if !ask(w.ctx) {
							w.Close()
						}
						mu.Lock()
						w.asking = false
						mu.Unlock()
					})
				}
				continue
			}
		case window.Resize:
			mu.Lock()
			w.size = [2]int{e.Width, e.Height}
			mu.Unlock()
		case window.Move:
			mu.Lock()
			w.at, w.atKnown = [2]int{int(e.X), int(e.Y)}, true
			mu.Unlock()
		}
		out = append(out, e)
	}
	return out
}

// retitle gives the window the title the app last set, if it changed.
func (f *frame) retitle() {
	w := f.w
	w.app.mu.Lock()
	title, retitle := w.title, w.retitle
	w.retitle = false
	w.app.mu.Unlock()
	if retitle {
		f.Window.SetTitle(title)
	}
}

// SetTitle leaves the window's title as the app has it, whatever the
// page's.
func (f *frame) SetTitle(string) error { return nil }

// Wake wakes the window's goroutine waiting for the window's events.
func (f *frame) Wake() {
	if w, ok := f.Window.(interface{ Wake() }); ok {
		w.Wake()
	}
}

func (f *frame) Handle() (window.Handle, error) {
	if hw, ok := f.Window.(interface{ Handle() (window.Handle, error) }); ok {
		return hw.Handle()
	}
	return window.Handle{}, window.ErrUnsupported
}

func (f *frame) SetFullscreen(on bool) error {
	if fw, ok := f.Window.(interface{ SetFullscreen(bool) error }); ok {
		return fw.SetFullscreen(on)
	}
	return window.ErrUnsupported
}
