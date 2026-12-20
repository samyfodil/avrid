package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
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
	preloadChrome(t, "fetchpreload", fetchPreloadPage)
}

// TestXHRPreloadChrome is TestFetchPreloadChrome for XHRs, asynchronous
// ones taking a preload's response and a synchronous one warned of
// (testdata/xhrpreload.want, recorded by zz_loc/xhrpreload.mjs).
func TestXHRPreloadChrome(t *testing.T) {
	preloadChrome(t, "xhrpreload", xhrPreloadPage)
}

func preloadChrome(t *testing.T, name, src string) {
	want, err := os.ReadFile("testdata/" + name + ".want")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	hits, modes := map[string]int{}, map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(src))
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
	if g, w := preloadOrder(strings.Join(got, "\n")), preloadOrder(strings.TrimSpace(string(want))); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}

const fetchPreloadPage = `<!doctype html><link rel=icon href="data:,"><link rel=preload as=fetch crossorigin href=/d1><link rel=preload as=fetch href=/d2><link rel=preload as=fetch crossorigin=use-credentials href=/d3>
<script>onload = async () => { for (const [u, o] of [['/d1', {}], ['/d2', {}], ['/d3', {credentials: 'include'}], ['/d1', {}]]) { const r = await fetch(u, o); console.log(u, r.status, r.headers.get('x-n'), r.headers.get('content-type'), await r.text()); } console.log('entries', performance.getEntriesByType('resource').map(e => e.name.replace(location.origin, '') + ':' + e.initiatorType).join(' ')); };</script>`

const xhrPreloadPage = `<!doctype html><link rel=icon href="data:,"><link rel=preload as=fetch crossorigin href=/d1><link rel=preload as=fetch href=/d2><link rel=preload as=fetch crossorigin=use-credentials href=/d3>
<script>const xhr = (u, sync, cred) => new Promise(res => { const x = new XMLHttpRequest(); x.open('GET', u, !sync); x.withCredentials = !!cred; x.onloadend = () => res(x); x.send(); if (sync) res(x); });
onload = async () => { for (const [u, sync, cred] of [['/d1', false], ['/d2', false], ['/d3', true, true], ['/d3', false, true], ['/d1', false]]) { const x = await xhr(u, sync, cred); console.log(u, sync ? 'sync' : 'async', x.status, x.getResponseHeader('x-n'), x.responseText); } console.log('entries', performance.getEntriesByType('resource').map(e => e.name.replace(location.origin, '') + ':' + e.initiatorType).join(' ')); };</script>`

// preloadOrder sorts the requests the preloads make, which avrid starts
// in no set order, and their resource timing entries, where Chrome's
// follow the document's.
func preloadOrder(s string) string {
	lines := strings.Split(s, "\n")
	i := 0
	for i < len(lines) && strings.HasPrefix(lines[i], "request ") && strings.HasSuffix(lines[i], " other") {
		i++
	}
	slices.Sort(lines[:i])
	for j, l := range lines {
		if e, ok := strings.CutPrefix(l, "console entries "); ok {
			f := strings.Fields(e)
			n := 0
			for n < len(f) && strings.HasSuffix(f[n], ":link") {
				n++
			}
			slices.Sort(f[:n])
			lines[j] = "console entries " + strings.Join(f, " ")
		}
	}
	return strings.Join(lines, "\n")
}
