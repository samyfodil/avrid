package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestCanvasTaintChrome checks which images, canvases, bitmaps and
// patterns leave a canvas origin-clean, and what reading a tainted one
// back and uploading one to WebGL or WebGPU throw, against what Chrome
// 143 gives for testdata/taint/page.html: images of the page's origin,
// of others, with and without CORS, through redirects, and SVG images
// with and without a foreignObject, and what drawing an image that is
// broken throws.
func TestCanvasTaintChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/taint/taint.want")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("testdata/taint/page.html")
	if err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	const (
		svgFO    = `<svg xmlns="http://www.w3.org/2000/svg" width="2" height="2"><foreignObject width="2" height="2"><div xmlns="http://www.w3.org/1999/xhtml">x</div></foreignObject></svg>`
		svgPlain = `<svg xmlns="http://www.w3.org/2000/svg" width="2" height="2"><rect width="2" height="2" fill="red"/></svg>`
	)
	svgData := func(s string) string {
		return "data:image/svg+xml," + strings.ReplaceAll(url.PathEscape(s), ":", "%3A")
	}
	svg := map[string]string{"": svgPlain, "1": svgFO,
		"nested": `<svg xmlns="http://www.w3.org/2000/svg" width="2" height="2"><image width="2" height="2" href="` + svgData(svgFO) + `"/></svg>`,
		"nplain": `<svg xmlns="http://www.w3.org/2000/svg" width="2" height="2"><image width="2" height="2" href="` + svgData(svgPlain) + `"/></svg>`,
		"fe":     `<svg xmlns="http://www.w3.org/2000/svg" width="2" height="2"><filter id="f"><feImage href="` + svgData(svgFO) + `"/></filter><rect width="2" height="2" filter="url(#f)"/></svg>`,
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		q := r.URL.Query()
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
		case "/bad.png":
			send(200, "image/png", []byte("xx"))
			return
		case "/drop":
			if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
				c.Close()
			}
			return
		}
		hs := w.Header()
		if acao, ok := q["acao"]; ok {
			v := acao[0]
			if v == "echo" {
				v = r.Header.Get("Origin")
			}
			hs.Set("Access-Control-Allow-Origin", v)
		}
		if v := q.Get("acac"); v != "" {
			hs.Set("Access-Control-Allow-Credentials", v)
		}
		if to := q.Get("to"); to != "" {
			hs.Set("Location", to)
			send(302, "", nil)
			return
		}
		if q.Get("slow") != "" {
			time.Sleep(300 * time.Millisecond)
		}
		if r.URL.Path == "/s.svg" {
			send(200, "image/svg+xml", []byte(svg[q.Get("fo")]))
			return
		}
		send(200, "image/png", png)
	})
	s1, s2 := httptest.NewServer(handler), httptest.NewServer(handler)
	defer s1.Close()
	defer s2.Close()
	_, P, _ := net.SplitHostPort(s1.Listener.Addr().String())
	_, Q, _ := net.SplitHostPort(s2.Listener.Addr().String())
	norm := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, P, "P"), Q, "Q") }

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
	var mu sync.Mutex
	var con []string
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		con = append(con, m.Level+" "+norm(m.Text))
		mu.Unlock()
	})
	if _, err := p.Goto(ctx, "http://127.0.0.1:"+P+"/?q="+Q, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	sections := wantSections(want)
	for _, phase := range []string{"taint", "broken", "gl", "gpu"} {
		v, err := p.Evaluate(ctx, phase+"()", nil)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		if err := json.Unmarshal(v, &lines); err != nil {
			t.Fatalf("%s: %s", phase, v)
		}
		for i := range lines {
			lines[i] = norm(lines[i])
		}
		checkLines(t, phase, lines, sections[phase])
		if phase == "taint" {
			mu.Lock()
			checkLines(t, phase+" console", con, sections[phase+" console"])
			mu.Unlock()
		}
	}
}

// wantSections are the sections of a .want file a Chrome recorder wrote:
// a line "name [", the section's lines each indented by a space, and
// "]".
func wantSections(want []byte) map[string][]string {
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
	return sections
}

// checkLines checks section name's lines got against want, line by line.
func checkLines(t *testing.T, name string, got, want []string) {
	t.Helper()
	for i := range max(len(got), len(want)) {
		var a, b string
		if i < len(got) {
			a = got[i]
		}
		if i < len(want) {
			b = want[i]
		}
		if a != b {
			t.Errorf("%s, line %d:\n got %q\nwant %q", name, i+1, a, b)
		}
	}
}
