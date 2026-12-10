package browser

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"

	"github.com/samyfodil/avrid/panics"
)

// netKind is what happened to a request.
type netKind uint8

const (
	netRequest netKind = iota
	netResponse
	netFinished
	netFailed
)

// A netEvent is a request sent, answered, finished or failed.
type netEvent struct {
	kind netKind
	req  *Request
	res  *Response
	err  error
}

// watchers are told of a page's events, or a context's pages', as its
// requests, in the order they happen, on a goroutine of their own, so
// that one that takes its time holds up nothing.
type watchers[E any] struct {
	mu    sync.Mutex
	fns   []watcher[E]
	next  int
	queue []E
	busy  bool
	// on, if set, is told when the first watcher comes and the last goes.
	on func(bool) error
	// inline, if set, is told of each event at once, on the goroutine it
	// happens on.
	inline func(E)
}

// setInline has fn told of each event at once, or no one if it is nil.
func (w *watchers[E]) setInline(fn func(E)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.inline = fn
}

type watcher[E any] struct {
	key string
	fn  func(E)
}

// set has fn watch under key, in place of the one that did; nil removes
// it.
func (w *watchers[E]) set(key string, fn func(E)) error {
	w.mu.Lock()
	was := len(w.fns) > 0
	i := slices.IndexFunc(w.fns, func(x watcher[E]) bool { return x.key == key })
	switch {
	case fn == nil && i >= 0:
		w.fns = slices.Delete(w.fns, i, i+1)
	case fn != nil && i >= 0:
		w.fns[i].fn = fn
	case fn != nil:
		w.fns = append(w.fns, watcher[E]{key, fn})
	}
	is, on := len(w.fns) > 0, w.on
	w.mu.Unlock()
	if was != is && on != nil {
		return on(is)
	}
	return nil
}

// waiter has fn watch until the func it gives is called.
func (w *watchers[E]) waiter(fn func(E)) (stop func(), err error) {
	w.mu.Lock()
	w.next++
	key := "wait " + strconv.Itoa(w.next)
	w.mu.Unlock()
	return func() { w.set(key, nil) }, w.set(key, fn)
}

// active reports whether anything watches.
func (w *watchers[E]) active() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.fns) > 0 || w.inline != nil
}

// tell has the watchers told of e.
func (w *watchers[E]) tell(e E) {
	w.mu.Lock()
	inline := w.inline
	if len(w.fns) > 0 {
		w.queue = append(w.queue, e)
		if !w.busy {
			w.busy = true
			panics.Go(w.drain, func(error) {
				w.mu.Lock()
				w.busy = false
				w.mu.Unlock()
			})
		}
	}
	w.mu.Unlock()
	if inline != nil {
		inline(e)
	}
}

func (w *watchers[E]) drain() {
	for {
		w.mu.Lock()
		if len(w.queue) == 0 {
			w.busy = false
			w.mu.Unlock()
			return
		}
		e := w.queue[0]
		var zero E
		w.queue[0] = zero
		w.queue = w.queue[1:]
		fns := slices.Clone(w.fns)
		w.mu.Unlock()
		for _, f := range fns {
			panics.Try(func() error {
				f.fn(e)
				return nil
			})
		}
	}
}

func onRequest(w *watchers[netEvent], kind netKind, key string, fn func(*Request)) error {
	if fn == nil {
		return w.set(key, nil)
	}
	return w.set(key, func(e netEvent) {
		if e.kind == kind {
			fn(e.req)
		}
	})
}

// OnRequest has fn told of each request the page sends, and each redirect
// it follows, as Playwright's request event, in order, on a goroutine of
// the page's network events; nil stops it.
func (p *Page) OnRequest(fn func(*Request)) error {
	return onRequest(&p.net, netRequest, "request", fn)
}

// OnRequestFinished has fn told of each request of the page whose
// response has come in whole, as OnRequest has it.
func (p *Page) OnRequestFinished(fn func(*Request)) error {
	return onRequest(&p.net, netFinished, "finished", fn)
}

// OnResponse has fn told of each response the page gets, a redirect's
// too, as OnRequest has it.
func (p *Page) OnResponse(fn func(*Response)) error { return onResponse(&p.net, fn) }

// OnRequestFailed has fn told of each request of the page that fails, and
// why, as OnRequest has it.
func (p *Page) OnRequestFailed(fn func(*Request, error)) error { return onFailed(&p.net, fn) }

// OnRequest has fn told of each request the context's pages send, as
// Page.OnRequest has it.
func (c *Context) OnRequest(fn func(*Request)) error {
	return onRequest(&c.net, netRequest, "request", fn)
}

// OnRequestFinished is Page.OnRequestFinished for the context's pages.
func (c *Context) OnRequestFinished(fn func(*Request)) error {
	return onRequest(&c.net, netFinished, "finished", fn)
}

// OnResponse is Page.OnResponse for the context's pages.
func (c *Context) OnResponse(fn func(*Response)) error { return onResponse(&c.net, fn) }

// OnRequestFailed is Page.OnRequestFailed for the context's pages.
func (c *Context) OnRequestFailed(fn func(*Request, error)) error { return onFailed(&c.net, fn) }

func onResponse(w *watchers[netEvent], fn func(*Response)) error {
	if fn == nil {
		return w.set("response", nil)
	}
	return w.set("response", func(e netEvent) {
		if e.kind == netResponse {
			fn(e.res)
		}
	})
}

func onFailed(w *watchers[netEvent], fn func(*Request, error)) error {
	if fn == nil {
		return w.set("failed", nil)
	}
	return w.set("failed", func(e netEvent) {
		if e.kind == netFailed {
			fn(e.req, e.err)
		}
	})
}

// ExpectRequest runs do, if not nil, and is the first request the page
// sends from before it runs whose URL matches pattern, as Playwright's
// waitForRequest is; bounded by ctx and the context's ActionTimeout.
func (p *Page) ExpectRequest(ctx context.Context, pattern URLPattern, do func() error) (*Request, error) {
	return expect(ctx, p, "request", pattern, do, func(e netEvent) (*Request, bool) {
		return e.req, e.kind == netRequest && pattern.Match(e.req.URL)
	})
}

// ExpectResponse runs do, if not nil, and is the first response the page
// gets from before it runs whose URL matches pattern, as Playwright's
// waitForResponse is; bounded as ExpectRequest is.
func (p *Page) ExpectResponse(ctx context.Context, pattern URLPattern, do func() error) (*Response, error) {
	return expect(ctx, p, "response", pattern, do, func(e netEvent) (*Response, bool) {
		return e.res, e.kind == netResponse && pattern.Match(e.res.URL)
	})
}

func expect[T any](ctx context.Context, p *Page, what string, pattern URLPattern, do func() error, pick func(netEvent) (T, bool)) (T, error) {
	var none T
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	got := make(chan T, 1)
	stop, err := p.net.waiter(func(e netEvent) {
		if v, ok := pick(e); ok {
			select {
			case got <- v:
			default:
			}
		}
	})
	defer stop()
	if err != nil {
		return none, err
	}
	if do != nil {
		if err := do(); err != nil {
			return none, err
		}
	}
	select {
	case v := <-got:
		return v, nil
	case <-p.dead:
		return none, p.err
	case <-ctx.Done():
		return none, fmt.Errorf("browser: waiting for a %s to %s: %w", what, pattern, ctx.Err())
	}
}

// observe has the page's watchers, and its context's, told of e.
func (p *Page) observe(e netEvent) {
	p.net.tell(e)
	p.c.net.tell(e)
}

// watched reports whether anything watches the page's requests.
func (p *Page) watched() bool { return p.net.active() || p.c.net.active() }
