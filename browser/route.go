package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
)

// A NetError is a request failing as Chrome's network stack fails one:
// Code is the name after net::, such as ERR_FAILED, and Err, if set, the
// error it failed with here.
type NetError struct {
	Code string
	Err  error
}

// errHandedOff is under the abort of a navigation whose response became a
// download, which was told of first.
var errHandedOff = errors.New("handed off as a download")

func (e *NetError) Error() string { return "net::" + e.Code }

func (e *NetError) Unwrap() error { return e.Err }

// netError is err, of a request the network failed, as a NetError if
// Chrome names what went wrong.
func netError(err error) error {
	var ne *NetError
	var dns *net.DNSError
	var to interface{ Timeout() bool }
	switch {
	case errors.As(err, &ne):
		return ne
	case errors.As(err, &dns):
		return &NetError{"ERR_NAME_NOT_RESOLVED", err}
	case errors.Is(err, errRefused):
		return &NetError{"ERR_CONNECTION_REFUSED", err}
	case errors.Is(err, errReset):
		return &NetError{"ERR_CONNECTION_RESET", err}
	case errors.Is(err, io.EOF):
		// The server closed the connection without a response.
		return &NetError{"ERR_EMPTY_RESPONSE", err}
	case errors.As(err, &to) && to.Timeout():
		return &NetError{"ERR_TIMED_OUT", err}
	}
	return err
}

// abortCodes are the error codes Route.Abort takes, as Playwright names
// them, and the errors Chrome fails a request with for each.
var abortCodes = map[string]string{
	"aborted": "ERR_ABORTED", "accessdenied": "ERR_ACCESS_DENIED", "addressunreachable": "ERR_ADDRESS_UNREACHABLE",
	"blockedbyclient": "ERR_BLOCKED_BY_CLIENT", "blockedbyresponse": "ERR_BLOCKED_BY_RESPONSE",
	"connectionaborted": "ERR_CONNECTION_ABORTED", "connectionclosed": "ERR_CONNECTION_CLOSED",
	"connectionfailed": "ERR_CONNECTION_FAILED", "connectionrefused": "ERR_CONNECTION_REFUSED",
	"connectionreset": "ERR_CONNECTION_RESET", "internetdisconnected": "ERR_INTERNET_DISCONNECTED",
	"namenotresolved": "ERR_NAME_NOT_RESOLVED", "timedout": "ERR_TIMED_OUT", "failed": "ERR_FAILED",
}

// A Route is a request a route's handler answers, by calling one of
// Abort, Fulfill, Continue and Fallback, once.
type Route struct {
	req *Request
	// fetch sends the request, changed as its options say, for Fetch.
	fetch func(ContinueOptions) (*Response, error)
	mu    sync.Mutex
	ans   *routeAnswer
}

// routeKind is how a route was answered.
type routeKind uint8

const (
	routeFallback routeKind = iota
	routeContinue
	routeAbort
	routeFulfill
)

// routeAnswer is how a route's handler answered its request.
type routeAnswer struct {
	kind routeKind
	err  error
	ful  FulfillOptions
	over ContinueOptions
}

// FulfillOptions are the response Route.Fulfill answers with. A status
// of 3xx with a Location header redirects the request there, as a
// server's would.
type FulfillOptions struct {
	// Status is 200 if 0.
	Status int
	Header http.Header
	// ContentType, if set, is the Content-Type header.
	ContentType string
	Body        []byte
	// Path, if set, is a file whose content is the body, and whose
	// extension gives the Content-Type if neither does.
	Path string
	// Response, if set, is a response, such as Route.Fetch's, whose
	// status, headers and body answer the request where Status, Header
	// and Body or Path do not say.
	Response *Response
}

// ContinueOptions change a request Route.Continue or Route.Fallback
// sends on: its URL, which the page does not see change, its method, its
// headers, which replace those it has, and its body; each that is set.
type ContinueOptions struct {
	URL, Method string
	Header      http.Header
	PostData    []byte
	// SetPostData sends PostData though it is empty.
	SetPostData bool
}

var errRouteHandled = errors.New("browser: route is already handled")

// Request is the request the route holds, with what the routes before
// it that fell back changed.
func (r *Route) Request() *Request { return r.req }

// answer has the route answered a, once.
func (r *Route) answer(a *routeAnswer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ans != nil {
		return errRouteHandled
	}
	r.ans = a
	return nil
}

// Abort fails the request with code, one of Playwright's: aborted,
// accessdenied, addressunreachable, blockedbyclient, blockedbyresponse,
// connectionaborted, connectionclosed, connectionfailed,
// connectionrefused, connectionreset, internetdisconnected,
// namenotresolved, timedout or failed, which "" is.
func (r *Route) Abort(code string) error {
	if code == "" {
		code = "failed"
	}
	c, ok := abortCodes[code]
	if !ok {
		return fmt.Errorf("browser: invalid error code %q", code)
	}
	return r.answer(&routeAnswer{kind: routeAbort, err: &NetError{Code: c}})
}

// Fulfill answers the request with o, without sending it.
func (r *Route) Fulfill(o FulfillOptions) error {
	if res := o.Response; res != nil {
		if o.Status == 0 {
			o.Status = res.Status
		}
		if o.Header == nil {
			o.Header = res.Header
		}
		if o.Body == nil && o.Path == "" {
			o.Body = res.Body
		}
	}
	if o.Path != "" {
		b, err := os.ReadFile(o.Path)
		if err != nil {
			return err
		}
		o.Body = b
		if o.ContentType == "" && o.Header.Get("Content-Type") == "" {
			o.ContentType = mimeOf(o.Path)
		}
	}
	return r.answer(&routeAnswer{kind: routeFulfill, ful: o})
}

// Continue sends the request on, changed as o says, past the routes
// that would come after this one.
func (r *Route) Continue(o ...ContinueOptions) error {
	return r.answer(&routeAnswer{kind: routeContinue, over: first(o)})
}

// Fallback hands the request, changed as o says, to the route added
// before this one that matches it, or sends it on if there is none.
func (r *Route) Fallback(o ...ContinueOptions) error {
	return r.answer(&routeAnswer{kind: routeFallback, over: first(o)})
}

// Fetch sends the request, changed as o says, past the routes and is
// the response, whatever its status, with its body, as Playwright's
// route.fetch is: the route is still to be answered, such as by Fulfill
// with the response, changed or not. The request goes with the cookies of
// the context and follows redirects, out of the sight of the page, its
// request events and CORS.
func (r *Route) Fetch(o ...ContinueOptions) (*Response, error) {
	if r.fetch == nil {
		return nil, errors.New("browser: route cannot fetch")
	}
	return r.fetch(first(o))
}

// mimeOf is the Content-Type Playwright gives a file at path.
func mimeOf(path string) string {
	switch strings.ToLower(path[strings.LastIndexByte(path, '.')+1:]) {
	case "html", "htm":
		return "text/html"
	case "css":
		return "text/css"
	case "js", "mjs":
		return "application/javascript"
	case "json":
		return "application/json"
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "svg":
		return "image/svg+xml"
	case "webp":
		return "image/webp"
	case "txt":
		return "text/plain"
	case "woff2":
		return "font/woff2"
	}
	return "application/octet-stream"
}

// A route is a pattern and the handler of the requests it matches.
type route struct {
	id      uint64
	pattern URLPattern
	handler func(*Route)
}

// routing is what a page or a context does with its pages' requests:
// its routes, newest last, and the headers it adds to them.
type routing struct {
	mu      sync.Mutex
	routes  []*route
	sockets []*socketRoute
	extra   http.Header
	nextID  uint64
}

func (g *routing) add(pattern URLPattern, handler func(*Route)) *route {
	g.mu.Lock()
	g.nextID++
	id := g.nextID
	g.mu.Unlock()
	return g.addID(id, pattern, handler)
}

// addID adds the route numbered id, the parent's number for it in a
// child process.
func (g *routing) addID(id uint64, pattern URLPattern, handler func(*Route)) *route {
	g.mu.Lock()
	defer g.mu.Unlock()
	rt := &route{id: id, pattern: pattern, handler: handler}
	g.routes = append(g.routes, rt)
	return rt
}

func (g *routing) removeIDs(ids []uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.routes = slices.DeleteFunc(g.routes, func(rt *route) bool { return slices.Contains(ids, rt.id) })
}

func (g *routing) byID(id uint64) *route {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, rt := range g.routes {
		if rt.id == id {
			return rt
		}
	}
	return nil
}

// remove removes the routes with pattern, all of them if all, and is
// their ids.
func (g *routing) remove(pattern URLPattern, all bool) []uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	var ids []uint64
	g.routes = slices.DeleteFunc(g.routes, func(rt *route) bool {
		if all || rt.pattern.String() == pattern.String() {
			ids = append(ids, rt.id)
			return true
		}
		return false
	})
	return ids
}

func (g *routing) any() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.routes) > 0
}

// matching are the routes that match u, newest first.
func (g *routing) matching(u string) []*route {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []*route
	for _, rt := range slices.Backward(g.routes) {
		if rt.pattern.Match(u) {
			out = append(out, rt)
		}
	}
	return out
}

func (g *routing) setExtra(h http.Header) {
	c := http.Header{}
	for k, vs := range h {
		c[http.CanonicalHeaderKey(k)] = slices.Clone(vs)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.extra = c
}

func (g *routing) addExtra(h http.Header) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, vs := range g.extra {
		h[k] = slices.Clone(vs)
	}
}

// Route has handler answer the page's requests whose URL matches
// pattern, as Playwright's page.route does: the routes added last first,
// a page's before its context's, until one does not fall back. A
// redirect of a request is not routed. The handler runs on the goroutine
// fetching the request, which a synchronous XMLHttpRequest holds the
// page's goroutine for, so it should not call the page's methods; one
// that returns without answering falls back.
func (p *Page) Route(ctx context.Context, pattern URLPattern, handler func(*Route)) error {
	rt := p.routes.add(pattern, handler)
	if ch := p.c.child; ch != nil {
		return ch.route(ctx, p, rt)
	}
	return nil
}

// Unroute removes the page's routes with pattern.
func (p *Page) Unroute(ctx context.Context, pattern URLPattern) error {
	return p.unroute(ctx, p.routes.remove(pattern, false))
}

// UnrouteAll removes the page's routes.
func (p *Page) UnrouteAll(ctx context.Context) error {
	return p.unroute(ctx, p.routes.remove(URLPattern{}, true))
}

func (p *Page) unroute(ctx context.Context, ids []uint64) error {
	if ch := p.c.child; ch != nil && len(ids) > 0 {
		return ch.unroute(ctx, p, ids)
	}
	return nil
}

// Route has handler answer the requests of the context's pages whose URL
// matches pattern, after their pages' own routes, as Page.Route has it.
func (c *Context) Route(ctx context.Context, pattern URLPattern, handler func(*Route)) error {
	rt := c.routes.add(pattern, handler)
	if ch := c.child; ch != nil {
		return ch.route(ctx, nil, rt)
	}
	return nil
}

// Unroute removes the context's routes with pattern.
func (c *Context) Unroute(ctx context.Context, pattern URLPattern) error {
	return c.unroute(ctx, c.routes.remove(pattern, false))
}

// UnrouteAll removes the context's routes.
func (c *Context) UnrouteAll(ctx context.Context) error {
	return c.unroute(ctx, c.routes.remove(URLPattern{}, true))
}

func (c *Context) unroute(ctx context.Context, ids []uint64) error {
	if ch := c.child; ch != nil && len(ids) > 0 {
		return ch.unroute(ctx, nil, ids)
	}
	return nil
}

// SetExtraHTTPHeaders has each request of the page send h, past those of
// its context's, in place of those it had, as Playwright's
// setExtraHTTPHeaders does.
func (p *Page) SetExtraHTTPHeaders(ctx context.Context, h http.Header) error {
	p.routes.setExtra(h)
	if ch := p.c.child; ch != nil {
		return ch.setExtra(ctx, p, h)
	}
	return nil
}

// SetExtraHTTPHeaders has each request of the context's pages send h.
func (c *Context) SetExtraHTTPHeaders(ctx context.Context, h http.Header) error {
	c.routes.setExtra(h)
	if ch := c.child; ch != nil {
		return ch.setExtra(ctx, nil, h)
	}
	return nil
}

// routed reports whether the page or its context has a route set up, from
// when Playwright, whose routes Chrome's requests all go through then,
// answers their CORS preflights itself.
func (p *Page) routed() bool { return p.routes.any() || p.c.routes.any() }

// intercept gives request r of the page the extra headers, then has the
// routes that match it answer it: how, and what the ones that fell back
// changed. g is the gate r goes through.
func (p *Page) intercept(r *Request, g *gate) *routeAnswer {
	if r.Header == nil {
		r.Header = http.Header{}
	}
	p.c.routes.addExtra(r.Header)
	p.routes.addExtra(r.Header)
	rts := append(p.routes.matching(r.URL), p.c.routes.matching(r.URL)...)
	if len(rts) == 0 {
		return nil
	}
	// A handler takes as long as it takes.
	if r.turn != nil {
		r.turn()
	}
	var over ContinueOptions
	req := r
	for _, rt := range rts {
		ro := &Route{req: req}
		ro.fetch = func(o ContinueOptions) (*Response, error) { return g.direct(changed(ro.req, o)) }
		if err := panics.Try(func() error { rt.handler(ro); return nil }); err != nil {
			p.failed(err)
			return &routeAnswer{kind: routeAbort, err: &NetError{Code: "ERR_FAILED"}}
		}
		a := ro.ans
		if a == nil {
			a = &routeAnswer{}
		}
		over = merged(over, a.over)
		if a.kind != routeFallback {
			a.over = over
			return a
		}
		req = changed(r, over)
	}
	return &routeAnswer{kind: routeContinue, over: over}
}

// merged is a with what b changes changed too.
func merged(a, b ContinueOptions) ContinueOptions {
	if b.URL != "" {
		a.URL = b.URL
	}
	if b.Method != "" {
		a.Method = b.Method
	}
	if b.Header != nil {
		a.Header = b.Header
	}
	if len(b.PostData) > 0 || b.SetPostData {
		a.PostData, a.SetPostData = b.PostData, true
	}
	return a
}

// changed is r as o changes it, r itself if o changes nothing.
func changed(r *Request, o ContinueOptions) *Request {
	if o.URL == "" && o.Method == "" && o.Header == nil && !o.SetPostData && len(o.PostData) == 0 {
		return r
	}
	c := *r
	if o.URL != "" {
		c.URL = o.URL
	}
	if o.Method != "" {
		c.Method = o.Method
	}
	if o.Header != nil {
		c.Header = http.Header{}
		for k, vs := range o.Header {
			c.Header[http.CanonicalHeaderKey(k)] = slices.Clone(vs)
		}
	}
	if len(o.PostData) > 0 || o.SetPostData {
		c.Body = o.PostData
	}
	return &c
}

// fulfilled is the Reply and body a fulfilled request gets.
func fulfilled(r *Request, o FulfillOptions) Reply {
	status := o.Status
	if status == 0 {
		status = http.StatusOK
	}
	h := http.Header{}
	for k, vs := range o.Header {
		h[http.CanonicalHeaderKey(k)] = slices.Clone(vs)
	}
	if o.ContentType != "" {
		h.Set("Content-Type", o.ContentType)
	}
	if h.Get("Content-Length") == "" {
		h.Set("Content-Length", strconv.Itoa(len(o.Body)))
	}
	return Reply{Status: status, StatusText: http.StatusText(status), Header: h, URL: r.URL}
}

// redirectTo is where a response with status and header h to a request
// to from redirects it, "" if it does not.
func redirectTo(from string, status int, h http.Header) string {
	switch status {
	case 301, 302, 303, 307, 308:
	default:
		return ""
	}
	loc := h.Get("Location")
	if loc == "" {
		return ""
	}
	b, err := url.Parse(from)
	if err != nil {
		return ""
	}
	u, err := b.Parse(loc)
	if err != nil {
		return ""
	}
	return u.String()
}

// ResourceType is the kind of resource r is for, as Playwright names it:
// document, stylesheet, image, font, script, texttrack, fetch, xhr,
// eventsource or other.
func (r *Request) ResourceType() string {
	if r.revalidating || r.initiator == "favicon" {
		return "other"
	}
	switch r.Kind.Base() {
	case page.KindDocument:
		return "document"
	case page.KindStyle, page.KindCSSModule:
		return "stylesheet"
	case page.KindImage:
		return "image"
	case page.KindFont:
		return "font"
	case page.KindTrack:
		return "texttrack"
	case page.KindScript, page.KindModule, page.KindJSONModule:
		if r.initiator == "" {
			return "script"
		}
	}
	switch r.initiator {
	case "xmlhttprequest":
		return "xhr"
	case "fetch", "eventsource":
		return r.initiator
	}
	return "other"
}

// IsNavigation reports whether r is for the document of a frame, or the
// page.
func (r *Request) IsNavigation() bool { return r.Kind == page.KindDocument && r.initiator == "" }

// hidden reports whether r is one Playwright keeps from its request
// events, as its Request's _isFavicon has it: one for a favicon.ico, or a
// redirect of one.
func (r *Request) hidden() bool {
	return strings.HasSuffix(r.URL, "/favicon.ico") || r.from != nil && r.from.hidden()
}

// RedirectedFrom is the request r is a redirect of, nil if none.
func (r *Request) RedirectedFrom() *Request { return r.from }

// last is the request r is, or the redirect it went on to last.
func (r *Request) last() *Request {
	if r.hop != nil {
		return r.hop
	}
	return r
}
