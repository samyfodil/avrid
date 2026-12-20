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

// TestFrameDownloadChrome has frames navigate to an attachment and to a
// type Chrome does not show, first and from a document they show, and
// compares the downloads and what the page logs, sorted, with what Chrome
// 143 has (testdata/framedownload.want, recorded by
// zz_loc/framedownload.mjs): each downloaded, the frame keeping its
// document and firing no load event.
func TestFrameDownloadChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/framedownload.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/framedownload.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch u := r.URL.Path; u {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write(src)
		case "/frame":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<p>frame</p>"))
		case "/data.zip":
			w.Header().Set("Content-Type", "application/zip")
			w.Write([]byte("PK"))
		default:
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Disposition", `attachment; filename="got.txt"`)
			w.Write([]byte("file " + u))
		}
	}))
	defer srv.Close()
	origin := strings.TrimPrefix(srv.URL, "http://127.0.0.1:")
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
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
		got = append(got, "console "+m.Text)
	})
	if err := p.OnDownload(func(d *Download) {
		path, err := d.Path()
		line := "download " + strings.ReplaceAll(d.URL(), origin, "P") + " " + d.SuggestedFilename() + " "
		if err != nil {
			line += err.Error()
		} else if body, err := os.ReadFile(path); err == nil {
			line += string(body)
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, line)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{WaitUntil: WaitLoad}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	slices.Sort(got)
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}
