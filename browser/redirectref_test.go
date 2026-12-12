package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestRedirectReferrerChrome checks that each hop of a redirected request
// has the Referer the default referrer policy gives from its page to the
// hop's URL, as Chrome 143 sends it (zz_loc/framegoto/redir.mjs), not the
// URL redirected from.
func TestRedirectReferrerChrome(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	var port string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/favicon.ico" {
			mu.Lock()
			seen = append(seen, strings.ReplaceAll(r.Host+r.URL.RequestURI()+" ref="+cmpOr(r.Header.Get("Referer"), "-"), port, "P"))
			mu.Unlock()
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/r"):
			http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
		case r.URL.Path == "/p":
			other := "http://localhost:" + port
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<img src="/r1?to=%s"><img src="/r4?to=%s">`, url.QueryEscape(other+"/x1"), url.QueryEscape("/r5?to=/x4"))
		}
	}))
	port = srv.URL[strings.LastIndexByte(srv.URL, ':')+1:]
	p := newAutomatedOn(t, ContextOptions{}, srv)
	if _, err := p.Goto(context.Background(), srv.URL+"/p?q=1", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	got := slices.Sorted(slices.Values(seen))
	mu.Unlock()
	compareLines(t, "redirectref", strings.Join(got, "\n"))
}
