package browser

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestPopupChrome has a page open popups, as window.open, links and forms
// do, and the popups and it post each other messages, navigate and close
// each other, as testdata/popup.want has Chrome 143 do through Playwright
// 1.58 (zz_loc/popup/want.mjs): the popup events, each page's URL, window
// name, opener, history length and the messages it got, and what the
// server is asked for, from which page.
func TestPopupChrome(t *testing.T) {
	const doc = `<!doctype html><title>%s</title><a id=x href=/w2 target=x>x</a><a id=b href=/w3 target=_blank>b</a><a id=o href=/w9 target=_blank rel=opener>o</a><a id=n href=/w10 target=nn>n</a>
<form id=f action=/w11 target=_blank><input name=q value=1></form><form id=g method=post action=/w12 target=x><input name=q value=2></form>
<script>window.log = []; addEventListener('message', e => log.push('message ' + JSON.stringify(e.data) + ' src=' + (e.source === window.opener ? 'opener' : e.source === window.w ? 'w' : 'other') + ' origin=' + (e.origin === location.origin)));</script>`
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(404)
			return
		}
		body, _ := io.ReadAll(r.Body)
		l := r.Method + " " + r.URL.RequestURI()
		if len(body) > 0 {
			l += " " + string(body)
		}
		ref := "-"
		if u, err := url.Parse(r.Referer()); err == nil && r.Referer() != "" {
			ref = u.Path
		}
		mu.Lock()
		seen = append(seen, l+" ref="+ref)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, strings.Replace(doc, "%s", strings.TrimPrefix(r.URL.Path, "/"), 1))
	}))
	defer srv.Close()
	raw, err := os.ReadFile("testdata/popup/steps.json")
	if err != nil {
		t.Fatal(err)
	}
	var steps []struct {
		Name, JS string
		On       int
	}
	if err := json.Unmarshal(raw, &steps); err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	page, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	path := func(p *Page) string {
		u, err := p.URL(ctx)
		if err != nil {
			return "error " + err.Error()
		}
		return strings.TrimPrefix(u, srv.URL)
	}
	var events []string
	pages := []*Page{page}
	if err := c.OnPage(func(p *Page) {
		mu.Lock()
		defer mu.Unlock()
		if p != page {
			pages = append(pages, p)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := page.OnPopup(func(p *Page) {
		l := "popup " + path(p)
		mu.Lock()
		defer mu.Unlock()
		events = append(events, l)
	}); err != nil {
		t.Fatal(err)
	}
	const state = `JSON.stringify([location.pathname + location.search, window.name, window.opener === null ? null : 'win', history.length, log])`
	// snapshot is a step's lines, without taking what it reads: the popup
	// events, each page's state, and what the server was asked for, with
	// how many of each page's messages, events and requests it holds.
	snapshot := func(head string) (lines []string, logs []int, nev, nseen int) {
		mu.Lock()
		evs, ps, asked := slices.Clone(events), slices.Clone(pages), slices.Clone(seen)
		mu.Unlock()
		nev, nseen = len(evs), len(asked)
		lines = []string{head}
		slices.Sort(evs)
		for _, e := range evs {
			lines = append(lines, "  "+e)
		}
		for i, p := range ps {
			l, n := "closed", 0
			if !p.IsClosed() {
				v, err := p.Evaluate(ctx, state, nil)
				var st []json.RawMessage
				var msgs []string
				if err != nil {
					l = "error " + err.Error()
				} else if err := json.Unmarshal(v, &l); err != nil {
					t.Fatal(err)
				} else if json.Unmarshal([]byte(l), &st) == nil && len(st) == 5 && json.Unmarshal(st[4], &msgs) == nil {
					n = len(msgs)
				}
			}
			if i > 0 && p.opener == page {
				l += " opener=0"
			}
			logs = append(logs, n)
			lines = append(lines, "  ["+string(rune('0'+i))+"] "+l)
		}
		slices.Sort(asked)
		for _, l := range asked {
			lines = append(lines, "  seen "+l)
		}
		return
	}
	raw, err = os.ReadFile("testdata/popup.want")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if _, err := page.Goto(ctx, srv.URL+"/a", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	seen = nil
	mu.Unlock()
	var out []string
	for _, s := range steps {
		mu.Lock()
		ps := slices.Clone(pages)
		mu.Unlock()
		on := page
		if s.On < 0 {
			for _, p := range ps {
				if !p.IsClosed() {
					on = p
				}
			}
		} else {
			on = ps[s.On]
		}
		res := ""
		if v, err := on.Evaluate(ctx, "("+s.JS+")()", nil); err != nil {
			res = "error " + strings.SplitN(err.Error(), "\n", 2)[0]
		} else {
			res = string(v)
			if res == "" {
				res = "undefined"
			}
		}
		// What a step sets off, popups, navigations and messages, takes a
		// slow run longer, so the step's state is read again until it is
		// Chrome's, for a while, before it is taken.
		time.Sleep(600 * time.Millisecond)
		var lines []string
		var logs []int
		var nev, nseen int
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			lines, logs, nev, nseen = snapshot(s.Name + " -> " + res)
			if i := len(out); i+len(lines) <= len(want) && slices.Equal(lines, want[i:i+len(lines)]) &&
				(i+len(lines) == len(want) || !strings.HasPrefix(want[i+len(lines)], "  ")) || time.Now().After(end) {
				break
			}
		}
		out = append(out, lines...)
		mu.Lock()
		events, seen = events[nev:], seen[nseen:]
		ps = slices.Clone(pages)
		mu.Unlock()
		for i, n := range logs {
			if n > 0 && !ps[i].IsClosed() {
				if _, err := ps[i].Evaluate(ctx, "n => { log.splice(0, n); }", n); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	compareLines(t, "popup", strings.Join(out, "\n")+"\n")
}
