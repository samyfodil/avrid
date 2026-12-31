// Package js runs a page's scripts: a warp JS runtime with the DOM, events,
// timers and animation frames of a browser window, over a live page.Page.
//
// Scripts and Go drive the same document and the same events. A listener
// a script adds is a page listener, so input Go gives the page reaches it,
// and a Go listener sees what scripts dispatch. The page package does not
// need this one: a page without scripts is driven from Go alone.
//
// Time is the runtime's own clock, which Advance moves: timers fire as it
// passes them, in order, and Frame runs the animation frame callbacks at
// its time. A real loop advances it by the time that went by; a test, by
// what it wants to have passed.
//
// A Runtime, like its page, is not safe for concurrent use.
package js

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/gpu"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

//go:embed prelude.js
var prelude string

// Handling is how a document loaded takes its place in the session
// history, as the navigation API names it: a new entry after the current
// one, in place of it, the current one loaded again, or another entry
// gone back or forward to.
type Handling string

const (
	Push     Handling = "push"
	Replace  Handling = "replace"
	Reload   Handling = "reload"
	Traverse Handling = "traverse"
)

// Entry is an entry of the session history: its URL, and the key and id
// the navigation API gives it, which an entry loaded again keeps.
type Entry struct {
	URL string `json:"url"`
	Key string `json:"key,omitempty"`
	ID  string `json:"id,omitempty"`
	// Scroll is where the document was scrolled to at the entry, and
	// Restoration whether that is restored: "auto", as if empty, or
	// "manual".
	Scroll      *[2]float64 `json:"scroll,omitempty"`
	Restoration string      `json:"restoration,omitempty"`
	// Initiator is the origin of the document that made the entry, empty
	// for one the user made, and Referrer the referrer its document was
	// loaded with.
	Initiator string `json:"initiator,omitempty"`
	Referrer  string `json:"referrer,omitempty"`
	// Post identifies what a form posted to load the entry's document, 0
	// for none: Chrome's upload identifier, under which the HTTP cache
	// keeps the response, for going back to it.
	Post uint64 `json:"post,omitempty"`
	// State and NavState are the entry's classic and navigation API
	// states, serialized, and Form the state of its document's form
	// controls, as Page.FormState gives it.
	State    []byte `json:"-"`
	NavState []byte `json:"-"`
	Form     []byte `json:"-"`
	// Doc identifies the document the entry is of, and Own which of the
	// entries of its own it is; Frames are the entries of its frames at
	// it, by their paths, which loading the document again for the entry
	// loads them at.
	Doc    uint64                `json:"-"`
	Own    int                   `json:"-"`
	Frames map[string]FrameEntry `json:"-"`
}

// A FrameEntry is a frame's entry in the session history: its document,
// by its number among those of the page's frames, the entries of the
// document's own, and which of them it is.
type FrameEntry struct {
	Doc int
	Own []Entry
	At  int
}

// History is the session history a page loads into: the entries of other
// documents before its own and after them, nearest last and first, the
// entry it loads as, the one it was at before and how it got there; the
// zero History is a page loaded on its own.
type History struct {
	Before []Entry  `json:"before"`
	After  []Entry  `json:"after"`
	Entry  Entry    `json:"entry"`
	From   Entry    `json:"from"`
	How    Handling `json:"how"`
	// Own are the entries of the document's own it had, for one a
	// traversal loads again, and OwnAt the one of them it loads as.
	Own   []Entry `json:"own,omitempty"`
	OwnAt int     `json:"ownAt,omitempty"`
	// Steps are the entries of the session history of the document a
	// traversal loads again, its own and its frames', which it takes back
	// in place of Own, and StepAt the one of them it loads as.
	Steps  []Entry `json:"-"`
	StepAt int     `json:"-"`
}

// Options configure a Runtime.
type Options struct {
	// Console takes what scripts write with console.log and the rest, by
	// level: "log", "info", "debug", "warn", "error" or "alert". Nil
	// drops it.
	Console func(level, msg string)
	// Dialog answers the dialogs a page's scripts open, of kind "alert",
	// "confirm" or "prompt", with message and, for a prompt, the text it
	// starts with: the text the user gave, for a prompt, and whether they
	// accepted it. It runs on the page's goroutine, which waits for it.
	// Nil dismisses each, as Chrome with no one to answer, an alert going
	// to Console at level "alert".
	Dialog func(kind, message, text string) (string, bool)
	// Print is called as a script prints its document or a frame's with
	// window.print(), between the beforeprint and afterprint events, on
	// the page's goroutine, which waits for it. avrid lays out no pages
	// and applies no @media print rules: the program prints by its own
	// means. Nil prints nothing, the events still firing.
	Print func()
	// PrintPDF, if set, is handed the print job of the PDF avrid's viewer
	// shows as its print button or Ctrl+P prints it, on the page's
	// goroutine, in place of Print; the job draws its pages on whatever
	// goroutine asks.
	PrintPDF func(job *page.PDFPrintJob)
	// Error takes the exceptions scripts throw and do not catch, and the
	// scripts that fail to load. Nil sends them to Console as errors.
	Error func(error)
	// Memory is the JS heap's size limit in bytes (0: HeapLimit).
	Memory int
	// Navigate takes the URL a link or script sends the page to, and how
	// the document loaded there takes its place in the session history,
	// as a browser loads another document there; a link to the same
	// document, or history.pushState, only changes its URL; policy is
	// the referrer policy the request for it has, "" for the default.
	// Nil ignores it.
	Navigate func(url string, how Handling, policy string)
	// Refresh is the Refresh header of the document's response, which
	// refreshes it as a meta element's would.
	Refresh string
	// Post takes where a form that posts sends the page, and the body it
	// sends there, of content type typ, as a browser loads the response
	// there. Nil ignores it.
	Post func(url, typ string, body []byte)
	// Download takes what a link with a download attribute downloads in
	// place of following it. Nil follows it as a link without one.
	Download func(Download)
	// URLChanged takes the page's URL each time it changes without
	// another document loading: a navigation to a fragment, or the
	// history API's; push is set if it is a new entry of the session
	// history, after which none are left forward.
	URLChanged func(url string, push bool)
	// Traverse takes how many entries of the session history to go back,
	// if negative, from the page's first, or forward from its last, as
	// history.go asks beyond the page's own.
	Traverse func(delta int)
	// History is the session history the page loads into.
	History History
	// Fetch answers the requests of fetch and XMLHttpRequest. Without it a
	// GET is fetched through the page, as what it shows; other methods
	// fail. With Clock, it is called from other goroutines too, for the
	// asynchronous requests, and as sendBeacon sends.
	Fetch func(*Request) (*Response, error)
	// Origins keeps localStorage and IndexedDB for each origin, which the
	// page and its frames and workers take theirs from; nil gives the page
	// its own.
	Origins *Origins
	// Clipboard is what the page and its frames copy to and paste from;
	// nil gives the page its own.
	Clipboard *Clipboard
	// Permissions are the names of the permissions the page has in a
	// secure context, as navigator.permissions names them, beyond those
	// Chrome grants without asking: "clipboard-read" lets its scripts
	// read the clipboard.
	Permissions []string
	// SecureOrigins are origins whose documents are secure contexts though
	// their URLs are not potentially trustworthy, as Chrome's
	// --unsafely-treat-insecure-origin-as-secure has them, such as
	// "http://test".
	SecureOrigins []string
	// ServiceWorker is the client of a service worker the page is, which
	// fetched it: Origins.ServiceWorkerClient's for its URL, nil if none.
	ServiceWorker *ServiceWorkerClient
	// Tab keeps sessionStorage for each origin in the tab the page is in,
	// which the page and its frames take theirs from; nil gives the page
	// its own.
	Tab *Tab
	// FrameResources, if set, is the page.Options.Resources of the page of
	// a frame's document at url, in iso, which loads what it shows as
	// that document's; without it, a frame's page loads what it shows as
	// the page does.
	FrameResources func(url string, iso Isolation) func(string, page.Kind) ([]byte, error)
	// FrameReferred, if set, is the page.Options.Referred of the page of
	// a frame's document at url, in iso, for FrameResources'.
	FrameReferred func(url string, iso Isolation) func(string, page.Kind, string) ([]byte, error)
	// FrameTiming, if set, is the page.Options.Timing of the page of a
	// frame's document at url, in iso, for FrameResources'.
	FrameTiming func(url string, iso Isolation) func(string, page.Kind) (page.Timing, bool)
	// Preloaded, if set, is the response a link preload of a URL as a kind
	// got, without its body, for a fetch that takes it, and FramePreloaded
	// that of a frame's document at url, in iso.
	Preloaded      func(url string, kind page.Kind) (*Response, bool)
	FramePreloaded func(url string, iso Isolation) func(string, page.Kind) (*Response, bool)
	// Modules, if set, are module scripts compiled as they were fetched,
	// which the page and its frames take rather than compile, and Scripts
	// the classic scripts.
	Modules *Modules
	Scripts *Scripts
	// Navigation, if set, is how the page's document was fetched, its
	// Start when its navigation began, which performance.now counts from
	// with Clock.
	Navigation *page.Timing
	// Socket opens the WebSockets of the page's scripts, until ctx is
	// done; without it they open with the least of a handshake, without
	// cookies.
	Socket func(ctx context.Context, req *SocketRequest) (Socket, error)
	// Stream answers the requests of EventSource, as Fetch answers
	// fetch's, with the body read as it comes, until ctx is done; without
	// it the body comes whole, through Fetch.
	Stream func(ctx context.Context, req *Request) (*Stream, error)
	// Loaded, if set, is called once the load event has fired at the
	// window, on the page's goroutine.
	Loaded func()
	// Wake, if set, is called, from any goroutine, as something comes for
	// the page's scripts from elsewhere, such as a message on a
	// WebSocket, for its tasks to be run.
	Wake func()
	// Fullscreen, if set, puts the browser's window in fullscreen, or
	// out of it, as the page shows an element fullscreen or stops. The
	// page goes on without waiting for the window to take its new size,
	// as Chrome's renderer does once its browser has hidden its toolbar.
	Fullscreen func(on bool)
	// Pick shows the File System Access pickers a page's scripts ask for,
	// calling done, on the page's goroutine, with the paths picked, none
	// if the user cancelled, or ErrPickIntercepted. Nil cancels each at
	// once, as headless Chrome does.
	Pick func(p Pick, done func(paths []string, err error))
	// Notify shows a notification a page's script made, once its
	// origin may show them, and returns what closes it, as the page's
	// close() does. It calls event on the page's goroutine: with "show"
	// as it shows, or "error" if it cannot, then "click" each time the
	// user clicks it and "close" once it closes; event reports whether
	// the page that made it is still there to hear it. Nil shows them
	// nowhere, each still firing its events as one shown does, as
	// headless Chrome fires them.
	Notify func(n Notification, event func(kind string) bool) (close func())
	// NotifyPermission asks the user whether a page's origin may show
	// notifications, as Notification.requestPermission does, and calls
	// done on the page's goroutine with NotificationsGranted,
	// NotificationsDenied or, if they decided nothing,
	// NotificationsDefault. Nil denies each, as headless Chrome does.
	NotifyPermission func(origin string, done func(state string))
	// NotifyPersistent shows a notification a service worker
	// registration shows, as Notify does a page's but for the registration,
	// outliving the page: under n.ID, which the next it shows of that ID
	// takes the place of, closing nothing. It calls done once it shows or
	// fails to, and event, on any goroutine, with "click" and the index in
	// n.Actions of the button the user clicked, -1 for none, each time
	// they click it, and with "close" once the user or the system closes
	// it. The function it returns closes it, after which nothing more is
	// reported. Nil keeps them for getNotifications without showing them.
	NotifyPersistent func(n Notification, done func(error), event func(kind string, action int)) (close func())
	// OpenWindow opens a new window of the browser at url, as Chrome
	// opens a tab for a service worker's clients.openWindow, calling done,
	// on any goroutine, once its document committed, or failed to. Nil
	// opens none.
	OpenWindow func(url string, done func(ok bool))
	// Cookies is the jar the page, its frames and its workers read and
	// write cookies in, for document.cookie and cookieStore; nil gives the
	// page one of its own.
	Cookies *cookies.Jar
	// Referrer is document.referrer: the Referer the request for the page
	// carried, empty for none.
	Referrer string
	// UserAgent is navigator.userAgent (empty: UserAgent), and Languages
	// navigator.languages (nil: Languages()).
	UserAgent string
	Languages []string
	// Timeout bounds each task a script runs, a timer, an event's
	// listeners or a script itself: one that runs longer is stopped
	// with an error it cannot catch (0: no bound).
	Timeout time.Duration
	// InitScripts are scripts run, in order, in each window the page and
	// its frames make, before any of its document's: its document empty
	// and loading, as Playwright's addInitScript runs them.
	InitScripts []string
	// Bindings are Go functions the scripts of each window call by name,
	// put on the window before its init scripts run. A call runs its Func
	// there and then, on the page's goroutine, so it may read and change
	// the document, and returns what the Func returns; Async makes one
	// the scripts call as an async function, and Call.Pending and
	// NewPromise a promise Go settles later. Neither starts a goroutine.
	Bindings map[string]Func
	// Workers are workers written in Go, which the scripts of each window
	// start by name, with new Worker('go:<name>'), each on a goroutine of
	// its own.
	Workers map[string]GoWorker
	// Clock has performance.now and event times count the time passing as
	// scripts run too, from the clock Advance and Pass move, as a browser's
	// do; without it they read that clock alone, which stands still while
	// a task runs.
	Clock bool
	// Time, if set, is the time Date reads in place of the system's, as
	// SetTime sets it; Paused starts the clock paused, as Pause does.
	Time   *FakeTime
	Paused bool

	// parent is the runtime of the page a frame's window is in, which the
	// window has from the start, as its parser's scripts may ask, and
	// frame and frameDoc the frame's path and its document's number in
	// the session history.
	parent   *Runtime
	frame    string
	frameDoc int
	// guestOf is the runtime whose VM a frame's window shares, as a
	// frame of its parent's origin does in Chrome, and realm the context
	// it runs in there.
	guestOf *Runtime
	realm   wjs.Value
	// adopt is the global object of the initial about:blank window of the
	// frame a document of its origin replaced, which the document's window
	// takes what scripts gave over from, and adoptTables the tables of the
	// page's windows that window shared.
	adopt, adoptTables wjs.Value
}

// The Flags package js keeps on nodes: a script that ran, as the HTML
// standard's "already started", an element whose on* attributes are
// compiled, a link element whose loading is followed, an image element
// whose image data was updated, a meta element whose pragma was
// processed, and an iframe a script put in the document.
const (
	flagRan page.Flags = 1 << iota
	flagBound
	flagLinked
	flagImaged
	flagPragma
	flagScripted
	flagMedia
)

// Runtime is a page's window: its scripts' realm.
type Runtime struct {
	page *page.Page
	vm   *wjs.Runtime
	opt  Options
	// pdfWake is whether the view of the viewer's PDF wakes the page as
	// its pages are drawn.
	pdfWake bool

	wasmEngine *wasmState
	// zstreams are the compression streams being written, by number.
	zstreams map[int]*zstream
	zNext    int

	// mem is performance.memory's heap size limit, total and used sizes,
	// as read at memAt.
	memAt time.Time
	mem   [3]int

	wrap, refOf, invoke, mkEvent, fire, frame wjs.Value
	// yieldNodes and takeNodes hand the objects of nodes that moved to
	// another window's document over to its realm; docHandle is the
	// Handle of the page's document.
	yieldNodes, takeNodes                    wjs.Value
	docHandle                                uint32
	bindInline, setCurrent, setReady, settle wjs.Value
	// reportErr, fetchFailed, metaResolve, mapError and fireLater are the
	// prelude's, for the errors of scripts and modules and import.meta.
	reportErr, fetchFailed, metaResolve, mapError, fireLater wjs.Value
	// edit is the prelude's editing of content a contenteditable
	// attribute makes editable.
	edit wjs.Value

	// faceReset is the prelude's, which runs a form-associated custom
	// element's formResetCallback.
	faceReset, faceRestore wjs.Value

	linked, imaged, mediaed, delayHook wjs.Value
	rejections                         wjs.Value
	// rejects is what the VM's promise reject callback was told of since
	// rejected last ran, oldest first.
	rejects       []rejection
	sweep, loosen wjs.Value
	// syntax is the SyntaxError being reported of a script that did not
	// compile, and where its source is wrong.
	syntax syntaxAt
	// handlerSel selects the elements with event handler attributes.
	handlerSel string
	// clock is how a program controls the page's time, and clockDates the
	// functions of the page's windows that have Date read it.
	clock      clockState
	clockDates []wjs.Value
	// tick is web.js's, which Frame calls after it renders, and resized
	// its resize steps, which Frame runs first; told is the viewport's
	// size as they last saw it, a frame wanted once it is not.
	tick, resized wjs.Value
	told          [2]int
	// captureFrames is web.js's, which captures the frames of the canvases
	// drawn on that tracks capture, as a task ends and a frame renders
	// while capturing says there are any.
	captureFrames wjs.Value
	capturing     bool
	// resourced and painted are web.js's, which add a resource's entry,
	// or give the navigation entry its fetch's timing, and a paint's;
	// firstPaint is whether the first paint and the first contentful
	// paint have been.
	resourced, painted wjs.Value
	firstPaint         [2]bool
	// eventTimer and eventsPainted are web.js's, which note a trusted
	// event's dispatch and report those since the last frame as the next
	// is rendered, which eventsWait asks for.
	eventTimer, eventsPainted wjs.Value
	// contentful and elementPainted are web.js's, which report a largest
	// contentful paint and the first paint of an element timed.
	contentful, elementPainted wjs.Value
	// layoutShifted is web.js's, which reports a layout shift.
	layoutShifted wjs.Value
	// fontsChanged has the document's FontFaceSet take the changes of
	// its faces' statuses; fontsLaidOut tells it of a layout, while
	// fontWatch is set.
	fontsChanged, fontsLaidOut, resourcesArrived wjs.Value
	fontWatch, fontsQueued                       bool
	// timedPaints is kept for the paints of elements timed each frame.
	timedPaints []page.Painted
	eventsWait  bool
	// longTask, longFrame and scriptTimed are web.js's, which add a long
	// task's entry, a long animation frame's and that of a script of the
	// frame, and listenerTimed the prelude's, for an event listener's;
	// loaf times the tasks and frames.
	longTask, longFrame, scriptTimed, listenerTimed wjs.Value
	// evaluated reports what a worker's module script threw.
	evaluated wjs.Value
	// automate is the prelude's, which settles what Evaluate ran, the
	// evalSeq'th, whose caller evals keeps until it does.
	automate wjs.Value
	// bind puts Options.Bindings on the window, and bindCtx is the
	// context of their calls, done once the window closes.
	bind    wjs.Value
	goHooks goHooks
	// goWorkers are the Go workers the window's scripts started, by id.
	goWorkers map[int]*Port
	bindOnce  sync.Once
	bindCtx   context.Context
	bindStop  context.CancelFunc
	// shot is the prelude's, which readies the window for a screenshot.
	shot    wjs.Value
	evalSeq int
	evals   map[int]func([]byte, error)
	loaf    loaf
	// formdata is web.js's, which fires the formdata event of a form
	// submitting.
	formdata wjs.Value
	// visibility is web.js's, which SetHidden calls.
	visibility wjs.Value
	// animations is web.js's, which Frame calls, before the animation
	// frame callbacks, with the frame's time while wantAnim asks it to:
	// it updates the animations scripts made and sends their events.
	animations wjs.Value
	wantAnim   bool
	// goTo is web.js's, which navigates the window as a link followed
	// does, and goPost as a form that posts, the body of each kept in
	// posts until it lets it go; historyAt and goHistory give where its
	// session history is and traverse it, and prune drops its entries
	// ahead; indicate finds the element the fragment of the document's URL
	// indicates once it is parsed.
	goTo, goPost, historyAt, goHistory, prune, indicate wjs.Value
	// navPolicy is the referrer policy of the link being followed while
	// goTo navigates the window to where it goes, if it has one.
	navPolicy string
	// refresh declares a refresh, as a meta element or the Refresh header
	// asks, which loadedHook starts once the document has loaded.
	refresh, loadedHook wjs.Value
	posts               map[int]posted
	postID              int
	// timing is web.js's, which Load calls as the page reaches each phase
	// of its loading navigation timing gives.
	timing wjs.Value
	hidden bool
	// unloaded is set once the document has had its unload events.
	unloaded bool
	// local and session are the page's localStorage and sessionStorage,
	// once its scripts reach them, and storageWins the windows that hear
	// of the changes others make to them.
	local, session *Storage
	storageWins    []storageWin
	// cookieWins are the windows whose cookieStores hear of changes to the
	// cookies their documents see, from the jar's watcher cookieStop stops.
	cookieWins []cookieWin
	cookieStop func()
	// sockets are the WebSockets of the runtime's scripts not yet closed,
	// by number, socketNext the last number given.
	sockets    map[int]*socket
	socketNext int
	// socketGone closes as the runtime does, for SocketRequest.Gone.
	socketGone chan struct{}
	// streams are the event streams of the runtime's EventSources being
	// read, by number, streamNext the last number given.
	streams    map[int]*stream
	streamNext int
	// windowFullscreen is set while the page's document has the
	// browser's window in fullscreen.
	windowFullscreen bool
	// grants are what the Fullscreen API does as the browser's answer to
	// a request to put its window in fullscreen or out of it, run ahead of
	// the tasks waiting.
	grants []func()

	// given holds the nodes whose Handles went to scripts since the page
	// last collected, which a node object then holds.
	given map[uint32]page.Node
	// atoms are the script strings of names the page gives again and
	// again, made once.
	atoms map[string]wjs.Value
	// named is the buffer of the elements the window's and document's
	// named properties look up.
	named []page.Node
	// lengthKey is the prelude's symbol the lists it makes answer with
	// their length.
	lengthKey wjs.Value
	// pattern is the prelude's function that matches a value against a
	// pattern attribute: 0 if it matches, 1 if not, 2 if the pattern is
	// invalid.
	pattern wjs.Value

	now time.Duration
	// lead is how far the clock is ahead of the document's timeline,
	// which animations run on and the program's clock does not move:
	// it runs on while the clock is paused and stands while a program
	// moves the clock, as in Chrome under Playwright's clock; tl is the
	// timeline's time as last read, which never goes back.
	lead, tl time.Duration
	timers   timerQueue
	firing   int
	level    int // the nesting level of the timer firing
	wantRAF  bool
	// catching is set while Advance fires the timers due on its way,
	// which run at the time they were due rather than at the clock's.
	catching bool
	// revealed is set once the page fired pagereveal, as it is first
	// rendered.
	revealed bool

	// reduceAt is when the engine's memory reducer is next due, 0 while
	// it waits for a collection.
	reduceAt time.Duration
	// collections counts the engine's collections.
	collections uint64

	events eventRing
	loaded bool
	// failed is what failed the runtime, if anything did.
	failed error
	// fired is set once the load event has fired at the window, and
	// onLoaded is called then; onLoad is called as it is about to in a
	// task after the one that parsed the document.
	fired            bool
	onLoad, onLoaded func()
	// loadPolled is set while loadWhenReady waits to look again, and
	// loadDue once an image or style sheet that delayed the load event is
	// done, for it to look again as the task ends.
	loadPolled, loadDue bool
	// postLoad is set once the load event and pageshow are done, and
	// printLoaded while a print() called before waits for them; printing
	// while the printing steps run.
	postLoad, printLoaded, printing bool
	// started is set once a script has run: from then on, scripts put in
	// the document run.
	started bool

	// writes are the parser's inputs after the scripts it is running,
	// the innermost last, which document.write writes to; later is set
	// while a script the parser left for after it runs, which may not.
	writes []func(string)
	later  bool
	// opened is the parser document.open made, after the one that loaded
	// the document was done, until document.close ends its input;
	// closing is set as a script it runs closes it, and reopened once the
	// document was opened.
	opened            *page.DocStream
	closing, reopened bool
	// formState is the state of the form controls a traversal gives back
	// once the document is parsed, until it does.
	formState []byte
	// waiting are the async scripts, then the deferred and module ones,
	// the parser left for after it.
	waiting [2][]page.Node
	// fetching are the external scripts a script inserted, which Advance
	// runs once their files are there.
	fetching []page.Node
	// inflight counts the requests fetchAsync made whose responses have
	// not come.
	inflight int
	// inline is the text of each inline module script, by its key.
	inline map[string]string
	// withCredentials are the keys of the modules fetched with
	// credentials to any origin.
	withCredentials map[string]bool
	// referrals are how the page fetches each module, by key, and what an
	// inline module imports, by name.
	referrals map[string]moduleReferral
	// classics are the referrer policies of the external classic scripts
	// the window ran, by URL, which what their import() calls ask for is
	// fetched by.
	classics map[string]string
	// imports is the window's import map.
	imports importMap
	// cv are the canvas objects scripts made.
	cv canvasObjs
	// blobs are the blobs of the blob: URLs scripts made, by URL.
	blobs map[string]blobURL
	// gl are the WebGL contexts of the page's canvases, by their handles.
	gl map[uint32]*gpu.GL
	// feeds are the placeholders the canvases of OffscreenCanvases draw
	// for, by the canvases' handles.
	feeds map[uint32]int
	// wgpu is the page's WebGPU, and gpuCanvas its canvases' contexts.
	wgpu      *gpu.WebGPU
	gpuCanvas map[uint32]*gpu.Canvas
	// base is the clock at stamp, and read the last time scripts read, as
	// Options.Clock has them.
	base  time.Duration
	stamp time.Time
	read  float64

	// grp is the runtimes this one messages, and inbox what they sent it,
	// which Advance hands its scripts; deliver is web.js's, which does.
	grp     *group
	inbox   []delivery
	deliver wjs.Value
	// posted fire the messages the windows of other realms of the VM
	// posted to this one, oldest first, which go with the inbox.
	posted []wjs.Value
	// workerFailed fires error at a Worker of the runtime.
	workerFailed wjs.Value
	// cloning is web.js's, which clones and makes platform objects.
	cloning cloneHooks
	// mail is the tasks runtimes of other groups sent it.
	mail mailbox
	// renamed is web.js's, which gives the window properties for its
	// frames, and frameKeys those it has.
	renamed   wjs.Value
	frameKeys []string
	// trustedText is web.js's, which gives eval the text of a
	// TrustedScript, and codeLikes the template TrustedScripts are made
	// of.
	trustedText wjs.Value
	codeLikes   *wjs.ObjectTemplate
	// classCall is web.js's, which gives the error of an interface
	// called without new.
	classCall wjs.Value
	// faulted is set once the engine took a fault, after which the
	// runtime is dead.
	faulted bool
	// kids are the workers the runtime started, which run as it runs, and
	// ended those it terminated while they booted, which it closes once
	// they have.
	kids  []kid
	ended []*Runtime
	// sharedScope is set on a shared worker's runtime, and sharedOf to the
	// shared worker it runs; sharedIn are the shared workers the runtime
	// connected to.
	sharedScope bool
	sharedOf    *sharedWorker
	sharedIn    []*sharedWorker
	// closed is set once the runtime closes, for other goroutines to read.
	closed atomic.Bool
	// sw is what the runtime keeps of its origin's service workers.
	sw *swState
	// media are the files media elements loaded, by id.
	media   map[int]*mediaFile
	mediaID int
	// hadVideo is set once a file with video loaded, whose pictures
	// videoFrames shows before each frame.
	hadVideo                    bool
	videoFrames, videoCallbacks wjs.Value
	// videoOf is the file each video element shows, by its Handle.
	videoOf map[uint32]*mediaFile
	// videoPix holds the last picture videoTexture converted, for the
	// next to reuse.
	videoPix []byte
	// mseVideo is the video each MediaSource's buffers hold, by its id.
	mseVideo map[int]*mediaFile
	// mediaNets are the loads of media arriving, by their files' ids, and
	// mediaURLs what the page has of the resources they load, by URL and
	// CORS mode (Chrome's UrlIndex).
	mediaNets map[int]*mediaNet
	mediaURLs map[string]*mediaURL
	// mse are the demuxers of the page's MediaSources and their source
	// buffers, by id.
	mse   map[int]any
	mseID int
	// audio are the page's Web Audio contexts, nodes and buffers.
	audio audioHandles
	// rtc are its peer connections, transceivers and certificates.
	rtc rtcHandles
	// idb is what the runtime's scripts have of IndexedDB, once they use
	// it.
	idb *idbRuntime
	// caches is its CacheStorage, made as its scripts first use it.
	caches *cacheRuntime
	// locks is what it keeps of Web Locks, once its scripts use them.
	locks *lockRuntime
	// opfs is the runtime's private file system, once its scripts use it.
	opfs *opfsRuntime
	nfs  *nativeFS
	// notes close the notifications the page's scripts made that have
	// not closed, by the numbers notifyShow gave them, the last noteSeq.
	notes   map[int]func()
	noteSeq int
	// A worker's runtime has the one that started it, owner, its id
	// there, self, and its name. Its script is loading until the owner
	// has fetched it, then runs at its next Advance, if run: its source,
	// script, or if module, the module graph the owner fetched.
	owner        *Runtime
	self         int
	isWorker     bool
	name, script string
	module       bool
	loading, run bool
	fetched      map[string]fetchedModule
	// A worker's runtime is made, its VM and its scripts' globals, on a
	// goroutine of its own while its script loads, as Chrome starts a
	// worker's thread, booting until then, and bootErr if it failed.
	booting chan struct{}
	bootErr error
	// A window has its id in the group, win, the runtime of the page it is
	// a frame of, parent, and the documents of its own frames.
	win    int
	parent *Runtime
	frames []*frameDoc
	// A window in another's VM has the context it runs in, realm, and
	// that VM's runtime, guestOf, which has the windows it hosts, guests.
	realm   wjs.Value
	guestOf *Runtime
	guests  []*Runtime
	// promiseProto is the realm's Promise.prototype, by which a rejected
	// promise's window is found.
	promiseProto wjs.Value
	// gone is set once the runtime has closed: its realm can outlive it
	// in a VM it shares, but not its page.
	gone bool
	// lents are the window's host functions, which let go of it as it
	// closes, and closedBlanks the about:blank windows that closed since
	// dropBlanks last ran.
	lents        lents
	closedBlanks []*blankWin
	// incumbents makes the functions h.incumbent wraps in the window, and
	// hooked is the window whose code generation and class call callbacks
	// the VM calls, of those whose realms are in it.
	incumbents *wjs.FunctionTemplate
	hooked     *Runtime
	// sess is the joint session history of a top-level window's document
	// and its frames', doc a frame's document's number in it, and atPath
	// the frame's path there.
	sess   *session
	doc    int
	atPath string
	// blanks are the windows of the page's frames that show about:blank
	// and of theirs; shared is what the prelude's instances share, hostObj
	// and webObj the host functions of the page's prelude and web.js, which
	// those of a frame's window inherit, and forget the prelude's function
	// that forgets a window that closed.
	blanks                                 []*blankWin
	shared, hostObj, webObj, forget, erase wjs.Value
	// loadingFrame is the iframe whose load event is being dispatched as
	// it goes into the document.
	loadingFrame page.Node
	// framesLaid is the page's count of layouts when it last looked for
	// frames, and framesDue set once a script put in or pointed a frame
	// elsewhere since.
	framesLaid int
	framesDue  bool
}

// Open opens src as a live page, parsed as a browser that runs scripts
// parses it: a script runs as the parser reaches its end, seeing the
// document as far as it is parsed and writing into it with
// document.write, unless it is async, deferred or a module, which run
// after. Then Open fires DOMContentLoaded and load.
func Open(src []byte, popt page.Options, opt Options) (*Runtime, error) {
	r, err := Parse(src, popt, opt)
	if err != nil {
		return nil, err
	}
	if err := r.Load(); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

// Parse is Open without Load: it parses src, running the scripts that
// block the parser, and leaves the async, deferred and module ones and
// the load events for Load, so that a browser can show the page first.
func Parse(src []byte, popt page.Options, opt Options) (*Runtime, error) {
	return parse(src, popt, opt, newGroup(), 0)
}

// parse is Parse for a window of group grp whose id there is win, or a
// new one if 0.
func parse(src []byte, popt page.Options, opt Options, grp *group, win int) (*Runtime, error) {
	popt.Scripting = true
	var r *Runtime
	var rerr error
	start := func(p *page.Page) {
		if r == nil && rerr == nil {
			if r, rerr = newWindow(p, opt, grp, win); r != nil {
				r.refreshed()
				r.bindGo()
				r.runInit(r.opt.InitScripts)
			}
		}
	}
	if len(opt.InitScripts) > 0 || len(opt.Bindings) > 0 {
		popt.Started = start
	}
	popt.Script = func(s page.Node, write func(string)) {
		start(s.Page())
		if r != nil {
			r.parsed(s, write)
		}
	}
	p, err := page.Open(src, popt)
	if err != nil {
		if r != nil {
			if o := r.guestOf; o != nil {
				o.dropGuest(r)
			} else {
				r.vm.Close()
			}
		}
		return nil, err
	}
	start(p)
	if rerr != nil {
		p.Close()
		return nil, rerr
	}
	// The frames the parser made start loading now, before the page is
	// first painted, as in Chrome.
	r.syncFrames()
	return r, nil
}

// runInit runs init scripts srcs in the window, as Options.InitScripts.
func (r *Runtime) runInit(srcs []string) {
	for _, src := range srcs {
		r.taskBegins()
		if _, err := r.evalScript("", src); err != nil {
			r.uncaught(r.reportErr, err)
		}
		r.taskEnds()
	}
}

// AddInitScript adds src to the init scripts of the window and its
// frames, which it runs in each window they make from now on, after
// those before it.
func (r *Runtime) AddInitScript(src string) {
	if r.outside() {
		r.in(func() error {
			r.AddInitScript(src)
			return nil
		})
		return
	}
	r.opt.InitScripts = append(slices.Clip(r.opt.InitScripts), src)
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.AddInitScript(src)
		}
	}
}

// refreshed declares the refresh the document's Refresh header asks for,
// before its meta elements'.
func (r *Runtime) refreshed() {
	if r.opt.Refresh != "" {
		r.call(r.refresh, r.val(r.opt.Refresh))
	}
}

// newWindow makes a window for p in group grp, its id there win, or a new
// one if 0.
func newWindow(p *page.Page, opt Options, grp *group, win int) (*Runtime, error) {
	if win == 0 {
		win = grp.id()
	}
	grp.wins[win] = nil
	r, err := newRuntime(p, opt, grp, false, "", win)
	if err != nil {
		delete(grp.wins, win)
		return nil, err
	}
	r.restoreHistory(false)
	r.swJoin()
	p.OnNavigate(r.followFrom)
	p.OnConsole(r.opt.Console)
	p.OnPost(r.postFrom)
	return r, nil
}

// New makes a window for live page p. Its scripts are not run: Load runs
// them.
func New(p *page.Page, opt Options) (*Runtime, error) {
	return newWindow(p, opt, newGroup(), 0)
}

// HeapLimit is a JS heap's default size limit: V8's on 64-bit desktop
// Chrome, performance.memory.jsHeapSizeLimit there, as pages are written
// against it. The heap reserves it and takes pages as it grows.
const HeapLimit = 4294967296

// newRuntime makes a window for p, its id win in group grp, or if worker
// the global scope of a worker named name there.
func newRuntime(p *page.Page, opt Options, grp *group, worker bool, name string, win int) (*Runtime, error) {
	r := shell(p, opt, grp, worker, name, win)
	if err := r.boot(); err != nil {
		return nil, err
	}
	return r, nil
}

// shell is the runtime of page p before it is booted.
func shell(p *page.Page, opt Options, grp *group, worker bool, name string, win int) *Runtime {
	r := &Runtime{page: p, opt: opt, inline: map[string]string{}, given: map[uint32]page.Node{},
		grp: grp, isWorker: worker, name: name, win: win, parent: opt.parent, doc: opt.frameDoc, atPath: opt.frame}
	r.opt.parent = nil
	r.opt.History = ownSteps(r.opt.History)
	if r.opt.Origins == nil {
		r.opt.Origins = NewOrigins()
	}
	if r.opt.Clipboard == nil {
		r.opt.Clipboard = NewClipboard()
	}
	if r.opt.Tab == nil {
		r.opt.Tab = NewTab()
	}
	if r.opt.Cookies == nil {
		r.opt.Cookies = cookies.New()
	}
	return r
}

// boot makes the runtime's VM and runs the prelude in it, or, for a window
// in another's VM, runs the prelude in its context there.
func (r *Runtime) boot() (err error) {
	opt, grp, worker := r.opt, r.grp, r.isWorker
	if o := opt.guestOf; o != nil {
		r.vm, r.realm, r.guestOf = o.vm, opt.realm, o
		r.opt.guestOf, r.opt.realm = nil, wjs.Value{}
		r.page.ShareHandles(o.page)
		grp.wins[r.win] = r
		o.guests = append(o.guests, r)
		defer func() {
			if err != nil {
				o.dropGuest(r)
			}
		}()
		return r.in(func() (err error) {
			defer func() {
				if err == nil {
					err = recovered(recover())
				}
			}()
			return r.setUp()
		})
	}
	// Pages are written against V8's stack of 984 KiB, not warp's default.
	// Functions run as bytecode until they are hot, as V8's tiers run them,
	// rather than each linking its machine code and inline caches when its
	// script first runs, which most of a large site's functions never need.
	eo := []wjs.Option{wjs.WithStackLimit(984 << 10), wjs.WithJIT()}
	mem := HeapLimit
	if opt.Memory > 0 {
		mem = opt.Memory
	}
	eo = append(eo, wjs.WithMemoryLimit(mem))
	vm, err := wjs.New(append(eo, wjs.WithHost(sandbox()))...)
	if err != nil {
		return err
	}
	r.vm = vm
	if !worker {
		grp.wins[r.win] = r
		grp.mu.Lock()
		grp.vms[vm] = true
		grp.origins[r.win] = r.origin()
		grp.mu.Unlock()
	}
	vm.OnGC(func(start bool) {
		if !start {
			r.collections++
		}
	})
	defer func() {
		if err == nil {
			err = recovered(recover())
		}
		if err != nil {
			vm.Close()
		}
	}()
	if err := r.setUp(); err != nil {
		return err
	}
	vm.SetModuleHost(wjs.ModuleHost{
		Resolve: func(req wjs.ModuleRequest) (_ string, err error) {
			w := r.running()
			defer w.caught("module host", &err)
			return w.resolveModule(req)
		},
		Load: func(key string) (_ string, err error) {
			w := r.running()
			defer w.caught("module host", &err)
			return w.loadModule(key)
		},
		LoadProgram: func(key string) (_ *wjs.Program, err error) {
			w := r.running()
			defer w.caught("module host", &err)
			return w.loadProgram(key)
		},
		ImportMeta: func(key string, meta wjs.Value) (err error) {
			w := r.running()
			defer w.caught("module host", &err)
			return w.importMeta(key, meta)
		},
	})
	if err := vm.SetPromiseRejectCallback(r.onReject); err != nil {
		return err
	}
	// Options.Timeout bounds the page's tasks, not the setup above.
	vm.SetTimeout(opt.Timeout)
	return nil
}

// setUp runs the prelude and the web platform's script in the runtime's
// realm, and has the page call the runtime.
func (r *Runtime) setUp() (err error) {
	opt, p, worker, vm := r.opt, r.page, r.isWorker, r.vm
	if t := opt.Navigation; opt.Clock && t != nil && !t.Start.IsZero() {
		r.now = max(mono.Since(t.Start), 0)
	}
	r.stampClock()
	r.startClock()
	r.events.init()
	fn, err := runPlatform(vm, "avrid:prelude", prelude)
	if err != nil {
		return fmt.Errorf("js: prelude: %w", err)
	}
	g, err := vm.GlobalObject()
	if err != nil {
		return err
	}
	r.realm = g.Keep()
	if pc, err := g.Get("Promise"); err == nil {
		if pp, err := pc.Get("prototype"); err == nil {
			r.promiseProto = pp.Keep()
		}
	}
	r.hostObj = r.host()
	args := []wjs.Value{r.hostObj, g}
	if o := r.guestOf; o != nil {
		// The windows of a VM find each other's global objects and the
		// wrap of each page's realm, and share the handles of node
		// objects, Handles naming the nodes of all their pages: the rest
		// of the prelude's tables are of a page's nodes.
		sh, err := vm.NewObject()
		if err != nil {
			return err
		}
		for _, k := range []string{"sameVM", "refs", "vmWraps"} {
			v, err := o.shared.Get(k)
			if err != nil {
				return err
			}
			if err := sh.Set(k, v); err != nil {
				return err
			}
		}
		args = append(args, sh)
	}
	out, err := fn.Call(wjs.Value{}, args...)
	if err != nil {
		return fmt.Errorf("js: prelude: %w", err)
	}
	for name, v := range map[string]*wjs.Value{
		"wrap": &r.wrap, "refOf": &r.refOf, "invoke": &r.invoke, "mkEvent": &r.mkEvent, "fire": &r.fire,
		"frame": &r.frame, "bindInline": &r.bindInline, "setCurrent": &r.setCurrent, "setReady": &r.setReady,
		"settle": &r.settle, "reportError": &r.reportErr, "moduleFetchFailed": &r.fetchFailed, "metaResolve": &r.metaResolve,
		"importMapError": &r.mapError, "fireLater": &r.fireLater, "sweep": &r.sweep, "loosen": &r.loosen, "rejections": &r.rejections,
		"linked": &r.linked, "imaged": &r.imaged, "mediaed": &r.mediaed, "loadDelayed": &r.delayHook, "pattern": &r.pattern, "forgetWindow": &r.forget, "eraseListeners": &r.erase,
		"listenerTimed": &r.listenerTimed, "evaluated": &r.evaluated, "automate": &r.automate, "bind": &r.bind, "edit": &r.edit, "shot": &r.shot,
		"faceReset": &r.faceReset, "faceRestore": &r.faceRestore, "yieldNodes": &r.yieldNodes, "takeNodes": &r.takeNodes,
	} {
		if *v, err = out.Get(name); err != nil {
			return err
		}
	}
	api, err := out.Get("api")
	if err != nil {
		return err
	}
	if r.shared, err = api.Get("shared"); err != nil {
		return err
	}
	inline, err := out.Get("inline")
	if err != nil {
		return err
	}
	r.handlerSel = inline.String()
	if err := r.web(g, api); err != nil {
		return err
	}
	r.navigated()
	r.loaf.on = opt.Clock && !worker
	p.SetEventTiming(r.ms, r.eventTimed, r.inputTask)
	p.OnEdit(r.edited)
	p.SetBlobs(func(u string) ([]byte, bool) {
		b, ok := r.blob(u)
		return b.body, ok
	})
	p.SetValidators(r.matchPattern, func(v []byte) bool {
		u, ok := parseURL(string(v), nil, nil, stNone)
		return ok && u != nil
	})
	p.OnCollect(r.collected)
	p.OnTask(r.queueTask)
	p.OnTimerTask(r.queueTimerTask)
	return nil
}

// queueTask runs task, one of the page's, after the tasks and timers due
// before it.
func (r *Runtime) queueTask(task func()) { r.queueTaskIn(0, task) }

// queueTaskIn runs task, one of the page's, d from now, after the tasks
// and timers due before then.
func (r *Runtime) queueTaskIn(d time.Duration, task func()) { r.pushTask(r.now+d, task) }

// queueTimerTask runs task, one of the page's, as a timer a script sets
// now to wait no time runs: after those set before it.
func (r *Runtime) queueTimerTask(task func()) { r.pushTask(r.timerDue(0), task) }

func (r *Runtime) pushTask(due time.Duration, task func()) {
	q := &r.timers
	q.next++
	if q.live == nil {
		q.live = map[int]bool{}
	}
	q.live[q.next] = true
	q.push(timer{id: q.next, due: due, run: func() {
		defer r.guard()
		task()
	}})
}

// timerDue is when a timer set now to wait d is due. The delay counts
// from now, as in Chrome: from the time scripts read, but for a timer the
// timers Advance fires on its way set, which run at the time they were
// due, from that time and the time their task has taken since.
func (r *Runtime) timerDue(d time.Duration) time.Duration {
	due := r.now + d
	if l := &r.loaf; l.on && l.tasks > 0 {
		due += time.Duration(math.Floor(r.ms()-l.at)) * time.Millisecond
	}
	if r.opt.Clock && !r.clock.frozen && !r.catching && !r.stamp.IsZero() {
		due = max(due, r.base+mono.Since(r.stamp)+d)
	}
	return due
}

// val is x as a JS value. Making one fails only when the JS heap is full:
// val then panics with the error, which a host function throws and a
// method of Runtime recovers.
func (r *Runtime) val(x any) wjs.Value {
	v, err := r.vm.ToValue(x)
	if err != nil {
		panic(err)
	}
	return v
}

// recovered is the error a panic of val's carries, or nil without one.
func recovered(p any) error {
	if p == nil {
		return nil
	}
	if err, ok := p.(error); ok {
		return err
	}
	panic(p)
}

// guard reports what a method of Runtime panicked with, and fails the
// runtime if it was a fault in Go code or on one of its goroutines rather
// than in a script, as its state may be half updated.
// lend wraps host function fn, named name, to report where it panicked,
// with its stack, before the panic goes on to the engine, which keeps
// only its message, and to fail the runtime if it was a fault in Go code
// rather than an exception thrown through it.
func (r *Runtime) lend(name string, fn func(wjs.FunctionCall) (wjs.Value, error)) func(wjs.FunctionCall) (wjs.Value, error) {
	l := &lent{r: r, fn: fn}
	if r.vmOutlives() {
		r.lents.add(l)
	}
	return l.body(name)
}

func (l *lent) body(name string) func(wjs.FunctionCall) (wjs.Value, error) {
	return func(c wjs.FunctionCall) (v wjs.Value, err error) {
		r, fn := l.r, l.fn
		if r == nil || r.gone {
			return wjs.Value{}, errWindowGone
		}
		defer func() {
			if p := recover(); p != nil {
				if f, ok := p.(forward); ok {
					v, err = f.forwarded(name, c)
					return
				}
				err := fmt.Errorf("js: host function %s panicked: %v\n%s", name, p, debug.Stack())
				r.report(err)
				if goFault(p) {
					r.fail(err)
				}
				panic(p)
			}
		}()
		return fn(c)
	}
}

// goFault reports whether a host function's panic with p is a fault in Go
// code: host functions throw with errors, and a runtime error, or a value
// that is no error, as page memory's bounds checks panic with, is a bug.
func goFault(p any) bool {
	switch p.(type) {
	case runtime.Error:
		return true
	case error:
		return false
	}
	return true
}

// caught, deferred by a callback of the engine's that is no host function
// (an interceptor, a delegate, a hook), makes what the callback panicked
// with its error, err, which ends the script as a host function's panic
// does. A host function's panic stops at its boundary (lend); a
// callback's would unwind the engine's own frames, which leaves it
// collecting where Go code holds what it works on.
func (r *Runtime) caught(name string, err *error) {
	if p := recover(); p != nil {
		*err = r.unpanicked(name, p)
	}
}

// caughtUnless is caught for a callback that sets *returned as it
// returns, which then recovers nothing: a recover on every return would
// cost a lookup through an interceptor a fifth of its time.
func (r *Runtime) caughtUnless(returned *bool, name string, err *error) {
	if *returned {
		return
	}
	if p := recover(); p != nil {
		*err = r.unpanicked(name, p)
	}
}

// unpanicked is the error a callback that panicked with p returns, as warp
// makes a host function's (Runtime.fromPanic): an exception thrown through
// it is thrown on, and anything else ends the script uncaught; a fault in
// Go code also fails the runtime, as lend does.
func (r *Runtime) unpanicked(name string, p any) error {
	err := fmt.Errorf("js: %s panicked: %v\n%s", name, p, debug.Stack())
	r.report(err)
	switch p.(type) {
	case *wjs.Exception, *wjs.EngineError:
		return p.(error)
	}
	if goFault(p) {
		r.fail(err)
	}
	return &wjs.EngineError{Err: err}
}

func (r *Runtime) guard() {
	if err := recovered(recover()); err != nil {
		var re runtime.Error
		var pe *panics.Error
		fault := errors.As(err, &pe)
		if !fault && errors.As(err, &re) {
			// The stack still holds where it panicked, which a fault needs
			// to be found.
			err, fault = &panics.Error{Value: err, Stack: debug.Stack()}, true
		}
		r.report(err)
		if fault {
			r.fail(err)
		}
	}
}

// fail fails the runtime with err, which it reported.
func (r *Runtime) fail(err error) {
	if r.failed == nil {
		r.failed = err
	}
}

// Failed is what failed the runtime, if anything did: a fault in Go code
// running for it. Its page should be closed then, as its state may be half
// updated.
func (r *Runtime) Failed() error { return r.failed }

// failLater fails the runtime with err, what one of its goroutines
// panicked with, on the runtime's goroutine.
func (r *Runtime) failLater(err error) {
	r.toMail(func() {
		r.report(err)
		r.fail(err)
	})
}

// try is fetch(req), what it panics with as its error, which it reports
// on the runtime's goroutine.
func (r *Runtime) try(fetch func(*Request) (*Response, error), req *Request) (resp *Response, err error) {
	if err = panics.Try(func() (err error) {
		resp, err = fetch(req)
		return err
	}); err != nil {
		var pe *panics.Error
		if errors.As(err, &pe) {
			r.toMail(func() { r.report(err) })
		}
	}
	return resp, err
}

// Close releases the runtime and its page. A worker still booting is
// released once it has booted, by the runtime that started it, on that
// one's goroutine (closeBooted): its close reads and changes the group.
func (r *Runtime) Close() error {
	if b := r.booting; b != nil {
		select {
		case <-b:
		default:
			r.owner.ended = append(r.owner.ended, r)
			return nil
		}
	}
	return r.close()
}

func (r *Runtime) close() error {
	r.closed.Store(true)
	if r.bootErr != nil {
		return r.page.Close()
	}
	if r.outside() {
		return r.in(r.close)
	}
	r.leaveShared()
	r.swLeave()
	for _, k := range r.kids {
		k.rt.Close()
	}
	r.kids = nil
	r.closeBooted(true)
	r.idbClose()
	r.lockClose()
	r.opfsClose()
	r.nativeCloseAll()
	r.storageClose()
	r.bindingsClose()
	r.cookieClose()
	r.socketClose()
	r.streamClose()
	r.mediaNetClose()
	r.rtc.close()
	r.audio.close()
	for _, fd := range r.frames {
		fd.stop(r)
	}
	r.frames = nil
	if r.grp.wins[r.win] == r {
		r.grp.gone(r.win)
	}
	for id, ph := range r.grp.placeholders {
		if ph.rt == r {
			delete(r.grp.placeholders, id)
		}
	}
	r.closeGL()
	r.closeGPU()
	if o := r.guestOf; o != nil {
		o.dropGuest(r)
		o.forgetGuest(r)
	} else {
		r.grp.mu.Lock()
		delete(r.grp.vms, r.vm)
		r.grp.mu.Unlock()
		r.vm.Close()
	}
	if r.wasmEngine != nil {
		r.wasmEngine.rt.Close(r.wasmEngine.ctx)
	}
	r.gone = true
	r.lents.drop()
	for _, b := range r.blanks {
		for _, l := range b.lents {
			l.drop()
		}
		b.held.drop()
	}
	if o := r.guestOf; o != nil && o.hooked == r {
		o.hookVM()
	}
	return r.page.Close()
}

// Page is the runtime's page.
func (r *Runtime) Page() *page.Page { return r.page }

// ErrInterrupted matches the error of a script Interrupt stopped.
var ErrInterrupted = wjs.ErrInterrupted

// Interrupt stops the script running in the runtime's page or a frame
// in it, as Options.Timeout stops one that runs too long: its task fails
// with an error matching ErrInterrupted, which Options.Error reports and
// no script can catch, and the page goes on to its next task. A window
// running none fails its next task instead. It is safe to call from any
// goroutine, and takes effect inside a loop that never calls out.
func (r *Runtime) Interrupt() {
	g := r.grp
	g.mu.Lock()
	defer g.mu.Unlock()
	for vm := range g.vms {
		vm.Interrupt()
	}
}

// RequestInterrupt has fn called once, on the goroutine running the
// runtime's scripts, at the next safe point of the script running in its
// page or a frame in it (a loop's back edge, a long builtin's poll), as
// V8's Isolate::RequestInterrupt runs a callback, with stop, which stops
// that script as Interrupt does; the script goes on if fn does not call
// it. With no script running, fn waits for the next, or for
// RunInterrupts. fn must not run scripts. It is safe to call from any
// goroutine.
func (r *Runtime) RequestInterrupt(fn func(stop func())) {
	var once atomic.Bool
	g := r.grp
	g.mu.Lock()
	defer g.mu.Unlock()
	for vm := range g.vms {
		vm.RequestInterrupt(func() {
			if once.CompareAndSwap(false, true) {
				defer r.interrupted(vm)
				fn(vm.Interrupt)
			}
		})
	}
}

// interrupted, deferred by an interrupt callback of vm's, recovers what it
// panicked with, as caught does, and stops the script it interrupted.
func (r *Runtime) interrupted(vm *wjs.Runtime) {
	if p := recover(); p != nil {
		r.unpanicked("interrupt callback", p)
		vm.Interrupt()
	}
}

// RunInterrupts calls, now, the functions RequestInterrupt left waiting
// for a script to run, as the page's goroutine does between tasks.
func (r *Runtime) RunInterrupts() {
	g := r.grp
	g.mu.Lock()
	vms := make([]*wjs.Runtime, 0, len(g.vms))
	for vm := range g.vms {
		vms = append(vms, vm)
	}
	g.mu.Unlock()
	for _, vm := range vms {
		vm.RunInterrupts()
	}
}

// VM is the warpjs runtime, for a host to add its own bindings to.
func (r *Runtime) VM() *wjs.Runtime { return r.vm }

// Run runs script src, named name in stack traces, as a classic script.
func (r *Runtime) Run(name, src string) (wjs.Value, error) { return r.vm.RunScript(name, src) }

// Value is the object scripts see for node n.
func (r *Runtime) Value(n page.Node) (wjs.Value, error) {
	if r.outside() {
		var v wjs.Value
		err := r.in(func() (err error) {
			v, err = r.Value(n)
			return err
		})
		return v, err
	}
	return r.wrap.Call(wjs.Value{}, r.handleOf(n))
}

// atom is the script string of s, a name such as an element's, made the
// first time it is given.
func (r *Runtime) atom(s string) wjs.Value {
	if v, ok := r.atoms[s]; ok {
		return v
	}
	v := r.val(s)
	if len(r.atoms) < maxAtoms {
		if r.atoms == nil {
			r.atoms = map[string]wjs.Value{}
		}
		v = v.Keep()
		r.atoms[s] = v
	}
	return v
}

// maxAtoms is how many names atom keeps.
const maxAtoms = 4096

// handleOf is the script value of n's Handle, given as give gives it.
func (r *Runtime) handleOf(n page.Node) wjs.Value { return r.vm.Number(float64(r.give(n))) }

// give is n's Handle, held until the page next collects.
func (r *Runtime) give(n page.Node) uint32 {
	h := n.Handle()
	if h != 0 {
		r.given[h] = n
	}
	return h
}

// handles calls fn of the prelude with handles hs.
func (r *Runtime) handles(fn wjs.Value, hs []uint32) {
	vs := make([]wjs.Value, len(hs))
	for i, h := range hs {
		vs[i] = r.val(h)
	}
	a, err := r.vm.NewArray(vs...)
	if err == nil {
		_, err = fn.Call(wjs.Value{}, a)
	}
	if err != nil {
		r.report(err)
	}
}

// collected lets go of the nodes of Handles scripts held as numbers, and
// of dead, the nodes the page let go of, and holds node objects as their
// nodes are in the document or not.
func (r *Runtime) collected(dead []uint32) {
	defer r.guard()
	clear(r.given)
	r.dropContexts(dead)
	r.handles(r.sweep, dead)
}

// Node is the node object v stands for, if it is one.
func (r *Runtime) Node(v wjs.Value) (page.Node, bool) {
	h, err := r.refOf.Call(wjs.Value{}, v)
	if err != nil {
		return page.Node{}, false
	}
	f, err := h.ToNumber()
	if err != nil || f == 0 {
		return page.Node{}, false
	}
	return r.page.NodeOf(uint32(f)), true
}

// Load runs the scripts the parser left for after it (the async ones,
// then the deferred and module ones in order), or for a page the parser
// ran none of, all of them in tree order; compiles the inline event
// handler attributes; then fires DOMContentLoaded at the document and
// load at the window.
func (r *Runtime) Load() error {
	if r.outside() {
		return r.in(func() error { return r.Load() })
	}
	if r.loaded {
		return nil
	}
	r.loaded, r.started = true, true
	defer r.guard()
	r.page.LoadedDetails()
	r.bindNew()
	doc := r.page.Document()
	r.readiness(r.setReady, doc, "interactive")
	r.call(r.timing, r.val("domInteractive"))
	r.later = true
	for _, q := range r.waiting {
		for _, s := range q {
			r.exec(s)
		}
	}
	r.waiting = [2][]page.Node{}
	r.later = false
	scripts, _ := doc.QuerySelectorAll("script")
	for _, s := range scripts {
		r.runScript(s)
	}
	r.bindNew()
	r.restoreHistory(true)
	r.task(func() {
		r.call(r.timing, r.val("domContentLoadedEventStart"))
		doc.Dispatch(&page.Event{Type: "DOMContentLoaded", Bubbles: true, Trusted: true})
		r.call(r.timing, r.val("domContentLoadedEventEnd"))
	})
	r.call(r.indicate)
	r.syncFrames()
	r.loadWhenReady(false)
	return nil
}

// loadWhenReady fires the load event at the window once nothing that
// delays it is on its way: the document's images, style sheets, scripts
// and frames, as the HTML standard has them delay it, and the web fonts it
// uses, as in Chrome. What scripts fetch does not. It looks again every
// loadPoll, and as each image or style sheet is done, firing it in the
// task in which the last of them is done, as Chrome does. later is set
// in a task after the one that parsed the document.
func (r *Runtime) loadWhenReady(later bool) {
	if r.fired || r.opened != nil {
		return
	}
	if r.loadDelayed() {
		if !r.loadPolled {
			r.loadPolled = true
			r.queueTaskIn(loadPoll, func() {
				r.loadPolled = false
				r.loadWhenReady(true)
			})
		}
		return
	}
	doc := r.page.Document()
	if later && r.onLoad != nil {
		r.onLoad()
	}
	// The navigation's timing is the document's first load's.
	timed := !r.reopened
	r.task(func() {
		r.readiness(r.setReady, doc, "complete")
		if timed {
			r.call(r.timing, r.val("domComplete"))
			r.call(r.timing, r.val("loadEventStart"))
		}
		r.page.Window().Dispatch(&page.Event{Type: "load", Trusted: true, TargetDocument: true})
		r.page.LoadFired()
		if timed {
			r.call(r.timing, r.val("loadEventEnd"))
		}
		r.restoreForms()
		r.page.EndRestore()
		r.page.Window().Dispatch(&page.Event{Type: "pageshow", Bubbles: true, Cancelable: true, Trusted: true, TargetDocument: true})
		r.call(r.loadedHook)
		r.postLoad = true
		if r.printLoaded {
			r.printLoaded = false
			r.print()
		}
	})
	r.fired = true
	if r.onLoaded != nil {
		r.onLoaded()
	}
	if r.opt.Loaded != nil {
		r.opt.Loaded()
	}
}

// loadIfDue fires the load event, as the task ends in which the last
// image or style sheet that delayed it is done, as Chrome does.
func (r *Runtime) loadIfDue() {
	if r.loadDue {
		r.loadDue = false
		r.loadWhenReady(true)
	}
}

// loadPoll is how often a document whose load event something delays
// looks again.
const loadPoll = 10 * time.Millisecond

// loadDelayed reports whether something delays the document's load event.
func (r *Runtime) loadDelayed() bool {
	if r.opt.Fetch != nil {
		// The PDFs of objects and embeds laid out start loading first, in
		// a task: this may run as a frame's load is handled.
		due := r.framesDue
		if r.probeObjects() {
			return true
		}
		if r.framesDue && !due {
			r.queueTask(r.syncFrames)
			return true
		}
	}
	if len(r.fetching) > 0 || r.loadingFrames() || r.page.FontsPending() {
		return true
	}
	for _, fd := range r.frames {
		if fd.rt != nil && !fd.loaded && fd.el.IsConnected() {
			return true
		}
	}
	for _, b := range r.blanks {
		if b.loading {
			return true
		}
	}
	return r.call(r.delayHook).ToBoolean()
}

// ContentLoaded reports whether DOMContentLoaded has fired at the
// document.
func (r *Runtime) ContentLoaded() bool { return r.loaded }

// Loaded reports whether the load event has fired at the window.
func (r *Runtime) Loaded() bool { return r.fired }

// Fetching reports whether a request of fetch or XMLHttpRequest, or an
// external script a script inserted, is still unanswered: made, though
// the network may not have been asked yet.
func (r *Runtime) Fetching() bool { return r.inflight > 0 || len(r.fetching) > 0 }

// readiness sets the readiness of document doc to state with setReady,
// its prelude's, and fires readystatechange at it.
func (r *Runtime) readiness(setReady wjs.Value, doc page.Node, state string) {
	r.call(setReady, r.val(state))
	doc.Dispatch(&page.Event{Type: "readystatechange", Trusted: true})
}

// bindNew compiles the on* attributes of the elements not yet bound,
// follows the loading of the link elements not yet followed, and loads
// the images the parser made.
func (r *Runtime) bindNew() {
	all, _ := r.page.Document().QuerySelectorAll(r.handlerSel)
	r.bindAll(all)
	links, _ := r.page.Document().QuerySelectorAll("link")
	r.link(links)
	metas, _ := r.page.Document().QuerySelectorAll("meta[http-equiv]")
	r.pragmas(metas)
	r.imagesIn(r.page.Document())
}

// pragmas processes the pragmas of meta elements ns not yet processed, as
// they are put in the document: a refresh.
func (r *Runtime) pragmas(ns []page.Node) {
	for _, n := range ns {
		if f := n.Flags(); f&flagPragma == 0 && n.IsConnected() {
			n.SetFlags(f | flagPragma)
			if v, _ := n.Attr("http-equiv"); strings.EqualFold(strings.TrimSpace(v), "refresh") {
				if c, ok := n.Attr("content"); ok {
					r.call(r.refresh, r.val(c))
				}
			}
		}
	}
}

// imagesIn updates the image data of the image elements in n not yet
// updated, as the HTML standard has an image the parser makes, or that is
// adopted into the document from a template's contents, do.
func (r *Runtime) imagesIn(n page.Node) {
	if n.Type() == page.ElementNode {
		switch n.LocalName() {
		case "img":
			r.image(n)
		case "video", "audio", "source", "track":
			r.mediaElement(n)
		}
	}
	if n.FirstChild().IsZero() {
		return
	}
	imgs, _ := n.QuerySelectorAll("img, video, audio, video > source, audio > source, video > track, audio > track")
	for _, img := range imgs {
		if img.LocalName() == "img" {
			r.image(img)
		} else {
			r.mediaElement(img)
		}
	}
}

// mediaElement hands a media element the parser made, or a source element
// it put in one, to the web.js of its realm, which starts loading it.
func (r *Runtime) mediaElement(n page.Node) {
	if f := n.Flags(); f&flagMedia == 0 && n.Namespace() == "http://www.w3.org/1999/xhtml" {
		n.SetFlags(f | flagMedia)
		hook := r.mediaed
		if b := r.blankIn(n); b != nil {
			hook = b.mediaed
		}
		r.call(hook, r.handleOf(n))
	}
}

// adopted updates the image data of the image elements in kids, just put
// in parent, that no script or parser did: those from a template's
// contents, which load once they leave it. Those put in a fragment wait
// until it is put in place.
func (r *Runtime) adopted(parent page.Node, kids []page.Node) {
	if parent.Root().Type() == page.FragmentNode {
		return
	}
	for _, k := range kids {
		r.imagesIn(k)
	}
}

// image and link hand image and link elements to the web.js of the
// realm of the window whose document holds them, to load.
func (r *Runtime) image(n page.Node) {
	if f := n.Flags(); f&flagImaged == 0 && n.Namespace() == "http://www.w3.org/1999/xhtml" {
		n.SetFlags(f | flagImaged)
		hook := r.imaged
		if b := r.blankIn(n); b != nil {
			hook = b.imaged
		}
		r.call(hook, r.handleOf(n))
	}
}

// resetFace runs the formResetCallback of form-associated custom element
// n, which its form reset.
func (r *Runtime) resetFace(n page.Node) {
	hook := r.faceReset
	if b := r.blankIn(n); b != nil {
		hook = b.faceReset
	}
	r.call(hook, r.handleOf(n))
}

// restoreFace restores form-associated custom element n's state st, as a
// session history entry kept it, for its formStateRestoreCallback.
func (r *Runtime) restoreFace(n page.Node, st []string) {
	hook := r.faceRestore
	if b := r.blankIn(n); b != nil {
		hook = b.faceRestore
	}
	vs := make([]wjs.Value, len(st))
	for i, s := range st {
		vs[i] = r.val(s)
	}
	a, err := r.vm.NewArray(vs...)
	if err != nil {
		r.report(err)
		return
	}
	r.call(hook, r.handleOf(n), a)
}

func (r *Runtime) link(ns []page.Node) {
	for _, n := range ns {
		if f := n.Flags(); f&flagLinked == 0 {
			n.SetFlags(f | flagLinked)
			hook := r.linked
			if b := r.blankIn(n); b != nil {
				hook = b.linked
			}
			r.call(hook, r.handleOf(n))
		}
	}
}

// bindIn is bindNew for n and the elements in it.
func (r *Runtime) bindIn(n page.Node) {
	if n.Type() != page.ElementNode {
		return
	}
	if ok, _ := n.Matches(r.handlerSel); ok {
		r.bindAll([]page.Node{n})
	}
	switch n.LocalName() {
	case "link":
		r.link([]page.Node{n})
	case "meta":
		r.pragmas([]page.Node{n})
	}
	if !n.FirstChild().IsZero() {
		all, _ := n.QuerySelectorAll(r.handlerSel)
		r.bindAll(all)
		links, _ := n.QuerySelectorAll("link")
		r.link(links)
		metas, _ := n.QuerySelectorAll("meta[http-equiv]")
		r.pragmas(metas)
	}
}

func (r *Runtime) bindAll(ns []page.Node) {
	for _, n := range ns {
		if f := n.Flags(); f&flagBound == 0 {
			n.SetFlags(f | flagBound)
			bind := r.bindInline
			if b := r.blankIn(n); b != nil {
				bind = b.bindInline
			}
			r.call(bind, r.handleOf(n))
		}
	}
}

// Script types.
const (
	notScript = iota
	classic
	module
	importMapScript
)

// scriptType is what script element s runs as.
func scriptType(s page.Node) int {
	if s.LocalName() != "script" || s.Namespace() != "http://www.w3.org/1999/xhtml" {
		return notScript
	}
	typ, _ := s.Attr("type")
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "", "text/javascript", "application/javascript", "text/ecmascript", "application/ecmascript":
		if s.HasAttr("nomodule") {
			return notScript
		}
		return classic
	case "module":
		return module
	case "importmap":
		return importMapScript
	}
	return notScript
}

// parsed runs script element s, which the parser has just closed, or
// leaves it for after parsing; write writes into the parser's input after
// it.
func (r *Runtime) parsed(s page.Node, write func(string)) {
	defer r.guard()
	r.started = true
	r.bindNew()
	r.renameFrames()
	kind := scriptType(s)
	if kind == notScript || s.Flags()&flagRan != 0 || !r.page.Document().Contains(s) {
		return
	}
	s.SetFlags(s.Flags() | flagRan)
	if kind == importMapScript {
		r.exec(s)
		return
	}
	if emptySrc(s) {
		r.srcError(s)
		return
	}
	external := s.HasAttr("src")
	switch {
	case s.HasAttr("async") && (external || kind == module):
		r.waiting[0] = append(r.waiting[0], s)
	case kind == module || external && s.HasAttr("defer"):
		r.waiting[1] = append(r.waiting[1], s)
	default:
		r.writes = append(r.writes, write)
		r.scripting(func() { r.exec(s) })
		r.writes = r.writes[:len(r.writes)-1]
	}
}

// runScript runs script element s if it is one that runs and has not run.
func (r *Runtime) runScript(s page.Node) {
	if s.Flags()&flagRan != 0 || scriptType(s) == notScript {
		return
	}
	s.SetFlags(s.Flags() | flagRan)
	if emptySrc(s) && scriptType(s) != importMapScript {
		r.srcError(s)
		return
	}
	r.exec(s)
}

// emptySrc reports whether script element s has a src attribute that is
// empty, for which HTML's prepare the script element, as Chrome's
// ScriptLoader::PrepareScript, fetches nothing and fires error (srcError).
func emptySrc(s page.Node) bool {
	u, ok := s.Attr("src")
	return ok && u == ""
}

// srcError fires error at script element s from a task.
func (r *Runtime) srcError(s page.Node) {
	r.queueTask(func() { s.Dispatch(&page.Event{Type: "error", Trusted: true}) })
}

// inlineScript is the name an inline classic script runs as.
const inlineScript = "inline script"

// exec runs script element s, as a task.
func (r *Runtime) exec(s page.Node) {
	r.taskBegins()
	defer r.taskEnds()
	u, external := s.Attr("src")
	switch scriptType(s) {
	case module:
		url := r.page.URL()
		if k, ok := r.scriptURL(u); ok && external {
			url = k
		}
		start := r.scriptBegins()
		r.runModule(s, u, external)
		r.scriptRan("module-script", url, start)
		return
	case importMapScript:
		r.registerImportMap(s)
		return
	}
	name, src := inlineScript, s.Text()
	if external && isBlobURL(u) {
		b, ok := r.blob(u)
		if !ok {
			r.report(fmt.Errorf("js: loading script %s: cannot load it", u))
			s.Dispatch(&page.Event{Type: "error", Trusted: true})
			return
		}
		name, src = u, string(b.body)
	} else if external {
		pol, _ := s.Attr("referrerpolicy")
		kind := page.KindScript | page.CrossOrigin(s.Attr("crossorigin")) | page.ReferrerPolicy(pol)
		b, err := r.page.Fetch(u, kind, page.Initiator{Type: "script", Blocking: len(r.writes) > 0 && inHead(s)})
		if errors.Is(err, page.ErrPending) {
			r.fetching = append(r.fetching, s)
			return
		}
		if err != nil {
			// What CORS blocks, or the fetcher logged, Chrome logs as it
			// fetches.
			if b, l := (*Blocked)(nil), (*Logged)(nil); !errors.As(err, &b) && !errors.As(err, &l) {
				r.report(fmt.Errorf("js: loading script %s: %w", u, err))
			}
			s.Dispatch(&page.Event{Type: "error", Trusted: true})
			return
		}
		name, src = u, string(b)
		if k, ok := r.scriptURL(u); ok {
			name = k
			if r.classics == nil {
				r.classics = map[string]string{}
			}
			r.classics[k] = page.ReferrerPolicy(pol).Policy()
		}
	}
	start := r.scriptBegins()
	if b := r.blankIn(s); b != nil {
		r.call(b.setCurrent, r.handleOf(s))
		if _, err := r.vm.RunScriptInContext(b.g, name, src, wjs.Value{}); err != nil {
			r.uncaught(b.reportErr, err)
		}
		r.call(b.setCurrent, r.val(0))
	} else {
		r.call(r.setCurrent, r.handleOf(s))
		if _, err := r.evalScript(name, src); err != nil {
			r.uncaught(r.reportErr, err)
		}
		r.call(r.setCurrent, r.val(0))
	}
	r.scriptRan("classic-script", r.sourceURL(name), start)
	if external {
		s.Dispatch(&page.Event{Type: "load", Trusted: true})
	}
}

// scriptRan lists the script of a script element, from url, run as kind
// since start, as scriptEnds would.
func (r *Runtime) scriptRan(kind, url string, start float64) {
	if end := r.scriptEnds(start); end >= 0 {
		r.call(r.scriptTimed, r.val(kind), r.val(url), r.val(nil), r.val(start), r.val(end), r.val(url), r.val(0))
	}
}

// evalScript runs classic script src, named name. It takes it compiled
// from Options.Scripts, or compiles it first, outside the bound
// Options.Timeout puts on the task, as a browser compiles a script while it
// loads; one that does not compile runs as RunScript would, to throw its
// SyntaxError where the page sees it.
func (r *Runtime) evalScript(name, src string) (wjs.Value, error) {
	p := r.opt.Scripts.take(name, src)
	if p == nil {
		var err error
		if p, err = wjs.Compile(name, src); err != nil {
			return r.vm.RunScript(name, src)
		}
	}
	return r.vm.RunProgram(p)
}

// runModule runs module script s: its text, or the module at src if
// external.
func (r *Runtime) runModule(s page.Node, src string, external bool) {
	key := fmt.Sprintf("inline-module:%d", len(r.inline)+1)
	if external {
		var ok bool
		if key, ok = r.scriptURL(src); !ok {
			s.Dispatch(&page.Event{Type: "error", Trusted: true})
			return
		}
	} else {
		r.inline[key] = s.Text()
	}
	if page.CrossOrigin(s.Attr("crossorigin"))&page.KindCredentials != 0 {
		r.credentialed(key)
	}
	pol, _ := s.Attr("referrerpolicy")
	if r.referrals == nil {
		r.referrals = map[string]moduleReferral{}
	}
	r.referrals[key] = moduleReferral{policy: page.ReferrerPolicy(pol).Policy()}
	p, err := r.vm.ImportModule("", key, nil)
	if err != nil {
		r.report(err)
		return
	}
	r.call(r.settle, p, r.handleOf(s), r.val(external))
}

// scriptURL is the URL of the file of a script element whose src is src.
func (r *Runtime) scriptURL(src string) (string, bool) {
	base, _ := parseURL(r.page.BaseURL(), nil, nil, stNone)
	u, ok := parseURL(src, base, nil, stNone)
	if !ok {
		return "", false
	}
	return u.String(), true
}

// moduleBase is the base URL of the module or script named referrer: its
// URL, or the document's base URL for an inline one.
func (r *Runtime) moduleBase(referrer string) *webURL {
	if _, inline := r.inline[referrer]; !inline {
		if u, ok := parseURL(referrer, nil, nil, stNone); ok {
			return u
		}
	}
	u, _ := parseURL(r.page.BaseURL(), nil, nil, stNone)
	return u
}

// resolveModule resolves the module specifier of an import, through the
// window's import map; a request with no referrer names a module script's
// own key.
func (r *Runtime) resolveModule(req wjs.ModuleRequest) (string, error) {
	if req.Referrer == "" {
		return req.Specifier, nil
	}
	typ, err := moduleType(req.Attributes)
	if err != nil {
		return "", err
	}
	u, err := r.imports.resolve(req.Specifier, r.moduleBase(req.Referrer))
	if err != nil {
		return "", err
	}
	key := moduleKey(u, typ)
	if r.withCredentials[req.Referrer] {
		r.credentialed(key)
	}
	// A module a module script's graph imports has the URL of the module
	// that imports it as its referrer, the document for an inline one,
	// and the referrer policy of the module script, as HTML's "fetch the
	// descendants of a module script" has it.
	if from, ok := r.referrals[req.Referrer]; ok {
		if _, known := r.referrals[key]; !known {
			ref := ""
			if _, inline := r.inline[req.Referrer]; !inline {
				ref, _ = moduleOf(req.Referrer)
			}
			r.referrals[key] = moduleReferral{ref, from.policy}
		}
	} else if policy, ok := r.classics[req.Referrer]; ok {
		// What an external classic script's import() asks for has the
		// script's URL as its referrer and the script's referrer policy, as
		// HTML's HostLoadImportedModule has it from the script's base URL
		// and fetch options.
		if _, known := r.referrals[key]; !known {
			if r.referrals == nil {
				r.referrals = map[string]moduleReferral{}
			}
			r.referrals[key] = moduleReferral{req.Referrer, policy}
		}
	}
	return key, nil
}

// moduleReferral is how the page fetches a module: from referrer, ""
// for the document, by referrer policy policy, "" for the document's.
type moduleReferral struct{ referrer, policy string }

// credentialed has the module at key, and those it imports, fetched with
// credentials to any origin, as a module script whose crossorigin
// attribute is use-credentials is.
func (r *Runtime) credentialed(key string) {
	if r.withCredentials == nil {
		r.withCredentials = map[string]bool{}
	}
	r.withCredentials[key] = true
}

// registerImportMap adds the import map of script element s to the
// window's, as HTML does once the parser or a script puts it in the
// document; one with a src fires error instead, after the task running.
func (r *Runtime) registerImportMap(s page.Node) {
	if r.blankIn(s) != nil {
		return
	}
	if s.HasAttr("src") {
		r.call(r.fireLater, r.handleOf(s), r.val("error"))
		return
	}
	warn := func(msg string) {
		if r.opt.Console != nil {
			r.opt.Console("warn", msg)
		}
	}
	base, _ := parseURL(r.page.BaseURL(), nil, nil, stNone)
	m, err := parseImportMap(s.Text(), base, warn)
	if e, ok := err.(*errImportMap); ok {
		r.call(r.mapError, r.val(e.syntax), r.val(e.Error()))
		return
	}
	r.imports.merge(m, warn)
}

// uncaught reports err, which a script threw, through report, the
// reportError of its window's prelude, which fires error at the window for
// an exception.
func (r *Runtime) uncaught(report wjs.Value, err error) {
	var ex *wjs.Exception
	if errors.As(err, &ex) && !errors.Is(err, wjs.ErrFault) {
		// A SyntaxError of a script that does not compile is at the place
		// in its source V8's message gives.
		if site, ok := ex.Site(); ok {
			r.syntax = syntaxAt{v: ex.Value(), site: site}
			defer func() { r.syntax = syntaxAt{} }()
		}
		r.call(report, ex.Value())
		return
	}
	r.report(err)
}

func (r *Runtime) loadModule(key string) (string, error) {
	if src, ok := r.inline[key]; ok {
		return src, nil
	}
	if m, ok := r.fetched[key]; ok {
		if m.failed {
			u, _ := moduleOf(key)
			return "", r.vm.Throw(r.call(r.fetchFailed, r.val(u)))
		}
		delete(r.fetched, key)
		return m.src, nil
	}
	if r.isWorker {
		return r.loadWorkerModule(key)
	}
	return r.fetchModule(key)
}

// loadProgram is the module at key compiled ahead: one of a worker's
// graph its owner fetched, or one Options.Modules has, with the source
// the page fetched; else nil, the source kept for loadModule.
func (r *Runtime) loadProgram(key string) (*wjs.Program, error) {
	if m, ok := r.fetched[key]; ok {
		if m.prog != nil {
			delete(r.fetched, key)
		}
		return m.prog, nil
	}
	if _, inline := r.inline[key]; inline || r.isWorker || r.opt.Modules == nil {
		return nil, nil
	}
	src, err := r.fetchModule(key)
	if err != nil {
		if r.fetched == nil {
			r.fetched = map[string]fetchedModule{}
		}
		r.fetched[key] = fetchedModule{failed: true}
		return nil, err
	}
	if p := r.opt.Modules.take(key, src); p != nil {
		return p, nil
	}
	if r.fetched == nil {
		r.fetched = map[string]fetchedModule{}
	}
	r.fetched[key] = fetchedModule{src: src}
	return nil, nil
}

// fetchModule fetches the page's module at key, and gives its source. The
// module graph is fetched as it is linked: a module on its way is waited
// for.
func (r *Runtime) fetchModule(key string) (string, error) {
	u, kind := moduleOf(key)
	as := kind
	if r.withCredentials[key] {
		as |= page.KindCORS | page.KindCredentials
	}
	ref := r.referrals[key]
	as |= page.ReferrerPolicy(cmp.Or(ref.policy, r.page.ReferrerPolicy()))
	b, err := r.page.FetchFrom(u, as, page.Initiator{Type: "script"}, ref.referrer)
	for errors.Is(err, page.ErrPending) {
		time.Sleep(fetchPoll)
		b, err = r.page.FetchFrom(u, as, page.Initiator{Type: "script"}, ref.referrer)
	}
	if err != nil || local(u) && !isBlobURL(u) && !ModuleMIME(kind, dataMIME(u)) {
		return "", r.vm.Throw(r.call(r.fetchFailed, r.val(u)))
	}
	return moduleSource(kind, b), nil
}

// fetchPoll is how often a script on its way is looked for.
const fetchPoll = 10 * time.Millisecond

// arrived runs the external scripts a script inserted whose files are
// there.
func (r *Runtime) arrived() {
	if len(r.fetching) == 0 {
		return
	}
	waiting := r.fetching
	r.fetching = nil
	for _, s := range waiting {
		if r.page.Document().Contains(s) {
			r.exec(s)
		}
	}
}

func (r *Runtime) importMeta(key string, meta wjs.Value) error {
	u := key
	if _, ok := r.inline[key]; ok {
		u = r.page.URL()
	}
	if err := meta.Set("url", u); err != nil {
		return err
	}
	return meta.Set("resolve", r.call(r.metaResolve, r.val(key)))
}

// inserted runs the scripts that n, just put in the document, holds.
func (r *Runtime) inserted(n page.Node) {
	if !n.IsConnected() {
		return
	}
	frames := n.Type() == page.ElementNode && hasFrame(n)
	if !r.started {
		if frames {
			r.framesIn(n)
		}
		return
	}
	r.bindIn(n)
	if frames {
		r.framesIn(n)
	}
	if n.Type() == page.ElementNode && n.LocalName() == "script" {
		r.prepare(n)
		return
	}
	if n.FirstChild().IsZero() {
		return
	}
	ss, _ := n.QuerySelectorAll("script")
	for _, s := range ss {
		r.prepare(s)
	}
}

// prepare runs script element s, which a script put in the document: at
// once if inline, else from a task once its file is there, even if it
// already is, as HTML's prepare-the-script-element runs a script no
// parser inserted, so that the script that inserted it runs to its end
// first.
func (r *Runtime) prepare(s page.Node) {
	if s.Flags()&flagRan != 0 || scriptType(s) != classic || !s.HasAttr("src") || emptySrc(s) {
		r.runScript(s)
		return
	}
	s.SetFlags(s.Flags() | flagRan)
	r.fetching = append(r.fetching, s)
}

// hasFrame reports whether element n is or holds an iframe.
func hasFrame(n page.Node) bool {
	if n.LocalName() == "iframe" {
		return true
	}
	if n.FirstChild().IsZero() {
		return false
	}
	f, _ := n.QuerySelector("iframe")
	return !f.IsZero()
}

func (r *Runtime) call(fn wjs.Value, args ...wjs.Value) wjs.Value {
	v, err := fn.Call(wjs.Value{}, args...)
	if err != nil {
		r.report(err)
	}
	return v
}

func (r *Runtime) report(err error) {
	if errors.Is(err, wjs.ErrInterrupted) {
		r.grp.settle(r.vm)
	}
	// A runtime that took a fault is dead: every call after returns the
	// same error, which says nothing new.
	if errors.Is(err, wjs.ErrFault) {
		if r.faulted {
			return
		}
		r.faulted = true
	}
	// A script that does not compile is reported with where it is wrong,
	// as Chrome's console has it.
	if ex := (*wjs.Exception)(nil); errors.As(err, &ex) {
		if site, ok := ex.Site(); ok && site.Resource != "" {
			err = fmt.Errorf("%w (at %s:%d:%d)", err, site.Resource, site.Line, site.StartColumn+1)
		}
	}
	switch {
	case r.opt.Error != nil:
		r.opt.Error(err)
	case r.opt.Console != nil:
		r.opt.Console("error", err.Error())
	}
}

// Now is the runtime's clock: the time since it was made, as Advance
// moved it.
func (r *Runtime) Now() time.Duration { return r.now }

// Advance moves the clock on by d, firing the timers due on the way, in
// the order they are due.
func (r *Runtime) Advance(d time.Duration) {
	if r.outside() {
		r.in(func() error {
			r.Advance(d)
			return nil
		})
		return
	}
	if !r.booted() {
		return
	}
	defer r.guard()
	end := r.now + max(d, 0)
	if r.clock.frozen && !r.clock.driving {
		// A paused clock stands still, but for the page's own tasks.
		end = r.now
		r.tasksPass(d)
	}
	r.drift(end, d)
	if r.opt.Clock && !r.clock.frozen {
		// The time scripts read is end's now, as d has gone by, or as the
		// clock says has since it was last stamped if more has.
		if !r.stamp.IsZero() {
			end = max(end, r.base+mono.Since(r.stamp))
		}
		r.base, r.stamp = end, mono.Now()
	}
	if r.loading {
		r.now = end
		return
	}
	r.arrived()
	if !r.fontsQueued && r.page.FontsPending() {
		r.fontsQueued = true
		r.task(func() {
			r.fontsQueued = false
			r.call(r.fontsChanged)
		})
	}
	r.takeTimed()
	r.startScript()
	r.receive()
	r.takeMail()
	var held []timer
	r.catching = true
	defer func() { r.catching = false }()
	for {
		if len(r.grants) > 0 {
			r.runGrants()
			continue
		}
		t, ok := r.timers.peek()
		if !ok || t.due > end {
			break
		}
		r.timers.pop()
		if t.user && r.clock.held {
			held = append(held, t)
			continue
		}
		r.now = max(r.now, t.due)
		if t.run != nil {
			delete(r.timers.live, t.id)
			r.task(t.run)
			r.loadIfDue()
			continue
		}
		level := t.level
		if t.every > 0 {
			// An interval runs again nested one deeper, as the spec has
			// it, waiting at least nestedDelay once more than 5 deep.
			if t.level > 5 {
				t.every = max(t.every, nestedDelay)
			}
			t.level++
			t.due = r.now + t.every
			r.timers.push(t)
		} else {
			delete(r.timers.live, t.id)
		}
		r.firing++
		outer := r.level
		r.level = level
		r.task(func() { r.call(r.fire, r.val(t.id)) })
		r.level = outer
		r.firing--
		r.loadIfDue()
	}
	r.catching = false
	for _, t := range held {
		r.timers.add(t)
	}
	r.now = end
	r.rejected()
	r.feed()
	r.captureCanvases()
	r.runKids(d)
	r.runFrames(d)
	r.dropBlanks()
	r.reduceMemory()
}

// reduceMemory runs the engine's memory reducer between tasks, as V8's
// platform runs its timer task, so that the heap a page grew while it
// loaded gives back what the page no longer holds once it idles.
func (r *Runtime) reduceMemory() {
	r.reduceAt = 0
	n := r.collections
	d, ok := r.vm.MemoryReducer()
	if r.collections != n {
		reduceGoMemory()
	}
	if ok {
		r.reduceAt = r.now + max(d, time.Nanosecond)
	}
}

var goReducing atomic.Bool

// reduceGoMemory collects the Go heap and gives its free pages back to
// the system, on its own goroutine, when the engine's memory reducer
// collected: the Go heap holds the page's own objects, as Blink's heap
// does, which a collection the reducer starts in V8 collects too. Go
// collects only as its heap grows, so what a page let go of as it
// finished loading would otherwise stay until the page allocated as
// much again.
func reduceGoMemory() {
	if goReducing.Swap(true) {
		return
	}
	go func() {
		defer goReducing.Store(false)
		debug.FreeOSMemory()
	}()
}

// rejection is a promise rejected with no handler, or one given a handler
// after it was.
type rejection struct {
	promise, reason wjs.Value
	handled         bool
}

// onReject notes the VM's promise reject events for rejected, as Blink's
// RejectedPromises queues them for its microtask checkpoint.
func (r *Runtime) onReject(ev wjs.PromiseRejectEvent, p, v wjs.Value) error {
	switch ev {
	case wjs.PromiseRejectWithNoHandler:
		r.rejects = append(r.rejects, rejection{promise: p.Keep(), reason: v.Keep()})
	case wjs.PromiseHandlerAddedAfterReject:
		r.rejects = append(r.rejects, rejection{promise: p.Keep(), handled: true})
	}
	return nil
}

// rejected tells the page of the promises rejected with no handler since
// it last did that still have none, and of those it told of that have one
// now, as a browser does once its microtasks have run.
func (r *Runtime) rejected() {
	o := r.vmRuntime()
	rs := o.rejects
	if len(rs) == 0 {
		return
	}
	o.rejects = nil
	for i := range rs {
		if rs[i].handled {
			_, reason, _, err := o.vm.PromiseState(rs[i].promise)
			if err != nil {
				r.report(err)
				return
			}
			rs[i].reason = reason
		}
	}
	if len(o.guests) == 0 {
		r.reportRejections(rs)
		return
	}
	// Each window hears of the promises made in its realm, as Chrome
	// reports a rejection to the promise's creation context.
	by := map[*Runtime][]rejection{}
	for _, x := range rs {
		w := o.promiseRealm(x.promise, r)
		by[w] = append(by[w], x)
	}
	for _, w := range append([]*Runtime{o}, o.guests...) {
		if xs := by[w]; len(xs) > 0 {
			w.in(func() error {
				w.reportRejections(xs)
				return nil
			})
		}
	}
}

type syntaxAt struct {
	v    wjs.Value
	site wjs.SyntaxSite
}

// reportRejections has the page hear of rs.
func (r *Runtime) reportRejections(rs []rejection) {
	args := make([]wjs.Value, 0, 3*len(rs))
	for _, x := range rs {
		args = append(args, x.promise, x.reason, r.val(x.handled))
	}
	r.call(r.rejections, args...)
}

// Pass moves the clock on by d that went by with the page busy, as it is
// while it renders: the timers due meanwhile come due at the clock's new
// time, each once, to fire in the order they were due on the next
// Advance, as a browser runs late timers once rather than catching up on
// every period an interval missed. With Clock, the clock catches up with
// the time that went by since it was last stamped, as it does since the
// runtime was made and before the browser first moves it.
func (r *Runtime) Pass(d time.Duration) {
	if r.outside() {
		r.in(func() error {
			r.Pass(d)
			return nil
		})
		return
	}
	if !r.booted() {
		return
	}
	end := r.now + max(d, 0)
	if r.clock.frozen && !r.clock.driving {
		end = r.now
		r.tasksPass(d)
	}
	r.drift(end, d)
	if r.opt.Clock && !r.stamp.IsZero() && !r.clock.frozen {
		end = max(end, r.base+mono.Since(r.stamp))
	}
	q := &r.timers
	var late []int
	for i := range q.h {
		if q.h[i].due <= end && (!q.h[i].user || !r.clock.held) {
			late = append(late, i)
		}
	}
	slices.SortFunc(late, func(i, j int) int {
		return cmp.Or(cmp.Compare(q.h[i].due, q.h[j].due), cmp.Compare(q.h[i].seq, q.h[j].seq))
	})
	for _, i := range late {
		q.seq++
		q.h[i].due, q.h[i].seq = end, q.seq
	}
	if len(late) > 0 {
		q.fix()
	}
	r.now = end
	r.stampClock()
	for _, k := range r.kids {
		k.rt.Pass(k.rt.stepOf(d))
	}
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.Pass(fd.rt.stepOf(d))
		}
	}
}

// stepOf is how far the clock of a frame or worker moves as its page's
// moves by d: by none of it if it runs with the system's, as it keeps the
// time since it was made already, d from before then putting it ahead by
// as long as the page took to make it.
func (r *Runtime) stepOf(d time.Duration) time.Duration {
	if r.opt.Clock && !r.clock.frozen && !r.clock.driving {
		return 0
	}
	return d
}

// nestedDelay is the least a timer set more than 5 timers deep waits.
const nestedDelay = 4 * time.Millisecond

// NextTimer is how long until the next timer is due, if one is set, or
// until a script on its way is looked for again.
func (r *Runtime) NextTimer() (time.Duration, bool) {
	if !r.booted() && !r.bootFailed() {
		return fetchPoll, true
	}
	if r.busy() {
		return 0, true
	}
	next, any := r.ownTimer()
	for _, k := range r.kids {
		if d, ok := k.rt.NextTimer(); ok && (!any || d < next) {
			next, any = d, true
		}
	}
	for _, fd := range r.frames {
		d, ok := fetchPoll, fd.ready != nil
		if fd.rt != nil {
			d, ok = fd.rt.NextTimer()
		}
		if ok && (!any || d < next) {
			next, any = d, true
		}
	}
	return next, any
}

// ownTimer is NextTimer for the runtime's own timers.
func (r *Runtime) ownTimer() (time.Duration, bool) {
	t, ok := r.timers.peek()
	if ok && r.clock.held {
		t, ok = r.timers.firstTask()
	}
	if (len(r.fetching) > 0 || r.inflight > 0) && (!ok || t.due-r.now > fetchPoll) {
		return fetchPoll, true
	}
	if r.reduceAt != 0 && (!ok || r.reduceAt < t.due) {
		return max(r.reduceAt-r.now, 0), true
	}
	if !ok {
		return 0, false
	}
	return max(t.due-r.now, 0), true
}

// WantsFrame reports whether a script asked for an animation frame, the
// document changed since it was rendered, or a CSS animation runs on it,
// while the page is not hidden.
func (r *Runtime) WantsFrame() bool {
	return r.needsFrame() || r.eventsWait && !r.hidden
}

// needsFrame is whether the page has something to render, as WantsFrame
// has it less the frames the timing of its events waits for, which come
// after the task that wants them as Chrome's do.
func (r *Runtime) needsFrame() bool {
	if r.hidden {
		return false
	}
	if r.wantRAF && !r.clock.held || r.wantAnim || r.workerWantsFrame() || r.page.Dirty() || r.page.Animating() || r.page.ScrollPending() || r.page.FrameEventsQueued() {
		return true
	}
	if w, h := r.page.Viewport(); w != r.told[0] || h != r.told[1] {
		return true
	}
	for _, fd := range r.frames {
		if fd.rt != nil && fd.rt.WantsFrame() {
			return true
		}
	}
	return false
}

// BeforeUnload fires beforeunload at the window of the page, then of
// each frame in it, as Chrome does before the page goes to another
// document, and reports whether it may go. A document that cancels the
// event or gives it a returnValue asks the user to confirm, if it has had
// the user's activation: Options.Dialog is asked, with kind
// "beforeunload", once for the navigation, and the page stays if it
// declines. With no Dialog, the page goes.
func (r *Runtime) BeforeUnload() bool {
	if r.outside() {
		var b bool
		r.in(func() error {
			b = r.BeforeUnload()
			return nil
		})
		return b
	}
	asked := false
	return r.beforeUnload(&asked)
}

func (r *Runtime) beforeUnload(asked *bool) (leave bool) {
	if r.outside() {
		var b bool
		r.in(func() error {
			b = r.beforeUnload(asked)
			return nil
		})
		return b
	}
	leave = true
	defer r.guard()
	ev := &page.Event{Type: "beforeunload", Cancelable: true, Trusted: true, TargetDocument: true}
	ask := !r.page.Window().Dispatch(ev)
	if x, ok := r.events.byEv[ev]; ok && x.obj.IsObject() {
		if v, err := x.obj.Get("returnValue"); err == nil && v.String() != "" {
			ask = true
		}
	}
	if ask && !*asked && r.page.HasBeenActive() {
		*asked = true
		if r.opt.Dialog != nil {
			if _, ok := r.opt.Dialog("beforeunload", "", ""); !ok {
				return false
			}
		}
	}
	for _, fd := range r.frames {
		if fd.rt != nil && !fd.rt.beforeUnload(asked) {
			return false
		}
	}
	return true
}

// Unload fires pagehide, visibilitychange as the document becomes hidden,
// and unload at the page as it is left for good, then the same in each
// frame in it, as Chrome does when a navigation commits.
func (r *Runtime) Unload() {
	if r.outside() {
		r.in(func() error {
			r.Unload()
			return nil
		})
		return
	}
	if r.unloaded {
		return
	}
	r.unloaded = true
	defer r.guard()
	w := r.page.Window()
	w.Dispatch(&page.Event{Type: "pagehide", Bubbles: true, Cancelable: true, Trusted: true, TargetDocument: true})
	if !r.hidden {
		r.hidden = true
		r.call(r.visibility, r.val(true))
	}
	w.Dispatch(&page.Event{Type: "unload", Trusted: true, TargetDocument: true})
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.Unload()
		}
	}
}

// SetHidden tells the page whether it is hidden, as a minimized window's
// is: a hidden page's scripts see document.hidden and get no animation
// frames, its timers still running.
func (r *Runtime) SetHidden(hidden bool) {
	if r.outside() {
		r.in(func() error {
			r.SetHidden(hidden)
			return nil
		})
		return
	}
	defer r.guard()
	if hidden != r.hidden {
		r.hidden = hidden
		r.call(r.visibility, r.val(hidden))
	}
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.SetHidden(hidden)
		}
	}
}

// Frame runs the animation frame callbacks scripts asked for, with the
// clock's time, renders the page if it changed or its CSS animations
// moved on with the clock, and tells the observers and media query lists
// of scripts what the render changed, rendering again what they change.
// It ends the frame the tasks before it opened, timed as the page's long
// animation frames are.
func (r *Runtime) Frame() error {
	if r.outside() {
		return r.in(func() error { return r.Frame() })
	}
	defer r.guard()
	l := &r.loaf
	if !l.on || l.tasks > 0 || !l.open && !r.needsFrame() {
		return r.render()
	}
	start := r.ms()
	if !l.open {
		l.open, l.start = true, start
	}
	l.called = false
	err := func() error {
		l.tasks++
		defer func() { l.tasks-- }()
		return r.render()
	}()
	end := r.ms()
	r.taskTimed(start, end-start)
	r.frameEnds(end, start)
	return err
}

// render runs the steps of the page's rendering, as a frame does.
func (r *Runtime) render() error {
	if !r.revealed {
		r.revealed = true
		r.page.Window().Dispatch(&page.Event{Type: "pagereveal", Trusted: true})
	}
	r.call(r.resized)
	r.told[0], r.told[1] = r.page.Viewport()
	r.page.AnimateScrolls(r.timeline())
	scrolled := func(n page.Node, doc bool) {
		n.Dispatch(&page.Event{Type: "scroll", Bubbles: doc, Trusted: true})
		if r.page.ScrollEnds(n) {
			n.Dispatch(&page.Event{Type: "scrollend", Bubbles: doc, Trusted: true})
		}
	}
	for _, n := range r.page.ScrollEvents() {
		scrolled(n, n.Type() == page.DocumentNode)
	}
	for _, n := range r.page.EndedScrolls() {
		n.Dispatch(&page.Event{Type: "scrollend", Bubbles: n.Type() == page.DocumentNode, Trusted: true})
	}
	r.page.FireFrameEvents()
	r.page.FireAnimationEvents()
	r.page.FireContentVisibilityEvents()
	if r.wantAnim {
		r.wantAnim = false
		r.call(r.animations, r.val(float64(r.timeline())/float64(time.Millisecond)))
	}
	if r.hadVideo && !r.clock.held {
		r.call(r.videoCallbacks, r.val(float64(r.now)/float64(time.Millisecond)))
	}
	if r.wantRAF && !r.clock.held {
		r.wantRAF = false
		r.call(r.frame, r.val(float64(r.now)/float64(time.Millisecond)))
	}
	r.workerFrames()
	if r.hadVideo {
		r.call(r.videoFrames)
	}
	r.presentGL()
	r.presentGPU()
	if gone := r.page.Disconnected(); len(gone) > 0 {
		r.handles(r.loosen, gone)
	}
	r.page.SetTime(r.timeline())
	if err := r.renderFrames(); err != nil {
		return err
	}
	if r.loaf.on {
		r.loaf.style = r.ms()
	}
	if err := r.page.Render(); err != nil {
		return err
	}
	r.page.FixFocus()
	r.captureCanvases()
	r.call(r.tick)
	if err := r.page.Render(); err != nil {
		return err
	}
	r.framed()
	r.syncFrames()
	return nil
}

// ms is the time scripts read, ms.
func (r *Runtime) ms() float64 {
	t := float64(r.now) / float64(time.Millisecond)
	if !r.opt.Clock {
		return t
	}
	if !r.stamp.IsZero() && !r.clock.frozen {
		t = max(t, float64(r.base+mono.Since(r.stamp))/float64(time.Millisecond))
	}
	r.read = max(r.read, t)
	return r.read
}

// drift moves the clock ahead of the timeline as the clock goes from its
// time to end, d having gone by: by all of it if a program moves it, by
// less d if it is paused.
func (r *Runtime) drift(end, d time.Duration) {
	switch {
	case r.clock.driving:
		r.lead += end - r.now
	case r.clock.frozen:
		r.lead -= max(d, 0)
	}
}

// timeline is the document timeline's time.
func (r *Runtime) timeline() time.Duration {
	r.tl = max(r.tl, r.now-r.lead)
	return r.tl
}

// stampClock notes the time scripts read from the clock now, from which
// ms counts the time passing.
func (r *Runtime) stampClock() {
	if r.opt.Clock {
		r.base, r.stamp = r.now, mono.Now()
	}
}

// timer is a setTimeout or setInterval callback's schedule.
type timer struct {
	id    int
	due   time.Duration
	every time.Duration
	seq   uint64
	// level is how deep in timers set by timers it fires, the spec's
	// timer nesting level.
	level int
	// run is the task of the page a timer with no script's callback runs.
	run func()
	// user is set for a timer a script set with setTimeout, setInterval
	// or requestIdleCallback, which a paused clock holds.
	user bool
}

// timerQueue is a min-heap of timers by when they are due, then by when
// they were set.
type timerQueue struct {
	h    []timer
	seq  uint64
	next int
	live map[int]bool
}

func (q *timerQueue) less(i, j int) bool {
	a, b := &q.h[i], &q.h[j]
	return a.due < b.due || a.due == b.due && a.seq < b.seq
}

func (q *timerQueue) push(t timer) {
	q.seq++
	t.seq = q.seq
	q.add(t)
}

// add puts t in the heap as it is.
func (q *timerQueue) add(t timer) {
	q.h = append(q.h, t)
	for i := len(q.h) - 1; i > 0; {
		p := (i - 1) / 2
		if !q.less(i, p) {
			break
		}
		q.h[i], q.h[p] = q.h[p], q.h[i]
		i = p
	}
}

// peek is the next live timer, dropping the cleared ones before it.
// firstTask is the first live timer due that is not a script's.
func (q *timerQueue) firstTask() (timer, bool) {
	var first timer
	found := false
	for _, t := range q.h {
		if q.live[t.id] && !t.user && (!found || t.due < first.due || t.due == first.due && t.seq < first.seq) {
			first, found = t, true
		}
	}
	return first, found
}

func (q *timerQueue) peek() (timer, bool) {
	for len(q.h) > 0 {
		if q.live[q.h[0].id] {
			return q.h[0], true
		}
		q.pop()
	}
	return timer{}, false
}

func (q *timerQueue) pop() {
	n := len(q.h) - 1
	q.h[0] = q.h[n]
	q.h = q.h[:n]
	q.down(0)
}

// fix orders the heap again after timers' due times changed.
func (q *timerQueue) fix() {
	for i := len(q.h)/2 - 1; i >= 0; i-- {
		q.down(i)
	}
}

func (q *timerQueue) down(i int) {
	n := len(q.h)
	for {
		l, m := 2*i+1, i
		if l < n && q.less(l, m) {
			m = l
		}
		if l+1 < n && q.less(l+1, m) {
			m = l + 1
		}
		if m == i {
			break
		}
		q.h[i], q.h[m] = q.h[m], q.h[i]
		i = m
	}
}

// eventRing keeps the last events scripts saw, so that what a script
// calls on an event object finds its page.Event, and one event keeps one
// object across its listeners. An event older than the ring's size is
// done with: its object no longer reaches it.
type eventRing struct {
	byID  map[int]*ringEntry
	byEv  map[*page.Event]*ringEntry
	order [64]int
	at    int
	next  int
}

type ringEntry struct {
	id  int
	ev  *page.Event
	obj wjs.Value
}

func (e *eventRing) init() {
	e.byID = map[int]*ringEntry{}
	e.byEv = map[*page.Event]*ringEntry{}
}

func (e *eventRing) add(ev *page.Event, obj wjs.Value) *ringEntry {
	e.next++
	if old, ok := e.byID[e.order[e.at]]; ok {
		delete(e.byID, old.id)
		delete(e.byEv, old.ev)
	}
	x := &ringEntry{id: e.next, ev: ev, obj: obj.Keep()}
	e.order[e.at] = x.id
	e.at = (e.at + 1) % len(e.order)
	e.byID[x.id] = x
	e.byEv[ev] = x
	return x
}

// release lets go of x's object, once its dispatch is over: the methods
// called on it after need only x.ev.
func (x *ringEntry) release() {
	x.obj = wjs.Value{}
	if _, ok := x.ev.Data.(wjs.Value); ok {
		x.ev.Data = dispatched{}
	}
}

// dispatched is the Data of an event a script made once its object was
// released.
type dispatched struct{}

// object is the script object of event ev, made for it the first time.
func (r *Runtime) object(ev *page.Event) *ringEntry {
	if x, ok := r.events.byEv[ev]; ok && x.obj.IsObject() {
		return x
	}
	if v, ok := ev.Data.(wjs.Value); ok && v.Runtime() == r.vm && v.IsObject() {
		return r.events.add(ev, v)
	}
	x := r.events.add(ev, wjs.Value{})
	b, n := r.vm.Bool, r.vm.Number
	sx, sy := r.page.ScrollPosition()
	if !ev.Target.IsZero() {
		sx, sy = ev.Target.ClientOrigin()
	}
	data := r.atom("")
	if ev.InputData != "" {
		data = r.val(ev.InputData)
	}
	obj, err := r.mkEvent.Call(wjs.Value{}, n(float64(x.id)), r.atom(ev.Type), b(ev.Bubbles), b(ev.Cancelable),
		b(ev.Trusted), n(ev.X-sx), n(ev.Y-sy), n(float64(ev.Button)), n(float64(ev.Buttons)), n(float64(ev.Detail)),
		r.handleOf(ev.RelatedTarget), r.atom(ev.Key), r.atom(ev.Code), b(ev.Repeat),
		b(ev.Alt), b(ev.Ctrl), b(ev.Meta), b(ev.Shift), b(ev.IsComposed()), b(ev.Type == "input" && ev.InputType == ""),
		r.atom(ev.Name), n(ev.Elapsed), r.handleOf(r.viewOf(ev.Target)), r.atom(ev.OldState), r.atom(ev.NewState), n(ev.Stamp),
		r.atom(ev.InputType), data, n(ev.DeltaX), n(ev.DeltaY))
	if err != nil {
		r.report(err)
	}
	x.obj = obj.Keep()
	return x
}

// listener is the page listener that calls a script's listener lid.
func (r *Runtime) listener(lid *page.ListenerID) page.Listener {
	return func(ev *page.Event) {
		defer r.guard()
		x := r.object(ev)
		t := ev.Target
		if ev.TargetDocument {
			t = r.page.Document()
			for _, b := range r.blanks {
				if b.target == ev.Target {
					t = b.doc
					break
				}
			}
		}
		start := r.scriptBegins()
		r.call(r.invoke, r.vm.Number(float64(*lid)), x.obj, r.vm.Number(float64(x.id)),
			r.handleOf(t), r.handleOf(ev.CurrentTarget), r.vm.Number(float64(ev.Phase)))
		r.uiEventCalled(ev)
		if end := r.scriptEnds(start); end >= 0 {
			r.call(r.listenerTimed, r.atom(ev.Type), r.vm.Number(start), r.vm.Number(end))
		}
	}
}
