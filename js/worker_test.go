package js

import (
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestWorker checks that a worker runs its script in a global scope of
// its own, imports scripts, and messages the page both ways, by its
// global postMessage and through a channel whose end it was sent.
func TestWorker(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		switch {
		case strings.HasSuffix(req.URL, "/w.js"):
			return &Response{Body: []byte(`importScripts('lib.js');
onmessage = e => {
	if (e.ports.length) {
		e.ports[0].onmessage = m => e.ports[0].postMessage('pong ' + m.data);
		return;
	}
	postMessage([twice(e.data.n), typeof window, typeof document, self instanceof WorkerGlobalScope, location.pathname, name,
		['TextTrack', 'VTTCue', 'MediaError', 'TrackEvent', 'ProcessingInstruction', 'MediaSource'].map(k => typeof self[k]).join()]);
};`)}, nil
		case strings.HasSuffix(req.URL, "/lib.js"):
			return &Response{Body: []byte(`function twice(n) { return 2 * n; }`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<script>
const w = new Worker('w.js', {name: 'wk'});
w.onmessage = e => console.log('from worker', e.data.join(' '));
w.postMessage({n: 21});
const c = new MessageChannel();
c.port1.onmessage = e => console.log('port', e.data);
w.postMessage('port', [c.port2]);
c.port1.postMessage('ping');
console.log('sync', typeof Worker);
</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://e.test/d/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	booted(t, r)
	for range 10 {
		r.Advance(time.Millisecond)
	}
	// The interfaces are those Chrome 143 gives a dedicated worker.
	want := "log: sync function|log: from worker 42 undefined undefined true /d/w.js wk undefined,undefined,undefined,undefined,undefined,function|log: port pong ping"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// booted waits for the workers r and its frames and workers started to
// be made, which they are on goroutines of their own as the page runs on,
// for tests that move the page's clock on faster than time goes by.
// landed waits for the documents r's frames, and theirs, are loading to
// arrive, so that the time Advance moves does not run on past a load the
// machine is slow to finish.
func landed(t *testing.T, r *Runtime) {
	t.Helper()
	for _, fd := range r.frames {
		if fd.ready != nil {
			select {
			case l := <-fd.ready:
				fd.ready <- l
			case <-time.After(time.Minute):
				t.Fatal("a frame's document never arrived")
			}
		}
		if fd.rt != nil {
			landed(t, fd.rt)
		}
	}
}

func booted(t *testing.T, r *Runtime) {
	t.Helper()
	for _, k := range r.kids {
		if b := k.rt.booting; b != nil {
			select {
			case <-b:
			case <-time.After(time.Minute):
				t.Fatal("a worker was never made")
			}
		}
		if k.rt.booted() {
			booted(t, k.rt)
		}
	}
	for _, fd := range r.frames {
		if fd.rt != nil {
			booted(t, fd.rt)
		}
	}
}

// TestNestedWorker checks that a worker starts workers of its own, at
// URLs it resolves against its own, which it talks to and terminates.
func TestNestedWorker(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		switch {
		case strings.HasSuffix(req.URL, "/w/outer.js"):
			return &Response{Body: []byte(`const inner = new Worker('inner.js');
inner.onmessage = e => {
	postMessage('inner said ' + e.data);
	inner.terminate();
};
onmessage = e => inner.postMessage(e.data);`)}, nil
		case strings.HasSuffix(req.URL, "/w/inner.js"):
			return &Response{Body: []byte(`onmessage = e => postMessage(e.data * 2 + ' at ' + location.pathname);`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<script>
const w = new Worker('w/outer.js');
w.onmessage = e => console.log(e.data);
w.postMessage(21);
</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://e.test/d/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	booted(t, r)
	// The workers boot on goroutines of their own.
	for deadline := time.Now().Add(5 * time.Second); len(l.out) == 0 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.Advance(time.Millisecond)
	}
	if got, want := strings.Join(l.out, "|"), "log: inner said 42 at /d/w/inner.js"; got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestWorkerEndedWhileBooting terminates a worker while its runtime still
// boots on a goroutine of its own: the page closes it on its own
// goroutine, at its first step once it has booted, and closing the page
// closes one still booting, rather than a goroutine closing it, which the
// race detector catches touching the group as the page does.
func TestWorkerEndedWhileBooting(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(*Request) (*Response, error) { return &Response{Body: []byte(`onmessage = () => {};`)}, nil }
	for _, step := range []bool{true, false} {
		r, err := Open([]byte(`<script>const w = new Worker('w.js');</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://e.test/p.html"}, opt)
		if err != nil {
			t.Fatal(err)
		}
		w := r.kids[0].rt
		b := w.booting
		if _, err := r.Run("", "w.terminate()"); err != nil {
			t.Fatal(err)
		}
		select {
		case <-b:
			r.Close()
			t.Skip("the worker booted before it was terminated")
		default:
		}
		if step {
			<-b
			r.Advance(time.Millisecond)
			if !w.closed.Load() {
				t.Error("the page's step after the worker booted did not close it")
			}
		}
		r.Close()
		if !w.closed.Load() {
			t.Errorf("step %v: closing the page did not close the worker", step)
		}
	}
}
