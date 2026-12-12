package desktop

import (
	"errors"
	"fmt"
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/window"
)

// frame is the app's window as its browser sees it: titled, sized and
// moved by the app rather than by the page, on the window's goroutine,
// which the app wakes for it, and closed once the app lets it.
type frame struct {
	browser.Window
	app *App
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
	a := f.app
	width, height := f.Window.Size()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.size = [2]int{width, height}
	if s, ok := f.Window.(sizer); ok {
		if x, y, err := s.Position(); err == nil {
			a.at, a.atKnown = [2]int{x, y}, true
		}
	}
}

func (f *frame) Poll(timeout time.Duration) []window.Event {
	f.retitle()
	f.apply()
	evs := f.Window.Poll(timeout)
	f.retitle()
	f.apply()
	return f.look(evs)
}

// apply does what the app asked of the window since it last did.
func (f *frame) apply() {
	a := f.app
	a.mu.Lock()
	ops := a.ops
	a.ops = nil
	a.mu.Unlock()
	s, ok := f.Window.(sizer)
	if !ok {
		return
	}
	for _, op := range ops {
		if err := op(s); err != nil && !errors.Is(err, window.ErrUnsupported) {
			a.report(fmt.Errorf("desktop: window: %w", err))
		}
	}
}

// look notes the window's new size and position and asks OnBeforeClose
// whether it closes as the user asks, leaving out the Close if not.
func (f *frame) look(evs []window.Event) []window.Event {
	a := f.app
	out := evs[:0]
	for _, e := range evs {
		switch e.Kind {
		case window.Close:
			if a.opt.OnBeforeClose != nil && a.opt.OnBeforeClose(a.ctx) {
				continue
			}
		case window.Resize:
			a.mu.Lock()
			a.size = [2]int{e.Width, e.Height}
			a.mu.Unlock()
		case window.Move:
			a.mu.Lock()
			a.at, a.atKnown = [2]int{int(e.X), int(e.Y)}, true
			a.mu.Unlock()
		}
		out = append(out, e)
	}
	return out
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
