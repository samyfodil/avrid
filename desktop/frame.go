package desktop

import (
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/window"
)

// frame is the app's window as its browser sees it: titled by the app
// rather than by the page, and waited on in slices, so that a title set
// and a quit asked for from Go reach it while it has no events.
type frame struct {
	browser.Window
	app *App
}

// pollSlice is the longest the window is waited on at once.
const pollSlice = 50 * time.Millisecond

func (f *frame) Poll(timeout time.Duration) []window.Event {
	end := time.Now().Add(timeout)
	for {
		a := f.app
		a.mu.Lock()
		title, retitle, quit := a.title, a.retitle, a.quitting
		a.retitle = false
		a.mu.Unlock()
		if retitle {
			f.Window.SetTitle(title)
		}
		wait := pollSlice
		if timeout >= 0 {
			wait = max(min(time.Until(end), pollSlice), 0)
		}
		evs := f.Window.Poll(wait)
		if len(evs) > 0 || quit || timeout >= 0 && !time.Now().Before(end) {
			return evs
		}
	}
}

// SetTitle leaves the window's title as the app has it, whatever the
// page's.
func (f *frame) SetTitle(string) error { return nil }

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
