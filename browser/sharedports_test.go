package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestSharedWorkerPortsChrome sends a MessagePort to a shared worker and
// has the worker send one back, and compares what the page logs with what
// Chrome 143's does (testdata/sharedports/want, recorded by
// zz_loc/sharedports.mjs): a message posted on the port before it arrives
// gets there, and each port carries messages both ways.
func TestSharedWorkerPortsChrome(t *testing.T) {
	pagesChrome(t, "sharedports", 200*time.Millisecond, false, false)
}

// TestServiceWorkerPortsChrome is TestSharedWorkerPortsChrome for the
// service worker controlling the page, reloaded once it registered it,
// which sends a port back as Client.postMessage
// (testdata/swports/want, recorded by zz_loc/swports.mjs).
func TestServiceWorkerPortsChrome(t *testing.T) {
	pagesChrome(t, "swports", 200*time.Millisecond, true, false)
}

// TestSharedWorkerErrorsChrome has shared workers fail to load their
// scripts or throw running them, and compares the errors their
// SharedWorker objects get with Chrome 143's (testdata/sharederrors/want,
// recorded by zz_loc/sharederrors.mjs, sorted as the workers' errors
// come in the order their scripts arrive in): each object connected gets
// one, as does one connected after a script failed to load.
func TestSharedWorkerErrorsChrome(t *testing.T) {
	pagesChrome(t, "sharederrors", 200*time.Millisecond, false, true)
}

// pagesChrome serves the files of testdata/dir/pages.json, opens its /,
// and compares what the page logs, after reloading it once a second went
// by if reload, sorted if sorted, with testdata/dir/want: once it logged
// as many lines and settle went by after.
func pagesChrome(t *testing.T, dir string, settle time.Duration, reload, sorted bool) {
	b, err := os.ReadFile(filepath.Join("testdata", dir, "pages.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pages map[string]struct{ Type, Body string }
	if err := json.Unmarshal(b, &pages); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", dir, "want"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := pages[r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", p.Type)
		w.Write([]byte(p.Body))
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
	port := srv.URL[strings.LastIndexByte(srv.URL, ':')+1:]
	var mu sync.Mutex
	var got []string
	p.OnConsole(func(m ConsoleMessage) {
		level := ""
		if reload {
			level = m.Level + " "
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, "console "+level+strings.ReplaceAll(m.Text, port, "P"))
	})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if reload {
		time.Sleep(time.Second)
		mu.Lock()
		got = nil
		mu.Unlock()
		if _, err := p.Reload(ctx, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	n := strings.Count(strings.TrimSpace(string(want)), "\n") + 1
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		done := len(got) >= n
		mu.Unlock()
		if done {
			break
		}
	}
	time.Sleep(settle)
	mu.Lock()
	defer mu.Unlock()
	if sorted {
		slices.Sort(got)
	}
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("logged\n%s\nwant\n%s", g, w)
	}
}
