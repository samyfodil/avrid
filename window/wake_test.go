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
