package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	wjs "github.com/samyfodil/warp/js"
)

// TestTabDoJS checks that DoJS gives Go the page's runtime: a CPU profile
// taken through it sees the page's function run, and a heap snapshot holds
// the page's object.
func TestTabDoJS(t *testing.T) {
	b, err := NewHeadless(200, 100, Options{Fetch: func(r *Request) ([]byte, error) {
		return []byte(`<!doctype html><script>
class Keeper { constructor() { this.items = [1, 2, 3]; } }
window.kept = new Keeper();
function spinForProfile() { let s = 0; for (let i = 0; i < 3e5; i++) s += i % 7; return s; }
</script>`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- b.Run("http://test/") }()
	defer func() {
		b.Stop()
		<-done
		b.Close()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		v, err := b.Evaluate(ctx, `typeof spinForProfile`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if string(v) == `"function"` {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	doJS := func(fn func(r *wjs.Runtime)) {
		t.Helper()
		ran := make(chan struct{})
		b.DoJS(func(r *wjs.Runtime) {
			defer close(ran)
			fn(r)
		})
		select {
		case <-ran:
		case <-ctx.Done():
			t.Fatal("DoJS did not run")
		}
	}
	doJS(func(r *wjs.Runtime) {
		if err := r.StartCPUProfile(100 * time.Microsecond); err != nil {
			t.Error(err)
		}
	})
	for range 20 {
		if _, err := b.Evaluate(ctx, `spinForProfile()`, nil); err != nil {
			t.Fatal(err)
		}
	}
	var prof, snap bytes.Buffer
	doJS(func(r *wjs.Runtime) {
		p := r.StopCPUProfile()
		if p == nil {
			t.Error("no CPU profile")
			return
		}
		if err := p.WriteJSON(&prof, wjs.ProfileFormat{}); err != nil {
			t.Error(err)
		}
		if err := r.WriteHeapSnapshot(&snap, false); err != nil {
			t.Error(err)
		}
		if r.HeapStatistics() == (wjs.HeapStatistics{}) {
			t.Error("no heap statistics")
		}
	})
	if !json.Valid(prof.Bytes()) || !strings.Contains(prof.String(), "spinForProfile") {
		t.Errorf("the CPU profile (%d bytes) does not show spinForProfile", prof.Len())
	}
	if !json.Valid(snap.Bytes()) || !strings.Contains(snap.String(), "Keeper") {
		t.Errorf("the heap snapshot (%d bytes) does not hold the page's Keeper", snap.Len())
	}
}
