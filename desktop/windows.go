package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
	wjs "github.com/samyfodil/warp/js"
)

// WindowOptions configure a window of the app.
type WindowOptions struct {
	// Title is the window's title.
	Title string
	// Width and Height are the window's size, px (0: 1024×768).
	Width, Height int
	// MinWidth, MinHeight, MaxWidth and MaxHeight bound the size the user
	// can give the window, px (0: no bound).
	MinWidth, MinHeight, MaxWidth, MaxHeight int
	// Frameless opens the window with no title bar or borders of the
	// system's, the page filling all of it, as host.Options.Frameless
	// has it: the page draws its own, whose mousedown listeners call
	// StartMove and StartResize, as runtime.WindowStartMove and
	// WindowStartResize do from scripts.
	Frameless bool
	// URL is the frontend's page the window shows: a path from the root
	// of Origin, with its query, "/" if empty.
	URL string
	// OnBeforeClose is called as the user asks to close the window, with
	// its close button or the system's shortcut for it, and the window
	// stays open if it returns true: to ask the user first, or to hide
	// it. It runs on the page's goroutine, as OnDomReady does. Close
	// closes the window without asking.
	OnBeforeClose func(ctx context.Context) (prevent bool)
	// OnDrop is called as the user drops data from another program on
	// the window, at (x, y) in it: the paths of the files dropped, and
	// the text, link and HTML, as the page's dataTransfer has them. It
	// runs on the page's goroutine, as OnBeforeClose does, as well as
	// the page getting the drop, and runtime.OnDrop's callbacks.
	OnDrop func(ctx context.Context, x, y float64, data DragData)
	// OnPrint is called as the window's page prints, as Options.OnPrint
	// has it.
	OnPrint func(ctx context.Context)
}

// A Window is a window of the app: its first, which Run opens and the
// App's own window methods act on, or one NewWindow opens. Each shows a
// page of the frontend, with the same bound methods; the events Go emits
// go to all, and those one emits to the others too. Its methods are
// safe to call from any goroutine: the window does what they ask once
// it next looks, as it opens if it has not.
type Window struct {
	app  *App
	opt  WindowOptions
	sink *sink
	// ctx is the context of the window's hooks and bound methods' calls,
	// once it opens.
	ctx context.Context

	// The rest is the app's mu's. tab is the window's tab and frame its
	// window, while it is open, and early what Do and DoJS had its tab do
	// before.
	tab   *browser.Tab
	frame *frame
	early []func(*browser.Tab)
	// title is its title, and retitle set until the window has it.
	title   string
	retitle bool
	// ops are what the app asked of the window since it last looked, and
	// size and at what it was last; at is known once the window tells.
	ops     []func(sizer) error
	size    [2]int
	at      [2]int
	atKnown bool
	// closed is set once Close was called or the window has closed, and
	// asking while OnBeforeClose is asked.
	closed, asking bool
}

type windowKey struct{}

// WindowFromContext is the window whose page ctx is of, nil if none: the
// context of a bound method's call, of OnDomReady and of OnBeforeClose.
func WindowFromContext(ctx context.Context) *Window {
	w, _ := ctx.Value(windowKey{}).(*Window)
	return w
}

// newWindow is a window of the app with opt, yet to open.
func (a *App) newWindow(opt WindowOptions) *Window {
	if opt.Width <= 0 || opt.Height <= 0 {
		opt.Width, opt.Height = 1024, 768
	}
	opt.MinWidth, opt.MinHeight = max(opt.MinWidth, 0), max(opt.MinHeight, 0)
	opt.MaxWidth, opt.MaxHeight = max(opt.MaxWidth, 0), max(opt.MaxHeight, 0)
	if !strings.HasPrefix(opt.URL, "/") {
		opt.URL = "/" + opt.URL
	}
	w := &Window{app: a, opt: opt, sink: a.events.sink(), title: opt.Title, size: [2]int{opt.Width, opt.Height}}
	if opt.MinWidth > 0 || opt.MinHeight > 0 {
		w.SetMinSize(opt.MinWidth, opt.MinHeight)
	}
	if opt.MaxWidth > 0 || opt.MaxHeight > 0 {
		w.SetMaxSize(opt.MaxWidth, opt.MaxHeight)
	}
	return w
}

// Window is the app's first window, which Run opens.
func (a *App) Window() *Window { return a.main }

// NewWindow opens another window of the app, showing the frontend's page
// at opt.URL: as the app next looks if it runs, else once Run has opened
// the first. Closing it closes it alone; closing the first quits the
// app, closing the others. Once the app has quit, it opens none.
func (a *App) NewWindow(opt WindowOptions) *Window {
	w := a.newWindow(opt)
	a.mu.Lock()
	if a.ending {
		w.closed = true
		a.mu.Unlock()
		a.events.drop(w.sink)
		return w
	}
	a.opening = append(a.opening, w)
	f := a.main.frame
	a.mu.Unlock()
	if f != nil {
		f.Wake()
	}
	return w
}

// open opens the windows NewWindow asked for, on the goroutine their
// events come to, once the first is open.
func (a *App) open() {
	a.mu.Lock()
	if a.main.tab == nil || len(a.opening) == 0 {
		a.mu.Unlock()
		return
	}
	ws := a.opening
	a.opening = nil
	a.mu.Unlock()
	for _, w := range ws {
		if err := a.openWindow(w); err != nil {
			a.report(fmt.Errorf("desktop: window %q: %w", w.opt.Title, err))
			w.gone()
		}
	}
}

// openWindow opens w and runs it beside the app's other windows.
func (a *App) openWindow(w *Window) error {
	a.mu.Lock()
	closed := w.closed || a.ending
	a.mu.Unlock()
	if closed {
		w.gone()
		return nil
	}
	win, err := a.openNative(w.native())
	if err != nil {
		return err
	}
	a.showIcon(win)
	w.ctx = context.WithValue(a.ctx, windowKey{}, w)
	f := &frame{Window: win, w: w}
	f.start()
	t, err := a.main.tab.NewTab(f, a.tabOptions(w))
	if err != nil {
		closeNative(win)
		return err
	}
	a.mu.Lock()
	w.tab, w.frame = t, f
	early := w.early
	w.early = nil
	a.windows = append(a.windows, w)
	a.mu.Unlock()
	for _, fn := range early {
		fn(t)
	}
	w.sink.started(func(fn func()) { t.Do(func(*page.Page) { fn() }) })
	a.ws.Add(t, Origin+w.opt.URL, func(err error) {
		if err != nil {
			a.report(fmt.Errorf("desktop: window %q: %w", w.opt.Title, err))
		}
		w.gone()
		closeNative(win)
	})
	return nil
}

// nativeWindow opens a window of the system's.
func nativeWindow(opt host.Options) (browser.Window, error) { return host.OpenWith(opt) }

// native is what the system's window for w opens with.
func (w *Window) native() host.Options {
	return host.Options{Title: w.opt.Title, Width: w.opt.Width, Height: w.opt.Height, Frameless: w.opt.Frameless}
}

// closeNative closes a window nativeWindow opened.
func closeNative(win browser.Window) {
	if c, ok := win.(interface{ Close() error }); ok {
		c.Close()
	}
}

// gone forgets the window, which has closed or will not open.
func (w *Window) gone() {
	a := w.app
	a.mu.Lock()
	w.closed, w.tab, w.frame, w.early = true, nil, nil, nil
	for i, x := range a.windows {
		if x == w {
			a.windows = append(a.windows[:i], a.windows[i+1:]...)
			break
		}
	}
	a.mu.Unlock()
	a.events.drop(w.sink)
}

// endAll closes the app's other windows as the first has closed.
func (a *App) endAll() {
	a.mu.Lock()
	a.ending = true
	var tabs []*browser.Tab
	for _, w := range a.windows {
		tabs = append(tabs, w.tab)
	}
	a.mu.Unlock()
	for _, t := range tabs {
		t.Stop()
	}
}

// dropped hands what the user dropped on the window to OnDrop, on the
// page's goroutine, and to runtime.OnDrop's callbacks.
func (w *Window) dropped(e host.Event) {
	d := DragData{Items: slices.Clone(e.Items), Files: slices.Clone(e.Paths)}
	if fn := w.opt.OnDrop; fn != nil {
		w.Do(func(*page.Page) { fn(w.ctx, e.X, e.Y, d) })
	}
	items := make([]any, len(d.Items))
	for i, it := range d.Items {
		items[i] = map[string]any{"type": it.Type, "data": it.Data}
	}
	files := make([]any, len(d.Files))
	for i, f := range d.Files {
		files[i] = f
	}
	data, err := js.Copy(map[string]any{"x": e.X, "y": e.Y, "items": items, "files": files})
	if err != nil {
		w.app.report(fmt.Errorf("desktop: drop: %w", err))
		return
	}
	w.sink.send(dropEvent, data)
}

// dropEvent is the event runtime.OnDrop listens to.
const dropEvent = "avrid:drop"

// ask asks to close the window, as its close button does: it closes once
// OnBeforeClose, which the page's goroutine asks, one ask at a time,
// while the window goes on, lets it.
func (w *Window) ask() {
	ask := w.opt.OnBeforeClose
	if ask == nil {
		w.Close()
		return
	}
	mu := &w.app.mu
	mu.Lock()
	asking := w.asking
	w.asking = true
	mu.Unlock()
	if asking {
		return
	}
	w.Do(func(*page.Page) {
		if !ask(w.ctx) {
			w.Close()
		}
		mu.Lock()
		w.asking = false
		mu.Unlock()
	})
}

// Close closes the window without asking OnBeforeClose; closing the
// app's first quits the app.
func (w *Window) Close() {
	a := w.app
	if w == a.main {
		a.Quit()
		return
	}
	a.mu.Lock()
	w.closed = true
	t := w.tab
	a.mu.Unlock()
	if t != nil {
		t.Stop()
	}
}

// SetTitle sets the window's title.
func (w *Window) SetTitle(title string) {
	a := w.app
	a.mu.Lock()
	w.title, w.retitle = title, true
	f := w.frame
	a.mu.Unlock()
	if f != nil {
		f.Wake()
	}
}

// Title is the window's title, as it was last set.
func (w *Window) Title() string {
	w.app.mu.Lock()
	defer w.app.mu.Unlock()
	return w.title
}

// SetSize asks for the window to be width×height px, within its bounds;
// a window manager may give it another size.
func (w *Window) SetSize(width, height int) {
	w.do(func(s sizer) error { return s.SetSize(width, height) })
}

// Size is the window's size, px, as it was last: its options' before it
// opens.
func (w *Window) Size() (width, height int) {
	w.app.mu.Lock()
	defer w.app.mu.Unlock()
	return w.size[0], w.size[1]
}

// SetMinSize and SetMaxSize bound the size the user can give the window,
// px, 0 for no bound, as its options' MinWidth and the others do.
func (w *Window) SetMinSize(width, height int) {
	w.do(func(s sizer) error { return s.SetMinSize(width, height) })
}

func (w *Window) SetMaxSize(width, height int) {
	w.do(func(s sizer) error { return s.SetMaxSize(width, height) })
}

// Position is where the window was last: the top left corner of its
// frame, from the top left corner of the main screen, px (points on
// macOS). It is not known, ok false, before the window opens, or on
// Wayland, which tells programs no positions, and so does not move them
// either.
func (w *Window) Position() (x, y int, ok bool) {
	w.app.mu.Lock()
	defer w.app.mu.Unlock()
	return w.at[0], w.at[1], w.atKnown
}

// SetPosition moves the window to (x, y), as Position has it.
func (w *Window) SetPosition(x, y int) {
	w.do(func(s sizer) error { return s.SetPosition(x, y) })
}

// Center moves the window to the middle of its screen.
func (w *Window) Center() {
	w.do(func(s sizer) error { return s.Center() })
}

// Minimize minimizes the window.
func (w *Window) Minimize() {
	w.do(func(s sizer) error { return s.Minimize() })
}

// ToggleMaximize maximizes the window, or gives it back the size and
// place it had: macOS's zoom.
func (w *Window) ToggleMaximize() {
	w.do(func(s sizer) error { return s.ToggleMaximize() })
}

// Edge is the edges a window is resized from, one or a corner's two.
type Edge = host.Edge

const (
	EdgeTop    = host.EdgeTop
	EdgeBottom = host.EdgeBottom
	EdgeLeft   = host.EdgeLeft
	EdgeRight  = host.EdgeRight
)

// StartMove has the system move the window as the pointer moves until
// the main mouse button is released, as dragging its title bar does: for
// a frameless window's own title bar, called from the page's mousedown
// listener there, the button still held, as host.Window.StartMove has
// it. The page gets the button's mouseup at once.
func (w *Window) StartMove() {
	w.do(func(s sizer) error { return s.StartMove() })
}

// StartResize has the system resize the window from edge as the pointer
// moves, as StartMove moves it.
func (w *Window) StartResize(edge Edge) {
	w.do(func(s sizer) error { return s.StartResize(edge) })
}

// do has the window do op once it next looks.
func (w *Window) do(op func(sizer) error) {
	a := w.app
	a.mu.Lock()
	w.ops = append(w.ops, op)
	f := w.frame
	a.mu.Unlock()
	if f != nil {
		f.Wake()
	}
}

// Do has the window's page's goroutine run fn with the document shown,
// as soon as it next looks: how Go changes the document from another
// goroutine. fn runs only while the window is open, those called before
// it opens once it has.
func (w *Window) Do(fn func(p *page.Page)) { w.onTab(func(t *browser.Tab) { t.Do(fn) }) }

// DoJS has the window's page's goroutine run fn with the script runtime of
// the document shown, as Do runs fn with the document, and as
// browser.Tab.DoJS does: for CPU profiles, heap snapshots and heap
// statistics.
func (w *Window) DoJS(fn func(r *wjs.Runtime)) { w.onTab(func(t *browser.Tab) { t.DoJS(fn) }) }

// onTab runs fn with the window's tab now, or once the window opens.
func (w *Window) onTab(fn func(t *browser.Tab)) {
	a := w.app
	a.mu.Lock()
	t := w.tab
	if t == nil && !w.closed {
		w.early = append(w.early, fn)
	}
	a.mu.Unlock()
	if t != nil {
		fn(t)
	}
}

// DragData and DragItem are what a drop carries, as package window has
// them.
type (
	DragData = window.DragData
	DragItem = window.DragItem
)
