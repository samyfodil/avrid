package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestReferrerPolicyChrome checks the Referer of each request, the
// document.referrer of each document and the errors logged to the
// console, in the order they are logged, against Chrome 143 through
// Playwright 1.58, by referrer policy: the document's, from its
// Referrer-Policy header, the last it knows of a list, none from one with
// a token it cannot read, logged before its scripts run, or from <meta
// name=referrer>, one token, its legacy keywords too, as it is put in the
// document or changed, which an image a script makes goes by once the
// script is done, and inherited by a srcdoc frame; an element's
// referrerpolicy and rel=noreferrer, on images, scripts, style sheets,
// links at the top and into frames, and frames, and a form's
// rel=noreferrer, which Chrome leaves alone; fetch's and Request's
// referrerPolicy and referrer, their errors, what they give back and how
// a Request made from another with options starts them over; the
// one a style sheet's own requests have, from its URL, by its
// Referrer-Policy header or the default one; the one module scripts'
// imports have, from the importing module's URL, and import()'s, from the
// URL of the external script that calls it and by its policy; and each
// hop's, from the Referer of the hop before, by the policy a redirect's
// Referrer-Policy header sets for the next hop, and the document.referrer
// of a document it leads to. Each page of testdata/refpolicy/pages.json is
// loaded in turn, with OTHER another origin on the same server.
func TestReferrerPolicyChrome(t *testing.T) {
	// Under the race detector a page's console messages take several times
	// as long to arrive.
	settle := 700 * time.Millisecond
	if underRace {
		settle = 3 * time.Second
	}
	src, err := os.ReadFile("testdata/refpolicy/pages.json")
	if err != nil {
		t.Fatal(err)
	}
	var pages map[string]struct{ Header, Body string }
	if err := json.Unmarshal(src, &pages); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen, logged []string
	var port string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/favicon.ico" {
			mu.Lock()
			seen = append(seen, strings.ReplaceAll(r.Host+r.URL.RequestURI()+" ref="+cmpOr(r.Header.Get("Referer"), "-"), port, "P"))
			mu.Unlock()
		}
		q := r.URL.Query()
		switch p := r.URL.Path; {
		case p == "/r":
			if rp := q.Get("rp"); rp != "" {
				w.Header().Set("Referrer-Policy", rp)
			}
			w.Header().Set("Location", q.Get("to"))
			w.WriteHeader(http.StatusFound)
		case strings.HasPrefix(p, "/pg/"):
			pg := pages[p[len("/pg/"):]]
			if pg.Header != "" {
				w.Header().Set("Referrer-Policy", pg.Header)
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, strings.ReplaceAll(pg.Body, "OTHER", "http://localhost:"+port))
		case strings.HasPrefix(p, "/n"):
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<script>fetch('/log?n=' + location.pathname + '&dr=' + encodeURIComponent(document.referrer))</script>`)
		case p == "/m":
			if rp := q.Get("rp"); rp != "" {
				w.Header().Set("Referrer-Policy", rp)
			}
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, q.Get("c"))
		case p == "/s.css":
			if rp := q.Get("rp"); rp != "" {
				w.Header().Set("Referrer-Policy", rp)
			}
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprintf(w, `%s{background:url(%s)}`, cmpOr(q.Get("s"), "div"), cmpOr(q.Get("i"), "sbg.png"))
		}
	}))
	defer srv.Close()
	port = srv.URL[strings.LastIndexByte(srv.URL, ':')+1:]
	p := newAutomatedOn(t, ContextOptions{}, srv)
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		logged = append(logged, strings.ReplaceAll("console "+m.Level+" "+m.Text, port, "P"))
		mu.Unlock()
	})
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range pages {
			if !yield(k) {
				return
			}
		}
	}) {
		if _, err := p.Goto(context.Background(), srv.URL+"/pg/"+name, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(settle)
	}
	mu.Lock()
	got := append(slices.Sorted(slices.Values(seen)), logged...)
	mu.Unlock()
	compareLines(t, "refpolicy", strings.Join(got, "\n"))
}
