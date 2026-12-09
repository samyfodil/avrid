package js

import (
	"encoding/json"
	"slices"
	"sync"

	wjs "github.com/samyfodil/warp/js"
)

// lockOrigin is an origin's Web Locks: those held, in the order they were
// granted, and the requests waiting, in the order they were made, which
// the origin's pages, frames and workers share while the browser runs.
type lockOrigin struct {
	mu      sync.Mutex
	held    []*lockRequest
	pending []*lockRequest
}

// A lockRequest is a request for the lock name that the scripts of rt,
// the client client, made and know by id.
type lockRequest struct {
	rt     *Runtime
	id     int
	name   string
	shared bool
	client string
}

func (o *Origins) lockOrigin(origin string) *lockOrigin {
	o.mu.Lock()
	defer o.mu.Unlock()
	l := o.locks[origin]
	if l == nil {
		l = &lockOrigin{}
		o.locks[origin] = l
	}
	return l
}

// lockRuntime is what a runtime keeps of Web Locks: its origin's, the
// function of its scripts that hears of their requests, and the id of
// the client they are.
type lockRuntime struct {
	origin *lockOrigin
	notify wjs.Value
	client string
}

// grantable reports whether q, waiting first for its name or about to,
// may hold its lock with those held.
func (o *lockOrigin) grantable(q *lockRequest) bool {
	for _, p := range o.pending {
		if p.name == q.name {
			if p != q {
				return false
			}
			break
		}
	}
	return !slices.ContainsFunc(o.held, func(h *lockRequest) bool { return h.name == q.name && (!q.shared || !h.shared) })
}

// process grants the requests waiting for name that may hold it, in
// order, telling their runtimes, as runtime by does.
func (o *lockOrigin) process(by *Runtime, name string) {
	for {
		i := slices.IndexFunc(o.pending, func(p *lockRequest) bool { return p.name == name })
		if i < 0 || !o.grantable(o.pending[i]) {
			return
		}
		q := o.pending[i]
		o.pending = slices.Delete(o.pending, i, i+1)
		o.held = append(o.held, q)
		by.tellLock(q, "granted")
	}
}

// tellLock tells the scripts of q's runtime that q was granted or stolen.
func (r *Runtime) tellLock(q *lockRequest, what string) {
	to := q.rt
	r.send(to, func() {
		if to.locks != nil {
			to.call(to.locks.notify, to.val(q.id), to.val(what))
		}
	})
}

// lockClose lets go of the locks the runtime's scripts hold and drops
// those they wait for, as it closes.
func (r *Runtime) lockClose() {
	l := r.locks
	if l == nil {
		return
	}
	r.locks = nil
	o := l.origin
	o.mu.Lock()
	defer o.mu.Unlock()
	var names []string
	mine := func(q *lockRequest) bool {
		if q.rt == r {
			names = append(names, q.name)
			return true
		}
		return false
	}
	o.held = slices.DeleteFunc(o.held, mine)
	o.pending = slices.DeleteFunc(o.pending, mine)
	for _, n := range names {
		o.process(r, n)
	}
}

func (r *Runtime) lockHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	id := func(c wjs.FunctionCall) int {
		n, _ := c.Argument(0).ToNumber()
		return int(n)
	}
	// lockListen(notify, client) gives notify the runtime's requests as
	// they are granted or stolen, and is whether its origin may have
	// locks.
	set("lockListen", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := r.origin()
		if o == "null" {
			return r.val(false), nil
		}
		r.locks = &lockRuntime{origin: r.opt.Origins.lockOrigin(o), notify: c.Argument(0).Keep(), client: c.Argument(1).String()}
		return r.val(true), nil
	})
	// lockRequest(id, name, shared, ifAvailable, steal) asks for the lock
	// name, and is "unavailable" if ifAvailable and it may not be held
	// now, else "queued": the request is granted as it may be.
	set("lockRequest", func(c wjs.FunctionCall) (wjs.Value, error) {
		l := r.locks
		if l == nil {
			return undef, nil
		}
		q := &lockRequest{rt: r, id: id(c), name: c.Argument(1).String(), shared: c.Argument(2).ToBoolean(), client: l.client}
		o := l.origin
		o.mu.Lock()
		defer o.mu.Unlock()
		switch {
		case c.Argument(4).ToBoolean():
			o.held = slices.DeleteFunc(o.held, func(h *lockRequest) bool {
				if h.name == q.name {
					r.tellLock(h, "stolen")
					return true
				}
				return false
			})
			o.pending = slices.Insert(o.pending, 0, q)
		case c.Argument(3).ToBoolean() && !o.grantable(q):
			return r.val("unavailable"), nil
		default:
			o.pending = append(o.pending, q)
		}
		o.process(r, q.name)
		return r.val("queued"), nil
	})
	// lockRelease(id) lets go of the lock request id holds.
	set("lockRelease", func(c wjs.FunctionCall) (wjs.Value, error) {
		if l := r.locks; l != nil {
			o, i := l.origin, id(c)
			o.mu.Lock()
			defer o.mu.Unlock()
			if j := slices.IndexFunc(o.held, func(h *lockRequest) bool { return h.rt == r && h.id == i }); j >= 0 {
				name := o.held[j].name
				o.held = slices.Delete(o.held, j, j+1)
				o.process(r, name)
			}
		}
		return undef, nil
	})
	// lockAbort(id) drops request id, and is whether it was waiting.
	set("lockAbort", func(c wjs.FunctionCall) (wjs.Value, error) {
		l := r.locks
		if l == nil {
			return r.val(false), nil
		}
		o, i := l.origin, id(c)
		o.mu.Lock()
		defer o.mu.Unlock()
		j := slices.IndexFunc(o.pending, func(p *lockRequest) bool { return p.rt == r && p.id == i })
		if j < 0 {
			return r.val(false), nil
		}
		name := o.pending[j].name
		o.pending = slices.Delete(o.pending, j, j+1)
		o.process(r, name)
		return r.val(true), nil
	})
	// lockQuery is the locks of the origin held and waited for, as JSON.
	set("lockQuery", func(c wjs.FunctionCall) (wjs.Value, error) {
		type info struct {
			ClientID string `json:"clientId"`
			Mode     string `json:"mode"`
			Name     string `json:"name"`
		}
		list := func(qs []*lockRequest) []info {
			out := make([]info, len(qs))
			for i, q := range qs {
				out[i] = info{q.client, "exclusive", q.name}
				if q.shared {
					out[i].Mode = "shared"
				}
			}
			return out
		}
		l := r.locks
		if l == nil {
			return undef, nil
		}
		l.origin.mu.Lock()
		b, err := json.Marshal(map[string][]info{"held": list(l.origin.held), "pending": list(l.origin.pending)})
		l.origin.mu.Unlock()
		if err != nil {
			return undef, err
		}
		return r.val(string(b)), nil
	})
}
