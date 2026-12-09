package browser

import (
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// wakingWindow is a window whose Poll waits as a window.Window's does: for
// an event, for its timeout, or, with none, for as long as it takes, until
// Wake.
type wakingWindow struct {
	w, h   int
	events chan window.Event
	wakes  chan struct{}

	mu sync.Mutex
	// shows counts the frames shown, and asleep is set while a Poll waits
	// with no timeout.
	shows  int
	asleep bool
}

func (f *wakingWindow) Poll(timeout time.Duration) []window.Event {
	var wait <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		wait = t.C
	}
	if timeout != 0 {
		f.mu.Lock()
		f.asleep = timeout < 0
		f.mu.Unlock()
		defer func() {
			f.mu.Lock()
			f.asleep = false
			f.mu.Unlock()
		}()
		select {
		case e := <-f.events:
			return []window.Event{e}
		case <-f.wakes:
		case <-wait:
		}
	}
	return nil
}

func (f *wakingWindow) Wake() {
	select {
	case f.wakes <- struct{}{}:
	default:
	}
}

func (f *wakingWindow) Show(*image.RGBA, image.Point) error {
	f.mu.Lock()
	f.shows++
	f.mu.Unlock()
	return nil
}

func (f *wakingWindow) SetTitle(string) error  { return nil }
func (f *wakingWindow) SetCursor(string) error { return nil }
func (f *wakingWindow) Size() (int, int)       { return f.w, f.h }

func (f *wakingWindow) state() (shows int, asleep bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.shows, f.asleep
}

// TestWindowWakes checks that the page's goroutine wakes the window's,
// waiting for the window's events as long as it takes while the page has
// nothing to do, both to show a frame the page drew for something that
// came from elsewhere and to end Run once Stop ends the page.
func TestWindowWakes(t *testing.T) {
	win := &wakingWindow{w: 320, h: 200, events: make(chan window.Event, 1), wakes: make(chan struct{}, 1)}
	b, err := New(win, Options{Bare: true, Fetch: func(r *Request) ([]byte, error) {
		return []byte(pages["http://test/a"]), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ran := make(chan error, 1)
	go func() { ran <- b.Run("http://test/a") }()
	ended := false
	defer func() {
		if !ended {
			// Run may be stuck in Poll: end it as the window closing does.
			b.Stop()
			win.events <- window.Event{Kind: window.Close}
			<-ran
		}
	}()
	idle := func(what string) int {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if shows, asleep := win.state(); shows > 0 && asleep {
				return shows
			}
		}
		t.Fatalf("%s, the window's goroutine never waited for events alone", what)
		return 0
	}
	shows := idle("with the page loaded")
	b.call(func() { b.rt.Run("x", "document.body.style.background = 'red'") })
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if n, _ := win.state(); n > shows {
			break
		}
		if time.Now().After(end) {
			t.Fatal("a frame the page drew while the window's goroutine waited for events was not shown")
		}
	}
	idle("with the frame shown")
	b.Stop()
	select {
	case err := <-ran:
		ended = true
		if err != nil && !strings.Contains(err.Error(), "closed") {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not end after Stop while the window's goroutine waited for events")
	}
}
