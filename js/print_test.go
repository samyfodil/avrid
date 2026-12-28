package js

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestPrintChrome checks window.print() against Chrome 143: beforeprint
// at the window and its frames' as print() runs after the load event, or
// once, after pageshow, for the calls made while the document loads; a
// frame's print() reaching that frame alone, and one sandboxed without
// allow-modals doing nothing. Headless Chrome never fires afterprint,
// having printed nothing.
func TestPrintChrome(t *testing.T) {
	chromeDrive(t, "print")
	chromeDrive(t, "printload")
}

// TestPrintHook checks that Options.Print is called as the page prints,
// between beforeprint and afterprint at the window and its frame.
func TestPrintHook(t *testing.T) {
	src, err := os.ReadFile("testdata/print.html")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	opt := l.opt()
	origin := "http://127.0.0.1:48777/"
	opt.Fetch = testdataFetch(origin)
	opt.Print = func() { l.out = append(l.out, "print") }
	r, err := Open(src, page.Options{Width: 800, Height: 600, BaseURL: origin + "print.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	got := slices.DeleteFunc(slices.Clone(l.out), func(s string) bool { return strings.HasPrefix(s, `log: "`) })
	want := []string{"log: beforeprint", "log: frame beforeprint", "print", "log: afterprint", "log: frame afterprint"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
