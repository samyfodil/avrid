package js

import (
	"errors"
	"strings"
	"testing"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/pagemem"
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

// panicky is an interceptor whose read of "oom" panics as page code does
// when page memory is full, whose read of "thrown" panics with an
// exception, and whose read of "fault" faults.
type panicky struct{ r *Runtime }

func (p panicky) Get(_, key wjs.Value) (wjs.Value, bool, error) {
	switch key.String() {
	case "oom":
		panic(pagemem.ErrOutOfMemory)
	case "thrown":
		panic(p.r.vm.Throw(p.r.val("thrown")))
	case "fault":
		var m map[string]int
		m["x"]++
	}
	return wjs.Value{}, false, nil
}
func (panicky) Set(_, _, _ wjs.Value, _, _ bool) (bool, error)        { return false, nil }
func (panicky) Query(_, _ wjs.Value) (wjs.PropertyFlags, bool, error) { return 0, false, nil }
func (panicky) Delete(_, _ wjs.Value) (bool, bool, error)             { return false, false, nil }
func (panicky) Define(_, _, _ wjs.Value) (bool, error)                { return false, nil }
func (panicky) Descriptor(_, _ wjs.Value) (wjs.Value, bool, error)    { return wjs.Value{}, false, nil }
func (panicky) Keys(wjs.Value) ([]wjs.Value, error)                   { return nil, nil }

// TestInterceptorPanic checks an interceptor that panics ends the script as
// a host function's panic does, throws an exception it panicked with, and
// fails the runtime for a fault, without unwinding the engine's frames:
// a panic through them, recovered at a host function's boundary, left the
// engine collecting inside builtins whose Go locals hold the only
// reference to what they work on, as a sort's elements in a replace
// callback.
func TestInterceptorPanic(t *testing.T) {
	r, err := Open([]byte(`<!doctype html>`), page.Options{Width: 100, Height: 100}, Options{Error: func(error) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	g, err := r.vm.GlobalObject()
	if err != nil {
		t.Fatal(err)
	}
	o, err := r.vm.NewInterceptedObject(r.hold(nil, panicky{r}), nil, wjs.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Set("o", o); err != nil {
		t.Fatal(err)
	}
	for name, fn := range map[string]func(wjs.FunctionCall) (wjs.Value, error){
		"outer": func(c wjs.FunctionCall) (wjs.Value, error) { return c.Argument(0).Call(wjs.Value{}) },
		"tick":  func(wjs.FunctionCall) (wjs.Value, error) { return wjs.Value{}, nil },
		"oom":   func(wjs.FunctionCall) (wjs.Value, error) { panic(pagemem.ErrOutOfMemory) },
	} {
		f, err := r.vm.NewLentFunction(name, r.lend(name, fn))
		if err != nil {
			t.Fatal(err)
		}
		if err := g.Set(name, f); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Run("setup", `
var junk = [];
function work() {
	let bad = '';
	'a'.replace(/a/, () => {
		const arr = [];
		for (let i = 0; i < 300; i++) arr.push({ v: i, tag: 'item' });
		let first = true;
		arr.sort((a, b) => {
			if (first) { first = false; arr.length = 0; }
			for (let j = 0; j < 40; j++) junk.push({ j, s: 'x' + j, a: [j, j + 1] });
			if (junk.length > 20000) junk = [];
			tick();
			return a.v - b.v;
		});
		for (let i = 0; i < 300; i++) {
			const o = arr[i];
			if (!o || o.v !== i || o.tag !== 'item') { bad = 'arr[' + i + '] is ' + JSON.stringify(o); break; }
		}
		return '';
	});
	if (bad) throw new Error('sort lost its elements: ' + bad);
}`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run("oom", "outer(() => (function () { return o.oom; }).call(null))"); err == nil || !strings.Contains(err.Error(), pagemem.ErrOutOfMemory.Error()) {
		t.Fatalf("an interceptor's error panic under a host function gave %v", err)
	}
	if err := r.Failed(); err != nil {
		t.Fatalf("an interceptor's error panic failed the runtime: %v", err)
	}
	n := r.collections
	for i := range 100 {
		if _, err := r.Run("work", "work()"); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
	}
	if r.collections == n {
		t.Error("the engine stopped collecting")
	}
	for _, src := range []string{"o.oom", "oom()"} {
		if v, err := r.Run("uncaught", "try { "+src+"; 'returned' } catch (e) { 'caught' }"); err == nil || !strings.Contains(err.Error(), pagemem.ErrOutOfMemory.Error()) {
			t.Fatalf("%s's error panic gave %v, %v, not the script's end", src, v, err)
		}
	}
	if v, err := r.Run("thrown", "try { o.thrown; 'returned' } catch (e) { e }"); err != nil || v.String() != "thrown" {
		t.Fatalf("an interceptor's exception panic threw %v, %v", v, err)
	}
	if err := r.Failed(); err != nil {
		t.Fatalf("an error panic failed the runtime: %v", err)
	}
	if _, err := r.Run("fault", "o.fault"); err == nil {
		t.Error("an interceptor's fault was no error")
	}
	if err := r.Failed(); err == nil || !strings.Contains(err.Error(), "assignment to entry in nil map") {
		t.Errorf("an interceptor's fault failed the runtime with %v", err)
	}
}
