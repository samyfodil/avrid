package window

import (
	"sync/atomic"
	"testing"
	"time"
)

// checkWake checks that wake, called from another goroutine, ends a poll
// of b, run where b's events come, that would wait as long as it takes,
// and one that would wait a minute.
func checkWake(t *testing.T, b backend) {
	t.Helper()
	for _, timeout := range []time.Duration{-1, time.Minute} {
		b.poll(0, nil)
		var woke atomic.Int64
		time.AfterFunc(100*time.Millisecond, func() {
			woke.Store(time.Now().UnixNano())
			b.wake()
		})
		// A poll may end first with an event of the window's own.
		for woke.Load() == 0 {
			b.poll(timeout, nil)
		}
		if d := time.Since(time.Unix(0, woke.Load())); d > 2*time.Second {
			t.Errorf("a poll waiting %v ended %v after wake", timeout, d)
		}
	}
}

// checkShared checks that, with windows a and b open, b's Wake and poke,
// which gives b an event of kind, end a Poll of a that would wait a
// minute, as one goroutine waits for both, and that b's Poll returns the
// event, not a's.
func checkShared(t *testing.T, a, b *Window, kind Kind, poke func()) {
	t.Helper()
	a.Poll(0)
	b.Poll(0)
	for _, what := range []string{"Wake", "an event"} {
		var at atomic.Int64
		time.AfterFunc(100*time.Millisecond, func() {
			at.Store(time.Now().UnixNano())
			if what == "Wake" {
				b.Wake()
			} else {
				poke()
			}
		})
		got := false
		for deadline := time.Now().Add(5 * time.Second); !got && time.Now().Before(deadline); {
			for _, e := range a.Poll(time.Minute) {
				if e.Kind == kind {
					t.Errorf("%s: a got b's %+v", what, e)
				}
			}
			if at.Load() == 0 {
				continue
			}
			if d := time.Since(time.Unix(0, at.Load())); d > 2*time.Second {
				t.Errorf("%s of b ended a's Poll %v after", what, d)
			}
			for end := time.Now().Add(2 * time.Second); what == "an event" && !got && time.Now().Before(end); {
				for _, e := range b.Poll(10 * time.Millisecond) {
					got = got || e.Kind == kind
				}
			}
			got = true
		}
		if !got {
			t.Errorf("%s: a's Poll did not end", what)
		}
	}
}
