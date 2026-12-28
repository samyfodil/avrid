package browser

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/websocket"
)

// The gate is the one place every request of the browser's pages passes:
// their documents, subresources, fetches, streams and WebSockets, and each
// redirect they follow. It holds the file: rule, counts the requests in
// flight, and fails a request whose fetch or decoding panics rather than
// let the panic end the process.
type gate struct {
	opt *Options
	// net is the network, and own the Fetch Options gave, if it did,
	// which leaves to the network the requests it returns ErrNetwork for.
	net *network
	own func(*Request) ([]byte, error)

	mu       sync.Mutex
	inFlight int
	// quiet is when the last request in flight ended.
	quiet time.Time
	// preflights are the answers to CORS preflights the gate keeps.
	preflights *preflights
}

// newGate is the gate of a browser with options opt, whose requests go
// over net, nil if Options.Fetch answers them.
func newGate(opt *Options, net *network) *gate {
	g := &gate{opt: opt, net: net, quiet: time.Now(), preflights: opt.preflights}
	if g.preflights == nil {
		g.preflights = &preflights{}
	}
	if net != nil {
		net.allow, net.hopped = g.allow, g.hopped
	}
	return g
}

// allow reports why request r may not go to u, which it asks for or a
// redirect sends it to, or nil if it may. A page loads file: URLs only if
// it is at one itself, and scripts fetch none, as CORS, which Chrome holds
// them to, takes only web schemes; Options.Files changes that. A redirect
// of the document of a navigation goes where Options.Navigation lets it.
func (g *gate) allow(r *Request, u string) error {
	if u != r.URL && r.Kind == page.KindDocument && r.Dest == "" && g.opt.Navigation != nil {
		if err := g.opt.Navigation(Navigation{URL: u, From: r.Referrer, Redirect: true}); err != nil {
			return &refusal{err}
		}
	}
	if !strings.HasPrefix(strings.ToLower(u), "file:") {
		return nil
	}
	if !g.opt.localAllowed(u, r.Referrer) || r.script && r.Kind != page.KindDocument && g.opt.Files != FilesAll {
		return errLocal(u)
	}
	return nil
}

// fetch loads what r asks for, or what the page's routes answer it with,
// and tells those watching the page's requests how it goes.
func (g *gate) fetch(r *Request) (body []byte, err error) {
	if r.URL == "about:blank" {
		return nil, nil
	}
	if err := g.allow(r, r.URL); err != nil {
		return nil, err
	}
	// A request in same-origin mode to another origin is not made.
	if err := g.corsBegin(r); err != nil {
		return nil, err
	}
	defer g.begin()()
	// A request that fails before it has a response still has a resource
	// timing entry, of status 0, as in Chrome.
	began := mono.Now()
	defer func() {
		if err != nil && r.Timing != nil && r.Timing.Start.IsZero() {
			*r.Timing = page.Timing{Start: began, FetchStart: began, End: mono.Now()}
		}
	}()
	defer panics.Catch(&err)
	if r.got == nil {
		r.got = new(Reply)
	}
	// Playwright aborts what it hides while routes are set, as its
	// FrameManager.requestStarted does.
	if r.hidden() && g.opt.routed != nil && g.opt.routed() {
		return nil, &NetError{Code: "ERR_ABORTED"}
	}
	// A preflight goes before the routes see the request.
	if err := g.preflight(r); err != nil {
		g.tell(netEvent{kind: netRequest, req: r})
		g.tell(netEvent{kind: netFailed, req: r, err: err})
		return nil, err
	}
	// The request is told of before the routes see it, as Chrome's
	// requestWillBeSent comes before its Fetch.requestPaused.
	g.tell(netEvent{kind: netRequest, req: r})
	if r.turn != nil {
		r.turn()
	}
	var stale atomic.Bool
	r.stale = func() { stale.Store(true) }
	defer func() {
		if stale.Load() {
			g.revalidate(r)
		}
	}()
	a := g.intercept(r)
	body, err = g.answer(r, a)
	if err == nil || r.got.Status != 0 {
		if cerr := g.corsResponse(r, *r.got); cerr != nil {
			g.tell(netEvent{kind: netFailed, req: r.last(), err: cerr})
			return nil, cerr
		}
	}
	// A response with an error status, or of a type the request cannot
	// take, still finished, as in Chrome.
	switch last := r.last(); {
	case err == nil:
		g.responded(last, *r.got, body, true)
	case errors.Is(err, errHandedOff):
		g.responded(last, *r.got, nil, false)
		g.tell(netEvent{kind: netFailed, req: last, err: err})
	case r.got.Status != 0:
		g.responded(last, *r.got, nil, true)
	default:
		g.tell(netEvent{kind: netFailed, req: last, err: err})
	}
	// A shared worker's script fails in the worker's console, not the page's.
	if !r.download && r.Dest != "sharedworker" && g.logFailed(r.got.Status, r.got.StatusText, err) && err != nil {
		err = &js.Logged{Err: err}
	}
	return body, err
}

// logFailed logs what Chrome's console shows for a request answered with
// status and text, 0 if none, or that the network failed with err: as
// Blink's FrameConsole::ReportResourceResponseReceived does for a status
// of 400 or more, and FrameConsole::DidFailLoading for a failure that is
// not a cancellation, and a module script's of a MIME type it does not
// take as ModuleScriptFetcher::WasModuleLoadSuccessful does. A request
// CORS blocked is logged where it is.
// It reports whether it logged.
func (g *gate) logFailed(status int, text string, err error) bool {
	if g.opt.Console == nil {
		return false
	}
	var ne *NetError
	var me *js.ModuleMIMEError
	switch {
	case errors.As(err, &me) && status < 400:
		g.opt.Console("error", me.Message())
	case status >= 400:
		g.opt.Console("error", js.FailedStatus(status, cmp.Or(text, http.StatusText(status))))
	case status == 0 && errors.As(err, &ne) && ne.Code != "ERR_ABORTED":
		g.opt.Console("error", "Failed to load resource: "+ne.Error())
	default:
		return false
	}
	return true
}

// intercept gives r the page's extra headers and is how its routes
// answer it, nil if none does.
func (g *gate) intercept(r *Request) *routeAnswer {
	if g.opt.intercept == nil {
		return nil
	}
	return g.opt.intercept(r, g)
}

// direct sends r as Route.Fetch does, past the routes and CORS, with the
// cookies of the context and out of the sight of the page's watchers, and
// is its response, whatever its status.
func (g *gate) direct(r *Request) (*Response, error) {
	if err := g.allow(r, r.URL); err != nil {
		return nil, err
	}
	var rep Reply
	c := *r
	c.Reply, c.got, c.Timing, c.from, c.hop, c.orig, c.cors = &rep, nil, nil, nil, nil, nil, nil
	c.Credentials, c.direct = "include", true
	body, err := g.opt.Fetch(&c)
	if err != nil {
		return nil, netError(err)
	}
	res := &Response{URL: rep.URL, Status: rep.Status, StatusText: rep.StatusText, Header: rep.Header.Clone(), Body: body}
	if res.URL == "" {
		res.URL = r.URL
	}
	if res.Status == 0 {
		res.Status = http.StatusOK
	}
	if res.StatusText == "" {
		res.StatusText = http.StatusText(res.Status)
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	return res, nil
}

// answer fetches r as a says: as it is, if a is nil.
func (g *gate) answer(r *Request, a *routeAnswer) ([]byte, error) {
	if a == nil {
		return g.opt.Fetch(r)
	}
	switch a.kind {
	case routeAbort:
		return nil, a.err
	case routeFulfill:
		rep := fulfilled(r, a.ful)
		corsFulfilled(r, &rep)
		if to := redirectTo(r.URL, rep.Status, rep.Header); to != "" {
			return g.redirect(r, rep, to)
		}
		return answered(r, rep, a.ful.Body)
	}
	c := changed(r, a.over)
	if c != r {
		c.orig = r
	}
	body, err := g.opt.Fetch(c)
	// A route that changes the URL does so out of the page's sight.
	if c.URL != r.URL && r.hop == nil {
		for _, rep := range []*Reply{r.Reply, r.got} {
			if rep != nil && rep.URL == c.URL {
				rep.URL = r.URL
			}
		}
	}
	return body, err
}

// revalidate revalidates in the background the response the HTTP cache
// answered r with, stale while it may be, as Blink's
// ResourceFetcher::RevalidateStaleResource does: a request of the page's of
// its own, told of after r is done.
func (g *gate) revalidate(r *Request) {
	c := *r
	c.Reply, c.got, c.Timing, c.from, c.hop, c.orig, c.cors = nil, nil, nil, nil, nil, nil, nil
	c.turn, c.handOff, c.stale, c.revalidating = nil, nil, nil, true
	panics.Go(func() { g.fetch(&c) }, func(error) {})
}

// redirect follows the redirect to `to` that rep, a route's, answers r
// with, as a server's is followed, unrouted.
func (g *gate) redirect(r *Request, rep Reply, to string) ([]byte, error) {
	if err := g.allow(r, to); err != nil {
		return nil, err
	}
	if err := g.corsRedirect(r, rep.Status, rep.Header, to, nil); err != nil {
		return nil, err
	}
	cur := r.last()
	g.responded(cur, rep, nil, true)
	n := hop(cur, to, rep.Status)
	r.hop = n
	g.tell(netEvent{kind: netRequest, req: n})
	c := *r
	c.URL, c.Method, c.Body, c.orig, c.hop = to, n.Method, n.Body, r, nil
	return g.opt.Fetch(&c)
}

// hopped tells the page's watchers of a redirect the network follows for
// r, the response that sends it and the request it makes, once CORS lets
// it make it.
func (g *gate) hopped(r *Request, resp *http.Response, next *http.Request) error {
	if err := g.corsRedirect(r, resp.StatusCode, resp.Header, next.URL.String(), next.Header); err != nil {
		return err
	}
	base := r.self()
	cur := base.last()
	g.responded(cur, Reply{Status: resp.StatusCode, StatusText: statusText(resp), Header: resp.Header, URL: cur.URL}, nil, true)
	n := hop(cur, next.URL.String(), resp.StatusCode)
	n.Method = next.Method
	base.hop = n
	g.tell(netEvent{kind: netRequest, req: n})
	return nil
}

// hop is the request a redirect of r with status to `to` makes: a GET,
// with no body, for a 303, or a 301 or 302 of a POST.
func hop(r *Request, to string, status int) *Request {
	n := *r
	n.URL, n.from, n.hop, n.orig, n.got = to, r, nil, nil, nil
	if m := redirectMethod(requestMethod(r), status); m != requestMethod(r) {
		n.Method, n.Body = m, nil
	}
	return &n
}

// watching reports whether anything watches the page's requests.
func (g *gate) watching() bool { return g.opt.observe != nil && g.opt.watched() }

// tell has those watching the page's requests told of e.
func (g *gate) tell(e netEvent) {
	if g.watching() && (e.req == nil || !e.req.hidden()) {
		g.opt.observe(e)
	}
}

// responded tells of the response rep, with body, that r got, and if
// done, of r finishing.
func (g *gate) responded(r *Request, rep Reply, body []byte, done bool) {
	if !g.watching() || r.hidden() {
		return
	}
	status := rep.Status
	if status == 0 {
		status = http.StatusOK
	}
	text := rep.StatusText
	if text == "" {
		text = http.StatusText(status)
	}
	g.opt.observe(netEvent{kind: netResponse, req: r, res: &Response{URL: r.URL, Status: status, StatusText: text, Header: rep.Header.Clone(),
		Request: r, Body: slices.Clone(body)}})
	if done {
		g.opt.observe(netEvent{kind: netFinished, req: r})
	}
}

// stream sends r, a script's, and is its response, read as it comes, until
// ctx is done. It is in flight until its body is closed.
func (g *gate) stream(ctx context.Context, r *Request) (s *js.Stream, err error) {
	if err := g.allow(r, r.URL); err != nil {
		return nil, err
	}
	if g.own != nil {
		if s, err := g.ownStream(r); !errors.Is(err, ErrNetwork) {
			return s, err
		}
	}
	// A link's download is the download manager's, which no route sees
	// and no event tells of, as in Chrome.
	tell := func(e netEvent) {
		if !r.download {
			g.tell(e)
		}
	}
	if !r.download && r.Dest != "audio" && r.Dest != "video" {
		r.initiator = "eventsource"
	} else if !r.download && r.Timing == nil {
		r.Timing = new(page.Timing)
	}
	if err := g.corsBegin(r); err != nil {
		return nil, err
	}
	end := g.begin()
	tell(netEvent{kind: netRequest, req: r})
	// A media request that fails still has a resource timing entry, of
	// status 0, as in Chrome.
	began := mono.Now()
	failed := func(err error) error {
		if r.Timing == nil {
			return err
		}
		return &js.FailedFetch{Err: err, Timing: page.Timing{Start: began, FetchStart: began, End: mono.Now()}}
	}
	var a *routeAnswer
	if !r.download {
		a = g.intercept(r)
	}
	err = panics.Try(func() (err error) {
		switch {
		case a == nil:
			s, err = g.net.stream(ctx, r)
		case a.kind == routeAbort:
			err = a.err
		case a.kind == routeFulfill:
			rep := fulfilled(r, a.ful)
			corsFulfilled(r, &rep)
			s = &js.Stream{Status: rep.Status, Header: rep.Header, URL: r.URL, Body: io.NopCloser(bytes.NewReader(a.ful.Body))}
		default:
			s, err = g.net.stream(ctx, changed(r, a.over))
		}
		return err
	})
	if err != nil {
		end()
		tell(netEvent{kind: netFailed, req: r.last(), err: err})
		if !r.download {
			g.logFailed(0, "", err)
		}
		return nil, failed(err)
	}
	if err := g.corsResponse(r, Reply{Status: s.Status, Header: s.Header, URL: s.URL}); err != nil {
		s.Body.Close()
		end()
		tell(netEvent{kind: netFailed, req: r.last(), err: err})
		return nil, failed(err)
	}
	last := r.last()
	if r.cors != nil {
		s.Type = r.cors.typ()
	}
	if !r.download {
		g.responded(last, Reply{Status: s.Status, Header: s.Header, URL: s.URL}, nil, false)
		g.logFailed(s.Status, "", nil)
	}
	var once sync.Once
	s.Body = &ending{ReadCloser: s.Body, end: func() {
		once.Do(func() {
			end()
			tell(netEvent{kind: netFinished, req: last})
		})
	}}
	return s, nil
}

// ownStream is Options.Fetch's answer to r as a stream of its whole body,
// or ErrNetwork if it leaves r to the network.
func (g *gate) ownStream(r *Request) (*js.Stream, error) {
	var rep Reply
	c := *r
	c.Reply = &rep
	body, err := g.own(&c)
	if err != nil {
		return nil, err
	}
	if rep.Status == 0 {
		rep.Status = http.StatusOK
	}
	if rep.URL == "" {
		rep.URL = r.URL
	}
	return &js.Stream{Status: rep.Status, Header: rep.Header, URL: rep.URL, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

// socket opens the WebSocket req asks for. In a document loaded while
// a route stood in for WebSockets, mocked, a route that matches handles
// it, and with none a mock passes it through, as Playwright's mock of
// WebSocket, which it puts in each such document, does. Workers' sockets
// are not routed, as Playwright's routes stand in only for those of
// documents.
func (g *gate) socket(ctx context.Context, req *js.SocketRequest, mocked bool) (js.Socket, error) {
	if mocked && !req.Worker {
		m := newMockSocket(req, func(ctx context.Context) (*websocket.Conn, error) { return g.dial(ctx, req) })
		if attach := g.opt.socketRoute(req.URL); attach != nil {
			attach(m)
		} else {
			m.passThrough()
		}
		return m.wait(ctx)
	}
	c, err := g.dial(ctx, req)
	if err != nil {
		return nil, err
	}
	return js.ConnSocket(c), nil
}

// dial opens the WebSocket req asks for. It is in flight while its
// handshake is, as only requests count.
func (g *gate) dial(ctx context.Context, req *js.SocketRequest) (c *websocket.Conn, err error) {
	defer g.begin()()
	defer panics.Catch(&err)
	return g.net.socket(ctx, req)
}

// begin counts a request in flight, until the func it gives is called.
func (g *gate) begin() func() {
	g.mu.Lock()
	g.inFlight++
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			if g.inFlight--; g.inFlight == 0 {
				g.quiet = time.Now()
			}
			g.mu.Unlock()
		})
	}
}

// idle is how long no request has been in flight, 0 while one is.
func (g *gate) idle() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inFlight > 0 {
		return 0
	}
	return max(time.Since(g.quiet), 1)
}

// An ending is a response body that ends its request when it is closed,
// and fails a read that panics decoding it.
type ending struct {
	io.ReadCloser
	end func()
}

func (e *ending) Read(p []byte) (n int, err error) {
	defer panics.Catch(&err)
	return e.ReadCloser.Read(p)
}

func (e *ending) Close() error {
	e.end()
	return e.ReadCloser.Close()
}
