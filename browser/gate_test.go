package browser

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// TestGateInFlight checks the gate counts a page's requests in flight: its
// document, a fetch until its response has come, and an EventSource until
// the page closes it.
func TestGateInFlight(t *testing.T) {
	release := make(chan struct{})
	var events atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>gate</title><script>
var fetched = false, es = new EventSource('/events');
fetch('/slow').then(r => r.text()).then(() => { fetched = true; });
</script>`))
		case "/slow":
			<-release
			w.Write([]byte("done"))
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			events.Store(true)
			<-r.Context().Done()
		}
	}))
	// The browser closes first, ending the stream the server waits on.
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	b, _ := newNetTest(t, Options{})
	b.visit(srv.URL + "/")
	runUntil(t, b, events.Load)
	if d := b.gate.idle(); d != 0 {
		t.Fatalf("with a fetch and an EventSource open, idle for %v", d)
	}
	release <- struct{}{}
	runUntil(t, b, func() bool {
		v, err := b.rt.Run("f", "fetched")
		return err == nil && v.ToBoolean()
	})
	if d := b.gate.idle(); d != 0 {
		t.Fatalf("with an EventSource open, idle for %v", d)
	}
	if _, err := b.rt.Run("c", "es.close()"); err != nil {
		t.Fatal(err)
	}
	runUntil(t, b, func() bool { return b.gate.idle() > 0 })
}

// TestGateRedirect checks a redirect passes the gate: one to a file: URL is
// refused as a request for it would be.
func TestGateRedirect(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(f, []byte("local"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "file://"+filepath.ToSlash(f), http.StatusFound)
	}))
	defer srv.Close()
	b, _ := newNetTest(t, Options{})
	_, err := b.gate.fetch(&Request{URL: srv.URL + "/r", Referrer: srv.URL + "/", script: true})
	if want := "Not allowed to load local resource"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("fetching a redirect to a file: URL: %v, want an error saying %q", err, want)
	}
}
