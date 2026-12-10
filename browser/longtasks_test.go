package browser

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// TestLongTasks checks the long tasks and long animation frames of a page
// busy in its scripts as it loads, in timers, animation frames, idle
// callbacks, message, XMLHttpRequest, fetch and observer callbacks, clicks
// and keys, against Chrome 143's: their entries, the scripts each frame
// lists, how it names them and where it finds their functions, and the
// first UI event of a frame rendered after one that was not.
func TestLongTasks(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "longtasks", result))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	for end := time.Now().Add(30 * time.Second); ; {
		runFor(t, b, 20*time.Millisecond)
		if v, err := b.rt.Run("ready", "window.ready === true"); err == nil && v.ToBoolean() {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the page did not get ready")
		}
	}
	runFor(t, b, 200*time.Millisecond)
	click := func(x, y float64) {
		y += float64(b.barH())
		step(b, window.Event{Kind: window.MouseMove, X: x, Y: y})
		runFor(t, b, 100*time.Millisecond)
		step(b, window.Event{Kind: window.MouseDown, X: x, Y: y})
		runFor(t, b, 50*time.Millisecond)
		step(b, window.Event{Kind: window.MouseUp, X: x, Y: y})
		runFor(t, b, 300*time.Millisecond)
	}
	click(60, 30)
	click(60, 80)
	click(60, 130)
	for _, k := range []string{"a", "b", "a"} {
		code := "Key" + strings.ToUpper(k)
		step(b, window.Event{Kind: window.KeyDown, Key: k, Code: code}, window.Event{Kind: window.KeyUp, Key: k, Code: code})
		runFor(t, b, 300*time.Millisecond)
	}
	if _, err := b.rt.Run("dump", "dump()"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); ; {
		select {
		case got := <-result:
			// Under the race detector scripts take several times as long, so
			// which run past the 5 and 50 ms marks and which share a frame
			// are no longer as in Chrome; the run is still checked for races.
			if underRace {
				if !strings.Contains(got, "frame ") {
					t.Errorf("no long animation frames:\n%s", got)
				}
				return
			}
			compareLines(t, "longtasks", got)
			return
		default:
		}
		if time.Now().After(end) {
			t.Fatal("no result")
		}
		runFor(t, b, 20*time.Millisecond)
	}
}
