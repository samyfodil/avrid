package js

import (
	"encoding/json"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/samyfodil/avrid/cookies"
	wjs "github.com/samyfodil/warp/js"
)

// Isolation is where a document is in its page, which decides the
// cookies it, and the requests it makes, have, as Chrome's isolation
// info does: Top, the site of the page's top-level document;
// SiteForCookies, that site if the document and each it is a frame of
// are same-site with it, else ""; and Origin, the document's origin,
// "null" for an opaque one.
type Isolation struct {
	Top, SiteForCookies, Origin string
}

// siteOf is the site of the URL u, "" if it has none.
func siteOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return cookies.Site(p)
}

// webOrigin is the origin of the URL u, "null" for one not on the web.
func webOrigin(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "http" && p.Scheme != "https" || p.Host == "" {
		return "null"
	}
	return p.Scheme + "://" + strings.ToLower(p.Host)
}

// isolation is the document's Isolation; a worker's is that of the
// document that started it.
func (r *Runtime) isolation() Isolation {
	for r.isWorker && r.owner != nil {
		r = r.owner
	}
	top := r
	for top.parent != nil {
		top = top.parent
	}
	iso := Isolation{Top: siteOf(top.page.URL()), Origin: webOrigin(r.page.URL())}
	iso.SiteForCookies = iso.Top
	for d := r; d != nil; d = d.parent {
		if d.sandboxed("allow-same-origin") || siteOf(d.page.URL()) != iso.Top {
			iso.SiteForCookies = ""
		}
	}
	if r.sandboxed("allow-same-origin") {
		iso.Origin = "null"
	}
	return iso
}

// frame is the Isolation of the document at u a frame of the document
// in iso shows, opaque if the frame is sandboxed without
// allow-same-origin.
func (iso Isolation) frame(u string, opaque bool) Isolation {
	f := Isolation{Top: iso.Top, Origin: "null"}
	if !opaque {
		f.Origin = webOrigin(u)
		if iso.SiteForCookies != "" && siteOf(u) == iso.SiteForCookies {
			f.SiteForCookies = iso.SiteForCookies
		}
	}
	return f
}

// cookieAccess is the URL the document's scripts read and write cookies
// for, and how: same-site if the document's site for cookies is its
// own, in the partition of its page's top-level site. ok is false for a
// document whose URL has no cookies.
func (r *Runtime) cookieAccess() (u *url.URL, a cookies.Access, ok bool) {
	u, err := url.Parse(r.page.URL())
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, a, false
	}
	iso := r.isolation()
	a.Script = true
	same := iso.SiteForCookies != "" && iso.SiteForCookies == cookies.Site(u)
	if same {
		a.Context = cookies.ContextStrict
	}
	if iso.Top != "" {
		a.Partition = cookies.Partition{Top: iso.Top, CrossSite: !same}
	}
	return u, a, true
}

// cookieItem is a cookie as cookieStore lists it, a CookieListItem.
type cookieItem struct {
	Domain      *string  `json:"domain"`
	Expires     *float64 `json:"expires"`
	Name        string   `json:"name"`
	Partitioned bool     `json:"partitioned"`
	Path        string   `json:"path"`
	SameSite    string   `json:"sameSite"`
	Secure      bool     `json:"secure"`
	Value       string   `json:"value"`
}

// deletedItem is a cookie as a CookieChangeEvent lists it deleted: with
// no value or expiry, nor SameSite if it had none.
type deletedItem struct {
	Domain      *string `json:"domain"`
	Name        string  `json:"name"`
	Partitioned bool    `json:"partitioned"`
	Path        string  `json:"path"`
	SameSite    string  `json:"sameSite,omitempty"`
	Secure      bool    `json:"secure"`
}

var sameSiteNames = [...]string{cookies.SameSiteNone: "none", cookies.SameSiteLax: "lax", cookies.SameSiteStrict: "strict"}

func listItem(c *cookies.Cookie) cookieItem {
	it := cookieItem{Name: c.Name, Partitioned: c.Partition != (cookies.Partition{}), Path: c.Path,
		SameSite: sameSiteNames[c.SameSite], Secure: c.Secure, Value: c.Value}
	if it.SameSite == "" {
		it.SameSite = "lax"
	}
	if !c.HostOnly() {
		d := c.Domain[1:]
		it.Domain = &d
	}
	if !c.Expires.IsZero() {
		ms := float64(c.Expires.UnixMicro()) / 1000
		it.Expires = &ms
	}
	return it
}

func deletedListItem(c *cookies.Cookie) deletedItem {
	it := listItem(c)
	d := deletedItem{Domain: it.Domain, Name: it.Name, Partitioned: it.Partitioned, Path: it.Path, Secure: it.Secure}
	if c.SameSite != cookies.SameSiteUnspecified {
		d.SameSite = it.SameSite
	}
	return d
}

// cookieWin is a window of the runtime, by id, and the function of its
// scripts that fires its cookieStore's change events.
type cookieWin struct {
	win  int
	fire wjs.Value
}

// cookieChanged fires the change events of the windows whose documents
// see the cookie that changed.
func (r *Runtime) cookieChanged(c cookies.Change) {
	u, a, ok := r.cookieAccess()
	if !ok || len(r.cookieWins) == 0 || !r.opt.Cookies.Sees(u, a, &c.Cookie) {
		return
	}
	var b []byte
	if c.Deleted {
		b, _ = json.Marshal(deletedListItem(&c.Cookie))
	} else {
		b, _ = json.Marshal(listItem(&c.Cookie))
	}
	for _, w := range slices.Clone(r.cookieWins) {
		r.call(w.fire, r.val(string(b)), r.val(c.Deleted))
	}
}

// cookieClose stops the runtime hearing of changes to cookies.
func (r *Runtime) cookieClose() {
	if r.cookieStop != nil {
		r.cookieStop()
		r.cookieStop = nil
	}
	r.cookieWins = nil
}

func (r *Runtime) cookieHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	// cookieURL is the URL the document's cookies are for, "" for none.
	set("cookieURL", func(wjs.FunctionCall) (wjs.Value, error) {
		u, _, ok := r.cookieAccess()
		if !ok {
			return r.val(""), nil
		}
		return r.val(u.String()), nil
	})
	// cookieList is the document's cookies, as JSON CookieListItems.
	set("cookieList", func(wjs.FunctionCall) (wjs.Value, error) {
		items := []cookieItem{}
		if u, a, ok := r.cookieAccess(); ok {
			for _, c := range r.opt.Cookies.Cookies(u, a) {
				items = append(items, listItem(&c))
			}
		}
		b, err := json.Marshal(items)
		if err != nil {
			return undef, err
		}
		return r.val(string(b)), nil
	})
	// cookieSet(name, value, domain, path, expires, sameSite, partitioned)
	// keeps the cookie cookieStore.set or delete asks for: "" if it did,
	// else malformed or refused. domain is null for none, expires null
	// for a session cookie, else milliseconds since the epoch.
	set("cookieSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		u, a, ok := r.cookieAccess()
		if !ok {
			return r.val("refused"), nil
		}
		in := cookies.Init{Name: c.Argument(0).String(), Value: c.Argument(1).String(), Path: c.Argument(3).String(),
			Partitioned: c.Argument(6).ToBoolean()}
		if d := c.Argument(2); !d.IsNull() && !d.IsUndefined() {
			in.Domain = d.String()
		}
		if e := c.Argument(4); !e.IsNull() && !e.IsUndefined() {
			ms, _ := e.ToNumber()
			in.Expires = time.UnixMicro(int64(math.Round(ms * 1000)))
		}
		switch c.Argument(5).String() {
		case "lax":
			in.SameSite = cookies.SameSiteLax
		case "none":
			in.SameSite = cookies.SameSiteNone
		default:
			in.SameSite = cookies.SameSiteStrict
		}
		switch r.opt.Cookies.Set(u, in, a) {
		case nil:
			return r.val(""), nil
		case cookies.ErrInvalid:
			return r.val("malformed"), nil
		}
		return r.val("refused"), nil
	})
	// cookieListen(win, fire) has fire, of window win, fire its
	// cookieStore's change events, with a JSON CookieListItem and whether
	// it was deleted, for each change to the cookies its document sees.
	set("cookieListen", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, _ := c.Argument(0).ToNumber()
		r.cookieWins = append(r.cookieWins, cookieWin{int(n), c.Argument(1).Keep()})
		if r.cookieStop == nil {
			r.cookieStop = r.opt.Cookies.Watch(func(ch cookies.Change) { r.toMail(func() { r.cookieChanged(ch) }) })
		}
		return undef, nil
	})
	// cookieAfter(fn) calls fn once the change events of the cookies
	// changed so far have fired.
	set("cookieAfter", func(c wjs.FunctionCall) (wjs.Value, error) {
		fn := c.Argument(0).Keep()
		r.toMail(func() { r.call(fn) })
		return undef, nil
	})
}
