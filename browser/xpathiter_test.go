package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestXPathIteratorChrome reads an XPath iterator's next node after
// each change of testdata/xpathiter.html and compares whether it was
// invalidated with Chrome 143 (testdata/xpathiter.want, recorded by
// zz_loc/xpathiter.mjs): the main document's edits invalidate it, even
// an attribute set to the value it has, and other documents', CSSOM's to
// a style attribute and layout do not.
func TestXPathIteratorChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/xpathiter.want")
	if err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile("testdata/xpathiter.html")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write(html)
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
	var mu sync.Mutex
	var got []string
	done := make(chan struct{})
	p.OnConsole(func(m ConsoleMessage) {
		if m.Text == "done" {
			close(done)
			return
		}
		mu.Lock()
		got = append(got, m.Text)
		mu.Unlock()
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the page did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}
