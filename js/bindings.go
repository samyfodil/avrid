package js

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// A Binding is a Go function a page's scripts call by name on their
// window, as Options.Bindings has it, on a goroutine of its own. The call returns a
// promise, which what the Binding returns, as encoding/json encodes it,
// fulfills, and its error rejects with an Error of its message. One that
// panics rejects it with what it panicked with, and the panic, with its
// stack, is reported as the page's uncaught errors are. ctx is done once
// the window is closed.
type Binding func(ctx context.Context, c BindingCall) (any, error)

// A BindingCall is a call of a Binding: the URL and origin of the window
// whose script made it, and its arguments, each as JSON.stringify gives
// it.
type BindingCall struct {
	URL, Origin string
	Args        []json.RawMessage
}

// bindings is the context of a window's calls of its bindings.
type bindings struct {
	ctx  context.Context
	stop context.CancelFunc
}

// bindGo puts Options.Bindings on the window.
func (r *Runtime) bindGo() {
	if len(r.opt.Bindings) == 0 {
		return
	}
	names := slices.Sorted(maps.Keys(r.opt.Bindings))
	vs := make([]wjs.Value, len(names))
	for i, n := range names {
		vs[i] = r.val(n)
	}
	a, err := r.vm.NewArray(vs...)
	if err != nil {
		panic(err)
	}
	r.call(r.bind, a)
}

// binding is the host function a binding's call on the window calls, with
// its name, its arguments as JSON and the function that settles it, which
// it calls with whether it fulfills and with what, as JSON, or the
// message it rejects with.
func (r *Runtime) binding(c wjs.FunctionCall) (wjs.Value, error) {
	name, args, done := c.Argument(0).String(), c.Argument(1).String(), c.Argument(2).Keep()
	fn := r.opt.Bindings[name]
	if fn == nil {
		return wjs.Value{}, fmt.Errorf("no binding %s", name)
	}
	in := BindingCall{URL: r.page.URL(), Origin: r.origin()}
	if err := json.Unmarshal([]byte(args), &in.Args); err != nil {
		return wjs.Value{}, err
	}
	if r.bindings == nil {
		ctx, stop := context.WithCancel(context.Background())
		r.bindings = &bindings{ctx, stop}
	}
	ctx := r.bindings.ctx
	go func() {
		var out []byte
		err := panics.Try(func() error {
			v, err := fn(ctx, in)
			if err == nil {
				out, err = json.Marshal(v)
			}
			return err
		})
		r.toMail(func() {
			if p, ok := errors.AsType[*panics.Error](err); ok {
				r.report(fmt.Errorf("js: binding %s panicked: %w", name, err))
				r.call(done, r.val(false), r.val(fmt.Sprint(p.Value)))
				return
			}
			if err != nil {
				r.call(done, r.val(false), r.val(err.Error()))
				return
			}
			r.call(done, r.val(true), r.val(string(out)))
		})
	}()
	return wjs.Value{}, nil
}

// bindingsClose ends the context of the window's calls of its bindings.
func (r *Runtime) bindingsClose() {
	if r.bindings != nil {
		r.bindings.stop()
	}
}
