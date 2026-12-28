package js

import (
	"cmp"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// Request is what a script asks fetch or XMLHttpRequest for, or with
// Document set, the document a frame of the page at Referrer shows.
type Request struct {
	Method, URL string
	Header      http.Header
	Body        []byte
	// Document is set for a frame's document, and NoDownload for one of a
	// frame sandboxed without allow-downloads, which may not become a
	// download.
	Document, NoDownload bool
	Referrer             string
	// ReferrerPolicy is the referrer policy the Referer it carries is
	// determined by, as Referrer has it: "" for the default.
	ReferrerPolicy string
	// Dest and Mode are the request's destination and mode, as the Fetch
	// standard names them: "" and cors for a script's fetch, iframe and
	// navigate for a Document.
	Dest, Mode string
	// Credentials is the request's credentials mode, whether it sends
	// and takes cookies: omit, same-origin or include; "" for its Mode's,
	// same-origin for cors and same-origin, else include.
	Credentials string
	// Isolation is that of the document the request is made for, or for
	// a Document, of the one whose frame it is for.
	Isolation Isolation
	// Initiator is the API a script made the request with: fetch or
	// xmlhttprequest.
	Initiator string
	// Cache is how the request uses the HTTP cache, as the Fetch standard
	// names the modes: default if empty, no-store, reload, no-cache,
	// force-cache or only-if-cached.
	Cache string
	// User is set for a navigation the user started, not the page, as
	// automation's: it has no referrer.
	User bool
	// Upload identifies what a frame's navigation posts (Tab.Post), whose
	// response the HTTP cache keeps under it, 0 for none.
	Upload uint64
	// Range is the bytes an audio or video element asks for, as
	// "bytes=N-", "" for a request of the whole resource.
	Range string
}

// Referrer is the referrer a request to `to` from the page at from
// carries, by referrer policy policy, as the Referrer Policy standard
// determines it: the page's URL without its fragment and credentials, its
// origin, or nothing; nothing from a page not on the web. The default
// policy, for "" or one it does not know, is
// strict-origin-when-cross-origin: the URL to the page's own origin, its
// origin elsewhere, and nothing from https to a URL not secure.
func Referrer(from string, to *url.URL, policy string) string {
	if from == "" {
		return ""
	}
	f, err := url.Parse(from)
	if err != nil || f.Scheme != "http" && f.Scheme != "https" {
		return ""
	}
	f.User, f.Fragment, f.RawFragment = nil, "", ""
	full, origin := f.String(), f.Scheme+"://"+f.Host+"/"
	if len(full) > 4096 {
		full = origin
	}
	same := f.Scheme == to.Scheme && f.Host == to.Host
	down := f.Scheme == "https" && !trustworthy(to)
	switch strings.ToLower(policy) {
	case "no-referrer":
		return ""
	case "origin":
		return origin
	case "unsafe-url":
		return full
	case "same-origin":
		if same {
			return full
		}
		return ""
	case "origin-when-cross-origin":
		if same {
			return full
		}
		return origin
	case "strict-origin":
		if down {
			return ""
		}
		return origin
	case "no-referrer-when-downgrade":
		if down {
			return ""
		}
		return full
	}
	switch {
	case down:
		return ""
	case same:
		return full
	}
	return origin
}

// DocumentReferrer is document.referrer for a document at `at` that the
// page at from asked for at `asked` by referrer policy policy, hop being
// its request's referrer after redirects (Response.Referrer): the Referer
// its last hop carried, by policy again, as Chrome takes it from the
// redirect for its NavigationRequest. Without hop, a redirect to another
// origin is taken for one hop straight to `at`.
func DocumentReferrer(from string, asked, at *url.URL, policy, hop string) string {
	switch hop {
	case "no-referrer":
		return ""
	case "":
		from = Referrer(from, asked, policy)
	default:
		from = hop
	}
	return Referrer(from, at, policy)
}

// trustworthy reports whether URL u is potentially trustworthy, as the
// Secure Contexts standard has it: over https or wss, about:blank or
// about:srcdoc, a file, or on the local host.
func trustworthy(u *url.URL) bool {
	switch u.Scheme {
	case "https", "wss", "file":
		return true
	case "about":
		return u.Opaque == "blank" || u.Opaque == "srcdoc"
	}
	h := u.Hostname()
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Response answers a Request.
type Response struct {
	// Status is the HTTP status, 200 if 0.
	Status     int
	StatusText string
	Header     http.Header
	Body       []byte
	// URL is where the response came from, after redirects: the
	// Request's URL if empty.
	URL string
	// Referrer is the request's referrer after redirects, as Fetch has
	// it: the Referer its last hop carried, "no-referrer" for none, or ""
	// if it was not redirected or the fetch does not say.
	Referrer string
	// Timing is how the response was fetched, as the page may see it.
	Timing page.Timing
	// Type is the response's type, as the Fetch standard names it: basic,
	// if empty, cors for one CORS let the page read from another origin,
	// or opaque for one from another origin it may not read, which has no
	// status, headers or body.
	Type string
	// exactText is set when StatusText is what it is even if empty, as a
	// response a service worker made has it.
	exactText bool
	// preloaded is set for the response of a link preload a fetch took,
	// whose timing is the preload's.
	preloaded bool
}

// Blocked is the error of a request the browser kept a page from making,
// or from reading the response of, as CORS has it: Message is what Chrome
// logs to the console for it, then, if Failed, that it failed to load.
type Blocked struct {
	Message string
	Failed  bool
}

func (e *Blocked) Error() string { return e.Message }

// Logged is the error of a load that the fetcher logged to the console
// as Chrome does, which the runtime does not report again.
type Logged struct{ Err error }

func (e *Logged) Error() string { return e.Err.Error() }

func (e *Logged) Unwrap() error { return e.Err }

// LogBlocked gives console what Chrome logs for err, if it is a request's
// that was blocked.
func LogBlocked(console func(level, msg string), err error) {
	var b *Blocked
	if console == nil || !errors.As(err, &b) {
		return
	}
	console("error", b.Message)
	if b.Failed {
		console("error", "Failed to load resource: net::ERR_FAILED")
	}
}

// fetch answers req: a data: or blob: URL from itself; others through
// Options.Fetch, or without it, a GET through the page, as it fetches
// what it shows.
func (r *Runtime) fetch(req *Request) (*Response, error) {
	if isBlobURL(req.URL) {
		return r.fetchBlob(req)
	}
	data := strings.HasPrefix(strings.ToLower(req.URL), "data:")
	if r.opt.Fetch != nil && !data {
		r.client(req)
		if req.Isolation == (Isolation{}) {
			req.Isolation = r.isolation()
		}
		return r.opt.Fetch(req)
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return nil, errNoFetch
	}
	b, err := r.page.Fetch(req.URL, page.KindOther|page.KindCORS, page.Initiator{})
	if err != nil {
		return nil, err
	}
	resp := &Response{Header: http.Header{}, Body: b}
	if data {
		resp.Header.Set("Content-Type", dataMIME(req.URL))
	}
	return resp, nil
}

// dataMIME is the MIME type of data: URL u.
func dataMIME(u string) string {
	mime, _, _ := strings.Cut(u[5:], ",")
	mime = strings.TrimSpace(mime)
	if len(mime) >= 7 && strings.EqualFold(mime[len(mime)-7:], ";base64") {
		mime = mime[:len(mime)-7]
	}
	if mime == "" || strings.HasPrefix(mime, ";") {
		mime = "text/plain;charset=US-ASCII"
	}
	return mime
}

type fetchError string

func (e fetchError) Error() string { return string(e) }

const errNoFetch = fetchError("js: no Options.Fetch to send a request other than GET with")

// fetchHost is the host function web.js fetches with: method, URL, the
// headers as [name, value] pairs, the body's bytes, the mode and the
// credentials mode, to an object of status, statusText, url, headers and
// body, or a string, why it failed.
func (r *Runtime) fetchHost(c wjs.FunctionCall) (wjs.Value, error) {
	req, err := r.request(c)
	if err != nil {
		return wjs.Value{}, err
	}
	r.cacheMode(req, c.Argument(7).String())
	r.referral(req, c.Argument(8), c.Argument(9))
	initiator := c.Argument(6).String()
	if initiator == "xmlhttprequest" {
		r.matchPreload(req, true)
	}
	resp, err := r.fetch(req)
	return r.response(req, initiator, resp, err)
}

// cacheMode gives req the cache mode a script asked for, or, while a
// document a traversal of the session history loads has not fired load,
// force-cache, as Chrome loads what such a document asks for from its
// cache whether fresh or not.
func (r *Runtime) cacheMode(req *Request, asked string) {
	switch asked {
	case "no-store", "reload", "no-cache", "force-cache", "only-if-cached":
		req.Cache = asked
	default:
		if r.opt.History.How == Traverse && !r.fired {
			req.Cache = "force-cache"
		}
	}
}

// referral gives req the referrer and referrer policy a script asked
// for, ref and policy: for ref, the document's URL for about:client or
// none, no referrer for "", else a URL, of the document's origin, that
// takes its place; policy, the document's for none.
func (r *Runtime) referral(req *Request, ref, policy wjs.Value) {
	req.ReferrerPolicy = r.page.ReferrerPolicy()
	if !policy.IsUndefined() {
		if p := page.ReferrerPolicy(policy.String()).Policy(); p != "" {
			req.ReferrerPolicy = p
		}
	}
	if ref.IsUndefined() {
		return
	}
	switch s := ref.String(); s {
	case "about:client":
	case "":
		req.ReferrerPolicy = "no-referrer"
	default:
		req.Referrer = s
	}
}

// fetchAsync is fetchHost for a request whose response comes in a task,
// done(response) called with it: one from the network, with
// Options.Clock, made in the background as the page goes on running.
// Without it, the clock moves only as the runtime is told, so a request
// takes none of its time and is made in that task, in turn.
func (r *Runtime) fetchAsync(c wjs.FunctionCall) (wjs.Value, error) {
	req, err := r.request(c)
	if err != nil {
		return wjs.Value{}, err
	}
	initiator, done := c.Argument(6).String(), c.Argument(7).Keep()
	r.cacheMode(req, c.Argument(8).String())
	r.referral(req, c.Argument(9), c.Argument(10))
	deliver := func(resp *Response, err error) {
		v, err := r.response(req, initiator, resp, err)
		if err != nil {
			r.report(err)
			return
		}
		if initiator != "fetch" {
			r.call(done, v)
			return
		}
		// What runs as fetch's promise settles is a script of its own.
		start := r.reactionBegins()
		r.call(done, v)
		if end := r.scriptEnds(start); end >= 0 {
			u := r.page.URL()
			r.call(r.scriptTimed, r.val("resolve-promise"), r.val("Window.fetch.then"), r.val(nil), r.val(start), r.val(end), r.val(u))
		}
	}
	if initiator == "fetch" || initiator == "xmlhttprequest" {
		if m := r.matchPreload(req, false); m.Used {
			r.fromPreload(req, m.Kind, deliver)
			return wjs.Value{}, nil
		}
	}
	if !r.swFetch(req, deliver) {
		r.fetchLater(req, deliver)
	}
	return wjs.Value{}, nil
}

// matchPreload matches req, a script's fetch or XHR, synchronous if sync,
// to the page's link preloads, logging Chrome's warning of one it may not
// use.
func (r *Runtime) matchPreload(req *Request, sync bool) page.FetchMatch {
	m := r.page.MatchFetch(req.URL, req.Method, req.Mode, cmp.Or(req.Credentials, "same-origin"), conditional(req.Header), sync)
	if m.Warn != "" && r.opt.Console != nil {
		r.opt.Console("warn", m.Warn)
	}
	return m
}

// fromPreload answers req, a fetch that a link preload as fetch of kind
// matched, with the response the preload got, once it has it, as Blink
// gives a fetch the preload's Resource.
func (r *Runtime) fromPreload(req *Request, kind page.Kind, done func(*Response, error)) {
	body, ok, err := r.page.FetchPreloaded(req.URL, kind)
	if !ok {
		r.queueTaskIn(fetchPoll, func() { r.fromPreload(req, kind, done) })
		return
	}
	if err != nil {
		r.queueTask(func() { done(nil, err) })
		return
	}
	resp := &Response{Header: http.Header{}}
	if r.opt.Preloaded != nil {
		if got, ok := r.opt.Preloaded(req.URL, kind); ok {
			resp = got
		}
	}
	resp.Body, resp.preloaded = body, true
	r.queueTask(func() { done(resp, nil) })
}

// conditional reports whether h has a header that makes a request
// conditional (Blink's ResourceRequestHead::IsConditional).
func conditional(h http.Header) bool {
	for _, k := range []string{"If-Match", "If-Modified-Since", "If-None-Match", "If-Range", "If-Unmodified-Since"} {
		if h.Get(k) != "" {
			return true
		}
	}
	return false
}

// fetchLater answers req as fetch does, in a task of its own: over the
// network as the page runs on meanwhile, or a data: or blob: URL, and
// without Options.Clock any URL, in the next task.
func (r *Runtime) fetchLater(req *Request, done func(*Response, error)) {
	fetch := r.opt.Fetch
	if fetch == nil || !r.opt.Clock || local(req.URL) {
		r.queueTask(func() { done(r.fetch(req)) })
		return
	}
	r.client(req)
	if req.Isolation == (Isolation{}) {
		req.Isolation = r.isolation()
	}
	r.inflight++
	panics.Go(func() {
		resp, err := r.try(fetch, req)
		r.toMail(func() {
			r.inflight--
			done(resp, err)
		})
	}, r.failLater)
}

// client gives req, if it has none, the document's URL as its referrer and
// the document's referrer policy, as Fetch has a request whose client is
// the document's.
func (r *Runtime) client(req *Request) {
	if req.Referrer == "" {
		req.Referrer = r.page.URL()
	}
	if req.ReferrerPolicy == "" {
		req.ReferrerPolicy = r.page.ReferrerPolicy()
	}
}

// local reports whether url is one a page answers itself, a data: or
// blob: URL's.
func local(url string) bool {
	return isBlobURL(url) || len(url) >= 5 && strings.EqualFold(url[:5], "data:")
}

// A FailedFetch is the error of a fetch that failed, with how far it got,
// for its resource timing entry, of status 0, as Chrome gives one.
type FailedFetch struct {
	Err    error
	Timing page.Timing
}

func (e *FailedFetch) Error() string { return e.Err.Error() }
func (e *FailedFetch) Unwrap() error { return e.Err }

// request is the request of a call of fetchHost or fetchAsync.
func (r *Runtime) request(c wjs.FunctionCall) (*Request, error) {
	req := &Request{Method: c.Argument(0).String(), URL: c.Argument(1).String(), Header: http.Header{}, Mode: "cors", Initiator: c.Argument(6).String()}
	switch m := c.Argument(4).String(); m {
	case "same-origin", "no-cors":
		req.Mode = m
	}
	switch m := c.Argument(5).String(); m {
	case "omit", "same-origin", "include":
		req.Credentials = m
	}
	var pairs [][]string
	if err := r.vm.ExportTo(c.Argument(2), &pairs); err != nil {
		return nil, err
	}
	for _, kv := range pairs {
		if len(kv) == 2 {
			req.Header.Add(kv[0], kv[1])
		}
	}
	if data, ok := r.vm.Bytes(c.Argument(3)); ok {
		req.Body = append([]byte(nil), data...)
	}
	return req, nil
}

// response is the response record of resp, req's response, or of err,
// why there is none, for the API initiator names: its timing is added to
// the page's.
func (r *Runtime) response(req *Request, initiator string, resp *Response, err error) (wjs.Value, error) {
	if err != nil {
		if f := (*FailedFetch)(nil); errors.As(err, &f) {
			r.timed(page.Timed{URL: req.URL, Initiator: page.Initiator{Type: initiator}, Timing: f.Timing})
		}
		LogBlocked(r.opt.Console, err)
		return r.val(err.Error()), nil
	}
	if !resp.preloaded {
		r.timed(page.Timed{URL: req.URL, Initiator: page.Initiator{Type: initiator}, Timing: resp.Timing})
	}
	status := resp.Status
	if status == 0 {
		status = http.StatusOK
	}
	text := resp.StatusText
	if text == "" && !resp.exactText {
		text = http.StatusText(status)
	}
	u := resp.URL
	if u == "" {
		u = req.URL
	}
	typ := resp.Type
	switch typ {
	case "":
		typ = "basic"
	case "opaque":
		status, text, u = 0, "", ""
	}
	var hs []wjs.Value
	for k, vs := range resp.Header {
		for _, v := range vs {
			pair, err := r.vm.NewArray(r.val(strings.ToLower(k)), r.val(v))
			if err != nil {
				return wjs.Value{}, err
			}
			hs = append(hs, pair)
		}
	}
	headers, err := r.vm.NewArray(hs...)
	if err != nil {
		return wjs.Value{}, err
	}
	body, err := r.vm.NewArrayBuffer(resp.Body)
	if err != nil {
		return wjs.Value{}, err
	}
	o, err := r.vm.NewObject()
	if err != nil {
		return wjs.Value{}, err
	}
	for k, v := range map[string]wjs.Value{"status": r.val(status), "statusText": r.val(text), "url": r.val(u),
		"headers": headers, "body": body, "type": r.val(typ)} {
		if err := o.Set(k, v); err != nil {
			return wjs.Value{}, err
		}
	}
	return o, nil
}
