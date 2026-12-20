package browser

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// TestRequestCookies checks the cookies requests from a page on one site,
// 127.0.0.1, send to another, localhost, and keep from it, as Chrome 143
// sends and keeps them: by SameSite, by credentials mode at each URL a
// request is redirected to, and for a frame, by its page's sites.
func TestRequestCookies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for _, c := range q["set"] {
			w.Header().Add("Set-Cookie", c)
		}
		if to := q.Get("to"); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		w.Write([]byte(r.Header.Get("Cookie")))
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndexByte(srv.URL, ':'):]
	a, b := "http://127.0.0.1"+port+"/", "http://localhost"+port+"/"
	n := newNetwork(&Options{}, cookies.New())
	get := func(r *Request) string {
		body, err := n.fetch(r)
		if err != nil {
			t.Fatalf("%s: %v", r.URL, err)
		}
		return string(body)
	}
	set := func(cs ...string) string { return "?" + url.Values{"set": cs}.Encode() }
	to := func(u string) string { return "?" + url.Values{"to": {u}}.Encode() }
	get(&Request{URL: b + set("bn=1; SameSite=None; Secure", "bl=1; SameSite=Lax", "bs=1; SameSite=Strict", "bu=1"), Kind: page.KindDocument})
	get(&Request{URL: a + set("a=1"), Kind: page.KindDocument})
	inA := js.Isolation{Top: "http://127.0.0.1", SiteForCookies: "http://127.0.0.1", Origin: strings.TrimSuffix(a, "/")}
	bInA := js.Isolation{Top: "http://127.0.0.1", Origin: strings.TrimSuffix(b, "/")}
	for _, tc := range []struct {
		name string
		r    Request
		want string
	}{
		{"own page's image", Request{URL: b, Kind: page.KindImage, Referrer: b}, "bn=1; bl=1; bs=1; bu=1"},
		{"another site's image", Request{URL: b, Kind: page.KindImage, Referrer: a}, "bn=1"},
		{"another site's fetch", Request{URL: b, Mode: "cors", Referrer: a}, ""},
		{"another site's fetch with credentials", Request{URL: b, Mode: "cors", Referrer: a, Credentials: "include"}, "bn=1"},
		{"own origin's fetch", Request{URL: a, Mode: "cors", Referrer: a}, "a=1"},
		{"navigation from another site", Request{URL: b, Kind: page.KindDocument, Referrer: a}, "bn=1; bl=1; bu=1"},
		{"POST navigation from another site", Request{URL: b, Kind: page.KindDocument, Referrer: a, Method: http.MethodPost}, "bn=1; bu=1"},
		{"navigation the user asked for", Request{URL: b, Kind: page.KindDocument}, "bn=1; bl=1; bs=1; bu=1"},
		{"frame of another site", Request{URL: b, Kind: page.KindDocument, Dest: "iframe", Mode: "navigate", Referrer: a, Isolation: inA}, "bn=1"},
		{"another site's frame's fetch", Request{URL: b, Mode: "cors", Referrer: b, Isolation: bInA}, "bn=1"},
		{"fetch back from another origin", Request{URL: a + to(b+to(a)), Mode: "cors", Referrer: a}, ""},
		{"no-cors from its own origin to another", Request{URL: a + to(b), Kind: page.KindImage, Referrer: a, Credentials: "same-origin"}, "bn=1"},
		{"no-cors from another origin", Request{URL: b, Kind: page.KindImage, Referrer: a, Credentials: "same-origin"}, ""},
	} {
		if got := get(&tc.r); got != tc.want {
			t.Errorf("%s: sent %q, want %q", tc.name, got, tc.want)
		}
	}
	get(&Request{URL: b + set("x=1; SameSite=None; Secure"), Mode: "cors", Referrer: a})
	get(&Request{URL: b + set("sn=1; SameSite=None; Secure", "sl=1; SameSite=Lax"), Mode: "cors", Referrer: a, Credentials: "include"})
	if got := get(&Request{URL: b, Kind: page.KindDocument}); got != "bn=1; bl=1; bs=1; bu=1; sn=1" {
		t.Errorf("after another site's requests, %q", got)
	}
}

// TestErrorStatusPage checks that a page the server answers with an
// error status shows the body it sends, while other resources fail, and
// that the cookies it sets are kept.
func TestErrorStatusPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "seen", Value: "1", Path: "/"})
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte("<p>slow down"))
	}))
	defer srv.Close()
	j := cookies.New()
	fetch := newNetwork(&Options{}, j).fetch
	b, err := fetch(&Request{URL: srv.URL + "/search", Kind: page.KindDocument})
	if err != nil || string(b) != "<p>slow down" {
		t.Errorf("page: %q, %v", b, err)
	}
	if _, err := fetch(&Request{URL: srv.URL + "/i.png", Kind: page.KindImage}); err == nil {
		t.Error("image: no error")
	}
	u, _ := url.Parse(srv.URL)
	if got := cookies.Line(j.Cookies(u, cookies.Access{Context: cookies.ContextStrict})); got != "seen=1" {
		t.Errorf("cookies kept: %q", got)
	}
}
