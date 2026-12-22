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

// TestSheetAgainChrome has a page link five style sheets, each with other
// cache headers, then once loaded link each again, and compares the
// sheets the new links get and what the server was asked with Chrome
// 143's (testdata/sheetagain.want, recorded by zz_loc/sheetagain.mjs):
// each is fetched again but the one still fresh, which the HTTP cache
// answers.
func TestSheetAgainChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/sheetagain.want")
	if err != nil {
		t.Fatal(err)
	}
	cc := map[string]string{"/nostore.css": "no-store", "/nocache.css": "no-cache", "/none.css": "", "/fresh.css": "max-age=60", "/zero.css": "max-age=0"}
	urls := []string{"/nostore.css", "/nocache.css", "/none.css", "/fresh.css", "/zero.css"}
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			var links strings.Builder
			for _, u := range urls {
				links.WriteString("<link rel=stylesheet href=" + u + ">")
			}
			list, _ := json.Marshal(urls)
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><link rel=icon href="data:,">` + links.String() + `<div id=d>x</div>
<script>onload = () => setTimeout(() => { for (const u of ` + string(list) + `) { const l = document.createElement('link'); l.rel = 'stylesheet'; l.href = u; l.onload = () => console.log('again', u, l.sheet.cssRules[0].cssText); document.head.append(l); } }, 100);</script>`))
			return
		}
		mu.Lock()
		hits[r.URL.Path]++
		n := hits[r.URL.Path]
		mu.Unlock()
		w.Header().Set("Content-Type", "text/css")
		if c := cc[r.URL.Path]; c != "" {
			w.Header().Set("Cache-Control", c)
		}
		w.Write([]byte("#d { --n: " + strconv.Itoa(n) + "; }"))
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
	var got []string
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, "console "+m.Text)
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	slices.Sort(got)
	h, _ := json.Marshal(hits)
	got = append(got, "hits "+string(h))
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}

// TestSheetImportAgainChrome links a no-store style sheet and sheets that
// @import a no-store one and one with no cache headers, links each again
// before the load event and after, and compares what the new links get
// and what the server was asked with Chrome 143's
// (testdata/sheetimport.want, recorded by zz_loc/sheetimport.mjs): a
// no-store sheet is fetched each time it is asked for, and the other
// again once the load event fired. A link's load event waits for its
// imports, whatever their media, and is an error event if one failed.
func TestSheetImportAgainChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/sheetimport.want")
	if err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile("testdata/sheetimport.html")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write(html)
			return
		}
		mu.Lock()
		hits[p]++
		n := hits[p]
		mu.Unlock()
		if p == "/missing.css" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "text/css")
		if p == "/ns.css" || p == "/i.css" {
			w.Header().Set("Cache-Control", "no-store")
		}
		switch {
		case p == "/bad.css":
			w.Write([]byte(`@import "/missing.css";`))
		case p == "/media.css":
			w.Write([]byte(`@import "/m.css" print;`))
		case strings.HasPrefix(p, "/impc"):
			w.Write([]byte(`@import "/c.css";`))
		case strings.HasPrefix(p, "/imp"):
			w.Write([]byte(`@import "/i.css";`))
		default:
			w.Write([]byte("#a { order: " + strconv.Itoa(n) + "; }"))
		}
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
	var got []string
	p.OnConsole(func(m ConsoleMessage) {
		if m.Level != "log" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, "console "+m.Text)
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	slices.Sort(got)
	h, _ := json.Marshal(hits)
	got = append(got, "hits "+string(h))
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}

// TestSheetKeptOverCollection has a page link a style sheet, then make
// and drop nodes after load until the document is collected, which
// moves the link's node: the sheet stays the link's first load, and is
// not fetched again.
func TestSheetKeptOverCollection(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><link rel=icon href="data:,"><link rel=stylesheet href=/a.css><div id=d>x</div>
<script>onload = () => { let n = 0; const step = () => { const b = document.createElement('div'); for (let i = 0; i < 5000; i++) b.append(document.createElement('span')); document.body.append(b); b.remove(); if (++n < 40) requestAnimationFrame(step); else console.log('done', getComputedStyle(d).getPropertyValue('--n')); }; requestAnimationFrame(step); };</script>`))
			return
		}
		mu.Lock()
		hits++
		n := hits
		mu.Unlock()
		w.Header().Set("Content-Type", "text/css")
		w.Write([]byte("#d { --n: " + strconv.Itoa(n) + "; }"))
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
	done := make(chan string, 1)
	p.OnConsole(func(m ConsoleMessage) {
		if strings.HasPrefix(m.Text, "done") {
			done <- m.Text
		}
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	wait := 30 * time.Second
	if underRace {
		wait = 2 * time.Minute
	}
	select {
	case msg := <-done:
		if msg != "done 1" {
			t.Errorf("got %q, want the first load's sheet", msg)
		}
	case <-time.After(wait):
		t.Fatal("the page never finished")
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Errorf("the sheet was fetched %d times, want once", hits)
	}
}
