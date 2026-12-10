// Package window opens a native window that shows RGBA pixels and reports
// the user's input, for showing pages avrid renders.
//
// It talks to the system with no cgo: on Linux the X11 or Wayland protocol
// over the server's socket, with libxkbcommon loaded for Wayland's keyboard
// layouts; on macOS AppKit and Core Graphics, called through the
// Objective-C runtime; on Windows the Win32 API.
//
// macOS and Windows deliver a window's events to the thread that made it,
// so a program opens and uses its windows from its main goroutine, which
// the package keeps on the main thread there.
package window

import (
	"errors"
	"fmt"
	"image"
	"os"
	"time"

	"github.com/samyfodil/avrid/panics"
)

// goSafe runs fn on a goroutine of its own, printing what it panics with,
// if it does, as the window's protocol errors are, rather than ending the
// process; a window whose events fn read closes.
func goSafe(fn func()) {
	panics.Go(fn, func(err error) { fmt.Fprintln(os.Stderr, "window:", err) })
}

// Kind is what an Event reports.
type Kind uint8

const (
	// Close is the user asking to close the window.
	Close Kind = iota + 1
	// Resize is the window's size changing to Width×Height.
	Resize
	// Expose is part of the window needing to be shown again.
	Expose
	// MouseMove is the pointer moving to (X, Y).
	MouseMove
	// MouseLeave is the pointer leaving the window.
	MouseLeave
	// MouseDown and MouseUp are Button pressed and released at (X, Y).
	MouseDown
	MouseUp
	// Wheel is the wheel turned at (X, Y) by DX, DY px.
	Wheel
	// KeyDown and KeyUp are a key pressed and released: Key its DOM key
	// value, as "a", "A" or "Enter", and Code its physical key, as "KeyA".
	KeyDown
	KeyUp
	// Focus and Blur are the window gaining and losing the keyboard.
	Focus
	Blur
	// Hidden is the window no longer seen, minimized or, where the
	// system tells, covered; Visible is it seen again.
	Hidden
	Visible
	// DragOver is files from another program dragged over the window to
	// (X, Y), Paths their paths; DragLeave is them dragged out of it,
	// and Drop them dropped at (X, Y).
	DragOver
	DragLeave
	Drop
	// Windowed is the window taken out of fullscreen by the user or the
	// system rather than by SetFullscreen.
	Windowed
)

// Event is input to the window, or a change to it.
type Event struct {
	Kind Kind
	// X and Y are the pointer's position in the window, px.
	X, Y float64
	// Button is the mouse button numbered as the DOM's: 0 the main one,
	// 1 the middle, 2 the secondary, 3 back and 4 forward.
	Button int
	// Clicks is how many presses in a row a MouseDown is, 2 for the
	// second of a double click, or 0 to count them as Chrome does: a
	// press of the same button with the same modifiers within 500ms and
	// 2px of the last repeats it, up to 3.
	Clicks int
	// DX and DY are how far the wheel scrolls, px.
	DX, DY float64
	// Width and Height are the window's new size.
	Width, Height int
	Key, Code     string
	Mods          Mods
	Paths         []string
}

// Mods are the modifier keys held.
type Mods struct{ Alt, Ctrl, Meta, Shift bool }

// ErrUnsupported is the error Open returns where the package has no
// window system yet.
var ErrUnsupported = errors.New("window: not supported on this system yet")

// Window is a top-level native window.
type Window struct {
	b   backend
	evs []Event
}

// backend is a window system's window.
type backend interface {
	poll(timeout time.Duration, into []Event) []Event
	show(img *image.RGBA, at image.Point) error
	setTitle(title string) error
	setCursor(c string) error
	setFullscreen(on bool) error
	size() (width, height int)
	close() error
	wake()
}

// Open makes a width×height window titled title and shows it.
func Open(title string, width, height int) (*Window, error) {
	b, err := open(title, width, height)
	if err != nil {
		return nil, err
	}
	return &Window{b: b}, nil
}

// Poll returns the events that have happened since it was last called,
// in order, waiting up to timeout for one if none has, or as long as it
// takes if timeout is negative. The slice is reused by the next call.
// Once the window system goes away it returns a Close event.
func (w *Window) Poll(timeout time.Duration) []Event {
	w.evs = w.b.poll(timeout, w.evs[:0])
	return w.evs
}

// Show draws img onto the window, the pixel of img at at in its top left
// corner, and the window's background color where img does not reach.
// img's pixels are taken as opaque.
func (w *Window) Show(img *image.RGBA, at image.Point) error { return w.b.show(img, at) }

// SetTitle sets the window's title.
func (w *Window) SetTitle(title string) error { return w.b.setTitle(title) }

// SetCursor shows the mouse cursor CSS keyword c over the window, or the
// arrow for one the window system has no shape for.
func (w *Window) SetCursor(c string) error { return w.b.setCursor(c) }

// SetFullscreen makes the window fill its screen, with no decorations,
// or puts it back as it was. Its new size comes as a Resize event.
func (w *Window) SetFullscreen(on bool) error { return w.b.setFullscreen(on) }

// Size is the window's size, px.
func (w *Window) Size() (width, height int) { return w.b.size() }

// Wake makes a Poll waiting for events return at once, with what has
// happened by then, maybe nothing. It is safe to call from any goroutine,
// for one that has the window's goroutine do something to wake it.
func (w *Window) Wake() { w.b.wake() }

// Close destroys the window.
func (w *Window) Close() error { return w.b.close() }

// wakeChan wakes a pollChan waiting on wake.
func wakeChan(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

// pollChan is poll over a channel of events, closed when the window
// system goes away, which a send on wake also ends.
func pollChan(ch <-chan Event, wake <-chan struct{}, timeout time.Duration, into []Event) []Event {
	if timeout != 0 {
		var wait <-chan time.Time
		if timeout > 0 {
			t := time.NewTimer(timeout)
			defer t.Stop()
			wait = t.C
		}
		select {
		case e, ok := <-ch:
			if !ok {
				return append(into, Event{Kind: Close})
			}
			into = append(into, e)
		case <-wake:
		case <-wait:
			return into
		}
	}
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return append(into, Event{Kind: Close})
			}
			into = append(into, e)
		default:
			return into
		}
	}
}
