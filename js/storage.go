package js

import (
	"maps"
	"slices"
	"sync"

	wjs "github.com/samyfodil/warp/js"
)

// Origins is what a browser keeps for each origin across the pages it
// shows while it runs: localStorage, IndexedDB's databases, the Cache
// API's caches, the private file system, Web Locks and shared workers,
// which the pages given the same Origins share. It is safe to use
// from several goroutines.
type Origins struct {
	mu     sync.Mutex
	local  map[string]*Storage
	idb    map[string]*idbOrigin
	caches map[string]*cacheOrigin
	opfs   map[string]*opfsOrigin
	// picked is the folder each origin's picker of an id last picked in.
	picked map[string]string
	locks  map[string]*lockOrigin
	shared SharedWorkers
	sw     map[string]*swOrigin
	// notify is the notification permission the user gave or refused
	// each origin.
	notify map[string]string
}

// NewOrigins makes Origins that keep nothing yet.
func NewOrigins() *Origins {
	return &Origins{local: map[string]*Storage{}, idb: map[string]*idbOrigin{}, caches: map[string]*cacheOrigin{},
		opfs: map[string]*opfsOrigin{}, locks: map[string]*lockOrigin{}}
}

// LocalOrigins are the origins that have a localStorage, in order.
func (o *Origins) LocalOrigins() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Sorted(maps.Keys(o.local))
}

// Local is the localStorage of origin, a serialized one.
func (o *Origins) Local(origin string) *Storage {
	o.mu.Lock()
	defer o.mu.Unlock()
	s := o.local[origin]
	if s == nil {
		s = NewStorage()
		o.local[origin] = s
	}
	return s
}

// Tab is what a browser keeps for one of its tabs while the tab is open:
// sessionStorage for each origin, which the documents the tab shows, and
// their frames, share as they come and go, and what popups.go has of the
// tab's top-level window. It is safe to use from several goroutines.
type Tab struct {
	mu      sync.Mutex
	session map[string]*Storage
	// shownWithout is whether a PaymentRequest showed without the user's
	// activation since the user last navigated.
	shownWithout bool
	// posts are what forms posted to load documents of the tab's session
	// history, by their identifiers.
	posts    map[uint64]tabPost
	lastPost uint64
	tabWindow
}

type tabPost struct {
	typ  string
	body []byte
}

// Post keeps what a form posts, body of type typ, to load a document of
// the tab's session history, under an identifier of its own, as Chrome's
// upload identifier, which it is: going back to the document, or reloading
// it, sends it again.
func (t *Tab) Post(typ string, body []byte) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.posts == nil {
		t.posts = map[uint64]tabPost{}
	}
	t.lastPost++
	t.posts[t.lastPost] = tabPost{typ, body}
	return t.lastPost
}

// Posted is what Post kept under id.
func (t *Tab) Posted(id uint64) (typ string, body []byte, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p, ok := t.posts[id]
	return p.typ, p.body, ok
}

// NewTab makes a Tab that keeps nothing yet, in a browsing context group
// of its own.
func NewTab() *Tab {
	t := &Tab{session: map[string]*Storage{}}
	t.group = &tabGroup{tabs: []*Tab{t}}
	return t
}

// Session is the sessionStorage of origin, a serialized one.
func (t *Tab) Session(origin string) *Storage {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.session[origin]
	if s == nil {
		s = NewStorage()
		t.session[origin] = s
	}
	return s
}

// storageQuota is how many UTF-16 code units of keys and values a
// Storage holds, as Chrome's 5 MiB of localStorage per origin.
const storageQuota = 5 << 20 / 2

// Storage is a Web Storage area, what localStorage keeps: string values by
// string key, in the order the keys were first set. A host that gives
// pages of one origin the same Storage, or fills one from disk, keeps
// their localStorage across them. It is safe to use from several
// goroutines.
type Storage struct {
	mu   sync.Mutex
	keys []string
	vals map[string]string
	size int
	// views are the runtimes of the windows that have the area, which
	// hear of the changes the others make.
	views []*Runtime
}

// NewStorage makes an empty Storage.
func NewStorage() *Storage { return &Storage{vals: map[string]string{}} }

// Get is the value of key k.
func (s *Storage) Get(k string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.vals[k]
	return v, ok
}

// Set sets key k to v, and reports whether it fit the quota.
func (s *Storage) Set(k, v string) bool {
	_, _, fit := s.set(k, v)
	return fit
}

// set is Set, and the value k had, if it had one, and whether it fit the
// quota.
func (s *Storage) set(k, v string) (old string, had, fit bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, had = s.vals[k]
	size := s.size + units(v) - units(old)
	if !had {
		size += units(k)
	}
	if size > storageQuota {
		return old, had, false
	}
	if !had {
		s.keys = append(s.keys, k)
	}
	s.vals[k], s.size = v, size
	return old, had, true
}

// Remove removes key k.
func (s *Storage) Remove(k string) { s.remove(k) }

// remove is Remove, and the value k had, if it had one.
func (s *Storage) remove(k string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.vals[k]
	if ok {
		delete(s.vals, k)
		s.keys = slices.DeleteFunc(s.keys, func(x string) bool { return x == k })
		s.size -= units(k) + units(v)
	}
	return v, ok
}

// Clear removes every key.
func (s *Storage) Clear() { s.clear() }

// clear is Clear, and whether there were keys.
func (s *Storage) clear() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	had := len(s.keys) > 0
	s.keys, s.vals, s.size = nil, map[string]string{}, 0
	return had
}

// show adds runtime r to the views of s.
func (s *Storage) show(r *Runtime) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.views, r) {
		s.views = append(s.views, r)
	}
}

// hide removes runtime r from the views of s.
func (s *Storage) hide(r *Runtime) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views = slices.DeleteFunc(s.views, func(v *Runtime) bool { return v == r })
}

// Keys are the keys, in the order they were first set.
func (s *Storage) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.keys)
}

// Len is how many keys there are.
func (s *Storage) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.keys)
}

// Key is the i'th key.
func (s *Storage) Key(i int) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i < 0 || i >= len(s.keys) {
		return "", false
	}
	return s.keys[i], true
}

// storageWin is a window of a runtime, by id, and the function of its
// scripts that fires its storage events.
type storageWin struct {
	win  int
	fire wjs.Value
}

// storageArea is the window's sessionStorage if session, else its
// localStorage: its origin's, or for an opaque origin its own.
func (r *Runtime) storageArea(session bool) *Storage {
	s := &r.local
	if session {
		s = &r.session
	}
	if *s == nil {
		switch o := r.origin(); {
		case o == "null":
			*s = NewStorage()
		case session:
			*s = r.opt.Tab.Session(o)
		default:
			*s = r.opt.Origins.Local(o)
		}
		(*s).show(r)
	}
	return *s
}

// tellStorage tells the windows that have area s, but window from of r,
// which made the change, that key went from was to now, nil for none, or
// with key nil that the area was cleared.
func (r *Runtime) tellStorage(s *Storage, session bool, from int, key, was, now any) {
	url := r.docURLOf(from)
	s.mu.Lock()
	views := slices.Clone(s.views)
	s.mu.Unlock()
	for _, to := range views {
		r.send(to, func() {
			for _, w := range to.storageWins {
				if to != r || w.win != from {
					to.call(w.fire, to.val(session), to.val(key), to.val(was), to.val(now), to.val(url))
				}
			}
		})
	}
}

// docURLOf is the URL of the document of the runtime's window win.
func (r *Runtime) docURLOf(win int) string {
	if b := r.grp.blanks[win]; b != nil {
		return b.docURL()
	}
	if u := r.page.DocumentURL(); u != "" {
		return u
	}
	return "about:blank"
}

// storageClose leaves the runtime's storage areas as it closes.
func (r *Runtime) storageClose() {
	for _, s := range []*Storage{r.local, r.session} {
		if s != nil {
			s.hide(r)
		}
	}
	r.storageWins = nil
}

func (r *Runtime) storageHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	area := func(c wjs.FunctionCall) *Storage { return r.storageArea(c.Argument(0).ToBoolean()) }
	win := func(c wjs.FunctionCall, i int) int {
		n, _ := c.Argument(i).ToNumber()
		return int(n)
	}
	// storageListen(win, fire) has fire, of window win, fire its storage
	// events as other windows change the storage it has.
	set("storageListen", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.storageArea(false)
		r.storageArea(true)
		r.storageWins = append(r.storageWins, storageWin{win(c, 0), c.Argument(1).Keep()})
		return undef, nil
	})
	set("storageGet", func(c wjs.FunctionCall) (wjs.Value, error) {
		if v, ok := area(c).Get(c.Argument(1).String()); ok {
			return r.val(v), nil
		}
		return r.val(nil), nil
	})
	// storageSet(session, key, value, win), as window win sets key, is
	// whether value fit the quota.
	set("storageSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		s, k, v := area(c), c.Argument(1).String(), c.Argument(2).String()
		old, had, fit := s.set(k, v)
		if fit && (!had || old != v) {
			var was any
			if had {
				was = old
			}
			r.tellStorage(s, c.Argument(0).ToBoolean(), win(c, 3), k, was, v)
		}
		return r.val(fit), nil
	})
	set("storageRemove", func(c wjs.FunctionCall) (wjs.Value, error) {
		s, k := area(c), c.Argument(1).String()
		if old, had := s.remove(k); had {
			r.tellStorage(s, c.Argument(0).ToBoolean(), win(c, 2), k, old, nil)
		}
		return undef, nil
	})
	set("storageClear", func(c wjs.FunctionCall) (wjs.Value, error) {
		if s := area(c); s.clear() {
			r.tellStorage(s, c.Argument(0).ToBoolean(), win(c, 1), nil, nil, nil)
		}
		return undef, nil
	})
	set("storageKeys", func(c wjs.FunctionCall) (wjs.Value, error) {
		keys := area(c).Keys()
		vs := make([]wjs.Value, len(keys))
		for i, k := range keys {
			vs[i] = r.val(k)
		}
		return r.vm.NewArray(vs...)
	})
}
