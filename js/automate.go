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
	r.EvaluateOn(ctx, src, nil, false, arg, done)
}

// EvaluateOn is Evaluate of a function that takes elements first: the
// one of nodes, or with all, an array of them, then the value of arg.
func (r *Runtime) EvaluateOn(ctx context.Context, src string, nodes []page.Node, all bool, arg []byte, done func(result []byte, err error)) {
	r.evaluate(ctx, src, nodes, all, false, arg, done)
}

// Poll is Evaluate of src at each animation frame until what it gives is
// truthy, then settled as Evaluate settles it: a function called with
// the value of arg, or a script evaluated anew each time.
func (r *Runtime) Poll(ctx context.Context, src string, arg []byte, done func(result []byte, err error)) {
	r.evaluate(ctx, src, nil, false, true, arg, done)
}

func (r *Runtime) evaluate(ctx context.Context, src string, nodes []page.Node, all, poll bool, arg []byte, done func(result []byte, err error)) {
	src = strings.TrimSpace(src)
	if funcLike.MatchString(src) {
		src = "(" + src + ")"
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
		v, err := r.vm.RunScript("avrid:evaluate", src)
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
		_, err = r.automate.Call(wjs.Value{}, v, a, r.val(id), r.val(mode), els)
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
