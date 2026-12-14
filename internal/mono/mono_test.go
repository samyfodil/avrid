package mono

import (
	"testing"
	"time"
)

// TestFine checks Now moves on within a millisecond, as Chrome's clock
// for pages does, and keeps to the system's.
func TestFine(t *testing.T) {
	t0, at := Now(), time.Now()
	moved := false
	for time.Since(at) < 50*time.Millisecond {
		if d := Since(t0); d > 0 && d < time.Millisecond {
			moved = true
			break
		}
	}
	if !moved {
		t.Error("Now moved by no step under a millisecond in 50 ms")
	}
	if d := Now().Sub(time.Now()); d < -20*time.Millisecond || d > 20*time.Millisecond {
		t.Errorf("Now is %v off time.Now", d)
	}
}
