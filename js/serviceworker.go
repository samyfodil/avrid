package js

import (
	"cmp"
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// swOrigin is an origin's service workers: its registrations, by scope,
// the windows of the origin, which are its clients, and the runtimes
// whose scripts know of its registrations, which hear as they change.
type swOrigin struct {
	mu         sync.Mutex
	origin     string
	regs       []*swReg
	clients    []*swClient
	containers []*Runtime
	// idle stops the origin's workers a while after its last window
	// closed.
	idle *time.Timer
	// notes are the notifications the registrations show, in the order
	// they are listed, and noteSeq the number of the last without a tag.
	notes   []*swNote
	noteSeq int
}

// swIdle is how long an origin's workers run on once its last window
// closed: Chrome's idle timeout of a service worker.
const swIdle = 30 * time.Second

// swUpdateDelay is how long after a navigation it controls an active
// worker's script is fetched again, each navigation before then putting
// it off: ServiceWorkerContext::GetUpdateDelay.
const swUpdateDelay = time.Second

// A swReg is a service worker registration: its scope, how its script
// is fetched, and its workers in each slot.
type swReg struct {
	id                          int
	scope, updateViaCache       string
	installing, waiting, active *swVersion
	// gone is set once it is unregistered, while a client is still
	// controlled by its active worker.
	gone bool
}

// A swVersion is a service worker: its script, its state, and the runtime
// that runs it, on a goroutine of its own, while it runs.
type swVersion struct {
	id          int
	reg         *swReg
	script, src string
	module      bool
	state       string
	skip        bool
	opt         Options
	rt          *Runtime
	stop        chan struct{}
	// update is the soft update a navigation it controls schedules.
	update *time.Timer
}

// A swClient is a window of the origin: the runtime, its id, URL and
// frame type, and the worker that controls it, if one does.
type swClient struct {
	rt                 *Runtime
	id, url, frameType string
	ctl                *swVersion
}

// swState is what a runtime keeps of service workers: its origin's, the
// function of its scripts that hears as they change, the worker that
// controls it, as its scripts last heard, and, in a service worker, its
// own version and what waits on its scripts.
type swState struct {
	origin  *swOrigin
	notify  wjs.Value
	ctl     *swVersion
	client  *swClient
	version *swVersion
	waits   map[int]func(ok bool)
	answers map[int]func(*Response, error, bool)
	next    int
}

var swIDs atomic.Int64

func swID() int { return int(swIDs.Add(1)) }

func (o *Origins) swOrigin(origin string) *swOrigin {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.sw == nil {
		o.sw = map[string]*swOrigin{}
	}
	s := o.sw[origin]
	if s == nil {
		s = &swOrigin{origin: origin}
		o.sw[origin] = s
	}
	return s
}

// swOrigin is the service workers of the runtime's origin, nil if it may
// have none: one not secure, or opaque.
func (r *Runtime) swOrigin() *swOrigin {
	o := r.origin()
	if o == "null" || !r.secure() || !strings.HasPrefix(o, "http") {
		return nil
	}
	return r.opt.Origins.swOrigin(o)
}

// swJoin makes a window a client of its origin's service workers,
// controlled by the active worker of the registration whose scope its URL
// is in, if there is one.
func (r *Runtime) swJoin() {
	o := r.swOrigin()
	if o == nil {
		return
	}
	u := r.page.URL()
	c := &swClient{rt: r, id: newUUID(), url: u, frameType: "top-level"}
	if r.parent != nil {
		c.frameType = "nested"
	}
	given := r.opt.ServiceWorker
	r.opt.ServiceWorker = nil
	o.mu.Lock()
	if o.idle != nil {
		o.idle.Stop()
		o.idle = nil
	}
	if given != nil && given.o == o && r.parent == nil {
		c.id = given.id
		if given.v.state != "redundant" {
			c.ctl = given.v
		}
	} else if reg := o.match(u); reg != nil && reg.active != nil {
		c.ctl = reg.active
	}
	o.clients = append(o.clients, c)
	if c.ctl != nil {
		o.scheduleUpdate(c.ctl)
	}
	o.mu.Unlock()
	r.sw = &swState{origin: o, ctl: c.ctl, client: c}
}

// scheduleUpdate has worker v's script fetched again swUpdateDelay from
// now, as a navigation it controls has it, putting off one scheduled, as
// Blink's ServiceWorkerVersion::ScheduleUpdate does. The update is the
// registration's, by a window of the origin, if v is still its active
// worker then. It holds o's lock.
func (o *swOrigin) scheduleUpdate(v *swVersion) {
	if v.update != nil {
		v.update.Reset(swUpdateDelay)
		return
	}
	v.update = time.AfterFunc(swUpdateDelay, func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		v.update = nil
		reg := v.reg
		if reg.gone || reg.active != v || len(o.clients) == 0 {
			return
		}
		via := o.clients[0].rt
		script, scope, module, viaCache := v.script, reg.scope, v.module, reg.updateViaCache
		via.toMail(func() {
			if via.sw != nil {
				via.swRegister(0, script, scope, module, viaCache, reg)
			}
		})
	})
}

// swLeave takes a closing runtime off its origin's service workers: a
// window off its clients, a worker it controlled activating the one
// waiting, and a service worker's goroutine stopping.
func (r *Runtime) swLeave() {
	s := r.sw
	if s == nil {
		return
	}
	o := s.origin
	o.mu.Lock()
	defer o.mu.Unlock()
	o.containers = slices.DeleteFunc(o.containers, func(c *Runtime) bool { return c == r })
	if s.client == nil {
		return
	}
	o.clients = slices.DeleteFunc(o.clients, func(c *swClient) bool { return c == s.client })
	if v := s.client.ctl; v != nil {
		o.released(v.reg)
	}
	if len(o.clients) == 0 && o.idle == nil {
		o.idle = time.AfterFunc(swIdle, func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.idle = nil
			if len(o.clients) == 0 {
				o.stopAll()
			}
		})
	}
}

// stopAll stops the origin's workers, with no window of it left, as
// Chrome stops those idle; they start again for the next event, and one
// installing is given up.
func (o *swOrigin) stopAll() {
	for _, reg := range slices.Clone(o.regs) {
		if v := reg.installing; v != nil {
			reg.installing = nil
			o.setState(v, "redundant")
			if reg.waiting == nil && reg.active == nil {
				o.clear(reg)
			}
		}
		if v := reg.active; v != nil && v.state == "activating" {
			o.setState(v, "activated")
		}
		for _, v := range []*swVersion{reg.waiting, reg.active} {
			if v != nil {
				v.halt()
			}
		}
	}
}

// match is the registration whose scope url is in, the longest such, nil
// if none.
func (o *swOrigin) match(url string) *swReg {
	var best *swReg
	for _, reg := range o.regs {
		if !reg.gone && strings.HasPrefix(url, reg.scope) && (best == nil || len(reg.scope) > len(best.scope)) {
			best = reg
		}
	}
	return best
}

func (o *swOrigin) byScope(scope string) *swReg {
	for _, reg := range o.regs {
		if !reg.gone && reg.scope == scope {
			return reg
		}
	}
	return nil
}

func (o *swOrigin) reg(id int) *swReg {
	for _, reg := range o.regs {
		if reg.id == id {
			return reg
		}
	}
	return nil
}

// controls reports whether a client is controlled by a worker of reg.
func (o *swOrigin) controls(reg *swReg) bool {
	return slices.ContainsFunc(o.clients, func(c *swClient) bool { return c.ctl != nil && c.ctl.reg == reg })
}

// released goes on as the last client a worker of reg controlled may
// have gone: the worker waiting activates, or an unregistered reg ends.
func (o *swOrigin) released(reg *swReg) {
	if o.controls(reg) {
		return
	}
	if reg.gone {
		o.clear(reg)
		return
	}
	o.tryActivate(reg)
}

// info is what the scripts are told of a worker: its id, script and state.
func (v *swVersion) info() any {
	if v == nil {
		return nil
	}
	return []any{v.id, v.script, v.state}
}

// info is what the scripts are told of a registration.
func (reg *swReg) info() []any {
	return []any{reg.id, reg.scope, reg.updateViaCache, reg.installing.info(), reg.waiting.info(), reg.active.info(), reg.gone}
}

// tell has each runtime that knows of the origin's registrations hear of
// reg as it is now.
func (o *swOrigin) tell(reg *swReg) {
	info := reg.info()
	for _, c := range o.containers {
		c.swNotify("reg", info)
	}
}

// swNotify has the runtime's scripts hear what of kind, in a task.
func (r *Runtime) swNotify(kind string, args ...any) {
	r.toMail(func() {
		if r.sw != nil && r.sw.notify.IsObject() {
			vals := []wjs.Value{r.val(kind)}
			for _, a := range args {
				vals = append(vals, r.val(a))
			}
			r.call(r.sw.notify, vals...)
		}
	})
}

// setState sets v's state, telling the runtimes that know of it.
func (o *swOrigin) setState(v *swVersion, state string) {
	v.state = state
	o.tell(v.reg)
	if state == "redundant" {
		v.halt()
	}
}

// control has client c controlled by v, firing controllerchange at its
// container.
func (o *swOrigin) control(c *swClient, v *swVersion) {
	old := c.ctl
	c.ctl = v
	rt := c.rt
	rt.toMail(func() {
		if rt.sw != nil {
			rt.sw.ctl = v
		}
	})
	rt.swNotify("controller", v.info())
	if old != nil && old.reg != v.reg {
		o.released(old.reg)
	}
}

// start runs v: makes its runtime, on a goroutine of its own, and runs
// its script there, calling evaluated with whether it ran.
func (o *swOrigin) start(v *swVersion, evaluated func(ok bool)) {
	p, err := page.Open([]byte("<!doctype html>"), page.Options{Width: 1, Height: 1, BaseURL: v.script})
	if err != nil {
		evaluated(false)
		return
	}
	wake := make(chan struct{}, 1)
	opt := v.opt
	opt.Navigate, opt.Post, opt.URLChanged, opt.Traverse, opt.Navigation = nil, nil, nil, nil, nil
	opt.Clock = true
	opt.Wake = func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	rt := shell(p, opt, newGroup(), true, "", 0)
	rt.sw = &swState{origin: o, version: v}
	stop := make(chan struct{})
	v.rt, v.stop = rt, stop
	panics.Go(func() {
		if err := rt.boot(); err != nil {
			rt.report(err)
			o.mu.Lock()
			evaluated(false)
			o.mu.Unlock()
			<-stop
			rt.Close()
			return
		}
		rt.queueTask(func() {
			ok := rt.swEvaluate(v)
			o.mu.Lock()
			evaluated(ok)
			o.mu.Unlock()
		})
		last := mono.Now()
		t := time.NewTimer(time.Hour)
		defer t.Stop()
		for {
			now := mono.Now()
			rt.Advance(now.Sub(last))
			last = now
			wait := time.Second
			if d, ok := rt.NextTimer(); ok {
				wait = min(wait, d)
			}
			if rt.busy() {
				wait = 0
			}
			t.Reset(wait)
			select {
			case <-wake:
			case <-t.C:
			case <-stop:
				rt.swAbort()
				rt.Close()
				return
			}
		}
	}, func(err error) { rt.report(err) })
}

// swAbort ends what the service worker's scripts were answering as it
// stops: a fetch goes to the network, a lifecycle event fails.
func (r *Runtime) swAbort() {
	s := r.sw
	for id, f := range s.answers {
		delete(s.answers, id)
		f(nil, nil, true)
	}
	for id, f := range s.waits {
		delete(s.waits, id)
		f(false)
	}
}

// swEvaluate runs v's script in the service worker's runtime, and is
// whether it ran without throwing.
func (r *Runtime) swEvaluate(v *swVersion) bool {
	if v.module {
		r.module = true
		r.fetched = map[string]fetchedModule{}
		m := fetchedModule{src: v.src}
		if p, err := wjs.CompileModule(v.script, v.src); err == nil {
			m.prog = p
		}
		r.fetched[v.script] = m
		p, err := r.vm.ImportModule("", v.script, nil)
		if err != nil {
			r.uncaught(r.reportErr, err)
			return false
		}
		r.call(r.evaluated, p)
		return true
	}
	if _, err := r.evalScript(v.script, v.src); err != nil {
		r.uncaught(r.reportErr, err)
		return false
	}
	return true
}

// halt stops v's runtime, if it runs.
func (v *swVersion) halt() {
	if v.stop != nil {
		close(v.stop)
		v.stop, v.rt = nil, nil
	}
}

// run has v's runtime run task, starting it first if it does not run,
// as a worker that ended starts again for an event.
func (o *swOrigin) run(v *swVersion, task func(rt *Runtime)) {
	if v.state == "redundant" {
		return
	}
	if v.rt == nil {
		o.start(v, func(bool) {})
	}
	rt := v.rt
	rt.toMail(func() { task(rt) })
}

// swRegister registers the service worker of the script at script for
// scope, settling the scripts' promise pid: fetches the script, and
// installs it unless it is the one the registration has.
func (r *Runtime) swRegister(pid int, script, scope string, module bool, viaCache string, reg *swReg) {
	o := r.sw.origin
	fail := func(name, why string) {
		r.swNotify("settle", pid, false, []string{name, "Failed to register a ServiceWorker for scope ('" + scope + "') with script ('" + script + "'): " + why})
	}
	if reg != nil {
		fail = func(name, why string) {
			r.swNotify("settle", pid, false, []string{name, "Failed to update a ServiceWorker for scope ('" + scope + "') with script ('" + script + "'): " + why})
		}
	}
	if reg == nil {
		// Registering again what is registered settles with it, fetching
		// nothing, as the Register algorithm of the Service Workers
		// standard has it.
		o.mu.Lock()
		if old := o.byScope(scope); old != nil && !old.gone && old.updateViaCache == viaCache {
			if newest := cmp.Or(old.installing, old.waiting, old.active); newest != nil && newest.script == script && newest.module == module {
				info := old.info()
				o.mu.Unlock()
				r.swNotify("settle", pid, true, info)
				return
			}
		}
		o.mu.Unlock()
	}
	req := &Request{Method: "GET", URL: script, Header: http.Header{"Service-Worker": {"script"}}, Dest: "serviceworker", Mode: "same-origin", Credentials: "same-origin"}
	if viaCache != "all" {
		// The script is checked with its server, as the update algorithm
		// of the Service Workers standard has it.
		req.Cache = "no-cache"
	}
	r.fetchLater(req, func(resp *Response, err error) {
		switch {
		case err != nil:
			fail("TypeError", "An unknown error occurred when fetching the script.")
			return
		case resp.Status != 0 && resp.Status/100 != 2:
			fail("TypeError", fmt.Sprintf("A bad HTTP response code (%d) was received when fetching the script.", resp.Status))
			return
		}
		if ct := resp.Header.Get("Content-Type"); ct == "" {
			fail("SecurityError", "The script does not have a MIME type.")
			return
		} else if !ModuleMIME(page.KindModule, ct) {
			essence, _, _ := strings.Cut(ct, ";")
			fail("SecurityError", "The script has an unsupported MIME type ('"+strings.TrimSpace(essence)+"').")
			return
		}
		maxScope := script[:strings.LastIndex(script, "/")+1]
		if allowed := resp.Header.Get("Service-Worker-Allowed"); allowed != "" {
			base, _ := parseURL(script, nil, nil, stNone)
			if u, ok := parseURL(allowed, base, nil, stNone); ok {
				maxScope = u.String()
			}
		}
		if !strings.HasPrefix(scope, maxScope) {
			fail("SecurityError", "The path of the provided scope ('"+pathOf(scope)+"') is not under the max scope allowed ('"+pathOf(maxScope)+"'). Adjust the scope, move the Service Worker script, or use the Service-Worker-Allowed HTTP header to allow the scope.")
			return
		}
		src := string(resp.Body)
		o.mu.Lock()
		defer o.mu.Unlock()
		if reg == nil {
			reg = o.byScope(scope)
		}
		if reg != nil {
			reg.updateViaCache = viaCache
			if newest := cmp.Or(reg.installing, reg.waiting, reg.active); newest != nil && newest.script == script && newest.src == src {
				r.swNotify("settle", pid, true, reg.info())
				return
			}
		} else {
			reg = &swReg{id: swID(), scope: scope, updateViaCache: viaCache}
			o.regs = append(o.regs, reg)
		}
		v := &swVersion{id: swID(), reg: reg, script: script, src: src, module: module, state: "parsed", opt: r.opt}
		o.start(v, func(ok bool) {
			if !ok {
				v.halt()
				if reg.installing == nil && reg.waiting == nil && reg.active == nil {
					o.regs = slices.DeleteFunc(o.regs, func(x *swReg) bool { return x == reg })
				}
				fail("TypeError", "ServiceWorker script evaluation failed")
				return
			}
			if old := reg.installing; old != nil {
				o.setState(old, "redundant")
			}
			reg.installing = v
			v.state = "installing"
			o.tell(reg)
			r.swNotify("settle", pid, true, reg.info())
			o.lifecycle(v, "install", func(ok bool) { o.installed(v, ok) })
		})
	})
}

// pathOf is the path of url.
func pathOf(url string) string {
	if u, ok := parseURL(url, nil, nil, stNone); ok {
		return u.pathString()
	}
	return url
}

// lifecycle fires the event kind, install or activate, at v's global, and
// calls done, holding o's lock, as the promises its listeners waited on
// settle, with whether they all fulfilled.
func (o *swOrigin) lifecycle(v *swVersion, kind string, done func(ok bool)) {
	o.run(v, func(rt *Runtime) {
		s := rt.sw
		s.next++
		id := s.next
		if s.waits == nil {
			s.waits = map[int]func(bool){}
		}
		s.waits[id] = func(ok bool) {
			o.mu.Lock()
			defer o.mu.Unlock()
			done(ok)
		}
		rt.call(s.notify, rt.val(kind), rt.val(id))
	})
}

// installed goes on as v's install event settled, ok if it installed.
func (o *swOrigin) installed(v *swVersion, ok bool) {
	reg := v.reg
	if reg.installing != v {
		return
	}
	reg.installing = nil
	if !ok {
		o.setState(v, "redundant")
		if reg.waiting == nil && reg.active == nil {
			o.clear(reg)
		}
		return
	}
	if old := reg.waiting; old != nil {
		o.setState(old, "redundant")
	}
	reg.waiting = v
	o.setState(v, "installed")
	o.tryActivate(reg)
}

// tryActivate activates reg's waiting worker if no client is controlled
// by its active one, or the waiting one skips waiting.
func (o *swOrigin) tryActivate(reg *swReg) {
	v := reg.waiting
	if v == nil || reg.active != nil && reg.active.state != "redundant" && !v.skip && o.controls(reg) {
		return
	}
	old := reg.active
	if old != nil {
		o.setState(old, "redundant")
	}
	reg.active, reg.waiting = v, nil
	o.setState(v, "activating")
	for _, c := range o.clients {
		if old != nil && c.ctl == old {
			o.control(c, v)
		}
	}
	o.lifecycle(v, "activate", func(bool) {
		if v.state == "activating" {
			o.setState(v, "activated")
		}
	})
}

// clear ends reg, once unregistered with no client its worker controls.
func (o *swOrigin) clear(reg *swReg) {
	reg.gone = true
	for _, f := range o.dropNotes(reg) {
		f()
	}
	o.regs = slices.DeleteFunc(o.regs, func(x *swReg) bool { return x == reg })
	for _, v := range []*swVersion{reg.installing, reg.waiting, reg.active} {
		if v != nil {
			o.setState(v, "redundant")
		}
	}
	reg.installing, reg.waiting, reg.active = nil, nil, nil
	o.tell(reg)
}

// swFetch has the worker that controls the window answer req, as its
// fetch event does, calling done with what it answers, or the network's
// answer if it leaves it to the network.
func (r *Runtime) swFetch(req *Request, done func(*Response, error)) bool {
	s := r.sw
	if s == nil || s.ctl == nil || !strings.HasPrefix(req.URL, "http") {
		return false
	}
	o, v, client := s.origin, s.ctl, s.client.id
	o.mu.Lock()
	defer o.mu.Unlock()
	o.run(v, func(rt *Runtime) {
		rt.swFetchEvent(req, client, "", func(resp *Response, err error, fallback bool) {
			r.toMail(func() {
				if fallback {
					r.fetchLater(req, done)
					return
				}
				if err == nil && resp != nil && resp.Status >= 400 && r.opt.Console != nil {
					r.opt.Console("error", FailedStatus(resp.Status, resp.StatusText))
				}
				done(resp, err)
			})
		})
	})
	return true
}

// FailedStatus is what Chrome logs of a response with error status
// status, its status text text as the response has it.
func FailedStatus(status int, text string) string {
	return "Failed to load resource: the server responded with a status of " + strconv.Itoa(status) + " (" + text + ")"
}

// swFetchEvent fires a fetch event for req, of client, at the service
// worker's global, answer taking what its listeners respond with.
func (r *Runtime) swFetchEvent(req *Request, client, resulting string, answer func(*Response, error, bool)) {
	s := r.sw
	s.next++
	id := s.next
	if s.answers == nil {
		s.answers = map[int]func(*Response, error, bool){}
	}
	s.answers[id] = answer
	var headers [][2]string
	for k, vs := range req.Header {
		for _, v := range vs {
			headers = append(headers, [2]string{strings.ToLower(k), v})
		}
	}
	body := wjs.Value{}
	if req.Body != nil {
		body, _ = r.vm.NewArrayBuffer(slices.Clone(req.Body))
	}
	r.call(s.notify, r.val("fetch"), r.val(id), r.val([]any{req.Method, req.URL, headers, req.Mode, req.Credentials, req.Dest, req.Cache, req.Referrer, req.ReferrerPolicy}), body, r.val(client), r.val(resulting))
}

// A ServiceWorkerClient is a window loading in the scope of a service
// worker, which controls it: what it fetches as it loads, its document
// first, goes to the worker's fetch event, and its runtime, given it as
// Options.ServiceWorker, is the client the worker knows.
type ServiceWorkerClient struct {
	o  *swOrigin
	v  *swVersion
	id string
}

// ServiceWorkerClient is the client a window loading url is, controlled
// by the active worker of the registration whose scope url is in; nil if
// url is in none.
func (o *Origins) ServiceWorkerClient(url string) *ServiceWorkerClient {
	u, ok := parseURL(url, nil, nil, stNone)
	if !ok || u.scheme != "http" && u.scheme != "https" {
		return nil
	}
	o.mu.Lock()
	s := o.sw[u.origin()]
	o.mu.Unlock()
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reg := s.match(url)
	if reg == nil || reg.active == nil {
		return nil
	}
	return &ServiceWorkerClient{o: s, v: reg.active, id: newUUID()}
}

// Fetch has the worker answer req, as its fetch event does, waiting for
// it: what it responded with and true, or false if it left req to the
// network. A request whose Mode is "navigate" is the window's document's.
func (c *ServiceWorkerClient) Fetch(req *Request) (*Response, bool, error) {
	type answer struct {
		resp     *Response
		err      error
		fallback bool
	}
	ch := make(chan answer, 1)
	client, resulting := c.id, ""
	if req.Mode == "navigate" {
		client, resulting = "", c.id
	}
	c.o.mu.Lock()
	if c.v.state == "redundant" {
		c.o.mu.Unlock()
		return nil, false, nil
	}
	c.o.run(c.v, func(rt *Runtime) {
		rt.swFetchEvent(req, client, resulting, func(resp *Response, err error, fallback bool) { ch <- answer{resp, err, fallback} })
	})
	c.o.mu.Unlock()
	a := <-ch
	return a.resp, !a.fallback, a.err
}

// swClients is the clients of the service worker's origin, those its
// registration controls unless all, of type typ.
func (r *Runtime) swClients(all bool, typ string) []any {
	o, v := r.sw.origin, r.sw.version
	o.mu.Lock()
	defer o.mu.Unlock()
	out := []any{}
	if typ != "window" && typ != "all" {
		return out
	}
	for _, c := range o.clients {
		if all || c.ctl != nil && c.ctl.reg == v.reg {
			out = append(out, []any{c.id, c.url, "window", c.frameType})
		}
	}
	return out
}

func (o *swOrigin) client(id string) *swClient {
	i := slices.IndexFunc(o.clients, func(c *swClient) bool { return c.id == id })
	if i < 0 {
		return nil
	}
	return o.clients[i]
}

// swPost sends v, with the ArrayBuffers of buffers moved and the ends of
// the channels move gives, to the scripts of runtime to, for deliver to
// give them with the ports made there for those ends.
func (r *Runtime) swPost(to *Runtime, v, buffers, move wjs.Value, deliver func(to *Runtime, data, ports wjs.Value)) error {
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
	ids, setup, retarget := r.moveAcross(to, ports)
	to.toMail(func() {
		for _, s := range setup {
			to.bridgeEnd(s.end, s.other.rt, s.other.end)
		}
		ends := make([]any, len(ids))
		for i, id := range ids {
			ends[i] = []int{id, 0}
		}
		ports := to.call(to.cloning.arrive, to.val(ends))
		bufs := make([]wjs.Value, len(moved))
		for i, b := range moved {
			bufs[i], _ = to.vm.NewArrayBuffer(b)
		}
		v, err := to.deserialize(data, bufs, ports)
		if err != nil {
			to.report(err)
			return
		}
		deliver(to, v, ports)
	})
	retarget()
	return nil
}

// newUUID is a random version 4 UUID, as a client's id.
func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// swHost adds to web.js's host what service workers and their clients
// call.
func (r *Runtime) swHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) int {
		f, _ := c.Argument(i).ToNumber()
		return int(f)
	}
	// swListen(notify) gives notify what changes of the origin's
	// registrations, and is the window's client id and its controller, or
	// in a service worker its registration and its own worker's id; null
	// where there are none.
	set("swListen", func(c wjs.FunctionCall) (wjs.Value, error) {
		s := r.sw
		if s == nil {
			return r.val(nil), nil
		}
		s.notify = c.Argument(0).Keep()
		o := s.origin
		o.mu.Lock()
		defer o.mu.Unlock()
		if !slices.Contains(o.containers, r) {
			o.containers = append(o.containers, r)
		}
		if v := s.version; v != nil {
			return r.val([]any{"service", v.reg.info(), v.info()}), nil
		}
		return r.val([]any{"window", s.client.id, s.ctl.info()}), nil
	})
	set("swRegister", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.swRegister(num(c, 0), c.Argument(1).String(), c.Argument(2).String(), c.Argument(3).ToBoolean(), c.Argument(4).String(), nil)
		return undef, nil
	})
	// swUpdate(pid, rid) fetches registration rid's script again,
	// installing it if it changed.
	set("swUpdate", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := r.sw.origin
		o.mu.Lock()
		reg := o.reg(num(c, 1))
		var newest *swVersion
		if reg != nil {
			newest = cmp.Or(reg.installing, reg.waiting, reg.active)
		}
		o.mu.Unlock()
		if newest == nil || reg.gone {
			r.swNotify("settle", num(c, 0), false, []string{"InvalidStateError", "Failed to update a ServiceWorker: The registration is not active."})
			return undef, nil
		}
		r.swRegister(num(c, 0), newest.script, reg.scope, newest.module, reg.updateViaCache, reg)
		return undef, nil
	})
	// swRegistrations is the origin's registrations, or the one whose
	// scope argument 0 is in, if given.
	set("swRegistrations", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := r.sw.origin
		o.mu.Lock()
		defer o.mu.Unlock()
		out := []any{}
		if u := c.Argument(0); !u.IsUndefined() {
			if reg := o.match(u.String()); reg != nil {
				out = append(out, reg.info())
			}
			return r.val(out), nil
		}
		for _, reg := range o.regs {
			if !reg.gone {
				out = append(out, reg.info())
			}
		}
		return r.val(out), nil
	})
	set("swUnregister", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := r.sw.origin
		o.mu.Lock()
		defer o.mu.Unlock()
		reg := o.reg(num(c, 0))
		if reg == nil || reg.gone {
			return r.val(false), nil
		}
		reg.gone = true
		for _, f := range o.dropNotes(reg) {
			f()
		}
		if o.controls(reg) {
			o.tell(reg)
		} else {
			o.clear(reg)
		}
		return r.val(true), nil
	})
	// swPostWorker(id, message, buffers, move) sends message to the
	// service worker id, as its client.
	set("swPostWorker", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := r.sw.origin
		o.mu.Lock()
		var v *swVersion
		for _, reg := range o.regs {
			for _, x := range []*swVersion{reg.installing, reg.waiting, reg.active} {
				if x != nil && x.id == num(c, 0) {
					v = x
				}
			}
		}
		if v == nil || v.state == "redundant" {
			o.mu.Unlock()
			return undef, nil
		}
		o.run(v, func(*Runtime) {})
		to := v.rt
		o.mu.Unlock()
		var from []any
		if cl := r.sw.client; cl != nil {
			from = []any{cl.id, cl.url, "window", cl.frameType}
		}
		origin := r.origin()
		return undef, r.swPost(to, c.Argument(1), c.Argument(2), c.Argument(3), func(to *Runtime, data, ports wjs.Value) {
			to.call(to.sw.notify, to.val("message"), data, to.val(origin), to.val(from), ports)
		})
	})
	// swDone(id, ok) settles the lifecycle event id.
	set("swDone", func(c wjs.FunctionCall) (wjs.Value, error) {
		s := r.sw
		if f := s.waits[num(c, 0)]; f != nil {
			delete(s.waits, num(c, 0))
			f(c.Argument(1).ToBoolean())
		}
		return undef, nil
	})
	// swRespond(id, kind, status, statusText, headers, body) answers the
	// fetch event id: kind "response" with a response, "fallback" to leave
	// it to the network, or "error" for a network error.
	set("swRespond", func(c wjs.FunctionCall) (wjs.Value, error) {
		s := r.sw
		id := num(c, 0)
		f := s.answers[id]
		if f == nil {
			return undef, nil
		}
		delete(s.answers, id)
		switch c.Argument(1).String() {
		case "fallback":
			f(nil, nil, true)
		case "error":
			f(nil, fmt.Errorf("the service worker responded with an error"), false)
		default:
			var pairs [][2]string
			r.vm.ExportTo(c.Argument(4), &pairs)
			h := http.Header{}
			for _, p := range pairs {
				h.Add(p[0], p[1])
			}
			var body []byte
			if b := c.Argument(5); b.IsObject() {
				bs, _ := r.vm.Bytes(b)
				body = slices.Clone(bs)
			}
			f(&Response{Status: num(c, 2), StatusText: c.Argument(3).String(), exactText: true, Header: h, Body: body}, nil, false)
		}
		return undef, nil
	})
	set("swSkipWaiting", func(wjs.FunctionCall) (wjs.Value, error) {
		o, v := r.sw.origin, r.sw.version
		o.mu.Lock()
		defer o.mu.Unlock()
		v.skip = true
		if v.reg.waiting == v {
			o.tryActivate(v.reg)
		}
		return undef, nil
	})
	// swClaim has the service worker, active, control the clients in its
	// scope, and is whether it could.
	set("swClaim", func(wjs.FunctionCall) (wjs.Value, error) {
		o, v := r.sw.origin, r.sw.version
		o.mu.Lock()
		defer o.mu.Unlock()
		if v.reg.active != v {
			return r.val(false), nil
		}
		for _, c := range o.clients {
			if c.ctl != v && o.match(c.url) == v.reg {
				o.control(c, v)
			}
		}
		return r.val(true), nil
	})
	// swOpenWindow(pid, url) opens a window at url, as
	// ServiceWorkerClients::openWindow does, settling pid with the client
	// its document is once it committed, null if of another origin.
	set("swOpenWindow", func(c wjs.FunctionCall) (wjs.Value, error) {
		pid, u := num(c, 0), c.Argument(1).String()
		failed := []string{"TypeError", "Failed to execute 'openWindow' on 'Clients': Something went wrong while trying to open the window."}
		if r.opt.OpenWindow == nil {
			r.swNotify("settle", pid, false, failed)
			return undef, nil
		}
		o := r.sw.origin
		o.mu.Lock()
		before := slices.Clone(o.clients)
		o.mu.Unlock()
		r.opt.OpenWindow(u, func(ok bool) {
			if !ok {
				r.swNotify("settle", pid, false, failed)
				return
			}
			o.mu.Lock()
			var info any
			for _, cl := range slices.Backward(o.clients) {
				if !slices.Contains(before, cl) {
					info = []any{cl.id, cl.url, "window", cl.frameType, true}
					break
				}
			}
			o.mu.Unlock()
			r.swNotify("settle", pid, true, info)
		})
		return undef, nil
	})
	// swFocus(pid, id) gives client id the user's activation, as
	// ServiceWorkerWindowClient::focus focuses its tab, settling pid with
	// it.
	set("swFocus", func(c wjs.FunctionCall) (wjs.Value, error) {
		pid := num(c, 0)
		o := r.sw.origin
		o.mu.Lock()
		cl := o.client(c.Argument(1).String())
		o.mu.Unlock()
		if cl == nil {
			r.swNotify("settle", pid, false, []string{"TypeError", "Failed to execute 'focus' on 'WindowClient': The client was not found."})
			return undef, nil
		}
		rt := cl.rt
		rt.toMail(func() {
			if !rt.closed.Load() {
				rt.page.Activate()
			}
			r.swNotify("settle", pid, true, []any{cl.id, cl.url, "window", cl.frameType, true})
		})
		return undef, nil
	})
	set("swClients", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(r.swClients(c.Argument(0).ToBoolean(), c.Argument(1).String())), nil
	})
	// swPostClient(id, message, buffers, move) sends message to the client
	// id, from the service worker.
	set("swPostClient", func(c wjs.FunctionCall) (wjs.Value, error) {
		o, v := r.sw.origin, r.sw.version
		o.mu.Lock()
		cl := o.client(c.Argument(0).String())
		o.mu.Unlock()
		if cl == nil {
			return undef, nil
		}
		info, origin := v.info(), r.origin()
		return undef, r.swPost(cl.rt, c.Argument(1), c.Argument(2), c.Argument(3), func(to *Runtime, data, ports wjs.Value) {
			if to.sw != nil && to.sw.notify.IsObject() {
				to.call(to.sw.notify, to.val("message"), data, to.val(origin), to.val(info), ports)
			}
		})
	})
}
