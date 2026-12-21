package browser

import (
	"bytes"
	"container/list"
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/page"
)

// An httpCache is the HTTP cache a context's pages share, kept in memory
// as Chrome keeps the one of a profile it does not save to disk, which
// Playwright's contexts are: responses to GET requests, by the site of the
// top-level document and of the frame that asked for them and their URL,
// reused while fresh, revalidated once stale, and the least recently used
// dropped past cacheMax.
type httpCache struct {
	mu      sync.Mutex
	entries map[string]*cached
	// used orders the entries by when they were last used, the least
	// recently first.
	used list.List
	size int
}

// cacheMax is how much the cache keeps, Chrome's in-memory cache's size on
// a machine of more than 2.5 GB of memory, and cacheMaxEntry the largest
// response it keeps, an eighth of that, as Chrome's.
const (
	cacheMax      = 50 << 20
	cacheMaxEntry = cacheMax / 8
)

func newHTTPCache() *httpCache { return &httpCache{entries: map[string]*cached{}} }

// A cached response is one the cache keeps, with the times its request
// was sent and its response came, and the request's values of the
// headers its Vary names.
type cached struct {
	key        string
	status     int
	proto      string
	header     http.Header
	body       []byte
	vary       http.Header
	sent, came time.Time
	elem       *list.Element
	// staleUntil is when a response served stale while it is revalidated
	// may no longer be, set as it first is, under the cache's lock.
	staleUntil time.Time
}

// get is the response the cache keeps under key for a request with
// header h, nil if it keeps none whose Vary h matches.
func (c *httpCache) get(key string, h http.Header) *cached {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		return nil
	}
	for k := range e.vary {
		if strings.Join(h.Values(k), ", ") != strings.Join(e.vary.Values(k), ", ") {
			return nil
		}
	}
	c.used.MoveToBack(e.elem)
	return e
}

// put keeps e, in place of what the cache kept under its key, dropping the
// least recently used responses that no longer fit.
func (c *httpCache) put(e *cached) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remove(c.entries[e.key])
	c.entries[e.key] = e
	e.elem = c.used.PushBack(e)
	c.size += e.cost()
	for c.size > cacheMax && c.used.Len() > 0 {
		c.remove(c.used.Front().Value.(*cached))
	}
}

// drop forgets what the cache keeps under key.
func (c *httpCache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remove(c.entries[key])
}

func (c *httpCache) remove(e *cached) {
	if e == nil || c.entries[e.key] != e {
		return
	}
	delete(c.entries, e.key)
	c.used.Remove(e.elem)
	c.size -= e.cost()
}

// cost is what e counts as in the cache's size: its body and URL, and
// what its headers take.
func (e *cached) cost() int {
	n := len(e.body) + len(e.key)
	for k, vs := range e.header {
		for _, v := range vs {
			n += len(k) + len(v) + 4
		}
	}
	return n
}

// freshness is how long e is fresh from when it was made, and for how
// long after that it may be used while it is revalidated, as Chrome's
// HttpResponseHeaders::GetFreshnessLifetimes reckons them: never for a
// response that must be revalidated; fresh for its max-age or from its
// date to when it expires, else a tenth of the time from when it was last
// modified to its date, or forever for a permanent redirect or a response
// that is gone; stale for its stale-while-revalidate unless it says
// must-revalidate.
func (e *cached) freshness() (fresh, stale time.Duration) {
	h := e.header
	cc := headerTokens(h.Values("Cache-Control"))
	for _, d := range cc {
		if strings.EqualFold(d, "no-cache") || strings.EqualFold(d, "no-store") {
			return 0, 0
		}
	}
	if hasToken(h.Values("Pragma"), "no-cache") {
		return 0, 0
	}
	mustRevalidate, maxAge, hasMaxAge := false, time.Duration(0), false
	for _, d := range cc {
		switch {
		case strings.EqualFold(d, "must-revalidate"):
			mustRevalidate = true
		case len(d) >= 8 && strings.EqualFold(d[:8], "max-age=") && !hasMaxAge:
			maxAge, hasMaxAge = seconds(d[8:])
		case len(d) >= 23 && strings.EqualFold(d[:23], "stale-while-revalidate=") && stale == 0:
			stale, _ = seconds(d[23:])
		}
	}
	if mustRevalidate {
		stale = 0
	}
	if hasMaxAge {
		return maxAge, stale
	}
	date := e.date()
	if v := h.Get("Expires"); v != "" {
		if t, err := http.ParseTime(v); err == nil {
			return max(t.Sub(date), 0), stale
		}
	}
	switch e.status {
	case http.StatusOK, http.StatusNonAuthoritativeInfo, http.StatusPartialContent:
		if lm, err := http.ParseTime(h.Get("Last-Modified")); err == nil && !mustRevalidate && !lm.After(date) {
			return date.Sub(lm) / 10, stale
		}
	case http.StatusMultipleChoices, http.StatusMovedPermanently, http.StatusPermanentRedirect, http.StatusGone:
		return time.Duration(1<<63 - 1), stale
	}
	return 0, stale
}

// staleRevalidateTimeout is how long after a response is first used stale
// while it is revalidated it may be, Chrome's kStaleRevalidateTimeout.
const staleRevalidateTimeout = 60 * time.Second

// useStale reports whether e, stale, may be used now while it is
// revalidated, as HttpCache::Transaction::RequiresValidation has it: for
// a minute from when it first is.
func (c *httpCache) useStale(e *cached, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.staleUntil.IsZero() {
		e.staleUntil = now.Add(staleRevalidateTimeout)
	}
	return !now.After(e.staleUntil)
}

// date is when e says it was made, or when it came if it does not.
func (e *cached) date() time.Time {
	if t, err := http.ParseTime(e.header.Get("Date")); err == nil {
		return t
	}
	return e.came
}

// age is how old e is now, as RFC 9111 has a cache reckon it: the age it
// came with, or that its date gives it, whichever is more, and how long
// it has been kept since.
func (e *cached) age(now time.Time) time.Duration {
	apparent := max(e.came.Sub(e.date()), 0)
	age, _ := seconds(e.header.Get("Age"))
	corrected := age + e.came.Sub(e.sent)
	return max(apparent, corrected) + now.Sub(e.came)
}

// seconds is the number of seconds v, a header's value, gives, if it is
// one: as many as a duration holds for one too large.
func seconds(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" || strings.Trim(v, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n > int64(time.Duration(1<<63-1)/time.Second) {
		return time.Duration(1<<63 - 1), true
	}
	return time.Duration(n) * time.Second, true
}

func hasToken(vs []string, t string) bool {
	for _, v := range headerTokens(vs) {
		if strings.EqualFold(v, t) {
			return true
		}
	}
	return false
}

// response is e as a response to req.
func (e *cached) response(req *http.Request) *http.Response {
	resp := &http.Response{Status: strconv.Itoa(e.status) + " " + http.StatusText(e.status), StatusCode: e.status, Proto: e.proto,
		Header: e.header.Clone(), Body: io.NopCloser(bytes.NewReader(e.body)), ContentLength: int64(len(e.body)), Request: req}
	if req.Method == http.MethodHead {
		resp.Body = http.NoBody
	}
	resp.ProtoMajor, resp.ProtoMinor, _ = http.ParseHTTPVersion(e.proto)
	return resp
}

// cacheMode is how request r uses the cache, as the Fetch standard names
// the modes: its own, or for one in the default mode, that the headers a
// script gave it ask for: none for a conditional request, as Chrome
// passes it through, and reload or no-cache for those that ask for a
// response that is not cached or that is validated.
func cacheMode(r *Request) string {
	m := r.Cache
	if m != "" && m != "default" {
		return m
	}
	h := r.Header
	for _, k := range [...]string{"If-Modified-Since", "If-None-Match", "If-Unmodified-Since", "If-Match", "If-Range"} {
		if h.Get(k) != "" {
			return "no-store"
		}
	}
	cc := headerTokens(h.Values("Cache-Control"))
	for _, d := range cc {
		if strings.EqualFold(d, "no-cache") {
			return "reload"
		}
	}
	if hasToken(h.Values("Pragma"), "no-cache") {
		return "reload"
	}
	for _, d := range cc {
		if strings.EqualFold(d, "max-age=0") {
			return "no-cache"
		}
	}
	return "default"
}

// cacheHeaders adds to h the headers Chrome sends a server for cache mode
// m, which a request asks for by name, not by its headers, where a script
// did not set its own.
func cacheHeaders(h http.Header, m string) {
	if h.Get("Cache-Control") != "" {
		return
	}
	switch m {
	case "reload":
		h.Set("Pragma", "no-cache")
		h.Set("Cache-Control", "no-cache")
	case "no-cache":
		h.Set("Cache-Control", "max-age=0")
	}
}

// A cacheTransport sends requests through the cache: answering each from
// it when it may, sending it on otherwise, conditional if the response
// kept has validators, and keeping what comes back that it may keep.
type cacheTransport struct {
	cache *httpCache
	next  http.RoundTripper
	// bypass reports whether the cache is to be neither read nor kept
	// from, as while a route is set up, Playwright has Chrome keep what
	// comes back without reading it.
	bypass func() bool
}

func (t *cacheTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f, _ := req.Context().Value(requestKey{}).(*flight)
	if f == nil {
		return t.next.RoundTrip(req)
	}
	key := cacheKey(f, req.URL)
	switch req.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodPost, http.MethodDelete, http.MethodPatch, http.MethodPut:
		// A navigation's post is kept under its upload identifier, which
		// going back to its entry loads from the cache alone, as Chrome's
		// HttpCache does.
		upload := ""
		if req.Method == http.MethodPost && f.r.upload != 0 {
			upload = strconv.FormatUint(f.r.upload, 10) + "/" + key
			if f.cacheMode == "force-cache" {
				if e := t.cache.get(upload, req.Header); e != nil && (t.bypass == nil || !t.bypass()) {
					f.fromCache = true
					return e.response(req), nil
				}
				return nil, errCacheMiss
			}
		}
		// One that succeeds makes the response kept stale, as in
		// Chrome, which lets a PUT with no body pass by.
		now := time.Now()
		resp, err := t.next.RoundTrip(req)
		if err == nil && (req.Method != http.MethodPut || req.ContentLength > 0) && (resp.StatusCode/100 == 2 || resp.StatusCode/100 == 3) {
			t.cache.drop(key)
		}
		if err == nil && upload != "" && storable(resp) {
			return t.keep(upload, req, resp, now, time.Now()), nil
		}
		return resp, err
	default:
		return t.next.RoundTrip(req)
	}
	m := f.cacheMode
	if t.bypass != nil && t.bypass() || f.refetch && m != "no-store" {
		m = "reload"
	}
	var e *cached
	switch m {
	case "default", "no-cache", "force-cache", "only-if-cached":
		e = t.cache.get(key, req.Header)
	}
	now := time.Now()
	if e != nil {
		fresh, stale := e.freshness()
		age := e.age(now)
		switch {
		case m == "force-cache", m == "only-if-cached", m == "default" && fresh > age:
			f.fromCache = true
			return e.response(req), nil
		case m == "default" && fresh+stale > age && f.r.Kind != page.KindDocument && t.cache.useStale(e, now):
			// A subresource stale while it may be revalidated is used, and
			// revalidated in the background, as Blink's
			// ResourceFetcher::RevalidateStaleResource has it.
			f.fromCache = true
			if f.r.stale != nil {
				f.r.stale()
			} else {
				go t.revalidate(req, f)
			}
			return e.response(req), nil
		}
	}
	if m == "only-if-cached" {
		return nil, errCacheMiss
	}
	send := req
	etag, lm := "", ""
	if e != nil {
		etag, lm = e.header.Get("ETag"), e.header.Get("Last-Modified")
		if etag != "" || lm != "" {
			send = req.Clone(req.Context())
			if etag != "" {
				send.Header.Set("If-None-Match", etag)
			}
			if lm != "" {
				send.Header.Set("If-Modified-Since", lm)
			}
		}
	}
	resp, err := t.next.RoundTrip(send)
	if err != nil {
		return nil, err
	}
	came := time.Now()
	if send != req && resp.StatusCode == http.StatusNotModified {
		resp.Body.Close()
		u := &cached{key: e.key, status: e.status, proto: e.proto, header: e.header.Clone(), body: e.body, vary: e.vary, sent: now, came: came}
		for k, vs := range resp.Header {
			if kept(k) && !notUpdated(k) {
				u.header[k] = vs
			}
		}
		t.cache.put(u)
		f.revalidated = true
		out := u.response(req)
		out.Header["Set-Cookie"] = resp.Header["Set-Cookie"]
		return out, nil
	}
	if req.Method == http.MethodHead {
		// A HEAD is never kept by itself, and one that the server answers
		// in full replaces what was kept, as Chrome's
		// HttpCache::Transaction has it.
		if e != nil {
			t.cache.drop(key)
		}
		return resp, nil
	}
	if m == "no-store" || !storable(resp) {
		if e != nil && hasToken(resp.Header.Values("Cache-Control"), "no-store") {
			t.cache.drop(key)
		}
		return resp, nil
	}
	return t.keep(key, req, resp, now, came), nil
}

// keep has the cache keep resp, the answer to req sent at now that came at
// came, under key once its body has been read.
func (t *cacheTransport) keep(key string, req *http.Request, resp *http.Response, now, came time.Time) *http.Response {
	n := &cached{key: key, status: resp.StatusCode, proto: resp.Proto, header: http.Header{}, sent: now, came: came}
	for k, vs := range resp.Header {
		if kept(k) {
			n.header[k] = vs
		}
	}
	for _, k := range headerTokens(resp.Header.Values("Vary")) {
		if n.vary == nil {
			n.vary = http.Header{}
		}
		n.vary[http.CanonicalHeaderKey(k)] = req.Header.Values(k)
	}
	resp.Body = &keeping{ReadCloser: resp.Body, done: func(b []byte) {
		n.body = b
		t.cache.put(n)
	}}
	return resp
}

var errCacheMiss = &NetError{Code: "ERR_CACHE_MISS"}

// revalidate sends req, of flight f, again, conditional on what the cache
// keeps for it, which the response then updates or replaces.
func (t *cacheTransport) revalidate(req *http.Request, f *flight) {
	g := *f
	g.cacheMode, g.clock, g.fromCache, g.revalidated = "no-cache", nil, false, false
	ctx := context.WithValue(context.WithoutCancel(req.Context()), requestKey{}, &g)
	resp, err := t.RoundTrip(req.Clone(ctx))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
}

// cacheKey is what the cache keeps the response to a flight's request to
// u under: the sites of its top-level document and of the frame asking,
// a top-level document's own, and u.
func cacheKey(f *flight, u *url.URL) string {
	k := *u
	k.Fragment, k.RawFragment = "", ""
	frame := f.iso.Top
	if o, err := url.Parse(f.iso.Origin); err == nil && o.Host != "" {
		frame = cookies.Site(o)
	}
	top := f.iso.Top
	if f.r.Kind == page.KindDocument {
		frame = cookies.Site(u)
		if topLevel(f.r) {
			top = frame
		}
	}
	return top + " " + frame + " " + k.String()
}

// storable reports whether the cache may keep resp: one whose server
// does not forbid it, that varies by headers named, and that is not part
// of what was asked for.
func storable(resp *http.Response) bool {
	if hasToken(resp.Header.Values("Cache-Control"), "no-store") || resp.StatusCode == http.StatusPartialContent || resp.StatusCode < 200 {
		return false
	}
	for _, k := range headerTokens(resp.Header.Values("Vary")) {
		if k == "*" {
			return false
		}
	}
	return resp.ContentLength <= cacheMaxEntry
}

// kept reports whether the cache keeps the header k of a response: not
// those of the connection, nor the cookies it set, as in Chrome.
func kept(k string) bool {
	switch http.CanonicalHeaderKey(k) {
	case "Set-Cookie", "Set-Cookie2", "Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Connection", "Te", "Trailer",
		"Transfer-Encoding", "Upgrade":
		return false
	}
	return true
}

// notUpdated reports whether a 304 leaves the header k of the response it
// validates as it was, as Chrome leaves those of its body.
func notUpdated(k string) bool {
	switch k = http.CanonicalHeaderKey(k); k {
	case "Content-Location", "Content-Md5", "Etag", "Content-Encoding", "Content-Range", "Content-Type", "Content-Length",
		"X-Frame-Options", "X-Xss-Protection", "Www-Authenticate", "Proxy-Authorization":
		return true
	}
	return strings.HasPrefix(k, "X-Content-") || strings.HasPrefix(k, "X-Webkit-")
}

// A keeping body gives done what it read once it was read to its end,
// unless it was larger than the cache keeps.
type keeping struct {
	io.ReadCloser
	buf  []byte
	over bool
	done func([]byte)
}

func (k *keeping) Read(p []byte) (int, error) {
	n, err := k.ReadCloser.Read(p)
	if !k.over {
		if len(k.buf)+n > cacheMaxEntry {
			k.over, k.buf = true, nil
		} else {
			k.buf = append(k.buf, p[:n]...)
		}
	}
	if err == io.EOF && !k.over && k.done != nil {
		k.done(k.buf)
		k.done = nil
	}
	return n, err
}
