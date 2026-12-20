package js

import (
	"slices"
	"sync"
	"sync/atomic"

	wjs "github.com/samyfodil/warp/js"
)

// SharedWorkers are the shared workers of a storage partition, which
// Origins keep: those of one origin, script URL and name are one worker,
// which each page that asks for it connects to, as a browser's tabs do.
type SharedWorkers struct {
	mu      sync.Mutex
	workers map[sharedKey]*sharedWorker
}

type sharedKey struct{ origin, url, name string }

// A sharedWorker is a shared worker's runtime and the runtimes connected
// to it. The first of those, its driver, started it and runs it as a
// worker of its own; when the driver closes, the next takes it on.
type sharedWorker struct {
	key     sharedKey
	rt      *Runtime
	clients []*Runtime
	// ends are the ends of the SharedWorker objects' channels to it, in
	// the runtimes they are in.
	ends []bridge
}

// failed fires error, from runtime from, at each SharedWorker object
// connected to the worker: an ErrorEvent of fault f, or with none an
// Event, its script having failed to load.
func (w *sharedWorker) failed(from *Runtime, f *fault) {
	sw := from.sharedWorkers()
	sw.mu.Lock()
	ends := slices.Clone(w.ends)
	if f == nil && sw.workers[w.key] == w {
		// One connecting after starts the worker again.
		delete(sw.workers, w.key)
	}
	sw.mu.Unlock()
	for _, e := range ends {
		to, d := e.rt, delivery{kind: toSharedError, to: e.end, fault: f}
		if to.closed.Load() {
			continue
		}
		from.send(to, func() {
			to.inbox = append(to.inbox, d)
			to.receive()
		})
	}
}

// A bridge is the other end of a channel whose end here is in another
// group: that end's runtime and id. Ends of bridged channels have
// negative ids, unique across groups.
type bridge struct {
	rt  *Runtime
	end int
}

var bridgeIDs atomic.Int64

func bridgeID() int { return -int(bridgeIDs.Add(1)) }

// toConnect is a delivery of a channel's end to a shared worker's global,
// for its connect event, and toSharedError of an error of a shared worker
// for the SharedWorker object whose channel's end is the one here.
const (
	toConnect = toError + 1 + iota
	toSharedError
)

// sharedWorkers is the SharedWorkers of the runtime's storage partition,
// its Origins'.
func (r *Runtime) sharedWorkers() *SharedWorkers {
	sw := &r.opt.Origins.shared
	sw.mu.Lock()
	if sw.workers == nil {
		sw.workers = map[sharedKey]*sharedWorker{}
	}
	sw.mu.Unlock()
	return sw
}

// connectShared connects the runtime to the shared worker of the script at
// u named name, starting it if none runs, and gives the ends of the
// channel to it, the one here and the worker's, and the id of the worker
// here if it started it, else 0.
func (r *Runtime) connectShared(u string, module bool, name, credentials string) ([3]int, error) {
	sw := r.sharedWorkers()
	k := sharedKey{r.origin(), u, name}
	sw.mu.Lock()
	w := sw.workers[k]
	if w != nil && w.rt.closed.Load() {
		w = nil
	}
	sw.mu.Unlock()
	started := 0
	if w == nil {
		w = &sharedWorker{key: k}
		id, err := r.startWorker(u, module, name, credentials, w)
		if err != nil {
			return [3]int{}, err
		}
		started = id
		w.rt = r.worker(id)
		sw.mu.Lock()
		sw.workers[k] = w
		sw.mu.Unlock()
	}
	sw.mu.Lock()
	if !slices.Contains(w.clients, r) {
		w.clients = append(w.clients, r)
	}
	sw.mu.Unlock()
	if !slices.Contains(r.sharedIn, w) {
		r.sharedIn = append(r.sharedIn, w)
	}
	here, there := bridgeID(), bridgeID()
	sw.mu.Lock()
	w.ends = append(w.ends, bridge{r, here})
	sw.mu.Unlock()
	r.bridgeEnd(here, w.rt, there)
	wr := w.rt
	r.send(wr, func() {
		wr.bridgeEnd(there, r, here)
		wr.inbox = append(wr.inbox, delivery{kind: toConnect, to: there})
	})
	return [3]int{here, there, started}, nil
}

// bridgeEnd makes end, here, the end of a channel whose other end is end
// other of runtime to.
func (r *Runtime) bridgeEnd(end int, to *Runtime, other int) {
	if r.grp.bridges == nil {
		r.grp.bridges = map[int]bridge{}
	}
	r.grp.bridges[end] = bridge{to, other}
	r.grp.owner[end] = r
}

// postBridged sends v, as post does, to the other end of bridged end end,
// which is in another group.
func (r *Runtime) postBridged(b bridge, v wjs.Value, buffers, move wjs.Value) error {
	data, abs, err := r.serialize(v, buffers)
	if err != nil {
		return err
	}
	var ports []int
	if !move.IsUndefined() {
		ends, err := move.Call(wjs.Value{})
		if err != nil {
			return err
		}
		if err := r.vm.ExportTo(ends, &ports); err != nil {
			return err
		}
	}
	moved := make([][]byte, len(abs))
	for i, ab := range abs {
		bs, _ := r.vm.Bytes(ab)
		moved[i] = slices.Clone(bs)
	}
	to := b.rt
	ends, setup, retarget := r.moveAcross(to, ports)
	d := delivery{kind: toPort, to: b.end, data: data, buffers: moved, origin: r.origin(), ports: ends}
	r.send(to, func() {
		for _, s := range setup {
			to.bridgeEnd(s.end, s.other.rt, s.other.end)
		}
		to.inbox = append(to.inbox, d)
		to.receive()
	})
	retarget()
	return nil
}

// arrival is an end of a channel that moves to another group, end there,
// and its other end.
type arrival struct {
	end   int
	other bridge
}

// moveAcross moves ends, the ends of channels here a message carries, to
// runtime to, of another group: each is an end there of a new id, bridged
// to its other end, which is told so, by retarget once the message is on
// its way, and what comes for it here after is forwarded there.
func (r *Runtime) moveAcross(to *Runtime, ends []int) (ids []int, setup []arrival, retarget func()) {
	var tell []func()
	for _, p := range ends {
		n := bridgeID()
		ids = append(ids, n)
		if r.grp.forward == nil {
			r.grp.forward = map[int]bridge{}
		}
		r.grp.forward[p] = bridge{to, n}
		delete(r.grp.owner, p)
		if b, ok := r.grp.bridges[p]; ok {
			delete(r.grp.bridges, p)
			setup = append(setup, arrival{n, b})
			c := b.rt
			tell = append(tell, func() { r.send(c, func() { c.retarget(b.end, bridge{to, n}) }) })
			continue
		}
		q := r.grp.peer[p]
		holder := r.grp.owner[q]
		if holder == nil {
			holder = r
		}
		setup = append(setup, arrival{n, bridge{holder, q}})
		r.bridgeEnd(q, to, n)
		r.grp.owner[q] = holder
	}
	return ids, setup, func() {
		for _, t := range tell {
			t()
		}
	}
}

// retarget has end here, bridged to an end that moved to another group,
// bridged to b, where it is now, or tells where end went in turn.
func (r *Runtime) retarget(end int, b bridge) {
	if _, ok := r.grp.bridges[end]; ok {
		r.grp.bridges[end] = b
		return
	}
	if f, ok := r.grp.forward[end]; ok {
		to := f.rt
		r.send(to, func() { to.retarget(f.end, b) })
	}
}

// closeBridged closes bridged end end, telling its other end.
func (r *Runtime) closeBridged(end int, b bridge) {
	delete(r.grp.bridges, end)
	delete(r.grp.owner, end)
	to := b.rt
	if !to.closed.Load() {
		r.send(to, func() { to.inbox = append(to.inbox, delivery{kind: toClosed, to: b.end}) })
	}
}

// leaveShared disconnects the runtime, which is closing, from the shared
// workers it connected to, handing those it drives to the next runtime
// connected, or ending them if none is.
func (r *Runtime) leaveShared() {
	for _, w := range r.sharedIn {
		sw := r.sharedWorkers()
		sw.mu.Lock()
		w.clients = slices.DeleteFunc(w.clients, func(c *Runtime) bool { return c == r || c.closed.Load() })
		var next *Runtime
		if len(w.clients) == 0 {
			if sw.workers[w.key] == w {
				delete(sw.workers, w.key)
			}
		} else {
			next = w.clients[0]
		}
		sw.mu.Unlock()
		i := slices.IndexFunc(r.kids, func(k kid) bool { return k.rt == w.rt })
		if i < 0 || next == nil {
			continue
		}
		k := r.kids[i]
		r.kids = slices.Delete(r.kids, i, i+1)
		wr := k.rt
		r.send(next, func() {
			wr.owner = next
			next.kids = append(next.kids, kid{next.grp.id(), wr})
		})
	}
	r.sharedIn = nil
}
