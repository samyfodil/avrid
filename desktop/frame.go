package desktop

import (
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/window"
)

// frame is the app's window as its browser sees it: titled by the app
// rather than by the page, the title set on the window's goroutine, which
// SetTitle wakes.
type frame struct {
	browser.Window
	app *App
}

func (f *frame) Poll(timeout time.Duration) []window.Event {
	f.retitle()
	evs := f.Window.Poll(timeout)
	f.retitle()
	return evs
}

// retitle gives the window the title the app last set, if it changed.
func (f *frame) retitle() {
	a := f.app
	a.mu.Lock()
	title, retitle := a.title, a.retitle
	a.retitle = false
	a.mu.Unlock()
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
