package browser

import (
	"context"
	"encoding/json"
	"errors"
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

// TestFrameHistoryChrome has frames, nested ones too, navigate, by links,
// location, their src, forms, the history API and fragments, and
// traverses the session history from the page and from the frames and
// with Page.Back and Page.Forward, within the page, back to it from
// another and after Page.Reload, with frames the parser makes and frames
// scripts make, checking history.length in each document, where it is,
// its state, its events, the navigation API's entries in the page and in
// the frames, and the requests at each step against what Playwright 1.58
// makes of Chrome 143 (zz_loc/wf-2026-12-12/frames/want.mjs).
func TestFrameHistoryChrome(t *testing.T) {
	// A traversal that navigates no top-level document times out, as with
	// Chrome; under the race detector the others take several times as
	// long to answer, and their events to arrive.
	wait, settle := 500*time.Millisecond, 400*time.Millisecond
	if underRace {
		wait, settle = 2*time.Second, 1500*time.Millisecond
	}
	// A traversal Chrome answers is given as long as a loaded machine
	// takes, so that only those that Chrome lets time out wait for wait.
	// The expectations choose how long a step waits, never what it gives.
	want, err := os.ReadFile("testdata/framehistory.want")
	if err != nil {
		t.Fatal(err)
	}
	wantLines := strings.Split(string(want), "\n")
	lines := func(out []string) int {
		n := 0
		for _, l := range out {
			n += strings.Count(l, "\n") + 1
		}
		return n
	}
	// Once a step is not Chrome's the test has failed, and the steps
	// after it are given no more than wait and settle.
	unlike := false
	budget := func(out []string) time.Duration {
		if n := lines(out); !unlike && n < len(wantLines) && !strings.HasSuffix(wantLines[n], "-> timeout") {
			return time.Minute
		}
		return wait
	}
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
		case "/pu":
			fmt.Fprint(w, `<!doctype html><title>pu</title><iframe name=f src=/f1></iframe><iframe name=f src=/f5></iframe>`+topScript)
		case "/pv":
			fmt.Fprint(w, `<!doctype html><title>pv</title><iframe src=/f1></iframe><iframe src=/f5></iframe>`+topScript)
		case "/ps1":
			fmt.Fprint(w, `<!doctype html><title>ps1</title><body><script>document.body.append(Object.assign(document.createElement("iframe"), {src: "/f1"}))</script>`+topScript)
		case "/ps2":
			fmt.Fprint(w, `<!doctype html><title>ps2</title><body><script>document.body.append(Object.assign(document.createElement("iframe"), {name: "f", src: "/f1"}))</script>`+topScript)
		case "/ps3":
			fmt.Fprint(w, `<!doctype html><title>ps3</title><body><script>for (const s of ["/f1", "/f5"]) document.body.append(Object.assign(document.createElement("iframe"), {src: s}))</script>`+topScript)
		case "/ps4":
			fmt.Fprint(w, `<!doctype html><title>ps4</title><body><iframe src=/f1></iframe><script>document.body.append(Object.assign(document.createElement("iframe"), {src: "/f5"}))</script>`+topScript)
		case "/ps5":
			fmt.Fprint(w, `<!doctype html><title>ps5</title><body><script>document.write("<iframe name=f src=/f1></iframe>")</script>`+topScript)
		case "/ps6":
			fmt.Fprint(w, `<!doctype html><title>ps6</title><body><script>onload = () => document.body.append(Object.assign(document.createElement("iframe"), {name: "f", src: "/f1"}))</script>`+topScript)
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
	const navFwd = navEntries + " + ' fwd=' + navigation.canGoForward"
	const navAll = "navigation.entries().map(e => (e.url.includes('localhost') ? 'x' : '') + new URL(e.url).pathname + new URL(e.url).search).join(',') + ' at ' + navigation.currentEntry.index + ' back=' + navigation.canGoBack + ' fwd=' + navigation.canGoForward"
	cross := strings.Replace(base, "127.0.0.1", "localhost", 1)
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
		{"U", []act{{"goto", "/pu"}, {"f1", "location.href='/f2'"}, {"f0", "location.href='/f3'"}, {"top", "history.back()"},
			{"top", "history.back()"}, {"top", "history.go(2)"}}},
		{"V", []act{{"goto", "/pv"}, {"f1", "location.href='/f2'"}, {"top", "document.querySelector('iframe').remove()"},
			{"top", "document.body.append(Object.assign(document.createElement('iframe'), {src: '/f6'}))"}, {"f1", "location.href='/f3'"},
			{"top", "history.back()"}, {"top", "history.back()"}, {"top", "history.go(2)"}}},
		{"Q", []act{{"goto", "/p"}, {"frame", "location.replace('/f2'); location.href='/f3'"}, {"top", "history.back()"}}},
		{"P", []act{{"goto", "/p"}, {"frame", "history.pushState(null,'','?a')"}, {"frame", "history.back()"}, {"top", "history.pushState(null,'','?t')"},
			{"framev", navFwd}, {"frame", "history.back()"}, {"framev", navFwd}}},
		{"P2", []act{{"goto", "/p"}, {"frame", "history.pushState(null,'','?a')"}, {"frame", "history.back()"}, {"frame", "location.href='/f2'"},
			{"top", "history.back()"}, {"framev", "'kept ?a: ' + navigation.entries().some(e => e.url.endsWith('?a'))"}}},
		// A frame on its initial about:blank adds no entries: its pushState,
		// fragments and navigations replace.
		{"B1", []act{{"goto", "/pe2"}, {"frame", "history.pushState({b:1},'')"}, {"frame", "location.hash='h'"}, {"framev", "location.href"},
			{"top", "history.pushState({t:1},'','?t')"}, {"back", ""}, {"framev", "location.href + ' ' + JSON.stringify(history.state)"}}},
		{"B2", []act{{"goto", "/pe2"}, {"frame", "history.replaceState({r:1},'')"}, {"frame", "history.pushState(null,'','about:blank#x')"}, {"framev", "location.href"},
			{"top", "fr.contentWindow.History.prototype.pushState.call(history, {y:1}, '', '?y')"}, {"back", ""}, {"forward", ""}}},
		{"B3", []act{{"goto", "/pe2"}, {"frame", "history.pushState({b:1},'')"}, {"frame", "location.href='/f1'"}, {"top", "history.pushState(null,'','?t')"}, {"back", ""}}},
		{"B4", []act{{"goto", "/pe2"}, {"frame", "location.hash='a'"}, {"frame", "location.hash='b'"}, {"framev", "history.length + ' ' + location.href"}}},
		// A frame's navigation API entries are those of its session history
		// around the current one that are of the current document's origin.
		{"NF", []act{{"goto", "/p"}, {"frame", "history.pushState(null,'','?a')"}, {"frame", "location.href='/f2'"}, {"framev", navAll}, {"topv", navAll},
			{"frame", "history.pushState(null,'','?b')"}, {"framev", navAll}, {"frame", "history.go(-2)"}, {"framev", navAll}, {"frame", "history.back()"}, {"framev", navAll},
			{"top", "history.go(3)"}, {"framev", navAll}, {"top", "history.go(-2)"}, {"top", "history.pushState(null,'','?t')"}, {"framev", navAll}, {"topv", navAll}}},
		{"NX", []act{{"goto", "/p"}, {"frame", "location.href='/f2'"}, {"frame", "location.href='XO/f3'"}, {"framev", navAll}, {"frame", "location.href='BO/f4'"}, {"framev", navAll},
			{"frame", "history.pushState(null,'','?c')"}, {"framev", navAll}, {"top", "history.go(-2)"}, {"framev", navAll}, {"frame", "history.back()"}, {"framev", navAll},
			{"topv", navAll}}},
		// Frames a script makes, there or by document.write, load their src
		// in a document a traversal loads again, rather than the entries
		// they were at; the parser's load theirs.
		{"S1", []act{{"goto", "/ps1"}, {"f0", "location.href='/f2'"}, {"top", "location.href='/f9'"}, {"back", ""}, {"top", "history.back()"}, {"forward", ""}, {"forward", ""}, {"back", ""}}},
		{"S2", []act{{"goto", "/ps2"}, {"frame", "location.href='/f2'"}, {"top", "location.href='/f9'"}, {"back", ""}, {"framev", navAll}, {"top", "history.back()"}}},
		{"S3", []act{{"goto", "/ps3"}, {"f1", "location.href='/f2'"}, {"f0", "location.href='/f3'"}, {"top", "location.href='/f9'"}, {"back", ""}, {"top", "history.back()"}}},
		{"S4", []act{{"goto", "/ps4"}, {"f1", "location.href='/f2'"}, {"f0", "location.href='/f3'"}, {"top", "location.href='/f9'"}, {"back", ""}, {"top", "history.back()"}}},
		{"S5", []act{{"goto", "/ps5"}, {"frame", "location.href='/f2'"}, {"top", "location.href='/f9'"}, {"back", ""}}},
		{"S6", []act{{"goto", "/ps6"}, {"frame", "location.href='/f2'"}, {"top", "location.href='/f9'"}, {"back", ""}}},
	}
	const show = `() => 'len=' + history.length + ' at=' + location.pathname + location.search + location.hash + ' state=' + JSON.stringify(history.state) + ' log: ' + (window.log || []).splice(0).join(' | ')`
	peek := strings.Replace(show, "splice(0)", "slice(0)", 1)
	str := func(v json.RawMessage, err error) string {
		if err != nil {
			return "error " + err.Error()
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
		return string(v)
	}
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
		named := func(name, expr string) string {
			fctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			v, err := p.Frame(FrameOptions{Name: name}).Evaluate(fctx, expr, nil)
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
			a := strings.NewReplacer("XO", cross, "BO", base).Replace(s.a)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			mu.Lock()
			seen = nil
			mu.Unlock()
			res := ""
			switch s.k {
			case "goto":
				_, err = p.Goto(ctx, base+a, GotoOptions{})
			case "reload":
				var r *Response
				if r, err = p.Reload(ctx, GotoOptions{}); err == nil {
					res = fmt.Sprintf(" -> %d %s", r.Status, strings.TrimPrefix(r.URL, base))
				}
			case "top":
				_, err = p.Evaluate(ctx, a, nil)
			case "topv":
				res = " -> " + evalString(t, p, a, nil)
			case "frame":
				_, err = frame().Evaluate(ctx, a, nil)
			case "f0", "f1":
				_, err = p.Locator("iframe").Nth(int(s.k[1]-'0')).ContentFrame().Evaluate(ctx, a, nil)
			case "framev":
				var v json.RawMessage
				if v, err = frame().Evaluate(ctx, a, nil); err == nil {
					var str string
					err = json.Unmarshal(v, &str)
					res = " -> " + str
				}
			case "g":
				_, err = p.Frame(FrameOptions{Name: "g"}).Evaluate(ctx, a, nil)
			case "fclick":
				err = frame().Locator(a).Click(ctx)
			case "back", "forward":
				tctx, cancel := context.WithTimeout(ctx, budget(out))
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
			time.Sleep(settle)
			octx, ocancel := context.WithTimeout(context.Background(), 2*time.Minute)
			observe := func(expr string) []string {
				obs := []string{"  top " + str(p.Evaluate(octx, expr, nil)), "  frame " + named("f", expr)}
				if sq.name == "U" || sq.name == "V" || sq.name[0] == 'S' {
					n, err := p.Locator("iframe").Count(octx)
					var urls []string
					for i := 0; err == nil && i < n; i++ {
						urls = append(urls, str(p.Locator("iframe").Nth(i).ContentFrame().Evaluate(octx, "location.pathname + location.search", nil)))
					}
					if err != nil {
						urls = append(urls, "error "+err.Error())
					}
					obs = append(obs, "  frames "+strings.Join(urls, " "))
				}
				if sq.name == "G" {
					obs = append(obs, "  g "+named("g", expr))
				}
				// What a page asks for as it loads is not this test's. The
				// requests of a step can start together, in either order.
				mu.Lock()
				slices.Sort(seen)
				if s.k != "goto" {
					for _, l := range seen {
						obs = append(obs, "  seen "+l)
					}
				}
				mu.Unlock()
				return obs
			}
			// What a step leaves is looked at, without taking the documents'
			// logs, until it is Chrome's or a loaded machine has had a
			// minute to finish the step's loads, then taken as it is.
			out = append(out, fmt.Sprintf("%s %s %s%s", sq.name, s.k, s.a, res))
			at := lines(out)
			for end := time.Now().Add(time.Minute); !unlike; time.Sleep(100 * time.Millisecond) {
				if obs := observe(peek); at+len(obs) <= len(wantLines) && slices.Equal(obs, wantLines[at:at+len(obs)]) {
					break
				}
				unlike = time.Now().After(end)
			}
			out = append(out, observe(show)...)
			ocancel()
			cancel()
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	compareLines(t, "framehistory", strings.Join(out, "\n"))
}
