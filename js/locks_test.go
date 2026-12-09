package js

import (
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestWebLocksShared checks that the pages of an origin share its locks,
// as pages that run apart, a lock one lets go of granted to another and
// those of a page that closes let go of, and that a page of another
// origin has its own.
func TestWebLocksShared(t *testing.T) {
	origins := NewOrigins()
	open := func(url, src string) (*Runtime, *logger) {
		l := &logger{t: t}
		opt := l.opt()
		opt.Origins = origins
		r, err := Open([]byte(src), page.Options{Width: 100, Height: 100, BaseURL: url}, opt)
		if err != nil {
			t.Fatal(err)
		}
		return r, l
	}
	advance := func(rs ...*Runtime) {
		for range 5 {
			for _, r := range rs {
				r.Advance(time.Millisecond)
			}
		}
	}
	logs := func(l *logger) string { return strings.Join(l.out, "|") }
	hold := `<script>navigator.locks.request('x', l => new Promise(r => window.free = r)).then(() => console.log('freed'));</script>`
	wait := `<script>navigator.locks.request('x', l => console.log('got ' + l.mode));</script>`
	a, la := open("https://x.test/a.html", hold)
	b, lb := open("https://x.test/b.html", wait)
	c, lc := open("https://y.test/c.html", wait)
	defer a.Close()
	defer b.Close()
	defer c.Close()
	advance(a, b, c)
	if got := logs(lb); got != "" {
		t.Errorf("b got the lock a holds: %q", got)
	}
	if got := logs(lc); got != "log: got exclusive" {
		t.Errorf("another origin: %q", got)
	}
	if _, err := a.Run("free", "free()"); err != nil {
		t.Fatal(err)
	}
	advance(a, b)
	if got := logs(la) + " " + logs(lb); got != "log: freed log: got exclusive" {
		t.Errorf("after a lets go: %q", got)
	}

	d, _ := open("https://x.test/d.html", hold)
	e, le := open("https://x.test/e.html", wait)
	defer e.Close()
	advance(d, e)
	d.Close()
	advance(e)
	if got := logs(le); got != "log: got exclusive" {
		t.Errorf("after the page holding the lock closes: %q", got)
	}
}
