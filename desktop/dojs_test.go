package desktop

import (
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// TestDoJS checks that App.DoJS runs with the window's page's runtime, and
// that calls of Do and DoJS made before the window opens run once it has,
// in the order they were made.
func TestDoJS(t *testing.T) {
	a, err := New(Options{Assets: fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><script>window.marker = 42</script>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var order []string
	ran := make(chan struct{}, 3)
	note := func(s string) {
		mu.Lock()
		order = append(order, s)
		mu.Unlock()
		ran <- struct{}{}
	}
	a.Do(func(*page.Page) { note("do") })
	a.DoJS(func(r *wjs.Runtime) {
		if r == nil {
			t.Error("DoJS gave no runtime")
		}
		note("js")
	})
	a.Do(func(*page.Page) { note("do again") })
	done := make(chan error, 1)
	go func() { done <- a.run(newFakeWindow(), false) }()
	defer func() {
		a.Quit()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Quit did not end Run")
		}
	}()
	for range 3 {
		select {
		case <-ran:
		case <-time.After(20 * time.Second):
			t.Fatal("the calls made before the window opened did not run")
		}
	}
	mu.Lock()
	got := strings.Join(order, ", ")
	mu.Unlock()
	if got != "do, js, do again" {
		t.Errorf("ran %s, want do, js, do again", got)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		marker := make(chan string, 1)
		a.DoJS(func(r *wjs.Runtime) {
			v, err := r.RunScript("probe", "String(window.marker)")
			if err != nil {
				marker <- err.Error()
				return
			}
			marker <- v.String()
		})
		var m string
		select {
		case m = <-marker:
		case <-time.After(10 * time.Second):
			t.Fatal("DoJS did not run")
		}
		if m == "42" {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the runtime DoJS gave sees window.marker as %q, want the page's 42", m)
		}
	}
}
