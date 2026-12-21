package browser

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestBackChrome has a page whose form a user fills in, whose history
// entry a script gives a state and which is scrolled, go to another page
// and back, forward and back again, then reload, served with no cache
// headers, no-cache and no-store, as testdata/back/back.want has Chrome
// 143 do through Playwright 1.58 (zz_loc/back/back.mjs), which turns the
// back/forward cache off: what the servers were asked, what the page logs
// of its navigation, its controls and its scroll position as it loads,
// and what each navigation returns.
func TestBackChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/back/back.want")
	if err != nil {
		t.Fatal(err)
	}
	pageA, err := os.ReadFile("testdata/back/a.html")
	if err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	origin := regexp.MustCompile(`http://127\.0\.0\.1:\d+`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := r.URL.Query().Get("c")
		send := func(ct string, b []byte) {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			if c != "" {
				w.Header().Set("Cache-Control", c)
			}
			w.Write(b)
		}
		if r.URL.Path == "/favicon.ico" {
			http.NotFound(w, r)
			return
		}
		line := r.Method + " " + r.URL.RequestURI()
		for _, k := range []string{"cache-control", "pragma", "if-none-match", "if-modified-since", "sec-fetch-mode", "sec-fetch-dest", "sec-fetch-site", "sec-fetch-user", "referer"} {
			if v := r.Header.Get(k); v != "" {
				line += " " + k + "=" + origin.ReplaceAllString(v, "")
			}
		}
		mu.Lock()
		seen = append(seen, line)
		mu.Unlock()
		switch r.URL.Path {
		case "/a":
			send("text/html", pageA)
		case "/b":
			send("text/html", []byte("<!doctype html><title>b</title><p>b"))
		case "/s.js":
			send("text/javascript", []byte("log.push('s.js')"))
		case "/i.png":
			send("image/png", png)
		case "/data":
			send("text/plain", []byte("data"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	sections := map[string][]string{}
	var name string
	for _, l := range strings.Split(strings.TrimRight(string(want), "\n"), "\n") {
		switch {
		case strings.HasSuffix(l, " ["):
			name = strings.TrimSuffix(l, " [")
		case l != "]":
			sections[name] = append(sections[name], strings.TrimPrefix(l, " "))
		}
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []string{"", "no-cache", "no-store"} {
		bc, err := b.NewContext(ContextOptions{})
		must(err)
		p, err := bc.NewPage()
		must(err)
		q := ""
		if c != "" {
			q = "?c=" + c
		}
		step := func(name string, f func() (*Response, error), nav bool) {
			t.Helper()
			mu.Lock()
			seen = nil
			mu.Unlock()
			r, err := f()
			must(err)
			v, err := p.Evaluate(ctx, `new Promise(r => setTimeout(r, 300)).then(() => window.log ? window.log.splice(0) : [document.title])`, nil)
			must(err)
			var got []string
			if nav {
				if r == nil {
					got = append(got, "response null")
				} else {
					got = append(got, "response "+strconv.Itoa(r.Status)+" "+strings.TrimPrefix(r.URL, srv.URL))
				}
			}
			mu.Lock()
			slices.Sort(seen)
			for _, l := range seen {
				got = append(got, "seen "+l)
			}
			mu.Unlock()
			var l []string
			if err := json.Unmarshal(v, &l); err != nil {
				t.Fatalf("%s: %s", name, v)
			}
			got = append(got, l...)
			if c != "" {
				name += " " + c
			}
			w := sections[name]
			for i := range max(len(got), len(w)) {
				var a, b string
				if i < len(got) {
					a = got[i]
				}
				if i < len(w) {
					b = w[i]
				}
				if a != b {
					t.Errorf("%s, line %d:\n got %q\nwant %q", name, i+1, a, b)
				}
			}
		}
		step("goto", func() (*Response, error) { return p.Goto(ctx, srv.URL+"/a"+q, GotoOptions{}) }, true)
		step("edit", func() (*Response, error) {
			for _, f := range [][2]string{{"#t", "typed"}, {"#t2", "two"}} {
				must(p.Locator(f[0]).Fill(ctx, f[1]))
			}
			must(p.Locator("#cb").Check(ctx))
			must(p.Locator("#r2").Check(ctx))
			_, err := p.Locator("#s").SelectOption(ctx, "z")
			must(err)
			_, err = p.Locator("#m").SelectOption(ctx, "p", "r")
			must(err)
			for _, f := range [][2]string{{"#ta", "area"}, {"#off", "offv"}, {"#pw", "secret"}, {"#num", "42"}, {"#col", "#ff0000"},
				{"#dt", "2020-02-03"}, {"#named", "nm"}, {"#goff", "goffv"}, {"#loose", "loosev"}, {"#dyn", "dynv"}} {
				must(p.Locator(f[0]).Fill(ctx, f[1]))
			}
			_, err = p.Evaluate(ctx, `() => {
				document.getElementById('h').value = 'h1';
				document.getElementById('rng').value = '80';
				document.getElementById('ce').textContent = 'ce1';
				history.replaceState({ k: 'v' }, '');
				scrollTo(0, 1500);
			}`, nil)
			return nil, err
		}, false)
		step("away", func() (*Response, error) { return p.Goto(ctx, srv.URL+"/b"+q, GotoOptions{}) }, true)
		step("back", func() (*Response, error) { return p.Back(ctx, GotoOptions{}) }, true)
		step("forward", func() (*Response, error) { return p.Forward(ctx, GotoOptions{}) }, true)
		step("back2", func() (*Response, error) { return p.Back(ctx, GotoOptions{}) }, true)
		step("edit2", func() (*Response, error) {
			must(p.Locator("#t").Fill(ctx, "again"))
			_, err := p.Evaluate(ctx, `() => { scrollTo(0, 700) }`, nil)
			return nil, err
		}, false)
		step("reload", func() (*Response, error) { return p.Reload(ctx, GotoOptions{}) }, true)
		must(bc.Close())
	}
}

// TestBackReferrerChrome has a page a link made go elsewhere and back, be
// reloaded by the user and by itself, and go back and forward again, as
// testdata/back/ref.want has Chrome 143 do through Playwright 1.58
// (zz_loc/back/ref.mjs): each entry keeps the referrer its document had,
// which going back to it and the user's reload give it again, and the
// origin that made it, which Sec-Fetch-Site is reckoned from, while a page
// that reloads itself is its own referrer from then on.
func TestBackReferrerChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/back/ref.want")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	origin := regexp.MustCompile(`http://127\.0\.0\.1:\d+`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		seen = append(seen, r.URL.RequestURI()+" referer="+origin.ReplaceAllString(r.Referer(), "")+" site="+r.Header.Get("Sec-Fetch-Site")+
			" user="+r.Header.Get("Sec-Fetch-User"))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/a" {
			w.Write([]byte(`<title>a</title><a id=l href="/c">c</a>`))
			return
		}
		w.Write([]byte(`<title>x</title><script>document.title = location.pathname + ' ref=' + document.referrer.replace(location.origin, '')</script>`))
	}))
	defer srv.Close()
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
	ctx := context.Background()
	var got []string
	step := func(name string, f func() error) {
		t.Helper()
		mu.Lock()
		seen = nil
		mu.Unlock()
		if err := f(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		title, err := p.Title(ctx)
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		s, err := json.Marshal(append([]string{}, seen...))
		mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		q, err := json.Marshal(title)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, name+" "+string(q)+" "+string(s))
	}
	nav := func(f func(context.Context, GotoOptions) (*Response, error)) func() error {
		return func() error {
			_, err := f(ctx, GotoOptions{})
			return err
		}
	}
	step("goto a", func() error {
		_, err := p.Goto(ctx, srv.URL+"/a", GotoOptions{})
		return err
	})
	step("click", func() error {
		if err := p.Locator("#l").Click(ctx); err != nil {
			return err
		}
		return p.WaitForURL(ctx, Glob("**/c"), GotoOptions{})
	})
	step("goto b", func() error {
		_, err := p.Goto(ctx, srv.URL+"/b", GotoOptions{})
		return err
	})
	step("back", nav(p.Back))
	step("reload", nav(p.Reload))
	step("script reload", func() error {
		if _, err := p.Evaluate(ctx, "() => { window.old = 1; location.reload(); }", nil); err != nil {
			return err
		}
		_, err := p.WaitForFunction(ctx, "() => !window.old && document.readyState === 'complete'", nil)
		return err
	})
	step("back2", nav(p.Back))
	step("forward", nav(p.Forward))
	w := strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	for i := range max(len(got), len(w)) {
		var a, b string
		if i < len(got) {
			a = got[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, a, b)
		}
	}
}

// TestLocationBaseChrome checks that location's setters and
// window.open parse a URL against the document's base URL, as Chrome 143
// does, not its URL.
func TestLocationBaseChrome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><base href="/sub/dir/"><title>t</title>`)
	}))
	defer srv.Close()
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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, c := range []struct{ js, want string }{
		{"location.href='x'", "/sub/dir/x"},
		{"location.assign('y?q')", "/sub/dir/y?q"},
		{"location.replace('../z')", "/sub/z"},
		{"window.open('w','_self')", "/sub/dir/w"},
		{"location='v'", "/sub/dir/v"},
	} {
		if _, err := p.Goto(ctx, srv.URL+"/p", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Evaluate(ctx, c.js, nil); err != nil {
			t.Fatalf("%s: %v", c.js, err)
		}
		if err := p.WaitForURL(ctx, Glob(srv.URL+c.want), GotoOptions{}); err != nil {
			at, _ := p.URL(ctx)
			t.Errorf("%s: at %s, want %s: %v", c.js, at, c.want, err)
		}
	}
}

// TestBackFaceChrome has a page whose form-associated custom elements a
// script gives values and states go to another page and back, as
// testdata/back/face.want has Chrome 143 do through Playwright
// (zz_loc/restore/rec.mjs): the formStateRestoreCallbacks the elements
// have and when, those a definition upgrades as it does and the others
// once the page is parsed, and the values they submit, which Blink
// restores too, as it reads back what it kept of strings, files and
// FormData.
func TestBackFaceChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/back/face.want")
	if err != nil {
		t.Fatal(err)
	}
	pageF, err := os.ReadFile("testdata/back/face.html")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/f":
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(pageF)
		case "/b":
			w.Write([]byte("<!doctype html><title>b</title>b"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	bc, err := b.NewContext(ContextOptions{})
	must(err)
	p, err := bc.NewPage()
	must(err)
	report := func() string {
		v, err := p.Evaluate(ctx, `new Promise(r => setTimeout(r, 300)).then(() => report())`, nil)
		must(err)
		var s string
		must(json.Unmarshal(v, &s))
		return s
	}
	_, err = p.Goto(ctx, srv.URL+"/f", GotoOptions{})
	must(err)
	got := []string{"first: " + report()}
	_, err = p.Evaluate(ctx, `() => fill()`, nil)
	must(err)
	_, err = p.Goto(ctx, srv.URL+"/b", GotoOptions{})
	must(err)
	_, err = p.Back(ctx, GotoOptions{})
	must(err)
	got = append(got, "back: "+report())
	for i, w := range strings.Split(strings.TrimRight(string(want), "\n"), "\n") {
		if i >= len(got) || got[i] != w {
			t.Errorf("got\n%s\nwant\n%s", got[min(i, len(got)-1)], w)
		}
	}
}

// TestBackRestoreOrderChrome types into a page's controls, goes to
// another page and back, and compares when the page's scripts see the
// controls' state come back with when Chrome 143 has them see it
// (testdata/back/restore.want, recorded by zz_loc/back-restore.mjs):
// after the load event, before pageshow.
func TestBackRestoreOrderChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/back/restore.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/back/restore.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/other":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("other"))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(src)
		}
	}))
	defer srv.Close()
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
	ctx := context.Background()
	var mu sync.Mutex
	var got []string
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, m.Text)
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = p.Goto(ctx, srv.URL+"/", GotoOptions{})
	must(err)
	must(p.Locator("#t").Fill(ctx, "typed"))
	must(p.Locator("#c").Check(ctx))
	_, err = p.Goto(ctx, srv.URL+"/other", GotoOptions{})
	must(err)
	mu.Lock()
	got = nil
	mu.Unlock()
	_, err = p.Back(ctx, GotoOptions{})
	must(err)
	time.Sleep(1500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("logged\n%s\nwant\n%s", g, w)
	}
}

// TestBackFilesChrome gives a file input a file from the disk and another
// files given whole, goes to another page and back, and compares what the
// page sees with what Chrome 143 has it see (testdata/back/files.want,
// recorded by zz_loc/back-files.mjs): the file from the disk read again,
// with no events, and the others gone.
func TestBackFilesChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/back/files.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/back/files.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/other" {
			w.Write([]byte("other"))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Write(src)
	}))
	defer srv.Close()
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
	ctx := context.Background()
	var mu sync.Mutex
	var got []string
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, m.Text)
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = p.Goto(ctx, srv.URL+"/", GotoOptions{})
	must(err)
	must(p.Locator("#p").SetInputFiles(ctx, InputFile{Path: "testdata/back/a.txt"}))
	must(p.Locator("#b").SetInputFiles(ctx, InputFile{Name: "x.bin", MimeType: "application/octet-stream", Buffer: []byte("abc")},
		InputFile{Name: "y.txt", MimeType: "text/plain", Buffer: []byte("defg")}))
	must(p.Locator("#t").Fill(ctx, "typed"))
	mu.Lock()
	got = nil
	mu.Unlock()
	_, err = p.Goto(ctx, srv.URL+"/other", GotoOptions{})
	must(err)
	_, err = p.Back(ctx, GotoOptions{})
	must(err)
	time.Sleep(time.Second)
	mu.Lock()
	defer mu.Unlock()
	if g, w := strings.Join(got, "\n"), strings.TrimSpace(string(want)); g != w {
		t.Errorf("logged\n%s\nwant\n%s", g, w)
	}
}

// TestBackPostChrome posts a form, goes on to another page and back, and
// reloads, as Chrome 143 does (zz_loc/postback.mjs): going back loads
// the posted page from the HTTP cache, without asking the server, whatever
// its Cache-Control says but no-store, which fails it with
// net::ERR_CACHE_MISS; a reload posts it again. A form's post asks for
// max-age=0.
func TestBackPostChrome(t *testing.T) {
	var mu sync.Mutex
	var out []string
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		out = append(out, fmt.Sprintf("server %s %s %s cc=%s", r.Method, r.URL.RequestURI(), body, cmp.Or(r.Header.Get("Cache-Control"), "-")))
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/form":
			fmt.Fprintf(w, `<link rel=icon href="data:,"><form method=post action="/result%s"><input name=a value=1><button>go</button></form>`, strings.TrimPrefix(r.URL.RequestURI(), "/form"))
		case "/result":
			switch r.URL.RawQuery {
			case "nostore":
				w.Header().Set("Cache-Control", "no-store")
			case "nocache":
				w.Header().Set("Cache-Control", "no-cache")
			case "maxage0":
				w.Header().Set("Cache-Control", "max-age=0")
			}
			n++
			fmt.Fprintf(w, `<link rel=icon href="data:,"><title>r%d</title>result %d`, n, n)
		default:
			w.Write([]byte(`<link rel=icon href="data:,"><title>other</title>other`))
		}
	}))
	ctx := context.Background()
	first := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	c := first.c
	first.Close()
	note := func(s string) {
		mu.Lock()
		out = append(out, s)
		mu.Unlock()
	}
	for _, v := range []string{"", "?nostore", "?nocache", "?maxage0"} {
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		note("== " + cmp.Or(v, "plain"))
		if _, err := p.Goto(ctx, srv.URL+"/form"+v, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := p.Locator("button").Click(ctx); err != nil {
			t.Fatal(err)
		}
		if err := p.WaitForURL(ctx, Glob("**/result*"), GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		title, _ := p.Title(ctx)
		note("title " + title)
		if _, err := p.Goto(ctx, srv.URL+"/other", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if r, err := p.Back(ctx, GotoOptions{}); err != nil {
			e := err.Error()
			note("back error " + e[strings.LastIndex(e, "net::"):])
		} else {
			title, _ := p.Title(ctx)
			n, _ := p.Evaluate(ctx, "history.length", nil)
			u, _ := p.URL(ctx)
			note(fmt.Sprintf("back status=%d title=%s url=%s entries=%s", r.Status, title, strings.TrimPrefix(u, srv.URL), n))
			if r, err := p.Reload(ctx, GotoOptions{}); err != nil {
				note("reload error " + err.Error())
			} else {
				title, _ := p.Title(ctx)
				note(fmt.Sprintf("reload status=%d title=%s", r.Status, title))
			}
		}
		p.Close()
	}
	mu.Lock()
	got := strings.Join(out, "\n")
	mu.Unlock()
	want := `== plain
server GET /form  cc=-
server POST /result a=1 cc=max-age=0
title r1
server GET /other  cc=-
back status=200 title=r1 url=/result entries=4
server POST /result a=1 cc=max-age=0
reload status=200 title=r2
== ?nostore
server GET /form?nostore  cc=-
server POST /result?nostore a=1 cc=max-age=0
title r3
server GET /other  cc=-
back error net::ERR_CACHE_MISS
== ?nocache
server GET /form?nocache  cc=-
server POST /result?nocache a=1 cc=max-age=0
title r4
server GET /other  cc=-
back status=200 title=r4 url=/result?nocache entries=4
server POST /result?nocache a=1 cc=max-age=0
reload status=200 title=r5
== ?maxage0
server GET /form?maxage0  cc=-
server POST /result?maxage0 a=1 cc=max-age=0
title r6
server GET /other  cc=-
back status=200 title=r6 url=/result?maxage0 entries=4
server POST /result?maxage0 a=1 cc=max-age=0
reload status=200 title=r7`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestFrameBackPostChrome is TestBackPostChrome for a frame: a form in it
// posts, the frame goes on to another page and back, which loads what was
// posted from the HTTP cache, but for no-store, which loads it again, and
// the frame reloads, posting again, as in Chrome 143
// (zz_loc/frame-postback.mjs). Chrome's error page is at
// chrome-error://chromewebdata/, and reloads as itself; avrid's is at the
// URL that failed, so the test stops at it.
func TestFrameBackPostChrome(t *testing.T) {
	var mu sync.Mutex
	var out []string
	note := func(s string) {
		mu.Lock()
		out = append(out, s)
		mu.Unlock()
	}
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		note(fmt.Sprintf("server %s %s %s cc=%s", r.Method, r.URL.RequestURI(), body, cmp.Or(r.Header.Get("Cache-Control"), "-")))
		w.Header().Set("Content-Type", "text/html")
		q := ""
		if r.URL.RawQuery != "" {
			q = "?" + r.URL.RawQuery
		}
		switch r.URL.Path {
		case "/top":
			fmt.Fprintf(w, `<link rel=icon href="data:,"><iframe name=f src="/form%s"></iframe>`, q)
		case "/form":
			fmt.Fprintf(w, `<form method=post action="/result%s"><input name=a value=1><button>go</button></form>`, q)
		case "/result":
			if q == "?nostore" {
				w.Header().Set("Cache-Control", "no-store")
			}
			mu.Lock()
			n++
			fmt.Fprintf(w, `<title>r%d</title>result %d`, n, n)
			mu.Unlock()
		default:
			w.Write([]byte(`<title>other</title>other`))
		}
	}))
	ctx := context.Background()
	first := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	for i, v := range []string{"", "?nostore"} {
		p := first
		if i > 0 {
			var err error
			if p, err = first.c.NewPage(); err != nil {
				t.Fatal(err)
			}
		}
		note("== " + cmp.Or(v, "plain"))
		if _, err := p.Goto(ctx, srv.URL+"/top"+v, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		f := func() *Frame { return p.Frame(FrameOptions{Name: "f"}) }
		title := func() string {
			s, err := f().Title(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		length := func() string {
			v, err := p.Evaluate(ctx, "history.length", nil)
			if err != nil {
				t.Fatal(err)
			}
			return string(v)
		}
		if err := f().Locator("button").Click(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		note("frame " + title())
		if _, err := f().Evaluate(ctx, "() => { location.href = '/other' }", nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		note("frame " + title() + " length=" + length())
		if _, err := p.Evaluate(ctx, "() => history.back()", nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(800 * time.Millisecond)
		u, err := f().URL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v != "" {
			note("back frame " + title() + " length=" + length())
			continue
		}
		note("back frame " + title() + " " + strings.TrimPrefix(strings.SplitN(u, "?", 2)[0], srv.URL) + " length=" + length())
		f().Evaluate(ctx, "() => location.reload()", nil)
		time.Sleep(800 * time.Millisecond)
		note("reload frame " + title())
	}
	mu.Lock()
	got := strings.Join(out, "\n")
	mu.Unlock()
	want := `== plain
server GET /top  cc=-
server GET /form  cc=-
server POST /result a=1 cc=max-age=0
frame r1
server GET /other  cc=-
frame other length=4
back frame r1 /result length=4
server POST /result a=1 cc=max-age=0
reload frame r2
== ?nostore
server GET /top?nostore  cc=-
server GET /form?nostore  cc=-
server POST /result?nostore a=1 cc=max-age=0
frame r3
server GET /other  cc=-
frame other length=4
back frame 127.0.0.1 length=4`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
