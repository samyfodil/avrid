//go:build darwin

package host

import (
	"runtime"
	"sync"
	"testing"
)

// TestCocoaAnyGoroutine calls what may be called from any goroutine from
// many at once, as a page's goroutine wakes its window's, with more
// threads than cores and yielding between calls, so that goroutines move
// between threads. Each call makes and drains an autorelease pool, which
// belongs to the thread it was made on: one drained elsewhere crashes the
// process. It needs no window, as wake posts to the app whatever there is
// of it.
func TestCocoaAnyGoroutine(t *testing.T) {
	if err := loadRuntime(); err != nil {
		t.Fatal(err)
	}
	w := &Window{b: &cocoaWindow{}}
	for _, c := range []struct {
		name string
		fn   func()
	}{
		{"Wake", w.Wake},
		{"Dark", func() { Dark() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(64))
			var wg sync.WaitGroup
			for range 64 {
				wg.Go(func() {
					for range 2000 {
						c.fn()
						runtime.Gosched()
					}
				})
			}
			wg.Wait()
		})
	}
}
