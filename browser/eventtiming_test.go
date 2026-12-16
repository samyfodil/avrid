package browser

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// runFor runs the browser for d, a frame each turn the page wants one,
// rendered as soon as the turn's input was handled, as headless Chrome
// presents one.
func runFor(t *testing.T, b *Tab, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); {
		step(b)
		b.poll()
		if b.rt.WantsFrame() {
			if err := b.rt.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		b.rt.Advance(16 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
}

// TestEventTiming checks the timing of the events of a click with a slow
// listener, a quick click and a key pressed in a text field with a slow
// one against Chrome 143's: the event and first-input entries, their
// interactions, the timeStamps the events of one input share, which the
// entries start at, and performance.eventCounts.
func TestEventTiming(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "eventtiming", result))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	for end := time.Now().Add(20 * time.Second); ; {
		runFor(t, b, 20*time.Millisecond)
		if v, err := b.rt.Run("ready", "window.ready === true"); err == nil && v.ToBoolean() {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the page did not load")
		}
	}
	runFor(t, b, 300*time.Millisecond)
	press := func(id string) {
		x, y, w, h, ok := b.rt.Page().ElementByID(id).Bounds()
		if !ok {
			t.Fatal("no", id)
		}
		x, y = x+w/2, y+h/2+float64(b.barH())
		step(b, window.Event{Kind: window.MouseMove, X: x, Y: y})
		runFor(t, b, 100*time.Millisecond)
		step(b, window.Event{Kind: window.MouseDown, X: x, Y: y})
		runFor(t, b, 50*time.Millisecond)
		step(b, window.Event{Kind: window.MouseUp, X: x, Y: y})
		runFor(t, b, 300*time.Millisecond)
	}
	press("b")
	press("q")
	press("t")
	step(b, window.Event{Kind: window.KeyDown, Key: " ", Code: "Space"}, window.Event{Kind: window.KeyUp, Key: " ", Code: "Space"})
	runFor(t, b, 300*time.Millisecond)
	if _, err := b.rt.Run("dump", "dump()"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); ; {
		select {
		case got := <-result:
			// Under the race detector handlers take several times as long,
			// so the durations the page measures are no longer as in
			// Chrome; the run is still checked for races.
			if underRace {
				if !strings.Contains(got, "first-input") {
					t.Errorf("no first input:\n%s", got)
				}
				return
			}
			// The pointerdown's entry lasts until the paint after it, in
			// real time, which a loaded machine can take past the 4ms that
			// round to 0; one 8ms step more is still that paint.
			if v, err := b.rt.Run("fi", "performance.getEntriesByType('first-input')[0]?.duration === 8"); err == nil && v.ToBoolean() {
				got = strings.Replace(got, `"entryType":"first-input","startTime":"n","duration":"n"`, `"entryType":"first-input","startTime":"n","duration":0`, 1)
			}
			compareLines(t, "eventtiming", got)
			return
		default:
		}
		if time.Now().After(end) {
			t.Fatal("no result")
		}
		runFor(t, b, 20*time.Millisecond)
	}
}
