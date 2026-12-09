package js

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestInterrupt checks Interrupt, from another goroutine, stops a script
// in an endless loop, in the page or in a frame, failing its task alone:
// the page runs its next tasks.
func TestInterrupt(t *testing.T) {
	for _, c := range []struct {
		name, src string
	}{
		{"page", `<body><script>
setTimeout(() => { for (;;) {} }, 10);
setTimeout(() => { console.log('after'); Promise.resolve().then(() => console.log('micro')); }, 20);
</script></body>`},
		{"frame", `<body><iframe src="https://f.test/f.html"></iframe><script>
document.querySelector('iframe').onload = () => setTimeout(() => { console.log('after'); Promise.resolve().then(() => console.log('micro')); }, 50);
</script></body>`},
	} {
		l := &logger{t: t}
		opt := l.opt()
		var errs []error
		opt.Error = func(err error) { errs = append(errs, err) }
		opt.Fetch = func(req *Request) (*Response, error) {
			return &Response{Body: []byte(`<script>setTimeout(() => { for (;;) {} }, 10)</script>`)}, nil
		}
		r, err := Open([]byte(c.src), page.Options{Width: 320, Height: 200, BaseURL: "https://e.test/"}, opt)
		if err != nil {
			t.Fatal(err)
		}
		stop := time.AfterFunc(300*time.Millisecond, r.Interrupt)
		start := time.Now()
		for len(l.out) < 2 && time.Since(start) < 10*time.Second {
			r.Advance(10 * time.Millisecond)
		}
		stop.Stop()
		if d := time.Since(start); d > 10*time.Second {
			t.Fatalf("%s: the endless timer ran %v", c.name, d)
		}
		if len(errs) != 1 || !errors.Is(errs[0], ErrInterrupted) {
			t.Errorf("%s: errors %v, want the endless timer's interruption", c.name, errs)
		}
		if got := strings.Join(l.out, "|"); got != "log: after|log: micro" {
			t.Errorf("%s: after the endless timer: %q", c.name, got)
		}
		r.Close()
	}
}
