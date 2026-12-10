package browser

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/samyfodil/avrid/cookies"
	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
)

// A Cookie is a cookie as Playwright's context.cookies gives one and
// addCookies takes one, and as its storage state's JSON holds it.
type Cookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// URL, for AddCookies only, sets Domain to its host, Path to its path
	// up to its last slash, and Secure if it is https, in place of them.
	URL string `json:"url,omitempty"`
	// Domain is the host a cookie is for, or with a leading dot, the
	// domain whose hosts it is for.
	Domain string `json:"domain,omitempty"`
	Path   string `json:"path,omitempty"`
	// Expires is when it expires, in seconds since the Unix epoch, or -1
	// for a session cookie; for AddCookies, 0 is -1.
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	// SameSite is "Strict", "Lax" or "None"; one with none given reads as
	// "Lax".
	SameSite string `json:"sameSite"`
	// PartitionKey is the site of the top-level page a partitioned cookie
	// was set in.
	PartitionKey string `json:"partitionKey,omitempty"`
}

// StorageState is what a context keeps that Playwright's storageState
// saves and a context can start with: its cookies, and the localStorage
// of each origin that has any.
type StorageState struct {
	Cookies []Cookie      `json:"cookies"`
	Origins []OriginState `json:"origins"`
}

// OriginState is the localStorage of an origin, in the order its keys
// were set.
type OriginState struct {
	Origin       string      `json:"origin"`
	LocalStorage []NameValue `json:"localStorage"`
}

// A NameValue is a key of localStorage and its value.
type NameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ClearCookiesOptions pick the cookies ClearCookies deletes: those whose
// name, domain and path are these, each that is not empty.
type ClearCookiesOptions struct {
	Name, Domain, Path string
}

// Cookies are the context's cookies, as Chrome lists them, those with the
// longest paths first, then the oldest; with urls, only those a request
// to one of them would send, but for SameSite, as Playwright picks them.
func (c *Context) Cookies(ctx context.Context, urls ...string) ([]Cookie, error) {
	if ch := c.child; ch != nil {
		res, err := act(ctx, ch, nil, ch.client.Cookies, &browserv1.CookiesRequest{Urls: urls})
		return cookiesFromWire(res.GetCookies()), err
	}
	var us []*url.URL
	for _, s := range urls {
		u, err := url.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("browser: cookies for %q: %w", s, err)
		}
		us = append(us, u)
	}
	var out []Cookie
	for _, k := range c.jar.All() {
		if len(us) == 0 || cookieFor(&k, us) {
			out = append(out, cookieOf(&k))
		}
	}
	return out, nil
}

// cookieFor reports whether k is for one of us, as Playwright filters
// cookies by URL: its host within k's domain, its path under k's path,
// and https, or a local host, for a Secure cookie.
func cookieFor(k *cookies.Cookie, us []*url.URL) bool {
	d := k.Domain
	if !strings.HasPrefix(d, ".") {
		d = "." + d
	}
	for _, u := range us {
		h := u.Hostname()
		local := h == "localhost" || strings.HasSuffix(h, ".localhost")
		if strings.HasSuffix("."+h, d) && strings.HasPrefix(u.EscapedPath(), k.Path) && (!k.Secure || u.Scheme == "https" || local) {
			return true
		}
	}
	return false
}

// AddCookies adds cookies to the context, as Playwright's addCookies
// does: each needs a URL, or a Domain and a Path. A cookie Chrome would
// not keep, such as one with SameSite None that is not Secure, is not
// kept, without an error, as in Chrome.
func (c *Context) AddCookies(ctx context.Context, cs []Cookie) error {
	if ch := c.child; ch != nil {
		_, err := act(ctx, ch, nil, ch.client.AddCookies, &browserv1.AddCookiesRequest{Cookies: cookiesWire(cs)})
		return err
	}
	ks := make([]cookies.Cookie, len(cs))
	for i := range cs {
		k, err := jarCookie(cs[i])
		if err != nil {
			return err
		}
		ks[i] = k
	}
	for _, k := range ks {
		c.jar.Put(k)
	}
	return nil
}

// ClearCookies deletes the context's cookies, or those opts picks.
func (c *Context) ClearCookies(ctx context.Context, opts ...ClearCookiesOptions) error {
	o := first(opts)
	if ch := c.child; ch != nil {
		_, err := act(ctx, ch, nil, ch.client.ClearCookies, &browserv1.ClearCookiesRequest{Name: o.Name, Domain: o.Domain, Path: o.Path})
		return err
	}
	c.jar.Delete(func(k *cookies.Cookie) bool {
		return (o.Name == "" || k.Name == o.Name) && (o.Domain == "" || k.Domain == o.Domain) && (o.Path == "" || k.Path == o.Path)
	})
	return nil
}

// StorageState is the context's cookies and the localStorage of each
// origin that has any, by origin.
func (c *Context) StorageState(ctx context.Context) (*StorageState, error) {
	if ch := c.child; ch != nil {
		res, err := act(ctx, ch, nil, ch.client.StorageState, &browserv1.StorageStateRequest{})
		if err != nil {
			return nil, err
		}
		return stateFromWire(res.GetState()), nil
	}
	cs, err := c.Cookies(ctx)
	if err != nil {
		return nil, err
	}
	st := &StorageState{Cookies: cs, Origins: []OriginState{}}
	if st.Cookies == nil {
		st.Cookies = []Cookie{}
	}
	for _, o := range c.origins.LocalOrigins() {
		s := c.origins.Local(o)
		var kv []NameValue
		for _, k := range s.Keys() {
			if v, ok := s.Get(k); ok {
				kv = append(kv, NameValue{k, v})
			}
		}
		if len(kv) > 0 {
			st.Origins = append(st.Origins, OriginState{Origin: o, LocalStorage: kv})
		}
	}
	return st, nil
}

// restore gives the context the cookies and localStorage of st.
func (c *Context) restore(st *StorageState) error {
	if st == nil {
		return nil
	}
	if err := c.AddCookies(context.Background(), st.Cookies); err != nil {
		return err
	}
	for _, o := range st.Origins {
		s := c.origins.Local(o.Origin)
		for _, kv := range o.LocalStorage {
			s.Set(kv.Name, kv.Value)
		}
	}
	return nil
}

// cookieOf is k as Playwright gives a cookie.
func cookieOf(k *cookies.Cookie) Cookie {
	c := Cookie{Name: k.Name, Value: k.Value, Domain: k.Domain, Path: k.Path, Expires: -1, HTTPOnly: k.HttpOnly,
		Secure: k.Secure, SameSite: "Lax", PartitionKey: k.Partition.Top}
	if !k.Expires.IsZero() {
		c.Expires = float64(k.Expires.UnixMicro()) / 1e6
	}
	switch k.SameSite {
	case cookies.SameSiteNone:
		c.SameSite = "None"
	case cookies.SameSiteStrict:
		c.SameSite = "Strict"
	}
	return c
}

// maxCookieExpires is the latest expiry Playwright takes, in seconds.
const maxCookieExpires = 253402300799

// jarCookie is c as the jar keeps it, checked as Playwright checks a
// cookie to add.
func jarCookie(c Cookie) (cookies.Cookie, error) {
	switch {
	case c.URL == "" && (c.Domain == "" || c.Path == ""):
		return cookies.Cookie{}, errors.New("browser: cookie should have a url or a domain/path pair")
	case c.URL != "" && c.Domain != "":
		return cookies.Cookie{}, errors.New("browser: cookie should have either url or domain")
	case c.URL != "" && c.Path != "":
		return cookies.Cookie{}, errors.New("browser: cookie should have either url or path")
	case c.Expires < 0 && c.Expires != -1, c.Expires > maxCookieExpires:
		return cookies.Cookie{}, errors.New("browser: cookie should have a valid expires, only -1 or a positive number for the unix timestamp in seconds is allowed")
	}
	k := cookies.Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, HttpOnly: c.HTTPOnly, Secure: c.Secure}
	if c.URL != "" {
		if c.URL == "about:blank" || strings.HasPrefix(c.URL, "data:") {
			return cookies.Cookie{}, fmt.Errorf("browser: %s page can not have cookie %q", map[bool]string{true: "Blank", false: "Data URL"}[c.URL == "about:blank"], c.Name)
		}
		u, err := url.Parse(c.URL)
		if err != nil || u.Host == "" {
			return cookies.Cookie{}, fmt.Errorf("browser: cookie %q: bad url %q", c.Name, c.URL)
		}
		p := u.EscapedPath()
		k.Domain, k.Path, k.Secure = u.Hostname(), p[:strings.LastIndexByte(p, '/')+1], u.Scheme == "https"
		if k.Path == "" {
			k.Path = "/"
		}
	}
	if c.Expires > 0 {
		k.Expires = time.UnixMicro(int64(math.Round(c.Expires * 1e6)))
	}
	switch c.SameSite {
	case "":
	case "Strict":
		k.SameSite = cookies.SameSiteStrict
	case "Lax":
		k.SameSite = cookies.SameSiteLax
	case "None":
		k.SameSite = cookies.SameSiteNone
	default:
		return cookies.Cookie{}, fmt.Errorf("browser: cookie %q: sameSite %q is not Strict, Lax or None", c.Name, c.SameSite)
	}
	if c.PartitionKey != "" {
		k.Partition = cookies.Partition{Top: c.PartitionKey, CrossSite: true}
	}
	return k, nil
}

func cookiesWire(cs []Cookie) []*browserv1.Cookie {
	out := make([]*browserv1.Cookie, len(cs))
	for i, c := range cs {
		out[i] = &browserv1.Cookie{Name: c.Name, Value: c.Value, Url: c.URL, Domain: c.Domain, Path: c.Path, Expires: c.Expires,
			HttpOnly: c.HTTPOnly, Secure: c.Secure, SameSite: c.SameSite, PartitionKey: c.PartitionKey}
	}
	return out
}

func cookiesFromWire(ws []*browserv1.Cookie) []Cookie {
	var out []Cookie
	for _, w := range ws {
		out = append(out, Cookie{Name: w.Name, Value: w.Value, URL: w.Url, Domain: w.Domain, Path: w.Path, Expires: w.Expires,
			HTTPOnly: w.HttpOnly, Secure: w.Secure, SameSite: w.SameSite, PartitionKey: w.PartitionKey})
	}
	return out
}

func stateWire(st *StorageState) *browserv1.StorageState {
	if st == nil {
		return nil
	}
	w := &browserv1.StorageState{Cookies: cookiesWire(st.Cookies)}
	for _, o := range st.Origins {
		ow := &browserv1.OriginState{Origin: o.Origin}
		for _, kv := range o.LocalStorage {
			ow.LocalStorage = append(ow.LocalStorage, &browserv1.NameValue{Name: kv.Name, Value: kv.Value})
		}
		w.Origins = append(w.Origins, ow)
	}
	return w
}

func stateFromWire(w *browserv1.StorageState) *StorageState {
	if w == nil {
		return nil
	}
	st := &StorageState{Cookies: cookiesFromWire(w.Cookies), Origins: []OriginState{}}
	if st.Cookies == nil {
		st.Cookies = []Cookie{}
	}
	for _, ow := range w.Origins {
		o := OriginState{Origin: ow.Origin}
		for _, kv := range ow.LocalStorage {
			o.LocalStorage = append(o.LocalStorage, NameValue{kv.Name, kv.Value})
		}
		st.Origins = append(st.Origins, o)
	}
	return st
}
