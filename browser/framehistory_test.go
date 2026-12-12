package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFrameHistoryChrome has frames, nested ones too, navigate, by links,
// location, their src, forms, the history API and fragments, and
// traverses the session history from the page and from the frames and
// with Page.Back and Page.Forward, within the page, back to it from
// another and after Page.Reload, checking history.length in each
// document, where it is, its state, its events, the navigation API's
// entries and the requests at each step against what Playwright 1.58
// makes of Chrome 143 (zz_loc/fhist/want.mjs).
func TestFrameHistoryChrome(t *testing.T) {
	frameDoc := func(p string) string {
		return `<!doctype html><title>` + p + `</title><a id=l href=/f2>l</a><form action=/f4><input name=q value=1></form>
<script>window.log=['doc '+location.pathname+location.search+location.hash+' '+history.length+' '+JSON.stringify(history.state)];
addEventListener('popstate',e=>log.push('popstate '+JSON.stringify(e.state)+' '+location.pathname+location.search+location.hash));
addEventListener('hashchange',e=>log.push('hashchange '+e.oldURL.replace(location.origin,'')+' '+e.newURL.replace(location.origin,'')));
addEventListener('load',()=>log.push('load'));
</script>`
	}
	const topScript = `<script>window.log=[];
const fr=document.querySelector('iframe');
if(fr)fr.onload=()=>log.push('iframe load');
addEventListener('popstate',e=>log.push('popstate '+JSON.stringify(e.state)+' '+location.pathname+location.search+location.hash));
addEventListener('hashchange',e=>log.push('hashchange '+e.oldURL.replace(location.origin,'')+' '+e.newURL.replace(location.origin,'')));
</script>`
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/p":
			fmt.Fprint(w, `<!doctype html><title>p</title><iframe name=f src=/f1></iframe>`+topScript)
		case "/pe1":
			fmt.Fprint(w, `<!doctype html><title>pe1</title><iframe name=f src=/f1></iframe>`+topScript+`<script>fr.src="/f2"</script>`)
		case "/pe2":
			fmt.Fprint(w, `<!doctype html><title>pe2</title><iframe name=f></iframe>`+topScript)
		case "/pe3":
			fmt.Fprint(w, `<!doctype html><title>pe3</title><iframe name=f src=/fr></iframe>`+topScript)
		case "/fr":
			fmt.Fprint(w, `<!doctype html><script>location.href="/f2"</script>`)
		case "/pn":
			fmt.Fprint(w, `<!doctype html><title>pn</title><iframe name=f src=/fn></iframe>`+topScript)
		case "/fn":
			fmt.Fprint(w, frameDoc("fn")+`<iframe name=g src=/f1></iframe>`)
		default:
			fmt.Fprint(w, frameDoc(r.URL.Path[1:]))
		}
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	base := srv.URL
	type act struct{ k, a string }
	const navEntries = "navigation.entries().map(e => new URL(e.url).pathname + new URL(e.url).search).join(',') + ' at ' + navigation.currentEntry.index"
	seqs := []struct {
		name  string
		steps []act
	}{
		{"A", []act{{"goto", "/p"}, {"fclick", "#l"}, {"frame", "location.href='/f3'"}, {"back", ""}, {"back", ""}, {"forward", ""}, {"top", "history.back()"},
			{"frame", "history.forward()"}, {"top", "history.go(1)"}, {"frame", "history.go(-2)"}, {"frame", "location.href='/f4'"}, {"forward", ""}}},
		{"B", []act{{"goto", "/p"}, {"frame", "history.pushState({s:1},'','?s1')"}, {"frame", "location.hash='h'"}, {"frame", "location.replace('/f2')"},
			{"back", ""}, {"back", ""}, {"forward", ""}, {"forward", ""}, {"frame", "history.go(-2)"}, {"top", "history.go(2)"}}},
		{"C", []act{{"goto", "/p"}, {"frame", "location.href='/f2'"}, {"top", "history.pushState({t:1},'','?t')"}, {"back", ""}, {"back", ""}, {"top", "history.go(2)"},
			{"frame", "history.go(-1)"}, {"top", "document.querySelector('iframe').src='/f3'"}, {"frame", "document.forms[0].submit()"},
			{"top", "location.hash='x'"}, {"back", ""}, {"back", ""}, {"frame", "history.back()"}}},
		{"D", []act{{"goto", "/p"}, {"frame", "location.href='/f2'"}, {"frame", "location.href='/f3'"}, {"top", "history.back()"},
			{"top", "document.querySelector('iframe').remove()"}, {"top", "history.back()"}, {"top", "history.forward()"}, {"top", "history.pushState(null,'','?n')"}}},
		{"D2", []act{{"goto", "/p"}, {"frame", "location.href='/f2'"}, {"top", "history.pushState({t:1},'','?t')"}, {"top", "document.querySelector('iframe').remove()"},
			{"top", "history.back()"}, {"top", "history.back()"}}},
		{"E1", []act{{"goto", "/pe1"}, {"frame", "location.href=location.href"}, {"frame", "location.href='/f3'"}}},
		{"E2", []act{{"goto", "/pe2"}, {"top", "fr.src='/f1'"}, {"top", "fr.src='/f2'"}, {"top", "fr.src='/f2#a'"}}},
		{"E3", []act{{"goto", "/pe3"}}},
		{"G", []act{{"goto", "/pn"}, {"g", "location.href='/f2'"}, {"g", "history.pushState({g:1},'','?g')"}, {"top", "history.go(-2)"}, {"frame", "history.go(2)"},
			{"g", "history.back()"}, {"frame", "location.href='/f3'"}, {"top", "history.back()"}, {"back", ""}, {"top", "history.go(3)"}}},
		{"H", []act{{"goto", "/p"}, {"frame", "location.href='/f2'"}, {"frame", "history.pushState({s:1},'','?s')"}, {"top", "location.href='/f9'"}, {"back", ""},
			{"back", ""}, {"back", ""}, {"forward", ""}, {"top", "history.go(2)"}, {"back", ""}}},
		{"R", []act{{"goto", "/p"}, {"frame", "location.href='/f2'"}, {"top", "history.pushState({t:1},'','?t')"}, {"reload", ""}, {"back", ""}, {"back", ""},
			{"forward", ""}, {"forward", ""}}},
		{"N", []act{{"goto", "/p"}, {"top", "history.pushState(null,'','?a')"}, {"top", "history.back()"}, {"topv", navEntries}, {"frame", "location.href='/f2'"},
			{"topv", navEntries}, {"top", "history.pushState(null,'','?b')"}, {"topv", navEntries}, {"top", "history.go(-1)"}, {"topv", navEntries}}},
		{"H2", []act{{"goto", "/p"}, {"top", "history.pushState({t:1},'','?t')"}, {"top", "location.href='/f9'"}, {"back", ""}, {"back", ""}, {"forward", ""},
			{"top", "history.go(-1)"}}},
	}
	const show = `() => 'len=' + history.length + ' at=' + location.pathname + location.search + location.hash + ' state=' + JSON.stringify(history.state) + ' log: ' + (window.log || []).splice(0).join(' | ')`
	var out []string
	for _, sq := range seqs {
		c, err := b.NewContext(ContextOptions{})
		if err != nil {
			t.Fatal(err)
		}
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		frame := func() *Frame { return p.Frame(FrameOptions{Name: "f"}) }
		named := func(name string) string {
			fctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			v, err := p.Frame(FrameOptions{Name: name}).Evaluate(fctx, show, nil)
			if err != nil {
				return "none"
			}
			var str string
			if json.Unmarshal(v, &str) != nil {
				t.Fatalf("%s: frame %s gave %s", sq.name, name, v)
			}
			return str
		}
		for _, s := range sq.steps {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			mu.Lock()
			seen = nil
			mu.Unlock()
			res := ""
			switch s.k {
			case "goto":
				_, err = p.Goto(ctx, base+s.a, GotoOptions{})
			case "reload":
				var r *Response
				if r, err = p.Reload(ctx, GotoOptions{}); err == nil {
					res = fmt.Sprintf(" -> %d %s", r.Status, strings.TrimPrefix(r.URL, base))
				}
			case "top":
				_, err = p.Evaluate(ctx, s.a, nil)
			case "topv":
				res = " -> " + evalString(t, p, s.a, nil)
			case "frame":
				_, err = frame().Evaluate(ctx, s.a, nil)
			case "g":
				_, err = p.Frame(FrameOptions{Name: "g"}).Evaluate(ctx, s.a, nil)
			case "fclick":
				err = frame().Locator(s.a).Click(ctx)
			case "back", "forward":
				tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
				var r *Response
				if s.k == "back" {
					r, err = p.Back(tctx, GotoOptions{})
				} else {
					r, err = p.Forward(tctx, GotoOptions{})
				}
				cancel()
				switch {
				case errors.Is(err, context.DeadlineExceeded):
					res, err = " -> timeout", nil
				case err == nil && r == nil:
					res = " -> null"
				case err == nil:
					res = fmt.Sprintf(" -> %d %s", r.Status, strings.TrimPrefix(r.URL, base))
				}
			}
			if err != nil {
				t.Fatalf("%s %s %s: %v", sq.name, s.k, s.a, err)
			}
			time.Sleep(400 * time.Millisecond)
			out = append(out, fmt.Sprintf("%s %s %s%s", sq.name, s.k, s.a, res), "  top "+evalString(t, p, show, nil))
			out = append(out, "  frame "+named("f"))
			if sq.name == "G" {
				out = append(out, "  g "+named("g"))
			}
			// What a page asks for as it loads is not this test's.
			mu.Lock()
			for _, l := range seen {
				if s.k != "goto" {
					out = append(out, "  seen "+l)
				}
			}
			mu.Unlock()
			cancel()
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	compareLines(t, "framehistory", strings.Join(out, "\n"))
}
