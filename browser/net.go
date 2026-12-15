package browser

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samyfodil/avrid/brotli"
	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/zstd"
)

// Request is a resource the browser fetches: its URL, what it is for, a
// page to go to as page.KindDocument, and the URL of the page that asks
// for it, which its Referer comes from, if any, none for a page the user
// asked for in the browser itself. Header holds the headers a script set
// on its request, sent in place of the browser's own. Method is GET if
// empty; Body is what the request sends.
type Request struct {
	URL  string
	Kind page.Kind
	// Dest and Mode are the request's destination and mode, as the Fetch
	// standard names them; if empty, those of Kind, a document's those of
	// a top-level navigation.
	Dest, Mode string
	// User is set for a navigation the user asked for: in the browser, or
	// on a page while it had their transient activation.
	User     bool
	Referrer string
	// ReferrerPolicy is the referrer policy the Referer it carries is
	// determined by, "" for the default.
	ReferrerPolicy string
	Header         http.Header
	Method         string
	Body           []byte
	// Credentials is the request's credentials mode, whether it sends and
	// takes cookies: omit, same-origin or include; "" for its mode's,
	// same-origin for cors and same-origin, else include.
	Credentials string
	// Isolation is that of the document the request is for, or for a
	// frame's document, of the one whose frame it is; if empty, that of a
	// top-level document at Referrer.
	Isolation js.Isolation
	// Reply, if set, takes the response's status, headers and URL, and
	// has Fetch return the body a server answers with an error status
	// rather than fail, as it does for a document that has one; a Fetch
	// that leaves it alone answered 200 from URL.
	Reply *Reply
	// Timing, if set, takes how the fetch went, as much of it as the
	// document asking for it may see, for one that got a response; a
	// navigation's that began before it was fetched has Start set.
	Timing *page.Timing
	// Cache is how the request uses the HTTP cache, as the Fetch standard
	// names the modes: default if empty, no-store, reload, no-cache,
	// force-cache or only-if-cached.
	Cache string

	// script is set for a request a script makes, and initiator to the
	// API it made it with: fetch, xmlhttprequest or eventsource.
	script    bool
	initiator string
	// from is the request this one is a redirect of; hop the redirect
	// this one went on to last, while it is fetched; orig the request
	// this one is a copy of that a route changed.
	from, hop, orig *Request
	// got, if set, takes what came back, whatever Reply takes.
	got *Reply
	// cors is how CORS goes for the request, nil if it is not held to it;
	// preflight is set for a preflight, which follows no redirect.
	cors      *corsFlight
	preflight bool
	// direct is set for a request Route.Fetch sends, which is the page's
	// in no way: no redirect of it is told of, and any status answers it.
	direct bool
	// entry is set for a navigation to an entry of the session history
	// again, back, forward or a reload, whose Sec-Fetch-Site is reckoned
	// from entryFrom, the origin of the document that made the entry, ""
	// if the user did, rather than from Referrer, as in Chrome.
	entry     bool
	entryFrom string
	// download is set for a download, which the browser fetches, out of
	// the console of the page.
	download bool
	// turn, if set, is called once the request is told of, or before a
	// route's handler takes it, letting the next of its page's resources
	// fetched in the background go.
	turn func()
	// handOff, if set, is asked as the response's headers come, with the
	// first bytes Chrome sniffs of a response of no Content-Type, whether
	// what it returns takes the body, decoded, as it comes, which ends the
	// fetch with net::ERR_ABORTED, as a navigation that becomes a download
	// does.
	handOff func(rep Reply, head []byte) func(io.ReadCloser)
	// stale, if set, is called as the HTTP cache answers the request with
	// a response stale-while-revalidate lets it use, for its gate to
	// revalidate it once the request is done; revalidating is set on that
	// revalidation, which checks with the server whatever the cache holds.
	stale        func()
	revalidating bool
	// upload identifies what a navigation posts, whose response the HTTP
	// cache keeps under it, 0 for none.
	upload uint64
}

// siteFrom is what the Sec-Fetch-Site of r is reckoned from.
func siteFrom(r *Request) string {
	if r.entry {
		return r.entryFrom
	}
	return r.Referrer
}

// Reply is what came back for a Request besides its body.
type Reply struct {
	Status int
	// StatusText is the status's reason phrase.
	StatusText string
	Header     http.Header
	// URL is where the response came from, after redirects.
	URL string
	// Referrer is the request's referrer after redirects, as Fetch has
	// it: the Referer its last hop carried, "no-referrer" for none, or ""
	// if it was not redirected.
	Referrer string
}

// self is the request r is a changed copy of, or r.
func (r *Request) self() *Request {
	if r.orig != nil {
		return r.orig
	}
	return r
}

// accept is the Accept header for each kind of request: Chrome's, less
// AVIF, which avrid does not decode and servers that see it offered send.
var accept = [...]string{
	page.KindOther:      "*/*",
	page.KindDocument:   "text/html,application/xhtml+xml,application/xml;q=0.9,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
	page.KindImage:      "image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8",
	page.KindStyle:      "text/css,*/*;q=0.1",
	page.KindFont:       "*/*",
	page.KindScript:     "*/*",
	page.KindModule:     "*/*",
	page.KindJSONModule: "application/json,*/*;q=0.5",
	page.KindCSSModule:  "text/css,*/*;q=0.1",
	page.KindTrack:      "*/*",
}

// fetchDest and fetchMode are the destination and mode of each kind of
// request, as Sec-Fetch-Dest and Sec-Fetch-Mode give them.
var (
	fetchDest = [...]string{page.KindOther: "empty", page.KindDocument: "document", page.KindImage: "image",
		page.KindStyle: "style", page.KindFont: "font", page.KindScript: "script", page.KindModule: "script", page.KindJSONModule: "json",
		page.KindCSSModule: "style", page.KindTrack: "track"}
	fetchMode = [...]string{page.KindOther: "no-cors", page.KindDocument: "navigate", page.KindImage: "no-cors",
		page.KindStyle: "no-cors", page.KindFont: "cors", page.KindScript: "no-cors", page.KindModule: "cors", page.KindJSONModule: "cors",
		page.KindCSSModule: "cors", page.KindTrack: "no-cors"}
)

// acceptEncoding is the content codings the browser decodes, as Chrome
// offers them.
const acceptEncoding = "gzip, deflate, br, zstd"

// zstdWindow is the largest window a zstd response may have, as RFC 9659
// asks of HTTP's zstd and Chrome holds to.
const zstdWindow = 8 << 20

// network is how the browser fetches over the network.
type network struct {
	client *http.Client
	// streams sends the requests whose bodies are read as they come, for
	// as long as they come.
	streams   *http.Client
	jar       *cookies.Jar
	ua, langs string
	hints     *clientHints
	maxBody   int
	// auth answers the servers that ask for credentials, and proxy is the
	// proxy requests go through; each nil if there are none.
	auth  *authCache
	proxy *proxying
	// allow, if set, reports why a request may not go where a redirect
	// sends it, and hopped is told of each redirect, the response that
	// sends it and the request it makes, and why that may not be made.
	allow  func(r *Request, u string) error
	hopped func(r *Request, resp *http.Response, next *http.Request) error
	// routed reports whether a route is set up, while which requests
	// bypass the cache.
	routed func() bool
}

// fetch loads the resource r asks for: a file: URL from disk, http and
// https over the network, with the headers Chrome sends.
func (n *network) fetch(r *Request) ([]byte, error) {
	p, err := url.Parse(r.URL)
	if err != nil {
		return nil, err
	}
	switch p.Scheme {
	case "file":
		return os.ReadFile(localPath(p))
	case "http", "https":
		resp, body, err := n.do(r, p)
		if err != nil {
			return nil, err
		}
		rep := Reply{Status: resp.StatusCode, StatusText: statusText(resp), Header: resp.Header, URL: resp.Request.URL.String()}
		if f, ok := resp.Request.Context().Value(requestKey{}).(*flight); ok && resp.Request.Response != nil {
			rep.Referrer = cmp.Or(f.referrer, "no-referrer")
		}
		return answered(r, rep, body)
	}
	return nil, errors.New("cannot load " + r.URL)
}

// answered is what a fetch of r gives that got rep and body back: the
// body, or for a status not 2xx, an error, unless r takes a Reply.
func answered(r *Request, rep Reply, body []byte) ([]byte, error) {
	if r.got != nil {
		*r.got = rep
	}
	if r.Reply != nil {
		*r.Reply = rep
		if r.Kind != page.KindDocument || r.direct {
			return body, nil
		}
	}
	// A page the server answers with an error status shows what it
	// sends, as Chrome does: a 404 page, or a 429's CAPTCHA.
	if rep.Status/100 != 2 && (r.Kind != page.KindDocument || len(body) == 0) {
		return nil, fmt.Errorf("%s: %d %s", r.URL, rep.Status, rep.StatusText)
	}
	if ct := rep.Header.Get("Content-Type"); !js.ModuleMIME(r.Kind, ct) {
		return nil, &js.ModuleMIMEError{URL: r.URL, Kind: r.Kind, Type: ct}
	}
	return body, nil
}

// statusText is the reason phrase of resp's status.
func statusText(resp *http.Response) string {
	if _, t, ok := strings.Cut(resp.Status, " "); ok {
		return t
	}
	return http.StatusText(resp.StatusCode)
}

// do sends r, to p, and reads its response's body, decoded. A top-level
// page whose response asks for client hints the request did not send, in
// Critical-CH, is asked for again with them, once, as in Chrome.
func (n *network) do(r *Request, p *url.URL) (*http.Response, []byte, error) {
	// A route's fetch goes where Playwright's own requests may.
	if unsafePort(p) && !r.direct {
		return nil, nil, errUnsafePort
	}
	f := newFlight(r, p)
	f.cacheMode = cacheMode(r)
	if r.revalidating {
		f.cacheMode = "no-cache"
	}
	if r.Timing != nil {
		f.clock = newClock(r.Timing.Start)
	}
	for try := 0; ; try++ {
		req, sent, err := n.request(f, p)
		if err != nil {
			return nil, nil, err
		}
		resp, err := n.client.Do(req)
		if err != nil {
			return nil, nil, netError(err)
		}
		n.takeCookies(f, resp)
		if again, err := n.challenged(f, p, resp); again || err != nil {
			resp.Body.Close()
			if err != nil {
				return nil, nil, err
			}
			continue
		}
		if f.authOrigin != "" && resp.StatusCode != http.StatusUnauthorized {
			n.auth.remember(resp.Request.URL)
		}
		if topLevel(r) && n.hints.accept(resp.Request.URL, resp.Header, sent) && try == 0 {
			resp.Body.Close()
			f.refetch = true
			if f.clock != nil {
				f.clock.again(false)
			}
			continue
		}
		if r.handOff != nil {
			rep := Reply{Status: resp.StatusCode, StatusText: statusText(resp), Header: resp.Header, URL: resp.Request.URL.String()}
			sniffs := resp.Header.Get("Content-Type") == ""
			if take := r.handOff(rep, nil); take != nil || sniffs {
				raw := &counted{r: resp.Body}
				resp.Body = struct {
					io.Reader
					io.Closer
				}{raw, resp.Body}
				dec, err := n.decoding(resp)
				if err != nil {
					resp.Body.Close()
					return nil, nil, err
				}
				// The first 512 bytes, as MimeSniffingThrottle waits for.
				in := bufio.NewReaderSize(dec, 512)
				if sniffs {
					head, _ := in.Peek(512)
					take = r.handOff(rep, append([]byte{}, head...))
				}
				if take != nil {
					if r.got != nil {
						*r.got = rep
					}
					take(struct {
						io.Reader
						io.Closer
					}{in, dec})
					return nil, nil, &NetError{Code: "ERR_ABORTED", Err: errHandedOff}
				}
				body, err := io.ReadAll(capRead(in, n.maxBody))
				dec.Close()
				resp.Body.Close()
				if err == nil && f.clock != nil {
					*r.Timing = f.clock.done(f, resp, raw.n, len(body))
				}
				return resp, body, err
			}
		}
		body, encoded, err := n.read(resp)
		resp.Body.Close()
		if err == nil && f.clock != nil {
			*r.Timing = f.clock.done(f, resp, encoded, len(body))
		}
		return resp, body, err
	}
}

// request is the HTTP request the flight makes to p, with the client
// hints it sends.
func (n *network) request(f *flight, p *url.URL) (*http.Request, []string, error) {
	r := f.r
	method := r.Method
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if len(r.Body) > 0 {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequest(method, r.URL, body)
	if err != nil {
		return nil, nil, err
	}
	ctx := context.WithValue(context.Background(), requestKey{}, f)
	if f.clock != nil {
		ctx = httptrace.WithClientTrace(ctx, f.clock.trace())
	}
	req = req.WithContext(ctx)
	h := req.Header
	m := mode(r)
	sent := n.hints.add(h, p, r.Referrer, topLevel(r))
	if m == "navigate" {
		h.Set("Upgrade-Insecure-Requests", "1")
	}
	h.Set("User-Agent", n.ua)
	a := accept[page.KindOther]
	if k := r.Kind.Base(); int(k) < len(accept) {
		a = accept[k]
	}
	h.Set("Accept", a)
	// Elements that fetch with CORS name their origin even to their own,
	// as Blink has them; fetch and XMLHttpRequest only to another.
	if o := originHeader(r, p); o != "" {
		h.Set("Origin", o)
	}
	secFetch(h, r, p, fetchSite(siteFrom(r), p))
	f.referrer = js.Referrer(r.Referrer, p, r.ReferrerPolicy)
	if f.referrer != "" {
		h.Set("Referer", f.referrer)
	}
	h.Set("Accept-Encoding", acceptEncoding)
	h.Set("Accept-Language", n.langs)
	for k, vs := range r.Header {
		h[k] = vs
	}
	if n.routed != nil && n.routed() {
		cacheHeaders(h, "reload")
	} else {
		cacheHeaders(h, r.Cache)
	}
	n.authorize(f, p, h)
	n.sendCookies(f, req)
	return req, sent, nil
}

// challenged reports whether the flight's request to p is to be sent
// again for resp, a server's or the proxy's asking for credentials, with
// them, or the error it fails with for want of them.
func (n *network) challenged(f *flight, p *url.URL, resp *http.Response) (bool, error) {
	u := resp.Request.URL
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if n.auth == nil || f.authOrigin != "" || webOrigin(u) != webOrigin(p) || !f.credentials(u) ||
			!asksBasic(resp.Header, "WWW-Authenticate") {
			return false, nil
		}
		if !n.auth.forOrigin(u) {
			return false, &NetError{Code: "ERR_INVALID_AUTH_CREDENTIALS"}
		}
		f.authOrigin = webOrigin(u)
		return true, nil
	case http.StatusProxyAuthRequired:
		if n.proxy == nil || n.proxy.For(u) == nil || f.proxyAsked {
			return false, nil
		}
		if n.proxy.p.Username == "" || !asksBasic(resp.Header, "Proxy-Authenticate") {
			return false, &NetError{Code: "ERR_INVALID_AUTH_CREDENTIALS"}
		}
		f.proxyAsked = true
		n.proxy.authed.Store(true)
		return true, nil
	}
	return false, nil
}

// authorize gives h, the headers of the flight's request to u, the
// credentials it sends: the server's, once it asked or it asked for
// another URL of u's directory, and the proxy's for a request through it
// it would not tunnel, once it asked.
func (n *network) authorize(f *flight, u *url.URL, h http.Header) {
	if a := n.auth; a != nil && h.Get("Authorization") == "" && f.credentials(u) && a.forOrigin(u) &&
		(f.authOrigin == webOrigin(u) || a.known(u)) {
		h.Set("Authorization", basicAuth(a.creds.Username, a.creds.Password))
	}
	h.Del("Proxy-Authorization")
	if x := n.proxy; x != nil && u.Scheme == "http" && x.For(u) != nil {
		if a := x.auth(); a != "" {
			h.Set("Proxy-Authorization", a)
		}
	}
}

// requestKey keys the flight an HTTP request is made for in its context.
type requestKey struct{}

// dest is r's destination.
func dest(r *Request) string {
	if r.Dest != "" {
		return r.Dest
	}
	if k := r.Kind.Base(); int(k) < len(fetchDest) {
		return fetchDest[k]
	}
	return fetchDest[page.KindOther]
}

// mode is r's mode.
func mode(r *Request) string {
	if r.Mode != "" {
		return r.Mode
	}
	if r.Kind&page.KindCORS != 0 {
		return "cors"
	}
	if k := r.Kind.Base(); int(k) < len(fetchMode) {
		return fetchMode[k]
	}
	return fetchMode[page.KindOther]
}

// credentialsMode is r's credentials mode: include for a resource an
// element's crossorigin attribute asks it of, "" for its mode's.
func credentialsMode(r *Request) string {
	if r.Credentials == "" && r.Kind&page.KindCredentials != 0 {
		return "include"
	}
	return r.Credentials
}

// topLevel reports whether r is for a page in a tab of its own.
func topLevel(r *Request) bool { return r.Kind == page.KindDocument && dest(r) == "document" }

// secFetch sets the Fetch metadata headers of request r to u in h, whose
// Sec-Fetch-Site is site: none if u is not potentially trustworthy.
func secFetch(h http.Header, r *Request, u *url.URL, site string) {
	for _, k := range [...]string{"Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-User", "Sec-Fetch-Dest"} {
		delete(h, k)
	}
	if !trustworthy(u) {
		return
	}
	m := mode(r)
	h.Set("Sec-Fetch-Site", site)
	h.Set("Sec-Fetch-Mode", m)
	if m == "navigate" && r.User {
		h.Set("Sec-Fetch-User", "?1")
	}
	h.Set("Sec-Fetch-Dest", dest(r))
}

// redirect updates the headers of a request redirected to req, after
// those in via, as Chrome does, having kept the cookies the redirect
// set: Sec-Fetch-Site the least related of the sites the request went
// to, the client hints the new URL gets and the cookies it is sent.
func (n *network) redirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 20 {
		return errors.New("stopped after 20 redirects")
	}
	f, ok := req.Context().Value(requestKey{}).(*flight)
	if unsafePort(req.URL) && (!ok || !f.r.direct) {
		return errUnsafePort
	}
	if !ok {
		return nil
	}
	r := f.r
	if r.preflight {
		return http.ErrUseLastResponse
	}
	if n.allow != nil {
		if err := n.allow(r, req.URL.String()); err != nil {
			return err
		}
	}
	// A redirect changes the method as fetch has it, keeping a PUT where
	// a 302 has Go send a GET.
	if resp := req.Response; resp != nil {
		if m := redirectMethod(via[len(via)-1].Method, resp.StatusCode); m != req.Method {
			req.Method = m
			if len(r.Body) > 0 {
				req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(r.Body)), int64(len(r.Body))
				req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(r.Body)), nil }
			}
		}
	}
	if n.hopped != nil && req.Response != nil && !r.direct {
		if err := n.hopped(r, req.Response, req); err != nil {
			return err
		}
	}
	if req.Response != nil {
		n.takeCookies(f, req.Response)
	}
	if webOrigin(req.URL) != f.initiator {
		f.crossed = true
	}
	if f.clock != nil {
		f.clock.again(true)
	}
	n.sendCookies(f, req)
	h := req.Header
	n.authorize(f, req.URL, h)
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "sec-ch-") {
			delete(h, k)
		}
	}
	n.hints.add(h, req.URL, r.Referrer, topLevel(r))
	// Each hop's Referer comes from the one the hop before carried and the
	// request's policy, as Fetch and Chrome have it, not from the URL
	// redirected from, as Go's client sets it; a redirect's
	// Referrer-Policy header sets the policy of the hops after it, as
	// Fetch's "set request's referrer policy on redirect" does.
	h.Del("Referer")
	if resp := req.Response; resp != nil {
		if p := page.HeaderReferrerPolicy(resp.Header.Values("Referrer-Policy")); p != "" {
			f.policy = p
		}
	}
	f.referrer = js.Referrer(f.referrer, req.URL, f.policy)
	if f.referrer != "" {
		h.Set("Referer", f.referrer)
	}
	site := fetchSite(siteFrom(r), req.URL)
	for _, v := range via {
		site = widerSite(site, fetchSite(siteFrom(r), v.URL))
	}
	secFetch(h, r, req.URL, site)
	return nil
}

// originOf is the origin of the page at from, which a request other than
// GET or HEAD it sends names in Origin: none for a page not over http.
func originOf(from string) string {
	f, err := initiatorURL(from)
	if err != nil || f.Scheme != "http" && f.Scheme != "https" {
		return ""
	}
	return f.Scheme + "://" + f.Host
}

// initiatorURL parses from, the URL of the document or worker a request
// comes from, as the URL its origin and site are of: for a blob URL, as a
// worker started from one has, the URL the blob URL holds, whose origin
// the URL Standard gives it.
func initiatorURL(from string) (*url.URL, error) {
	f, err := url.Parse(from)
	if err == nil && f.Scheme == "blob" {
		return url.Parse(f.Opaque)
	}
	return f, err
}

// newNetwork is the network whose fetch is the browser's Fetch without
// Options.Fetch.
func newNetwork(opt *Options, jar *cookies.Jar) *network {
	langs := opt.Languages
	if len(langs) == 0 {
		langs = js.Languages()
	}
	n := &network{jar: jar, ua: opt.UserAgent, langs: js.AcceptLanguage(langs), hints: &clientHints{dark: opt.Dark}, maxBody: opt.MaxBody}
	if n.ua == "" {
		n.ua = js.UserAgent
	}
	if n.maxBody <= 0 {
		n.maxBody = 1 << 30
	}
	if c := opt.HTTPCredentials; c != nil {
		n.auth = &authCache{creds: c}
	}
	n.routed = opt.routed
	cache := &cacheTransport{cache: opt.httpCache, next: http.DefaultTransport, bypass: n.routed}
	if cache.cache == nil {
		cache.cache = newHTTPCache()
	}
	n.client = &http.Client{Timeout: 30 * time.Second, CheckRedirect: n.redirect, Transport: cache}
	// A stream may last as long as the page wants it, but its response
	// must start coming as soon as another's.
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = streamWait
	n.streams = &http.Client{Transport: t, CheckRedirect: n.redirect}
	// newTab refuses a proxy whose server is not a URL.
	if x, err := newProxying(opt.Proxy); opt.Proxy != nil && err == nil {
		n.proxy = x
		ct := http.DefaultTransport.(*http.Transport).Clone()
		for _, t := range []*http.Transport{ct, t} {
			t.Proxy = func(req *http.Request) (*url.URL, error) { return x.For(req.URL), nil }
			// A tunnel's CONNECT sends the proxy's credentials unasked.
			t.GetProxyConnectHeader = func(context.Context, *url.URL, string) (http.Header, error) {
				if x.p.Username == "" || x.url.Scheme == "socks5" {
					return nil, nil
				}
				return http.Header{"Proxy-Authorization": {basicAuth(x.p.Username, x.p.Password)}}, nil
			}
		}
		cache.next = ct
	}
	return n
}

// streamWait is how long a stream's response may take to start.
const streamWait = 30 * time.Second

var errTooLarge = errors.New("net::ERR_FILE_TOO_BIG")

// A capped reader reads up to max bytes from r, failing past them.
type capped struct {
	r    io.Reader
	left int
}

func capRead(r io.Reader, max int) io.Reader { return &capped{r, max} }

func (c *capped) Read(p []byte) (int, error) {
	if c.left <= 0 {
		var one [1]byte
		n, err := c.r.Read(one[:])
		if n > 0 {
			return 0, errTooLarge
		}
		return 0, err
	}
	n, err := c.r.Read(p[:min(len(p), c.left)])
	c.left -= n
	return n, err
}

// read reads resp's body, undoing the content codings it names, and
// how many bytes it was before.
func (n *network) read(resp *http.Response) ([]byte, int, error) {
	body, err := io.ReadAll(capRead(resp.Body, n.maxBody))
	if err != nil || len(body) == 0 {
		return body, len(body), err
	}
	encoded := len(body)
	codings := headerTokens(resp.Header.Values("Content-Encoding"))
	for i := len(codings) - 1; i >= 0; i-- {
		switch codings[i] {
		case "gzip", "x-gzip":
			var z *gzip.Reader
			if z, err = gzip.NewReader(bytes.NewReader(body)); err == nil {
				body, err = io.ReadAll(capRead(z, n.maxBody))
			}
		case "deflate":
			// Deflate is zlib's format, though some servers send it raw.
			z, zerr := zlib.NewReader(bytes.NewReader(body))
			if zerr != nil {
				z = flate.NewReader(bytes.NewReader(body))
			}
			body, err = io.ReadAll(capRead(z, n.maxBody))
		case "br":
			body, err = brotli.DecodeAll(body, n.maxBody)
		case "zstd":
			body, err = zstd.DecodeAll(body, n.maxBody, zstdWindow)
		case "identity":
		default:
			err = errors.New("unknown content coding")
		}
		if err != nil {
			return nil, encoded, fmt.Errorf("%s: %s: %w", resp.Request.URL, codings[i], err)
		}
	}
	return body, encoded, nil
}

// localPath is the file a file: URL names: on Windows, file:///C:/x and,
// as Chrome reads it, file://C:/x name C:\x.
func localPath(u *url.URL) string {
	p := u.Path
	switch {
	case filepath.VolumeName(u.Host) != "":
		p = u.Host + p
	case len(p) > 2 && p[0] == '/' && filepath.VolumeName(p[1:]) != "":
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

// counted counts the bytes read through it.
type counted struct {
	r io.Reader
	n int
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}
