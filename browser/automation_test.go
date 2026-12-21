package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/js"
)

var update = flag.Bool("update", false, "rewrite the snapshot goldens")

// newAutomated is a page of a new context of a new browser with options
// opt, closed when the test ends, and a server of pages: each path of
// pages answered with its HTML, /favicon.ico with no content.
func newAutomated(t *testing.T, opt ContextOptions, pages map[string]string) (*Page, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := pages[r.URL.Path]
		if !ok && r.URL.Path == "/favicon.ico" {
			// The favicon Chrome asks for after load, which is none, that
			// no test is about.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(s, "redirect:") {
			http.Redirect(w, r, strings.TrimPrefix(s, "redirect:"), http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("X-Test", r.URL.Path)
		w.Write([]byte(s))
	}))
	return newAutomatedOn(t, opt, srv), srv
}

// newAutomatedOn is a page of a new context, srv closed with it.
func newAutomatedOn(t *testing.T, opt ContextOptions, srv *httptest.Server) *Page {
	t.Helper()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	c, err := b.NewContext(opt)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if (c.child != nil) != b.opt.Process {
		t.Fatalf("a context in a child process: %v, want %v", c.child != nil, b.opt.Process)
	}
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
		srv.Close()
	})
	return p
}

// eval is what p's src comes to, as JSON, failing the test if it fails.
func eval(t *testing.T, p *Page, src string) string {
	t.Helper()
	v, err := p.Evaluate(context.Background(), src, nil)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return string(v)
}

// TestGoto checks Goto loads a page as far as asked and gives the server's
// answer: its final URL past a redirect, status and headers; and that
// Title, URL, Back, Forward and Reload work on the page it loaded.
func TestGoto(t *testing.T) {
	ctx := context.Background()
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{
		"/a":     `<!doctype html><title> A  page </title><p>a`,
		"/b":     `<!doctype html><title>B</title><script>addEventListener('load', () => document.title += ' loaded')</script>`,
		"/r":     "redirect:/b?from=r",
		"/count": `<!doctype html><title>count</title><script>sessionStorage.n = +(sessionStorage.n || 0) + 1</script>`,
	})
	r, err := p.Goto(ctx, srv.URL+"/a", GotoOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r.URL != srv.URL+"/a" || r.Status != 200 || r.Header.Get("X-Test") != "/a" {
		t.Errorf("going to /a: %+v", r)
	}
	if s, err := p.Title(ctx); err != nil || s != "A page" {
		t.Errorf("the title is %q, %v, want %q", s, err, "A page")
	}
	r, err = p.Goto(ctx, srv.URL+"/r", GotoOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r.URL != srv.URL+"/b?from=r" || r.Status != 200 {
		t.Errorf("going to /r: %+v", r)
	}
	if s, err := p.Title(ctx); err != nil || s != "B loaded" {
		t.Errorf("past load, the title is %q, %v", s, err)
	}
	if u, err := p.URL(ctx); err != nil || u != srv.URL+"/b?from=r" {
		t.Errorf("the URL is %q, %v", u, err)
	}
	if r, err := p.Back(ctx, GotoOptions{}); err != nil || r == nil || r.URL != srv.URL+"/a" {
		t.Errorf("going back: %+v, %v", r, err)
	}
	if r, err := p.Forward(ctx, GotoOptions{}); err != nil || r == nil || r.URL != srv.URL+"/b?from=r" {
		t.Errorf("going forward: %+v, %v", r, err)
	}
	if r, err := p.Forward(ctx, GotoOptions{}); err != nil || r != nil {
		t.Errorf("going forward from the last entry: %+v, %v, want no response", r, err)
	}
	if _, err := p.Goto(ctx, srv.URL+"/count", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Reload(ctx, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	// The page's about:blank is an entry, as Playwright has Chrome open
	// a page.
	if got := eval(t, p, "sessionStorage.n + ' ' + history.length"); got != `"2 4"` {
		t.Errorf("after a reload, runs and entries %s, want 2 4", got)
	}
	if _, err := p.Goto(ctx, srv.URL+"/none", GotoOptions{}); err != nil {
		t.Errorf("a 404: %v", err)
	}
	if _, err := p.Goto(ctx, "http://127.0.0.1:1/", GotoOptions{}); err == nil {
		t.Error("going where nothing answers succeeded")
	}
}

// TestWaitUntil checks how far Goto waits for: a document whose image is
// slow is parsed, its DOMContentLoaded fired, long before its load fires,
// and the network is idle only half a second after its last request; one
// that streams never is.
func TestWaitUntil(t *testing.T) {
	release, late := make(chan struct{}), make(chan struct{})
	var once, lateOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow.png":
			<-release
			http.NotFound(w, r)
		case "/busy":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><script>
addEventListener('load', () => {
  for (const t = performance.now(); performance.now() - t < 700;);
  fetch('/later').then(() => window.later = true);
});
</script>`))
		case "/later":
			time.Sleep(200 * time.Millisecond)
			w.Write([]byte("later"))
		case "/late":
			select {
			case <-late:
			case <-r.Context().Done():
				return
			}
			w.Write([]byte("late"))
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/stream":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><script>new EventSource('/events')</script>`))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><img src="/slow.png"><script>
addEventListener('load', () => fetch('/late').then(() => window.late = true));
</script>`))
		}
	}))
	defer srv.Close()
	defer once.Do(func() { close(release) })
	defer lateOnce.Do(func() { close(late) })
	b, _ := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	defer b.Close()
	c, _ := b.NewContext(ContextOptions{NavigationTimeout: time.Minute})
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{WaitUntil: WaitDOMContentLoaded}); err != nil {
		t.Fatal(err)
	}
	if got := eval(t, p, "document.readyState"); got != `"interactive"` {
		t.Errorf("at domcontentloaded, readyState is %s", got)
	}
	once.Do(func() { close(release) })
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{WaitUntil: WaitLoad}); err != nil {
		t.Fatal(err)
	}
	if got := eval(t, p, "document.readyState + ' ' + !!window.late"); got != `"complete false"` {
		t.Errorf("at load, %s", got)
	}
	lateOnce.Do(func() { close(late) })
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{WaitUntil: WaitNetworkIdle}); err != nil {
		t.Fatal(err)
	}
	if got := eval(t, p, "!!window.late"); got != "true" {
		t.Errorf("at networkidle, the fetch after load has not ended")
	}
	// A load listener that runs past the network's half second of quiet
	// before it fetches: the fetch is made, though not yet in flight.
	if _, err := p.Goto(ctx, srv.URL+"/busy", GotoOptions{WaitUntil: WaitNetworkIdle}); err != nil {
		t.Fatal(err)
	}
	if got := eval(t, p, "!!window.later"); got != "true" {
		t.Errorf("at networkidle, the fetch of a slow load listener has not ended")
	}
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := p.Goto(sctx, srv.URL+"/stream", GotoOptions{WaitUntil: WaitNetworkIdle}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting for a page that streams to be idle: %v, want a timeout", err)
	}
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{WaitUntil: "never"}); err == nil {
		t.Error("an unknown WaitUntil was taken")
	}
}

// TestNavigationHook checks the hook is asked before each navigation to
// another document, whatever starts it, and each redirect: one it refuses
// leaves the page where it was, with its history, and Goto returns its
// error.
func TestNavigationHook(t *testing.T) {
	errNo := errors.New("not there")
	var mu sync.Mutex
	var asked []string
	refuse := "/no"
	p, srv := newAutomated(t, ContextOptions{Navigation: func(n Navigation) error {
		mu.Lock()
		defer mu.Unlock()
		u := n.URL[strings.LastIndexByte(n.URL, '/'):]
		asked = append(asked, fmt.Sprintf("%s redirect=%t", u, n.Redirect))
		if strings.HasPrefix(u, refuse) {
			return errNo
		}
		return nil
	}}, map[string]string{
		"/a":       `<!doctype html><title>a</title><a id=link href="/no-link">x</a><form id=form action="/no-form"></form>`,
		"/to-no":   "redirect:/no-redirect",
		"/refresh": `<!doctype html><title>refresh</title><meta http-equiv=refresh content="0;url=/no-refresh">`,
	})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/a", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, srv.URL+"/no-goto", GotoOptions{}); !errors.Is(err, errNo) {
		t.Errorf("a refused Goto: %v, want the hook's error", err)
	}
	if _, err := p.Goto(ctx, srv.URL+"/to-no", GotoOptions{}); !errors.Is(err, errNo) {
		t.Errorf("a refused redirect: %v, want the hook's error", err)
	}
	eval(t, p, "link.click()")
	eval(t, p, "form.submit()")
	eval(t, p, "location.href = '/no-location'")
	if _, err := p.Goto(ctx, srv.URL+"/refresh", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	// The refresh is due once the page has loaded.
	time.Sleep(200 * time.Millisecond)
	if got := eval(t, p, "location.pathname + ' ' + history.length"); got != `"/refresh 3"` {
		t.Errorf("after the refused navigations, the page is at %s, want /refresh with 3 entries, about:blank's too", got)
	}
	if _, err := p.Back(ctx, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := eval(t, p, "location.pathname + ' ' + history.length"); got != `"/a 3"` {
		t.Errorf("back past the refused navigations, the page is at %s", got)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"/a redirect=false", "/no-goto redirect=false", "/to-no redirect=false", "/no-redirect redirect=true",
		"/no-link redirect=false", "/no-form? redirect=false", "/no-location redirect=false", "/refresh redirect=false",
		"/no-refresh redirect=false", "/a redirect=false"}
	if got := strings.Join(asked, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("the hook was asked:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

// TestEvaluate checks Evaluate takes an expression, a script or a
// function, which it calls with its argument, awaits a promise, gives
// what a script throws with its stack, stops one that runs on when its
// context ends, the page running on, and fails one whose page goes to
// another document before it settles.
func TestEvaluate(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/": `<!doctype html><title>e</title>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		src  string
		arg  any
		want string
	}{
		{"1 + 2", nil, "3"},
		{"let a = 2; a * 3", nil, "6"},
		{"document.title", nil, `"e"`},
		{"(x) => x.a + x.b.length", map[string]any{"a": 1, "b": []int{1, 2}}, "3"},
		{"function f(s) { return s + '!' }", "hi", `"hi!"`},
		{"async x => { await new Promise(r => setTimeout(r, 10)); return {x, n: null, u: undefined} }", 5, `{"x":5,"n":null}`},
		{"undefined", nil, ""},
		{"() => {}", nil, ""},
		{"[1, 'a', true]", nil, `[1,"a",true]`},
	} {
		v, err := p.Evaluate(ctx, c.src, c.arg)
		if err != nil || string(v) != c.want {
			t.Errorf("%s: %s, %v, want %s", c.src, v, err, c.want)
		}
	}
	for _, src := range []string{"throw new TypeError('boom')", "() => { throw new TypeError('boom') }", "Promise.reject(new TypeError('boom'))"} {
		_, err := p.Evaluate(ctx, src, nil)
		var th *js.Thrown
		if !errors.As(err, &th) || !strings.Contains(th.Message, "boom") || !strings.Contains(th.Stack, "TypeError") {
			t.Errorf("%s: %#v", src, err)
		}
	}
	if v, err := p.Evaluate(ctx, "({a: 12345678901234567890n})", nil); err != nil || string(v) != `{"a":12345678901234567890}` {
		t.Errorf("a BigInt: %s, %v", v, err)
	}
	if _, err := p.Evaluate(ctx, "1 +", nil); err == nil {
		t.Error("a syntax error was taken")
	}
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := p.Evaluate(short, "while (true) {}", nil); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Errorf("a loop ran %v, %v, want it stopped when its context ended", time.Since(start), err)
	}
	stop, cancelStop := context.WithCancel(ctx)
	time.AfterFunc(200*time.Millisecond, cancelStop)
	start = time.Now()
	if _, err := p.Evaluate(stop, "while (true) {}", nil); !errors.Is(err, context.Canceled) || time.Since(start) > 2*time.Second {
		t.Errorf("a loop ran %v, %v, want it stopped when its context was canceled", time.Since(start), err)
	}
	if got := eval(t, p, "'still ' + document.title"); got != `"still e"` {
		t.Errorf("after a script was stopped, %s", got)
	}
	var err error
	done := make(chan struct{})
	go func() {
		_, err = p.Evaluate(ctx, "new Promise(() => {})", nil)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := p.Reload(ctx, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	<-done
	if !errors.Is(err, ErrContextDestroyed) {
		t.Errorf("a promise whose page went to another document: %v", err)
	}
}

// TestContexts checks two contexts keep their cookies and storage apart,
// and that two pages of one share them.
func TestContexts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/set" {
			http.SetCookie(w, &http.Cookie{Name: "c", Value: "1"})
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><title>c</title>`))
	}))
	defer srv.Close()
	b, _ := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	defer b.Close()
	ctx := context.Background()
	page := func(c *Context, path string) *Page {
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Goto(ctx, srv.URL+path, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	c1, _ := b.NewContext(ContextOptions{})
	c2, _ := b.NewContext(ContextOptions{})
	a := page(c1, "/set")
	eval(t, a, "localStorage.k = 'v'")
	same, other := page(c1, "/"), page(c2, "/")
	if got := eval(t, same, "document.cookie + ' ' + localStorage.k"); got != `"c=1 v"` {
		t.Errorf("a page of the same context sees %s", got)
	}
	if got := eval(t, other, "document.cookie + ' ' + localStorage.k"); got != `" undefined"` {
		t.Errorf("a page of another context sees %s", got)
	}
	if err := c1.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Title(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("a page of a context closed: %v", err)
	}
	if _, err := c1.NewPage(); !errors.Is(err, ErrClosed) {
		t.Errorf("a new page of a context closed: %v", err)
	}
	if got := eval(t, other, "document.title"); got != `"c"` {
		t.Errorf("a page of another context after one closed: %s", got)
	}
}

// TestConsoleAndDialogs checks the page's console messages, uncaught
// errors and dialogs reach their handlers, and that with none a dialog is
// dismissed.
func TestConsoleAndDialogs(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/": `<!doctype html><title>d</title>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := eval(t, p, "[confirm('c?'), prompt('p?', 'x')]"); got != "[false,null]" {
		t.Errorf("with no handler, confirm and prompt give %s", got)
	}
	var mu sync.Mutex
	var seen []string
	p.OnConsole(func(m ConsoleMessage) {
		mu.Lock()
		seen = append(seen, m.Level+": "+m.Text)
		mu.Unlock()
	})
	p.OnError(func(err error) {
		mu.Lock()
		seen = append(seen, "error: "+err.Error())
		mu.Unlock()
	})
	p.OnDialog(func(d Dialog) (bool, string) {
		mu.Lock()
		seen = append(seen, d.Kind+": "+d.Message+" "+d.Default)
		mu.Unlock()
		return d.Kind != "confirm", "typed"
	})
	if got := eval(t, p, "alert('a!'); console.log('hi', 1); [confirm('c?'), prompt('p?', 'x')]"); got != `[false,"typed"]` {
		t.Errorf("answered, confirm and prompt give %s", got)
	}
	// The handlers have run by the time the call that caused them returns.
	mu.Lock()
	got, want := strings.Join(seen, "\n"), "alert: a! \nlog: hi 1\nconfirm: c? \nprompt: p? x"
	mu.Unlock()
	if got != want {
		t.Errorf("as the call returned, the handlers had seen:\n%s\nwant:\n%s", got, want)
	}
	for i := range 20 {
		eval(t, p, fmt.Sprintf("console.info('last', %d)", i))
		mu.Lock()
		last := seen[len(seen)-1]
		mu.Unlock()
		if want := fmt.Sprint("info: last ", i); last != want {
			t.Fatalf("as the call returned, the handlers had last seen %q, want %q", last, want)
		}
	}
	eval(t, p, "setTimeout(() => { throw new Error('late') })")
	for end := time.Now().Add(5 * time.Second); ; {
		mu.Lock()
		got = strings.Join(seen, "\n")
		mu.Unlock()
		if strings.Contains(got, "late") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the handlers saw:\n%s\nand not the error thrown later", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestScreenshot checks a screenshot is the viewport as the page shows it.
func TestScreenshot(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 200}, map[string]string{
		"/": `<!doctype html><body style="margin:0;background:#0f0"><div style="height:50px;background:#f00"></div>`,
	})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	b, err := p.Screenshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if r := img.Bounds(); r.Dx() != 300 || r.Dy() != 200 {
		t.Fatalf("the screenshot is %v, want the 300x200 viewport", r)
	}
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{{10, 10, color.RGBA{255, 0, 0, 255}}, {10, 100, color.RGBA{0, 255, 0, 255}}} {
		if got := color.RGBAModel.Convert(img.At(c.x, c.y)); got != c.want {
			t.Errorf("at %d,%d the screenshot is %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// TestHungPage checks a page whose goroutine stops taking steps fails the
// call it hangs, and every call after, and closes without waiting for it.
func TestHungPage(t *testing.T) {
	p, _ := newAutomated(t, ContextOptions{ScriptTimeout: time.Second}, nil)
	defer func(m time.Duration) { hangMargin = m }(hangMargin)
	hangMargin = 100 * time.Millisecond
	block := make(chan struct{})
	defer close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := p.do(ctx, func(*Tab) (func() (bool, error), error) {
		<-block
		return nil, nil
	})
	if !errors.Is(err, ErrHung) {
		t.Fatalf("a call that hangs: %v, want ErrHung", err)
	}
	if _, err := p.Title(context.Background()); !errors.Is(err, ErrHung) {
		t.Errorf("a call after: %v, want ErrHung", err)
	}
	start := time.Now()
	if err := p.Close(); err != nil || time.Since(start) > 3*time.Second {
		t.Errorf("closing took %v, %v", time.Since(start), err)
	}
}

// TestSnapshot checks a page's snapshot against its golden, avrid's own,
// in testdata/snapshot, rewritten with -update; that a ref stays the same
// across snapshots and names the element to Text; and that refs go stale
// once their element leaves the document, and once the page leaves it.
func TestSnapshot(t *testing.T) {
	src, err := os.ReadFile("testdata/snapshot/page.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/": string(src), "/b": `<!doctype html><p>b`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := p.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	golden := "testdata/snapshot/page.txt"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("snapshot:\n%s\nwant:\n%s", got, want)
	}
	again, err := p.Snapshot(ctx)
	if err != nil || again != got {
		t.Errorf("a second snapshot differs:\n%s", again)
	}
	ref := refNamed(t, got, `heading "Welcome back"`)
	if s, err := p.Text(ctx, ref); err != nil || s != "Welcome back" {
		t.Errorf("the heading's text: %q, %v", s, err)
	}
	eval(t, p, "document.querySelector('h1').remove()")
	if _, err := p.Text(ctx, ref); !errors.Is(err, ErrStaleRef) {
		t.Errorf("the text of a ref whose element left: %v", err)
	}
	if _, err := p.Text(ctx, "e999"); err == nil || errors.Is(err, ErrStaleRef) {
		t.Errorf("an unknown ref: %v", err)
	}
	ref = refNamed(t, got, `button "Bold"`)
	if _, err := p.Goto(ctx, srv.URL+"/b", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Text(ctx, ref); !errors.Is(err, ErrStaleRef) {
		t.Errorf("a ref of a document the page left: %v", err)
	}
}

// refNamed is the ref on the line of snapshot s that has what.
func refNamed(t *testing.T, s, what string) string {
	t.Helper()
	for _, l := range strings.Split(s, "\n") {
		if i := strings.Index(l, "[ref="); i >= 0 && strings.Contains(l, what) {
			return l[i+5 : i+strings.IndexByte(l[i:], ']')]
		}
	}
	t.Fatalf("no %s in\n%s", what, s)
	return ""
}

// TestUnload checks the events a page and its frame get as the page goes
// to another document, against those Chrome 143 fires in
// testdata/lifecycle: beforeunload in each, then pagehide,
// visibilitychange and unload in the page and then in the frame.
func TestUnload(t *testing.T) {
	pages := map[string]string{}
	for _, f := range []string{"a", "f", "b"} {
		b, err := os.ReadFile("testdata/lifecycle/" + f + ".html")
		if err != nil {
			t.Fatal(err)
		}
		pages["/"+f+".html"] = string(b)
	}
	want, err := os.ReadFile("testdata/lifecycle/a.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{}, pages)
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/a.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	eval(t, p, "localStorage.log = ''")
	if _, err := p.Goto(ctx, srv.URL+"/b.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := json.Unmarshal([]byte(eval(t, p, "localStorage.log.split('|').join('\\n').trim()")), &got); err != nil {
		t.Fatal(err)
	}
	if got != strings.TrimSpace(string(want)) {
		t.Errorf("events:\n%s\nwant:\n%s", got, want)
	}
}

// TestBeforeUnload checks that a page asking to stay gets a dialog only
// once the user has acted on it, as in Chrome, whose answer decides
// whether a navigation goes, failing it with ErrStayed if not; that
// returning a value from onbeforeunload and setting returnValue ask as
// canceling does; and that with no dialog handler the page goes.
func TestBeforeUnload(t *testing.T) {
	for _, ask := range []string{
		"onbeforeunload = e => e.preventDefault()",
		"onbeforeunload = () => 'stay'",
		"addEventListener('beforeunload', e => e.returnValue = 'stay')",
	} {
		t.Run(ask, func(t *testing.T) {
			p, srv := newAutomated(t, ContextOptions{}, map[string]string{
				"/":  `<!doctype html><button onclick="1">Act</button><script>` + ask + `</script>`,
				"/b": `<!doctype html><p>b`})
			ctx := context.Background()
			var asked []Dialog
			answer := false
			p.OnDialog(func(d Dialog) (bool, string) {
				asked = append(asked, d)
				return answer, ""
			})
			goTo := func(u string) error {
				_, err := p.Goto(ctx, srv.URL+u, GotoOptions{})
				return err
			}
			if err := goTo("/"); err != nil {
				t.Fatal(err)
			}
			if err := goTo("/"); err != nil || len(asked) != 0 {
				t.Fatalf("leaving a page the user has not acted on: %v, asked %v", err, asked)
			}
			snap, err := p.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Click(ctx, refNamed(t, snap, `button "Act"`)); err != nil {
				t.Fatal(err)
			}
			if err := goTo("/b"); !errors.Is(err, ErrStayed) || len(asked) != 1 || asked[0].Kind != "beforeunload" {
				t.Fatalf("declining: %v, asked %v", err, asked)
			}
			if u, _ := p.URL(ctx); u != srv.URL+"/" {
				t.Fatalf("after declining, at %s", u)
			}
			answer = true
			if err := goTo("/b"); err != nil || len(asked) != 2 {
				t.Fatalf("accepting: %v, asked %v", err, asked)
			}
			if err := goTo("/"); err != nil {
				t.Fatal(err)
			}
			if snap, err = p.Snapshot(ctx); err != nil {
				t.Fatal(err)
			}
			if err := p.Click(ctx, refNamed(t, snap, `button "Act"`)); err != nil {
				t.Fatal(err)
			}
			p.OnDialog(nil)
			if err := goTo("/b"); err != nil {
				t.Fatalf("with no dialog handler: %v", err)
			}
		})
	}
}
