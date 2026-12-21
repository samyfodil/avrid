package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestServiceWorkerOffline checks that a page loaded in the scope of an
// active service worker is its client: its document and scripts come from
// the worker's fetch event, with the server down, and the worker controls
// it from the start.
func TestServiceWorkerOffline(t *testing.T) {
	var down atomic.Bool
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/favicon.ico" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/index.html":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>net</title><script src=app.js></script>`))
		case "/app.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(`document.title += ' app-net'`))
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(`self.oninstall = () => skipWaiting();
self.onactivate = e => e.waitUntil(clients.claim());
self.onfetch = e => {
	const path = new URL(e.request.url).pathname;
	if (path === '/index.html')
		e.respondWith(new Response('<!doctype html><title>sw ' + e.request.mode + ' ' + e.request.destination + ' ' + !!e.resultingClientId + '</title><script src=app.js></script>', { headers: { 'content-type': 'text/html' } }));
	else if (path === '/app.js')
		e.respondWith(new Response("document.title += ' app-sw ' + (navigator.serviceWorker.controller !== null)", { headers: { 'content-type': 'text/javascript' } }));
};`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := p.Goto(ctx, srv.URL+"/index.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := eval(t, p, "document.title"); got != `"net app-net"` {
		t.Fatalf("first load: %s", got)
	}
	eval(t, p, "navigator.serviceWorker.register('/sw.js'), 0")
	if _, err := p.WaitForFunction(ctx, "navigator.serviceWorker.controller !== null", nil); err != nil {
		t.Fatal(err)
	}
	down.Store(true)
	if _, err := p.Reload(ctx, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := eval(t, p, "document.title"); got != `"sw navigate document true app-sw true"` {
		t.Errorf("reloaded with the server down: %s", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"/index.html", "/app.js", "/sw.js"}; !slices.Equal(seen, want) {
		t.Errorf("server saw %q, want %q", seen, want)
	}
}
