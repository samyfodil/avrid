package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestRefresh checks declarative refreshes against Chrome 143's: a meta
// element's, the parser's or a script's, and the Refresh header's, each
// going to its URL once the page has loaded, in place of its entry if
// within a second, with the page as its referrer; a later one in place of
// one that waits as long or longer; one without a URL reloading the page;
// and none for content that is not one.
func TestRefresh(t *testing.T) {
	meta := func(content string) string {
		return `<!doctype html><meta http-equiv="refresh" content="` + content + `"><title>r</title>`
	}
	pages := map[string]string{
		"/r0":   meta("0; url=b?r0"),
		"/r1":   meta(`1.5;URL='b?r1'`),
		"/r3":   meta("3, b?r3"),
		"/two":  meta("0;url=b?first") + `<meta http-equiv="refresh" content="0;url=b?second">`,
		"/two2": meta("1;url=b?first") + `<meta http-equiv="refresh" content="2;url=b?second">`,
		"/two3": meta("2;url=b?first") + `<meta http-equiv="refresh" content="1;url=b?second">`,
		"/body": `<!doctype html><title>body</title><body><p>x<meta http-equiv="REFRESH" content="0;url=b?body">`,
		"/late": `<!doctype html><title>late</title><script>addEventListener('load', () => setTimeout(() => {
const m = document.createElement('meta'); m.httpEquiv = 'refresh'; m.content = '0;url=b?late'; document.head.append(m); }, 100));</script>`,
		"/bad":  meta("x;url=b?bad") + `<meta http-equiv="refresh" content="-1;url=b?neg">`,
		"/self": meta("0"),
		"/hdr":  `<!doctype html><title>hdr</title>`,
		"/b":    `<!doctype html><title>b</title>`,
	}
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.RequestURI()+" from "+strings.TrimPrefix(r.Referer(), "http://"+r.Host))
		mu.Unlock()
		if r.URL.Path == "/hdr" {
			w.Header().Set("Refresh", "0;url=/b?hdr")
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(pages[r.URL.Path]))
	}))
	defer srv.Close()
	requests := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
	// The entries are one fewer than Chrome's, which was asked to show
	// about:blank first, as an entry of its own; the browser's first page
	// takes the place of its blank one.
	for _, c := range []struct {
		page, want string
		entries    int
	}{
		{"/r0", "/b?r0 from /r0", 1},
		{"/r1", "/b?r1 from /r1", 1},
		{"/r3", "/b?r3 from /r3", 2},
		{"/two", "/b?second from /two", 1},
		{"/two2", "/b?first from /two2", 1},
		{"/two3", "/b?second from /two3", 1},
		{"/body", "/b?body from /body", 1},
		{"/late", "/b?late from /late", 1},
		{"/hdr", "/b?hdr from /hdr", 1},
	} {
		mu.Lock()
		seen = nil
		mu.Unlock()
		b, _ := newNetTest(t, Options{})
		b.visit(srv.URL + c.page)
		runUntil(t, b, func() bool { return b.url == srv.URL+strings.Fields(c.want)[0] && b.rt.Loaded() })
		if got := requests(); len(got) != 2 || got[1] != c.want {
			t.Errorf("%s: requests %q, want the page's and %q", c.page, got, c.want)
		}
		if v, err := b.rt.Run("n", "history.length"); err != nil || v.String() != fmt.Sprint(c.entries) {
			t.Errorf("%s: history.length %v, want %d", c.page, v, c.entries)
		}
	}

	mu.Lock()
	seen = nil
	mu.Unlock()
	b, _ := newNetTest(t, Options{})
	b.visit(srv.URL + "/self")
	runUntil(t, b, func() bool { return len(requests()) >= 4 })
	for i, r := range requests() {
		want := "/self from "
		if i > 0 {
			want += "/self"
		}
		if r != want {
			t.Errorf("reloading, request %d %q, want %q", i, r, want)
		}
	}
	if v, err := b.rt.Run("n", "history.length"); err != nil || v.String() != "1" {
		t.Errorf("reloading, history.length %v, want 1", v)
	}
	if v, err := b.rt.Run("t", "performance.getEntriesByType('navigation')[0].type"); err != nil || v.String() != "reload" {
		t.Errorf("reloading, the navigation's type is %v, want reload", v)
	}

	mu.Lock()
	seen = nil
	mu.Unlock()
	bad, _ := newNetTest(t, Options{})
	bad.visit(srv.URL + "/bad")
	runUntil(t, bad, func() bool { return bad.url == srv.URL+"/bad" && bad.rt.Loaded() })
	for range 100 {
		step(bad)
		bad.rt.Advance(20 * time.Millisecond)
	}
	if got := requests(); len(got) != 1 || bad.url != srv.URL+"/bad" {
		t.Errorf("content that is no refresh: at %s, requests %q", bad.url, got)
	}
}
