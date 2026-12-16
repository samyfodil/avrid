package browser

import (
	"image"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// TestForcedLayoutFrames checks a page whose timer changes its text, then
// reads layout, as a log that scrolls to its end does, is shown each
// change: a layout its script forces leaves the change to paint.
func TestForcedLayoutFrames(t *testing.T) {
	length := 1500 * time.Millisecond
	if underRace {
		length = 4 * time.Second
	}
	for _, read := range []string{"", "void log.offsetHeight;", "log.scrollTop = log.scrollHeight;", "log.scrollTop = 1e9;"} {
		win := &countWindow{fakeWindow: fakeWindow{w: 400, h: 300}, length: length, end: time.Now().Add(time.Minute)}
		page := `<!doctype html><div id=log style="height: 200px; overflow: auto"><p style="height: 1000px">tall</p><p id=n>0</p></div><script>
var k = 0;
setInterval(() => { n.textContent = ++k; ` + read + ` }, 50);
</script>`
		b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) { return []byte(page), nil }})
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Run("http://test/"); err != nil {
			t.Fatal(err)
		}
		v, err := b.rt.Run("k", "k")
		if err != nil {
			t.Fatal(err)
		}
		k, err := v.ToInteger()
		if err != nil {
			t.Fatal(err)
		}
		changes := int(k)
		b.Close()
		if changes < 10 || win.shows < changes*3/4 {
			t.Errorf("%q: %d frames shown for %d changes", read, win.shows, changes)
		}
	}
}

// A countWindow counts the frames it is shown for length from the first,
// which the page's load comes before, and then closes.
type countWindow struct {
	fakeWindow
	length time.Duration
	end    time.Time
	shows  int
}

func (w *countWindow) Poll(d time.Duration) []window.Event {
	if time.Now().After(w.end) {
		return []window.Event{{Kind: window.Close}}
	}
	time.Sleep(min(max(d, 0), 5*time.Millisecond))
	return nil
}

func (w *countWindow) Show(*image.RGBA, image.Point) error {
	if w.shows == 0 {
		w.end = time.Now().Add(w.length)
	}
	w.shows++
	return nil
}
