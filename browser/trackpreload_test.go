package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestTrackPreloadChrome has a page preload text tracks, with and without
// crossorigin, then fetch them, and compares what the server is asked and
// what the page logs, in Playwright's level names, with Chrome 143's
// (testdata/trackpreload.want, recorded by zz_loc/trackpreload.mjs): a
// preload fetches a track as a track, a fetch takes no track's preload,
// and each goes unused.
func TestTrackPreloadChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/trackpreload.want")
	if err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile("testdata/trackpreload.html")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var log []string
	add := func(l string) {
		mu.Lock()
		log = append(log, l)
		mu.Unlock()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write(html)
			return
		}
		add("server " + r.Method + " " + r.URL.Path + " mode=" + r.Header.Get("Sec-Fetch-Mode") + " dest=" + r.Header.Get("Sec-Fetch-Dest"))
		w.Header().Set("Content-Type", "text/vtt")
		w.Write([]byte("WEBVTT\n"))
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndexByte(srv.URL, ':')+1:]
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
	var console []string
	p.OnConsole(func(m ConsoleMessage) {
		level := m.Level
		if level == "warn" {
			level = "warning"
		}
		mu.Lock()
		console = append(console, "console "+level+" "+strings.ReplaceAll(m.Text, port, "P"))
		mu.Unlock()
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	// The preloads start in no set order (docs/status.md).
	n := 0
	for n < len(log) && strings.HasSuffix(log[n], " dest=track") {
		n++
	}
	slices.Sort(log[:n])
	// What the server is asked and what the page logs come in no set
	// order between them.
	log = append(log, console...)
	if g, w := strings.Join(log, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}
