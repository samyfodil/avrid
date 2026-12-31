package browser

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
)

// maxFetches bounds the resources fetched at once for a page shown.
const maxFetches = 8

// resources fetches the subresources of a page: while it loads, out of
// the window's goroutine, when they are asked for; once it is shown, in
// the background, the page drawing nothing for one until it arrives.
// Each is fetched for the document that asks for it, the page's own or
// a frame's.
type resources struct {
	// fetch fetches what an asker asks for, calling turn, if not nil,
	// once its request is told of.
	fetch func(u string, kind page.Kind, a asker, turn func()) ([]byte, page.Timing, error)
	// console takes what Chrome logs of the loads CORS blocks, as the
	// documents take them.
	console func(level, msg string)
	slots   chan struct{}
	mu      sync.Mutex
	shown   bool
	pending map[resKey]bool
	done    map[resKey]fetched
	// given are the modules the documents were given, which a module
	// imported again is not fetched for in the background, and modules
	// and scripts the module and classic scripts fetched compiled, for
	// their documents to take.
	given map[resKey]bool
	// had is what each document was given, by any referrer, which a style
	// sheet's imports and fonts are not fetched again for in the
	// background: Blink's ResourceFetcher answers them from what its
	// document has, and a load of one again the page asks for itself.
	had     map[resKey]bool
	modules js.Modules
	scripts js.Scripts
	arrived chan struct{}
	// came is signalled as each fetch in the background ends.
	came sync.Cond
	// asked counts the fetches in the background, and next is the one
	// whose request is told of next, signalling turn as it changes:
	// their requests are told of in the order they were asked for, as
	// Chrome's are.
	asked, next uint64
	turn        sync.Cond
	// timed is how each resource the documents were given was fetched,
	// until their pages ask.
	timed map[resKey]page.Timing
	// responses are the responses, without their bodies, of what was
	// fetched as KindOther, as a link preload as fetch does, until a
	// fetch takes one.
	responses map[resKey]*js.Response
}

// preload keeps resp, the response to what a asked for at u as kind, for
// a fetch that takes it from the preload.
func (r *resources) preload(a asker, u string, kind page.Kind, resp *js.Response) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.responses == nil {
		r.responses = map[resKey]*js.Response{}
	}
	k := keyOf(a, u, kind)
	k.u = strings.Clone(u)
	r.responses[k] = resp
}

// preloaded is the js.Options.Preloaded of the page of document a.
func (r *resources) preloaded(a asker) func(string, page.Kind) (*js.Response, bool) {
	return func(u string, kind page.Kind) (*js.Response, bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		k := keyOf(a, u, kind)
		resp, ok := r.responses[k]
		delete(r.responses, k)
		return resp, ok
	}
}

// asker is the document a subresource is fetched for: the URL its
// Referrer comes from and its isolation; the zero asker is the page's
// own document. ref, if set, is the URL of the style sheet of the
// document that asks for it, its referrer in place of url.
type asker struct {
	url, ref string
	iso      js.Isolation
}

// A resKey is what a document asks for: a URL and, as page.Kind.Mode
// has it, whether with CORS and credentials.
type resKey struct {
	a    asker
	u    string
	mode page.Kind
}

type fetched struct {
	b   []byte
	t   page.Timing
	err error
}

func newResources(fetch func(string, page.Kind, asker, func()) ([]byte, page.Timing, error), console func(level, msg string)) *resources {
	r := &resources{console: console, slots: make(chan struct{}, maxFetches), pending: map[resKey]bool{},
		done: map[resKey]fetched{}, given: map[resKey]bool{}, had: map[resKey]bool{}, arrived: make(chan struct{}, 1), timed: map[resKey]page.Timing{}}
	r.came.L, r.turn.L = &r.mu, &r.mu
	r.fetch = func(u string, kind page.Kind, a asker, turn func()) ([]byte, page.Timing, error) {
		b, t, err := fetch(u, kind, a, turn)
		switch {
		case err != nil:
		case kind.Base() == page.KindStyle:
			preloadSheet(b, u, r, a)
		case kind.Base() == page.KindModule:
			// A preload that fails costs only the time it would save: the
			// page loads the module itself.
			panics.Go(func() { preloadModule(b, u, kind&page.KindPolicy, r, a) }, func(error) {})
		}
		return b, t, err
	}
	return r
}

// get is the page's Options.Resources.
func (r *resources) get(u string, kind page.Kind) ([]byte, error) { return r.load(asker{}, u, kind) }

// loader is the Options.Resources of the page of a frame's document, a.
func (r *resources) loader(a asker) func(string, page.Kind) ([]byte, error) {
	return func(u string, kind page.Kind) ([]byte, error) { return r.load(a, u, kind) }
}

// referred is the Options.Referred of the page of document a.
func (r *resources) referred(a asker) func(string, page.Kind, string) ([]byte, error) {
	return func(u string, kind page.Kind, ref string) ([]byte, error) {
		b := a
		b.ref = ref
		return r.load(b, u, kind)
	}
}

// timing is the Options.Timing of the page of a's document.
func (r *resources) timing(a asker) func(string, page.Kind) (page.Timing, bool) {
	return func(u string, kind page.Kind) (page.Timing, bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		k := keyOf(a, u, kind)
		t, ok := r.timed[k]
		delete(r.timed, k)
		return t, ok && (!t.Start.IsZero() || t.Opaque)
	}
}

// give is what fetching k came to, which its document takes, noting how
// it was fetched for its page to ask.
func (r *resources) give(k resKey, f fetched) ([]byte, error) {
	t := k
	t.u, t.a.ref = strings.Clone(k.u), ""
	if !f.t.Start.IsZero() || f.t.Opaque {
		r.timed[t] = f.t
	}
	r.had[t] = true
	js.LogBlocked(r.console, f.err)
	return f.b, f.err
}

// load fetches u for a. Before the page is shown it waits for what it
// asks for, but for images, which it never waits for, as Chrome paints a
// page first without them.
func (r *resources) load(a asker, u string, kind page.Kind) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := keyOf(a, u, kind)
	if kind.Base() == page.KindModule {
		r.given[k] = true
	}
	if !r.shown && kind.Base() != page.KindImage {
		for r.pending[k] {
			r.came.Wait()
		}
		if f, ok := r.done[k]; ok {
			delete(r.done, k)
			return r.give(k, f)
		}
		r.mu.Unlock()
		b, t, err := r.fetch(u, kind, a, nil)
		r.mu.Lock()
		return r.give(k, fetched{b, t, err})
	}
	if f, ok := r.done[k]; ok {
		// The page keeps what it is given.
		delete(r.done, k)
		return r.give(k, f)
	}
	if !r.pending[k] {
		k.u = strings.Clone(u)
		r.pending[k] = true
		r.inBackground(k, a, kind)
	}
	return nil, page.ErrPending
}

// keyOf is the key of what a asks for at u, of kind: a module's has no
// referrer of its own, as the module map holds each module once,
// fetched from whichever module imports it first.
func keyOf(a asker, u string, kind page.Kind) resKey {
	switch kind.Base() {
	case page.KindModule, page.KindJSONModule, page.KindCSSModule:
		a.ref = ""
	}
	return resKey{a, u, kind.Mode()}
}

// background fetches k, of kind, for a, the nth fetch in the
// background, once the request of the one before is told of.
func (r *resources) background(k resKey, a asker, kind page.Kind, n uint64) {
	r.mu.Lock()
	for r.next != n {
		r.turn.Wait()
	}
	r.mu.Unlock()
	var once sync.Once
	turn := func() {
		once.Do(func() {
			r.mu.Lock()
			r.next++
			r.turn.Broadcast()
			r.mu.Unlock()
		})
	}
	defer turn()
	r.slots <- struct{}{}
	var b []byte
	var t page.Timing
	err := panics.Try(func() (err error) {
		b, t, err = r.fetch(k.u, kind, a, turn)
		return err
	})
	<-r.slots
	if err == nil && kind.Base() == page.KindScript {
		// The page waits for the script compiled, as Chrome's waits for
		// the script V8 streams to finish compiling.
		panics.Try(func() error {
			r.scripts.Compile(k.u, b)
			return nil
		})
	}
	r.mu.Lock()
	delete(r.pending, k)
	r.done[k] = fetched{b, t, err}
	r.came.Broadcast()
	r.mu.Unlock()
	select {
	case r.arrived <- struct{}{}:
	default:
	}
}

// prefetch fetches u for a in the background for load, unless it is on
// its way.
func (r *resources) prefetch(a asker, u string, kind page.Kind) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := keyOf(a, u, kind)
	h := k
	h.a.ref = ""
	if _, ok := r.done[k]; ok || r.pending[k] || r.given[k] || r.had[h] {
		return
	}
	r.pending[k] = true
	r.inBackground(k, a, kind)
}

// inBackground fetches k, of kind, for a, on a goroutine of its own; r.mu
// is held.
func (r *resources) inBackground(k resKey, a asker, kind page.Kind) {
	n := r.asked
	r.asked++
	panics.Go(func() { r.background(k, a, kind, n) }, func(err error) {
		r.mu.Lock()
		delete(r.pending, k)
		r.done[k] = fetched{err: err}
		r.came.Broadcast()
		r.mu.Unlock()
	})
}

// show has the resources asked for from now on fetched in the background.
func (r *resources) show() {
	r.mu.Lock()
	r.shown = true
	r.mu.Unlock()
}

// loading is a page being opened out of the window's goroutine.
type loading struct {
	// url is where the page loading is, which a redirect changes, under
	// mu until done.
	url string
	// downloading is set once its document's response became a download.
	downloading bool
	res         *resources
	done        chan loaded
	mu          sync.Mutex
	// gone is set once the load is no longer wanted; shown once its page
	// is the browser's, before which navigations its scripts ask for wait
	// in navs, and the URL they give it without loading another document
	// in at.
	gone, shown bool
	navs        []navigation
	at          string
	// pushed is set if the URL in at is a new entry of the session
	// history, after which none are left forward.
	pushed bool
	// before is the session history before the navigation, which it goes
	// back to if the page is not shown.
	before history
	// reply is the server's answer for the document, and failed why it
	// came with none, both set before done; err is why the page was not
	// shown, rt its runtime once it is.
	reply  Reply
	failed error
	err    error
	rt     *js.Runtime
}

type loaded struct {
	rt  *js.Runtime
	err error
}

// posted is what a form that posts sends: its body, of content type typ.
type posted struct {
	typ  string
	body []byte
}

// navigation is where the user, or a page's link, script or form, sends
// the browser: a page asked for while the user had activated the page that
// asks for it, if user; how it takes its place in the session history,
// the entry it loads as, whose key and id it keeps if it has them, and the
// one it came from.
type navigation struct {
	url         string
	post        *posted
	user        bool
	how         js.Handling
	entry, came js.Entry
	// steps are the entries of the document a traversal loads again,
	// which it takes back, the entry it loads as being the one at stepAt.
	steps  []js.Entry
	stepAt int
	// policy is the referrer policy the request for the page has, ""
	// for the default.
	policy string
	// crashed is what the page at url crashed with, if it did, which the
	// navigation shows in its place.
	crashed error
}

// start goes where to says, for the page at from if not empty, in the
// background; poll hands the page over.
func (b *Tab) start(to navigation, from string) {
	u := to.url
	// A navigation the user starts, but for the browser's reload, lets a
	// PaymentRequest show once more without their activation, as
	// PaymentRequestWebContentsManager has it.
	if to.user && (to.how != js.Reload || from != "") && b.tab != nil {
		b.tab.UserNavigated()
	}
	if l := b.loading; l != nil {
		l.mu.Lock()
		l.gone = true
		l.mu.Unlock()
	}
	began := mono.Now()
	// forced is set while a page a traversal of the session history loads
	// has not fired load, during which what it and its frames ask for
	// comes from the cache whether fresh or not, as in Chrome.
	var forced atomic.Bool
	forced.Store(to.how == js.Traverse)
	// sheetPolicies are the referrer policies the style sheets fetched
	// have from their Referrer-Policy headers, by URL, which what each
	// asks for goes by, as Blink's CSSStyleSheetResource has it.
	var sheetPolicies sync.Map
	// A page loading in the scope of a service worker is its client: what
	// it fetches, its document first, the worker answers if it will.
	var swc *js.ServiceWorkerClient
	if to.crashed == nil && b.origins != nil {
		swc = b.origins.ServiceWorkerClient(u)
	}
	// res are the page's resources, which keep the response of what a
	// preload fetches as fetch for the fetch that takes it.
	var res *resources
	sub := func(s string, kind page.Kind, a asker, turn func()) ([]byte, page.Timing, error) {
		r := &Request{URL: s, Kind: kind &^ page.KindPolicy, Referrer: u, ReferrerPolicy: kind.Policy(), Timing: new(page.Timing), turn: turn}
		if swc != nil && a.url == "" && r.Kind != page.KindDocument {
			// A worker answers as long as it takes.
			if turn != nil {
				turn()
			}
			sw := &js.Request{Method: http.MethodGet, URL: s, Dest: dest(r), Mode: mode(r), Credentials: "include", Referrer: cmp.Or(a.ref, u), ReferrerPolicy: r.ReferrerPolicy}
			if sw.Dest == "empty" {
				sw.Dest = ""
			}
			if sw.Mode == "cors" {
				sw.Credentials = "same-origin"
			}
			if resp, ok, err := swc.Fetch(sw); ok {
				if err == nil && resp.Status >= 400 && res.console != nil {
					res.console("error", js.FailedStatus(resp.Status, resp.StatusText))
				}
				if err == nil && resp.Status/100 != 2 {
					err = fmt.Errorf("%s: %d %s", s, resp.Status, resp.StatusText)
				} else if ct := resp.Header.Get("Content-Type"); err == nil && !js.ModuleMIME(r.Kind, ct) {
					err = fmt.Errorf("%s: a module of MIME type %q", s, ct)
				}
				if err != nil {
					return nil, *r.Timing, err
				}
				if r.Kind.Base() == page.KindOther {
					res.preload(a, s, kind, &js.Response{Type: resp.Type, Status: resp.Status, StatusText: resp.StatusText, Header: resp.Header, URL: resp.URL})
				}
				return resp.Body, *r.Timing, nil
			}
		}
		if forced.Load() {
			r.Cache = "force-cache"
		}
		if a.url != "" {
			r.Referrer, r.Isolation = a.url, a.iso
		}
		if a.ref != "" {
			r.Referrer = a.ref
			if p, ok := sheetPolicies.Load(a.ref); ok && r.ReferrerPolicy == "" {
				r.ReferrerPolicy = p.(string)
			}
		}
		if r.Kind == page.KindDocument {
			r.Dest = "iframe"
		}
		body, err := b.gate.fetch(r)
		r.Timing.Opaque = r.cors.typ() == "opaque"
		r.Timing.NoStore = r.got != nil && hasToken(r.got.Header.Values("Cache-Control"), "no-store")
		if r.Kind.Base() == page.KindOther && err == nil && r.got != nil {
			resp := &js.Response{Type: r.cors.typ(), Header: http.Header{}}
			if resp.Type != "opaque" {
				g := r.got
				resp.Status, resp.StatusText, resp.Header, resp.URL = g.Status, g.StatusText, corsFiltered(g.Header, resp.Type, r.cors), g.URL
			}
			res.preload(a, s, kind, resp)
		}
		if r.Kind.Base() == page.KindStyle && r.got != nil {
			if p := page.HeaderReferrerPolicy(r.got.Header.Values("Referrer-Policy")); p != "" {
				sheetPolicies.Store(strings.Clone(s), p)
			}
		}
		return body, *r.Timing, err
	}
	// rt is the page's runtime once it is parsed, whose user activation
	// the navigations it asks for carry.
	var rt *js.Runtime
	l := &loading{url: u, res: newResources(sub, b.opt.Console), done: make(chan loaded, 1), before: b.before}
	res = l.res
	b.loading = l
	vh := b.viewHeight()
	popt := page.Options{Width: b.w, Height: vh, MinHeight: vh, Scrolled: true, BaseURL: u, Resources: l.res.get, Referred: l.res.referred(asker{}), Timing: l.res.timing(asker{}),
		MaxMemory: b.opt.MaxMemory, CJKFonts: b.opt.CJKFonts, EmojiFont: b.opt.EmojiFont, Dark: b.opt.Dark, HWVideo: b.opt.HWVideo, MuteAudio: b.opt.MuteAudio, Screen: b.screen(), OpenFile: page.OpenFile,
		PDF: b.opt.PDF}
	send := func(to navigation) {
		to.user = rt != nil && rt.Page().UserActive()
		if to.policy == "" && rt != nil {
			to.policy = rt.Page().ReferrerPolicy()
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.shown {
			b.later(func() { b.visitFrom(to, u) })
		} else {
			l.navs = append(l.navs, to)
		}
	}
	// shown runs fn on the browser's side once the page is shown, dropping
	// it if the page is not shown by then, else calls early.
	shown := func(fn func(), early func()) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !l.shown {
			early()
			return
		}
		b.later(func() {
			if b.rt == rt {
				fn()
			}
		})
	}
	opt := js.Options{Console: b.opt.Console, Error: b.scriptError(), Dialog: b.opt.Dialog, Print: b.opt.Print, PrintPDF: b.printPDF(), Origins: b.origins, Tab: b.tab, Cookies: b.cookies, Clipboard: b.opt.Clipboard, Permissions: b.opt.Permissions, SecureOrigins: b.opt.SecureOrigins, UserAgent: b.opt.UserAgent, Languages: b.opt.Languages, Timeout: max(b.opt.ScriptTimeout, 0), Clock: true,
		InitScripts:   slices.Clip(b.opt.InitScripts),
		Bindings:      b.opt.Bindings,
		Workers:       b.opt.Workers,
		ServiceWorker: swc,
		Fetch:         func(req *js.Request) (*js.Response, error) { return b.scriptFetch(req, u) },
		Loaded:        func() { forced.Store(false) },
		Wake: func() {
			select {
			case b.wake <- struct{}{}:
			default:
			}
		},
		FrameResources: func(at string, iso js.Isolation) func(string, page.Kind) ([]byte, error) {
			return l.res.loader(asker{url: at, iso: iso})
		},
		FrameReferred: func(at string, iso js.Isolation) func(string, page.Kind, string) ([]byte, error) {
			return l.res.referred(asker{url: at, iso: iso})
		},
		FrameTiming: func(at string, iso js.Isolation) func(string, page.Kind) (page.Timing, bool) {
			return l.res.timing(asker{url: at, iso: iso})
		},
		Preloaded: l.res.preloaded(asker{}),
		FramePreloaded: func(at string, iso js.Isolation) func(string, page.Kind) (*js.Response, bool) {
			return l.res.preloaded(asker{url: at, iso: iso})
		},
		Modules:  &l.res.modules,
		Scripts:  &l.res.scripts,
		Navigate: func(to string, how js.Handling, policy string) { send(navigation{url: to, how: how, policy: policy}) },
		Post:     func(to, typ string, body []byte) { send(navigation{url: to, post: &posted{typ, body}}) },
		Download: func(d js.Download) { b.download(d, u) },
		URLChanged: func(to string, push bool) {
			shown(func() {
				b.url = to
				if push {
					b.forward = b.forward[:0]
				}
				b.location()
			}, func() { l.at, l.pushed = to, l.pushed || push })
		},
		Traverse: func(delta int) { shown(func() { b.traverse(delta); b.location() }, func() {}) },
		Fullscreen: func(on bool) {
			if rt != nil && b.rt == rt {
				b.setFullscreen(on)
			}
		},
		Pick: b.fsPick}
	if nf := b.notifier(); nf != nil {
		opt.Notify, opt.NotifyPermission, opt.NotifyPersistent = b.notify(nf), b.notifyPermission(nf), b.notifyPersistent(nf)
	}
	opt.OpenWindow = b.opt.openWindow
	mocked := b.opt.socketsRouted != nil && b.opt.socketsRouted()
	opt.Socket = func(ctx context.Context, req *js.SocketRequest) (js.Socket, error) {
		if own := b.opt.Socket; own != nil {
			if s, err := own(ctx, req); !errors.Is(err, ErrNetwork) {
				return s, err
			}
		}
		return b.gate.socket(ctx, req, mocked)
	}
	opt.Stream = func(ctx context.Context, req *js.Request) (*js.Stream, error) {
		return b.gate.stream(ctx, scriptRequest(req, u))
	}
	if b.opt.clock != nil {
		opt.Time, opt.Paused = b.opt.clock()
	}
	after := slices.Clone(b.forward)
	slices.Reverse(after)
	// Going back or forward to an entry of the session history, or the
	// user's reload of it, keeps the referrer it had; a page that reloads
	// itself is the referrer, as in Chrome; another navigation makes its
	// entry with that of the page at from, which made it.
	switch {
	case to.how == js.Traverse || to.how == js.Reload && from == "":
		from = to.entry.Referrer
	case to.how == js.Reload:
		to.entry.Referrer = from
	default:
		to.entry.Initiator, to.entry.Referrer = "", from
		if from != "" {
			to.entry.Initiator = initiatorOf(from)
		}
	}
	// What a form posts is kept for its entry, under an identifier of its
	// own, as Chrome's upload identifier.
	if to.post != nil && to.entry.Post == 0 {
		to.entry.Post = b.tab.Post(to.post.typ, to.post.body)
	}
	opt.History = js.History{Before: slices.Clone(b.back), After: after, Entry: to.entry, From: to.came, How: to.how, Steps: to.steps, StepAt: to.stepAt}
	asked, aerr := url.Parse(u)
	if aerr == nil {
		opt.Referrer = js.Referrer(from, asked, to.policy)
	}
	panics.Go(func() {
		var err error
		if perr := panics.Try(func() error {
			src := b.crashPage(to.crashed, &opt)
			if to.crashed == nil {
				var at string
				src, at = b.fetchDocument(to, u, from, began, l, &opt, swc)
				if r := (*refusal)(nil); errors.As(l.failed, &r) {
					err = r
					return nil
				}
				if l.downloading {
					err = ErrDownloadStarting
					return nil
				}
				if l.failed == nil && isDownload(l.reply.Header, src) {
					b.downloaded(at, l.reply.Header, "", io.NopCloser(bytes.NewReader(src)), nil)
					err = ErrDownloadStarting
					return nil
				}
				if l.failed == nil && page.IsPDF(l.reply.Header.Get("Content-Type"), src) {
					popt.PDFFile, src = src, page.PDFDocument(false)
				}
				if at != u {
					u, popt.BaseURL = at, at
					l.mu.Lock()
					l.url = at
					l.mu.Unlock()
				}
				// The page saying why it failed is at Chrome's error page,
				// its entry at the URL that failed.
				if l.failed != nil {
					popt.BaseURL = js.ErrorPageURL
				}
				if v, err := url.Parse(at); err == nil && aerr == nil {
					opt.Referrer = js.DocumentReferrer(from, asked, v, to.policy, l.reply.Referrer)
				}
				popt.ReferrerPolicy = page.HeaderReferrerPolicy(l.reply.Header.Values("Referrer-Policy"))
				popt.ReferrerPolicyError = page.HeaderReferrerPolicyError(l.reply.Header.Values("Referrer-Policy"))
			}
			rt, err = js.Parse(src, popt, opt)
			return nil
		}); perr != nil {
			err = nil
			// A page that crashes as it loads shows that it did.
			opt.Refresh, popt.ReferrerPolicyError = "", ""
			rt, err = js.Parse(b.crashPage(perr, &opt), popt, opt)
		}
		if pk := b.picker(); err == nil && (pk != nil || b.opt.chooser != nil) {
			rt.Page().OnPickFiles(func(in page.Node, accept string, multiple bool) bool {
				if b.opt.chooser != nil && b.opt.chooser(rt, in, multiple) {
					return false
				}
				if pk == nil {
					// No one is there to pick: the picker closes at once, as
					// headless Chrome's does.
					in.SetFiles(nil, true)
					return false
				}
				b.pickFiles(pk, rt, in, accept, multiple, in.HasAttr("webkitdirectory"))
				return true
			})
		}
		l.mu.Lock()
		gone := l.gone
		l.mu.Unlock()
		if gone && rt != nil {
			rt.Close()
			return
		}
		l.done <- loaded{rt, err}
	}, func(err error) { l.done <- loaded{nil, err} })
}

// fetchDocument fetches the document of navigation to, at u, for the page
// at from, which began then, preloading what it names into res: the page
// that says why it cannot be loaded if it cannot. It gives the URL it came
// from, and sets its navigation timing and its refresh in opt.
func (b *Tab) fetchDocument(to navigation, u, from string, began time.Time, l *loading, opt *js.Options, swc *js.ServiceWorkerClient) ([]byte, string) {
	req := &Request{URL: u, Kind: page.KindDocument, Referrer: from, ReferrerPolicy: to.policy, User: to.user}
	// A traversal loads the document from the cache whether fresh or not,
	// a reload has it validated, as in Chrome.
	switch to.how {
	case js.Traverse:
		req.Cache, req.entry, req.entryFrom = "force-cache", true, to.entry.Initiator
	case js.Reload:
		req.Cache, req.entry, req.entryFrom = "no-cache", true, to.entry.Initiator
	}
	if post := to.post; post != nil {
		req.Method, req.Body, req.Header = http.MethodPost, post.body, http.Header{"Content-Type": {post.typ}}
		req.upload = to.entry.Post
		// A post asks the server again, but going back to it, which only
		// the cache answers, as Chrome's LOAD_ONLY_FROM_CACHE has it.
		if to.how != js.Traverse {
			req.Cache = "no-cache"
		}
	}
	if swc != nil {
		sw := &js.Request{Method: cmp.Or(req.Method, http.MethodGet), URL: u, Header: req.Header, Body: req.Body, Mode: "navigate", Dest: "document",
			Credentials: "include", Referrer: from, ReferrerPolicy: to.policy, Cache: req.Cache}
		if resp, ok, err := swc.Fetch(sw); ok {
			l.failed = err
			if err != nil {
				return js.ErrorPage(u, err), u
			}
			l.reply = Reply{Status: resp.Status, StatusText: resp.StatusText, Header: resp.Header, URL: u}
			opt.Refresh = resp.Header.Get("Refresh")
			return resp.Body, u
		}
	}
	var rep Reply
	req.Reply, req.Timing = &rep, &page.Timing{Start: began}
	// A response whose headers make it a download is one as they come,
	// or one of no Content-Type once its first bytes sniff as a type Chrome
	// does not show.
	req.handOff = func(got Reply, head []byte) func(io.ReadCloser) {
		if got.Header.Get("Content-Type") == "" && head == nil || !isDownload(got.Header, head) {
			return nil
		}
		return func(body io.ReadCloser) {
			l.downloading = true
			b.downloaded(got.URL, got.Header, "", body, func() { body.Close() })
		}
	}
	src, err := b.gate.fetch(req)
	l.reply, l.failed = rep, err
	if err != nil {
		return js.ErrorPage(u, err), u
	}
	// A redirected document is at the URL it came from, which keeps the
	// fragment asked for if it has none of its own, as in Chrome.
	u = landed(u, rep.URL)
	if !page.IsPDF(rep.Header.Get("Content-Type"), src) {
		preload(src, u, page.HeaderReferrerPolicy(rep.Header.Values("Referrer-Policy")), l.res)
	}
	if !req.Timing.FetchStart.IsZero() {
		opt.Navigation = req.Timing
	}
	opt.Refresh = rep.Header.Get("Refresh")
	return src, u
}

// download downloads what a link of the page at from with a download
// attribute leads to, in the background unless the page has it.
func (b *Tab) download(d js.Download, from string) {
	if b.opt.download == nil {
		return
	}
	if d.Local {
		b.downloaded(d.URL, http.Header{"Content-Type": {d.Type}}, d.Name, io.NopCloser(bytes.NewReader(d.Body)), nil)
		return
	}
	panics.Go(func() {
		var rep Reply
		r := &Request{URL: d.URL, Kind: page.KindOther, Referrer: from, ReferrerPolicy: d.Policy, User: true, Reply: &rep, download: true}
		if !strings.HasPrefix(d.URL, "http:") && !strings.HasPrefix(d.URL, "https:") {
			if body, err := b.gate.fetch(r); err == nil {
				b.downloaded(cmp.Or(rep.URL, d.URL), rep.Header, d.Name, io.NopCloser(bytes.NewReader(body)), nil)
			}
			return
		}
		// The download goes on as it comes, until stopped.
		ctx, stop := context.WithCancel(context.Background())
		s, err := b.gate.stream(ctx, r)
		if err != nil {
			stop()
			return
		}
		b.downloaded(cmp.Or(s.URL, d.URL), s.Header, d.Name, &stopping{ReadCloser: s.Body, stop: stop}, stop)
	}, func(error) {})
}

// stopping is a body whose stop is called as it is closed.
type stopping struct {
	io.ReadCloser
	stop func()
}

func (s *stopping) Close() error {
	err := s.ReadCloser.Close()
	s.stop()
	return err
}

// downloaded hands body, the file at u answered with header h, as it
// comes, to Options.download, with the name Chrome suggests for it, a
// link's download attribute naming it suggested, and stop, which stops
// it if set.
func (b *Tab) downloaded(u string, h http.Header, suggested string, body io.ReadCloser, stop func()) {
	if b.opt.download == nil {
		body.Close()
		return
	}
	typ := h.Get("Content-Type")
	if typ == "" {
		// The type is sniffed from the first bytes, as many as there are.
		br := bufio.NewReaderSize(body, 512)
		head, _ := br.Peek(512)
		typ = http.DetectContentType(head)
		body = struct {
			io.Reader
			io.Closer
		}{br, body}
	}
	b.opt.download(u, downloadName(h.Get("Content-Disposition"), suggested, u, typ), body, stop)
}

// poll shows the page loading in the background if it is ready, and the
// resources of the page shown that arrived. It reports whether it showed
// a page, which the browser paints before its scripts run again.
func (b *Tab) poll() bool {
	if l := b.loading; l != nil {
		select {
		case d := <-l.done:
			b.loading = nil
			b.commit(l, d)
			return d.err == nil
		default:
		}
	}
	if r := b.res; r != nil {
		select {
		case <-r.arrived:
			b.rt.Page().Refresh()
			b.rt.ResourcesArrived()
		default:
		}
	}
	return false
}

// commit makes the page l loaded the one shown.
func (b *Tab) commit(l *loading, d loaded) {
	if f := b.committed; f != nil {
		b.committed = nil
		defer f()
	}
	if d.err != nil {
		l.err = d.err
		b.back, b.forward = l.before.back, l.before.forward
		b.location()
		// A navigation that became a download leaves the page as it was.
		if !errors.Is(d.err, ErrDownloadStarting) {
			b.logError(d.err)
		}
		return
	}
	l.rt = d.rt
	if b.rt != nil {
		b.rt.Unload()
		b.rt.Close()
	}
	b.rt, b.res, b.url, b.scroll, b.shown, b.title, b.parsed = d.rt, l.res, l.url, 0, false, "", true
	b.showing()
	b.errorPage = l.failed != nil
	b.tab.Show(b.rt)
	b.setFullscreen(false)
	b.rt.Page().SetViewport(b.w, b.viewHeight())
	b.rt.Page().SetScreen(b.screen())
	b.rt.SetHidden(b.hidden)
	b.syncFocus()
	l.res.show()
	l.mu.Lock()
	l.shown = true
	navs := l.navs
	if l.at != "" {
		b.url = l.at
	}
	if l.pushed {
		b.forward = b.forward[:0]
	}
	l.mu.Unlock()
	for _, to := range navs {
		b.later(func() { b.visitFrom(to, l.url) })
	}
	b.location()
	if i := strings.IndexByte(l.url, '#'); i >= 0 && i+1 < len(l.url) {
		b.rt.Frame()
		b.toFragment(l.url[i+1:])
	}
}

// shownURL is the URL of the document the tab shows: its entry's, but for
// the page saying why that failed to load, at Chrome's error page.
func (b *Tab) shownURL() string {
	if b.errorPage {
		return js.ErrorPageURL
	}
	return b.url
}

// runLoad runs the scripts of the page shown that wait for its parser, and
// fires its load events, if they have not run, reporting whether they had
// not.
func (b *Tab) runLoad() bool {
	if !b.parsed {
		return false
	}
	b.parsed = false
	if b.opt.Parsed != nil {
		b.opt.Parsed(b.rt.Page())
	}
	if err := b.rt.Load(); err != nil {
		b.logError(err)
	}
	return true
}

// scriptFetch answers the requests of the scripts of the page at from,
// with the status and headers the server answers with.
func (b *Tab) scriptFetch(req *js.Request, from string) (*js.Response, error) {
	var rep Reply
	r := scriptRequest(req, from)
	r.Reply, r.Timing = &rep, new(page.Timing)
	body, err := b.gate.fetch(r)
	if err != nil {
		if !r.Timing.Start.IsZero() && !req.Document {
			err = &js.FailedFetch{Err: err, Timing: *r.Timing}
		}
		return nil, err
	}
	if req.Document && isDownload(rep.Header, body) {
		if req.NoDownload {
			return nil, js.ErrDownloadBlocked
		}
		b.downloaded(cmp.Or(rep.URL, req.URL), rep.Header, "", io.NopCloser(bytes.NewReader(body)), nil)
		return nil, js.ErrDownloaded
	}
	typ := r.cors.typ()
	if typ == "opaque" {
		// A media element plays what the page may not read.
		if req.Dest != "audio" && req.Dest != "video" {
			body = nil
		}
		return &js.Response{Type: typ, Header: http.Header{}, Body: body, Timing: *r.Timing}, nil
	}
	return &js.Response{Type: typ, Status: rep.Status, StatusText: rep.StatusText, Header: corsFiltered(rep.Header, typ, r.cors), Body: body, URL: rep.URL, Timing: *r.Timing,
		Referrer: rep.Referrer}, nil
}

// scriptRequest is the request req, of a script of the page at from.
func scriptRequest(req *js.Request, from string) *Request {
	h := http.Header{}
	for k, vs := range req.Header {
		if k = http.CanonicalHeaderKey(k); !forbiddenHeader(k) {
			h[k] = append(h[k], vs...)
		}
	}
	// A request in no-cors mode sends only the headers a form could.
	if req.Mode == "no-cors" {
		for k, vs := range h {
			switch name := strings.ToLower(k); name {
			case "accept", "accept-language", "content-language", "content-type":
				if safelistedHeader(name, strings.Join(vs, ", ")) {
					continue
				}
			}
			delete(h, k)
		}
	}
	if req.Range != "" && (req.Dest == "audio" || req.Dest == "video") {
		// ResourceMultiBufferDataProvider::Start asks for a range of bytes
		// that no content coding changes.
		h.Set("Range", req.Range)
		h.Set("Accept-Encoding", "identity;q=1, *;q=0")
	}
	kind := page.KindOther
	switch {
	case req.Document:
		kind = page.KindDocument
	case req.Dest == "style" && req.Mode == "cors":
		kind = page.KindCSSModule
	case req.Dest == "style":
		kind = page.KindStyle
	case req.Dest == "json":
		kind = page.KindJSONModule
	case req.Dest == "script" && req.Mode == "cors":
		kind = page.KindModule
	case req.Dest == "script":
		kind = page.KindScript
	}
	switch {
	case req.User:
		from = ""
	case req.Referrer != "":
		from = req.Referrer
	}
	return &Request{URL: req.URL, Kind: kind, Dest: req.Dest, Mode: req.Mode, Referrer: from, ReferrerPolicy: req.ReferrerPolicy, Header: h, Method: req.Method, Body: req.Body,
		Credentials: req.Credentials, Isolation: req.Isolation, Cache: req.Cache, User: req.User, script: true, initiator: req.Initiator, upload: req.Upload}
}

// forbiddenHeader reports whether the Fetch standard keeps scripts from
// setting header k, canonical.
func forbiddenHeader(k string) bool {
	switch k {
	case "Accept-Charset", "Accept-Encoding", "Access-Control-Request-Headers", "Access-Control-Request-Method",
		"Connection", "Content-Length", "Cookie", "Cookie2", "Date", "Dnt", "Expect", "Host", "Keep-Alive",
		"Origin", "Referer", "Set-Cookie", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "User-Agent", "Via":
		return true
	}
	return strings.HasPrefix(k, "Proxy-") || strings.HasPrefix(k, "Sec-")
}

// landed is the URL a document asked for at u came from, at the end of
// redirects: to, with u's fragment when it has none, or u if to is empty
// or u less its fragment.
func landed(u, to string) string {
	if to == "" {
		return u
	}
	base, frag, _ := strings.Cut(u, "#")
	if to == base {
		return u
	}
	if frag != "" && !strings.Contains(to, "#") {
		return to + "#" + frag
	}
	return to
}
