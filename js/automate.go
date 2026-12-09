package js

import (
	"context"
	"errors"
	"regexp"
	"strings"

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
		_, err = r.automate.Call(wjs.Value{}, v, a, r.val(id))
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
