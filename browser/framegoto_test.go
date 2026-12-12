package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFrameGotoChrome sends frames to documents with Frame.Goto and checks
// the responses, the frames, their elements and the requests against
// what Playwright 1.58 makes of Chrome 143 (zz_loc/framegoto/want.mjs).
func TestFrameGotoChrome(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/favicon.ico" {
			h := func(k string) string { return cmpOr(r.Header.Get(k), "-") }
			mu.Lock()
			seen = append(seen, fmt.Sprintf("%s ref=%s site=%s dest=%s mode=%s user=%s uir=%s", r.URL.RequestURI(), h("Referer"),
				r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Mode"), h("Sec-Fetch-User"), h("Upgrade-Insecure-Requests")))
			mu.Unlock()
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<iframe name=f src=/a></iframe><iframe name=g></iframe><script>window.loads=0;document.querySelector("iframe").onload=()=>loads++</script>`)
		case "/r":
			http.Redirect(w, r, "/b?from=r", http.StatusFound)
		case "/404":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, "<p>gone")
		case "/b":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("X-T", "yes")
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, "<title>B</title><p>b")
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, "<title>%s</title><p>%[1]s", r.URL.Path)
		}
	}))
	p := newAutomatedOn(t, ContextOptions{}, srv)
	ctx := context.Background()
	base := srv.URL
	other := strings.Replace(base, "127.0.0.1", "localhost", 1)
	var out []string
	show := func(name, frame string, nav func() (*Response, error)) {
		mu.Lock()
		seen = nil
		mu.Unlock()
		r, err := nav()
		switch {
		case err != nil:
			out = append(out, name+" ERR")
		case r == nil:
			out = append(out, name+" resp null")
		default:
			out = append(out, fmt.Sprintf("%s resp %d %s %s %s", name, r.Status, r.StatusText, r.URL, cmpOr(r.Header.Get("X-T"), "-")))
		}
		time.Sleep(200 * time.Millisecond)
		if frame != "" {
			f := p.MainFrame()
			if frame != "main" {
				f = p.Frame(FrameOptions{Name: frame})
			}
			u, err := f.URL(ctx)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			title, err := f.Title(ctx)
			if err != nil {
				title = "ERR"
			}
			ref, err := f.Evaluate(ctx, "() => document.referrer", nil)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			out = append(out, fmt.Sprintf("%s frame %s title=%s ref=%s | %s", name, u, title, strings.Trim(string(ref), `"`),
				evalString(t, p, `() => { const e = document.querySelector('iframe'); return e ? 'src=' + e.getAttribute('src') + ' loads=' + loads : 'none'; }`, nil)))
		}
		mu.Lock()
		for _, s := range seen {
			out = append(out, name+" req "+s)
		}
		mu.Unlock()
	}
	if _, err := p.Goto(ctx, base+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	frame := func(name, u string) func() (*Response, error) {
		return func() (*Response, error) { return p.Frame(FrameOptions{Name: name}).Goto(ctx, u, GotoOptions{}) }
	}
	show("b", "f", frame("f", base+"/b"))
	show("redirect", "f", frame("f", base+"/r"))
	show("404", "f", frame("f", base+"/404"))
	show("frag", "f", frame("f", base+"/404#x"))
	show("blank", "g", frame("g", base+"/g1"))
	show("refused", "", frame("f", "http://127.0.0.1:1/"))
	show("cross", "f", frame("f", other+"/c"))
	show("main", "main", func() (*Response, error) { return p.MainFrame().Goto(ctx, base+"/m", GotoOptions{}) })
	got := strings.ReplaceAll(strings.ReplaceAll(strings.Join(out, "\n"), base, "BASE"), other, "OTHER")
	compareLines(t, "framegoto", got)
}

func cmpOr(s, or string) string {
	if s == "" {
		return or
	}
	return s
}
