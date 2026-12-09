package browser

import (
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLoadEvent checks against Chrome 143 what the window's load event
// waits for: the page's images, style sheets, scripts and frames on their
// way, added by its parser or its scripts, and the web fonts it uses, one
// by what a script added, but not what its scripts fetch, which here never
// comes.
func TestLoadEvent(t *testing.T) {
	font, err := os.ReadFile("../testdata/render/fonts/Ahem.ttf")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("testdata/loadevent.html")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][2]string{
		"/a.png":   {"image/png", string(lcpPNG(4, 4, true))},
		"/f.html":  {"text/html", "<!doctype html><title>frame</title><p>frame"},
		"/s.css":   {"text/css", "p { color: green }"},
		"/late.js": {"text/javascript", "mark('script'); document.body.insertAdjacentHTML('beforeend', '<p class=later>later</p>');"},
		"/f.ttf":   {"font/ttf", string(font)},
	}
	result := make(chan string, 1)
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write(page)
		case "/hang":
			select {
			case <-hang:
			case <-r.Context().Done():
			}
		case "/slow":
			ms, _ := strconv.Atoi(r.URL.Query().Get("ms"))
			time.Sleep(time.Duration(ms) * time.Millisecond)
			f := files[r.URL.Query().Get("file")]
			w.Header().Set("Content-Type", f[0])
			w.Write([]byte(f[1]))
		case "/result":
			b := new(strings.Builder)
			buf := make([]byte, 4096)
			for {
				n, err := r.Body.Read(buf)
				b.Write(buf[:n])
				if err != nil {
					break
				}
			}
			result <- b.String()
		}
	}))
	defer srv.Close()
	defer close(hang)
	lines := strings.Split(pageResult(t, srv.URL+"/", result), "\n")
	// Chrome 143's, but for the order of the four in between, which comes
	// down to timing.
	first, last := "DOMContentLoaded interactive", "load complete after iframe img link script, fonts loaded loaded"
	if len(lines) < 2 || lines[0] != first || lines[len(lines)-1] != last {
		t.Fatalf("got\n%s\nwant %q first and %q last", strings.Join(lines, "\n"), first, last)
	}
	mid := slices.Sorted(slices.Values(lines[1 : len(lines)-1]))
	if want := []string{"iframe", "img", "link", "script"}; !slices.Equal(mid, want) {
		t.Errorf("between them %q, want %q", mid, want)
	}
}
