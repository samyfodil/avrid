// Package browser is a web browser built on avrid's pages: a toolbar with
// back, forward and reload buttons and an address field above the page it
// shows, the pages visited, and the window's input shared between the two.
package browser

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/gpu"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/video"
	"github.com/samyfodil/avrid/window"
)

// frameEvery is how often a page that changes is shown again.
const frameEvery = 16 * time.Millisecond

// Window is where the browser shows itself and takes its input from, as
// a window.Window does.
type Window interface {
	Poll(timeout time.Duration) []window.Event
	Show(img *image.RGBA, at image.Point) error
	SetTitle(title string) error
	SetCursor(c string) error
	Size() (width, height int)
}

// Options configure a Tab.
type Options struct {
	// Fetch loads the resource a Request asks for. Nil reads file: URLs
	// from disk and http and https ones from the network, with the
	// headers a browser sends; so does a Fetch that returns ErrNetwork
	// for the requests it leaves to the network. Streams, such as an
	// EventSource's, it answers whole, and WebSockets go to Socket.
	Fetch func(*Request) ([]byte, error)
	// Socket opens the WebSocket a page or its worker asks for, in place
	// of the network; one it returns ErrNetwork for goes to the network,
	// as all do if it is nil. Its context is done once the script closed
	// the socket or left while it opened.
	Socket func(ctx context.Context, req *js.SocketRequest) (js.Socket, error)
	// UserAgent is the user agent string the browser identifies itself
	// with, to servers and to scripts (empty: js.UserAgent).
	UserAgent string
	// MaxMemory is each page's memory limit, bytes (0: the page's
	// default).
	MaxMemory int
	// CJKFonts are the fonts for Chinese, Japanese and Korean text, as
	// page.Options has them.
	CJKFonts [2][]byte
	// EmojiFont is the colour emoji font, as page.Options has it.
	EmojiFont []byte
	// Console takes what pages' scripts log, as js.Options has it.
	Console func(level, msg string)
	// InitScripts are scripts run first in each document the tab loads
	// and in each of its frames, as js.Options has them.
	InitScripts []string
	// Bindings are Go functions the scripts of each document the tab
	// loads, and of each of its frames, call by name on their window, and
	// Workers workers written in Go they start, as js.Options has them.
	Bindings map[string]js.Func
	Workers  map[string]js.GoWorker
	// Parsed, if set, is called on the page's goroutine as each document
	// the tab shows has been parsed, before its deferred scripts run and
	// its DOMContentLoaded event fires: Go reads and changes the document
	// there, and adds the listeners its events call, as a script at its
	// end would.
	Parsed func(*page.Page)
	// ScriptTimeout, if positive, bounds each task a page's scripts run,
	// as js.Options.Timeout does. Chrome has no such bound: with none, a
	// script runs until it ends or the tab is closed or sent elsewhere
	// (halt.go).
	ScriptTimeout time.Duration
	// MaxBody is the most bytes a response's body may have, as it comes
	// and once decoded, past which its request fails (0: 1 GiB).
	MaxBody int
	// Frames, if set, gets a line of timings for each frame shown: ms
	// since the browser started, then the ms the page's scripts and its
	// render took since the last frame, those drawing the viewport, which
	// paints the rows on screen that are not, and showing it in the
	// window took, the window's width and height, whether the last render
	// only moved boxes, its style, layout and paint ms, the ms the page
	// was painted ahead of its viewport since the last frame, and the
	// renders since then: how many, how many laid the page out again and
	// how many scripts forced, and the ms they took, and the ms the page's
	// timers and the work queued for it took.
	Frames io.Writer
	// GPU is where frames are composited: by default on a GPU where there
	// is one and the window gives a handle for it to draw to, as
	// window.Window does on X11, Windows and macOS, else on the CPU and
	// shown with Show. A GPU that fails is tried again later.
	GPU GPUMode
	// HWVideo is when videos decode on hardware, where a host set a
	// video.Accelerator: by default on it, as Chrome does, for those 360
	// lines high or more (video.HWAuto).
	HWVideo video.HWMode
	// MuteAudio plays pages' audio to nothing, as Chrome's --mute-audio
	// does; without it, pages play on the output device a host set with
	// audio.SetDevice, and to nothing where it set none.
	MuteAudio bool
	// Dark shows pages a system in dark mode, as page.Options.Dark does.
	Dark bool
	// Picker shows the dialogs of a page's file inputs, the types their
	// accept attributes name and whether they take more than one. Nil
	// has the tab's window show them where it shows dialogs, as
	// host.Window does, and leaves file inputs without files where it
	// does not.
	Picker FilePicker
	// Notifier shows the notifications pages show, and asks the user
	// whether their origins may; nil has the tab's window show them where
	// it shows the system's, as host.Window does, and where it does not
	// shows them nowhere, firing their events as headless Chrome does,
	// those asked for being denied.
	Notifier Notifier
	// Drag takes the drags the mouse takes out of the page, as a window
	// system takes them to other programs; nil hands them to the window,
	// where it takes them, as host.Window does, and keeps them in the
	// page where it does not.
	Drag Dragger
	// Files is which pages may load file: URLs.
	Files FileAccess
	// Languages are the user's languages, most preferred first, which
	// pages see in navigator.languages and Accept-Language; nil takes the
	// environment's locale.
	Languages []string
	// Navigation, if not nil, is asked before each navigation to another
	// document, whatever asks for it, and before each redirect of one. An
	// error refuses it: the page shown stays, and its history with it.
	Navigation func(Navigation) error
	// Dialog answers the dialogs pages open, as js.Options.Dialog has it.
	Dialog func(kind, message, text string) (string, bool)
	// Print is called as a page prints with window.print(), as
	// js.Options.Print has it: the program prints by its own means. It is
	// called too as avrid's PDF viewer prints its PDF, from its print
	// button or Ctrl+P, unless Printer is set.
	Print func()
	// Printer, if set, is handed the print job of each PDF avrid's
	// viewer prints, from its print button or Ctrl+P, in place of Print
	// being called: the document with its form's values and its strokes,
	// each page drawn as the Printer asks.
	Printer Printer
	// Error takes the errors of the pages' scripts that are not caught,
	// and the tab's own; nil sends them to Console.
	Error func(error)
	// Chrome is shown above the page, as a browser's toolbar, and takes
	// the keys it acts on; nil shows the page alone and leaves every key
	// to it.
	Chrome Chrome
	// HTTPCredentials, if set, answer the servers that ask for them.
	HTTPCredentials *HTTPCredentials
	// Proxy, if set, is the proxy server requests go through, in place of
	// the one the environment names.
	Proxy *Proxy
	// Permissions are the permissions pages have, as js.Options has them:
	// "clipboard-read" lets their scripts read the clipboard, and
	// "notifications" show notifications without asking.
	Permissions []string
	// SecureOrigins are origins whose pages are secure contexts though
	// they are not on https or the local host, as js.Options has them.
	SecureOrigins []string
	// Clipboard is what the tab's pages copy to and paste from, such as
	// the system's, js.NewSystemClipboard; nil gives the tab one of its
	// own. The tabs NewTab makes share the tab's.
	Clipboard *js.Clipboard
	// Crash is what the page shown in place of one that crashed offers.
	Crash Crash
	// PDF, if set, is offered each PDF the tab shows, at the top or in a
	// frame, with its URL, before avrid's viewer shows it, on the page's
	// goroutine: it reports whether it takes it, to show it its own way,
	// and the viewer's frame then stays empty. The document shows the PDF
	// as Chrome's does either way, of type application/pdf, its body an
	// embed of that type.
	PDF func(url string, body []byte) bool

	// intercept, if set, routes each request, and routed reports whether
	// any route is set up; observe is told what happens to each request
	// while watched reports true.
	intercept func(*Request, *gate) *routeAnswer
	routed    func() bool
	// socketsRouted, if set, reports whether any route stands in for
	// WebSockets, from when a document loaded then has a route stand in
	// for each, and socketRoute is what hands a WebSocket to a URL to the
	// route that does, nil if none does.
	socketsRouted func() bool
	socketRoute   func(u string) func(*mockSocket)
	observe       func(netEvent)
	watched       func() bool
	// chooser, if set, is told of each file picker a page opens for file
	// input in, on the page's goroutine, and reports whether it takes it
	// in place of the picker.
	chooser func(rt *js.Runtime, in page.Node, multiple bool) bool
	// chooserOn, if set, reports whether a program watches for file
	// choosers, which File System Access pickers then fail for.
	chooserOn func() bool
	// download, if set, is told of each file a page downloads: where it
	// came from, the name Chrome suggests for it, its bytes as they come,
	// and how to stop it, if it can be.
	download func(u, name string, body io.ReadCloser, stop func())
	// clock, if set, is the clock a new document starts with, if any, and
	// whether it is paused.
	clock func() (*js.FakeTime, bool)
	// jsTab, if set, is the tab's state the page's scripts share: a
	// popup's, which its opener made.
	jsTab *js.Tab
	// httpCache is the HTTP cache the tab shares with the other pages of
	// its context; nil gives it one of its own.
	httpCache *httpCache
	// preflights are the answers to CORS preflights the tab shares with
	// the other pages of its context; nil gives it its own.
	preflights *preflights
	// missingIcons are the favicons the tab shares with the other pages of
	// its browser that there are none of; nil gives it its own.
	missingIcons *missingIcons
	// notices are the notifications the tab's pages show, which it
	// shares with the other pages of its context; nil gives it its own.
	notices *notices
	// openWindow, if set, opens a page of the tab's context at a URL, as
	// js.Options.OpenWindow does.
	openWindow func(url string, done func(bool))
	// blankEntry is set for a page whose about:blank is an entry of its
	// session history, as Playwright has Chrome open a page; otherwise
	// the first page takes the blank one's place.
	blankEntry bool
}

// FileAccess is which pages may load file: URLs, documents and
// subresources alike.
type FileAccess uint8

const (
	// FilesLocal lets the user and pages at file: URLs load them, and no
	// other page, as Chrome does.
	FilesLocal FileAccess = iota
	// FilesNone lets no one load them, the user neither.
	FilesNone
	// FilesAll lets any page load them.
	FilesAll
)

// A Navigation is one Options.Navigation is asked about: to URL, for the
// page at From, empty if the user asked for it, a redirect of the
// document if Redirect.
type Navigation struct {
	URL, From string
	Redirect  bool
}

// localAllowed reports whether the page at from, or the user if from is
// empty, may load u, as Options.Files has it.
func (o *Options) localAllowed(u, from string) bool {
	if !strings.HasPrefix(strings.ToLower(u), "file:") {
		return true
	}
	switch o.Files {
	case FilesNone:
		return false
	case FilesAll:
		return true
	}
	return from == "" || strings.HasPrefix(strings.ToLower(from), "file:")
}

// GPUMode is where a browser composites its frames.
type GPUMode uint8

const (
	// GPUAuto composites on a GPU, not a rasterizer on the CPU, where the
	// window lets one draw to it.
	GPUAuto GPUMode = iota
	// GPUOn composites on any WebGPU device the window lets draw to it,
	// a software one too.
	GPUOn
	// GPUOff composites on the CPU.
	GPUOff
)

// gpuRetry is how long after the GPU fails the browser first tries it
// again, doubled each time it fails again up to gpuRetryMax.
const gpuRetry, gpuRetryMax = 5 * time.Second, 5 * time.Minute

// A Tab is a page in a window, with the pages visited before and after it,
// as a browser's tab has them. It is not safe for concurrent use.
type Tab struct {
	win     Window
	opt     Options
	rt      *js.Runtime
	res     *resources
	loading *loading
	// parsed is set while the page shown has only been parsed, its async,
	// deferred and module scripts and load events left to run once it has
	// been painted.
	parsed  bool
	chrome  Chrome
	origins *js.Origins
	tab     *js.Tab
	// committed, if set, is called once as the next page the tab loads
	// is shown, or fails to load.
	committed func()
	cookies   *cookies.Jar
	// net is the network the browser fetches through, nil if Options
	// gave one.
	net   *network
	gate  *gate
	frame *image.RGBA
	w, h  int
	// lastPress is the last press of a mouse button, which the next one
	// repeats in a double or triple click.
	lastPress mousePress
	// in is the state of the Mouse and Keyboard of automation.
	in input
	// gpu composites and shows the frames, if Options.GPU and the window
	// let it, and layers are the last frame's. Without one, it is tried
	// again from gpuAt, gpuWait after the last failure.
	gpu       *gpu.Compositor
	gpuAt     time.Time
	gpuWait   time.Duration
	gpuWarned bool
	layers    []compose.Layer
	// layersOf is the page the layers were last of, and layersGen counts
	// the pages they have been of.
	layersOf  *page.Page
	layersGen uint64
	// wake is signalled as something comes for the page's scripts from
	// elsewhere, which wakes the main loop waiting for events.
	wake chan struct{}
	// fullscreen is set while the page shows an element fullscreen, its
	// window in fullscreen with no toolbar.
	fullscreen bool
	// main runs the window while Run runs; kept are the layers it last
	// drew scrolled, and regions the page's WheelRegions handed it.
	main    *mainLoop
	kept    []compose.Layer
	regions []page.WheelRegion
	// aheadAt is when the rows of the page ahead of its viewport were
	// last painted.
	aheadAt time.Time

	url string
	// icons is the state of the page's favicon, and errorPage set while
	// the page shown says why one failed to load, which has none.
	icons     favicons
	errorPage bool
	// back and forward are the entries of the session history of the
	// pages before the one shown and after it, nearest last.
	back, forward []js.Entry
	todo          []func()
	// scrollX and scroll are the page's scroll position shown.
	scrollX, scroll float64
	title           string
	shown           bool
	// hidden is the window minimized or otherwise not seen.
	hidden bool
	// blurred is the window without the keyboard.
	blurred bool

	mouse   [2]float64
	over    area
	pressed area
	buttons int
	// inBar is set while the chrome has the keyboard.
	inBar bool

	born time.Time
	// work is how long the page's scripts and render took since the last
	// frame shown, in its frames, and tasks how long its timers and the
	// work queued for it took.
	work, tasks time.Duration
	// picking is set while the user picks files in a dialog, which sends
	// them on picked.
	picking bool
	picked  chan picked
	// dragPaths are the paths of the files dragged over the window, as
	// dragFiles shows them to the page.
	dragPaths []string
	dragFiles []page.File
	// stop is closed by Stop.
	stop     chan struct{}
	stopOnce sync.Once
	// refused is why the last navigation asked for was refused, nil if it
	// was not; before is the session history before it.
	refused *refusal
	before  history
	// framesOnly is set when going back or forward took only the page's
	// frames to other entries of the session history.
	framesOnly bool
	// calls are what other goroutines ask the page's goroutine to do,
	// under callMu; waits are the conditions it looks at after each step,
	// each until it reports true.
	callMu sync.Mutex
	calls  []func()
	waits  []func() bool
	// steps counts the steps the page's goroutine has begun: a count, not
	// a time, since the wall clock on Windows moves in ticks of up to
	// 15.6 ms, in which a step can begin unseen.
	steps atomic.Uint64
	// live is the runtime shown, for other goroutines to stop its scripts
	// (halt.go): stopDue is set once Stop was called haltGrace ago,
	// awayDue while a navigation call has waited as long, under callMu,
	// whose batch counts the calls taken; exiting while the page is to be
	// exited, ended once Run has ended; asked once a request waits for
	// the runtime's scripts, and probing while probe's does.
	live                    atomic.Pointer[js.Runtime]
	stopDue, awayDue, ended atomic.Bool
	exiting, asked, probing atomic.Bool
	batch                   uint64
	// inScript is set while the chrome takes its input at a script's safe
	// point, where the page hears nothing: pageLeft and focusLater are
	// set for the mouse leaving it and the keyboard moving, which it hears
	// once its goroutine is free.
	inScript, pageLeft, focusLater bool
	// hung is the Page Unresponsive dialog shown, and settling is set while
	// settle runs what was asked of the scripts, which does not show it.
	hung     *hungDialog
	settling bool
}

// area is a part of the window: the chrome or the page.
type area uint8

const (
	nowhere area = iota
	inToolbar
	inPage
)

// New makes a tab in win, showing a blank page.
func New(win Window, opt Options) (*Tab, error) {
	return newTab(win, opt, cookies.New(), js.NewOrigins())
}

// NewTab makes a tab of b's browser shown in win: one with b's cookies,
// its pages' storage, clipboard, HTTP cache and answers to CORS
// preflights, as a browser's windows share them, and opt's other options.
// Windows runs several on one goroutine.
func (b *Tab) NewTab(win Window, opt Options) (*Tab, error) {
	opt.Clipboard, opt.httpCache, opt.preflights, opt.notices = b.opt.Clipboard, b.opt.httpCache, b.gate.preflights, b.notices()
	return newTab(win, opt, b.cookies, b.origins)
}

// newTab is New for a tab whose cookies are jar's and whose pages' storage
// origins', which other tabs may share.
func newTab(win Window, opt Options, jar *cookies.Jar, origins *js.Origins) (*Tab, error) {
	w, h := win.Size()
	b := &Tab{win: win, opt: opt, w: max(w, 1), h: max(h, 1), origins: origins, tab: opt.jsTab, cookies: jar, born: mono.Now(), picked: make(chan picked, 1), wake: make(chan struct{}, 1), stop: make(chan struct{})}
	if b.tab == nil {
		b.tab = js.NewTab()
	}
	if b.opt.Clipboard == nil {
		b.opt.Clipboard = js.NewClipboard()
	}
	if c := opt.Chrome; c != nil {
		b.chrome = c
		b.h = max(b.h, c.Height()+1)
		c.Page().SetViewport(b.w, c.Height())
	}
	if p := opt.Proxy; p != nil {
		if _, err := newProxying(p); err != nil {
			return nil, err
		}
	}
	b.net = newNetwork(&b.opt, b.cookies)
	b.net.hints.setViewport(b.w, b.viewHeight())
	own := b.opt.Fetch
	if own == nil {
		b.opt.Fetch = b.net.fetch
	} else {
		b.opt.Fetch = func(r *Request) ([]byte, error) {
			body, err := own(r)
			if errors.Is(err, ErrNetwork) {
				return b.net.fetch(r)
			}
			return body, err
		}
	}
	b.gate = newGate(&b.opt, b.net)
	b.gate.own = own
	if err := b.load("about:blank"); err != nil {
		return nil, err
	}
	return b, nil
}

// tryGPU makes the GPU compositor, as Options.GPU has it, if it is due.
func (b *Tab) tryGPU() {
	if b.gpu != nil || b.opt.GPU == GPUOff || mono.Now().Before(b.gpuAt) {
		return
	}
	hw, ok := b.win.(interface{ Handle() (window.Handle, error) })
	if !ok {
		b.opt.GPU = GPUOff
		return
	}
	wh, err := hw.Handle()
	if errors.Is(err, window.ErrUnsupported) {
		b.opt.GPU = GPUOff
		return
	}
	var c *gpu.Compositor
	if err == nil {
		open := gpu.NewCompositor
		if b.opt.GPU == GPUAuto {
			open = gpu.NewHardwareCompositor
		}
		c, err = open(b.w, b.h)
	}
	if errors.Is(err, gpu.ErrCPUDevice) {
		b.opt.GPU = GPUOff
		return
	}
	if err == nil {
		if err = c.Attach(wh); err != nil {
			c.Close()
		}
	}
	if err != nil {
		b.gpuFailed(err)
		return
	}
	b.gpu, b.gpuWait = c, 0
	if b.opt.Console != nil {
		b.opt.Console("info", "compositing on "+c.Backend)
	}
}

// gpuFailed composites on the CPU until the GPU is tried again later.
func (b *Tab) gpuFailed(err error) {
	if b.gpu != nil {
		b.gpu.Close()
		b.gpu = nil
	}
	b.gpuWait = min(max(2*b.gpuWait, gpuRetry), gpuRetryMax)
	b.gpuAt = mono.Now().Add(b.gpuWait)
	if b.opt.Console != nil && (b.opt.GPU == GPUOn || !b.gpuWarned) {
		b.opt.Console("warn", "compositing on the CPU for "+b.gpuWait.String()+": "+err.Error())
	}
	b.gpuWarned = true
}

// Close closes the page shown, and the one loading when it is ready.
func (b *Tab) Close() error {
	if l := b.loading; l != nil {
		l.mu.Lock()
		l.gone = true
		l.mu.Unlock()
	}
	if b.gpu != nil {
		b.gpu.Close()
		b.gpu = nil
	}
	b.rt.Unload()
	return b.rt.Close()
}

// URL is the URL of the page shown.
func (b *Tab) URL() string { return b.url }

// Stop ends Run, as closing the window does, once the page's goroutine
// next looks: a script that keeps it busy is stopped after haltGrace. It
// is safe to call from any goroutine.
func (b *Tab) Stop() {
	b.stopOnce.Do(func() {
		close(b.stop)
		b.halt(func() bool {
			b.stopDue.Store(true)
			return true
		})
	})
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// run is Run's loop on the page's goroutine.
func (b *Tab) run(u string) error {
	debug.SetPanicOnFault(true)
	defer func() {
		b.ended.Store(true)
		b.settle()
	}()
	if u != "" {
		b.visit(u)
	}
	for {
		var err error
		if crash := panics.Try(func() error {
			err = b.loop()
			return nil
		}); crash != nil {
			b.crashed(crash)
			continue
		}
		return err
	}
}

// crashed closes the page shown, which failed with err, and shows a page
// saying so in its place, as Chrome shows a tab whose page crashed. A
// reload loads the page again.
func (b *Tab) crashed(err error) {
	b.logError(fmt.Errorf("the page crashed: %w", err))
	b.start(navigation{url: b.url, how: js.Replace, crashed: err}, "")
	l := b.loading
	d := <-l.done
	b.loading = nil
	b.commit(l, d)
}

// loop runs the browser until its window is closed.
func (b *Tab) loop() error {
	last, lastFrame := mono.Now(), time.Time{}
	for {
		b.steps.Add(1)
		select {
		case <-b.stop:
			return nil
		default:
		}
		if b.exiting.Load() {
			b.exited()
		}
		b.settle()
		if err := b.rt.Failed(); err != nil {
			b.crashed(err)
		}
		// A frame starts frameEvery after the last one started, or as
		// soon as it ends if it took longer, after the input that came
		// meanwhile; timers due before it run first.
		wait := time.Duration(-1)
		if b.rt.WantsFrame() {
			wait = max(frameEvery-mono.Since(lastFrame), 0)
		}
		if d, ok := b.rt.NextTimer(); ok {
			if d = max(d-mono.Since(last), 0); wait < 0 || d < wait {
				wait = d
			}
		}
		if (b.waiting() || len(b.waits) > 0) && (wait < 0 || wait > loadPoll) {
			wait = loadPoll
		}
		// A page just painted runs its scripts that wait for its parser,
		// and the browser does what they or its parser asked of it, such
		// as a navigation, now, not once something else wakes it.
		if b.parsed || len(b.todo) > 0 {
			wait = 0
		}
		// Until something is due, the page is painted about where it is
		// scrolled to, as many bands at a time as fit before it is.
		if b.shown && !b.hidden && (wait < 0 || wait >= aheadIdle) {
			budget := aheadSlice
			if wait > 0 {
				budget = min(wait-aheadIdle/2, budget)
			}
			if b.rt.Page().PaintAhead(aheadRows, budget) {
				wait = 0
			}
		}
		for _, e := range coalesce(b.win.Poll(wait)) {
			if !b.handle(e) {
				return nil
			}
		}
		b.runCalls()
		// A page is painted as it is shown, as soon as it is parsed, and
		// again once its scripts that wait for the parser have run, before
		// its tasks run, as Chrome paints a page as it loads.
		b.gotFiles()
		fresh := b.poll()
		now := mono.Now()
		if !fresh {
			fresh = b.runLoad()
		}
		if !fresh {
			b.rt.Advance(now.Sub(last))
			b.act()
			b.tasks += mono.Since(now)
		}
		if b.rt.WantsFrame() && now.Sub(lastFrame) >= frameEvery {
			if err := b.rt.Frame(); err != nil {
				return err
			}
			b.work += mono.Since(now)
			lastFrame = now
			b.shown = false
		}
		if x, y := b.rt.Page().ScrollPosition(); x != b.scrollX || y != b.scroll {
			b.scrolled(x, y)
		}
		if !b.shown || b.chromeDirty() {
			b.present()
			b.rt.Presented()
		}
		// Timers that came due while the page was busy run late, once.
		done := mono.Now()
		b.rt.Pass(done.Sub(now))
		last = done
		b.checkWaits()
		b.checkIcons()
	}
}

// aheadRows is how far above and below the viewport the page is painted
// while the browser is idle: Chrome's interest area, the tiles it rasters
// about the viewport.
const aheadRows = 3000

// aheadIdle is the least time until a frame or a timer is due for the
// page to be painted ahead of it meanwhile, and aheadSlice the most it is
// painted ahead at once, which input that comes meanwhile waits for.
const (
	aheadIdle  = 4 * time.Millisecond
	aheadSlice = 8 * time.Millisecond
)

// loadPoll is how often the browser looks for a page or resources
// loading in the background.
const loadPoll = 20 * time.Millisecond

// waiting reports whether a page or a resource of the page shown is on its
// way.
func (b *Tab) waiting() bool {
	if b.loading != nil || b.picking {
		return true
	}
	r := b.res
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pending) > 0
}

// allowed has the page shown fire beforeunload, then asks
// Options.Navigation whether the page at from, or the user if from is
// empty, may go to u, reporting an error it gives, and keeps the session
// history as it is before going, for a navigation the hook refuses later,
// at a redirect, to leave it as it was.
func (b *Tab) allowed(u, from string) bool {
	b.refused = nil
	if b.rt != nil && !b.rt.BeforeUnload() {
		b.refused = &refusal{ErrStayed}
		return false
	}
	if b.opt.Navigation != nil {
		if err := b.opt.Navigation(Navigation{URL: u, From: from}); err != nil {
			b.refused = &refusal{err}
			b.logError(b.refused)
			return false
		}
	}
	b.before = history{slices.Clone(b.back), slices.Clone(b.forward)}
	return true
}

// ErrStayed is the error of a navigation the page stayed for, as the
// answer to its beforeunload dialog was to stay.
var ErrStayed = errors.New("browser: the page stayed, as the answer to its beforeunload dialog was")

// A refusal is the error a navigation was refused with: Options.Navigation's,
// or ErrStayed.
type refusal struct{ err error }

func (r *refusal) Error() string { return "navigation refused: " + r.err.Error() }
func (r *refusal) Unwrap() error { return r.err }

// history is the session history around the page shown.
type history struct{ back, forward []js.Entry }

// logError gives err to Options.Error, else to Options.Console.
func (b *Tab) logError(err error) {
	switch {
	case b.opt.Error != nil:
		b.opt.Error(err)
	case b.opt.Console != nil:
		b.opt.Console("error", err.Error())
	}
}

// later queues fn to run when the input in hand is handled, out of the
// listeners that ask for it.
func (b *Tab) later(fn func()) { b.todo = append(b.todo, fn) }

func (b *Tab) act() {
	for len(b.todo) > 0 {
		fn := b.todo[0]
		b.todo = b.todo[1:]
		fn()
	}
}

// minHeight is the least height the browser takes: its chrome's, and a
// row of the page.
func (b *Tab) minHeight() int {
	if b.chrome == nil {
		return 1
	}
	return b.chrome.Height() + 1
}

// viewHeight is the height of the page's viewport, below the chrome.
func (b *Tab) viewHeight() int { return max(b.h-b.barH(), 1) }

// barH is the height the chrome takes, px: none while the page shows an
// element fullscreen, or without one.
func (b *Tab) barH() int {
	if b.fullscreen || b.chrome == nil {
		return 0
	}
	return b.chrome.Height()
}

// setFullscreen shows the page alone, its window in fullscreen, as it
// shows an element fullscreen, or the toolbar above it again. The page
// takes the window's size as it comes.
func (b *Tab) setFullscreen(on bool) {
	if on == b.fullscreen {
		return
	}
	b.fullscreen = on
	if fw, ok := b.win.(fullscreener); ok {
		fw.SetFullscreen(on)
	}
	b.rt.Page().SetViewport(b.w, b.viewHeight())
	b.net.hints.setViewport(b.w, b.viewHeight())
	if b.pressed == nowhere {
		b.hover(b.areaAt(b.mouse[1]))
	}
	b.shown = false
}

// A fullscreener is a window that can fill the screen.
type fullscreener interface {
	SetFullscreen(on bool) error
}

// screen is the screen and window pages are shown in: the window, its
// toolbar above the viewport.
func (b *Tab) screen() page.Screen { return page.Screen{Window: image.Rect(0, 0, b.w, b.h)} }

// load opens the page at u in place of the one shown, or a page saying
// why it cannot be loaded, and waits for it.
func (b *Tab) load(u string) error {
	b.start(navigation{url: u, user: true}, "")
	l := b.loading
	d := <-l.done
	b.loading = nil
	b.commit(l, d)
	return d.err
}

// errLocal is the error of a page loading file: URL u it may not, as
// Chrome's console has it.
func errLocal(u string) error { return errors.New("Not allowed to load local resource: " + u) }

// visit goes to u, which the user asked for, as a new entry in the
// history.
func (b *Tab) visit(u string) { b.visitFrom(navigation{url: u, user: true}, "") }

// visitFrom is visit for where a link, script or form of the page at from
// sends it.
func (b *Tab) visitFrom(to navigation, from string) {
	switch {
	case !b.opt.localAllowed(to.url, from):
		// The page stays, as in Chrome.
		b.logError(errLocal(to.url))
		return
	case to.how == js.Reload:
		b.reloadFrom(to.user, from)
		return
	case b.sameDocument(to):
		b.rt.Navigate(to.url)
		b.location()
		return
	case !b.allowed(to.url, from):
		return
	}
	at, here := b.leaving()
	if len(here) > 0 {
		to.came = here[at]
		// A navigation to the URL shown takes its entry's place, as
		// HTML's navigate has it and Chrome does, unless it posts.
		if to.how == "" && to.post == nil && to.url == here[at].URL {
			to.how = js.Replace
		}
	}
	if to.how == js.Replace {
		// The document loaded takes the place of the entry shown, keeping
		// its key, and those after it stay.
		if len(here) > 0 {
			later := slices.Clone(here[at+1:])
			slices.Reverse(later)
			b.back = append(b.back, here[:at]...)
			b.forward = append(b.forward, later...)
			to.entry = js.Entry{Key: here[at].Key}
		}
	} else {
		to.how = js.Push
		if len(here) > 0 {
			b.back = append(b.back, here[:at+1]...)
		}
		b.forward = b.forward[:0]
	}
	b.open(to, from)
	b.location()
}

// goBack and goForward go back or forward an entry in the session
// history: one of the page shown's own, as the history API's are, else
// of the page before or after them.
func (b *Tab) goBack() {
	if at, _ := b.entries(); at > 0 {
		b.framesOnly = !b.rt.Traverse(at - 1)
	} else {
		b.traverse(-1)
	}
	b.location()
}

func (b *Tab) goForward() {
	if at, here := b.entries(); at < len(here)-1 {
		b.framesOnly = !b.rt.Traverse(at + 1)
	} else {
		b.traverse(1)
	}
	b.location()
}

// entries are the page shown's own entries in the session history and
// which it is at; none while another page loads.
func (b *Tab) entries() (at int, here []js.Entry) {
	switch {
	case b.loading != nil || b.url == "" || b.url == "about:blank" && !b.opt.blankEntry:
		return 0, nil
	case b.rt == nil:
		return 0, []js.Entry{{URL: b.url}}
	}
	return b.rt.History()
}

// leaving is entries for a page about to be left, the entry it is at
// keeping the state of its form controls, as in Chrome.
func (b *Tab) leaving() (at int, here []js.Entry) {
	at, here = b.entries()
	if len(here) > 0 && b.rt != nil && b.loading == nil {
		here[at].Form = b.rt.FormState()
	}
	return at, here
}

// traverse goes to the page delta entries of the session history back, if
// negative, from the page shown's first, or forward from its last, if
// there is one. The page's document takes back the entries around it
// that were its own, and its frames', as a document Chrome loads again
// keeps its document sequence number.
func (b *Tab) traverse(delta int) {
	at, here := b.leaving()
	to := navigation{user: true, how: js.Traverse}
	if len(here) > 0 {
		to.came = here[at]
	}
	ahead := slices.Clone(b.forward)
	slices.Reverse(ahead)
	all := slices.Concat(b.back, here, ahead)
	var i int
	switch {
	case delta < 0 && -delta <= len(b.back):
		i = len(b.back) + delta
	case delta > 0 && delta <= len(b.forward):
		i = len(b.back) + len(here) + delta - 1
	default:
		return
	}
	to.entry = all[i]
	to.url = to.entry.URL
	to.post = b.posted(to.entry.Post)
	if !b.allowed(to.url, "") {
		return
	}
	lo, hi := i, i+1
	if doc := all[i].Doc; doc != 0 {
		for lo > 0 && all[lo-1].Doc == doc {
			lo--
		}
		for hi < len(all) && all[hi].Doc == doc {
			hi++
		}
	}
	to.steps, to.stepAt = slices.Clone(all[lo:hi]), i-lo
	b.back = slices.Clone(all[:lo])
	b.forward = slices.Clone(all[hi:])
	slices.Reverse(b.forward)
	b.open(to, "")
}

// posted is what a form posted for the entry of upload identifier id, nil
// for none.
func (b *Tab) posted(id uint64) *posted {
	if typ, body, ok := b.tab.Posted(id); ok && id != 0 {
		return &posted{typ: typ, body: body}
	}
	return nil
}

// reload loads the page shown again, as the entry it is at, taking back
// its other entries of the session history, as in Chrome.
func (b *Tab) reload() { b.reloadFrom(true, "") }

// reloadFrom is reload for the page at from, which asked for it, by a
// script or a refresh, with the user's activation if user, or for the
// user if from is empty.
func (b *Tab) reloadFrom(user bool, from string) {
	if !b.allowed(b.url, from) {
		return
	}
	to := navigation{url: b.url, user: user, how: js.Reload}
	if at, here := b.entries(); len(here) > 0 {
		to.entry, to.came = here[at], here[at]
		to.steps, to.stepAt = here, at
		to.post = b.posted(to.entry.Post)
	}
	if from != "" {
		// A page that reloads itself made the entry it reloads.
		to.entry.Initiator = initiatorOf(from)
	}
	b.open(to, from)
	b.location()
}

// target is the URL of the page loading, or else of the page shown.
func (b *Tab) target() string {
	if l := b.loading; l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.url
	}
	return b.url
}

// sameDocument reports whether nav goes within the page shown, to a
// fragment of it, which is then the page's own entry in its session
// history rather than another page.
func (b *Tab) sameDocument(nav navigation) bool {
	if nav.post != nil || b.rt == nil || b.loading != nil {
		return false
	}
	cur, err1 := url.Parse(b.url)
	to, err2 := url.Parse(nav.url)
	if err1 != nil || err2 != nil || to.Fragment == "" && !strings.HasSuffix(nav.url, "#") {
		return false
	}
	c, t := *cur, *to
	c.Fragment, t.Fragment, c.RawFragment, t.RawFragment = "", "", "", ""
	return c == t
}

// open loads the page nav goes to, for the page at from if not empty.
func (b *Tab) open(nav navigation, from string) {
	b.start(nav, from)
	// The address shows while the page loads.
	b.location()
}

// toFragment scrolls the element whose id is id into view, as Chrome
// scrolls to a fragment: to its top, and across only if it is not in
// view.
func (b *Tab) toFragment(id string) {
	if n := b.rt.Page().ElementByID(id); !n.IsZero() {
		n.ScrollIntoView(page.ScrollStart, page.ScrollIfNeeded)
	}
}

// scrolled shows the page scrolled to y, the mouse over what it is over
// there.
func (b *Tab) scrolled(x, y float64) {
	b.scrollX, b.scroll, b.shown = x, y, false
	if b.over == inPage {
		b.rt.Page().MouseMove(b.mouse[0]+x, b.mouse[1]-float64(b.barH())+y, page.Mods{})
	}
}

// show shows the toolbar and, below it, the page at its scroll position.
func (b *Tab) show() {
	p := b.rt.Page()
	t0 := mono.Now()
	var t1 time.Time
	b.tryGPU()
	if b.gpu != nil {
		var err error
		if t1, err = b.showGPU(p); err != nil {
			b.gpuFailed(err)
		}
	}
	if b.gpu == nil {
		t1 = b.showCPU(p)
	}
	b.shown = true
	if w := b.opt.Frames; w != nil {
		ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
		st := p.Stats
		fmt.Fprintf(w, "%.1f %.2f %.2f %.2f %d %d %t %.2f %.2f %.2f %.2f %d %d %d %.2f %.2f\n", ms(t0.Sub(b.born)), ms(b.work), ms(t1.Sub(t0)), ms(mono.Since(t1)),
			b.w, b.h, st.Moved, ms(st.Style), ms(st.Layout), ms(st.Paint), ms(st.Ahead), st.Renders, st.Laid, st.Forced, ms(st.Rendering), ms(b.tasks))
		p.Stats.Ahead, p.Stats.Renders, p.Stats.Laid, p.Stats.Forced, p.Stats.Rendering = 0, 0, 0, 0, 0
	}
	b.work, b.tasks = 0, 0
	t := strings.TrimSpace(p.Title)
	if t == "" {
		t = b.url
	}
	if t != b.title {
		b.title = t
		b.win.SetTitle(t)
	}
	b.setCursor()
}

// showCPU draws the frame on the CPU and shows it with Show, and is when
// it was drawn.
func (b *Tab) showCPU(p *page.Page) time.Time {
	if b.frame == nil || b.frame.Rect.Dx() != b.w || b.frame.Rect.Dy() != b.h {
		b.frame = image.NewRGBA(image.Rect(0, 0, b.w, b.h))
	}
	f := b.frame
	var bar *image.RGBA
	if b.barH() > 0 {
		bar = b.chromeImage()
	}
	for y := range min(b.barH(), b.h) {
		row := f.Pix[y*f.Stride : y*f.Stride+4*b.w]
		n := 0
		if y < bar.Rect.Dy() {
			n = copy(row, bar.Pix[y*bar.Stride:y*bar.Stride+4*min(bar.Rect.Dx(), b.w)])
		}
		fill(row[n:])
	}
	p.SetAhead(0)
	p.DrawViewport(f, image.Point{0, b.barH()})
	b.scrollX, b.scroll = p.ScrollPosition()
	t1 := mono.Now()
	if err := b.win.Show(f, image.Point{}); err != nil {
		b.logError(err)
	}
	return t1
}

// layerToolbar is the ID of the chrome's layer, apart from the page's.
const layerToolbar = 1 << 40

// showGPU composites the frame's layers on the GPU and presents it, and
// is when it was composited.
func (b *Tab) showGPU(p *page.Page) (time.Time, error) {
	c := b.gpu
	if err := c.Resize(b.w, b.h); err != nil {
		return time.Time{}, err
	}
	th := min(b.barH(), b.h)
	const white = 0xffffffff
	ls := b.layers[:0]
	if th > 0 {
		bar := b.chromeImage()
		bw, bh := min(bar.Rect.Dx(), b.w), min(bar.Rect.Dy(), th)
		if bw > 0 && bh > 0 {
			ls = append(ls, compose.Layer{Pix: bar.Pix, Stride: bar.Stride, W: bar.Rect.Dx(), H: bar.Rect.Dy(), Src: image.Rect(0, 0, bw, bh), ID: layerToolbar})
		}
		if bw < b.w {
			ls = append(ls, compose.Layer{Src: image.Rect(max(bw, 0), 0, b.w, th), At: image.Pt(max(bw, 0), 0), Color: white})
		}
		if bh < th {
			ls = append(ls, compose.Layer{Src: image.Rect(0, max(bh, 0), b.w, th), At: image.Pt(0, max(bh, 0)), Color: white})
		}
	}
	if p != b.layersOf {
		// Another page's layers have the IDs and may have the band
		// versions of this one's.
		b.layersOf = p
		b.layersGen++
	}
	n := len(ls)
	if b.main != nil {
		// The rows ahead are painted again as they change only now and
		// then, the compositor scrolling to them as they were meanwhile.
		ahead := 0
		if now := mono.Now(); now.Sub(b.aheadAt) >= aheadEvery {
			ahead, b.aheadAt = b.h-b.barH(), now
		}
		p.SetAhead(ahead)
	}
	ls = p.ViewportLayers(image.Point{0, b.barH()}, ls)
	for i := n; i < len(ls); i++ {
		if ls[i].ID != 0 {
			ls[i].ID ^= b.layersGen << 44
		}
	}
	b.layers = ls
	b.scrollX, b.scroll = p.ScrollPosition()
	if err := c.Draw(ls); err != nil {
		return time.Time{}, err
	}
	if b.main != nil {
		b.ahead(ls)
	}
	t1 := mono.Now()
	if b.main != nil && b.main.hold {
		return t1, nil
	}
	err := c.Present()
	if err != nil {
		// A window resized since is configured again on the next try.
		err = c.Present()
	}
	return t1, err
}

func fill(row []byte) {
	for i := range row {
		row[i] = 0xff
	}
}

func (b *Tab) setCursor() {
	c := ""
	switch b.over {
	case inToolbar:
		c = b.chrome.Page().CursorAt(b.mouse[0], b.mouse[1])
	case inPage:
		c = b.rt.Page().CursorAt(b.mouse[0]+b.scrollX, b.mouse[1]-float64(b.barH())+b.scroll)
	}
	if c == "" || c == "auto" {
		c = "default"
	}
	b.win.SetCursor(c)
}

func (b *Tab) areaAt(y float64) area {
	if h := b.barH(); h > 0 && y < float64(h) {
		return inToolbar
	}
	return inPage
}

// coalesce merges each run of wheel events at one point with the same
// keys held into one that scrolls as far as they all do, as Chrome
// coalesces the wheel events a frame has not yet handled.
func coalesce(evs []window.Event) []window.Event {
	out := evs[:0]
	for _, e := range evs {
		if k := len(out) - 1; k >= 0 && e.Kind == window.Wheel && out[k].Kind == window.Wheel && out[k].X == e.X && out[k].Y == e.Y && out[k].Mods == e.Mods {
			out[k].DX += e.DX
			out[k].DY += e.DY
			continue
		}
		out = append(out, e)
	}
	return out
}

// pagePoint is window point (x, y) in the page.
func (b *Tab) pagePoint(x, y float64) (float64, float64) {
	sx, sy := b.rt.Page().ScrollPosition()
	return x + sx, y - float64(b.barH()) + sy
}

// hover moves the mouse into area a, out of the other one.
func (b *Tab) hover(a area) {
	if a == b.over {
		return
	}
	switch {
	case b.over == inToolbar:
		b.chrome.Page().MouseMove(-1, -1, page.Mods{})
	case b.over == inPage && b.inScript:
		b.pageLeft = true
	case b.over == inPage:
		b.rt.Page().MouseMove(-1, -1, page.Mods{})
	}
	b.over = a
}

// focusPage gives the keyboard back to the page from the chrome.
func (b *Tab) focusPage() {
	if f := b.chrome.Page().Focused(); !f.IsZero() {
		f.Blur()
	}
	b.inBar = false
	b.syncFocus()
}

// chromeKeys has the chrome have the keyboard while an element of it has
// focus, and the page have it back once none has.
func (b *Tab) chromeKeys() {
	b.inBar = b.chromeFocused()
	b.syncFocus()
}

// syncFocus tells the chrome and the page whether they have the
// keyboard: the chrome while the window does, and the page while the
// window does and the chrome does not, as Chrome's page loses focus to
// its omnibox.
func (b *Tab) syncFocus() {
	if b.chrome != nil {
		b.chrome.Page().SetWindowFocus(!b.blurred)
	}
	if b.inScript {
		b.focusLater = true
	} else if b.rt != nil {
		b.rt.Page().SetWindowFocus(!b.blurred && !b.inBar)
	}
}

// handle passes window event e on to the toolbar or the page, and reports
// false for one that closes the window.
// clicks is how many presses in a row MouseDown e is, as Chrome's
// ui::MouseEvent counts them unless e says.
func (b *Tab) clicks(e window.Event) int {
	l := &b.lastPress
	now := mono.Now()
	n := 1
	if l.n > 0 && e.Button == l.e.Button && e.Mods == l.e.Mods && now.Sub(l.at) <= 500*time.Millisecond &&
		math.Abs(e.X-l.e.X) <= 2 && math.Abs(e.Y-l.e.Y) <= 2 {
		n = min(l.n+1, 3)
	}
	if e.Clicks > 0 {
		n = e.Clicks
	}
	*l = mousePress{e: e, at: now, n: n}
	return n
}

// A mousePress is a MouseDown and when it came.
type mousePress struct {
	e  window.Event
	at time.Time
	n  int
}

func (b *Tab) handle(e window.Event) bool {
	m := page.Mods(e.Mods)
	p := b.rt.Page()
	px, py := b.pagePoint(e.X, e.Y)
	switch e.Kind {
	case window.Close, window.Closed:
		return false
	case window.Expose:
		b.shown = false
	case window.Hidden, window.Visible:
		b.hidden = e.Kind == window.Hidden
		b.rt.SetHidden(b.hidden)
		b.shown = false
	case window.Windowed:
		b.rt.ExitFullscreen()
	case window.Focus, window.Blur:
		b.blurred = e.Kind == window.Blur
		b.syncFocus()
		b.shown = false
	case window.Resize:
		b.w, b.h = max(e.Width, 1), max(e.Height, b.minHeight())
		if b.chrome != nil {
			b.chrome.Page().SetViewport(b.w, b.chrome.Height())
		}
		p.SetViewport(b.w, b.viewHeight())
		p.SetScreen(b.screen())
		b.net.hints.setViewport(b.w, b.viewHeight())
		b.shown = false
	case window.MouseMove:
		b.mouse = [2]float64{e.X, e.Y}
		a := b.pressed
		if a == nowhere {
			a = b.areaAt(e.Y)
		}
		b.hover(a)
		if a == inToolbar {
			b.chrome.Page().MouseMove(e.X, e.Y, m)
		} else {
			p.MouseMove(px, py, m)
			if e.X < 0 || e.Y < float64(b.barH()) || e.X >= float64(b.w) || e.Y >= float64(b.h) {
				b.dragOut(p)
			}
		}
		b.setCursor()
	case window.MouseLeave:
		if b.pressed == nowhere {
			b.hover(nowhere)
		}
	case window.DragEnd:
		p.DragOutEnd(e.Effect)
	case window.MouseDown:
		if (e.Button == 3 || e.Button == 4) && b.chrome != nil && b.chrome.Shortcut(e) {
			return true
		}
		a := b.pressed
		if a == nowhere {
			a = b.areaAt(e.Y)
			b.pressed = a
		}
		b.buttons++
		b.hover(a)
		if a == inToolbar {
			b.chrome.Page().MouseDown(e.X, e.Y, e.Button, b.clicks(e), m)
			b.chromeKeys()
		} else {
			if b.inBar {
				b.focusPage()
			}
			userInput(p)
			p.MousePressed()
			p.MouseDown(px, py, e.Button, b.clicks(e), m)
		}
	case window.MouseUp:
		if (e.Button == 3 || e.Button == 4) && b.chrome != nil && b.chrome.Shortcut(e) {
			return true
		}
		a := b.pressed
		if a == nowhere {
			a = b.areaAt(e.Y)
		}
		if b.buttons--; b.buttons <= 0 {
			b.buttons, b.pressed = 0, nowhere
		}
		if a == inToolbar {
			b.chrome.Page().MouseUp(e.X, e.Y, e.Button, m)
			b.chromeKeys()
		} else {
			userInput(p)
			p.MouseReleased()
			p.MouseUp(px, py, e.Button, m)
		}
		if b.pressed == nowhere {
			b.hover(b.areaAt(e.Y))
		}
	case window.DragOver:
		if b.areaAt(e.Y) == inPage {
			if !slices.Equal(e.Paths, b.dragPaths) {
				b.dragPaths, b.dragFiles = e.Paths, draggedFiles(e.Paths)
			}
			p.DragIn(px, py, dragItems(e.Items), b.dragFiles, m)
		} else {
			p.DragInLeave()
		}
	case window.DragLeave:
		p.DragInLeave()
	case window.Drop:
		if b.areaAt(e.Y) == inPage {
			p.DropIn(px, py, dragItems(e.Items), page.ReadFiles(e.Paths), m)
		} else {
			p.DragInLeave()
		}
	case window.Wheel:
		if b.areaAt(e.Y) == inPage {
			userInput(p)
			p.WheelAt(px, py, e.DX, e.DY, m)
		}
	case wheelBegins, wheelTurn:
		if b.areaAt(e.Y) == inPage {
			userInput(p)
			p.WheelTurned(px, py, e.DX, e.DY, m, e.Kind == wheelBegins)
		}
	case wheelHeard:
		if b.areaAt(e.Y) == inPage {
			userInput(p)
			p.WheelHeard(px, py, e.DX, e.DY, m)
		}
	case glided:
		if e.Precise {
			p.Wheel(0, e.DY)
		} else {
			p.Glided(e.DY)
		}
	case wheelEnds:
		p.WheelEnded()
	case window.KeyDown:
		if b.fullscreen && e.Key == "Escape" {
			b.rt.ExitFullscreen()
			return true
		}
		if b.chrome != nil && b.chrome.Shortcut(e) {
			b.chromeKeys()
			return true
		}
		if b.inBar {
			b.chrome.Page().KeyDown(e.Key, e.Code, m)
			b.chromeKeys()
			return true
		}
		userInput(p)
		p.KeyPressed()
		p.KeyDown(e.Key, e.Code, m)
	case window.KeyUp:
		if b.inBar {
			b.chrome.Page().KeyUp(e.Key, e.Code, m)
		} else {
			p.KeyUp(e.Key, e.Code, m)
		}
	}
	return true
}

// userInput tells the document focused in page p of input to it, as
// Chrome tells it before dispatching the input.
func userInput(p *page.Page) {
	for p.FocusedFrame() != nil {
		p = p.FocusedFrame()
	}
	p.UserInput()
}

// URL is what is typed into an address field, or given on a command line,
// as a URL: a URL as it is, a file's path as a file: URL, and anything
// else as an https one.
func URL(s string) string {
	s = strings.TrimSpace(s)
	// A host and port, as localhost:8080, parses as a scheme and the rest.
	if u, err := url.Parse(s); err == nil && len(u.Scheme) > 1 && !isPort(u.Opaque) {
		return s
	}
	path, frag, _ := strings.Cut(s, "#")
	if _, err := os.Stat(path); err == nil || strings.HasPrefix(s, "/") || strings.HasPrefix(s, ".") {
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = path
		}
		p := filepath.ToSlash(abs)
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		return (&url.URL{Scheme: "file", Path: p, Fragment: frag}).String()
	}
	return "https://" + s
}

func isPort(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			if c == '/' {
				break
			}
			return false
		}
	}
	return true
}
