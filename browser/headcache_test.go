package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHeadCacheChrome has a page send HEAD requests for responses to GET
// requests kept fresh, kept stale, and not kept, and compares what it gets
// and what the server is asked with Chrome 143's
// (testdata/headcache.want, recorded by zz_loc/headcache.mjs): a HEAD is
// answered from a fresh response, validates a stale one, and is never kept.
func TestHeadCacheChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/headcache.want")
	if err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile("testdata/headcache.html")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got, log []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write(html)
			return
		}
		inm := r.Header.Get("If-None-Match")
		line := "server " + r.Method + " " + r.URL.Path
		if inm != "" {
			line += " inm=" + inm
		}
		mu.Lock()
		log = append(log, line)
		n := 0
		for _, l := range log {
			if strings.Fields(l)[2] == r.URL.Path {
				n++
			}
		}
		mu.Unlock()
		h := w.Header()
		h.Set("Content-Type", "text/plain")
		h.Set("X-M", r.Method)
		h.Set("ETag", `"e1"`)
		switch r.URL.Path {
		case "/fresh", "/heads":
			h.Set("Cache-Control", "max-age=60")
		case "/stale", "/replaced":
			h.Set("Cache-Control", "max-age=0")
		}
		if r.URL.Path != "/replaced" && inm == `"e1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Write([]byte("body" + r.URL.Path + "#" + strconv.Itoa(n)))
	}))
	defer srv.Close()
	br, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	c, err := br.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	p.OnConsole(func(m ConsoleMessage) {
		if m.Text == "done" {
			close(done)
			return
		}
		mu.Lock()
		got = append(got, "console "+m.Text)
		mu.Unlock()
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the page did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	if g, w := strings.Join(append(got, log...), "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}
