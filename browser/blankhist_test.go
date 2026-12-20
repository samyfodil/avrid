package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestBlankFrameHistoryChrome runs the steps of testdata/blankhist.json in
// a frame of about:blank, one still on its initial document and one that
// navigated there, and compares the session history the page sees and
// the events the frame gets with Chrome 143's (testdata/blankhist.want,
// recorded by zz_loc/blankhist.mjs): the first's pushState and fragments
// replace its entry, the second's make entries of their own.
func TestBlankFrameHistoryChrome(t *testing.T) {
	b, err := os.ReadFile("testdata/blankhist.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		State string
		Cases map[string]struct {
			Page  string
			Steps [][2]string
		}
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/blankhist.want")
	if err != nil {
		t.Fatal(err)
	}
	br, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	ctx := context.Background()
	var all []string
	names := make([]string, 0, len(spec.Cases))
	for name := range spec.Cases {
		names = append(names, name)
	}
	// The recorder runs the cases in the order the file has them.
	slices.SortFunc(names, func(a, b string) int {
		return strings.Index(string(want), "== "+a) - strings.Index(string(want), "== "+b)
	})
	for _, name := range names {
		cs := spec.Cases[name]
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if r.URL.Path == "/" {
				w.Write([]byte(cs.Page))
				return
			}
			w.Write([]byte("<!doctype html>doc"))
		}))
		c, err := br.NewContext(ContextOptions{})
		if err != nil {
			t.Fatal(err)
		}
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		out := []string{"== " + name}
		p.OnConsole(func(m ConsoleMessage) {
			mu.Lock()
			out = append(out, "  "+m.Text)
			mu.Unlock()
		})
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, s := range cs.Steps {
			if _, err := p.Evaluate(ctx, s[1], nil); err != nil {
				t.Fatal(name, s[0], err)
			}
			time.Sleep(200 * time.Millisecond)
			st, err := p.Evaluate(ctx, spec.State, nil)
			if err != nil {
				t.Fatal(name, s[0], err)
			}
			var line string
			json.Unmarshal(st, &line)
			mu.Lock()
			out = append(out, s[0]+": "+line)
			mu.Unlock()
		}
		mu.Lock()
		all = append(all, out...)
		mu.Unlock()
		c.Close()
		srv.Close()
	}
	if g, w := strings.Join(all, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}
