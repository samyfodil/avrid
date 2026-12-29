package js

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// A group is the runtimes that message each other: a page's window and
// the workers it starts. They run on one goroutine, a worker once it is
// made on its own (startWorker): what one posts waits
// in the other's inbox until that runs its tasks, its value serialized
// as structuredClone has it.
type group struct {
	next int
	// owner is the runtime that holds each end of a channel that moved
	// between runtimes, by the end's id, and peer the id of its other end.
	owner map[int]*Runtime
	peer  map[int]int
	// wins are the windows by id, nil for one whose document is on its
	// way, and parents the id of the window each frame's is in.
	wins    map[int]*Runtime
	parents map[int]int
	// blanks are the windows of frames that show about:blank, by id,
	// whose realms are their pages' VMs'.
	blanks map[int]*blankWin
	// remotes are the windows of other tabs by the ids they have here,
	// and remoteIDs those ids.
	remotes   map[int]winRef
	remoteIDs map[winRef]int
	// placeholders are the canvases that transferred their control to an
	// OffscreenCanvas, by the ids they have here.
	placeholders map[int]placeholder
	// bridges are the other ends of the channels whose ends here are in
	// other groups, and forward where the ends that moved to another
	// group went, for what comes for them here after.
	bridges map[int]bridge
	forward map[int]bridge

	// vms are the VMs of the windows, which Interrupt reaches from any
	// goroutine, and origins the windows' origins by id, which the
	// windows of other tabs read, under mu.
	mu      sync.Mutex
	vms     map[*wjs.Runtime]bool
	origins map[int]string
}

func newGroup() *group {
	return &group{owner: map[int]*Runtime{}, peer: map[int]int{}, wins: map[int]*Runtime{}, parents: map[int]int{}, blanks: map[int]*blankWin{}, vms: map[*wjs.Runtime]bool{},
		origins: map[int]string{}}
}

// originOf is the serialized origin of the group's window win, "" if it
// has no document of its own.
func (g *group) originOf(win int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.origins[win]
}

// gone forgets window win's document.
func (g *group) gone(win int) {
	delete(g.wins, win)
	g.mu.Lock()
	delete(g.origins, win)
	g.mu.Unlock()
}

// settle withdraws the interrupt Interrupt left on the group's VMs
// other than stopped, the one whose script it stopped, so that they do not
// fail their next tasks for it: an empty call into each takes it.
func (g *group) settle(stopped *wjs.Runtime) {
	g.mu.Lock()
	vms := make([]*wjs.Runtime, 0, len(g.vms))
	for vm := range g.vms {
		if vm != stopped {
			vms = append(vms, vm)
		}
	}
	g.mu.Unlock()
	for _, vm := range vms {
		vm.RunScript("avrid:settle", "")
	}
}

func (g *group) id() int {
	g.next++
	return g.next
}

// What a delivery is for: the global object, a Worker object of the
// runtime that started it, an end of a channel, that end's other end
// closing, or an error of a worker for its Worker object.
const (
	toGlobal = iota
	toWorker
	toPort
	toClosed
	toError
)

// delivery is a message a runtime posted to another: to the end of a
// channel or the worker id to, its serialized value data, the origin of
// the runtime that sent it, the target origin it was sent to, and the
// ends of channels it moved there.
type delivery struct {
	kind    uint8
	to      int
	data    []byte
	buffers [][]byte
	origin  string
	target  string
	ports   []int
	// fault is what a worker's script threw and did not handle, for an
	// error; nil for one whose script did not load.
	fault *fault
}

// fault is an exception a worker's script threw: its message, as the
// global's error event had it, and where it was thrown.
type fault struct {
	message, filename string
	lineno, colno     int
}

// kid is a worker a runtime started, by its id there.
type kid struct {
	id int
	rt *Runtime
}

// post serializes v and sends it to runtime to as kind, to port or
// worker id at, with the ArrayBuffers of the array buffers transferred
// and the ports whose ends move gives once v is written; to nil takes
// none, its ports then closed.
func (r *Runtime) post(to *Runtime, kind uint8, at int, v wjs.Value, target string, buffers, move wjs.Value) error {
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
	if to == nil {
		for _, p := range ports {
			r.closePort(p)
		}
		return nil
	}
	moved := make([][]byte, len(abs))
	for i, ab := range abs {
		b, _ := r.vm.Bytes(ab)
		moved[i] = slices.Clone(b)
	}
	for _, p := range ports {
		r.grp.owner[p] = to
	}
	to.inbox = append(to.inbox, delivery{kind: kind, to: at, data: data, buffers: moved, origin: r.origin(), target: target, ports: ports})
	return nil
}

// origin is the serialized origin of the runtime's document: "null",
// opaque, for one at a URL with no origin of its own or in a frame
// sandboxed without allow-same-origin, whose storage is then its own.
func (r *Runtime) origin() string {
	if r.sandboxed("allow-same-origin") {
		return "null"
	}
	u, ok := parseURL(r.page.URL(), nil, nil, stNone)
	if !ok {
		return "null"
	}
	return u.origin()
}

// receive hands the scripts what the inbox holds.
func (r *Runtime) receive() {
	for len(r.inbox) > 0 {
		in := r.inbox
		r.inbox = nil
		for _, d := range in {
			if d.kind == toPort || d.kind == toClosed {
				// An end that moved on since takes it where it is now.
				if f, ok := r.grp.forward[d.to]; ok {
					d.to = f.end
					to := f.rt
					r.send(to, func() { to.inbox = append(to.inbox, d) })
					continue
				}
				if o := r.grp.owner[d.to]; o != r {
					if o != nil {
						o.inbox = append(o.inbox, d)
					}
					continue
				}
			}
			r.task(func() { r.hand(d) })
		}
	}
	r.firePosted()
}

// firePosted fires, each in a task, the messages windows of other realms
// of the VM posted.
func (r *Runtime) firePosted() {
	for len(r.posted) > 0 {
		fn := r.posted[0]
		r.posted[0] = wjs.Value{}
		r.posted = r.posted[1:]
		r.task(func() { r.call(fn) })
	}
}

// hand dispatches delivery d to the scripts, with the ports made for
// the ends it brought.
func (r *Runtime) hand(d delivery) {
	ends := make([]any, len(d.ports))
	for i, p := range d.ports {
		ends[i] = []int{p, r.grp.peer[p]}
	}
	if d.kind == toError || d.kind == toSharedError {
		var f any
		if d.fault != nil {
			f = []any{d.fault.message, d.fault.filename, d.fault.lineno, d.fault.colno}
		}
		r.call(r.workerFailed, r.val(d.to), r.val(f), r.val(d.kind == toSharedError))
		return
	}
	if d.kind == toConnect {
		ends = []any{[]int{d.to, 0}}
	}
	ports := r.call(r.cloning.arrive, r.val(ends))
	var v wjs.Value
	if d.kind != toClosed && d.kind != toConnect {
		abs := make([]wjs.Value, len(d.buffers))
		for i, b := range d.buffers {
			ab, err := r.vm.NewArrayBuffer(b)
			if err != nil {
				r.report(err)
				return
			}
			abs[i] = ab
		}
		var err error
		if v, err = r.deserialize(d.data, abs, ports); err != nil {
			r.report(err)
			return
		}
	}
	r.call(r.deliver, r.val(int(d.kind)), r.val(d.to), v, r.val(d.origin), r.val(d.target), ports)
}

// portPair gives a channel whose two ends are in this runtime ids, for
// one of them to move to another.
func (r *Runtime) portPair() (int, int) {
	a, b := r.grp.id(), r.grp.id()
	r.grp.peer[a], r.grp.peer[b] = b, a
	r.grp.owner[a], r.grp.owner[b] = r, r
	return a, b
}

// closePort closes the end of a channel here, end, telling its other end.
func (r *Runtime) closePort(end int) {
	if b, ok := r.grp.bridges[end]; ok {
		r.closeBridged(end, b)
		return
	}
	other := r.grp.peer[end]
	if to := r.grp.owner[other]; to != nil {
		to.inbox = append(to.inbox, delivery{kind: toClosed, to: other})
	}
	delete(r.grp.owner, end)
}

// startWorker starts a worker of the script at u, a module if module,
// named name, shared worker shared if it is one, and gives its id. The runtime fetches its script, with
// credentials, as it runs on, while the worker's runtime is made; the
// worker runs it once both are done, or if either fails, error is fired
// at its Worker.
func (r *Runtime) startWorker(u string, module bool, name, credentials string, shared *sharedWorker) (int, error) {
	p, err := page.Open([]byte("<!doctype html>"), page.Options{Width: 1, Height: 1, BaseURL: u})
	if err != nil {
		return 0, err
	}
	opt := r.opt
	opt.Navigate, opt.Post, opt.URLChanged, opt.Traverse, opt.Navigation = nil, nil, nil, nil, nil
	if shared != nil {
		// What a shared worker logs and throws is its own console's, not
		// its page's, as in Chrome.
		opt.Console, opt.Error = nil, nil
	}
	w := shell(p, opt, r.grp, true, name, 0)
	w.owner = r
	w.module, w.loading, w.sharedScope, w.sharedOf = module, true, shared != nil, shared
	id := r.grp.id()
	w.self = id
	booting := make(chan struct{})
	w.booting = booting
	done := func(err error) {
		w.bootErr = err
		close(booting)
		if wake := w.opt.Wake; wake != nil {
			wake()
		}
	}
	panics.Go(func() { done(w.boot()) }, done)
	r.kids = append(r.kids, kid{id, w})
	l := &workerLoad{owner: r, w: w, id: id, credentials: credentials, fetched: map[string]fetchedModule{}}
	l.fetch(u, true, "")
	return id, nil
}

// booted reports whether the runtime is made and ready to run, which a
// worker's is not while it boots or if it failed to.
func (r *Runtime) booted() bool {
	if r.booting != nil {
		select {
		case <-r.booting:
			r.booting = nil
		default:
			return false
		}
	}
	return r.bootErr == nil
}

// bootFailed reports whether the runtime failed to boot.
func (r *Runtime) bootFailed() bool { return !r.booted() && r.booting == nil }

// workerLoad is the script of a worker on its way: its classic script,
// or the module graph its module script is the root of, which the
// runtime that started it fetches.
type workerLoad struct {
	owner, w    *Runtime
	id          int
	credentials string
	// pending counts the requests out; fetched has the modules in, and
	// those asked for, by key.
	pending int
	failed  bool
	fetched map[string]fetchedModule
}

// fetchedModule is a module of a worker's graph: its source, and the
// program compiled from it, nil if it does not parse, which leaves the
// worker to throw its SyntaxError.
type fetchedModule struct {
	src  string
	prog *wjs.Program
	// failed is set for a module whose fetch failed, which HTML's module
	// map keeps, so that it is not fetched again.
	failed bool
}

// fetch requests the script at u, the worker's own if top, which its
// owner asks for, else a module its graph imports, from the module at
// from, which the worker asks for with its referrer policy.
func (l *workerLoad) fetch(u string, top bool, from string) {
	req := &Request{Method: "GET", URL: u, Dest: "worker", Mode: "cors", Credentials: l.credentials}
	if l.w.sharedOf != nil {
		req.Dest = "sharedworker"
	}
	if top {
		// A worker's own script is of its owner's origin, after every
		// redirect.
		req.Mode = "same-origin"
	} else {
		req.Referrer, req.ReferrerPolicy = from, cmp.Or(l.w.page.ReferrerPolicy(), "strict-origin-when-cross-origin")
	}
	l.pending++
	l.fetched[u] = fetchedModule{}
	l.owner.fetchLater(req, func(resp *Response, err error) { l.arrived(u, top, resp, err) })
}

// arrived takes the response to the request for the script at u.
func (l *workerLoad) arrived(u string, top bool, resp *Response, err error) {
	l.pending--
	if l.failed || l.owner.worker(l.id) != l.w {
		return
	}
	switch {
	case err != nil, resp.Status != 0 && resp.Status/100 != 2:
		l.fail()
		return
	case top && !local(u) && resp.URL != "" && origin(resp.URL) != l.owner.origin():
		l.fail()
		return
	case l.w.module && !ModuleMIME(page.KindModule, resp.Header.Get("Content-Type")):
		l.fail()
		return
	}
	if top {
		// A worker's referrer policy is its script's, not its owner's.
		l.w.page.SetReferrerPolicy(page.HeaderReferrerPolicy(resp.Header.Values("Referrer-Policy")))
	}
	src := string(resp.Body)
	if !l.w.module {
		l.w.script = src
		l.loaded()
		return
	}
	m := fetchedModule{src: src}
	if p, err := wjs.CompileModule(u, src); err == nil {
		m.prog = p
		for _, req := range p.Requests() {
			// A module of another type than JavaScript is left to the
			// worker to fetch as it links the graph.
			if len(req.Attributes) > 0 {
				continue
			}
			k, err := l.w.resolveModule(req)
			if _, seen := l.fetched[k]; err == nil && !seen {
				l.fetch(k, false, u)
			}
		}
	}
	l.fetched[u] = m
	if l.pending == 0 {
		l.w.fetched = l.fetched
		l.loaded()
	}
}

// loaded has the worker run its script.
func (l *workerLoad) loaded() {
	l.w.loading, l.w.run = false, true
}

// fail ends the worker, whose script did not load, and fires error at its
// Worker.
func (l *workerLoad) fail() {
	l.failed = true
	l.owner.stopWorker(l.id)
	if sw := l.w.sharedOf; sw != nil {
		sw.failed(l.owner, nil)
		return
	}
	l.owner.inbox = append(l.owner.inbox, delivery{kind: toError, to: l.id})
}

// loadWorkerModule fetches the module at key for a worker's script, one
// its owner did not fetch with its module graph: one it imports as it
// runs, or of another type than JavaScript.
func (r *Runtime) loadWorkerModule(key string) (string, error) {
	u, kind := moduleOf(key)
	dest := map[page.Kind]string{page.KindModule: "script", page.KindJSONModule: "json", page.KindCSSModule: "style"}[kind]
	resp, err := r.fetch(&Request{Method: "GET", URL: u, Dest: dest, Mode: "cors"})
	if err != nil || resp.Status != 0 && resp.Status/100 != 2 || !ModuleMIME(kind, resp.Header.Get("Content-Type")) {
		return "", r.vm.Throw(r.call(r.fetchFailed, r.val(u)))
	}
	return moduleSource(kind, resp.Body), nil
}

// stopWorker ends the worker id.
func (r *Runtime) stopWorker(id int) {
	if r.stopGoWorker(id) {
		return
	}
	for i, k := range r.kids {
		if k.id == id {
			k.rt.Close()
			r.kids = append(r.kids[:i], r.kids[i+1:]...)
			return
		}
	}
}

// worker is the worker id.
func (r *Runtime) worker(id int) *Runtime {
	for _, k := range r.kids {
		if k.id == id {
			return k.rt
		}
	}
	return nil
}

// closeBooted closes the workers the runtime ended while they booted that
// have booted since, or if wait, all of them once they have.
func (r *Runtime) closeBooted(wait bool) {
	r.ended = slices.DeleteFunc(r.ended, func(w *Runtime) bool {
		if wait {
			<-w.booting
		} else {
			select {
			case <-w.booting:
			default:
				return false
			}
		}
		w.close()
		return true
	})
}

// runKids runs the tasks of the workers the runtime started, by d, and
// ends those that failed to boot.
func (r *Runtime) runKids(d time.Duration) {
	r.closeBooted(false)
	for _, k := range slices.Clone(r.kids) {
		if k.rt.bootFailed() {
			r.report(k.rt.bootErr)
			r.stopWorker(k.id)
			if sw := k.rt.sharedOf; sw != nil {
				sw.failed(r, nil)
				continue
			}
			r.inbox = append(r.inbox, delivery{kind: toError, to: k.id})
			continue
		}
		k.rt.Advance(k.rt.stepOf(d))
	}
}

// busy reports whether the runtime or a worker of it has messages to take.
func (r *Runtime) busy() bool {
	if !r.booted() {
		return r.bootFailed()
	}
	if len(r.inbox) > 0 || r.run || r.mail.waiting() || len(r.grants) > 0 {
		return true
	}
	for _, k := range r.kids {
		if k.rt.busy() {
			return true
		}
	}
	for _, fd := range r.frames {
		if fd.rt != nil && fd.rt.busy() {
			return true
		}
	}
	return false
}

// startScript runs a worker's script, once it has loaded.
func (r *Runtime) startScript() {
	if !r.run {
		return
	}
	r.run = false
	if r.module {
		p, err := r.vm.ImportModule("", r.page.URL(), nil)
		if err != nil {
			if r.sharedOf != nil {
				r.report(err)
				r.sharedOf.failed(r, nil)
				return
			}
			r.uncaught(r.reportErr, err)
			return
		}
		r.call(r.evaluated, p)
		return
	}
	src := r.script
	r.script = ""
	if r.sharedOf != nil {
		// A shared worker whose script does not parse failed to load it,
		// as Chrome has it.
		if _, err := wjs.Compile(r.page.URL(), src); err != nil {
			r.report(err)
			r.sharedOf.failed(r, nil)
			return
		}
	}
	if _, err := r.evalScript(r.page.URL(), src); err != nil {
		r.uncaught(r.reportErr, err)
	}
}

// importScripts runs the scripts at urls in a worker, one after another.
func (r *Runtime) importScripts(urls []string) error {
	for _, u := range urls {
		base, _ := parseURL(r.page.URL(), nil, nil, stNone)
		pu, ok := parseURL(u, base, nil, stNone)
		if !ok {
			return r.throw("SyntaxError", "Failed to execute 'importScripts' on 'WorkerGlobalScope': The URL '"+u+"' is invalid.")
		}
		resp, err := r.fetch(&Request{Method: "GET", URL: pu.String(), Dest: "script", Mode: "no-cors"})
		if err != nil || resp.Status != 0 && resp.Status/100 != 2 {
			return r.throw("NetworkError", "Failed to execute 'importScripts' on 'WorkerGlobalScope': The script at '"+pu.String()+"' failed to load.")
		}
		if _, err := r.evalScript(pu.String(), string(resp.Body)); err != nil {
			return err
		}
	}
	return nil
}

// messageHost adds to web.js's host what workers and channels between
// runtimes call.
func (r *Runtime) messageHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) int {
		f, err := c.Argument(i).ToNumber()
		if err != nil {
			panic(err)
		}
		return int(f)
	}
	set("workerScope", func(wjs.FunctionCall) (wjs.Value, error) {
		if !r.isWorker {
			return r.val(nil), nil
		}
		return r.val(r.name), nil
	})
	set("worker", func(c wjs.FunctionCall) (wjs.Value, error) {
		id, err := r.startWorker(c.Argument(0).String(), c.Argument(1).ToBoolean(), c.Argument(2).String(), c.Argument(3).String(), nil)
		if err != nil {
			return undef, r.throw("Error", err.Error())
		}
		return r.val(id), nil
	})
	set("goWorker", func(c wjs.FunctionCall) (wjs.Value, error) {
		id, ok := r.startGoWorker(c.Argument(0).String(), c.Argument(1).String())
		if !ok {
			return r.val(nil), nil
		}
		return r.val(id), nil
	})
	set("postGo", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, r.postGo(num(c, 0), c.Argument(1), c.Argument(2))
	})
	set("terminate", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.stopWorker(num(c, 0))
		return undef, nil
	})
	// The post functions take the message, the ArrayBuffers it transfers
	// and the function that moves the ports it transfers, once written,
	// giving their ends.
	set("postWorker", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, r.post(r.worker(num(c, 0)), toGlobal, 0, c.Argument(1), "", c.Argument(2), c.Argument(3))
	})
	set("postOwner", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, r.post(r.owner, toWorker, r.self, c.Argument(0), "", c.Argument(1), c.Argument(2))
	})
	set("postPort", func(c wjs.FunctionCall) (wjs.Value, error) {
		end := num(c, 0)
		if b, ok := r.grp.bridges[end]; ok {
			return undef, r.postBridged(b, c.Argument(1), c.Argument(2), c.Argument(3))
		}
		return undef, r.post(r.grp.owner[r.grp.peer[end]], toPort, r.grp.peer[end], c.Argument(1), "", c.Argument(2), c.Argument(3))
	})
	set("postEnd", func(c wjs.FunctionCall) (wjs.Value, error) {
		end := num(c, 0)
		return undef, r.post(r.grp.owner[end], toPort, end, c.Argument(1), "", c.Argument(2), c.Argument(3))
	})
	set("portPair", func(wjs.FunctionCall) (wjs.Value, error) {
		a, b := r.portPair()
		return r.val([]int{a, b}), nil
	})
	set("portClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.closePort(num(c, 0))
		return undef, nil
	})
	set("sharedWorker", func(c wjs.FunctionCall) (wjs.Value, error) {
		ends, err := r.connectShared(c.Argument(0).String(), c.Argument(1).ToBoolean(), c.Argument(2).String(), c.Argument(3).String())
		if err != nil {
			return undef, r.throw("Error", err.Error())
		}
		return r.val(ends[:]), nil
	})
	set("sharedScope", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.sharedScope), nil })
	set("serviceScope", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.sw != nil && r.sw.version != nil), nil })
	set("importScripts", func(c wjs.FunctionCall) (wjs.Value, error) {
		var urls []string
		for i := range len(c.Arguments) {
			urls = append(urls, c.Argument(i).String())
		}
		return undef, r.importScripts(urls)
	})
}

// A mailbox is the tasks runtimes of other groups, which run on goroutines
// of their own, as a browser parses the page it goes to while the one it
// shows runs, sent a runtime.
type mailbox struct {
	mu    sync.Mutex
	tasks []func()
}

func (m *mailbox) waiting() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.tasks) > 0
}

// send queues task for runtime to: as one of its tasks if it runs on r's
// goroutine, else in its mail, which it queues as it next runs its tasks.
func (r *Runtime) send(to *Runtime, task func()) {
	if to == r || to.grp == r.grp {
		to.queueTask(task)
		return
	}
	to.toMail(task)
}

// toMail queues task in the runtime's mail, from any goroutine, and
// wakes whoever runs the runtime's tasks.
func (r *Runtime) toMail(task func()) {
	r.mail.mu.Lock()
	r.mail.tasks = append(r.mail.tasks, task)
	r.mail.mu.Unlock()
	if r.opt.Wake != nil {
		r.opt.Wake()
	}
}

// takeMail queues the tasks of the runtime's mail.
func (r *Runtime) takeMail() {
	r.mail.mu.Lock()
	tasks := r.mail.tasks
	r.mail.tasks = nil
	r.mail.mu.Unlock()
	for _, t := range tasks {
		r.queueTask(t)
	}
}
