package js

import (
	"errors"
	"slices"

	wjs "github.com/samyfodil/warp/js"
)

// in runs f with the runtime's realm entered, in a VM that hosts other
// windows' realms.
func (r *Runtime) in(f func() error) error {
	if len(r.vmRuntime().guests) == 0 {
		return f()
	}
	return r.vm.InContext(r.realm, f)
}

// vmRuntime is the runtime whose VM r runs in: r, or the one it is a
// guest of.
func (r *Runtime) vmRuntime() *Runtime {
	if r.guestOf != nil {
		return r.guestOf
	}
	return r
}

// running is the window whose realm is running in r's VM: r, or one of
// its guests.
func (r *Runtime) running() *Runtime {
	if len(r.guests) == 0 {
		return r
	}
	g, err := r.vm.GlobalObject()
	if err != nil {
		return r
	}
	for _, x := range r.guests {
		if x.realm.StrictEquals(g) {
			return x
		}
	}
	return r
}

// dropGuest forgets guest x, which has closed.
func (r *Runtime) dropGuest(x *Runtime) {
	r.guests = slices.DeleteFunc(r.guests, func(y *Runtime) bool { return y == x })
}

// guestContext is a new context in r's VM for a frame's window to run in.
func (r *Runtime) guestContext() (wjs.Value, error) {
	g, err := r.vm.NewContext(nil)
	if err != nil {
		return wjs.Value{}, err
	}
	return g.Keep(), nil
}

// outside reports whether r's VM is running another window's realm than
// r's, which r's methods enter before they run.
func (r *Runtime) outside() bool {
	if len(r.vmRuntime().guests) == 0 {
		return false
	}
	g, err := r.vm.GlobalObject()
	return err == nil && !g.StrictEquals(r.realm)
}

// promiseRealm is the window of r's VM whose Promise.prototype p inherits
// from, or else def.
func (r *Runtime) promiseRealm(p wjs.Value, def *Runtime) *Runtime {
	ws := append([]*Runtime{r}, r.guests...)
	for range 8 {
		var err error
		if p, err = p.Prototype(); err != nil || !p.IsObject() {
			break
		}
		for _, w := range ws {
			if p.StrictEquals(w.promiseProto) {
				return w
			}
		}
	}
	return def
}

// errWindowGone is what a script calling into a closed window's runtime
// throws.
var errWindowGone = errors.New("the window's document is gone")

// forgetGuest takes guest x's global object out of the windows the VM's
// realms find each other by, unless a window that has since loaded in its
// frame has taken its place there, and its page's wrap out of theirs.
func (r *Runtime) forgetGuest(x *Runtime) {
	if m, err := r.shared.Get("vmWraps"); err == nil && m.IsObject() {
		if del, err := m.Get("delete"); err == nil {
			del.Call(m, r.val(x.docHandle))
		}
	}
	m, err := r.shared.Get("sameVM")
	if err != nil || !m.IsObject() {
		return
	}
	id := r.val(x.win)
	get, err := m.Get("get")
	if err != nil {
		return
	}
	if cur, err := get.Call(m, id); err == nil && cur.StrictEquals(x.realm) {
		if del, err := m.Get("delete"); err == nil {
			del.Call(m, id)
		}
	}
}
