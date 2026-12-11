// Package desktop runs a Go program's web frontend as a desktop app: its
// HTML, CSS and JavaScript in a native window avrid renders, served from
// the program itself, with Go methods the page calls and events going
// both ways between Go and the page.
//
// The frontend is served at Origin. Its HTML documents get the runtime
// script first, before their own scripts: it puts the bound Go methods at
// window.go.<package>.<Type>.<Method>, each returning a promise, and the
// event and window functions at window.runtime.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/window"
)

// Origin is where the app's frontend is served: a host of localhost,
// which never names a machine on the network, over https, which makes the
// page a secure context whatever the browser holds localhost to be.
const Origin = "https://app.localhost"

// Options configure an App.
type Options struct {
	// Title is the window's title.
	Title string
	// Width and Height are the window's size, px (0: 1024×768).
	Width, Height int
	// Assets are the frontend's files, index.html at the root, served at
	// Origin.
	Assets fs.FS
	// Handler, if set, answers the requests to Origin that Assets has no
	// file for, and those of methods other than GET and HEAD.
	Handler http.Handler
	// DevServer, if set, is the URL of the root of a frontend development
	// server, such as Vite's, which serves the frontend in place of
	// Assets.
	DevServer string
	// Bind are pointers to the Go values whose exported methods the page
	// calls.
	Bind []any
	// OnStartup is called once the window is open, before the frontend
	// loads; OnDomReady as the frontend's document has been parsed, each
	// time it loads; and OnShutdown once the window has closed. Their
	// context is the app's, which FromContext gives back and which is
	// done once the app has shut down.
	OnStartup  func(ctx context.Context)
	OnDomReady func(ctx context.Context)
	OnShutdown func(ctx context.Context)
	// Browser are the options of the browser tab that shows the
	// frontend, but for its Fetch, which is the app's, and Bare, which it
	// always is. Without a Navigation hook, the window stays at Origin:
	// a navigation to anywhere else is refused.
	Browser browser.Options
}

// An App is a frontend in a window and the Go behind it.
type App struct {
	opt     Options
	bound   []*bound
	methods map[string]*method
	events  *events
	dev     *url.URL
	client  *http.Client
	runtime []byte

	ctx  context.Context
	done chan struct{}

	mu       sync.Mutex
	b        *browser.Tab
	title    string
	retitle  bool
	quitting bool
}

type appKey struct{}

// FromContext is the App whose context ctx is, or derives from, nil if
// none: the context of Options' hooks and of the bound methods that take
// one.
func FromContext(ctx context.Context) *App {
	a, _ := ctx.Value(appKey{}).(*App)
	return a
}

// New makes an app with opt, checking the values to bind.
func New(opt Options) (*App, error) {
	if opt.Width <= 0 || opt.Height <= 0 {
		opt.Width, opt.Height = 1024, 768
	}
	if opt.Assets == nil && opt.Handler == nil && opt.DevServer == "" {
		return nil, errors.New("desktop: no Assets, Handler or DevServer to serve the frontend")
	}
	a := &App{opt: opt, events: newEvents(), title: opt.Title, done: make(chan struct{}),
		client: &http.Client{Timeout: requestTimeout}}
	if opt.DevServer != "" {
		u, err := url.Parse(strings.TrimSuffix(opt.DevServer, "/"))
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
			return nil, fmt.Errorf("desktop: DevServer %q is not an http or https URL", opt.DevServer)
		}
		a.dev = u
	}
	var err error
	if a.bound, a.methods, err = bindAll(opt.Bind); err != nil {
		return nil, err
	}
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

// BindingsEnv is the environment variable which, set to a directory, has
// Run write the JavaScript and TypeScript bindings of the bound values
// there and return, rather than open a window: what cmd/avrid-desktop's
// generate does.
const BindingsEnv = "AVRID_DESKTOP_BINDINGS"

// Run opens the app's window, shows the frontend in it and runs until the
// window is closed or Quit is called. It is called once, from the
// program's main goroutine, as macOS and Windows deliver a window's
// events to the thread that made it.
func (a *App) Run() error {
	if dir := os.Getenv(BindingsEnv); dir != "" {
		return writeBindings(dir, a.bound)
	}
	win, err := window.Open(a.opt.Title, a.opt.Width, a.opt.Height)
	if err != nil {
		return err
	}
	defer win.Close()
	return a.run(win)
}

// run runs the app in win.
func (a *App) run(win browser.Window) error {
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	a.ctx = ctx
	opt := a.opt.Browser
	opt.Bare, opt.Fetch = true, a.fetch
	if opt.Navigation == nil {
		opt.Navigation = stayHome
	}
	b, err := browser.New(&frame{Window: win, app: a}, opt)
	if err != nil {
		return err
	}
	defer b.Close()
	a.mu.Lock()
	a.b = b
	quit := a.quitting
	a.mu.Unlock()
	if a.opt.OnStartup != nil {
		a.opt.OnStartup(ctx)
	}
	if quit {
		b.Stop()
	}
	err = b.Run(Origin + "/")
	close(a.done)
	if a.opt.OnShutdown != nil {
		a.opt.OnShutdown(ctx)
	}
	return err
}

// Quit closes the app's window, ending Run. It is safe to call from any
// goroutine.
func (a *App) Quit() {
	a.mu.Lock()
	a.quitting = true
	b := a.b
	a.mu.Unlock()
	if b != nil {
		b.Stop()
	}
}

// SetTitle sets the window's title. It is safe to call from any
// goroutine.
func (a *App) SetTitle(title string) {
	a.mu.Lock()
	a.title, a.retitle = title, true
	a.mu.Unlock()
}

// Emit sends the event name, with data as JSON, to its listeners in the
// page and in Go. It is safe to call from any goroutine.
func (a *App) Emit(name string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("desktop: event %s: %w", name, err)
	}
	a.events.emit(name, b)
	return nil
}

// On calls fn with the data of each event name, emitted in Go or in the
// page, until the func it returns is called. fn runs on the goroutine
// that emits the event.
func (a *App) On(name string, fn func(data json.RawMessage)) (off func()) {
	return a.events.on(name, fn)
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
