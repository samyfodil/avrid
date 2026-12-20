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

// TestIsValueChrome makes elements with an is value, from createElement's
// options, createElementNS's and the parser's is attribute, and compares
// how they serialize, clone and upgrade with Chrome 143
// (testdata/isvalue.want, recorded by zz_loc/isvalue.mjs): an is value
// that is not an attribute is written first in HTML and left out in XML.
func TestIsValueChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/isvalue.want")
	if err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile("testdata/isvalue.html")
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
