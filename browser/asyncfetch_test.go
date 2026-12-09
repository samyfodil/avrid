package browser

import (
	"net/http/httptest"
	"testing"
	"time"
)

// TestAsyncFetch checks that the requests of fetch and asynchronous
// XMLHttpRequests go out as the page runs on, its timers firing while
// they wait and their responses coming as they arrive, and that the
// events of an XMLHttpRequest that times out, is aborted or is
// synchronous are Chrome 143's.
func TestAsyncFetch(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "asyncfetch", result))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		select {
		case got := <-result:
			compareLines(t, "asyncfetch", got)
			return
		default:
		}
		runFor(t, b, 10*time.Millisecond)
	}
	t.Fatal("no result")
}
