package browser

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFailedLoadsChrome loads a page whose resources, fetches and frame
// fail or get error statuses, and compares what it logs, sorted, with
// what Chrome 143 logged for it (testdata/failedloads.want).
func TestFailedLoadsChrome(t *testing.T) { consoleChrome(t, "failedloads") }

// TestLinkHintsChrome loads a page of link preloads, module preloads and
// a prefetch, which logs the events they fire and the resource timing
// entries they make, and compares that and the warnings logged, sorted,
// with what Chrome 143 logged (testdata/linkhints.want).
func TestLinkHintsChrome(t *testing.T) { consoleChrome(t, "linkhints") }

// TestModuleMIMEChrome loads module scripts, a module preload and
// imports of resources of the wrong MIME type, and compares what is
// logged with what Chrome 143 logged (testdata/modulemime.want).
func TestModuleMIMEChrome(t *testing.T) { consoleChrome(t, "modulemime") }

// consoleChrome serves testdata/name.html, in which {{P}} is the server's
// port and {{Q}} a closed one, and compares what the page logs to the
// console, sorted, with testdata/name.want, Chrome's, logged as the
// scratchpad recorder rec.mjs has it. The server answers /sN with status
// N, /redir with a redirect to /s451r, /custom with a 404 of another
// reason phrase, /ok-nested.js with a module importing ./ok-inner.txt,
// and else with a small file of the type the extension says.
func consoleChrome(t *testing.T, name string) {
	src, err := os.ReadFile("testdata/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/" + name + ".want")
	if err != nil {
		t.Fatal(err)
	}
	gone, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, closed, _ := net.SplitHostPort(gone.Addr().String())
	gone.Close()
	var P string
	status := regexp.MustCompile(`^/s(\d+)`)
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := r.URL.Path
		switch {
		case u == "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(strings.NewReplacer("{{P}}", P, "{{Q}}", closed).Replace(string(src))))
		case strings.HasPrefix(u, "/custom"):
			c, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer c.Close()
			rw.WriteString("HTTP/1.1 404 Gone Fishing\r\nContent-Type: text/plain\r\nContent-Length: 1\r\nConnection: close\r\n\r\nx")
			rw.Flush()
		case strings.HasPrefix(u, "/redir"):
			http.Redirect(w, r, "/s451r", http.StatusFound)
		case u == "/ok-nested.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte("import './ok-inner.txt';"))
		case status.MatchString(u):
			code, _ := strconv.Atoi(status.FindStringSubmatch(u)[1])
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(code)
			w.Write([]byte("x"))
		default:
			body, typ := []byte("//ok"), "text/plain"
			switch path.Ext(u) {
			case ".js", ".mjs":
				typ = "text/javascript"
			case ".css":
				body, typ = []byte("p{}"), "text/css"
			case ".png":
				body, typ = png, "image/png"
			}
			w.Header().Set("Content-Type", typ)
			w.Write(body)
		}
	}))
	defer srv.Close()
	_, P, _ = net.SplitHostPort(srv.Listener.Addr().String())

	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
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
		level := m.Level
		if level == "warn" {
			level = "warning"
		}
		got = append(got, level+" "+strings.ReplaceAll(m.Text, P, "P"))
	})
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{WaitUntil: WaitLoad}); err != nil {
		t.Fatal(err)
	}
	var wl []string
	for s := bufio.NewScanner(strings.NewReader(string(want))); s.Scan(); {
		wl = append(wl, s.Text())
	}
	n := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, l := range got {
			n += strings.Count(l, "\n") + 1
		}
		return n
	}
	for end := time.Now().Add(time.Minute); n() < len(wl) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	// Nothing more comes.
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	gl := strings.Split(strings.Join(got, "\n"), "\n")
	mu.Unlock()
	slices.Sort(gl)
	slices.Sort(wl)
	if !slices.Equal(gl, wl) {
		t.Errorf("logged\n%s\nwant\n%s", strings.Join(gl, "\n"), strings.Join(wl, "\n"))
	}
}
