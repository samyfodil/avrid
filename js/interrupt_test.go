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
// the page runs its next tasks. Each loop warns as it starts, and Interrupt
// comes a moment after, however long the frame takes to load.
func TestInterrupt(t *testing.T) {
	for _, c := range []struct {
		name, src string
	}{
		{"page", `<body><script>
setTimeout(() => { console.warn('loop'); for (;;) {} }, 10);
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
			return &Response{Body: []byte(`<script>setTimeout(() => { console.warn('loop'); for (;;) {} }, 10)</script>`)}, nil
		}
		var r *Runtime
		var stop *time.Timer
		logged := opt.Console
		opt.Console = func(level, msg string) {
			if level == "warn" && msg == "loop" {
				stop = time.AfterFunc(20*time.Millisecond, r.Interrupt)
				return
			}
			logged(level, msg)
		}
		r, err := Open([]byte(c.src), page.Options{Width: 320, Height: 200, BaseURL: "https://e.test/"}, opt)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		for len(l.out) < 2 && time.Since(start) < 10*time.Second {
			r.Advance(10 * time.Millisecond)
		}
		if stop == nil {
			t.Fatalf("%s: the endless timer did not start", c.name)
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

// TestRequestInterrupt checks that a function RequestInterrupt gives, from
// any goroutine, runs at the next safe point of the script running, which
// goes on unless it stops it, its task failing alone; and that with no
// script running RunInterrupts runs it.
func TestRequestInterrupt(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	var errs []error
	opt.Error = func(err error) { errs = append(errs, err) }
	var r *Runtime
	ran := 0
	logged := opt.Console
	opt.Console = func(level, msg string) {
		switch msg {
		case "busy":
			r.RequestInterrupt(func(func()) { ran++ })
		case "loop":
			go r.RequestInterrupt(func(stop func()) { stop() })
		default:
			logged(level, msg)
		}
	}
	r, err := Open([]byte(`<body><script>
setTimeout(() => { console.warn('busy'); for (let i = 0; i < 1e6; i++) {} console.log('done'); }, 10);
setTimeout(() => { console.warn('loop'); for (;;) {} }, 20);
setTimeout(() => console.log('after'), 30);
</script></body>`), page.Options{Width: 320, Height: 200, BaseURL: "https://e.test/"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for start := time.Now(); len(l.out) < 2 && time.Since(start) < 10*time.Second; {
		r.Advance(10 * time.Millisecond)
	}
	if got := strings.Join(l.out, "|"); got != "log: done|log: after" {
		t.Errorf("logged %q", got)
	}
	if ran != 1 {
		t.Errorf("the busy loop's function ran %d times, want 1", ran)
	}
	if len(errs) != 1 || !errors.Is(errs[0], ErrInterrupted) {
		t.Errorf("errors %v, want the endless timer's interruption", errs)
	}
	idle := false
	r.RequestInterrupt(func(func()) { idle = true })
	r.RunInterrupts()
	if !idle {
		t.Error("RunInterrupts did not run the function waiting")
	}
}
