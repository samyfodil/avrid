package browser

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// TestPost checks that a script's request sends its method and body and
// sees the status a server answers with, and that a form that posts sends
// its data as the body, with the page's origin, and shows what comes back.
func TestPost(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[r.URL.Path] = r.Method + " " + r.Header.Get("Content-Type") + " " + r.Header.Get("Origin") + " " + string(body)
		mu.Unlock()
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<!doctype html><title>form</title>
<form action="/done" method="post"><input name="q" value="a b&c"><input type="hidden" name="h" value="é"></form><script>
const x = new XMLHttpRequest();
x.open('POST', '/x');
x.setRequestHeader('Content-Type', 'application/x-protobuffer');
x.onload = () => { document.title = 'xhr ' + x.status + ' ' + x.responseText; };
x.send('payload');
</script>`)
		case "/x":
			w.WriteHeader(http.StatusTeapot)
			io.WriteString(w, "short")
		case "/done":
			io.WriteString(w, `<!doctype html><title>posted</title>`)
		}
	}))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	step(b)
	b.rt.Advance(0)
	if title := docTitle(t, b); title != "xhr 418 short" {
		t.Errorf("title %q, want the XHR's status and body", title)
	}
	if _, err := b.rt.Run("submit", "document.forms[0].requestSubmit()"); err != nil {
		t.Fatal(err)
	}
	b.rt.Advance(0)
	step(b)
	if title := docTitle(t, b); title != "posted" {
		t.Errorf("after submitting, title %q, want posted", title)
	}
	mu.Lock()
	defer mu.Unlock()
	for path, want := range map[string]string{
		"/x":    "POST application/x-protobuffer " + srv.URL + " payload",
		"/done": "POST application/x-www-form-urlencoded " + srv.URL + " q=a+b%26c&h=%C3%A9",
	} {
		if got[path] != want {
			t.Errorf("%s: %q, want %q", path, got[path], want)
		}
	}
}

func docTitle(t *testing.T, b *Browser) string {
	v, err := b.rt.Run("title", "document.title")
	if err != nil {
		t.Fatal(err)
	}
	return v.String()
}

// TestRedirectedDocument checks that a document a server redirects to is
// at the URL it came from, which its relative URLs resolve against and
// the browser shows, keeping the fragment asked for, as Chrome has it:
// Google's sorry page, which /search redirects to, posts its form to
// "index", and I'm Feeling Lucky lands on another site's page.
func TestRedirectedDocument(t *testing.T) {
	var mu sync.Mutex
	var posted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			http.Redirect(w, r, "/sorry/index?continue=1", http.StatusFound)
		case "/sorry/index":
			if r.Method == http.MethodPost {
				mu.Lock()
				posted = r.URL.String()
				mu.Unlock()
				http.Redirect(w, r, "/search?ok", http.StatusFound)
				return
			}
			io.WriteString(w, `<!doctype html><title>sorry</title><form action="index" method="post"><input name="g" value="1"></form>`)
		}
	}))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/search?q=x#top")
	step(b)
	if want := srv.URL + "/sorry/index?continue=1#top"; b.url != want {
		t.Errorf("at %q, want %q", b.url, want)
	}
	if _, err := b.rt.Run("submit", "document.forms[0].requestSubmit()"); err != nil {
		t.Fatal(err)
	}
	b.rt.Advance(0)
	step(b)
	mu.Lock()
	defer mu.Unlock()
	if posted != "/sorry/index" {
		t.Errorf("form posted to %q, want /sorry/index", posted)
	}
}
