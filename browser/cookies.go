package browser

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/js"
)

// flight is a request on its way, through its redirects, as the Fetch
// standard follows it: whether it sends and takes cookies at each URL.
type flight struct {
	r   *Request
	iso js.Isolation
	// initiator is the origin of the document that made the request, ""
	// for one the user asked for in the browser itself.
	initiator string
	// tainted is set once a CORS request goes to another origin than
	// its own, after which a same-origin one sends no cookies.
	tainted bool
	// sameFirst is whether a no-cors request went first to its own
	// origin, which decides, as in Chrome, whether a same-origin one
	// sends cookies all the way.
	sameFirst bool
	// crossed is set once the flight is redirected to another origin
	// than its initiator's.
	crossed bool
	// policy is the referrer policy of the hop it is on: its request's
	// until a redirect's Referrer-Policy header sets another. referrer is
	// the Referer that hop carries, "" for none.
	policy, referrer string
	// clock times the flight, if its request asks for its timing.
	clock *clock
	// cacheMode is how the flight's request uses the HTTP cache;
	// refetch is set for one sent again, which does not read it.
	// fromCache is set once the cache answered it, revalidated once a
	// server said what the cache kept is still good.
	cacheMode                       string
	refetch, fromCache, revalidated bool
	// authOrigin is the origin that asked for the credentials, which the
	// flight then sends it; proxyAsked is set once the proxy asked for
	// its own.
	authOrigin string
	proxyAsked bool
}

// newFlight is r's flight to p: in the isolation of the document that
// asked for it, that of a top-level document at its Referrer if it has
// none, or of one at p for a request the browser makes itself.
func newFlight(r *Request, p *url.URL) *flight {
	f := &flight{r: r, iso: r.Isolation, policy: r.ReferrerPolicy}
	if f.iso == (js.Isolation{}) {
		at := r.Referrer
		if at == "" {
			at = p.String()
		}
		if u, err := url.Parse(at); err == nil {
			s := cookies.Site(u)
			f.iso = js.Isolation{Top: s, SiteForCookies: s, Origin: webOrigin(u)}
		}
	}
	if r.Referrer != "" || r.Isolation != (js.Isolation{}) {
		f.initiator = f.iso.Origin
	}
	f.sameFirst = f.initiator != "" && f.initiator == webOrigin(p)
	return f
}

// initiatorOf is the origin of the page at URL u, as a navigation it
// starts names its initiator.
func initiatorOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return "null"
	}
	return webOrigin(p)
}

// webOrigin is u's origin, "null" for a URL not on the web.
func webOrigin(u *url.URL) string {
	if u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return "null"
	}
	return u.Scheme + "://" + strings.ToLower(u.Host)
}

// credentials reports whether the flight sends cookies to u, and keeps
// those its response there sets, by its credentials mode.
func (f *flight) credentials(u *url.URL) bool {
	c := credentialsMode(f.r)
	if c == "" {
		c = "include"
		if m := mode(f.r); m == "cors" || m == "same-origin" {
			c = "same-origin"
		}
	}
	switch c {
	case "omit":
		return false
	case "include":
		return true
	}
	if mode(f.r) == "no-cors" {
		return f.sameFirst
	}
	if f.initiator == "" || f.initiator != webOrigin(u) {
		f.tainted = true
	}
	return !f.tainted
}

// access is how the flight reads, or with set, writes, cookies at u, a
// request by method there, as Chrome has it: a top-level navigation
// same-site unless another site's document made it, then Lax, or Lax
// but unsafe for an unsafe method, and taking Lax cookies whatever made
// it, in its own site's partition; another request same-site only if
// its document's site for cookies is u's, in its top-level site's
// partition.
func (f *flight) access(u *url.URL, method string, set bool) cookies.Access {
	site := cookies.Site(u)
	if topLevel(f.r) {
		a := cookies.Access{Context: cookies.ContextStrict, Partition: cookies.Partition{Top: site}}
		if f.initiator != "" && siteOfOrigin(f.initiator) != site {
			a.Context = cookies.ContextLax
			if method != http.MethodGet && method != http.MethodHead {
				a.Context = cookies.ContextLaxUnsafe
			}
		}
		if set {
			a.Context = max(a.Context, cookies.ContextLax)
		}
		return a
	}
	var a cookies.Access
	same := f.iso.SiteForCookies != "" && f.iso.SiteForCookies == site
	if same {
		a.Context = cookies.ContextStrict
	}
	if f.iso.Top != "" {
		a.Partition = cookies.Partition{Top: f.iso.Top, CrossSite: !same}
	}
	return a
}

// siteOfOrigin is the site of the origin o, "" for an opaque one.
func siteOfOrigin(o string) string {
	u, err := url.Parse(o)
	if err != nil || o == "null" {
		return ""
	}
	return cookies.Site(u)
}

// sendCookies sets the Cookie header of req, the flight's request to
// its URL, to the cookies it sends there.
func (n *network) sendCookies(f *flight, req *http.Request) {
	req.Header.Del("Cookie")
	if !f.credentials(req.URL) {
		return
	}
	if line := cookies.Line(n.jar.Cookies(req.URL, f.access(req.URL, req.Method, false))); line != "" {
		req.Header.Set("Cookie", line)
	}
}

// takeCookies keeps the cookies resp, to the flight's request, sets.
func (n *network) takeCookies(f *flight, resp *http.Response) {
	lines := resp.Header.Values("Set-Cookie")
	u := resp.Request.URL
	if len(lines) == 0 || !f.credentials(u) {
		return
	}
	date, _ := http.ParseTime(resp.Header.Get("Date"))
	a := f.access(u, resp.Request.Method, true)
	for _, l := range lines {
		n.jar.SetLine(u, l, a, date)
	}
}
