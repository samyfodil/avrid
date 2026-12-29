package js

import (
	"weak"

	wjs "github.com/samyfodil/warp/js"
)

// A lent is what the engine keeps of a window's Go for as long as what it
// was given lives: a host function's body (fn), an interceptor (ic). It
// reaches the window through the lent, which lets go of it once the window
// closes. Else the values the window keeps, which pin what its realm
// holds, would keep its realm from being collected, and so the functions
// and objects that keep the lent.
type lent struct {
	r  *Runtime
	fn func(wjs.FunctionCall) (wjs.Value, error)
	ic wjs.Interceptor
}

func (l *lent) drop() { l.r, l.fn, l.ic = nil, nil, nil }

// lents are the lents of a window, weakly: one the engine let go of, with
// what it was given, goes, and the window drops the others as it closes.
type lents struct {
	ls   []weak.Pointer[lent]
	live int
}

func (s *lents) add(l *lent) {
	if len(s.ls) >= 2*s.live+64 {
		ls := s.ls[:0]
		for _, w := range s.ls {
			if w.Value() != nil {
				ls = append(ls, w)
			}
		}
		clear(s.ls[len(ls):])
		s.ls, s.live = ls, len(ls)
	}
	s.ls = append(s.ls, weak.Make(l))
}

func (s *lents) drop() {
	for _, w := range s.ls {
		if l := w.Value(); l != nil {
			l.drop()
		}
	}
	s.ls, s.live = nil, 0
}

// held is a lent of fn or ic for window b, an about:blank one, which
// drops it as it is dropped, or r's own if b is nil.
func (r *Runtime) held(b *blankWin, fn func(wjs.FunctionCall) (wjs.Value, error), ic wjs.Interceptor) *lent {
	l := &lent{r: r, fn: fn, ic: ic}
	if b != nil {
		b.held.add(l)
	} else if r.vmOutlives() {
		r.lents.add(l)
	}
	return l
}

// hold is ic, held for window b as held has it. Every interceptor the
// engine is given is one, which recovers what ic panics with (caught).
func (r *Runtime) hold(b *blankWin, ic wjs.Interceptor) wjs.Interceptor {
	return heldInterceptor{r.held(b, nil, ic)}
}

// vmOutlives reports whether r's VM can outlive r's window: it can if the
// window is a guest in another's VM. A window whose VM is its own closes
// the VM as it closes, which lets go of all the engine was given, so
// nothing of it need be held.
func (r *Runtime) vmOutlives() bool { return r.guestOf != nil }

// heldInterceptor is an interceptor that intercepts nothing once its
// window closed.
type heldInterceptor struct{ l *lent }

func (h heldInterceptor) Get(g, key wjs.Value) (v wjs.Value, hit bool, err error) {
	r, ic := h.l.r, h.l.ic
	if ic == nil {
		return wjs.Value{}, false, nil
	}
	returned := false
	defer r.caughtUnless(&returned, "interceptor", &err)
	v, hit, err = ic.Get(g, key)
	returned = true
	return
}

func (h heldInterceptor) Set(g, key, v wjs.Value, contextual, throwOnError bool) (hit bool, err error) {
	r, ic := h.l.r, h.l.ic
	if ic == nil {
		return false, nil
	}
	returned := false
	defer r.caughtUnless(&returned, "interceptor", &err)
	hit, err = ic.Set(g, key, v, contextual, throwOnError)
	returned = true
	return
}

func (h heldInterceptor) Query(g, key wjs.Value) (f wjs.PropertyFlags, hit bool, err error) {
	r, ic := h.l.r, h.l.ic
	if ic == nil {
		return 0, false, nil
	}
	returned := false
	defer r.caughtUnless(&returned, "interceptor", &err)
	f, hit, err = ic.Query(g, key)
	returned = true
	return
}

func (h heldInterceptor) Delete(g, key wjs.Value) (deleted, hit bool, err error) {
	r, ic := h.l.r, h.l.ic
	if ic == nil {
		return false, false, nil
	}
	returned := false
	defer r.caughtUnless(&returned, "interceptor", &err)
	deleted, hit, err = ic.Delete(g, key)
	returned = true
	return
}

func (h heldInterceptor) Define(g, key, desc wjs.Value) (hit bool, err error) {
	r, ic := h.l.r, h.l.ic
	if ic == nil {
		return false, nil
	}
	returned := false
	defer r.caughtUnless(&returned, "interceptor", &err)
	hit, err = ic.Define(g, key, desc)
	returned = true
	return
}

func (h heldInterceptor) Descriptor(g, key wjs.Value) (d wjs.Value, hit bool, err error) {
	r, ic := h.l.r, h.l.ic
	if ic == nil {
		return wjs.Value{}, false, nil
	}
	returned := false
	defer r.caughtUnless(&returned, "interceptor", &err)
	d, hit, err = ic.Descriptor(g, key)
	returned = true
	return
}

func (h heldInterceptor) Keys(g wjs.Value) (keys []wjs.Value, err error) {
	r, ic := h.l.r, h.l.ic
	if ic == nil {
		return nil, nil
	}
	returned := false
	defer r.caughtUnless(&returned, "interceptor", &err)
	keys, err = ic.Keys(g)
	returned = true
	return
}
