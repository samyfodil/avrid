package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFrameClock has a frame's and a worker's scripts set a timer as they
// start and checks that by Date.now it runs no earlier than set: their
// clocks keep the time since they were made, not the page's step that
// made them on top, as a browser's timers never run early.
func TestFrameClock(t *testing.T) {
	const timer = `const t0 = Date.now(), p0 = performance.now(); setTimeout(() => console.log(NAME, Date.now() - t0, Math.round(performance.now() - p0)), 300);`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/f":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<script>` + strings.ReplaceAll(timer, "NAME", "'frame'") + `</script>`))
		case "/w.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(strings.ReplaceAll(timer, "NAME", "'worker'")))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><iframe src=/f></iframe><script>new Worker('/w.js')</script>`))
		}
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
	got := map[string][2]int{}
	p.OnConsole(func(m ConsoleMessage) {
		f := strings.Fields(m.Text)
		if len(f) != 3 {
			return
		}
		wall, _ := strconv.Atoi(f[1])
		perf, _ := strconv.Atoi(f[2])
		mu.Lock()
		defer mu.Unlock()
		got[f[0]] = [2]int{wall, perf}
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	mu.Lock()
	defer mu.Unlock()
	for _, name := range []string{"frame", "worker"} {
		g, ok := got[name]
		switch {
		case !ok:
			t.Errorf("%s: its timer did not run", name)
		case g[0] < 299 || g[0]-g[1] < -2:
			t.Errorf("%s: its 300 ms timer ran %d ms later by Date.now, %d by performance.now", name, g[0], g[1])
		}
	}
}
