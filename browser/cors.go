package browser

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// A corsFlight is how CORS goes for a request a document makes, as the
// Fetch standard has it and Chrome holds pages to it, on its way through
// its redirects: one in cors or same-origin mode, whose responses from
// other origins the page reads only if they let it, or in no-cors mode,
// whose responses from other origins it does not read.
type corsFlight struct {
	mode string
	// origin is the origin of the document that made the request, first
	// the URL it was made for and at the one it is at after its
	// redirects so far, made there with method.
	origin, first, at, method string
	// include is set for a request that sends credentials to any origin.
	include bool
	// unsafe are the headers a script gave the request that only a
	// preflight lets it send to another origin: lowercased, sorted.
	unsafe []string
	// flag, the CORS flag, is set once the request went to another origin
	// than its own, from when its responses must let it read them;
	// tainted once a redirect took it from another origin than its own to
	// a third, from when its origin is opaque.
	flag, tainted bool
	// what is what Chrome calls the request in the console.
	what string
}

// corsBegin starts r's CORS flight, if CORS holds r to it: an error if r
// may not be made, one in same-origin mode to another origin.
func (g *gate) corsBegin(r *Request) error {
	m := mode(r)
	if r.preflight || r.Kind == page.KindDocument || m == "navigate" {
		return nil
	}
	o := requestOrigin(r)
	u, err := url.Parse(r.URL)
	if o == "" || err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return nil
	}
	c := &corsFlight{mode: m, origin: o, first: r.URL, at: r.URL, method: requestMethod(r), include: credentialsMode(r) == "include", what: corsWhat(r)}
	r.cors = c
	if m == "no-cors" {
		return nil
	}
	if r.initiator == "fetch" || r.initiator == "xmlhttprequest" {
		c.unsafe = unsafeHeaders(r.Header)
	}
	c.flag = webOrigin(u) != o
	if c.flag && m == "same-origin" {
		return &js.Blocked{Message: "Fetch API cannot load " + r.URL + `. Request mode is "same-origin" but the URL's origin is not same as the request origin ` + o + "."}
	}
	return nil
}

// requestOrigin is the origin of the document that made r, "" for a
// request the browser makes itself.
func requestOrigin(r *Request) string {
	if r.Isolation.Origin != "" {
		return r.Isolation.Origin
	}
	if r.Referrer == "" {
		return ""
	}
	u, err := initiatorURL(r.Referrer)
	if err != nil {
		return ""
	}
	return webOrigin(u)
}

func requestMethod(r *Request) string {
	if r.Method == "" {
		return http.MethodGet
	}
	return r.Method
}

// corsWhat is what Chrome calls a request like r in the console.
func corsWhat(r *Request) string {
	switch r.initiator {
	case "fetch":
		return "fetch"
	case "xmlhttprequest":
		return "XMLHttpRequest"
	case "eventsource":
		return "resource"
	}
	switch r.Kind.Base() {
	case page.KindImage:
		return "image"
	case page.KindStyle, page.KindCSSModule:
		return "CSS stylesheet"
	case page.KindFont:
		return "font"
	case page.KindScript, page.KindModule, page.KindJSONModule:
		return "script"
	}
	return "resource"
}

// sentOrigin is the origin the request names, "null" once it is tainted.
func (c *corsFlight) sentOrigin() string {
	if c.tainted {
		return "null"
	}
	return c.origin
}

// preflighted reports whether the request may go to another origin only
// once a preflight lets it.
func (c *corsFlight) preflighted() bool { return !safelistedMethod(c.method) || len(c.unsafe) > 0 }

// typ is the type of the response the request gets: cors for one CORS
// let it read from another origin, opaque for one from another origin
// in no-cors mode, else basic.
func (c *corsFlight) typ() string {
	switch {
	case c == nil:
		return "basic"
	case c.flag:
		return "cors"
	case c.mode == "no-cors":
		if u, err := url.Parse(c.at); err != nil || c.tainted || webOrigin(u) != c.origin {
			return "opaque"
		}
	}
	return "basic"
}

// corsRedirect takes r's CORS flight on to `to`, where a response with
// status and header h redirects it, giving next, the header of the
// request the redirect makes if the network makes it, the Origin it
// names: an error if CORS blocks the redirect, or the request it makes.
func (g *gate) corsRedirect(r *Request, status int, h http.Header, to string, next http.Header) error {
	c := r.cors
	if c == nil {
		return nil
	}
	if c.flag && c.mode == "cors" {
		if code, hint := access(h, c.sentOrigin(), c.include); code != corsOK {
			return c.blocked(code, hint, false)
		}
	}
	v, err := url.Parse(to)
	if err != nil {
		return nil
	}
	if v.User != nil && (c.mode == "cors" && (c.tainted || webOrigin(v) != c.origin) || c.flag) {
		// Chrome names no location.
		return c.blocked(corsRedirectCredentials, "", false)
	}
	if at, err := url.Parse(c.at); err == nil && webOrigin(v) != webOrigin(at) && webOrigin(at) != c.origin {
		c.tainted = true
	}
	c.at, c.method = to, redirectMethod(c.method, status)
	if c.mode == "no-cors" {
		return nil
	}
	if webOrigin(v) != c.origin {
		c.flag = true
	}
	if c.flag && c.mode == "same-origin" {
		return c.blocked(corsDisallowedByMode, "", false)
	}
	if next != nil && (c.flag || c.method != http.MethodGet && c.method != http.MethodHead) {
		next.Set("Origin", c.sentOrigin())
	}
	return g.preflight(r)
}

// corsResponse is the error of a response with rep to r if CORS keeps r's
// page from reading it.
func (g *gate) corsResponse(r *Request, rep Reply) error {
	c := r.cors
	if c == nil {
		return nil
	}
	// A Fetch of its own may have followed redirects out of the gate's
	// sight.
	if rep.URL != "" && rep.URL != c.at {
		c.at = rep.URL
		if u, err := url.Parse(rep.URL); err == nil && c.mode != "no-cors" && webOrigin(u) != c.origin {
			c.flag = true
		}
	}
	if !c.flag || c.mode != "cors" {
		return nil
	}
	if code, hint := access(rep.Header, c.sentOrigin(), c.include); code != corsOK {
		return c.blocked(code, hint, false)
	}
	return nil
}

// preflight asks the server whether r, on its CORS flight, may be made
// to another origin, if it must, as Chrome does: unless the answer of
// one before, for the same origin, URL and network isolation key, that
// has not expired, lets it, or routes are set up, Playwright answering
// preflights itself then.
func (g *gate) preflight(r *Request) error {
	c := r.cors
	if c == nil || !c.flag || !c.preflighted() || g.opt.routed != nil && g.opt.routed() {
		return nil
	}
	key := preflightKey{origin: c.origin, url: c.at, top: r.Isolation.Top, frame: r.Isolation.Origin}
	if u, err := url.Parse(r.Isolation.Origin); err == nil && u.Host != "" {
		key.frame = cookies.Site(u)
	}
	if !c.tainted && g.preflights.allows(key, c) {
		return nil
	}
	h := http.Header{"Access-Control-Request-Method": {c.method}, "Origin": {c.sentOrigin()}}
	if len(c.unsafe) > 0 {
		h.Set("Access-Control-Request-Headers", strings.Join(c.unsafe, ","))
	}
	var rep Reply
	p := &Request{URL: c.at, Kind: page.KindOther, Dest: dest(r), Mode: "cors", Referrer: r.Referrer, Header: h, Method: http.MethodOptions,
		Credentials: "omit", Isolation: r.Isolation, Reply: &rep, preflight: true}
	if _, err := g.opt.Fetch(p); err != nil {
		return err
	}
	if redirectTo(c.at, rep.Status, rep.Header) != "" {
		return c.blocked(corsPreflightRedirect, "", true)
	}
	if code, hint := access(rep.Header, c.sentOrigin(), c.include); code != corsOK {
		return c.blocked(code, hint, true)
	}
	if rep.Status != 0 && (rep.Status < 200 || rep.Status > 299) {
		return c.blocked(corsPreflightStatus, "", true)
	}
	e := &preflightEntry{include: c.include}
	var ok bool
	if e.methods, ok = allowList(rep.Header, "Access-Control-Allow-Methods", false); !ok {
		return c.blocked(corsBadMethods, "", false)
	}
	if e.headers, ok = allowList(rep.Header, "Access-Control-Allow-Headers", true); !ok {
		return c.blocked(corsBadHeaders, "", false)
	}
	if !e.allowsMethod(c.method) {
		return c.blocked(corsMethodRefused, c.method, false)
	}
	if name := e.refused(c.unsafe); name != "" {
		return c.blocked(corsHeaderRefused, name, false)
	}
	// PreflightCache::AppendEntry keeps no answer for a URL of 1024
	// bytes or more.
	if !c.tainted && len(c.at) < 1024 {
		e.expires = time.Now().Add(maxAge(rep.Header.Get("Access-Control-Max-Age")))
		g.preflights.put(key, e)
	}
	return nil
}

// corsFulfilled gives rep, a route's answer to r, what Playwright adds to
// one to a request that names its origin to another: that origin and its
// credentials allowed, unless the route allowed an origin itself.
func corsFulfilled(r *Request, rep *Reply) {
	u, err := url.Parse(r.URL)
	if err != nil {
		return
	}
	o := originHeader(r, u)
	if o == "" || u.Scheme != "http" && u.Scheme != "https" || webOrigin(u) == o || len(rep.Header.Values("Access-Control-Allow-Origin")) > 0 {
		return
	}
	rep.Header.Set("Access-Control-Allow-Origin", o)
	rep.Header.Set("Access-Control-Allow-Credentials", "true")
	rep.Header.Set("Vary", "Origin")
}

// originHeader is the Origin header request r to p sends, "" for none: the
// origin of the document that made it for a request other than GET or
// HEAD, a CORS request to another origin and one an element makes with
// CORS, "null" once a redirect tainted it.
func originHeader(r *Request, p *url.URL) string {
	o := originOf(r.Referrer)
	method := requestMethod(r)
	if o == "" || (method == http.MethodGet || method == http.MethodHead) && (mode(r) != "cors" || dest(r) == "empty" && o == p.Scheme+"://"+p.Host) {
		return ""
	}
	if r.cors != nil && r.cors.tainted {
		return "null"
	}
	return o
}

// redirectMethod is the method a request by method makes when a response
// with status redirects it: GET for a 303 but of HEAD, and for a 301 or
// 302 of a POST.
func redirectMethod(method string, status int) string {
	if status == 303 && method != http.MethodHead || (status == 301 || status == 302) && method == http.MethodPost {
		return http.MethodGet
	}
	return method
}

// The reasons CORS blocks a request, as Chrome has them.
const (
	corsOK = iota
	corsMissingOrigin
	corsWildcardOrigin
	corsMultipleOrigins
	corsInvalidOrigin
	corsOriginMismatch
	corsInvalidCredentials
	corsPreflightStatus
	corsPreflightRedirect
	corsBadMethods
	corsBadHeaders
	corsMethodRefused
	corsHeaderRefused
	corsRedirectCredentials
	corsDisallowedByMode
)

// blocked is the error of the request blocked for reason code, with the
// value hint it names, of the response to its preflight if preflight, as
// Chrome logs it.
func (c *corsFlight) blocked(code int, hint string, preflight bool) error {
	var b strings.Builder
	b.WriteString("Access to " + c.what + " at '" + c.at + "' ")
	if c.at != c.first {
		b.WriteString("(redirected from '" + c.first + "') ")
	}
	b.WriteString("from origin '" + c.origin + "' has been blocked by CORS policy: ")
	if preflight {
		b.WriteString("Response to preflight request doesn't pass access control check: ")
	}
	hint = consoleHint(hint)
	fetch, xhr := c.what == "fetch", c.what == "XMLHttpRequest"
	const valid = " Have the server send the header with a valid value."
	const withCredentials = " The credentials mode of requests initiated by the XMLHttpRequest is controlled by the withCredentials attribute."
	switch code {
	case corsMissingOrigin:
		b.WriteString("No 'Access-Control-Allow-Origin' header is present on the requested resource.")
	case corsWildcardOrigin:
		b.WriteString("The value of the 'Access-Control-Allow-Origin' header in the response must not be the wildcard '*' when the request's credentials mode is 'include'.")
		if xhr {
			b.WriteString(withCredentials)
		}
	case corsMultipleOrigins, corsInvalidOrigin, corsOriginMismatch:
		b.WriteString(map[int]string{
			corsMultipleOrigins: "The 'Access-Control-Allow-Origin' header contains multiple values '" + hint + "', but only one is allowed.",
			corsInvalidOrigin:   "The 'Access-Control-Allow-Origin' header contains the invalid value '" + hint + "'.",
			corsOriginMismatch:  "The 'Access-Control-Allow-Origin' header has a value '" + hint + "' that is not equal to the supplied origin.",
		}[code])
		if fetch {
			b.WriteString(valid)
		}
	case corsInvalidCredentials:
		b.WriteString("The value of the 'Access-Control-Allow-Credentials' header in the response is '" + hint + "' which must be 'true' when the request's credentials mode is 'include'.")
		if xhr {
			b.WriteString(withCredentials)
		}
	case corsPreflightStatus:
		b.WriteString("It does not have HTTP ok status.")
	case corsPreflightRedirect:
		b.WriteString("Redirect is not allowed for a preflight request.")
	case corsBadMethods:
		b.WriteString("Cannot parse Access-Control-Allow-Methods response header field in preflight response.")
	case corsBadHeaders:
		b.WriteString("Cannot parse Access-Control-Allow-Headers response header field in preflight response.")
	case corsMethodRefused:
		b.WriteString("Method " + hint + " is not allowed by Access-Control-Allow-Methods in preflight response.")
	case corsHeaderRefused:
		b.WriteString("Request header field " + hint + " is not allowed by Access-Control-Allow-Headers in preflight response.")
	case corsRedirectCredentials:
		b.WriteString("Redirect location '" + hint + "' contains a username and password, which is disallowed for cross-origin requests.")
	case corsDisallowedByMode:
		b.WriteString("Cross origin requests are not allowed by request mode.")
	}
	return &js.Blocked{Message: b.String(), Failed: true}
}

// consoleHint is s as Chrome writes a header's value in a message: its
// bytes not printable ASCII as \uXXXX.
func consoleHint(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c >= 0x20 && c <= 0x7e {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\u%04X`, c)
		}
	}
	return b.String()
}

// access is why a response with header h does not let a request from
// origin read it, with credentials if include, and the value that does
// not; corsOK if it does.
func access(h http.Header, origin string, include bool) (int, string) {
	acao, ok := headerValue(h, "Access-Control-Allow-Origin")
	switch {
	case ok && acao == "*":
		if include {
			return corsWildcardOrigin, ""
		}
		return corsOK, ""
	case !ok:
		return corsMissingOrigin, ""
	case acao != origin:
		if strings.ContainsAny(acao, " ,") {
			return corsMultipleOrigins, acao
		}
		if u, err := url.Parse(acao); acao != "null" && (err != nil || u.Scheme == "") {
			return corsInvalidOrigin, acao
		}
		return corsOriginMismatch, acao
	}
	if acac, _ := headerValue(h, "Access-Control-Allow-Credentials"); include && acac != "true" {
		return corsInvalidCredentials, acac
	}
	return corsOK, ""
}

// headerValue is header k of h, its values joined as one, and whether it
// has any.
func headerValue(h http.Header, k string) (string, bool) {
	vs := h.Values(k)
	return strings.Join(vs, ", "), len(vs) > 0
}

// A preflightKey is what a preflight's answer is kept by: the origin
// that asked, the URL asked about, and the network isolation key, the
// sites of the top-level document and of the frame that asked.
type preflightKey struct{ origin, url, top, frame string }

// A preflightEntry is what a preflight let requests do, until it expires:
// the methods and headers, lowercased, it allowed, for requests with
// credentials or, if not include, without.
type preflightEntry struct {
	methods, headers []string
	include          bool
	expires          time.Time
}

func (e *preflightEntry) allowsMethod(m string) bool {
	return slices.Contains(e.methods, m) || safelistedMethod(m) || !e.include && slices.Contains(e.methods, "*")
}

// refused is the first of headers the entry does not allow, "" if it
// allows them all.
func (e *preflightEntry) refused(headers []string) string {
	if !e.include && slices.Contains(e.headers, "*") {
		return ""
	}
	for _, name := range headers {
		if !slices.Contains(e.headers, name) {
			return name
		}
	}
	return ""
}

// preflights are the answers to preflights a browser keeps.
type preflights struct {
	mu sync.Mutex
	m  map[preflightKey]*preflightEntry
}

// allows reports whether a preflight answered before, for key, lets c's
// request be made without asking again. An answer that has expired or
// does not let it goes, as in PreflightCache::CheckIfRequestCanSkipPreflight.
func (p *preflights) allows(key preflightKey, c *corsFlight) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.m[key]
	if e != nil && time.Now().Before(e.expires) && (e.include || !c.include) && e.allowsMethod(c.method) && e.refused(c.unsafe) == "" {
		return true
	}
	delete(p.m, key)
	return false
}

func (p *preflights) put(key preflightKey, e *preflightEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[preflightKey]*preflightEntry{}
	}
	// PreflightCache::MayPurge drops 10 answers when a new one would make
	// more than 1024.
	if _, ok := p.m[key]; !ok && len(p.m) >= maxPreflights {
		n := 0
		for k := range p.m {
			if n++; n > 10 {
				break
			}
			delete(p.m, k)
		}
	}
	p.m[key] = e
}

// maxPreflights is how many preflights' answers a browser keeps.
const maxPreflights = 1024

// maxAge is how long a preflight's answer is kept, by its
// Access-Control-Max-Age: 5 seconds if it has none it understands, at
// most 2 hours.
func maxAge(v string) time.Duration {
	n, err := strconv.ParseInt(v, 10, 64)
	switch {
	case err != nil:
		return 5 * time.Second
	case n < 0:
		return 0
	}
	return time.Duration(min(n, 7200)) * time.Second
}

// allowList is the values of header k of h, a list of tokens, lowercased
// if lower, and whether it is one.
func allowList(h http.Header, k string, lower bool) ([]string, bool) {
	v, ok := headerValue(h, k)
	if !ok {
		return nil, true
	}
	var out []string
	for item := range strings.SplitSeq(v, ",") {
		item = strings.Trim(item, " \t")
		if item == "" {
			continue
		}
		if !isToken(item) {
			return nil, false
		}
		if lower {
			item = strings.ToLower(item)
		}
		out = append(out, item)
	}
	return out, true
}

func isToken(s string) bool {
	for i := range len(s) {
		c := s[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`"(),/:;<=>?@[\]{}`, c) >= 0 {
			return false
		}
	}
	return s != ""
}

func safelistedMethod(m string) bool {
	switch strings.ToUpper(m) {
	case http.MethodGet, http.MethodHead, http.MethodPost:
		return true
	}
	return false
}

// unsafeHeaders are the names, lowercased and sorted, of the headers of
// h that are not CORS-safelisted: those that are not, and all of them if
// those that are have more than 1024 bytes of values.
func unsafeHeaders(h http.Header) []string {
	var unsafe, safe []string
	size := 0
	for k, vs := range h {
		name, v := strings.ToLower(k), strings.Join(vs, ", ")
		if safelistedHeader(name, v) {
			safe = append(safe, name)
			size += len(v)
		} else {
			unsafe = append(unsafe, name)
		}
	}
	if size > 1024 {
		unsafe = append(unsafe, safe...)
	}
	slices.Sort(unsafe)
	return slices.Compact(unsafe)
}

// safelistedHeader reports whether a request may send header name, of
// value v, to another origin without a preflight.
func safelistedHeader(name, v string) bool {
	if len(v) > 128 {
		return false
	}
	switch name {
	case "accept":
		return !strings.ContainsFunc(v, unsafeHeaderByte)
	case "accept-language", "content-language":
		for i := range len(v) {
			c := v[i]
			if !('0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || strings.IndexByte(" *,-.;=", c) >= 0) {
				return false
			}
		}
		return true
	case "content-type":
		return safelistedType(strings.ToLower(v))
	case "range":
		return simpleRange(v)
	case "device-memory", "dpr", "downlink":
		return doubleLike(v)
	case "width", "viewport-width", "rtt":
		return v != "" && strings.Trim(v, "0123456789") == ""
	case "ect":
		return v == "slow-2g" || v == "2g" || v == "3g" || v == "4g"
	case "save-data":
		return strings.ToLower(v) == "on"
	}
	return false
}

func unsafeHeaderByte(r rune) bool {
	return r < 0x20 && r != '\t' || strings.ContainsRune("\"():<>?@[\\]{}\x7f", r)
}

// safelistedType reports whether content type t, lowercased, is one a
// form could send: application/x-www-form-urlencoded,
// multipart/form-data or text/plain.
func safelistedType(t string) bool {
	if strings.ContainsFunc(t, unsafeHeaderByte) {
		return false
	}
	essence, _, _ := strings.Cut(t, ";")
	switch strings.Trim(essence, " \t") {
	case "application/x-www-form-urlencoded", "multipart/form-data", "text/plain":
		return true
	}
	return false
}

// simpleRange reports whether v is a Range header of one range from a
// first byte, to a last byte not before it if it has one.
func simpleRange(v string) bool {
	r, ok := strings.CutPrefix(v, "bytes=")
	if !ok {
		return false
	}
	first, last, ok := strings.Cut(r, "-")
	a, err := strconv.ParseUint(first, 10, 63)
	if !ok || err != nil || first == "" || strings.Trim(first, "0123456789") != "" {
		return false
	}
	if last == "" {
		return true
	}
	b, err := strconv.ParseUint(last, 10, 63)
	return err == nil && strings.Trim(last, "0123456789") == "" && a <= b
}

// doubleLike reports whether v is digits, then a period and digits if it
// has one.
func doubleLike(v string) bool {
	whole, frac, dot := strings.Cut(v, ".")
	digits := func(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
	return digits(whole) && (!dot || digits(frac))
}

// corsFiltered is h, the header of a response of type typ to the request
// on CORS flight c, as the page may read it: none of an opaque one, the
// safelisted and those the server exposes of a cors one, and never the
// cookies it sets.
func corsFiltered(h http.Header, typ string, c *corsFlight) http.Header {
	out := http.Header{}
	if typ == "opaque" {
		return out
	}
	var exposed []string
	all := false
	if typ == "cors" {
		v, _ := headerValue(h, "Access-Control-Expose-Headers")
		for item := range strings.SplitSeq(v, ",") {
			item = strings.ToLower(strings.Trim(item, " \t"))
			all = all || item == "*" && !c.include
			exposed = append(exposed, item)
		}
	}
	for k, vs := range h {
		name := strings.ToLower(k)
		if name == "set-cookie" || name == "set-cookie2" {
			continue
		}
		if typ == "cors" && !all && !slices.Contains(exposed, name) {
			switch name {
			case "cache-control", "content-language", "content-length", "content-type", "expires", "last-modified", "pragma":
			default:
				continue
			}
		}
		out[k] = vs
	}
	return out
}
