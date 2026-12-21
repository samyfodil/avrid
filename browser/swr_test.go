package browser

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestStaleWhileRevalidateChrome loads a page of subresources fresh for a
// second and stale while revalidated for a minute three times, 2.5 s
// apart, and compares what the server is asked and what the page logs
// each time with what Chrome 143 does (testdata/cache/swr.want, recorded
// by zz_loc/cache/swr.mjs): the stale responses used, each
// revalidated in the background, and the next load getting what that
// brought.
func TestStaleWhileRevalidateChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/cache/swr.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/cache/swr.want")
	if err != nil {
		t.Fatal(err)
	}
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==")
	var mu sync.Mutex
	var round []string
	var rounds [][]string
	ver := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := r.URL.Path
		if strings.HasPrefix(u, "/page") {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(src)
			return
		}
		mu.Lock()
		ver[u]++
		n := strconv.Itoa(ver[u])
		inm := r.Header.Get("If-None-Match")
		if inm == "" {
			inm = "-"
		}
		round = append(round, "server "+u+" v"+n+" inm="+inm)
		mu.Unlock()
		h := w.Header()
		h.Set("Cache-Control", "max-age=1, stale-while-revalidate=60")
		h.Set("ETag", `"`+u+n+`"`)
		body, typ := []byte("v"+n), "text/plain"
		switch path.Ext(u) {
		case ".js":
			body, typ = []byte("var V = "+n+";"), "text/javascript"
		case ".css":
			body, typ = []byte("p{}"), "text/css"
		case ".png":
			body, typ = png, "image/png"
		}
		h.Set("Content-Type", typ)
		w.Write(body)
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
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		defer mu.Unlock()
		round = append(round, "console "+m.Text)
	})
	for i := range 3 {
		if _, err := p.Goto(context.Background(), srv.URL+"/page"+strconv.Itoa(i), GotoOptions{WaitUntil: WaitLoad}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2500 * time.Millisecond)
		mu.Lock()
		rounds = append(rounds, round)
		round = nil
		mu.Unlock()
	}
	var out []string
	for i, r := range rounds {
		slices.Sort(r)
		out = append(out, "round "+strconv.Itoa(i))
		out = append(out, r...)
	}
	if got := strings.Join(out, "\n"); got != strings.TrimSpace(string(want)) {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestStaleRevalidationEvents checks that the background revalidation of a
// script stale-while-revalidate lets a page use is a request of the page's
// own, of resource type other, told of after the request it serves, as
// Chrome 143 told Playwright (zz_loc/cache/swr-events.mjs): request,
// response and finished, each URL's events compared in their order.
func TestStaleRevalidationEvents(t *testing.T) {
	var mu sync.Mutex
	ver := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/page") {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Cache-Control", "no-store")
			w.Write([]byte(`<link rel=icon href="data:,"><script src="/a.js"></script><script>console.log("V " + V)</script>`))
			return
		}
		mu.Lock()
		ver++
		n := strconv.Itoa(ver)
		mu.Unlock()
		w.Header().Set("Cache-Control", "max-age=1, stale-while-revalidate=60")
		w.Header().Set("ETag", `"a`+n+`"`)
		w.Header().Set("Content-Type", "text/javascript")
		w.Write([]byte("var V = " + n + ";"))
	}))
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	byURL := map[string][]string{}
	note := func(u, s string) {
		mu.Lock()
		u = strings.TrimPrefix(u, srv.URL)
		byURL[u] = append(byURL[u], s)
		mu.Unlock()
	}
	p.OnRequest(func(q *Request) { note(q.URL, "request "+q.ResourceType()) })
	p.OnResponse(func(r *Response) { note(r.URL, "response "+strconv.Itoa(r.Status)) })
	p.OnRequestFinished(func(q *Request) { note(q.URL, "finished") })
	p.OnRequestFailed(func(q *Request, err error) { note(q.URL, "failed "+err.Error()) })
	p.OnConsole(func(m ConsoleMessage) { note("console", m.Text) })
	for i := range 2 {
		if _, err := p.Goto(context.Background(), srv.URL+"/page"+strconv.Itoa(i), GotoOptions{WaitUntil: WaitLoad}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1500 * time.Millisecond)
	}
	mu.Lock()
	got := fmt.Sprintf("a.js: %s\nconsole: %s", strings.Join(byURL["/a.js"], ", "), strings.Join(byURL["console"], ", "))
	mu.Unlock()
	want := "a.js: request script, response 200, finished, request script, response 200, finished, request other, response 200, finished\nconsole: V 1, V 1"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
