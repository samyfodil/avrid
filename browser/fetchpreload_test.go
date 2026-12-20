package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFetchPreloadChrome has a page preload three URLs as fetch, with
// and without CORS and credentials, then fetch them, and compares the
// requests, what it logs and what the server was asked with Chrome
// 143's (testdata/fetchpreload.want, recorded by zz_loc/fetchpreload.mjs):
// the fetch a preload matches takes its response, a second one goes to the
// network, and one whose credentials differ is warned of; a preload
// without crossorigin is made in no-cors mode.
func TestFetchPreloadChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/fetchpreload.want")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	hits, modes := map[string]int{}, map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><link rel=icon href="data:,"><link rel=preload as=fetch crossorigin href=/d1><link rel=preload as=fetch href=/d2><link rel=preload as=fetch crossorigin=use-credentials href=/d3>
<script>onload = async () => { for (const [u, o] of [['/d1', {}], ['/d2', {}], ['/d3', {credentials: 'include'}], ['/d1', {}]]) { const r = await fetch(u, o); console.log(u, r.status, r.headers.get('x-n'), r.headers.get('content-type'), await r.text()); } console.log('entries', performance.getEntriesByType('resource').map(e => e.name.replace(location.origin, '') + ':' + e.initiatorType).join(' ')); };</script>`))
			return
		}
		mu.Lock()
		hits[r.URL.Path]++
		modes[r.URL.Path] = append(modes[r.URL.Path], r.Header.Get("Sec-Fetch-Mode"))
		n := hits[r.URL.Path]
		mu.Unlock()
		w.Header().Set("Content-Type", "text/x-y")
		w.Header().Set("X-N", strconv.Itoa(n))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(201)
		w.Write([]byte("body " + r.URL.Path + " " + strconv.Itoa(n)))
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
	var got []string
	p.OnRequest(func(q *Request) {
		if strings.Contains(q.URL, "/d") {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, "request "+q.URL[len(srv.URL):]+" "+q.ResourceType())
		}
	})
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, "console "+strings.ReplaceAll(m.Text, port, "P"))
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	h, _ := json.Marshal(hits)
	m, _ := json.Marshal(modes)
	got = append(got, "hits "+string(h), "modes "+string(m))
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}
