// Package desktop runs a Go program's web frontend as a desktop app: its
// HTML, CSS and JavaScript in a native window avrid renders, served from
// the program itself, with Go methods the page calls and events going
// both ways between Go and the page.
//
// The frontend is served at Origin. Each of its documents runs the runtime
// script first, before its own scripts: it puts the bound Go methods at
// window.avrid.<path>.<Type>.<Method>, the path being that of their
// package from the root of the bindings, dotted, and none at the root;
// they call Go there and then. The event and window functions are at
// window.runtime.
//
// An app needs no JavaScript of its own: OnDomReady hands Go each
// document as it is parsed, to change and to add the listeners its
// events call, and App.Do runs Go there from elsewhere.
package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/audio"
	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/desktop/glue"
	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/video"
	wjs "github.com/samyfodil/warp/js"
)

// Origin is where the app's frontend is served: a host of localhost,
// which never names a machine on the network, over https, which makes the
// page a secure context whatever the browser holds localhost to be.
const Origin = "https://app.localhost"

// Options configure an App.
type Options struct {
	// Title is the window's title.
	Title string
	// Icon, if set, is the icon of the app's windows: a PNG, JPEG or GIF
	// file, square, scaled to the system's sizes. Windows shows it in
	// their title bars, the taskbar and the window switcher, X11's window
	// managers and panels as theirs, and macOS in the Dock, as the app's;
	// a Wayland compositor shows it only if it has the
	// xdg-toplevel-icon-v1 protocol.
	Icon []byte
	// Width and Height are the window's size, px (0: 1024×768).
	Width, Height int
	// MinWidth, MinHeight, MaxWidth and MaxHeight bound the size the user
	// can give the window, px (0: no bound).
	MinWidth, MinHeight, MaxWidth, MaxHeight int
	// Frameless opens the window with no title bar or borders of the
	// system's, as WindowOptions.Frameless does.
	Frameless bool
	// Assets are the frontend's files, index.html at the root, served at
	// Origin.
	Assets fs.FS
	// Handler, if set, answers the requests to Origin that Assets has no
	// file for, and those of methods other than GET and HEAD.
	Handler http.Handler
	// DevServer, if set, is the URL of the root of a frontend development
	// server, such as Vite's, which serves the frontend in place of
	// Assets; the WebSockets the frontend opens to Origin, such as Vite's
	// for hot module replacement, go to it too. If it is empty, the
	// environment's AVRID_DEV_SERVER gives it, as avrid-desktop dev sets
	// it.
	DevServer string
	// Bind are pointers to the Go values whose exported methods the page
	// calls, through the glue avrid-desktop generate writes for their
	// types.
	Bind []any
	// OnStartup is called once the window is open, before the frontend
	// loads, and OnShutdown once the window has closed. Their context is
	// the app's, which FromContext gives back and which is done once the
	// app has shut down.
	OnStartup  func(ctx context.Context)
	OnShutdown func(ctx context.Context)
	// OnDomReady is called as each of the app's documents has been
	// parsed, before its deferred scripts run and DOMContentLoaded fires,
	// with the document: Go reads and changes it there and adds the
	// listeners its events call, such as a click's, as a script at its
	// end would. It runs on the page's goroutine, as listeners do, so
	// the window waits for it: work that takes long belongs on another
	// goroutine, which gives its results to the page with App.Do.
	OnDomReady func(ctx context.Context, p *page.Page)
	// OnBeforeClose is called as the user asks to close the window, with
	// its close button or the system's shortcut for it, and the window
	// stays open if it returns true: to ask the user first, or to hide
	// it. It runs on the page's goroutine, as OnDomReady does, the window
	// going on meanwhile. Quit closes the window without asking.
	OnBeforeClose func(ctx context.Context) (prevent bool)
	// OnDrop is called as the user drops data from another program on
	// the window, at (x, y) in it: the paths of the files dropped, and
	// the text, link and HTML, as the page's dataTransfer has them. It
	// runs on the page's goroutine, as OnBeforeClose does, as well as
	// the page getting the drop, and runtime.OnDrop's callbacks.
	OnDrop func(ctx context.Context, x, y float64, data DragData)
	// OnPrint is called as the frontend prints with window.print(),
	// between its beforeprint and afterprint events, on the page's
	// goroutine, which waits for it, as OnDrop runs. avrid lays out no
	// pages for a printer: the app prints by its own means, such as a
	// screenshot of the window or a document of its own.
	OnPrint func(ctx context.Context)
	// OnPDF is offered each PDF a window shows, at the top or in a frame,
	// with its URL, before avrid's viewer shows it, on the page's
	// goroutine: it reports whether the app takes it, to show it its own
	// way, such as in the system's viewer, and the viewer's frame then
	// stays empty, as browser.Options.PDF has it.
	OnPDF func(ctx context.Context, url string, body []byte) bool
	// Printer, if set, is handed the print job of each PDF a window's
	// viewer prints, from its print button or Ctrl+P, in place of
	// OnPrint being called, as browser.Options.Printer has it: the app
	// prints its pages by its own means, such as the system's print
	// dialog.
	Printer browser.Printer
	// Notifier shows the notifications the app's pages show, and asks
	// whether their origins may, as browser.Options.Notifier has it: nil
	// shows them as the system's, through package host, the app's own
	// pages at Origin allowed without asking and others asked of the
	// user, as host.RequestNotificationPermission asks.
	Notifier browser.Notifier
	// Menu is the menu bar of the app's windows: nil gives macOS's App,
	// Edit and Window menus there, which a Mac app has, and none
	// elsewhere; an empty one none. On macOS its first menu is the
	// application menu, which the system titles with the app's name.
	// Linux shows no menu bar yet, only taking its items' shortcuts.
	Menu []MenuItem
	// Tray, if set, shows an icon in the system's tray as the app starts;
	// NewTray shows others.
	Tray *TrayOptions
	// Browser are the options of the browser tab that shows the
	// frontend, but for its Fetch, which is the app's. Its bindings,
	// init scripts and Parsed hook come after the app's own. Without a
	// Navigation hook, the window stays at Origin: a navigation to
	// anywhere else is refused. Its HWVideo has videos decode on the
	// system's hardware where it has a decoder, unless it is HWOff, and
	// pages play audio on the system's output unless MuteAudio is set.
	Browser browser.Options
}

// An App is a frontend in a window and the Go behind it.
type App struct {
	opt     Options
	icon    image.Image
	bound   []glue.Type
	events  *events
	dev     *url.URL
	client  *http.Client
	runtime string

	ctx  context.Context
	done chan struct{}
	// main is the app's first window, which Run opens.
	main *Window
	// native is set while the app runs in a window of its own, and
	// openNative opens the others.
	native     bool
	openNative func(opt host.Options) (browser.Window, error)
	// ws runs the windows, once Run runs.
	ws *browser.Windows
	// clip is the clipboard the app's pages share, once it runs, and
	// system is set if that is the system's.
	clip   *js.Clipboard
	system bool

	mu sync.Mutex
	// opening are the windows NewWindow asked for that have yet to open,
	// and windows those open; ending is set once the first has closed.
	opening  []*Window
	windows  []*Window
	ending   bool
	quitting bool
	// menu is the windows' menu bar, its commands chosen, and menuGen
	// counts the menus SetMenu set.
	menu    []host.MenuItem
	chosen  []MenuItem
	menuGen int
	// trays are the app's tray icons, tray the one Options.Tray shows,
	// and openTray shows one.
	trays    []*Tray
	tray     *Tray
	openTray func(host.TrayOptions) (trayNative, error)
	// dialogJobs are the dialogs the page asked for, which one goroutine
	// shows, started as the first is.
	dialogJobs chan func()
	dialogs    sync.Once
}

type appKey struct{}

// FromContext is the App whose context ctx is, or derives from, nil if
// none: the context of Options' hooks and of the bound methods that take
// one.
func FromContext(ctx context.Context) *App {
	a, _ := ctx.Value(appKey{}).(*App)
	return a
}

// New makes an app with opt, checking that the values to bind have
// their glue, and that no two are where the other or its package is in
// the page.
func New(opt Options) (*App, error) {
	if opt.Width <= 0 || opt.Height <= 0 {
		opt.Width, opt.Height = 1024, 768
	}
	opt.DevServer = cmp.Or(opt.DevServer, os.Getenv("AVRID_DEV_SERVER"))
	if opt.Assets == nil && opt.Handler == nil && opt.DevServer == "" {
		return nil, errors.New("desktop: no Assets, Handler or DevServer to serve the frontend")
	}
	a := &App{opt: opt, done: make(chan struct{}), client: &http.Client{Timeout: requestTimeout},
		dialogJobs: make(chan func()), openNative: nativeWindow}
	a.events = newEvents(a.report)
	a.icon = decodeIcon(a, "icon", opt.Icon)
	a.main = a.newWindow(WindowOptions{Title: opt.Title, Width: opt.Width, Height: opt.Height,
		MinWidth: opt.MinWidth, MinHeight: opt.MinHeight, MaxWidth: opt.MaxWidth, MaxHeight: opt.MaxHeight,
		Frameless: opt.Frameless, OnBeforeClose: opt.OnBeforeClose, OnDrop: opt.OnDrop, OnPrint: opt.OnPrint})
	menu := opt.Menu
	if menu == nil {
		menu = defaultMenu()
	}
	a.SetMenu(menu)
	a.openTray = nativeTray
	if opt.Tray != nil {
		a.tray = a.NewTray(*opt.Tray)
	}
	if opt.DevServer != "" {
		u, err := url.Parse(strings.TrimSuffix(opt.DevServer, "/"))
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
			return nil, fmt.Errorf("desktop: DevServer %q is not an http or https URL", opt.DevServer)
		}
		a.dev = u
	}
	for _, x := range opt.Bind {
		t, err := glue.Of(x)
		if err != nil {
			return nil, fmt.Errorf("desktop: %w", err)
		}
		if slices.ContainsFunc(a.bound, func(b glue.Type) bool { return b.Page() == t.Page() }) {
			return nil, fmt.Errorf("desktop: %s is bound twice", t.Page())
		}
		a.bound = append(a.bound, t)
	}
	if err := clash(a.bound); err != nil {
		return nil, err
	}
	slices.SortFunc(a.bound, func(x, y glue.Type) int {
		return cmp.Or(strings.Compare(x.Path, y.Path), strings.Compare(x.Name, y.Name))
	})
	a.runtime = runtimeScript(a.bound)
	a.ctx = context.WithValue(context.Background(), appKey{}, a)
	return a, nil
}

// Run makes an app with opt and runs it, as App.Run does.
func Run(opt Options) error {
	a, err := New(opt)
	if err != nil {
		return err
	}
	return a.Run()
}

// Run opens the app's window, shows the frontend in it and runs until the
// window is closed or Quit is called. It is called once, from the
// program's main goroutine, as macOS and Windows deliver a window's
// events to the thread that made it.
func (a *App) Run() error {
	win, err := host.OpenWith(a.main.native())
	if err != nil {
		return err
	}
	defer win.Close()
	return a.run(win, true)
}

// RunIn runs the app in win, a window the program made, or one no one
// sees, as a test's, as Run runs it in a window of its own. With
// Options.Icon, win is given that icon, in place of any it had.
func (a *App) RunIn(win browser.Window) error { return a.run(win, false) }

// run runs the app in win: one of its own if own, which has the system's
// dialogs answer the page's file inputs, alerts, confirms and prompts
// where the app's Browser options do not, as in the windows NewWindow
// opens.
func (a *App) run(win browser.Window, own bool) error {
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	a.ctx, a.native = ctx, own
	if own && a.opt.Browser.HWVideo != video.HWOff {
		video.SetAccelerator(host.VideoAccelerator())
	}
	if own {
		audio.SetDevice(host.AudioDevice())
	}
	w := a.main
	w.ctx = context.WithValue(ctx, windowKey{}, w)
	a.showIcon(win)
	f := &frame{Window: win, w: w}
	f.start()
	opt := a.tabOptions(w)
	// The app's windows share the system's clipboard.
	system := false
	if _, ok := win.(*host.Window); ok && own && opt.Clipboard == nil {
		opt.Clipboard, system = host.SystemClipboard(), true
	}
	if opt.Clipboard == nil {
		opt.Clipboard = js.NewClipboard()
	}
	b, err := browser.New(f, opt)
	if err != nil {
		return err
	}
	defer b.Close()
	ws := &browser.Windows{}
	a.mu.Lock()
	a.ws, a.clip, a.system = ws, opt.Clipboard, system
	w.tab, w.frame = b, f
	quit, early := a.quitting, w.early
	w.early = nil
	a.mu.Unlock()
	for _, fn := range early {
		fn(b)
	}
	w.sink.started(func(fn func()) { b.Do(func(*page.Page) { fn() }) })
	if a.opt.OnStartup != nil {
		a.opt.OnStartup(ctx)
	}
	if quit {
		b.Stop()
	}
	ws.Add(b, Origin+w.opt.URL, func(e error) {
		err = e
		a.endAll()
	})
	ws.Run()
	a.endTrays()
	a.mu.Lock()
	w.tab, w.frame, w.closed = nil, nil, true
	opening := a.opening
	a.opening = nil
	a.mu.Unlock()
	for _, o := range opening {
		o.gone()
	}
	close(a.done)
	if a.opt.OnShutdown != nil {
		a.opt.OnShutdown(ctx)
	}
	return err
}

// showIcon gives win the app's icon, where it is a window that shows one.
func (a *App) showIcon(win browser.Window) {
	w, ok := win.(interface{ SetIcon(image.Image) error })
	if !ok || a.icon == nil {
		return
	}
	if err := w.SetIcon(a.icon); err != nil {
		a.report(fmt.Errorf("desktop: icon: %w", err))
	}
}

// tabOptions are the options of the tab of the app's window w.
func (a *App) tabOptions(w *Window) browser.Options {
	opt := a.opt.Browser
	opt.Fetch = a.fetch
	if own := opt.Socket; a.dev != nil {
		opt.Socket = func(ctx context.Context, req *js.SocketRequest) (js.Socket, error) {
			s, err := a.socket(ctx, req)
			if errors.Is(err, browser.ErrNetwork) && own != nil {
				return own(ctx, req)
			}
			return s, err
		}
	}
	if opt.Navigation == nil {
		opt.Navigation = stayHome
	}
	if a.native && opt.Picker == nil {
		opt.Picker = windowPicker{w}
	}
	if a.native && opt.Crash.Open == nil {
		opt.Crash.Open = host.OpenURL
	}
	if a.native && opt.Crash.Save == nil {
		opt.Crash.Save = w.saveCrash
	}
	if a.native && opt.Dialog == nil {
		opt.Dialog = w.pageDialog
	}
	if fn := w.opt.OnPrint; fn != nil && opt.Print == nil {
		opt.Print = func() { fn(w.ctx) }
	}
	if a.opt.Printer != nil && opt.Printer == nil {
		opt.Printer = a.opt.Printer
	}
	if opt.Notifier == nil {
		opt.Notifier = a.opt.Notifier
	}
	if a.native && opt.Notifier == nil {
		opt.Notifier = systemNotifier{}
	}
	if fn := a.opt.OnPDF; fn != nil && opt.PDF == nil {
		opt.PDF = func(u string, body []byte) bool { return fn(w.ctx, u, body) }
	}
	opt.Bindings = a.bindings(w)
	maps.Copy(opt.Bindings, a.opt.Browser.Bindings)
	opt.InitScripts = append([]string{a.runtime}, a.opt.Browser.InitScripts...)
	parsed := a.opt.Browser.Parsed
	opt.Parsed = func(p *page.Page) {
		w.sink.left()
		if a.opt.OnDomReady != nil && strings.HasPrefix(p.URL(), Origin+"/") {
			a.opt.OnDomReady(w.ctx, p)
		}
		if parsed != nil {
			parsed(p)
		}
	}
	return opt
}

// Quit closes the app's windows, ending Run. It is safe to call from any
// goroutine.
func (a *App) Quit() {
	a.mu.Lock()
	a.quitting = true
	b := a.main.tab
	a.mu.Unlock()
	if b != nil {
		b.Stop()
	}
}

// SetSize asks for the app's first window to be width×height px, as
// Window.SetSize does. It and the App's other window methods act on that
// window, as its own do, and are as safe to call from any goroutine.
func (a *App) SetSize(width, height int) { a.main.SetSize(width, height) }

// Size is the first window's size, as Window.Size has it.
func (a *App) Size() (width, height int) { return a.main.Size() }

// SetMinSize and SetMaxSize bound the size the user can give the first
// window, as Window's do.
func (a *App) SetMinSize(width, height int) { a.main.SetMinSize(width, height) }

func (a *App) SetMaxSize(width, height int) { a.main.SetMaxSize(width, height) }

// Position is where the first window was last, as Window.Position has
// it.
func (a *App) Position() (x, y int, ok bool) { return a.main.Position() }

// SetPosition moves the first window to (x, y), as Window.SetPosition
// does.
func (a *App) SetPosition(x, y int) { a.main.SetPosition(x, y) }

// Center moves the first window to the middle of its screen.
func (a *App) Center() { a.main.Center() }

// Minimize minimizes the first window.
func (a *App) Minimize() { a.main.Minimize() }

// ToggleMaximize maximizes the first window, or gives it back the size
// and place it had.
func (a *App) ToggleMaximize() { a.main.ToggleMaximize() }

// StartMove and StartResize have the system move the first window, or
// resize it from edge, as the pointer moves, as Window's do.
func (a *App) StartMove() { a.main.StartMove() }

func (a *App) StartResize(edge Edge) { a.main.StartResize(edge) }

// Clipboard is what the clipboard the app's pages copy to and paste from
// holds, as a drag carries it: text/plain, text/html and image/png, the
// image as PNG's bytes, then the data of other types a page copied, and,
// on the system's clipboard, the paths of the files a file manager copied
// there. The app's windows share the system's clipboard; in windows of a
// program's own, RunIn's, they share one of their own. Before the app
// runs it is the system's.
func (a *App) Clipboard() (DragData, error) {
	a.mu.Lock()
	c, system := a.clip, a.system
	a.mu.Unlock()
	if c == nil || system {
		return host.Clipboard()
	}
	var d DragData
	for _, it := range c.Read() {
		d.Items = append(d.Items, host.DragItem{Type: it.Type, Data: string(it.Data)})
	}
	return d, nil
}

// SetClipboard puts d on the clipboard the app's pages share, for them
// and, on the system's, other programs to paste: its items, the first of
// each type, and its files, as a file manager copies them, on the
// system's.
func (a *App) SetClipboard(d DragData) error {
	a.mu.Lock()
	c, system := a.clip, a.system
	a.mu.Unlock()
	if c == nil || system {
		return host.SetClipboard(d)
	}
	items := make([]js.ClipboardItem, len(d.Items))
	for i, it := range d.Items {
		items[i] = js.ClipboardItem{Type: it.Type, Data: []byte(it.Data)}
	}
	c.Write(items)
	return nil
}

// ClipboardText is the text on the clipboard the app's pages share, ""
// if it holds none.
func (a *App) ClipboardText() (string, error) {
	d, err := a.Clipboard()
	for _, it := range d.Items {
		if it.Type == "text/plain" {
			return it.Data, err
		}
	}
	return "", err
}

// SetClipboardText puts text alone on the clipboard the app's pages share.
func (a *App) SetClipboardText(text string) error {
	return a.SetClipboard(DragData{Items: []host.DragItem{{Type: "text/plain", Data: text}}})
}

// SetTitle sets the first window's title.
func (a *App) SetTitle(title string) { a.main.SetTitle(title) }

// Do has the first window's page's goroutine run fn with the document
// shown, as Window.Do does: how Go changes the document from another
// goroutine.
func (a *App) Do(fn func(p *page.Page)) { a.main.Do(fn) }

// DoJS has the first window's page's goroutine run fn with the script
// runtime of the document shown, as Window.DoJS does.
func (a *App) DoJS(fn func(r *wjs.Runtime)) { a.main.DoJS(fn) }

// Emit sends the event name, with data, to its listeners in Go, as it
// is, and in the page, copied now as js.Copy copies it, with the glue
// avrid-desktop generate writes for the types of the data the app's code
// emits. It is safe to call from any goroutine.
func (a *App) Emit(name string, data any) {
	page, err := js.Copy(data)
	if err != nil {
		a.report(fmt.Errorf("desktop: event %s: %w", name, err))
		a.events.notify(name, data)
		return
	}
	a.events.emit(name, data, page, nil)
}

// On calls fn with the data of each event name, emitted in Go or in the
// page, until the func it returns is called: an event Go emitted with
// the data given, one the page emitted with its data as a bound method
// taking any would get it. fn runs on the goroutine that emits the event,
// the page's for the page's.
func (a *App) On(name string, fn func(data any)) (off func()) {
	return a.events.on(name, fn)
}

// report reports err as the app's browser reports its pages' errors.
func (a *App) report(err error) {
	if a.opt.Browser.Error != nil {
		a.opt.Browser.Error(err)
		return
	}
	fmt.Fprintln(os.Stderr, err)
}

// clash refuses bound types one of which is where a package of another
// is in the page.
func clash(bound []glue.Type) error {
	for _, t := range bound {
		for p := t.Path; p != ""; p = p[:max(strings.LastIndexByte(p, '/'), 0)] {
			pkg := "avrid." + strings.ReplaceAll(p, "/", ".")
			if i := slices.IndexFunc(bound, func(b glue.Type) bool { return b.Page() == pkg }); i >= 0 {
				return fmt.Errorf("desktop: %s is both a bound type and a package of %s", bound[i].Page(), t.Page())
			}
		}
	}
	return nil
}

// saveCrash saves the report of what the window's page crashed with,
// name suggested, where the user chooses.
func (w *Window) saveCrash(name string, report []byte) (bool, error) {
	path, err := w.SaveFile(FileDialog{Name: name})
	if err != nil || path == "" {
		return false, err
	}
	return true, os.WriteFile(path, report, 0o644)
}

// stayHome refuses a navigation away from Origin.
func stayHome(n browser.Navigation) error {
	if u, err := url.Parse(n.URL); err == nil && u.Scheme+"://"+u.Host == Origin || n.URL == "about:blank" {
		return nil
	}
	return fmt.Errorf("%s is not the app's", n.URL)
}

// requestTimeout is how long a request to the network or the development
// server may take, as the browser's own may.
const requestTimeout = 30 * time.Second
