// Package host is avrid's native host: windows that show RGBA pixels and
// report the user's input, for showing pages avrid renders, and the
// system's dialogs, clipboard, menus and tray. Its event and handle types
// are those of package window, which programs with no native window use.
//
// It talks to the system with no cgo: on Linux the X11 or Wayland protocol
// over the server's socket, with libxkbcommon loaded for Wayland's keyboard
// layouts; on macOS AppKit and Core Graphics, called through the
// Objective-C runtime; on Windows the Win32 API.
//
// macOS and Windows deliver a window's events to the thread that made it,
// so a program opens and uses its windows from its main goroutine, which
// the package keeps on the main thread there.
package host

import (
	"fmt"
	"image"
	"os"
	"sync/atomic"
	"time"

	"github.com/samyfodil/avrid/panics"
)

// goSafe runs fn on a goroutine of its own, printing what it panics with,
// if it does, as the window's protocol errors are, rather than ending the
// process; a window whose events fn read closes.
func goSafe(fn func()) {
	panics.Go(fn, func(err error) { fmt.Fprintln(os.Stderr, "window:", err) })
}

// Window is a top-level native window.
type Window struct {
	b      backend
	evs    []Event
	closed bool
	menu   *menuState
	// min and max are the sizes SetMinSize and SetMaxSize set.
	min, max [2]int
	// down is the main button's MouseDown while it is held, and dragged
	// set once StartMove or StartResize took it, which give its MouseUp,
	// ups, to the next Poll.
	down    Event
	dragged bool
	ups     []Event
}

// backend is a window system's window.
type backend interface {
	poll(timeout time.Duration, into []Event) []Event
	show(img *image.RGBA, at image.Point) error
	setTitle(title string) error
	setIcon(img *image.NRGBA) error
	setCursor(c string) error
	setFullscreen(on bool) error
	size() (width, height int)
	setSize(width, height int) error
	setSizeLimits(min, max [2]int) error
	position() (x, y int, err error)
	setPosition(x, y int) error
	center() error
	close() error
	wake()
	// setMenu shows a menu bar of items, their numbers those walkMenu
	// gives them, which its Menu events' Items are.
	setMenu(items []MenuItem) error
	// do does what an item of role does but give the window keys.
	do(role Role) error
	// drag hands the window to the window system to resize from edge as
	// the pointer moves, with the main button held, or to move for edge 0.
	drag(edge Edge) error
	// dragOut hands the window system a drag of o out of the window, for
	// the operations ops allows, with the main button held, ending it
	// with a DragEnd event.
	dragOut(o offer, ops int) error
}

// Options are what OpenWith opens a window with.
type Options struct {
	Title string
	// Width and Height are its size, px.
	Width, Height int
	// Frameless leaves out the system's title bar and borders, the
	// window's pixels filling all of it: the program draws its own, and
	// moves and resizes it with StartMove and StartResize. macOS keeps
	// the rounded corners, the shadow and the resizing from the edges,
	// and Windows the snapping and the resizing from the edges, but not
	// the shadow; on Linux the window manager or compositor gives what
	// it gives a window with no decorations, often nothing.
	Frameless bool
}

// Open makes a width×height window titled title and shows it.
func Open(title string, width, height int) (*Window, error) {
	return OpenWith(Options{Title: title, Width: width, Height: height})
}

// OpenWith makes a window with opt and shows it.
func OpenWith(opt Options) (*Window, error) {
	b, err := open(opt)
	if err != nil {
		return nil, err
	}
	openWindows.Add(1)
	return &Window{b: b}, nil
}

// Edge is the edges a window is resized from, one or a corner's two.
type Edge uint8

const (
	EdgeTop Edge = 1 << iota
	EdgeBottom
	EdgeLeft
	EdgeRight
)

// StartMove has the window system move the window as the pointer moves
// until the main mouse button is released, as dragging its title bar
// does: for a frameless window's own title bar, called on the MouseDown
// of the main button over it. With the button not held it does nothing.
// The window system takes the pointer meanwhile, so Poll returns the
// MouseUp at once.
func (w *Window) StartMove() error { return w.startDrag(0) }

// StartResize has the window system resize the window from edge, as
// dragging its border there does, the way StartMove moves it. AppKit has
// no such drag, so on macOS the package resizes the window itself as its
// pointer events come.
func (w *Window) StartResize(edge Edge) error {
	if edge == 0 || edge > EdgeTop|EdgeBottom|EdgeLeft|EdgeRight || edge&(EdgeTop|EdgeBottom) == EdgeTop|EdgeBottom ||
		edge&(EdgeLeft|EdgeRight) == EdgeLeft|EdgeRight {
		return fmt.Errorf("window: no edge %d to resize from", edge)
	}
	return w.startDrag(edge)
}

func (w *Window) startDrag(edge Edge) error {
	if err := w.b.drag(edge); err != nil {
		return err
	}
	if w.down.Kind == MouseDown && !w.dragged {
		w.dragged = true
		up := w.down
		up.Kind = MouseUp
		w.ups = append(w.ups, up)
	}
	return nil
}

// ToggleMaximize maximizes the window, or gives it back the size and
// place it had: macOS's zoom.
func (w *Window) ToggleMaximize() error { return w.b.do(Maximize) }

// openWindows is how many windows are open.
var openWindows atomic.Int32

// Poll returns the events that have happened since it was last called,
// in order, waiting up to timeout for one if none has, or as long as it
// takes if timeout is negative. The slice is reused by the next call.
// Once the window system goes away it returns a Closed event.
//
// While more than one window is open, it also stops waiting, returning
// no events, as another gets events or is woken, so that the goroutine
// their events come to, which is one for all on macOS and Windows, can
// wait for them all with one: it then polls the others with no wait.
func (w *Window) Poll(timeout time.Duration) []Event {
	given := len(w.ups)
	if given > 0 {
		timeout = 0
	}
	w.evs = w.b.poll(timeout, append(w.evs[:0], w.ups...))
	w.ups = w.ups[:0]
	if w.menu != nil {
		w.evs = w.chosen(w.evs)
	}
	return w.dragUps(w.evs, given)
}

// dragUps notes the main button's presses, for StartMove and StartResize,
// in the events after the first given, which are the releases they gave,
// and leaves out the release of a press they took, should the window
// system give it too.
func (w *Window) dragUps(evs []Event, given int) []Event {
	out := evs[:given]
	for _, e := range evs[given:] {
		if e.Button == 0 {
			switch e.Kind {
			case MouseDown:
				w.down, w.dragged = e, false
			case MouseUp:
				dragged := w.dragged
				w.down, w.dragged = Event{}, false
				if dragged {
					continue
				}
			}
		}
		out = append(out, e)
	}
	return out
}

// Show draws img onto the window, the pixel of img at at in its top left
// corner, and the window's background color where img does not reach.
// img's pixels are taken as opaque.
func (w *Window) Show(img *image.RGBA, at image.Point) error { return w.b.show(img, at) }

// SetTitle sets the window's title.
func (w *Window) SetTitle(title string) error { return w.b.setTitle(title) }

// SetIcon sets the window's icon, img scaled to the sizes the system
// shows it at, square: on Windows in its title bar, the taskbar and the
// window switcher; on X11 as _NET_WM_ICON, which window managers and
// panels show; on Wayland through the xdg-toplevel-icon-v1 protocol,
// where the compositor has it, and not at all where it has not. On macOS
// it is the app's icon, in the Dock, which all its windows share. A nil
// img gives the window back the icon the system gives it.
func (w *Window) SetIcon(img image.Image) error {
	if img == nil {
		return w.b.setIcon(nil)
	}
	return w.b.setIcon(iconImage(img))
}

// SetCursor shows the mouse cursor CSS keyword c over the window, or the
// arrow for one the window system has no shape for.
func (w *Window) SetCursor(c string) error { return w.b.setCursor(c) }

// SetFullscreen makes the window fill its screen, with no decorations,
// or puts it back as it was. Its new size comes as a Resize event.
func (w *Window) SetFullscreen(on bool) error { return w.b.setFullscreen(on) }

// Size is the window's size, px.
func (w *Window) Size() (width, height int) { return w.b.size() }

// SetSize asks for the window's size to be width×height px, as
// SetMinSize and SetMaxSize allow. The size it takes comes as a Resize
// event: a window manager may choose another.
func (w *Window) SetSize(width, height int) error {
	return w.b.setSize(bound(width, w.min[0], w.max[0]), bound(height, w.min[1], w.max[1]))
}

// SetMinSize and SetMaxSize set the smallest and largest sizes the user
// can give the window, px, 0 for no bound, resizing it into them.
func (w *Window) SetMinSize(width, height int) error {
	w.min = [2]int{max(width, 0), max(height, 0)}
	return w.limit()
}

func (w *Window) SetMaxSize(width, height int) error {
	w.max = [2]int{max(width, 0), max(height, 0)}
	return w.limit()
}

// limit has the window system keep the window's size within min and max,
// and resizes it into them.
func (w *Window) limit() error {
	if err := w.b.setSizeLimits(w.min, w.max); err != nil {
		return err
	}
	if ww, wh := w.b.size(); ww > 0 && wh > 0 {
		if bw, bh := bound(ww, w.min[0], w.max[0]), bound(wh, w.min[1], w.max[1]); bw != ww || bh != wh {
			return w.b.setSize(bw, bh)
		}
	}
	return nil
}

// bound is n within lo and hi, 0 for no bound.
func bound(n, lo, hi int) int {
	if hi > 0 {
		n = min(n, hi)
	}
	return max(n, lo, 1)
}

// Position is where the window is: the top left corner of its frame, title
// bar and borders included, from the top left corner of the main screen,
// in the units of its size. Wayland tells a program no positions, so it,
// SetPosition and Center return ErrUnsupported there.
func (w *Window) Position() (x, y int, err error) { return w.b.position() }

// SetPosition moves the window to (x, y), as Position has it.
func (w *Window) SetPosition(x, y int) error { return w.b.setPosition(x, y) }

// Center moves the window to the middle of its screen.
func (w *Window) Center() error { return w.b.center() }

// Wake makes a Poll waiting for events return at once, with what has
// happened by then, maybe nothing. It is safe to call from any goroutine,
// for one that has the window's goroutine do something to wake it.
func (w *Window) Wake() { w.b.wake() }

// Close destroys the window. Closing the program's last on X11 hands what
// the program copied to the clipboard manager, if one runs, to keep once
// the program has gone.
func (w *Window) Close() error {
	last := false
	if !w.closed {
		w.closed = true
		last = openWindows.Add(-1) == 0
	}
	err := w.b.close()
	if last {
		keepClipboard()
	}
	return err
}

// stir is signalled as a window whose events come on a goroutine of its
// own, an X11 or Wayland one, gets events or is woken, for pollChan to
// stop waiting while more than one window is open.
var stir = make(chan struct{}, 1)

func stirred() { wakeChan(stir) }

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
		var others <-chan struct{}
		if openWindows.Load() > 1 {
			others = stir
		}
		select {
		case e, ok := <-ch:
			if !ok {
				return append(into, Event{Kind: Closed})
			}
			into = append(into, e)
		case <-wake:
		case <-others:
		case <-wait:
			return into
		}
	}
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return append(into, Event{Kind: Closed})
			}
			into = append(into, e)
		default:
			return into
		}
	}
}
