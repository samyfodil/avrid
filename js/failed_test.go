package js

import (
	"strings"
	"testing"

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
	}
}
