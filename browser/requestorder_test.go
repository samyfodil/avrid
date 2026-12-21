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

// TestBackgroundRequestOrder has a loaded page ask for twenty images,
// whose server answers in reverse: their request events come in the
// order the page asked for them, as Chrome's do.
func TestBackgroundRequestOrder(t *testing.T) {
	const n = 20
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><link rel=icon href="data:,"><script>onload = () => { for (let i = 0; i < ` + strconv.Itoa(n) + `; i++) { const m = new Image(); m.src = '/i' + i + '.png'; document.body.append(m); } };</script>`))
			return
		}
		i, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/i"), ".png"))
		time.Sleep(time.Duration(n-i) * 5 * time.Millisecond)
		w.Header().Set("Content-Type", "image/png")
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
	p.OnRequest(func(q *Request) {
		if u := strings.TrimPrefix(q.URL, srv.URL); strings.HasPrefix(u, "/i") {
			mu.Lock()
			got = append(got, u)
			mu.Unlock()
		}
	})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		mu.Lock()
		k := len(got)
		mu.Unlock()
		if k == n {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	var want []string
	for i := range n {
		want = append(want, "/i"+strconv.Itoa(i)+".png")
	}
	if g, w := strings.Join(got, " "), strings.Join(want, " "); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}
