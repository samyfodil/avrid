package browser

import (
	"image/color"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// TestHeadless checks a headless browser runs a page as a window's: its
// timers run, input sent from Go reaches it at the point sent, with no
// toolbar above it and no key the browser's own, it keeps the last frame
// shown, and Stop ends Run.
func TestHeadless(t *testing.T) {
	b, err := NewHeadless(200, 100, Options{Fetch: func(r *Request) ([]byte, error) {
		return []byte(`<!doctype html><body style="margin:0;background:#00f"><script>
document.title = 't0';
setTimeout(() => document.title += ' timer', 50);
addEventListener('click', e => document.title = 'clicked ' + e.clientX + ',' + e.clientY);
addEventListener('keydown', e => document.title = 'key ' + e.key);
</script>`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := b.win.(*headless)
	done := make(chan error, 1)
	go func() { done <- b.Run("http://test/") }()
	title := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			h.mu.Lock()
			got := h.title
			h.mu.Unlock()
			if got == want {
				return
			}
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		t.Fatalf("title %q, want %q", h.title, want)
	}
	title("t0 timer")
	for _, k := range []window.Kind{window.MouseMove, window.MouseDown, window.MouseUp} {
		h.send(window.Event{Kind: k, X: 30, Y: 40})
	}
	title("clicked 30,40")
	h.send(window.Event{Kind: window.KeyDown, Key: "F5", Code: "F5"})
	title("key F5")
	f := h.shown()
	if f == nil || f.Rect.Dx() != 200 || f.Rect.Dy() != 100 {
		t.Fatalf("the frame shown is %v, want the 200x100 viewport", f)
	} else if c := f.RGBAAt(10, 10); c != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("the frame's top left is %v, want the page's background", c)
	}
	b.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run went on after Stop")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
}
