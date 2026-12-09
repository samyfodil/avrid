package js

import (
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestStorageEventsShared checks that a page hears of the changes pages
// of its origin that run apart make to localStorage, not those of its own
// or another origin's, nor their changes to sessionStorage, which each
// tab keeps for the documents it shows in turn.
func TestStorageEventsShared(t *testing.T) {
	origins := NewOrigins()
	open := func(url string, tab *Tab, script string) (*Runtime, *logger) {
		l := &logger{t: t}
		opt := l.opt()
		opt.Origins, opt.Tab = origins, tab
		src := `<script>addEventListener('storage', e => console.log([e.key, e.oldValue, e.newValue, e.url, e.storageArea === localStorage].join(' ')));` + script + `</script>`
		r, err := Open([]byte(src), page.Options{Width: 100, Height: 100, BaseURL: url}, opt)
		if err != nil {
			t.Fatal(err)
		}
		return r, l
	}
	advance := func(rs ...*Runtime) {
		for range 3 {
			for _, r := range rs {
				r.Advance(time.Millisecond)
			}
		}
	}
	run := func(r *Runtime, src string) {
		t.Helper()
		if _, err := r.Run("change", src); err != nil {
			t.Fatal(err)
		}
	}
	logs := func(l *logger) string { return strings.Join(l.out, "|") }

	a, la := open("https://x.test/a.html", nil, "")
	b, lb := open("https://x.test/b.html", nil, "")
	c, lc := open("https://y.test/c.html", nil, "")
	defer a.Close()
	defer c.Close()
	run(a, "localStorage.k = 'v'; localStorage.k = 'v'; localStorage.removeItem('k'); sessionStorage.s = '1'")
	advance(a, b, c)
	if got := logs(lb); got != "log: k  v https://x.test/a.html true|log: k v  https://x.test/a.html true" {
		t.Errorf("b heard %q", got)
	}
	if got := logs(la) + logs(lc); got != "" {
		t.Errorf("a and c heard %q", got)
	}
	b.Close()
	run(a, "localStorage.k = 'w'")
	advance(a)

	tab := NewTab()
	d, _ := open("https://x.test/d.html", tab, "sessionStorage.s = 'kept'")
	d.Close()
	e, le := open("https://x.test/e.html", tab, "console.log('e', sessionStorage.s)")
	defer e.Close()
	f, lf := open("https://x.test/f.html", NewTab(), "console.log('f', sessionStorage.s)")
	defer f.Close()
	if got := logs(le) + " " + logs(lf); got != "log: e kept log: f undefined" {
		t.Errorf("sessionStorage of the tab's next document and another tab's: %q", got)
	}
}
