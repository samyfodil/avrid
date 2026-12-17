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

// TestLoadModesChrome checks that a document that loads a URL as an
// image, a classic script or a style sheet with and without CORS, or
// with other credentials, fetches it again and gets each load's own
// response, which may fail CORS or taint a canvas, against what Chrome
// 143 gives for testdata/modes/page.html and what its server sees.
func TestLoadModesChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/modes/modes.want")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("testdata/modes/page.html")
	if err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		q, h := r.URL.Query(), r.Header
		send := func(ct string, b []byte) {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			w.WriteHeader(200)
			w.Write(b)
		}
		switch r.URL.Path {
		case "/favicon.ico":
			send("image/png", png)
			return
		case "/":
			send("text/html", page)
			return
		}
		origin, cookie := h.Get("Origin"), "0"
		if origin == "" {
			origin = "-"
		}
		if h.Get("Cookie") != "" {
			cookie = "1"
		}
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+"?n="+q.Get("n")+" origin="+origin+" cookie="+cookie)
		mu.Unlock()
		hs := w.Header()
		if v := q.Get("acao"); v != "" {
			if v == "echo" {
				v = h.Get("Origin")
			}
			hs.Set("Access-Control-Allow-Origin", v)
		}
		if v := q.Get("acac"); v != "" {
			hs.Set("Access-Control-Allow-Credentials", v)
		}
		switch r.URL.Path {
		case "/s.js":
			send("text/javascript", []byte("log.push('"+q.Get("n")+"')"))
		case "/c.css":
			send("text/css", []byte("p{}"))
		default:
			send("image/png", png)
		}
	})
	s := httptest.NewServer(handler)
	defer s.Close()
	_, P, _ := net.SplitHostPort(s.Listener.Addr().String())

	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://127.0.0.1:"+P+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	seen = nil
	mu.Unlock()
	v, err := p.Evaluate(ctx, "run()", nil)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	if err := json.Unmarshal(v, &lines); err != nil {
		t.Fatalf("run: %s", v)
	}
	sections := wantSections(want)
	checkLines(t, "run", lines, sections["run"])
	mu.Lock()
	defer mu.Unlock()
	for i := range seen {
		seen[i] = strings.ReplaceAll(seen[i], P, "P")
	}
	checkLines(t, "run seen", seen, sections["run seen"])
}
