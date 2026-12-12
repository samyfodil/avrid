package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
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
// and IndexedDB of each origin that has any.
type StorageState struct {
	Cookies []Cookie      `json:"cookies"`
	Origins []OriginState `json:"origins"`
}

// OriginState is the localStorage of an origin, in the order its keys
// were set, and its IndexedDB databases, by name, which StorageState
// gives only when asked to.
type OriginState struct {
	Origin       string      `json:"origin"`
	LocalStorage []NameValue `json:"localStorage"`
	IndexedDB    []IndexedDB `json:"indexedDB,omitzero"`
}

// StorageStateOptions are those of Playwright's storageState.
type StorageStateOptions struct {
	// IndexedDB has the state hold the databases of IndexedDB.
	IndexedDB bool
}

// An IndexedDB is a database as Playwright's storage state holds it.
type IndexedDB struct {
	Name    string           `json:"name"`
	Version int64            `json:"version"`
	Stores  []IndexedDBStore `json:"stores"`
}

// An IndexedDBStore is an object store, with its records in the order of
// their keys and its indexes by name. Its key path is KeyPath, or
// KeyPathArray if it is a list of them, or neither if it has none.
type IndexedDBStore struct {
	Name          string            `json:"name"`
	AutoIncrement bool              `json:"autoIncrement"`
	KeyPath       *string           `json:"keyPath,omitempty"`
	KeyPathArray  []string          `json:"keyPathArray,omitempty"`
	Records       []IndexedDBRecord `json:"records"`
	Indexes       []IndexedDBIndex  `json:"indexes"`
}

// An IndexedDBRecord is a record of an object store, its key given only
// if the store has no key path. A key or value that holds only plain
// objects, arrays, strings, numbers, booleans and null is Key or Value,
// as JSON, or else KeyEncoded or ValueEncoded, in the JSON Playwright's
// evaluate serializes values to. As Playwright has it, one of the first
// kind that is falsy, such as 0 or "", is in neither.
type IndexedDBRecord struct {
	Key          json.RawMessage `json:"key,omitempty"`
	KeyEncoded   json.RawMessage `json:"keyEncoded,omitempty"`
	Value        json.RawMessage `json:"value,omitempty"`
	ValueEncoded json.RawMessage `json:"valueEncoded,omitempty"`
}

// An IndexedDBIndex is an index of an object store, its key path given as
// a store's is.
type IndexedDBIndex struct {
	Name         string   `json:"name"`
	KeyPath      *string  `json:"keyPath,omitempty"`
	KeyPathArray []string `json:"keyPathArray,omitempty"`
	MultiEntry   bool     `json:"multiEntry"`
	Unique       bool     `json:"unique"`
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
// origin that has any, by origin; with opts IndexedDB, also the
// IndexedDB databases of each origin, as Playwright's storageState gives
// them, and the origins that have only those.
func (c *Context) StorageState(ctx context.Context, opts ...StorageStateOptions) (*StorageState, error) {
	o := first(opts)
	if ch := c.child; ch != nil {
		res, err := act(ctx, ch, nil, ch.client.StorageState, &browserv1.StorageStateRequest{IndexedDb: o.IndexedDB})
		if err != nil {
			return nil, err
		}
		st := stateFromWire(res.GetState())
		for i := range st.Origins {
			if o.IndexedDB && st.Origins[i].IndexedDB == nil {
				st.Origins[i].IndexedDB = []IndexedDB{}
			}
		}
		return st, nil
	}
	cs, err := c.Cookies(ctx)
	if err != nil {
		return nil, err
	}
	st := &StorageState{Cookies: cs, Origins: []OriginState{}}
	if st.Cookies == nil {
		st.Cookies = []Cookie{}
	}
	origins := c.origins.LocalOrigins()
	if o.IndexedDB {
		origins = append(origins, c.origins.IndexedDBOrigins()...)
		slices.Sort(origins)
		origins = slices.Compact(origins)
	}
	for _, origin := range origins {
		s := c.origins.Local(origin)
		og := OriginState{Origin: origin, LocalStorage: []NameValue{}}
		for _, k := range s.Keys() {
			if v, ok := s.Get(k); ok {
				og.LocalStorage = append(og.LocalStorage, NameValue{k, v})
			}
		}
		if o.IndexedDB {
			if og.IndexedDB, err = c.indexedDBOf(ctx, origin); err != nil {
				return nil, err
			}
		}
		if len(og.LocalStorage) > 0 || len(og.IndexedDB) > 0 {
			st.Origins = append(st.Origins, og)
		}
	}
	return st, nil
}

// restore gives the context the cookies, localStorage and IndexedDB of
// st.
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
		if len(o.IndexedDB) > 0 {
			if err := c.restoreIndexedDB(context.Background(), o.Origin, o.IndexedDB); err != nil {
				return err
			}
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
		for _, db := range o.IndexedDB {
			dw := &browserv1.IndexedDB{Name: db.Name, Version: db.Version}
			for _, s := range db.Stores {
				sw := &browserv1.IndexedDBStore{Name: s.Name, AutoIncrement: s.AutoIncrement, KeyPath: s.KeyPath, KeyPathArray: s.KeyPathArray}
				for _, r := range s.Records {
					sw.Records = append(sw.Records, &browserv1.IndexedDBRecord{Key: r.Key, KeyEncoded: r.KeyEncoded, Value: r.Value, ValueEncoded: r.ValueEncoded})
				}
				for _, ix := range s.Indexes {
					sw.Indexes = append(sw.Indexes, &browserv1.IndexedDBIndex{Name: ix.Name, KeyPath: ix.KeyPath, KeyPathArray: ix.KeyPathArray,
						MultiEntry: ix.MultiEntry, Unique: ix.Unique})
				}
				dw.Stores = append(dw.Stores, sw)
			}
			ow.IndexedDb = append(ow.IndexedDb, dw)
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
		o := OriginState{Origin: ow.Origin, LocalStorage: []NameValue{}}
		for _, kv := range ow.LocalStorage {
			o.LocalStorage = append(o.LocalStorage, NameValue{kv.Name, kv.Value})
		}
		for _, dw := range ow.IndexedDb {
			db := IndexedDB{Name: dw.Name, Version: dw.Version, Stores: []IndexedDBStore{}}
			for _, sw := range dw.Stores {
				s := IndexedDBStore{Name: sw.Name, AutoIncrement: sw.AutoIncrement, KeyPath: sw.KeyPath, KeyPathArray: sw.KeyPathArray,
					Records: []IndexedDBRecord{}, Indexes: []IndexedDBIndex{}}
				for _, r := range sw.Records {
					s.Records = append(s.Records, IndexedDBRecord{Key: r.Key, KeyEncoded: r.KeyEncoded, Value: r.Value, ValueEncoded: r.ValueEncoded})
				}
				for _, ix := range sw.Indexes {
					s.Indexes = append(s.Indexes, IndexedDBIndex{Name: ix.Name, KeyPath: ix.KeyPath, KeyPathArray: ix.KeyPathArray,
						MultiEntry: ix.MultiEntry, Unique: ix.Unique})
				}
				db.Stores = append(db.Stores, s)
			}
			o.IndexedDB = append(o.IndexedDB, db)
		}
		st.Origins = append(st.Origins, o)
	}
	return st
}
