package browser

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/brotli"
	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/js"
)

// sentHeaders records the headers of each request a server gets, by path
// and query.
type sentHeaders struct {
	mu   sync.Mutex
	seen map[string][]http.Header
}

func (s *sentHeaders) add(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string][]http.Header{}
	}
	s.seen[r.URL.RequestURI()] = append(s.seen[r.URL.RequestURI()], r.Header.Clone())
}

func (s *sentHeaders) get(path string) []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen[path]
}

// until steps b until the server has seen path, failing after a while.
func until(t *testing.T, b *Tab, s *sentHeaders, path string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); len(s.get(path)) == 0; {
		if time.Now().After(end) {
			t.Fatalf("no request for %s", path)
		}
		step(b)
		b.rt.Advance(50 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
}

// checkHeaders compares the request headers h of path to want, the
// headers Chrome sends, and finds no Fetch metadata or client hints that
// want leaves out.
func checkHeaders(t *testing.T, path string, h http.Header, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Errorf("%s: %s: %q, want %q", path, k, got, v)
		}
	}
	for k := range h {
		l := strings.ToLower(k)
		if strings.HasPrefix(l, "sec-") || l == "origin" || l == "referer" || l == "upgrade-insecure-requests" {
			if _, ok := want[http.CanonicalHeaderKey(k)]; !ok {
				if _, ok := want[l]; !ok {
					t.Errorf("%s: %s: %q, want none", path, k, h.Get(k))
				}
			}
		}
	}
}

// TestFetchMetadata checks the Fetch metadata, client hints and Accept
// headers of a page's requests, its document, style sheet, classic and
// module scripts, image, frame, font, fetches and navigations, against
// those Chrome 143 sends to a server at 127.0.0.1, a potentially
// trustworthy origin.
func TestFetchMetadata(t *testing.T) {
	var s sentHeaders
	pages := map[string]string{
		"/start": `<!doctype html><html><head><link rel=stylesheet href="/c.css"><script src="/s.js"></script><script type=module src="/m.js"></script>
<style>@font-face{font-family:F;src:url(/f.woff2)}body{font-family:F}</style></head><body>x<img src="/i.png"><iframe src="/frame"></iframe>
<script>fetch('/api').then(() => {const x = new XMLHttpRequest(); x.open('GET', '/xhr'); x.onload = () => fetch('/post', {method: 'POST', body: 'a'}).then(() => setTimeout(() => location.replace('/next?x=1'), 100)); x.send()})</script>`,
		"/next":     `<!doctype html><a id=a href="/scripted">c</a><script>setTimeout(() => document.getElementById('a').click(), 100)</script>`,
		"/scripted": `<!doctype html><style>a{display:block;height:200px}</style><a href="/clicked">c</a>`,
		"/clicked":  `<!doctype html><title>done</title>`,
		"/frame":    `<!doctype html>frame`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		io.ReadAll(r.Body)
		if r.URL.Path == "/start" {
			w.Header().Set("Accept-CH", "Sec-CH-UA-Platform-Version, Sec-CH-UA-Full-Version-List, Sec-CH-UA-Arch, Sec-CH-UA-Model, Sec-CH-UA-Bitness, Sec-CH-UA-WoW64, Sec-CH-Prefers-Color-Scheme")
		}
		if p, ok := pages[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, p)
		}
	}))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/start")
	until(t, b, &s, "/scripted")
	step(b, click(100, float64(b.barH())+50)...)
	until(t, b, &s, "/clicked")
	for _, p := range []string{"/c.css", "/s.js", "/m.js", "/i.png", "/f.woff2", "/frame"} {
		until(t, b, &s, p)
	}

	platformVersion, _ := js.PlatformVersion()
	low := map[string]string{
		"sec-ch-ua":          `"Google Chrome";v="143", "Chromium";v="143", "Not A(Brand";v="24"`,
		"sec-ch-ua-mobile":   "?0",
		"sec-ch-ua-platform": `"` + js.UAPlatform() + `"`,
	}
	high := map[string]string{
		"sec-ch-ua-full-version-list": `"Google Chrome";v="143.0.7499.169", "Chromium";v="143.0.7499.169", "Not A(Brand";v="24.0.0.0"`,
		"sec-ch-ua-platform-version":  `"` + platformVersion + `"`,
		"sec-ch-ua-arch":              `"` + js.Arch() + `"`,
		"sec-ch-ua-bitness":           `"` + js.Bitness() + `"`,
		"sec-ch-ua-model":             `""`,
		"sec-ch-ua-wow64":             "?0",
		"sec-ch-prefers-color-scheme": "light",
	}
	doc := "text/html,application/xhtml+xml,application/xml;q=0.9,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7"
	start := srv.URL + "/start"
	for _, c := range []struct {
		path  string
		hints map[string]string
		want  map[string]string
	}{
		{"/start", nil, map[string]string{"Upgrade-Insecure-Requests": "1", "Accept": doc,
			"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-User": "?1", "Sec-Fetch-Dest": "document"}},
		{"/c.css", high, map[string]string{"Accept": "text/css,*/*;q=0.1", "Referer": start,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "style"}},
		{"/s.js", high, map[string]string{"Accept": "*/*", "Referer": start,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "script"}},
		{"/m.js", high, map[string]string{"Accept": "*/*", "Referer": start, "Origin": srv.URL,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "script"}},
		{"/i.png", high, map[string]string{"Accept": "image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8", "Referer": start,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image"}},
		{"/frame", high, map[string]string{"Upgrade-Insecure-Requests": "1", "Accept": doc, "Referer": start,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}},
		{"/f.woff2", high, map[string]string{"Accept": "*/*", "Referer": start, "Origin": srv.URL,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "font"}},
		{"/api", high, map[string]string{"Accept": "*/*", "Referer": start,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}},
		{"/xhr", high, map[string]string{"Accept": "*/*", "Referer": start,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}},
		{"/post", high, map[string]string{"Accept": "*/*", "Referer": start, "Origin": srv.URL,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}},
		{"/next?x=1", high, map[string]string{"Upgrade-Insecure-Requests": "1", "Accept": doc, "Referer": start,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}},
		{"/scripted", high, map[string]string{"Upgrade-Insecure-Requests": "1", "Accept": doc, "Referer": srv.URL + "/next?x=1",
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}},
		{"/clicked", high, map[string]string{"Upgrade-Insecure-Requests": "1", "Accept": doc, "Referer": srv.URL + "/scripted",
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-User": "?1", "Sec-Fetch-Dest": "document"}},
	} {
		hs := s.get(c.path)
		if len(hs) != 1 {
			t.Errorf("%s: %d requests, want 1", c.path, len(hs))
			continue
		}
		want := map[string]string{"Accept-Encoding": "gzip, deflate, br, zstd", "Accept-Language": js.AcceptLanguage(js.Languages())}
		for _, m := range []map[string]string{low, c.hints, c.want} {
			for k, v := range m {
				want[k] = v
			}
		}
		checkHeaders(t, c.path, hs[0], want)
	}
}

// TestFetchSite checks Sec-Fetch-Site across origins and redirects: same
// site for another port of the host, cross-site once a redirect has been
// to another site, and no Fetch metadata or client hints to a URL that is
// not potentially trustworthy.
func TestFetchSite(t *testing.T) {
	var s sentHeaders
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		if r.URL.Path == "/hop" {
			// The fetch goes on from another origin only if CORS lets it.
			w.Header().Set("Access-Control-Allow-Origin", "*")
			http.Redirect(w, r, "http://localhost:"+r.URL.Query().Get("port")+"/back", http.StatusFound)
		}
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<!doctype html><img src="`+other.URL+`/img"><script>fetch('/away')</script>`)
		case "/away":
			http.Redirect(w, r, other.URL+"/hop?port="+strings.TrimPrefix(other.URL, "http://127.0.0.1:"), http.StatusFound)
		}
	}))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	until(t, b, &s, "/img")
	until(t, b, &s, "/back")
	for path, site := range map[string]string{"/img": "same-site", "/away": "same-origin", "/hop?port=" + strings.TrimPrefix(other.URL, "http://127.0.0.1:"): "same-site", "/back": "cross-site"} {
		if hs := s.get(path); len(hs) != 1 || hs[0].Get("Sec-Fetch-Site") != site || hs[0].Get("sec-ch-ua") == "" {
			t.Errorf("%s: %v, want Sec-Fetch-Site %s and sec-ch-ua", path, hs, site)
		}
	}
	if !trustworthy(mustParse(t, "http://localhost:1/")) || trustworthy(mustParse(t, "http://example.com/")) || !trustworthy(mustParse(t, "https://example.com/")) {
		t.Error("trustworthy: wrong for localhost, http or https")
	}
	h := http.Header{}
	n := &network{hints: &clientHints{}, jar: cookies.New()}
	r := &Request{URL: "http://example.com/"}
	req, _, err := n.request(newFlight(r, mustParse(t, r.URL)), mustParse(t, r.URL))
	if err != nil {
		t.Fatal(err)
	}
	for k := range req.Header {
		if l := strings.ToLower(k); strings.HasPrefix(l, "sec-") {
			h[k] = req.Header[k]
		}
	}
	if len(h) != 0 {
		t.Errorf("to plain http: %v, want no Fetch metadata or client hints", h)
	}
}

// TestCriticalHints checks that a page whose response names in Critical-CH
// a hint it asks for in Accept-CH that its request left out is asked for
// again with it, once, as Chrome does.
func TestCriticalHints(t *testing.T) {
	var s sentHeaders
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		w.Header().Set("Accept-CH", "Sec-CH-UA-Arch, Sec-CH-UA-Model")
		w.Header().Set("Critical-CH", "Sec-CH-UA-Arch")
		io.WriteString(w, `<!doctype html><title>crit</title>`)
	}))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	step(b)
	hs := s.get("/")
	if len(hs) != 2 || hs[0].Get("sec-ch-ua-arch") != "" || hs[1].Get("sec-ch-ua-arch") == "" || hs[1].Get("sec-ch-ua-model") == "" {
		t.Errorf("requests %v, want one without sec-ch-ua-arch, then one with it and sec-ch-ua-model", hs)
	}
	if title := docTitle(t, b); title != "crit" {
		t.Errorf("title %q", title)
	}
}

// TestContentCoding checks that responses compressed with gzip, deflate,
// as zlib wraps it or raw, Brotli or Zstandard, as the browser's
// Accept-Encoding offers, are decoded.
func TestContentCoding(t *testing.T) {
	br, err := os.ReadFile("../brotli/testdata/hello.br")
	if err != nil {
		t.Fatal(err)
	}
	hello, err := brotli.DecodeAll(br, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	zst, err := os.ReadFile("../zstd/testdata/hello.zst")
	if err != nil {
		t.Fatal(err)
	}
	var gz, zl, raw bytes.Buffer
	g := gzip.NewWriter(&gz)
	g.Write([]byte(`<!doctype html><title>gz</title><script>Promise.all(['/br', '/zlib', '/raw', '/zst'].map(u => fetch(u).then(r => r.text()))).then(t => document.title = JSON.stringify(t))</script>`))
	g.Close()
	z := zlib.NewWriter(&zl)
	z.Write([]byte("zlib text"))
	z.Close()
	f, _ := flate.NewWriter(&raw, flate.BestCompression)
	f.Write([]byte("raw text"))
	f.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, coding := map[string][]byte{"/": gz.Bytes(), "/br": br, "/zlib": zl.Bytes(), "/raw": raw.Bytes(), "/zst": zst}[r.URL.Path],
			map[string]string{"/": "gzip", "/br": "br", "/zlib": "deflate", "/raw": "deflate", "/zst": "zstd"}[r.URL.Path]
		w.Header().Set("Content-Encoding", coding)
		w.Write(body)
	}))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	want, _ := json.Marshal([]string{string(hello), "zlib text", "raw text", string(hello)})
	step(b)
	for end := time.Now().Add(5 * time.Second); docTitle(t, b) == "gz" && time.Now().Before(end); {
		step(b)
		b.rt.Advance(10 * time.Millisecond)
	}
	if title := docTitle(t, b); title != strings.Join(strings.Fields(string(want)), " ") {
		t.Errorf("title %q, want %s", title, want)
	}
}

func mustParse(t *testing.T, s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestDeviceHints checks the device, viewport and network client hints an
// origin asks for in Accept-CH, sent as Chrome 143 sends them, under both
// their names and their legacy ones, with a page's requests and its
// origin's navigations.
func TestDeviceHints(t *testing.T) {
	var s sentHeaders
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		w.Header().Set("Accept-CH", "Device-Memory, DPR, Viewport-Width, RTT, Downlink, ECT, Sec-CH-Device-Memory, Sec-CH-DPR, Sec-CH-Viewport-Width, Sec-CH-Viewport-Height")
		if r.URL.Path == "/" {
			io.WriteString(w, `<!doctype html><script src="/s.js"></script><script>setTimeout(() => location.replace('/next'), 50)</script>`)
		}
	}))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	until(t, b, &s, "/next")
	ect, rtt, downlink := js.NetworkQuality("127.0.0.1")
	mem := strconv.FormatFloat(js.DeviceMemory(), 'f', -1, 64)
	want := map[string]string{
		"device-memory": mem, "sec-ch-device-memory": mem, "dpr": "1", "sec-ch-dpr": "1",
		"viewport-width": "640", "sec-ch-viewport-width": "640", "sec-ch-viewport-height": strconv.Itoa(300 - b.barH()),
		"rtt": strconv.Itoa(rtt), "downlink": strconv.FormatFloat(downlink, 'f', -1, 64), "ect": ect,
	}
	for _, path := range []string{"/", "/s.js", "/next"} {
		hs := s.get(path)
		if len(hs) != 1 {
			t.Fatalf("%s: %d requests, want 1", path, len(hs))
		}
		for k, v := range want {
			if got := hs[0].Get(k); path == "/" && got != "" {
				t.Errorf("/: %s: %q before the origin asked for it", k, got)
			} else if path != "/" && got != v {
				t.Errorf("%s: %s: %q, want %q", path, k, got, v)
			}
		}
	}
}
