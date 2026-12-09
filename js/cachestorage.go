package js

import (
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"

	wjs "github.com/samyfodil/warp/js"
)

// cacheOrigin is an origin's CacheStorage: its caches by name, in the
// order they were made, which the pages, frames and workers of the origin
// share while the browser runs.
type cacheOrigin struct {
	mu     sync.Mutex
	names  []string
	caches map[string]*cacheStore
}

// A cacheStore is a cache's entries, as Chrome keeps them one for each URL,
// in the order they were put.
type cacheStore struct{ entries []*cacheEntry }

// A cacheEntry is a request and the response put for it.
type cacheEntry struct {
	URL        string      `json:"url"` // without its fragment
	Method     string      `json:"method"`
	ReqHeaders [][2]string `json:"reqHeaders"`
	Status     int         `json:"status"`
	StatusText string      `json:"statusText"`
	Type       string      `json:"type"`
	Headers    [][2]string `json:"headers"`
	URLs       []string    `json:"urls"`
	Null       bool        `json:"null"` // the response has no body
	body       []byte
	// pad is what an opaque response adds to the origin's usage, random
	// as Chrome's padding, which keeps its size from scripts.
	pad int64
}

func (o *Origins) cacheStorage(origin string) *cacheOrigin {
	o.mu.Lock()
	defer o.mu.Unlock()
	c := o.caches[origin]
	if c == nil {
		c = &cacheOrigin{caches: map[string]*cacheStore{}}
		o.caches[origin] = c
	}
	return c
}

// cacheRuntime is the runtime's CacheStorage: its origin's, an opaque
// origin's its own, and the caches its scripts opened by handle, which
// keep their entries when deleted from it.
type cacheRuntime struct {
	origin  *cacheOrigin
	handles []*cacheStore
}

func (r *Runtime) cacheStorage() *cacheRuntime {
	if r.caches == nil {
		r.caches = &cacheRuntime{}
		if o := r.origin(); o != "null" {
			r.caches.origin = r.opt.Origins.cacheStorage(o)
		} else {
			r.caches.origin = &cacheOrigin{caches: map[string]*cacheStore{}}
		}
	}
	return r.caches
}

// cacheQuery is a request the entries of a cache are matched against, as
// the Cache API's query cache matches them.
type cacheQuery struct {
	URL          string      `json:"url"`
	Method       string      `json:"method"`
	Headers      [][2]string `json:"headers"`
	IgnoreSearch bool        `json:"ignoreSearch"`
	IgnoreMethod bool        `json:"ignoreMethod"`
	IgnoreVary   bool        `json:"ignoreVary"`
}

func withoutSearch(u string) string {
	if i := strings.IndexByte(u, '?'); i >= 0 {
		return u[:i]
	}
	return u
}

func headerValue(hs [][2]string, name string) (string, bool) {
	var vs []string
	for _, h := range hs {
		if strings.EqualFold(h[0], name) {
			vs = append(vs, h[1])
		}
	}
	return strings.Join(vs, ", "), vs != nil
}

// matches reports whether entry e answers q.
func (q *cacheQuery) matches(e *cacheEntry) bool {
	if !q.IgnoreMethod && q.Method != "GET" {
		return false
	}
	a, b := q.URL, e.URL
	if q.IgnoreSearch {
		a, b = withoutSearch(a), withoutSearch(b)
	}
	if a != b {
		return false
	}
	vary, ok := headerValue(e.Headers, "vary")
	if q.IgnoreVary || !ok {
		return true
	}
	for _, f := range strings.Split(vary, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if f == "*" {
			return false
		}
		x, xok := headerValue(e.ReqHeaders, f)
		y, yok := headerValue(q.Headers, f)
		if x != y || xok != yok {
			return false
		}
	}
	return true
}

func (r *Runtime) cacheHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	str := func(c wjs.FunctionCall, i int) string { return c.Argument(i).String() }
	// locked runs f holding the origin's lock.
	locked := func(name string, f func(c wjs.FunctionCall, cs *cacheRuntime) (wjs.Value, error)) {
		set(name, func(c wjs.FunctionCall) (wjs.Value, error) {
			cs := r.cacheStorage()
			cs.origin.mu.Lock()
			defer cs.origin.mu.Unlock()
			return f(c, cs)
		})
	}
	store := func(c wjs.FunctionCall, cs *cacheRuntime) *cacheStore {
		n, _ := c.Argument(0).ToNumber()
		if i := int(n) - 1; i >= 0 && i < len(cs.handles) {
			return cs.handles[i]
		}
		return nil
	}
	query := func(c wjs.FunctionCall, i int) (q cacheQuery) {
		json.Unmarshal([]byte(str(c, i)), &q)
		return q
	}
	locked("cacheNames", func(c wjs.FunctionCall, cs *cacheRuntime) (wjs.Value, error) {
		names := make([]any, len(cs.origin.names))
		for i, n := range cs.origin.names {
			names[i] = n
		}
		return r.val(names), nil
	})
	locked("cacheHas", func(c wjs.FunctionCall, cs *cacheRuntime) (wjs.Value, error) {
		return r.val(cs.origin.caches[str(c, 0)] != nil), nil
	})
	// cacheOpen is a handle of the cache named argument 0, made if
	// argument 1, else 0 for none.
	locked("cacheOpen", func(c wjs.FunctionCall, cs *cacheRuntime) (wjs.Value, error) {
		name := str(c, 0)
		s := cs.origin.caches[name]
		if s == nil {
			if !c.Argument(1).ToBoolean() {
				return r.val(0), nil
			}
			s = &cacheStore{}
			cs.origin.caches[name] = s
			cs.origin.names = append(cs.origin.names, name)
		}
		i := slices.Index(cs.handles, s)
		if i < 0 {
			cs.handles = append(cs.handles, s)
			i = len(cs.handles) - 1
		}
		return r.val(i + 1), nil
	})
	locked("cacheDelete", func(c wjs.FunctionCall, cs *cacheRuntime) (wjs.Value, error) {
		name := str(c, 0)
		if cs.origin.caches[name] == nil {
			return r.val(false), nil
		}
		delete(cs.origin.caches, name)
		cs.origin.names = slices.DeleteFunc(cs.origin.names, func(n string) bool { return n == name })
		return r.val(true), nil
	})
	// cacheMatch(handle, query, all, bodies) is the entries of the cache
	// query matches, the first only unless all, as their JSON and, with
	// bodies, their bodies.
	locked("cacheMatch", func(c wjs.FunctionCall, cs *cacheRuntime) (wjs.Value, error) {
		s := store(c, cs)
		var q *cacheQuery
		if a := c.Argument(1); !a.IsUndefined() {
			qq := query(c, 1)
			q = &qq
		}
		all, bodies := c.Argument(2).ToBoolean(), c.Argument(3).ToBoolean()
		found := []*cacheEntry{}
		if s != nil {
			for _, e := range s.entries {
				if q == nil || q.matches(e) {
					found = append(found, e)
					if !all {
						break
					}
				}
			}
		}
		meta, err := json.Marshal(found)
		if err != nil {
			return wjs.Value{}, err
		}
		out := []any{string(meta)}
		if bodies {
			for _, e := range found {
				b, err := r.vm.NewArrayBuffer(slices.Clone(e.body))
				if err != nil {
					return wjs.Value{}, err
				}
				out = append(out, b)
			}
		}
		return r.val(out), nil
	})
	// cachePut(handle, entry, body) puts the entry, in place of the one
	// of its URL.
	locked("cachePut", func(c wjs.FunctionCall, cs *cacheRuntime) (wjs.Value, error) {
		s := store(c, cs)
		var e cacheEntry
		if s == nil || json.Unmarshal([]byte(str(c, 1)), &e) != nil {
			return r.val(false), nil
		}
		if !e.Null {
			b, _ := r.vm.Bytes(c.Argument(2))
			e.body = slices.Clone(b)
		}
		if e.Type == "opaque" {
			e.pad = rand.Int64N(14431 << 10)
		}
		s.entries = slices.DeleteFunc(s.entries, func(o *cacheEntry) bool { return o.URL == e.URL })
		s.entries = append(s.entries, &e)
		return r.val(true), nil
	})
	locked("cacheRemove", func(c wjs.FunctionCall, cs *cacheRuntime) (wjs.Value, error) {
		s := store(c, cs)
		if s == nil {
			return r.val(false), nil
		}
		q := query(c, 1)
		n := len(s.entries)
		s.entries = slices.DeleteFunc(s.entries, q.matches)
		return r.val(len(s.entries) < n), nil
	})
}
