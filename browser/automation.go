package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samyfodil/avrid/cookies"
	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
)

// Launch starts a browser whose pages no window shows, for a program that
// drives them: it sends them to URLs, reads them, acts on them, runs its
// scripts in them and takes screenshots of them. Its contexts each hold
// pages that share cookies and storage, and no others. The browser's
// methods, and its contexts' and pages', are safe for concurrent use.
func Launch(opt LaunchOptions) (*Browser, error) {
	return &Browser{opt: opt, contexts: map[*Context]bool{}, icons: &missingIcons{}}, nil
}

// LaunchOptions configure a browser Launch starts.
type LaunchOptions struct {
	// Process runs each context in a process of its own, which the
	// failures Go cannot recover from, and pages that hang, end without
	// the program: the calls on that context's pages fail with
	// ErrProcessEnded, and the rest of the program carries on. The
	// process is Program run with Args, the program itself if Program is
	// empty, which must call Serve first thing in main.
	Process bool
	Program string
	Args    []string
}

// A Browser is what Launch starts.
type Browser struct {
	opt      LaunchOptions
	mu       sync.Mutex
	contexts map[*Context]bool
	closed   bool
	// icons are the favicons its pages found none of.
	icons *missingIcons
}

// ErrClosed is the error of a call on a browser, context or page closed.
var ErrClosed = errors.New("browser: closed")

// ErrNetwork is what Options.Fetch returns for a request it leaves to the
// browser's own network.
var ErrNetwork = errors.New("browser: left to the network")

// NewContext makes a context with options opt.
func (b *Browser) NewContext(opt ContextOptions) (*Context, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if opt.Width <= 0 {
		opt.Width = 1280
	}
	if opt.Height <= 0 {
		opt.Height = 720
	}
	if _, err := newProxying(opt.Proxy); err != nil {
		return nil, err
	}
	c := &Context{b: b, opt: opt, pages: map[*Page]bool{}}
	if !b.opt.Process {
		c.jar, c.origins, c.cache, c.clip, c.preflights, c.notes = cookies.New(), js.NewOrigins(), newHTTPCache(), js.NewClipboard(), &preflights{}, &notices{}
		if err := c.restore(opt.StorageState); err != nil {
			return nil, err
		}
		b.contexts[c] = true
		return c, nil
	}
	b.mu.Unlock()
	ch, err := startChild(b.opt, opt)
	b.mu.Lock()
	switch {
	case err != nil:
		return nil, err
	case b.closed:
		ch.close()
		return nil, ErrClosed
	}
	c.child, ch.ctx = ch, c
	c.net.on = func(on bool) error { return ch.watch(nil, on) }
	b.contexts[c] = true
	return c, nil
}

// Close closes the browser's contexts.
func (b *Browser) Close() error {
	b.mu.Lock()
	b.closed = true
	cs := make([]*Context, 0, len(b.contexts))
	for c := range b.contexts {
		cs = append(cs, c)
	}
	b.mu.Unlock()
	var errs []error
	for _, c := range cs {
		errs = append(errs, c.Close())
	}
	return errors.Join(errs...)
}

// ContextOptions configure a context.
type ContextOptions struct {
	// Width and Height are the pages' viewport, px: 1280 by 720 if 0.
	Width, Height int
	// UserAgent, Languages, Dark, MaxMemory, ScriptTimeout, Files,
	// CJKFonts and EmojiFont are as Options has them, for each page.
	UserAgent     string
	Languages     []string
	Dark          bool
	MaxMemory     int
	ScriptTimeout time.Duration
	Files         FileAccess
	CJKFonts      [2][]byte
	EmojiFont     []byte
	// Navigation is asked before each navigation of a page to another
	// document, and each redirect of one, as Options.Navigation is. A call
	// that started one it refuses returns its error.
	Navigation func(Navigation) error
	// Drag takes the drags the mouse takes out of the pages, as
	// Options.Drag does: nil keeps them in the page.
	Drag Dragger
	// Notifier shows the pages' notifications and asks whether their
	// origins may, as Options.Notifier does: nil shows them in the window
	// of a page NewWindowPage made, where it shows them, and else
	// nowhere, those asked for being denied.
	Notifier Notifier
	// Fetch, if not nil, answers the pages' requests in place of the
	// network, as Options.Fetch does.
	Fetch func(*Request) ([]byte, error)
	// NavigationTimeout bounds the calls that navigate, and ActionTimeout
	// the others but Evaluate, which only its context bounds: 30 s if 0.
	NavigationTimeout, ActionTimeout time.Duration
	// TestIDAttribute is the attribute GetByTestID matches (empty:
	// data-testid).
	TestIDAttribute string
	// StorageState, if set, is the cookies and localStorage the context
	// starts with, as Context.StorageState gives them.
	StorageState *StorageState
	// HTTPCredentials and Proxy are as Options has them, for each page.
	HTTPCredentials *HTTPCredentials
	Proxy           *Proxy
	// Permissions are the permissions the pages have, as Options has them.
	Permissions []string
	// RefuseDownloads has the pages' downloads fail, as Playwright's
	// acceptDownloads false does: each is still told of, with no file.
	RefuseDownloads bool
}

// A Context holds pages that share cookies, storage and an HTTP cache.
type Context struct {
	b       *Browser
	opt     ContextOptions
	jar     *cookies.Jar
	origins *js.Origins
	cache   *httpCache
	clip    *js.Clipboard
	// preflights are the answers to CORS preflights the context's pages
	// share, as Chrome's profile network context does.
	preflights *preflights
	// notes are the notifications the context's pages show.
	notes *notices
	// child is the process the context runs in, if it runs in one.
	child *child

	mu     sync.Mutex
	pages  map[*Page]bool
	closed bool
	// clock is the clock of the context's pages.
	clock clockState
	// inits are the context's init scripts, which its pages start with.
	inits []string
	// downloads is the directory the pages' downloads are saved in, once
	// one is.
	downloads string

	routes routing
	net    watchers[netEvent]
	// opened are told of the pages the context opens, made counts them.
	opened watchers[*Page]
	made   int
	// popped, if set, is told of each popup as it opens, before it
	// loads anything, on the goroutine of the page that opens it, and of
	// each page openWindow opens, its opener nil; windowShown of the
	// latter once it commits.
	popped      func(opener, p *Page)
	windowShown func(p *Page)
}

// NewPage opens a blank page in the context.
func (c *Context) NewPage() (*Page, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	if c.child != nil {
		p, err := c.child.newPage(c)
		if err != nil {
			return nil, err
		}
		c.add(p)
		c.opened.tell(p)
		return p, nil
	}
	p, err := c.newPage(nil)
	if err != nil {
		return nil, err
	}
	c.opened.tell(p)
	return p, nil
}

// newPage opens a page in the context, c.mu held, whose scripts share
// jt, nil for a tab of its own.
func (c *Context) newPage(jt *js.Tab) (*Page, error) {
	p := &Page{c: c, ended: make(chan struct{}), dead: make(chan struct{})}
	h := &headless{w: c.opt.Width, h: c.opt.Height}
	opt := c.tabOptions(p)
	// A popup's first page takes the place of its blank one, as in
	// Chrome.
	opt.jsTab, opt.blankEntry = jt, jt == nil
	t, err := newTab(h, opt, c.jar, c.origins)
	if err != nil {
		return nil, err
	}
	h.wake = t.wake
	p.tab = t
	t.tab.SetHost(c.tabHost(p))
	p.start.Do(func() {})
	panics.Go(func() {
		err := t.Run("")
		t.tab.End()
		p.end(err)
		if p.selfShut.Load() {
			c.forget(p)
			p.closed.Do(func() { t.Close() })
			p.closes.tell(p)
		}
	}, p.end)
	c.add(p)
	return p, nil
}

// add adds page p to the context's pages, c.mu held.
func (c *Context) add(p *Page) {
	c.made++
	p.seq = c.made
	c.pages[p] = true
}

// forget drops page p, which closed, from the context's pages.
func (c *Context) forget(p *Page) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pages, p)
}

// testID is the attribute GetByTestID matches.
func (p *Page) testID() string {
	if a := p.c.opt.TestIDAttribute; a != "" {
		return a
	}
	return "data-testid"
}

// tabOptions are the options of a tab for page p of the context.
func (c *Context) tabOptions(p *Page) Options {
	o := c.opt
	return Options{Fetch: o.Fetch, UserAgent: o.UserAgent, Languages: o.Languages, Dark: o.Dark, MaxMemory: o.MaxMemory,
		ScriptTimeout: o.ScriptTimeout, Files: o.Files, CJKFonts: o.CJKFonts, EmojiFont: o.EmojiFont, Navigation: o.Navigation,
		Drag: o.Drag, Console: p.consoled, Error: p.failed, Dialog: p.asked, InitScripts: slices.Clone(c.inits),
		HTTPCredentials: o.HTTPCredentials, Proxy: o.Proxy, intercept: p.intercept, routed: p.routed, socketsRouted: p.socketsRouted, socketRoute: p.socketRoute, observe: p.observe, watched: p.watched, chooser: p.fileChooser, chooserOn: p.choosers.active, download: p.downloaded, clock: c.startClock,
		httpCache: c.cache, preflights: c.preflights, missingIcons: c.b.icons, Clipboard: c.clip, Permissions: o.Permissions, Notifier: o.Notifier, notices: c.notes, openWindow: c.openWindow, blankEntry: true}
}

// AddInitScript adds src to the scripts run first in each document each
// page of the context loads from now on, as Page.AddInitScript adds it
// to a page's, and in each page it opens.
func (c *Context) AddInitScript(ctx context.Context, src string) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	if ch := c.child; ch != nil {
		defer c.mu.Unlock()
		_, err := act(ctx, ch, nil, ch.client.AddInitScript, &browserv1.AddInitScriptRequest{Source: src})
		return err
	}
	c.inits = append(c.inits, src)
	ps := make([]*Page, 0, len(c.pages))
	for p := range c.pages {
		ps = append(ps, p)
	}
	c.mu.Unlock()
	var errs []error
	for _, p := range ps {
		if err := p.AddInitScript(ctx, src); err != nil && !errors.Is(err, ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// AddInitScript adds src to the scripts run first in each document the
// page loads from now on, and in each frame, as Playwright's
// addInitScript does: before the document's own scripts, as it is empty
// and loading, in the order they were added, the context's first. It
// runs as a classic script; a function's source is not called.
func (p *Page) AddInitScript(ctx context.Context, src string) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.AddInitScript, &browserv1.AddInitScriptRequest{PageId: p.id, Source: src})
		return err
	}
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	return p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		t.opt.InitScripts = append(slices.Clip(t.opt.InitScripts), src)
		if t.rt != nil {
			t.rt.AddInitScript(src)
		}
		return nil, nil
	})
}

// Close closes the context's pages.
func (c *Context) Close() error {
	c.mu.Lock()
	c.closed = true
	ps := make([]*Page, 0, len(c.pages))
	for p := range c.pages {
		ps = append(ps, p)
	}
	c.mu.Unlock()
	var errs []error
	for _, p := range ps {
		errs = append(errs, p.Close())
	}
	if c.child != nil {
		errs = append(errs, c.child.close())
	}
	c.mu.Lock()
	if c.downloads != "" {
		errs = append(errs, os.RemoveAll(c.downloads))
	}
	c.mu.Unlock()
	c.b.mu.Lock()
	delete(c.b.contexts, c)
	c.b.mu.Unlock()
	return errors.Join(errs...)
}

// A Page is a page of a context, with the pages it went to before and
// after it.
type Page struct {
	c   *Context
	tab *Tab
	// id is the page's number in its context's process, if the context
	// runs in one; tab is nil then.
	id uint64
	// ended is closed once the page's goroutine has ended, and dead once
	// the page takes no more calls, as it has or because it hangs; err is
	// why, once dead is.
	ended, dead chan struct{}
	once        sync.Once
	// start is done once the page's goroutine starts, or would have but
	// for Close.
	start  sync.Once
	err    error
	closed sync.Once

	// refs are only used on the page's goroutine.
	refs refs

	console atomic.Pointer[func(ConsoleMessage)]
	errs    atomic.Pointer[func(error)]
	dialogs atomic.Pointer[func(Dialog) (bool, string)]

	routes    routing
	net       watchers[netEvent]
	choosers  watchers[*FileChooser]
	downloads watchers[*Download]
	// dlKept are the downloads under way the parent of a child process
	// was told of, by the ids it knows them by (see keepDownload).
	dlMu   sync.Mutex
	dlNext uint64
	dlKept map[uint64]*Download

	// popups are told of the popups the page's scripts open, and closes
	// of the page closing; opener is the page whose script opened this
	// one, if one did, and seq its place among the context's pages.
	popups   watchers[*Page]
	closes   watchers[*Page]
	opener   *Page
	seq      int
	selfShut atomic.Bool
}

// A ConsoleMessage is what a page's script wrote to the console, at Level
// "log", "info", "debug", "warn" or "error".
type ConsoleMessage struct {
	Level, Text string
}

// A Dialog is one a page's script opened: Kind "alert", "confirm" or
// "prompt", with Message and, for a prompt, the Default text it offers; or
// Kind "beforeunload", asking whether to leave a page that asks to stay,
// whose handler's accept leaves it.
type Dialog struct {
	Kind, Message, Default string
}

// OnConsole has fn take what the page's scripts write to the console,
// in place of the fn before. It runs on the page's goroutine, which waits
// for it, so it must not call the page's methods.
func (p *Page) OnConsole(fn func(ConsoleMessage)) { p.console.Store(&fn) }

// OnError has fn take the errors the page's scripts do not catch, and the
// page's own, such as a navigation refused, as OnConsole has it.
func (p *Page) OnError(fn func(error)) { p.errs.Store(&fn) }

// OnDialog has fn answer the dialogs the page's scripts open, as
// OnConsole has it: whether the user accepts it and, for a prompt, the
// text they give. With none, each is dismissed, as Chrome dismisses them
// with no one to answer, and an alert goes to OnConsole; a beforeunload
// dialog is accepted, so that the page goes where it was sent.
func (p *Page) OnDialog(fn func(Dialog) (accept bool, text string)) { p.dialogs.Store(&fn) }

func (p *Page) consoled(level, msg string) {
	if fn := p.console.Load(); fn != nil && *fn != nil {
		(*fn)(ConsoleMessage{level, msg})
	}
}

func (p *Page) failed(err error) {
	if fn := p.errs.Load(); fn != nil && *fn != nil {
		(*fn)(err)
	} else {
		p.consoled("error", err.Error())
	}
}

func (p *Page) asked(kind, msg, text string) (string, bool) {
	fn := p.dialogs.Load()
	if fn == nil || *fn == nil {
		if kind == "alert" {
			p.consoled("alert", msg)
		}
		return "", kind == "beforeunload"
	}
	ok, t := (*fn)(Dialog{kind, msg, text})
	return t, ok
}

// end marks the page dead with err, once its goroutine has ended.
func (p *Page) end(err error) {
	close(p.ended)
	p.kill(err)
}

func (p *Page) kill(err error) {
	p.once.Do(func() {
		if err == nil {
			err = ErrClosed
		}
		p.err = err
		close(p.dead)
	})
}

// Close closes the page. A page that hangs is left to its goroutine,
// whose memory it keeps.
func (p *Page) Close() error {
	if ch := p.c.child; ch != nil {
		err := ch.closePage(p)
		was := p.c.isOpen(p)
		p.c.forget(p)
		if was {
			p.closes.tell(p)
		}
		return err
	}
	// A page in a window that Run never ran has no goroutine to stop.
	p.start.Do(func() { close(p.ended) })
	p.tab.Stop()
	select {
	case <-p.ended:
	case <-time.After(p.hang()):
	}
	p.kill(ErrClosed)
	p.tab.tab.End()
	was := p.c.isOpen(p)
	p.c.forget(p)
	if was {
		p.closes.tell(p)
	}
	select {
	case <-p.ended:
		var err error
		p.closed.Do(func() { err = p.tab.Close() })
		return err
	default:
		return nil
	}
}

// ErrHung is the error of the calls on a page that stopped taking its
// steps: its goroutine is left as it is, keeping its memory, as one stuck
// in Go cannot be stopped.
var ErrHung = errors.New("browser: the page hangs")

// hang is how long a page may take one step outside its scripts, which
// run as long as they take, or the script timeout lets them: a page busy
// in one takes steps at its safe points (probe).
func (p *Page) hang() time.Duration { return hangFor(p.tab.opt.ScriptTimeout) }

func hangFor(scriptTimeout time.Duration) time.Duration { return max(scriptTimeout, 0) + hangMargin }

var hangMargin = 10 * time.Second

// do runs fn on the page's goroutine, bounded by ctx, then has that
// goroutine look at the condition fn gives, if not nil, after each of its
// steps until it reports done, and returns the error it reports or fn
// returned. A call ctx ends while the page's goroutine takes no step for
// hang fails the page with ErrHung.
func (p *Page) do(ctx context.Context, fn func(t *Tab) (until func() (bool, error), err error)) error {
	return p.doOn(ctx, p.tab.call, fn)
}

// doOn is do, which queue hands its call to the page's goroutine.
func (p *Page) doOn(ctx context.Context, queue func(func()), fn func(t *Tab) (until func() (bool, error), err error)) error {
	select {
	case <-p.dead:
		return p.err
	default:
	}
	reply := make(chan error, 1)
	var cancelled atomic.Bool
	// guard runs f, replying with what it panics with, for the panic to go
	// on to show the crash page.
	guard := func(f func()) {
		defer func() {
			if r := recover(); r != nil {
				reply <- fmt.Errorf("browser: the page crashed: %v", r)
				panic(r)
			}
		}()
		f()
	}
	t := p.tab
	queue(func() {
		if cancelled.Load() {
			return
		}
		var until func() (bool, error)
		var err error
		guard(func() { until, err = fn(t) })
		if err != nil || until == nil {
			reply <- err
			return
		}
		t.await(func() (done bool) {
			if cancelled.Load() {
				return true
			}
			guard(func() {
				var err error
				if done, err = until(); done {
					reply <- err
				}
			})
			return done
		})
	})
	select {
	case err := <-reply:
		return err
	case <-p.dead:
		// A script that closed its page replied before the page ended.
		select {
		case err := <-reply:
			return err
		default:
		}
		return p.err
	case <-ctx.Done():
	}
	cancelled.Store(true)
	at := t.steps.Load()
	t.call(func() {})
	for end := time.Now().Add(p.hang()); time.Now().Before(end); {
		t.probe()
		select {
		case <-p.dead:
			return p.err
		case <-time.After(20 * time.Millisecond):
		}
		if t.steps.Load() != at {
			return context.Cause(ctx)
		}
	}
	p.kill(ErrHung)
	return ErrHung
}

// bounded is ctx bounded by d, 30 s if 0.
func bounded(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		d = 30 * time.Second
	}
	return context.WithTimeout(ctx, d)
}

// WaitUntil is how far a page that navigates loads before the call that
// navigated returns.
type WaitUntil string

const (
	// WaitCommit waits for the page's document to take the place of the
	// one before.
	WaitCommit WaitUntil = "commit"
	// WaitDOMContentLoaded waits for DOMContentLoaded to fire at it.
	WaitDOMContentLoaded WaitUntil = "domcontentloaded"
	// WaitLoad waits for load to fire at its window.
	WaitLoad WaitUntil = "load"
	// WaitNetworkIdle waits for load, then for no request of the page to
	// be in flight for 500 ms. A page that streams, as with an
	// EventSource, never goes idle.
	WaitNetworkIdle WaitUntil = "networkidle"
)

// networkIdle is how long a page has no request in flight to be idle.
const networkIdle = 500 * time.Millisecond

// GotoOptions configure a navigation.
type GotoOptions struct {
	// WaitUntil is how far the page loads before the call returns:
	// WaitLoad if empty.
	WaitUntil WaitUntil
}

// A Response is the server's answer for a page's document, or a request
// OnResponse is told of: its URL, after redirects for a document's,
// status and headers.
type Response struct {
	URL        string
	Status     int
	StatusText string
	Header     http.Header
	// Request and Body are set for a response OnResponse is told of: the
	// request answered, and the body, for one that is not streamed.
	Request *Request
	Body    []byte
}

// Goto sends the page to URL u.
func (p *Page) Goto(ctx context.Context, u string, opt GotoOptions) (*Response, error) {
	if ch := p.c.child; ch != nil {
		return ch.navigate(ctx, p, browserv1.NavigateKind_NAVIGATE_KIND_GOTO, u, opt)
	}
	return p.navigate(ctx, opt, func(t *Tab) { t.visit(u) })
}

// Reload loads the page again.
func (p *Page) Reload(ctx context.Context, opt GotoOptions) (*Response, error) {
	if ch := p.c.child; ch != nil {
		return ch.navigate(ctx, p, browserv1.NavigateKind_NAVIGATE_KIND_RELOAD, "", opt)
	}
	return p.navigate(ctx, opt, func(t *Tab) { t.reload() })
}

// Back and Forward go back and forward an entry of the page's history. A
// page that goes to another entry of its own document, or that has
// nowhere to go, gives no Response.
func (p *Page) Back(ctx context.Context, opt GotoOptions) (*Response, error) {
	if ch := p.c.child; ch != nil {
		return ch.navigate(ctx, p, browserv1.NavigateKind_NAVIGATE_KIND_BACK, "", opt)
	}
	return p.navigate(ctx, opt, func(t *Tab) { t.goBack() })
}

func (p *Page) Forward(ctx context.Context, opt GotoOptions) (*Response, error) {
	if ch := p.c.child; ch != nil {
		return ch.navigate(ctx, p, browserv1.NavigateKind_NAVIGATE_KIND_FORWARD, "", opt)
	}
	return p.navigate(ctx, opt, func(t *Tab) { t.goForward() })
}

// navigate has go start a navigation, and waits for its page to load as
// far as opt says. A navigation whose fetch fails shows a page that says
// so, as in Chrome, and its call returns the error.
func (p *Page) navigate(ctx context.Context, opt GotoOptions, start func(t *Tab)) (*Response, error) {
	ctx, cancel := bounded(ctx, p.c.opt.NavigationTimeout)
	defer cancel()
	until, err := waitUntil(opt)
	if err != nil {
		return nil, err
	}
	var l *loading
	err = p.doOn(ctx, p.tab.callAway, func(t *Tab) (func() (bool, error), error) {
		before := t.loading
		t.framesOnly = false
		start(t)
		t.act()
		if r := t.refused; r != nil {
			return nil, r.err
		}
		if t.loading == before {
			if t.framesOnly {
				// Only frames went to other entries: the call waits for the
				// page to navigate, which it does not, until it times out,
				// as Playwright's goBack and goForward do.
				return func() (bool, error) { return false, nil }, nil
			}
			return nil, nil
		}
		l = t.loading
		return func() (bool, error) {
			if l.err != nil {
				var r *refusal
				if errors.As(l.err, &r) {
					return true, r.err
				}
				return true, l.err
			}
			if l.rt == nil {
				if t.loading != l {
					return true, fmt.Errorf("browser: the navigation to %s was interrupted by another", l.url)
				}
				return false, nil
			}
			if l.failed != nil {
				return true, fmt.Errorf("browser: navigating to %s: %w", l.url, l.failed)
			}
			return loadedTo(t, l.rt, until), nil
		}, nil
	})
	if err != nil || l == nil {
		return nil, err
	}
	return &Response{URL: l.url, Status: l.reply.Status, StatusText: l.reply.StatusText, Header: l.reply.Header}, nil
}

// ErrContextDestroyed is the error of an Evaluate whose page, or frame,
// went to another document before what it ran settled.
var ErrContextDestroyed = errors.New("browser: the page went to another document")

// Evaluate runs src in the page: a function, which it calls with arg as
// JSON gives it, if arg is not nil, or else a script, whose value it
// takes. It returns what that comes to, once settled if a promise, as
// JSON, nil for undefined; what it throws comes back as a *js.Thrown.
// Only ctx bounds it, and ending ctx stops the script if it runs.
func (p *Page) Evaluate(ctx context.Context, src string, arg any) (json.RawMessage, error) {
	return p.evaluate(ctx, src, arg, target{}, false)
}

// evaluate is Evaluate with the element tg is, once there is one, or
// with all, the elements its locator finds now.
func (p *Page) evaluate(ctx context.Context, src string, arg any, tg target, all bool) (json.RawMessage, error) {
	if ch := p.c.child; ch != nil {
		return ch.evaluate(ctx, p, src, arg, tg, all)
	}
	var a []byte
	if arg != nil {
		var err error
		if a, err = json.Marshal(arg); err != nil {
			return nil, err
		}
	}
	var out json.RawMessage
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		var top, rt *js.Runtime
		var in page.Node
		var done bool
		var result error
		try := func() (bool, error) {
			if rt == nil {
				var nodes []page.Node
				switch {
				case tg.loc != nil && all:
					ns, err := tg.loc.query(t)
					if err != nil {
						return true, err
					}
					nodes = ns
				case !tg.none():
					n, w, err := p.find(t, tg)
					if err != nil || w != "" {
						return err != nil, err
					}
					nodes = []page.Node{n}
				}
				top, rt = t.rt, t.rt
				if len(nodes) > 0 {
					in = nodes[0]
					var ok bool
					if rt, ok = scriptedBy(t.rt, in); !ok {
						return true, ErrContextDestroyed
					}
				}
				settle := func(v []byte, err error) { done, out, result = true, v, err }
				if !all && !in.IsZero() && in.Type() == page.DocumentNode {
					rt.EvaluateIn(ctx, in, src, a, settle)
				} else {
					rt.EvaluateOn(ctx, src, nodes, all, a, settle)
				}
			}
			if done {
				return true, result
			}
			if t.rt != top {
				return true, ErrContextDestroyed
			}
			if !in.IsZero() {
				if now, ok := scriptedBy(t.rt, in); !ok || now != rt {
					return true, ErrContextDestroyed
				}
			}
			return false, nil
		}
		if d, err := try(); d {
			return nil, err
		}
		return try, nil
	})
	return out, err
}

// Title is the page's document's title.
func (p *Page) Title(ctx context.Context) (string, error) {
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.Title, &browserv1.TitleRequest{PageId: p.id})
		return res.GetTitle(), err
	}
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	var s string
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		s = t.rt.Page().DocumentTitle()
		return nil, nil
	})
	return s, err
}

// URL is the URL of the page's document.
func (p *Page) URL(ctx context.Context) (string, error) {
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.URL, &browserv1.URLRequest{PageId: p.id})
		return res.GetUrl(), err
	}
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	var s string
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		s = t.shownURL()
		return nil, nil
	})
	return s, err
}
