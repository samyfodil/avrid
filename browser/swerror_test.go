package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestServiceWorkerErrorsChrome has a service worker answer an image, a
// fetch and an XHR with error statuses and compares what the page logs
// with what Chrome 143's does (testdata/swerror/want, recorded by
// zz_loc/swerror.mjs): each logged as one from the network is, with the
// status text the worker gave, none if it gave none.
func TestServiceWorkerErrorsChrome(t *testing.T) {
	b, err := os.ReadFile("testdata/swerror/pages.json")
	if err != nil {
		t.Fatal(err)
	}
	var pages map[string]struct{ Type, Body string }
	if err := json.Unmarshal(b, &pages); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/swerror/want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := pages[r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			w.Write([]byte("nf"))
			return
		}
		w.Header().Set("Content-Type", p.Type)
		w.Write([]byte(p.Body))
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
	port := srv.URL[strings.LastIndexByte(srv.URL, ':')+1:]
	var mu sync.Mutex
	var got []string
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, "console "+m.Level+" "+strings.ReplaceAll(m.Text, port, "P"))
	})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	mu.Lock()
	got = nil
	mu.Unlock()
	if _, err := p.Reload(ctx, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("logged\n%s\nwant\n%s", g, w)
	}
}
