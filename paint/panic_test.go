package paint

import (
	"errors"
	"runtime"
	"testing"

	"github.com/samyfodil/avrid/panics"
)

// TestWorkerPanic checks a panic on a paint worker reaches the goroutine
// that paints, once every worker is done, and leaves the workers to paint
// again.
func TestWorkerPanic(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows pushes a fault's context on the faulting goroutine's stack,
		// and on GitHub's runners it overruns the 4 KiB Go keeps below one
		// that is small; Go then crashes rather than recover the panic.
		t.Skip("a hardware fault on a small goroutine stack crashes Go on Windows")
	}
	for range 2 {
		p := &painter{pool: workerPool(), max: 8}
		p.work = p.bands
		got := func() (err error) {
			defer panics.Catch(&err)
			// A filter job with no layer panics on the nil pointer.
			p.dispatch(taskLayers, 8)
			return nil
		}()
		var pe *panics.Error
		var re runtime.Error
		if !errors.As(got, &pe) || !errors.As(got, &re) {
			t.Fatalf("painting got %v, want a *panics.Error of a runtime error", got)
		}
		if p.fault.Load() != nil {
			t.Fatal("the painter kept the fault it panicked with")
		}
	}
}
