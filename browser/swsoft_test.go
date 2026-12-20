package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestServiceWorkerSoftUpdateChrome has a page register a service worker,
// navigate under its control, quickly then slowly, to a fragment and by
// pushState, and once its script changed, and compares what the server
// is asked for and what the page logs with Chrome 143's
// (testdata/swsoft.want, recorded by zz_loc/swsoft.mjs): a navigation the
// worker controls has its script checked a second after, each such
// navigation before then putting that off, and a changed one installed.
func TestServiceWorkerSoftUpdateChrome(t *testing.T) {
	if underRace {
		// A navigation under the race detector can take longer than the
		// second the check waits, so the steps no longer come before it.
		t.Skip("timing needs navigations faster than a second")
	}
	want, err := os.ReadFile("testdata/swsoft.want")
	if err != nil {
		t.Fatal(err)
	}
	const doc = `<!doctype html><link rel=icon href="data:,"><script>navigator.serviceWorker.register('/sw.js'); navigator.serviceWorker.addEventListener('controllerchange', () => console.log('controllerchange'));</script>`
	var mu sync.Mutex
	var log []string
	var v atomic.Int32
	v.Store(1)
	add := func(l string) {
		mu.Lock()
		log = append(log, l)
		mu.Unlock()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sw.js" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(doc))
			return
		}
		add("server " + r.Method + " " + r.URL.RequestURI() + " cache-control=" + r.Header.Get("Cache-Control") + " service-worker=" + r.Header.Get("Service-Worker"))
		w.Header().Set("Content-Type", "text/javascript")
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Write([]byte("// v" + string(rune('0'+v.Load())) + "\nself.addEventListener('install', () => skipWaiting()); self.addEventListener('activate', e => e.waitUntil(clients.claim())); self.addEventListener('fetch', () => {});"))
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
	p.OnConsole(func(m ConsoleMessage) { add("console " + m.Text) })
	ctx := context.Background()
	step := func(name string, wait time.Duration, fn func() error) {
		add("step " + name)
		if err := fn(); err != nil {
			t.Fatal(name, err)
		}
		time.Sleep(wait)
	}
	gotoURL := func(u string) func() error {
		return func() error {
			_, err := p.Goto(ctx, srv.URL+u, GotoOptions{})
			return err
		}
	}
	reload := func() error {
		_, err := p.Reload(ctx, GotoOptions{})
		return err
	}
	step("open", 0, gotoURL("/"))
	// The worker claims the page once it activated.
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		done := slices.Contains(log, "console controllerchange")
		mu.Unlock()
		if done {
			break
		}
	}
	time.Sleep(200 * time.Millisecond)
	step("reload", 200*time.Millisecond, reload)
	step("reload", 200*time.Millisecond, reload)
	step("other", 3500*time.Millisecond, gotoURL("/other"))
	step("fragment", 3500*time.Millisecond, gotoURL("/other#x"))
	step("pushState", 3500*time.Millisecond, func() error {
		_, err := p.Evaluate(ctx, "history.pushState(null, '', '/pushed')", nil)
		return err
	})
	v.Store(2)
	step("changed", 3500*time.Millisecond, reload)
	mu.Lock()
	defer mu.Unlock()
	if g, w := strings.Join(log, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}
