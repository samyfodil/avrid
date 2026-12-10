package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHTTPCacheChrome has a page fetch responses of each kind of caching
// twice, with each cache mode and with headers of its own, and pages
// navigate to documents of some kinds, away, to them again, back, forward
// and reload, as testdata/cache/cache.want has Chrome 143 do through
// Playwright 1.58 (zz_loc/cache/cache.mjs): which response the page gets
// each time and what the server is asked. A route set up has the cache
// bypassed, as Playwright has Chrome's.
func TestHTTPCacheChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/cache/cache.want")
	if err != nil {
		t.Fatal(err)
	}
	pageSrc, err := os.ReadFile("testdata/cache/page.html")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	count := map[string]int{}
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Go's server adds Cache-Control: no-cache to a request that
		// sends Pragma: no-cache without it: the head as sent tells.
		h := rawHeader(r)
		switch r.URL.Path {
		case "/favicon.ico":
			http.NotFound(w, r)
			return
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write(pageSrc)
			return
		}
		line := r.Method + " " + r.URL.RequestURI()
		pick := []string{"cache-control", "pragma", "if-none-match", "if-modified-since", "x-v"}
		if r.URL.Path == "/doc" {
			pick = append(pick, "sec-fetch-site", "sec-fetch-user")
		}
		for _, k := range pick {
			v := h.Get(k)
			if v == "" {
				continue
			}
			if k == "if-modified-since" {
				if v == old {
					v = "old"
				} else {
					v = "new"
				}
			}
			line += " " + k + "=" + v
		}
		k := r.URL.Query().Get("k")
		key := r.Method + " " + r.URL.RequestURI()
		mu.Lock()
		seen = append(seen, line)
		count[key]++
		n := count[key]
		mu.Unlock()
		hs := w.Header()
		hs.Set("Content-Type", "text/plain")
		if r.URL.Path == "/doc" {
			hs.Set("Content-Type", "text/html")
		}
		status, etag, lm := 200, false, ""
		switch k {
		case "max-age":
			hs.Set("Cache-Control", "max-age=100")
		case "max-age0-etag":
			hs.Set("Cache-Control", "max-age=0")
			etag = true
		case "no-cache-etag":
			hs.Set("Cache-Control", "no-cache")
			etag = true
		case "no-store":
			hs.Set("Cache-Control", "no-store")
		case "lm-old":
			lm = old
		case "expires-future":
			hs.Set("Expires", time.Now().Add(100*time.Second).UTC().Format(http.TimeFormat))
		case "expires-past":
			hs.Set("Expires", old)
		case "private":
			hs.Set("Cache-Control", "private, max-age=100")
		case "pragma":
			hs.Set("Pragma", "no-cache")
		case "immutable":
			hs.Set("Cache-Control", "max-age=100, immutable")
		case "s-maxage":
			hs.Set("Cache-Control", "s-maxage=100")
		case "404-max-age", "500-max-age", "301-max-age":
			hs.Set("Cache-Control", "max-age=100")
			status, _ = strconv.Atoi(k[:3])
			if status == 301 {
				hs.Set("Location", "/r?k=none&from=301")
			}
		case "etag":
			etag = true
		case "age-over":
			hs.Set("Cache-Control", "max-age=100")
			hs.Set("Age", "200")
		case "vary":
			hs.Set("Cache-Control", "max-age=100")
			hs.Set("Vary", "x-v")
		}
		if etag {
			hs.Set("ETag", `"e"`)
		}
		if lm != "" {
			hs.Set("Last-Modified", lm)
		}
		if etag && h.Get("If-None-Match") == `"e"` || lm != "" && h.Get("If-Modified-Since") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		body := k + " #" + strconv.Itoa(n)
		if r.URL.Path == "/doc" {
			body = "<!doctype html><title>" + body + "</title>"
		}
		hs.Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	rawHeads(srv)
	srv.Start()
	defer srv.Close()
	sections := map[string][]string{}
	var name string
	for _, l := range strings.Split(strings.TrimRight(string(want), "\n"), "\n") {
		switch {
		case strings.HasSuffix(l, " ["):
			name = strings.TrimSuffix(l, " [")
		case l != "]":
			sections[name] = append(sections[name], strings.TrimPrefix(l, " "))
		}
	}
	check := func(name string, got []string) {
		t.Helper()
		w := sections[name]
		for i := range max(len(got), len(w)) {
			var a, b string
			if i < len(got) {
				a = got[i]
			}
			if i < len(w) {
				b = w[i]
			}
			if a != b {
				t.Errorf("%s, line %d:\n got %q\nwant %q", name, i+1, a, b)
			}
		}
	}
	taken := func() []string {
		mu.Lock()
		defer mu.Unlock()
		s := seen
		seen = nil
		return s
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	page := func() (*Context, *Page) {
		t.Helper()
		c, err := b.NewContext(ContextOptions{})
		must(err)
		p, err := c.NewPage()
		must(err)
		return c, p
	}
	lines := func(p *Page, src string) []string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, nil)
		must(err)
		var l []string
		if err := json.Unmarshal(v, &l); err != nil {
			t.Fatalf("%s: %s", src, v)
		}
		return l
	}
	c, p := page()
	_, err = p.Goto(ctx, srv.URL+"/", GotoOptions{})
	must(err)
	for _, f := range []string{"rounds", "modes", "others"} {
		taken()
		check(f, lines(p, f+"()"))
		check(f+" seen", taken())
	}
	must(c.Close())

	c, p = page()
	_, err = p.Goto(ctx, srv.URL+"/", GotoOptions{})
	must(err)
	must(p.Route(ctx, Glob("**/nothing"), func(r *Route) { r.Continue() }))
	taken()
	check("routed", lines(p, `(async () => [await get('/r?k=max-age&u=routed'), await get('/r?k=max-age&u=routed'), await get('/r?k=max-age&u=routed', { cache: 'no-cache' })])()`))
	check("routed seen", taken())
	must(p.Unroute(ctx, Glob("**/nothing")))
	check("unrouted", lines(p, `(async () => [await get('/r?k=max-age&u=routed'), await get('/r?k=max-age&u=unrouted'), await get('/r?k=max-age&u=unrouted')])()`))
	check("unrouted seen", taken())
	must(c.Close())

	for _, k := range []string{"none", "max-age", "no-cache-etag", "no-store", "lm-old", "etag"} {
		c, p := page()
		step := func(name string, f func() (*Response, error)) {
			t.Helper()
			taken()
			r, err := f()
			must(err)
			title, err := p.Title(ctx)
			must(err)
			got := "null"
			if r != nil {
				got = strconv.Itoa(r.Status) + " " + strings.TrimPrefix(r.URL, srv.URL)
			}
			check(name+" "+k, append([]string{got + " " + title}, taken()...))
		}
		step("goto", func() (*Response, error) { return p.Goto(ctx, srv.URL+"/doc?k="+k, GotoOptions{}) })
		step("away", func() (*Response, error) { return p.Goto(ctx, srv.URL+"/doc?k=max-age&u=away", GotoOptions{}) })
		step("again", func() (*Response, error) { return p.Goto(ctx, srv.URL+"/doc?k="+k, GotoOptions{}) })
		step("back", func() (*Response, error) { return p.Back(ctx, GotoOptions{}) })
		step("forward", func() (*Response, error) { return p.Forward(ctx, GotoOptions{}) })
		step("reload", func() (*Response, error) { return p.Reload(ctx, GotoOptions{}) })
		must(c.Close())
	}
}

// rawHeads has srv keep what each connection reads, for rawHeader.
func rawHeads(srv *httptest.Server) {
	srv.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		return context.WithValue(ctx, rawKey{}, c.(*rawConn))
	}
	srv.Listener = &rawListener{srv.Listener}
}

// rawHeader is the header of r as its client sent it, from the head the
// server read, which a server rawHeads set up kept.
func rawHeader(r *http.Request) http.Header {
	c := r.Context().Value(rawKey{}).(*rawConn)
	c.mu.Lock()
	b := c.read
	c.read = nil
	c.mu.Unlock()
	i := bytes.Index(b, []byte(r.Method+" "+r.RequestURI+" HTTP/"))
	if i < 0 {
		return r.Header
	}
	head, _, _ := bytes.Cut(b[i:], []byte("\r\n\r\n"))
	h := http.Header{}
	for _, l := range strings.Split(string(head), "\r\n")[1:] {
		if k, v, ok := strings.Cut(l, ":"); ok {
			h.Add(k, strings.TrimSpace(v))
		}
	}
	return h
}

type rawKey struct{}

type rawListener struct{ net.Listener }

func (l *rawListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &rawConn{Conn: c}, nil
}

// A rawConn keeps what it reads until rawHeader takes it.
type rawConn struct {
	net.Conn
	mu   sync.Mutex
	read []byte
}

func (c *rawConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	c.read = append(c.read, p[:n]...)
	c.mu.Unlock()
	return n, err
}
