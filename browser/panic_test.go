package browser

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// TestFetchPanics checks a request whose fetch panics fails as one the
// network fails, on every path a page's requests take, and the page goes
// on: a document shows why it cannot be loaded.
func TestFetchPanics(t *testing.T) {
	fetch := func(r *Request) ([]byte, error) {
		if strings.Contains(r.URL, "boom") {
			var m map[string]int
			m[r.URL]++
		}
		switch {
		case strings.HasSuffix(r.URL, "/a"):
			return []byte(`<!doctype html><title>a</title><link rel=stylesheet href="/boom.css" onerror="out.push('css error')">
<img src="/boom.png" onerror="out.push('img error')"><iframe src="/boom-frame"></iframe>
<script>
var out = [];
fetch('/boom-fetch').then(() => out.push('fetched'), e => out.push('fetch ' + e.name));
const x = new XMLHttpRequest(); x.open('GET', '/boom-xhr'); x.onerror = () => out.push('xhr error'); x.send();
</script>`), nil
		}
		return []byte(`<!doctype html><title>other</title>`), nil
	}
	b, _ := newNetTest(t, Options{Fetch: fetch})
	b.visit("http://test/a")
	runUntil(t, b, func() bool {
		v, err := b.rt.Run("n", "typeof out === 'object' && out.length >= 4")
		return err == nil && v.ToBoolean()
	})
	v, err := b.rt.Run("out", "out.sort().join('|')")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.String(), "css error|fetch TypeError|img error|xhr error"; got != want {
		t.Errorf("the page's requests that panicked: %s, want %s", got, want)
	}
	b.visit("http://test/boom")
	runUntil(t, b, func() bool { return b.url == "http://test/boom" && b.rt.Loaded() })
	if v, err := b.rt.Run("t", "document.body.innerText"); err != nil || !strings.HasPrefix(v.String(), "This page cannot be loaded") {
		t.Errorf("a document whose fetch panicked shows %v", v)
	}
}

// TestCrashPage checks a panic on the page's goroutine closes the page,
// showing one that says it crashed in its place, as Chrome's sad tab does,
// and the browser runs on.
func TestCrashPage(t *testing.T) {
	win := &crashWindow{fakeWindow: fakeWindow{w: 640, h: 300}, end: time.Now().Add(20 * time.Second)}
	var logged []string
	frames := &panicWriter{win: win}
	b, err := New(win, Options{
		Fetch:   func(r *Request) ([]byte, error) { return []byte(`<!doctype html><title>a</title><p>a`), nil },
		Frames:  frames,
		Console: func(level, msg string) { logged = append(logged, level+": "+msg) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.Run("http://test/a"); err != nil {
		t.Fatal(err)
	}
	if win.title != "Aw, Snap!" {
		t.Fatalf("after the page panicked, the window's title is %q", win.title)
	}
	if b.url != "http://test/a" {
		t.Errorf("the crashed page is at %q, want the page's URL", b.url)
	}
	if !slices.ContainsFunc(logged, func(s string) bool {
		return strings.HasPrefix(s, "error: the page crashed: panic: assignment to entry in nil map")
	}) {
		t.Errorf("logged %q, want the crash", logged)
	}
}

// TestFocusedTextareaInClip checks a page whose focused textarea is
// narrower than its text, in a box that clips, paints without crashing:
// its text, emptied by the textarea's clip, paints nothing.
func TestFocusedTextareaInClip(t *testing.T) {
	b, err := Launch(LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	errs := make(chan error, 4)
	p.OnError(func(err error) { errs <- err })
	if err := p.SetContent(ctx, `<!doctype html><div style="overflow:hidden"><textarea id="t" style="width:1px;border:none">first line</textarea><p>text</p></div>`, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Evaluate(ctx, "const t = document.getElementById('t'); t.focus(); t.setSelectionRange(0, 5); new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(200 * time.Millisecond):
	}
}

// A crashWindow is resized once it shows page a, so that it shows it
// again, and closes once it shows the crashed page, or at end.
type crashWindow struct {
	fakeWindow
	end     time.Time
	resized bool
}

func (w *crashWindow) Poll(d time.Duration) []window.Event {
	if w.title == "Aw, Snap!" || time.Now().After(w.end) {
		return []window.Event{{Kind: window.Close}}
	}
	if w.title == "a" && !w.resized {
		w.resized, w.w = true, 600
		return []window.Event{{Kind: window.Resize, Width: 600, Height: 300}}
	}
	time.Sleep(min(max(d, 0), 5*time.Millisecond))
	return nil
}

// A panicWriter panics on its first write once win shows page a.
type panicWriter struct {
	win  *crashWindow
	done bool
}

func (w *panicWriter) Write(p []byte) (int, error) {
	if !w.done && w.win.title == "a" {
		w.done = true
		var m map[string]int
		m["x"]++
	}
	return len(p), nil
}
