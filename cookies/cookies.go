// Package cookies keeps a browser's cookies as Chrome keeps them: read
// from Set-Cookie headers and document.cookie as Chrome reads them, with
// its limits and its rules for the __Secure- and __Host- prefixes, for
// Secure, HttpOnly and SameSite cookies and for partitioned ones, which
// it keeps apart for each top-level site, sent and shown in its order,
// overwritten and evicted as it overwrites and evicts them.
package cookies

import (
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// SameSite is a cookie's SameSite attribute.
type SameSite int8

const (
	SameSiteUnspecified SameSite = iota
	SameSiteNone
	SameSiteLax
	SameSiteStrict
)

// Priority is a cookie's Priority attribute, which eviction minds.
type Priority int8

const (
	PriorityMedium Priority = iota
	PriorityLow
	PriorityHigh
)

// Context is how what reads or writes cookies relates to the site of the
// URL it reads or writes them for, as Chrome sorts it, the least related
// first: cross-site; a top-level navigation from another site by an
// unsafe method such as POST, and by a safe one; and same-site.
type Context int8

const (
	ContextCrossSite Context = iota
	ContextLaxUnsafe
	ContextLax
	ContextStrict
)

// Partition is where a partitioned cookie is kept, Chrome's cookie
// partition key: the site of the top-level document of the page it was
// set in, and whether it was set for a URL cross-site with that or for
// a frame that is, or is in one that is. The zero Partition is none.
type Partition struct {
	Top       string
	CrossSite bool
}

// Access is how cookies are read or written: in what Context, in what
// Partition, which partitioned cookies are read from and written to,
// none for the zero Partition, and by a script, through document.cookie
// or cookieStore, which neither see nor set HttpOnly cookies.
type Access struct {
	Context   Context
	Partition Partition
	Script    bool
}

// A Cookie is a cookie the jar keeps.
type Cookie struct {
	Name, Value string
	// Domain is the host a host-only cookie is for, or, with a leading
	// dot, the domain whose hosts a domain cookie is for.
	Domain string
	Path   string
	// Expires is when the cookie expires; zero for a session cookie.
	Expires          time.Time
	Secure, HttpOnly bool
	SameSite         SameSite
	Priority         Priority
	// Partition is where a partitioned cookie is kept; zero for one
	// that is not partitioned.
	Partition         Partition
	Created, Accessed time.Time
}

// HostOnly reports whether c is for its host alone.
func (c *Cookie) HostOnly() bool { return !strings.HasPrefix(c.Domain, ".") }

func (c *Cookie) expired(now time.Time) bool { return !c.Expires.IsZero() && !now.Before(c.Expires) }

// sameData reports whether a and b are the same cookie, times aside.
func sameData(a, b *Cookie) bool {
	return a.Name == b.Name && a.Value == b.Value && a.Domain == b.Domain && a.Path == b.Path && a.Expires.Equal(b.Expires) &&
		a.Secure == b.Secure && a.HttpOnly == b.HttpOnly && a.SameSite == b.SameSite && a.Priority == b.Priority && a.Partition == b.Partition
}

var (
	// ErrInvalid is why a cookie is not kept that is malformed, or that
	// breaks the rules for its domain, its prefix or its attributes.
	ErrInvalid = errors.New("cookies: invalid cookie")
	// ErrRefused is why a cookie is not kept that what set it may not
	// set: Secure from an insecure URL, HttpOnly from a script, SameSite
	// from another site, or one that would overwrite a cookie it may not
	// replace.
	ErrRefused = errors.New("cookies: cookie refused")
)

// Chrome's limits on a domain's cookies, past which it evicts the least
// recently used down to domainMax-domainPurge, keeping some of each
// priority; on a partition's for a domain; on all cookies, past which it
// evicts down to max-purge those not used for safeAge; how often it
// notes that a cookie was used; and how long a cookie with no SameSite
// is sent with a cross-site top-level POST.
const (
	domainMax         = 180
	domainPurge       = 30
	partitionMaxBytes = 10240
	maxCookies        = 3300
	purgeCookies      = 300
	safeAge           = 30 * 24 * time.Hour
	accessThreshold   = time.Minute
	laxUnsafeAge      = 2 * time.Minute
)

// Jar keeps cookies, safe for use by any number of goroutines.
type Jar struct {
	// Now, if set, is the jar's clock.
	Now func() time.Time

	mu sync.Mutex
	// parts holds each partition's cookies, by the registrable domain
	// they are for.
	parts    map[Partition]map[string][]*Cookie
	last     time.Time
	watchers map[int]func(Change)
	nextID   int
}

// New is an empty jar.
func New() *Jar {
	return &Jar{parts: map[Partition]map[string][]*Cookie{}, watchers: map[int]func(Change){}}
}

// now is the time, later than any the jar has seen, as Chrome's
// cookies are each made at a time of their own.
func (j *Jar) now() time.Time {
	t := time.Now()
	if j.Now != nil {
		t = j.Now()
	}
	if !t.After(j.last) {
		t = j.last.Add(time.Microsecond)
	}
	j.last = t
	return t
}

// A Change is a cookie kept, or one deleted by an expired cookie set in
// its place or by eviction.
type Change struct {
	Cookie  Cookie
	Deleted bool
}

// Watch has f called with each change to the jar's cookies, once it is
// made, until stop is called. f must not block, nor use the jar.
func (j *Jar) Watch(f func(Change)) (stop func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	id := j.nextID
	j.nextID++
	j.watchers[id] = f
	return func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		delete(j.watchers, id)
	}
}

// tell has the watchers told of changes, outside the jar's lock.
func (j *Jar) tell(changes []Change) {
	if len(changes) == 0 {
		return
	}
	j.mu.Lock()
	fs := make([]func(Change), 0, len(j.watchers))
	for id := range j.nextID {
		if f, ok := j.watchers[id]; ok {
			fs = append(fs, f)
		}
	}
	j.mu.Unlock()
	for _, c := range changes {
		for _, f := range fs {
			f(c)
		}
	}
}

// Site is u's site, as Chrome's schemeful sites have it: its scheme,
// ws and wss as http and https, and its registrable domain, or its host
// if it has none; "" for a URL with no host.
func Site(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return ""
	}
	scheme := u.Scheme
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	}
	if d := registrable(host); d != "" {
		host = d
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host
}

// registrable is host's registrable domain: "" for an IP address or a
// public suffix, which have none.
func registrable(host string) string {
	if net.ParseIP(host) != nil {
		return ""
	}
	d, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return ""
	}
	return d
}

// key is the registrable domain a cookie for domain is kept under, or
// the domain's host if it has none.
func key(domain string) string {
	h := strings.TrimPrefix(domain, ".")
	if d := registrable(h); d != "" {
		return d
	}
	return h
}

// Secure reports whether u may set, and is sent, Secure cookies: one
// over https or wss, or for localhost or a loopback address, which
// Chrome trusts as it trusts those.
func Secure(u *url.URL) bool {
	switch u.Scheme {
	case "https", "wss":
		return true
	case "http", "ws":
	default:
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// cookieable reports whether u is a URL that has cookies.
func cookieable(u *url.URL) bool {
	switch u.Scheme {
	case "http", "https", "ws", "wss":
		return u.Hostname() != ""
	}
	return false
}

func hostOf(u *url.URL) string { return strings.ToLower(u.Hostname()) }

func pathOf(u *url.URL) string {
	if p := u.EscapedPath(); p != "" {
		return p
	}
	return "/"
}

// domainMatch reports whether a cookie for domain is for host.
func domainMatch(domain, host string) bool {
	if host == domain {
		return true
	}
	if !strings.HasPrefix(domain, ".") {
		return false
	}
	return domain[1:] == host || strings.HasSuffix(host, domain)
}

// onPath reports whether a cookie for path is for a URL whose path is p.
func onPath(path, p string) bool {
	if path == "" || !strings.HasPrefix(p, path) {
		return false
	}
	return len(p) == len(path) || path[len(path)-1] == '/' || p[len(path)] == '/'
}

func subdomain(sub, super string) bool {
	return sub == super || strings.HasSuffix(sub, "."+super)
}

// effective is c's SameSite as it is applied at now: a cookie with no
// SameSite is Lax, and for its first two minutes also sent with
// top-level cross-site POSTs, as Chrome's "Lax-allowing-unsafe".
func (c *Cookie) effective(now time.Time) Context {
	switch c.SameSite {
	case SameSiteNone:
		return ContextCrossSite
	case SameSiteStrict:
		return ContextStrict
	case SameSiteUnspecified:
		if now.Sub(c.Created) < laxUnsafeAge {
			return ContextLaxUnsafe
		}
	}
	return ContextLax
}

// includes reports whether c is sent to, or read by a script at, u in
// a at now.
func includes(c *Cookie, u *url.URL, a Access, now time.Time) bool {
	switch {
	case a.Script && c.HttpOnly,
		c.Secure && !Secure(u),
		!domainMatch(c.Domain, hostOf(u)),
		!onPath(c.Path, pathOf(u)),
		c.Partition != (Partition{}) && c.Partition != a.Partition,
		c.SameSite == SameSiteNone && !c.Secure:
		return false
	}
	return a.Context >= c.effective(now)
}

// Sees reports whether a script at u, in a, sees c, as Chrome tells a
// document's cookieStore of changes to the cookies it sees.
func (j *Jar) Sees(u *url.URL, a Access, c *Cookie) bool {
	j.mu.Lock()
	now := j.now()
	j.mu.Unlock()
	return cookieable(u) && includes(c, u, a, now)
}

// Cookies is what a request to u sends, or what a script at u reads, in
// a: the cookies for its host and path that its URL, its Context, its
// Partition and HttpOnly let it have, in Chrome's order, those with the
// longest paths first, then the oldest.
func (j *Jar) Cookies(u *url.URL, a Access) []Cookie {
	if !cookieable(u) {
		return nil
	}
	j.mu.Lock()
	now := j.now()
	k := key(hostOf(u))
	var found []*Cookie
	var changes []Change
	parts := []Partition{{}}
	if a.Partition != (Partition{}) {
		parts = append(parts, a.Partition)
	}
	for _, p := range parts {
		m := j.parts[p]
		if m == nil {
			continue
		}
		keep := m[k][:0]
		for _, c := range m[k] {
			if c.expired(now) {
				changes = append(changes, Change{Cookie: *c, Deleted: true})
				continue
			}
			keep = append(keep, c)
			if includes(c, u, a, now) {
				found = append(found, c)
			}
		}
		clear(m[k][len(keep):])
		m[k] = keep
	}
	slices.SortStableFunc(found, func(x, y *Cookie) int {
		if len(x.Path) != len(y.Path) {
			return len(y.Path) - len(x.Path)
		}
		return x.Created.Compare(y.Created)
	})
	out := make([]Cookie, len(found))
	for i, c := range found {
		if now.Sub(c.Accessed) > accessThreshold {
			c.Accessed = now
		}
		out[i] = *c
	}
	j.mu.Unlock()
	j.tell(changes)
	return out
}

// Line is cs as a Cookie header, and document.cookie, has them.
func Line(cs []Cookie) string {
	var b strings.Builder
	for i, c := range cs {
		if i > 0 {
			b.WriteString("; ")
		}
		if c.Name != "" {
			b.WriteString(c.Name)
			b.WriteByte('=')
		}
		b.WriteString(c.Value)
	}
	return b.String()
}

// domainFor is the Domain of a cookie u sets with Domain attribute d, ""
// for none, as Chrome takes it: u's host for a host-only cookie, else
// d's with a leading dot; ok false if u may not set it.
func domainFor(u *url.URL, d string) (string, bool) {
	host := hostOf(u)
	if strings.HasSuffix(host, "..") {
		return "", false
	}
	ip := net.ParseIP(host) != nil
	if d == "" || ip && host == d {
		return host, true
	}
	if strings.ContainsRune(d, '%') {
		return "", false
	}
	cd := strings.ToLower(d)
	for i := range len(cd) {
		c := cd[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return "", false
		}
	}
	if !strings.HasPrefix(cd, ".") {
		cd = "." + cd
	}
	if cd == "." {
		return "", false
	}
	site := registrable(host)
	if site == "" {
		// An IP address, or a host that is a public suffix, sets a
		// domain cookie only for itself, which makes it host-only.
		if host == strings.TrimPrefix(cd, ".") {
			return host, true
		}
		return "", false
	}
	if registrable(cd[1:]) != site {
		return "", false
	}
	if len(host) < len(cd) {
		if cd != "."+host {
			return "", false
		}
	} else if !strings.HasSuffix(host, cd) {
		return "", false
	}
	return cd, true
}

// defaultPath is the Path of a cookie set for u without one that will
// do: u's path to its last slash.
func defaultPath(u *url.URL, path string) string {
	if path != "" && path[0] == '/' {
		return path
	}
	p := pathOf(u)
	i := strings.LastIndexByte(p, '/')
	if i <= 0 {
		return "/"
	}
	return p[:i]
}

// prefix is name's prefix, which Chrome finds in any case: "secure",
// "host" or "".
func prefix(name string) string {
	switch {
	case len(name) >= 9 && strings.EqualFold(name[:9], "__Secure-"):
		return "secure"
	case len(name) >= 7 && strings.EqualFold(name[:7], "__Host-"):
		return "host"
	}
	return ""
}

// prefixOK reports whether a cookie named name that u sets keeps the
// rules of its prefix: Secure, from a secure URL, and for __Host-, no
// Domain, but an IP address's own, and a Path of "/".
func prefixOK(name string, u *url.URL, secure bool, domain, path string) bool {
	switch prefix(name) {
	case "secure":
		return secure && Secure(u)
	case "host":
		h := hostOf(u)
		return secure && Secure(u) && (domain == "" || net.ParseIP(h) != nil && h == domain) && path == "/"
	}
	return true
}

// hiddenPrefix reports whether value, of a cookie with no name, would
// read as a prefixed name, which Chrome refuses.
func hiddenPrefix(value string) bool { return prefix(value) != "" }

// capped is expires no later than Chrome lets a cookie made at created
// last.
func capped(expires, created time.Time) time.Time {
	if !expires.IsZero() && expires.After(created.Add(maxLifetime)) {
		return created.Add(maxLifetime)
	}
	return expires
}

// SetLine keeps the cookie line sets for u, a Set-Cookie header's value
// or what a script assigns document.cookie, in a; server is when the
// response says it was sent, against which its Expires is taken, or
// zero.
func (j *Jar) SetLine(u *url.URL, line string, a Access, server time.Time) error {
	if !cookieable(u) {
		return ErrRefused
	}
	p, ok := parse(line)
	if !ok {
		return ErrInvalid
	}
	domain, ok := domainFor(u, p.domain)
	if !ok {
		return ErrInvalid
	}
	pathAttr := ""
	if p.hasPath {
		pathAttr = p.path
	}
	if !prefixOK(p.name, u, p.secure, p.domain, pathAttr) || p.name == "" && hiddenPrefix(p.value) || p.partitioned && !p.secure {
		return ErrInvalid
	}
	j.mu.Lock()
	now := j.now()
	j.mu.Unlock()
	c := &Cookie{Name: p.name, Value: p.value, Domain: domain, Path: defaultPath(u, p.path),
		Expires: capped(p.expiry(now, server), now), Secure: p.secure, HttpOnly: p.httpOnly,
		SameSite: p.site(), Priority: p.prio(), Created: now, Accessed: now}
	if p.partitioned {
		c.Partition = a.Partition
	}
	return j.set(u, c, a)
}

// Init is a cookie as a script asks cookieStore.set for: Domain as
// given, "" for none, Path "/" if "", and Expires zero for a session
// cookie.
type Init struct {
	Name, Value, Domain, Path string
	Expires                   time.Time
	SameSite                  SameSite
	Partitioned               bool
}

// Set keeps the cookie in, which a script at u sets through cookieStore,
// in a: Secure, as all such cookies are, and checked as Chrome checks
// them.
func (j *Jar) Set(u *url.URL, in Init, a Access) error {
	if !cookieable(u) {
		return ErrRefused
	}
	token := func(s string, eq bool) bool {
		return trimSpace(s) == s && !strings.ContainsAny(s, "\r\n\x00;") && (!eq || !strings.ContainsRune(s, '='))
	}
	if !token(in.Name, true) || !token(in.Value, false) || !token(in.Path, false) ||
		!validName(in.Name) || !validValue(in.Value) || in.Name == "" && in.Value == "" ||
		len(in.Name)+len(in.Value) > maxNameValue || len(in.Domain) > maxAttribute || len(in.Path) > maxAttribute {
		return ErrInvalid
	}
	d := ""
	if in.Domain != "" {
		d = "." + in.Domain
	}
	domain, ok := domainFor(u, d)
	if !ok {
		return ErrInvalid
	}
	path := in.Path
	if path == "" {
		path = "/"
	}
	if !prefixOK(in.Name, u, true, d, path) || in.Name == "" && hiddenPrefix(in.Value) {
		return ErrInvalid
	}
	j.mu.Lock()
	now := j.now()
	j.mu.Unlock()
	c := &Cookie{Name: in.Name, Value: in.Value, Domain: domain, Path: escapePath(path), Expires: capped(in.Expires, now),
		Secure: true, SameSite: in.SameSite, Created: now, Accessed: now}
	if in.Partitioned {
		c.Partition = a.Partition
	}
	return j.set(u, c, a)
}

// Put keeps c as a program sets a cookie, as Chrome's DevTools protocol
// sets one: for the URL its Domain and Path make, https if it is Secure,
// with every access but a script's. A Domain without a leading dot is
// for that host alone. Its expiry is capped as Chrome caps it, and
// Created and Accessed are now. It reports ErrInvalid or ErrRefused for
// a cookie Chrome would not keep.
func (j *Jar) Put(c Cookie) error {
	host := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
	if host == "" || c.Path == "" || c.Path[0] != '/' || !validName(c.Name) || !validValue(c.Value) ||
		c.Name == "" && c.Value == "" || len(c.Name)+len(c.Value) > maxNameValue || len(c.Path) > maxAttribute {
		return ErrInvalid
	}
	scheme := "http"
	if c.Secure {
		scheme = "https"
	}
	u := &url.URL{Scheme: scheme, Host: host, Path: c.Path}
	if !cookieable(u) {
		return ErrRefused
	}
	d := ""
	if strings.HasPrefix(c.Domain, ".") {
		d = c.Domain
	}
	domain, ok := domainFor(u, d)
	if !ok || !prefixOK(c.Name, u, c.Secure, d, c.Path) || c.Name == "" && hiddenPrefix(c.Value) {
		return ErrInvalid
	}
	j.mu.Lock()
	now := j.now()
	j.mu.Unlock()
	k := &Cookie{Name: c.Name, Value: c.Value, Domain: domain, Path: c.Path, Expires: capped(c.Expires, now),
		Secure: c.Secure, HttpOnly: c.HttpOnly, SameSite: c.SameSite, Priority: c.Priority, Partition: c.Partition,
		Created: now, Accessed: now}
	return j.set(u, k, Access{Context: ContextStrict, Partition: c.Partition})
}

// All is every cookie the jar keeps that has not expired, as Chrome lists
// them all: those with the longest paths first, then the oldest.
func (j *Jar) All() []Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := j.now()
	var all []Cookie
	for _, m := range j.parts {
		for _, list := range m {
			for _, c := range list {
				if !c.expired(now) {
					all = append(all, *c)
				}
			}
		}
	}
	slices.SortFunc(all, func(a, b Cookie) int {
		if d := len(b.Path) - len(a.Path); d != 0 {
			return d
		}
		return a.Created.Compare(b.Created)
	})
	return all
}

// Delete deletes the cookies match reports true for.
func (j *Jar) Delete(match func(*Cookie) bool) {
	j.mu.Lock()
	var changes []Change
	for _, m := range j.parts {
		for k, list := range m {
			keep := list[:0]
			for _, c := range list {
				if match(c) {
					changes = append(changes, Change{Cookie: *c, Deleted: true})
					continue
				}
				keep = append(keep, c)
			}
			clear(list[len(keep):])
			m[k] = keep
		}
	}
	j.mu.Unlock()
	j.tell(changes)
}

// escapePath is path with what a URL's path escapes escaped, as Chrome
// keeps a cookie path a script gives.
func escapePath(path string) string {
	return (&url.URL{Path: path}).EscapedPath()
}

// set keeps c, made for u in a, as Chrome's cookie monster does: if u
// may set it, in place of the cookie it is equivalent to, unless that
// is one it may not replace, and then evicts what the domain has too
// many of.
func (j *Jar) set(u *url.URL, c *Cookie, a Access) error {
	secure := Secure(u)
	switch {
	case a.Script && c.HttpOnly,
		c.Secure && !secure,
		c.SameSite == SameSiteNone && !c.Secure,
		c.SameSite != SameSiteNone && a.Context < ContextLax:
		return ErrRefused
	}
	j.mu.Lock()
	now := j.now()
	m := j.parts[c.Partition]
	if m == nil {
		m = map[string][]*Cookie{}
		j.parts[c.Partition] = m
	}
	k := key(c.Domain)
	list := m[k]
	old := -1
	for i, e := range list {
		if e.Secure && !secure && e.Name == c.Name && e.Partition == c.Partition && onPath(e.Path, c.Path) &&
			(subdomain(strings.TrimPrefix(c.Domain, "."), strings.TrimPrefix(e.Domain, ".")) ||
				subdomain(strings.TrimPrefix(e.Domain, "."), strings.TrimPrefix(c.Domain, "."))) {
			j.mu.Unlock()
			return ErrRefused
		}
		if e.Name == c.Name && e.Domain == c.Domain && e.Path == c.Path {
			if a.Script && e.HttpOnly {
				j.mu.Unlock()
				return ErrRefused
			}
			old = i
		}
	}
	var changes []Change
	var was *Cookie
	if old >= 0 {
		was = list[old]
		if was.Value == c.Value {
			c.Created = was.Created
		}
		list = slices.Delete(list, old, old+1)
		if c.expired(now) {
			changes = append(changes, Change{Cookie: *was, Deleted: true})
		}
	}
	if !c.expired(now) {
		list = append(list, c)
		if was == nil || !sameData(was, c) {
			changes = append(changes, Change{Cookie: *c})
		}
	}
	m[k] = list
	changes = append(changes, j.evict(c.Partition, k, now)...)
	changes = append(changes, j.evictAll(now)...)
	j.mu.Unlock()
	j.tell(changes)
	return nil
}

// evict drops the expired cookies of partition p for key k, then, if it
// has too many, as Chrome evicts them: for a partition, the least
// recently used, to 180 cookies and 10 KiB; else down to 150, the least
// recently used first, those of low priority, then insecure ones of
// medium and of high priority, then secure ones, keeping at least 30 of
// low, 50 of medium and 70 of high priority.
func (j *Jar) evict(p Partition, k string, now time.Time) []Change {
	m := j.parts[p]
	list := m[k]
	var changes []Change
	if len(list) <= domainMax && p == (Partition{}) {
		return nil
	}
	keep := list[:0]
	for _, c := range list {
		if c.expired(now) {
			changes = append(changes, Change{Cookie: *c, Deleted: true})
			continue
		}
		keep = append(keep, c)
	}
	clear(list[len(keep):])
	list = keep
	byUse := slices.Clone(list)
	slices.SortStableFunc(byUse, func(x, y *Cookie) int { return x.Accessed.Compare(y.Accessed) })
	gone := map[*Cookie]bool{}
	drop := func(c *Cookie) {
		gone[c] = true
		changes = append(changes, Change{Cookie: *c, Deleted: true})
	}
	if p != (Partition{}) {
		bytes := 0
		for _, c := range list {
			bytes += len(c.Name) + len(c.Value)
		}
		for _, c := range byUse {
			if len(list)-len(gone) <= domainMax && bytes <= partitionMaxBytes {
				break
			}
			drop(c)
			bytes -= len(c.Name) + len(c.Value)
		}
	} else if len(list) > domainMax {
		goal := len(list) - (domainMax - domainPurge)
		rounds := []struct {
			prio          Priority
			protectSecure bool
		}{{PriorityLow, true}, {PriorityLow, false}, {PriorityMedium, true}, {PriorityHigh, true}, {PriorityMedium, false}, {PriorityHigh, false}}
		quota := map[Priority]int{PriorityLow: 30, PriorityMedium: 50, PriorityHigh: 70}
		for _, r := range rounds {
			if goal == 0 {
				break
			}
			total, secure := 0, 0
			for _, c := range byUse {
				if !gone[c] && c.Priority == r.prio {
					total++
					if c.Secure {
						secure++
					}
				}
			}
			q := quota[r.prio]
			if total <= q {
				continue
			}
			can := total - q
			if r.protectSecure {
				can = total - max(secure, q)
			}
			for _, c := range byUse {
				if goal == 0 || can <= 0 {
					break
				}
				if gone[c] || c.Priority != r.prio || r.protectSecure && c.Secure {
					continue
				}
				drop(c)
				goal--
				can--
			}
		}
	}
	if len(gone) > 0 {
		list = slices.DeleteFunc(list, func(c *Cookie) bool { return gone[c] })
	}
	m[k] = list
	return changes
}

// evictAll evicts, if the jar has more than maxCookies, the least
// recently used of those not used for safeAge, down to
// maxCookies-purgeCookies.
func (j *Jar) evictAll(now time.Time) []Change {
	total := 0
	for _, m := range j.parts {
		for _, l := range m {
			total += len(l)
		}
	}
	if total <= maxCookies {
		return nil
	}
	var old []*Cookie
	for _, m := range j.parts {
		for _, l := range m {
			for _, c := range l {
				if now.Sub(c.Accessed) > safeAge {
					old = append(old, c)
				}
			}
		}
	}
	slices.SortStableFunc(old, func(x, y *Cookie) int { return x.Accessed.Compare(y.Accessed) })
	old = old[:min(len(old), total-(maxCookies-purgeCookies))]
	if len(old) == 0 {
		return nil
	}
	gone := make(map[*Cookie]bool, len(old))
	changes := make([]Change, len(old))
	for i, c := range old {
		gone[c] = true
		changes[i] = Change{Cookie: *c, Deleted: true}
	}
	for _, m := range j.parts {
		for k, l := range m {
			m[k] = slices.DeleteFunc(l, func(c *Cookie) bool { return gone[c] })
		}
	}
	return changes
}
