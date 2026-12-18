package js

import (
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestSharedWorkerAcrossPages checks that pages given the same Origins
// connect to one shared worker, which runs on once the page that
// started it closes.
func TestSharedWorkerAcrossPages(t *testing.T) {
	origins := NewOrigins()
	open := func(who string) (*Runtime, *logger) {
		l := &logger{t: t}
		opt := l.opt()
		opt.Origins = origins
		opt.Fetch = func(req *Request) (*Response, error) {
			return &Response{Body: []byte(`let n = 0;
onconnect = e => {
	const k = ++n;
	e.ports[0].onmessage = m => e.ports[0].postMessage(k + ' ' + m.data);
};`)}, nil
		}
		r, err := Open([]byte(`<script>
const s = new SharedWorker('w.js', 'w');
s.port.onmessage = e => console.log(e.data);
s.port.postMessage('hi `+who+`');
</script>`), page.Options{Width: 100, Height: 100, BaseURL: "https://e.test/" + who + ".html"}, opt)
		if err != nil {
			t.Fatal(err)
		}
		booted(t, r)
		return r, l
	}
	run := func(rs ...*Runtime) {
		for range 30 {
			for _, r := range rs {
				r.Advance(time.Millisecond)
			}
			time.Sleep(time.Millisecond)
		}
	}
	a, la := open("a")
	b, lb := open("b")
	defer b.Close()
	run(a, b)
	if got, want := strings.Join(la.out, "|"), "log: 1 hi a"; got != want {
		t.Errorf("first page: %q, want %q", got, want)
	}
	if got, want := strings.Join(lb.out, "|"), "log: 2 hi b"; got != want {
		t.Errorf("second page: %q, want %q", got, want)
	}
	a.Close()
	if _, err := b.Run("again", "s.port.postMessage('again')"); err != nil {
		t.Fatal(err)
	}
	c, lc := open("c")
	defer c.Close()
	run(b, c)
	if got, want := strings.Join(lb.out, "|"), "log: 2 hi b|log: 2 again"; got != want {
		t.Errorf("second page after the first closed: %q, want %q", got, want)
	}
	if got, want := strings.Join(lc.out, "|"), "log: 3 hi c"; got != want {
		t.Errorf("third page: %q, want %q", got, want)
	}
}
