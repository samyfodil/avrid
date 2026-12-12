package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestDocumentOpenChrome opens, writes and closes a loaded page's
// document from scripts, writes into it with no parser to take the
// write, and sets pages' content, as testdata/docopen.want has Chrome 143
// do through Playwright 1.58 (zz_loc/docopen.mjs): the document's URL,
// title, readiness, markup and history, the globals, listeners, event
// handlers and timers it keeps, the events it fires, what it asks the
// server for, and what Content gives.
func TestDocumentOpenChrome(t *testing.T) {
	const page0 = `<!doctype html><title>old</title><body class=b><p id=o>old</p>
<script>window.log = []; window.kept = 'g';
addEventListener('load', () => log.push('old window load'));
document.addEventListener('click', () => log.push('old doc click'));
window.onfocus = () => {};
setTimeout(() => log.push('old timer ' + document.title), 600);
</script>`
	const newDoc = `<title>new</title><p id=n>new</p><img src=/i.png><script>
log.push('inline ' + document.readyState + ' kept=' + window.kept);
document.addEventListener('readystatechange', () => log.push('rsc ' + document.readyState));
document.addEventListener('DOMContentLoaded', () => log.push('DCL'));
addEventListener('load', () => log.push('new window load ' + document.readyState));
addEventListener('pageshow', () => log.push('pageshow'));
</script>`
	var mu sync.Mutex
	var seen []string
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(404)
			return
		}
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/i.png" {
			w.Header().Set("Content-Type", "image/png")
			w.Write(png)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, page0)
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	const state = `() => JSON.stringify({url: location.href.replace(location.origin, ''), title: document.title, rs: document.readyState, len: history.length, kept: window.kept,
	html: document.documentElement?.outerHTML ?? null, onfocus: typeof window.onfocus, log: (window.log || []).splice(0)})`
	// quote is s as JSON.stringify writes it, < and > as they are.
	quote := func(s string) string {
		var b strings.Builder
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		if err := e.Encode(s); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	w := quote(newDoc)
	type step struct{ k, a string }
	var out []string
	run := func(name string, steps []step) {
		c, err := b.NewContext(ContextOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		for _, s := range steps {
			mu.Lock()
			seen = nil
			mu.Unlock()
			res := ""
			var err error
			switch s.k {
			case "goto":
				_, err = p.Goto(ctx, srv.URL+s.a, GotoOptions{})
			case "eval":
				_, err = p.Evaluate(ctx, s.a, nil)
			case "evalv":
				var v json.RawMessage
				v, err = p.Evaluate(ctx, s.a, nil)
				res = " -> " + string(v)
			case "click":
				err = p.Mouse().Click(ctx, 5, 5)
			case "setContent":
				err = p.SetContent(ctx, s.a, GotoOptions{})
			case "content":
				var html string
				if html, err = p.Content(ctx); err == nil {
					res = " -> " + quote(html)
				}
			case "wait":
				var ms int
				fmt.Sscan(s.a, &ms)
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}
			if err != nil {
				res = " -> error " + strings.SplitN(err.Error(), "\n", 2)[0]
			}
			time.Sleep(300 * time.Millisecond)
			a := s.a
			switch s.k {
			case "setContent":
				a = fmt.Sprint(len(s.a), " chars")
			case "click":
				a = "undefined"
			}
			out = append(out, fmt.Sprintf("%s %s %s%s", name, s.k, a, res))
			v, err := p.Evaluate(ctx, "("+state+")()", nil)
			if err != nil {
				t.Fatalf("%s %s: %v", name, s.k, err)
			}
			var st string
			if err := json.Unmarshal(v, &st); err != nil {
				t.Fatal(err)
			}
			out = append(out, "  "+st)
			mu.Lock()
			slices.Sort(seen)
			for _, l := range seen {
				out = append(out, "  seen "+l)
			}
			mu.Unlock()
		}
	}
	open := "document.open(); document.write(" + w + "); document.close()"
	run("open", []step{{"goto", "/p#f"}, {"eval", open}, {"click", ""}, {"wait", "700"}})
	run("openonly", []step{{"goto", "/p"}, {"eval", "document.open(); document.write(" + w + ")"}, {"evalv", "document.readyState"}, {"eval", "document.close()"}})
	run("write", []step{{"goto", "/p"}, {"eval", "setTimeout(() => document.write(" + w + "), 0)"}, {"wait", "200"}})
	run("writeln", []step{{"goto", "/p"}, {"eval", "document.writeln('<b>x</b>')"}, {"evalv", "document.readyState"}})
	run("openret", []step{{"goto", "/p"}, {"evalv", "document.open() === document"}, {"evalv", "document.documentElement === null"}, {"eval", "document.close()"}})
	run("setContent", []step{{"goto", "/p"}, {"setContent", strings.Replace(newDoc, "<title>", "<!doctype html><title>", 1)}, {"content", ""}})
	run("setContent2", []step{{"setContent", "<p>a</p>"}, {"content", ""}, {"setContent", `<!DOCTYPE html PUBLIC "-//W3C//DTD HTML 4.01//EN" "http://www.w3.org/TR/html4/strict.dtd"><html lang=x><head></head><body>b`}, {"content", ""}, {"evalv", "document.compatMode"}})
	compareLines(t, "docopen", strings.Join(out, "\n"))
}
