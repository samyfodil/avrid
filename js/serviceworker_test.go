package js

import (
	"cmp"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// swServe answers requests for http://127.0.0.1:8792/ from the files of
// dir, as the server the Chrome recordings of testdata/serviceworker were
// made with does.
func swServe(dir string) func(*Request) (*Response, error) {
	types := map[string]string{".html": "text/html", ".js": "text/javascript", ".txt": "text/plain", ".json": "application/json", ".css": "text/css"}
	return func(req *Request) (*Response, error) {
		u, err := url.Parse(req.URL)
		if err != nil {
			return nil, err
		}
		p := filepath.Join(dir, filepath.FromSlash(u.Path))
		body, err := os.ReadFile(p)
		if err != nil {
			return &Response{Status: 404, Header: http.Header{"Content-Type": {"text/plain"}}, Body: []byte("missing")}, nil
		}
		h := http.Header{"Content-Type": {cmp.Or(types[filepath.Ext(p)], "application/octet-stream")}}
		if extra, err := os.ReadFile(p + ".headers"); err == nil {
			for _, l := range strings.Split(string(extra), "\n") {
				if k, v, ok := strings.Cut(l, ":"); ok {
					h.Set(strings.TrimSpace(k), strings.TrimSpace(v))
				}
			}
		}
		return &Response{Status: 200, Header: h, Body: body}, nil
	}
}

// TestServiceWorkerChrome runs the pages of testdata/serviceworker, each
// with the files of its directory, and checks what they log against what
// Chrome logged.
func TestServiceWorkerChrome(t *testing.T) {
	for _, name := range []string{"basics", "update", "notify"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", "serviceworker", name)
			src, err := os.ReadFile(filepath.Join(dir, "index.html"))
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(dir + ".chrome")
			if err != nil {
				t.Fatal(err)
			}
			l := &logger{t: t}
			opt := l.opt()
			opt.Fetch = swServe(dir)
			// Chrome ran the notification page with its permission granted.
			if name == "notify" {
				opt.Permissions = []string{"notifications"}
			}
			// A worker whose script throws is what some probes register.
			opt.Error = func(err error) {
				if !strings.Contains(err.Error(), "syntax.js") {
					t.Errorf("script error: %v", err)
				}
			}
			r, err := Open(src, page.Options{Width: 320, Height: 200, BaseURL: "http://127.0.0.1:8792/index.html"}, opt)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			// What the page logs is its one log; the resources its worker
			// answers with error statuses are logged as errors, as in Chrome.
			logs := func() []string {
				var out []string
				for _, o := range l.out {
					if !strings.HasPrefix(o, "error: Failed to load resource: ") {
						out = append(out, o)
					}
				}
				return out
			}
			for end := time.Now().Add(time.Minute); len(logs()) == 0 && time.Now().Before(end); {
				r.Advance(5 * time.Millisecond)
				time.Sleep(time.Millisecond)
			}
			out := logs()
			if len(out) != 1 {
				t.Fatalf("console: %q", l.out)
			}
			got := strings.Split(strings.TrimPrefix(out[0], "log: "), "\n")
			for i, w := range strings.Split(strings.TrimSuffix(string(want), "\n"), "\n") {
				if i >= len(got) {
					t.Fatalf("missing from %q on", w)
				}
				if got[i] != w {
					t.Errorf("got  %s\nwant %s", got[i], w)
				}
			}
		})
	}
}

// TestServiceWorkerAcrossPages checks that a page opened in the scope of a
// registration another page made, with the same Origins, is controlled
// from the start by its worker, which starts again after the first page
// closed, and answers the page's requests.
func TestServiceWorkerAcrossPages(t *testing.T) {
	origins := NewOrigins()
	open := func(src string) (*Runtime, *logger) {
		l := &logger{t: t}
		opt := l.opt()
		opt.Origins = origins
		opt.Fetch = func(req *Request) (*Response, error) {
			if strings.HasSuffix(req.URL, "/sw.js") {
				return &Response{Header: http.Header{"Content-Type": {"text/javascript"}}, Body: []byte(`let n = 0;
self.onfetch = e => e.respondWith(new Response('sw ' + ++n + ' ' + new URL(e.request.url).pathname));`)}, nil
			}
			return &Response{Header: http.Header{"Content-Type": {"text/plain"}}, Body: []byte("network")}, nil
		}
		r, err := Open([]byte(src), page.Options{Width: 100, Height: 100, BaseURL: "https://e.test/app/index.html"}, opt)
		if err != nil {
			t.Fatal(err)
		}
		return r, l
	}
	run := func(r *Runtime, l *logger, n int) {
		for end := time.Now().Add(time.Minute); len(l.out) < n && time.Now().Before(end); {
			r.Advance(5 * time.Millisecond)
			time.Sleep(time.Millisecond)
		}
	}
	a, la := open(`<script>
navigator.serviceWorker.register('sw.js').then(r => navigator.serviceWorker.ready).then(r => r.active.state === 'activated' ? r :
	new Promise(done => { r.active.onstatechange = () => r.active.state === 'activated' && done(r); })).then(r => console.log('ready', r.scope, r.active.state));
</script>`)
	run(a, la, 1)
	if got, want := strings.Join(la.out, "|"), "log: ready https://e.test/app/ activated"; got != want {
		t.Fatalf("first page: %q, want %q", got, want)
	}
	a.Close()
	b, lb := open(`<script>
const c = navigator.serviceWorker;
console.log('controller', c.controller && c.controller.scriptURL);
fetch('x').then(r => r.text()).then(t => console.log(t));
</script>`)
	defer b.Close()
	run(b, lb, 2)
	if got, want := strings.Join(lb.out, "|"), "log: controller https://e.test/app/sw.js|log: sw 1 /app/x"; got != want {
		t.Fatalf("second page: %q, want %q", got, want)
	}
}
