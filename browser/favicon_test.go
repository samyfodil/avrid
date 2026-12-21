package browser

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFaviconChrome loads pages that name favicons, or none, and checks
// what avrid fetches of them once each has loaded, as Chrome 143 does
// (zz_loc/favicon.mjs): the icons the head's links name, last first, best
// first by their sizes, one at a time until the next could be no better
// than the best fetched; /favicon.ico for a page that names none, asked
// for no more once the server has none, by any context; again as the
// icons or the URL change. Each is a request of type other and a resource
// timing entry, a favicon.ico's kept from the request events.
func TestFaviconChrome(t *testing.T) {
	pngOf := func(n int) []byte {
		m := image.NewNRGBA(image.Rect(0, 0, n, n))
		for i := range m.Pix {
			m.Pix[i] = 0xff
		}
		m.Set(0, 0, color.NRGBA{R: 0xff, A: 0xff})
		var b bytes.Buffer
		png.Encode(&b, m)
		return b.Bytes()
	}
	ico := func(sizes ...int) []byte {
		var head, body bytes.Buffer
		binary.Write(&head, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
		off := 6 + 16*len(sizes)
		for _, n := range sizes {
			d := pngOf(n)
			binary.Write(&head, binary.LittleEndian, struct {
				W, H, C, R uint8
				P, B       uint16
				N, O       uint32
			}{uint8(n), uint8(n), 0, 0, 1, 32, uint32(len(d)), uint32(off)})
			off += len(d)
			body.Write(d)
		}
		return append(head.Bytes(), body.Bytes()...)
	}
	images := map[string][]byte{"/p1.png": pngOf(1), "/p16.png": pngOf(16), "/p32.png": pngOf(32), "/i1632.ico": ico(16, 32)}
	pages := map[string]string{
		"/plain":  "x",
		"/two16":  `<link rel=icon href="/p16.png?a"><link rel=icon href="/p16.png?b">x`,
		"/ico":    `<link rel=icon href="/p1.png?c"><link rel=icon href="/i1632.ico">x`,
		"/sized":  `<link rel=icon href="/p16.png?s" sizes="16x16"><link rel=icon href="/p32.png?s" sizes="32x32 any">x`,
		"/sized2": `<link rel=icon href="/p16.png?t" sizes="16x16"><link rel=icon href="/p32.png?t" sizes="32x32">x`,
		"/rels":   `<link rel="shortcut icon" href="/p1.png?r1"><link rel=apple-touch-icon href="/p1.png?r2"><link rel="icon apple-touch-icon" href="/p1.png?r3"><link rel=ICON href="/p1.png?r4">x`,
		"/svg":    `<link rel=icon href="/p16.png?v"><link rel=icon href="/c.svg">x`,
		"/media":  `<link rel=icon href="/p1.png?m1" media="print"><link rel=icon href="/p1.png?m2" media="screen">x`,
		"/body":   `<link rel=icon href="/p1.png?b1"><body><link rel=icon href="/p1.png?b2">x`,
		"/dyn":    `<link rel=icon href="/p1.png?d1"><script>onload=()=>setTimeout(()=>{const l=document.createElement("link");l.rel="icon";l.href="/p1.png?d2";document.head.append(l)},300)</script>x`,
		"/hash":   `<link rel=icon href="/p1.png?h"><script>onload=()=>setTimeout(()=>{location.hash="x"},300)</script>x`,
		"/gone":   `<link rel=icon href="/missing.png">x`,
		"/text":   `<link rel=icon href="/text.png"><link rel=icon href="/p1.png?after">x`,
	}
	var mu sync.Mutex
	var server []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s, ok := pages[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(s))
			return
		}
		ref := "noref"
		if r.Header.Get("Referer") != "" {
			ref = "ref"
		}
		mu.Lock()
		server = append(server, fmt.Sprintf("server %s %s %s %s", r.URL.RequestURI(), r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Mode"), ref))
		mu.Unlock()
		switch r.URL.Path {
		case "/favicon.ico", "/missing.png":
			w.WriteHeader(http.StatusNotFound)
		case "/c.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`))
		case "/text.png":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("not an image"))
		default:
			w.Header().Set("Content-Type", "image/png")
			w.Write(images[r.URL.Path])
		}
	}))
	ctx := context.Background()
	first := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	var out, reqs []string
	open := func(p *Page) {
		p.OnRequest(func(q *Request) {
			if q.ResourceType() != "document" {
				mu.Lock()
				reqs = append(reqs, "request "+strings.TrimPrefix(q.URL, srv.URL)+" "+q.ResourceType())
				mu.Unlock()
			}
		})
		p.OnConsole(func(m ConsoleMessage) {
			mu.Lock()
			reqs = append(reqs, "console "+m.Level+" "+m.Text)
			mu.Unlock()
		})
	}
	visit := func(p *Page, name string) {
		out = append(out, "== "+name)
		mu.Lock()
		server, reqs = nil, nil
		mu.Unlock()
		if _, err := p.Goto(ctx, srv.URL+"/"+name, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(800 * time.Millisecond)
		v, err := p.Evaluate(ctx, `performance.getEntriesByType('resource').map(e => new URL(e.name).pathname + new URL(e.name).search + ':' + e.initiatorType + ':' + e.responseStatus).join(' ')`, nil)
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		slices.Sort(reqs)
		out = append(out, server...)
		out = append(out, reqs...)
		mu.Unlock()
		var timing string
		if err := json.Unmarshal(v, &timing); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.TrimSpace("timing "+timing))
	}
	open(first)
	for _, name := range []string{"plain", "plain", "two16", "ico", "sized", "sized2", "rels", "svg", "media", "body", "dyn", "hash", "gone", "gone", "text"} {
		visit(first, name)
	}
	c, err := first.c.b.NewContext(ContextOptions{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	open(p)
	visit(p, "plain")
	got := strings.Join(out, "\n")
	want := strings.TrimSpace(`
== plain
server /favicon.ico image no-cors ref
console error Failed to load resource: the server responded with a status of 404 (Not Found)
timing /favicon.ico:other:404
== plain
timing
== two16
server /p16.png?b image no-cors ref
server /p16.png?a image no-cors ref
request /p16.png?a other
request /p16.png?b other
timing /p16.png?b:other:200 /p16.png?a:other:200
== ico
server /i1632.ico image no-cors ref
request /i1632.ico other
timing /i1632.ico:other:200
== sized
server /p32.png?s image no-cors ref
request /p32.png?s other
timing /p32.png?s:other:200
== sized2
server /p32.png?t image no-cors ref
request /p32.png?t other
timing /p32.png?t:other:200
== rels
server /p1.png?r4 image no-cors ref
server /p1.png?r1 image no-cors ref
request /p1.png?r1 other
request /p1.png?r4 other
timing /p1.png?r4:other:200 /p1.png?r1:other:200
== svg
server /c.svg image no-cors ref
server /p16.png?v image no-cors ref
request /c.svg other
request /p16.png?v other
timing /c.svg:other:200 /p16.png?v:other:200
== media
server /p1.png?m2 image no-cors ref
request /p1.png?m2 other
timing /p1.png?m2:other:200
== body
server /p1.png?b1 image no-cors ref
request /p1.png?b1 other
timing /p1.png?b1:other:200
== dyn
server /p1.png?d1 image no-cors ref
server /p1.png?d2 image no-cors ref
server /p1.png?d1 image no-cors ref
request /p1.png?d1 other
request /p1.png?d1 other
request /p1.png?d2 other
timing /p1.png?d1:other:200 /p1.png?d2:other:200 /p1.png?d1:other:200
== hash
server /p1.png?h image no-cors ref
server /p1.png?h image no-cors ref
request /p1.png?h other
request /p1.png?h other
timing /p1.png?h:other:200 /p1.png?h:other:200
== gone
server /missing.png image no-cors ref
console error Failed to load resource: the server responded with a status of 404 (Not Found)
request /missing.png other
timing /missing.png:other:404
== gone
timing
== text
server /p1.png?after image no-cors ref
server /text.png image no-cors ref
request /p1.png?after other
request /text.png other
timing /p1.png?after:other:200 /text.png:other:200
== plain
timing`)
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestFaviconHiddenChrome checks that what a page asks for at a
// favicon.ico, its favicon or an image or a fetch, is kept from the
// request events, and while routes are set fails, without asking the
// server, as with Playwright and Chrome 143 (zz_loc/favicon-hidden.mjs).
func TestFaviconHiddenChrome(t *testing.T) {
	var mu sync.Mutex
	var out []string
	note := func(s string) {
		mu.Lock()
		out = append(out, s)
		mu.Unlock()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note("server " + r.URL.Path)
		if strings.HasPrefix(r.URL.Path, "/page") {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<img src="/x/favicon.ico"><script>fetch('/y/favicon.ico').then(r=>console.log('fetch '+r.status),e=>console.log('fetch err '+e))</script>`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	ctx := context.Background()
	first := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	var got []string
	for _, routed := range []bool{false, true} {
		p := first
		if routed {
			c, err := first.c.b.NewContext(ContextOptions{Width: 800, Height: 600})
			if err != nil {
				t.Fatal(err)
			}
			if p, err = c.NewPage(); err != nil {
				t.Fatal(err)
			}
			if err := p.Route(ctx, Glob("**/*"), func(r *Route) {
				note("route " + strings.TrimPrefix(r.Request().URL, srv.URL))
				r.Continue()
			}); err != nil {
				t.Fatal(err)
			}
		}
		p.OnRequest(func(q *Request) { note("request " + strings.TrimPrefix(q.URL, srv.URL)) })
		p.OnRequestFailed(func(q *Request, err error) { note("failed " + strings.TrimPrefix(q.URL, srv.URL)) })
		p.OnConsole(func(m ConsoleMessage) { note("console " + m.Level + " " + m.Text) })
		mu.Lock()
		out = nil
		mu.Unlock()
		if _, err := p.Goto(ctx, fmt.Sprintf("%s/page%v", srv.URL, routed), GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(800 * time.Millisecond)
		v, err := p.Evaluate(ctx, `performance.getEntriesByType('resource').map(e => new URL(e.name).pathname + ':' + e.initiatorType + ':' + e.responseStatus).join(' ')`, nil)
		if err != nil {
			t.Fatal(err)
		}
		var timing string
		if err := json.Unmarshal(v, &timing); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		slices.Sort(out)
		got = append(got, fmt.Sprintf("== routed %v", routed))
		got = append(got, out...)
		mu.Unlock()
		got = append(got, "timing "+timing)
	}
	want := `== routed false
console error Failed to load resource: the server responded with a status of 404 (Not Found)
console error Failed to load resource: the server responded with a status of 404 (Not Found)
console error Failed to load resource: the server responded with a status of 404 (Not Found)
console log fetch 404
request /pagefalse
server /favicon.ico
server /pagefalse
server /x/favicon.ico
server /y/favicon.ico
timing /x/favicon.ico:img:404 /y/favicon.ico:fetch:404 /favicon.ico:other:404
== routed true
console log fetch err TypeError: Failed to fetch
request /pagetrue
route /pagetrue
server /pagetrue
timing /x/favicon.ico:img:0 /y/favicon.ico:fetch:0`
	if g := strings.Join(got, "\n"); g != want {
		t.Errorf("got\n%s\nwant\n%s", g, want)
	}
}
