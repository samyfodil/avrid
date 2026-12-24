package js

import (
	"errors"
	"strings"
	"testing"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
)

// TestFailed checks a fault in Go code running for the runtime fails it,
// in a host function or a method of the runtime, and a script's exception
// does not.
func TestFailed(t *testing.T) {
	var reported []error
	opt := Options{
		Error: func(err error) { reported = append(reported, err) },
		Navigate: func(string, Handling, string) {
			var m map[string]int
			m["x"]++
		},
	}
	r, err := Open([]byte(`<!doctype html><p>x`), page.Options{Width: 100, Height: 100, BaseURL: "https://x.test/"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Run("t", "throw new Error('x')"); err == nil {
		t.Fatal("a script's exception was no error")
	}
	if err := r.Failed(); err != nil {
		t.Fatalf("a script's exception failed the runtime: %v", err)
	}
	r.Run("n", "location.href = 'https://y.test/'")
	if err := r.Failed(); err == nil || !strings.Contains(err.Error(), "host function navigate panicked: assignment to entry in nil map") {
		t.Fatalf("a host function's fault failed the runtime with %v", err)
	}

	r2, err := Open([]byte(`<!doctype html><p>x`), page.Options{Width: 100, Height: 100}, Options{Error: func(error) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	func() {
		defer r2.guard()
		var m map[string]int
		m["x"]++
	}()
	if err := r2.Failed(); err == nil {
		t.Fatal("a fault in a method of the runtime did not fail it")
	} else if !strings.Contains(err.Error(), "failed_test.go") {
		t.Fatalf("a fault in a method of the runtime failed it with no stack: %v", err)
	}
}

// TestHostPanicFault checks a host function that panics with a value that
// is no error, as page memory's bounds checks do, fails the runtime, and
// one that panics with an error, as it throws, does not.
func TestHostPanicFault(t *testing.T) {
	for _, c := range []struct {
		name  string
		p     any
		fails bool
	}{{"bounds", "pagemem: [1, 2) outside 0 committed bytes", true}, {"thrown", errors.New("thrown"), false}} {
		r, err := Open([]byte(`<!doctype html>`), page.Options{Width: 100, Height: 100}, Options{Error: func(error) {}})
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		f, err := r.vm.NewLentFunction(c.name, r.lend(c.name, func(wjs.FunctionCall) (wjs.Value, error) { panic(c.p) }))
		if err != nil {
			t.Fatal(err)
		}
		g, err := r.vm.GlobalObject()
		if err != nil {
			t.Fatal(err)
		}
		if err := g.Set("f", f); err != nil {
			t.Fatal(err)
		}
		r.Run(c.name, "f()")
		if err := r.Failed(); (err != nil) != c.fails {
			t.Errorf("%s: failed %v, want %v", c.name, err, c.fails)
		}
	}
}
