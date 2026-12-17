package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestPreflightCacheChrome checks which fetches ask their server a CORS
// preflight again, against what Chrome 143's server saw for
// testdata/preflight/page.html: the answers kept by origin, URL and
// network isolation key for their Access-Control-Max-Age, those that
// expired or do not allow a request dropped, none for a URL of 1024
// bytes or more, and the answers shared by the pages of a context but
// not by another context or a frame under another top-level site.
func TestPreflightCacheChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/preflight/preflight.want")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("testdata/preflight/page.html")
	if err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	var P, Q string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		q, h := r.URL.Query(), r.Header
		send := func(status int, ct string, b []byte) {
			if ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			w.WriteHeader(status)
			w.Write(b)
		}
		switch r.URL.Path {
		case "/favicon.ico":
			send(200, "image/png", png)
			return
		case "/":
			send(200, "text/html", page)
			return
		case "/w.js":
			send(200, "text/javascript", []byte("fetch('http://localhost:"+Q+"/p?k=put&maxage=60', { method: 'PUT' }).then(r => r.text()).then(t => postMessage('worker: ' + t), e => postMessage('worker: ' + e.name));"))
			return
		case "/frame":
			send(200, "text/html", []byte(`<iframe name=f src="http://127.0.0.1:`+P+`/?q=`+Q+`"></iframe>`))
			return
		}
		or := func(v string) string {
			if v == "" {
				return "-"
			}
			return v
		}
		tag := map[string]string{"127.0.0.1:" + P: "A", "localhost:" + P: "B", "localhost:" + Q: "C"}[r.Host]
		line := tag + " " + r.Method + " " + r.URL.Path + "?k=" + q.Get("k")
		if r.Method == http.MethodOptions {
			line += " acrm=" + or(h.Get("Access-Control-Request-Method")) + " acrh=" + or(h.Get("Access-Control-Request-Headers"))
		}
		mu.Lock()
		seen = append(seen, line)
		mu.Unlock()
		hs := w.Header()
		hs.Set("Cache-Control", "no-store")
		acao := "*"
		if q.Get("acao") == "echo" {
			acao = h.Get("Origin")
		}
		hs.Set("Access-Control-Allow-Origin", acao)
		if v := q.Get("acac"); v != "" {
			hs.Set("Access-Control-Allow-Credentials", v)
		}
		if r.Method == http.MethodOptions {
			m := "PUT"
			if q.Has("methods") {
				m = q.Get("methods")
			}
			hs.Set("Access-Control-Allow-Methods", m)
			if v := q.Get("headers"); v != "" {
				hs.Set("Access-Control-Allow-Headers", v)
			}
			if q.Has("maxage") {
				hs.Set("Access-Control-Max-Age", q.Get("maxage"))
			}
			send(204, "", nil)
			return
		}
		send(200, "text/plain", []byte(r.Method+" "+q.Get("k")))
	})
	s1, s2 := httptest.NewServer(handler), httptest.NewServer(handler)
	defer s1.Close()
	defer s2.Close()
	_, P, _ = net.SplitHostPort(s1.Listener.Addr().String())
	_, Q, _ = net.SplitHostPort(s2.Listener.Addr().String())
	norm := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, P, "P"), Q, "Q") }

	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	sections := wantSections(want)
	page1 := func(c *Context, u string) *Page {
		t.Helper()
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Goto(ctx, u, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(name string, f *Frame, fn string, con *[]string) {
		t.Helper()
		mu.Lock()
		seen = nil
		mu.Unlock()
		v, err := f.Evaluate(ctx, fn+"()", nil)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		if err := json.Unmarshal(v, &lines); err != nil {
			t.Fatalf("%s: %s", name, v)
		}
		checkLines(t, name, lines, sections[name])
		mu.Lock()
		defer mu.Unlock()
		for i := range seen {
			seen[i] = norm(seen[i])
		}
		checkLines(t, name+" seen", seen, sections[name+" seen"])
		if con != nil {
			checkLines(t, name+" console", *con, sections[name+" console"])
		}
	}
	at := "http://127.0.0.1:" + P + "/?q=" + Q
	c1, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p1, err := c1.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	var con []string
	p1.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		con = append(con, m.Level+" "+norm(m.Text))
		mu.Unlock()
	})
	if _, err := p1.Goto(ctx, at, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	run("first", p1.MainFrame(), "first", &con)
	run("same context", page1(c1, at).MainFrame(), "again", nil)
	run("other top-level site", page1(c1, "http://localhost:"+P+"/frame").Frame(FrameOptions{Name: "f"}), "again", nil)
	c2, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	run("other context", page1(c2, at).MainFrame(), "again", nil)
}
