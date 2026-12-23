package desktop

import (
	"errors"
	"fmt"
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/host"
)

// frame is a window of the app as its browser sees it: titled, sized and
// moved by the app rather than by the page, on the window's goroutine,
// which the app wakes for it, and closed once the app lets it. The
// windows NewWindow asks for open there too.
type frame struct {
	browser.Window
	w *Window
	// menuGen is the app's menu's generation the window has.
	menuGen int
}

// sizer is what the app asks of its window besides what the browser
// does, as a *host.Window does it. A window that is not one, as a
// test's, does none of it.
type sizer interface {
	SetSize(width, height int) error
	SetMinSize(width, height int) error
	SetMaxSize(width, height int) error
	Position() (x, y int, err error)
	SetPosition(x, y int) error
	Center() error
	Minimize() error
	ToggleMaximize() error
	StartMove() error
	StartResize(edge host.Edge) error
}

var _ sizer = (*host.Window)(nil)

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

func (f *frame) Poll(timeout time.Duration) []host.Event {
	f.w.app.open()
	f.w.app.lookTrays()
	f.remenu()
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
		if err := op(s); err != nil && !errors.Is(err, host.ErrUnsupported) {
			w.app.report(fmt.Errorf("desktop: window: %w", err))
		}
	}
}

// look notes the window's new size and position and asks OnBeforeClose
// whether it closes as the user asks, leaving out the Close if not.
func (f *frame) look(evs []host.Event) []host.Event {
	w := f.w
	mu := &w.app.mu
	out := evs[:0]
	for _, e := range evs {
		switch e.Kind {
		case host.Close:
			w.ask()
			continue
		case host.Menu:
			w.choose(e.Item)
			continue
		case host.Drop:
			w.dropped(e)
		case host.Resize:
			mu.Lock()
			w.size = [2]int{e.Width, e.Height}
			mu.Unlock()
		case host.Move:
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

func (f *frame) Handle() (host.Handle, error) {
	if hw, ok := f.Window.(interface{ Handle() (host.Handle, error) }); ok {
		return hw.Handle()
	}
	return host.Handle{}, host.ErrUnsupported
}

// StartDrag hands the page's drag the mouse takes out of the window to
// the window system, as host.Window.StartDrag does.
func (f *frame) StartDrag(d host.DragData, allowed string) error {
	if dw, ok := f.Window.(interface {
		StartDrag(host.DragData, string) error
	}); ok {
		return dw.StartDrag(d, allowed)
	}
	return host.ErrUnsupported
}

func (f *frame) SetFullscreen(on bool) error {
	if fw, ok := f.Window.(interface{ SetFullscreen(bool) error }); ok {
		return fw.SetFullscreen(on)
	}
	return host.ErrUnsupported
}
