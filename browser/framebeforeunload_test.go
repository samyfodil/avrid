package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFrameBeforeUnloadChrome navigates frames by a change of their src,
// by their own scripts, by a link in them and to a fragment, and compares
// what their documents log with what Chrome 143's log
// (testdata/framebeforeunload.want, recorded by
// zz_loc/framebeforeunload.mjs): beforeunload at each but the fragment.
func TestFrameBeforeUnloadChrome(t *testing.T) {
	b, err := os.ReadFile("testdata/framebeforeunload.json")
	if err != nil {
		t.Fatal(err)
	}
	var pages map[string]string
	if err := json.Unmarshal(b, &pages); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/framebeforeunload.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		src, ok := pages[r.URL.Path]
		if !ok {
			src = "<p>" + r.URL.Path + "</p><script>console.log('loaded " + r.URL.Path + "')</script>"
		}
		w.Write([]byte(src))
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
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, m.Text)
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("logged\n%s\nwant\n%s", g, w)
	}
}
