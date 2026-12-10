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
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestCORSChrome has a page at one origin fetch, with fetch,
// XMLHttpRequest, EventSource and elements, from another origin, a third
// and its own, through redirects among them, in each mode and credentials
// mode, with and without each header CORS asks the server for, then with
// routes, as testdata/cors/cors.want has Chrome 143 do through Playwright
// 1.58 (zz_loc/cors/cors.mjs): what the page reads of each response, what
// the console says and what the servers were asked.
func TestCORSChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/cors/cors.want")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("testdata/cors/page.html")
	if err != nil {
		t.Fatal(err)
	}
	font, err := os.ReadFile("../testdata/wpt/fonts/math/css-units.woff")
	if err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen, con []string
	var P, Q string
	norm := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, P, "P"), Q, "Q") }
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		q := r.URL.Query()
		get := func(k string) (string, bool) {
			v, ok := q[k]
			if !ok {
				return "", false
			}
			return v[0], true
		}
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
		}
		tag := map[string]string{"127.0.0.1:" + P: "A", "localhost:" + P: "B", "localhost:" + Q: "C"}[r.Host]
		h := r.Header
		or := func(v, d string) string {
			if v == "" {
				return d
			}
			return v
		}
		n, _ := get("n")
		line := tag + " " + r.Method + " " + r.URL.Path + "?n=" + n + " origin=" + or(h.Get("Origin"), "-")
		if v := h.Get("X-Custom"); v != "" {
			line += " x-custom=" + v
		}
		if r.Method == http.MethodOptions {
			cookie := "0"
			if h.Get("Cookie") != "" {
				cookie = "1"
			}
			line += " acrm=" + or(h.Get("Access-Control-Request-Method"), "-") + " acrh=" + or(h.Get("Access-Control-Request-Headers"), "-") +
				" mode=" + h.Get("Sec-Fetch-Mode") + " dest=" + h.Get("Sec-Fetch-Dest") + " accept=" + h.Get("Accept") + " cookie=" + cookie
		}
		mu.Lock()
		seen = append(seen, line)
		mu.Unlock()
		acao, hasACAO := get("acao")
		if acao == "echo" {
			acao = h.Get("Origin")
		}
		hs := w.Header()
		if r.Method == http.MethodOptions {
			pa, ok := get("pacao")
			if !ok {
				pa, ok = acao, hasACAO
			}
			if ok && pa != "none" {
				hs.Set("Access-Control-Allow-Origin", pa)
			}
			pc, ok := get("pacac")
			if !ok {
				pc, ok = get("acac")
			}
			if ok && pc != "none" {
				hs.Set("Access-Control-Allow-Credentials", pc)
			}
			for k, name := range map[string]string{"methods": "Access-Control-Allow-Methods", "headers": "Access-Control-Allow-Headers", "maxage": "Access-Control-Max-Age"} {
				if v, _ := get(k); v != "" {
					hs.Set(name, v)
				}
			}
			status := 204
			if v, ok := get("pstatus"); ok {
				status, _ = strconv.Atoi(v)
			}
			if status == 301 {
				hs.Set("Location", r.RequestURI)
			}
			send(status, "", nil)
			return
		}
		if hasACAO {
			hs.Set("Access-Control-Allow-Origin", acao)
		}
		if v, _ := get("acac"); v != "" {
			hs.Set("Access-Control-Allow-Credentials", v)
		}
		if v, _ := get("expose"); v != "" {
			hs.Set("Access-Control-Expose-Headers", v)
		}
		if to, _ := get("to"); to != "" {
			hs.Set("Location", to)
			send(302, "", nil)
			return
		}
		hs.Set("X-A", "1")
		switch r.URL.Path {
		case "/mod.js":
			send(200, "text/javascript", []byte("log.push('mod "+n+"')"))
		case "/s.js":
			send(200, "text/javascript", []byte("log.push('s "+n+"')"))
		case "/i.png":
			send(200, "image/png", png)
		case "/c.css":
			send(200, "text/css", []byte("p{}"))
		case "/es":
			send(200, "text/event-stream", []byte("data: hi\n\n"))
		case "/f.woff":
			send(200, "font/woff", font)
		default:
			if tag == "A" {
				hs.Set("Set-Cookie", "s=1")
			}
			send(200, "text/plain", []byte(r.URL.Path[1:]+" "+r.Method+" n="+n))
		}
	})
	s1, s2 := httptest.NewServer(handler), httptest.NewServer(handler)
	defer s1.Close()
	defer s2.Close()
	_, P, _ = net.SplitHostPort(s1.Listener.Addr().String())
	_, Q, _ = net.SplitHostPort(s2.Listener.Addr().String())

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
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		con = append(con, m.Level+" "+norm(m.Text))
		mu.Unlock()
	})
	if _, err := p.Goto(ctx, "http://127.0.0.1:"+P+"/?q="+Q, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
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
	run := func(phase string) {
		t.Helper()
		v, err := p.Evaluate(ctx, phase+"()", nil)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		if err := json.Unmarshal(v, &lines); err != nil {
			t.Fatalf("%s: %s", phase, v)
		}
		check(phase, lines)
		mu.Lock()
		defer mu.Unlock()
		for i := range seen {
			seen[i] = norm(seen[i])
		}
		check(phase+" console", con)
		check(phase+" seen", seen)
		con, seen = nil, nil
	}
	run("requests")
	run("elements")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	fulfill := func(o FulfillOptions) func(*Route) { return func(r *Route) { r.Fulfill(o) } }
	must(p.Route(ctx, URLRegexp(regexp.MustCompile(`/routed\?n=`)), fulfill(FulfillOptions{Body: []byte("routed"), Header: http.Header{"X-R": {"1"}}})))
	must(p.Route(ctx, URLRegexp(regexp.MustCompile(`/routed-acao\?`)), fulfill(FulfillOptions{Body: []byte("routed"),
		Header: http.Header{"Access-Control-Allow-Origin": {"http://nope.test"}}})))
	must(p.Route(ctx, URLRegexp(regexp.MustCompile(`/continued\?`)), func(r *Route) { r.Continue() }))
	run("routed")
}
