package js

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// A Thrown is what a script that automates a page threw.
type Thrown struct {
	Message, Stack string
}

func (t *Thrown) Error() string { return t.Message }

// funcLike is the start of a function declaration, which Evaluate takes as
// the function's expression, as Playwright's evaluate does.
var funcLike = regexp.MustCompile(`^(async)?\s*function(\s|\()`)

// Evaluate runs src for a program that automates the page: a function,
// which it calls with the value arg, JSON, gives, or else a script, whose
// value it takes, as Playwright's evaluate takes them, bounded by ctx as
// it runs. What that comes to once it settles, if a promise, done gets as
// JSON, nil for undefined, or what it threw as a *Thrown; done is called
// once, on the page's goroutine, now or as the page runs on.
func (r *Runtime) Evaluate(ctx context.Context, src string, arg []byte, done func(result []byte, err error)) {
	if r.outside() {
		r.in(func() error {
			r.Evaluate(ctx, src, arg, done)
			return nil
		})
		return
	}
	r.evaluate(ctx, page.Node{}, src, nil, false, false, arg, done)
}

// EvaluateIn is Evaluate in the window whose document is doc: r's own,
// or that of one of its about:blank frames.
func (r *Runtime) EvaluateIn(ctx context.Context, doc page.Node, src string, arg []byte, done func(result []byte, err error)) {
	if r.outside() {
		r.in(func() error {
			r.EvaluateIn(ctx, doc, src, arg, done)
			return nil
		})
		return
	}
	r.evaluate(ctx, doc, src, nil, false, false, arg, done)
}

// EvaluateOn is Evaluate of a function that takes elements first: the
// one of nodes, or with all, an array of them, then the value of arg. It
// runs in the window whose document holds the first.
func (r *Runtime) EvaluateOn(ctx context.Context, src string, nodes []page.Node, all bool, arg []byte, done func(result []byte, err error)) {
	if r.outside() {
		r.in(func() error {
			r.EvaluateOn(ctx, src, nodes, all, arg, done)
			return nil
		})
		return
	}
	var in page.Node
	if len(nodes) > 0 {
		in = nodes[0]
	}
	r.evaluate(ctx, in, src, nodes, all, false, arg, done)
}

// Poll is EvaluateIn of src at each animation frame until what it gives
// is truthy, then settled as Evaluate settles it: a function called with
// the value of arg, or a script evaluated anew each time.
func (r *Runtime) Poll(ctx context.Context, doc page.Node, src string, arg []byte, done func(result []byte, err error)) {
	if r.outside() {
		r.in(func() error {
			r.Poll(ctx, doc, src, arg, done)
			return nil
		})
		return
	}
	r.evaluate(ctx, doc, src, nil, false, true, arg, done)
}

// evaluate runs src in the window whose document holds in, the page's if
// in is zero.
func (r *Runtime) evaluate(ctx context.Context, in page.Node, src string, nodes []page.Node, all, poll bool, arg []byte, done func(result []byte, err error)) {
	// The script runs with a user gesture, as under Playwright, which its
	// window and those it is in take, as in Chrome.
	for w := r; w != nil; w = w.parent {
		w.page.Activate()
	}
	src = strings.TrimSpace(src)
	if funcLike.MatchString(src) {
		src = "(" + src + ")"
	}
	var b *blankWin
	if !in.IsZero() {
		b = r.blankIn(in)
	}
	r.evalSeq++
	id := r.evalSeq
	if r.evals == nil {
		r.evals = map[int]func([]byte, error){}
	}
	r.evals[id] = done
	r.taskBegins()
	defer r.taskEnds()
	err := r.vm.RunContext(ctx, func() error {
		var v wjs.Value
		var err error
		automate := r.automate
		if b != nil {
			v, err = r.vm.RunScriptInContext(b.g, "avrid:evaluate", src, wjs.Value{})
			automate = b.automate
		} else {
			v, err = r.vm.RunScript("avrid:evaluate", src)
		}
		if err != nil {
			return err
		}
		a := wjs.Value{}
		if arg != nil {
			a = r.val(string(arg))
		}
		mode, els := 0, wjs.Value{}
		if poll {
			mode, els = 3, r.val(src)
		} else if all || len(nodes) > 0 {
			vs := make([]wjs.Value, len(nodes))
			for i, n := range nodes {
				if vs[i], err = r.Value(n); err != nil {
					return err
				}
			}
			if mode = 1; all {
				mode = 2
				if els, err = r.vm.NewArray(vs...); err != nil {
					return err
				}
			} else {
				els = vs[0]
			}
		}
		_, err = automate.Call(wjs.Value{}, v, a, r.val(id), r.val(mode), els)
		return err
	})
	if err != nil {
		var e *wjs.Exception
		if errors.As(err, &e) && !errors.Is(err, wjs.ErrInterrupted) {
			err = &Thrown{Message: e.Message(), Stack: e.Stack()}
		}
		r.automated(id, nil, err)
	}
}

// automated gives the id'th evaluation's result or error to its caller,
// once.
func (r *Runtime) automated(id int, result []byte, err error) {
	if done, ok := r.evals[id]; ok {
		delete(r.evals, id)
		done(result, err)
	}
}
