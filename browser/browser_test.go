package browser

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// fakeWindow is a window that keeps what is shown in it.
type fakeWindow struct {
	w, h          int
	frame         *image.RGBA
	title, cursor string
}

func (f *fakeWindow) Poll(time.Duration) []window.Event { return []window.Event{{Kind: window.Close}} }

func (f *fakeWindow) Show(img *image.RGBA, at image.Point) error {
	f.frame = image.NewRGBA(img.Rect)
	copy(f.frame.Pix, img.Pix)
	return nil
}

func (f *fakeWindow) SetTitle(t string) error  { f.title = t; return nil }
func (f *fakeWindow) SetCursor(c string) error { f.cursor = c; return nil }
func (f *fakeWindow) Size() (int, int)         { return f.w, f.h }

var pages = map[string]string{
	"http://test/a": `<!doctype html><title>A</title><body style="margin:0"><a id=link href="b" style="display:block;height:30px">to b</a>`,
	"http://test/b": `<!doctype html><title>B</title><p>b`,
	"http://test/c": `<!doctype html><title>C</title><p>c`,
	"http://test/h": `<!doctype html><title>H</title><body style="margin:0"><style>a{display:block;height:30px}</style>
<a href="#x">x</a><a href="javascript:history.pushState(1, '', '?p')">push</a><a href="b">b</a><script>
onpopstate = e => document.title = 'pop ' + e.state + ' ' + location.href;
</script>`,
	"http://test/drop": `<!doctype html><title>D</title><body style="margin:0"><div id=z style="height:100px"></div><script>
const z = document.getElementById('z'), seen = [];
z.ondragenter = z.ondragover = e => { e.preventDefault(); seen.push(e.type); };
z.ondragleave = e => seen.push(e.type);
z.ondrop = async e => {
	e.preventDefault();
	const f = e.dataTransfer.files;
	document.title = seen.join() + ' ' + f.length + ' ' + f[0].name + ' ' + f[0].type + ' ' + await f[0].text();
};
</script>`,
}

func newTest(t *testing.T) (*Browser, *fakeWindow) {
	t.Helper()
	win := &fakeWindow{w: 640, h: 300}
	b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) {
		if p, ok := pages[strings.TrimSuffix(r.URL, "?p")]; ok {
			return []byte(p), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, win
}

// step handles events as Run does, waits for the pages they load, and
// shows the result.
func step(b *Browser, evs ...window.Event) {
	for _, e := range evs {
		b.handle(e)
	}
	b.act()
	for b.loading != nil {
		l := b.loading
		d := <-l.done
		b.loading = nil
		b.commit(l, d)
		b.show()
		b.rt.Presented()
		b.runLoad()
		b.act()
	}
	b.show()
	b.rt.Presented()
}

func click(x, y float64) []window.Event {
	return []window.Event{
		{Kind: window.MouseMove, X: x, Y: y},
		{Kind: window.MouseDown, X: x, Y: y},
		{Kind: window.MouseUp, X: x, Y: y},
	}
}

func clickButton(t *testing.T, b *Browser, n interface {
	Bounds() (x, y, w, h float64, ok bool)
}) {
	t.Helper()
	x, y, w, h, ok := n.Bounds()
	if !ok {
		t.Fatal("no button")
	}
	step(b, click(x+w/2, y+h/2)...)
}

func typeText(b *Browser, s string) {
	for _, r := range s {
		step(b, window.Event{Kind: window.KeyDown, Key: string(r)}, window.Event{Kind: window.KeyUp, Key: string(r)})
	}
}

func key(k string, m window.Mods) []window.Event {
	return []window.Event{{Kind: window.KeyDown, Key: k, Mods: m}, {Kind: window.KeyUp, Key: k, Mods: m}}
}

func TestBrowser(t *testing.T) {
	b, win := newTest(t)
	b.visit("http://test/a")
	step(b)
	check := func(url string, back, forward bool) {
		t.Helper()
		if b.url != url {
			t.Errorf("at %q, want %q", b.url, url)
		}
		if got := b.bar.address.Value(); got != url {
			t.Errorf("address %q, want %q", got, url)
		}
		if got := !b.bar.back.HasAttr("disabled"); got != back {
			t.Errorf("back enabled %v, want %v", got, back)
		}
		if got := !b.bar.forward.HasAttr("disabled"); got != forward {
			t.Errorf("forward enabled %v, want %v", got, forward)
		}
	}
	check("http://test/a", false, false)
	if win.title != "A" {
		t.Errorf("title %q", win.title)
	}
	// The toolbar on top, the page below it.
	if got := win.frame.RGBAAt(1, 1); got != (color.RGBA{0xf1, 0xf3, 0xf4, 0xff}) {
		t.Errorf("toolbar pixel %v", got)
	}
	if got := win.frame.RGBAAt(600, barHeight+100); got != (color.RGBA{0xff, 0xff, 0xff, 0xff}) {
		t.Errorf("page pixel %v", got)
	}

	step(b, click(5, barHeight+10)...)
	check("http://test/b", true, false)
	clickButton(t, b, b.bar.back)
	check("http://test/a", false, true)
	clickButton(t, b, b.bar.forward)
	check("http://test/b", true, false)

	// Ctrl+L, a URL typed and Enter.
	step(b, key("l", window.Mods{Ctrl: true})...)
	if !b.inBar || !b.bar.addressFocused() {
		t.Fatal("Ctrl+L did not focus the address")
	}
	if s, e, _ := b.bar.address.Selection(); s != 0 || e != len("http://test/b") {
		t.Errorf("address selection %d-%d", s, e)
	}
	typeText(b, "http://test/c")
	step(b, key("Enter", window.Mods{})...)
	check("http://test/c", true, false)
	if b.inBar || win.title != "C" {
		t.Errorf("in bar %v, title %q", b.inBar, win.title)
	}

	// Escape puts the address back.
	ax, ay, aw, ah, _ := b.bar.address.Bounds()
	step(b, click(ax+aw/2, ay+ah/2)...)
	if s, e, _ := b.bar.address.Selection(); !b.inBar || s != 0 || e != len("http://test/c") {
		t.Errorf("clicking the address: in bar %v, selection %d-%d", b.inBar, s, e)
	}
	typeText(b, "junk")
	step(b, key("Escape", window.Mods{})...)
	check("http://test/c", true, false)
	if b.inBar {
		t.Error("still in the address after Escape")
	}

	// A page that does not load says so, at its address.
	step(b, key("l", window.Mods{Ctrl: true})...)
	typeText(b, "nowhere.test")
	step(b, key("Enter", window.Mods{})...)
	check("https://nowhere.test", true, false)
	if win.title != "https://nowhere.test" {
		t.Errorf("title %q", win.title)
	}

	// Alt+Left back, reload keeps the history.
	step(b, key("ArrowLeft", window.Mods{Alt: true})...)
	check("http://test/c", true, true)
	step(b, key("F5", window.Mods{})...)
	check("http://test/c", true, true)

	// Hovering the toolbar's buttons shows their cursor, the page's its.
	x, y, w, h, _ := b.bar.reload.Bounds()
	step(b, window.Event{Kind: window.MouseMove, X: x + w/2, Y: y + h/2})
	if win.cursor != "default" {
		t.Errorf("cursor over reload %q", win.cursor)
	}
	step(b, window.Event{Kind: window.MouseMove, X: ax + aw/2, Y: ay + ah/2})
	if win.cursor != "text" {
		t.Errorf("cursor over the address %q", win.cursor)
	}
}

// TestSessionHistory checks that the address follows the page's own
// entries in its session history, made by fragments and pushState, and
// that back and forward go through them before the pages around it.
func TestSessionHistory(t *testing.T) {
	b, win := newTest(t)
	check := func(url string, back, forward bool) {
		t.Helper()
		if b.url != url || b.bar.address.Value() != url {
			t.Errorf("at %q, address %q, want %q", b.url, b.bar.address.Value(), url)
		}
		if got := !b.bar.back.HasAttr("disabled"); got != back {
			t.Errorf("at %q back enabled %v, want %v", url, got, back)
		}
		if got := !b.bar.forward.HasAttr("disabled"); got != forward {
			t.Errorf("at %q forward enabled %v, want %v", url, got, forward)
		}
	}
	b.visit("http://test/h")
	step(b)
	check("http://test/h", false, false)
	step(b, click(5, barHeight+10)...)
	check("http://test/h#x", true, false)
	step(b, click(5, barHeight+40)...)
	b.rt.Advance(0)
	step(b)
	check("http://test/h?p", true, false)
	clickButton(t, b, b.bar.back)
	b.rt.Advance(0)
	b.rt.Frame()
	step(b)
	check("http://test/h#x", true, true)
	if win.title != "pop null http://test/h#x" {
		t.Errorf("title %q", win.title)
	}
	clickButton(t, b, b.bar.back)
	check("http://test/h", false, true)
	clickButton(t, b, b.bar.forward)
	clickButton(t, b, b.bar.forward)
	b.rt.Advance(0)
	b.rt.Frame()
	step(b)
	check("http://test/h?p", true, false)
	if win.title != "pop 1 http://test/h?p" {
		t.Errorf("title %q", win.title)
	}
	step(b, click(5, barHeight+70)...)
	check("http://test/b", true, false)
	if v, err := b.rt.Run("t", "history.length"); err != nil || v.String() != "4" {
		t.Errorf("history.length %v %v", v, err)
	}
	// Back to the page, loaded again, and back through its entries, each
	// loaded again too.
	clickButton(t, b, b.bar.back)
	check("http://test/h?p", true, true)
	if v, err := b.rt.Run("t", "history.length + ' ' + history.state"); err != nil || v.String() != "4 null" {
		t.Errorf("history.length %v %v", v, err)
	}
	clickButton(t, b, b.bar.back)
	check("http://test/h#x", true, true)
	clickButton(t, b, b.bar.back)
	check("http://test/h", false, true)
	clickButton(t, b, b.bar.forward)
	clickButton(t, b, b.bar.forward)
	check("http://test/h?p", true, true)
	// Typing the address of a fragment of the page goes to it there, as an
	// entry that leaves none forward, firing popstate in the page.
	step(b, key("l", window.Mods{Ctrl: true})...)
	typeText(b, "http://test/h?p#y")
	step(b, key("Enter", window.Mods{})...)
	for range 3 {
		b.rt.Advance(time.Millisecond)
		step(b)
	}
	check("http://test/h?p#y", true, false)
	if win.title != "pop null http://test/h?p#y" {
		t.Errorf("title %q", win.title)
	}
	if v, err := b.rt.Run("t", "history.length"); err != nil || v.String() != "4" {
		t.Errorf("history.length %v %v", v, err)
	}
	// Reload keeps the entries around the page.
	step(b, key("F5", window.Mods{})...)
	check("http://test/h?p#y", true, false)
	clickButton(t, b, b.bar.back)
	check("http://test/h?p", true, true)
}

func TestResize(t *testing.T) {
	b, win := newTest(t)
	b.visit("http://test/b")
	step(b, window.Event{Kind: window.Resize, Width: 400, Height: 200})
	if win.frame.Rect.Dx() != 400 || win.frame.Rect.Dy() != 200 {
		t.Fatalf("frame %v", win.frame.Rect)
	}
	if w, h := b.rt.Page().Viewport(); w != 400 || h != 200-barHeight {
		t.Errorf("page viewport %dx%d", w, h)
	}
	if w, _ := b.bar.p.Viewport(); w != 400 {
		t.Errorf("toolbar width %d", w)
	}
}

func TestURL(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":          "https://example.com",
		" example.com/a?b=c ":  "https://example.com/a?b=c",
		"localhost:8080/x":     "https://localhost:8080/x",
		"https://example.com/": "https://example.com/",
		"about:blank":          "about:blank",
		"/tmp/x.html":          "file:///tmp/x.html",
		"/tmp/x.html#end":      "file:///tmp/x.html#end",
		"file:///tmp/x.html":   "file:///tmp/x.html",
	} {
		if got := URL(in); got != want {
			t.Errorf("URL(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestLoadInBackground loads a page that takes a while while the browser
// goes on taking input, and an image that arrives after the page shows.
func TestLoadInBackground(t *testing.T) {
	var buf bytes.Buffer
	pic := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range pic.Pix {
		pic.Pix[i] = []byte{0, 0x80, 0, 0xff}[i%4]
	}
	if err := png.Encode(&buf, pic); err != nil {
		t.Fatal(err)
	}
	slow, picGate := make(chan struct{}), make(chan struct{})
	win := &fakeWindow{w: 640, h: 300}
	b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) {
		switch r.URL {
		case "http://test/slow":
			<-slow
			return []byte(`<!doctype html><title>Slow</title><body style="margin:0"><img id=i style="display:block;width:40px;height:40px">`), nil
		case "http://test/pic.png":
			<-picGate
			return buf.Bytes(), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })

	b.visit("http://test/slow")
	for _, e := range key("l", window.Mods{Ctrl: true}) {
		b.handle(e)
	}
	b.act()
	b.poll()
	b.show()
	if b.loading == nil || !b.inBar {
		t.Fatalf("loading %v, in bar %v: input waited for the page", b.loading != nil, b.inBar)
	}
	if got := b.bar.address.Value(); got != "http://test/slow" {
		t.Errorf("address while loading %q", got)
	}
	close(slow)
	step(b, key("Escape", window.Mods{})...)
	if b.url != "http://test/slow" || win.title != "Slow" {
		t.Fatalf("at %q, title %q", b.url, win.title)
	}

	b.rt.Page().ElementByID("i").SetAttr("src", "http://test/pic.png")
	if err := b.rt.Frame(); err != nil {
		t.Fatal(err)
	}
	b.show()
	if got := win.frame.RGBAAt(20, barHeight+20); got.G == 0x80 {
		t.Fatal("image drawn before it arrived")
	}
	if !b.waiting() {
		t.Error("not waiting for the image")
	}
	close(picGate)
	<-b.res.arrived
	b.res.arrived <- struct{}{}
	b.poll()
	if err := b.rt.Frame(); err != nil {
		t.Fatal(err)
	}
	b.show()
	if got := win.frame.RGBAAt(20, barHeight+20); got != (color.RGBA{0, 0x80, 0, 0xff}) {
		t.Errorf("image pixel %v", got)
	}
}

// TestPaintBeforeScripts checks that a page is shown as soon as it is
// parsed, before its deferred scripts run and its load event fires, and
// that they run once it has been painted.
func TestPaintBeforeScripts(t *testing.T) {
	win := &fakeWindow{w: 640, h: 300}
	b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) {
		switch r.URL {
		case "http://test/p":
			return []byte(`<!doctype html><title>P</title><body style="margin:0;background:#00f">
<script src="http://test/d.js" defer></script>
<script>addEventListener("load", () => document.title = "loaded")</script>`), nil
		case "http://test/d.js":
			return []byte(`document.body.style.background = "#f00"`), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	b.visit("http://test/p")
	l := b.loading
	l.done <- <-l.done
	if !b.poll() {
		t.Fatal("page not shown")
	}
	b.show()
	if got := win.frame.RGBAAt(20, barHeight+20); got != (color.RGBA{0, 0, 0xff, 0xff}) {
		t.Errorf("first frame %v, not the page as parsed", got)
	}
	if win.title != "P" {
		t.Errorf("title %q before load", win.title)
	}
	if !b.runLoad() || b.runLoad() {
		t.Fatal("load ran other than once")
	}
	if err := b.rt.Frame(); err != nil {
		t.Fatal(err)
	}
	b.show()
	if got := win.frame.RGBAAt(20, barHeight+20); got != (color.RGBA{0xff, 0, 0, 0xff}) {
		t.Errorf("frame after load %v", got)
	}
	if win.title != "loaded" {
		t.Errorf("title %q after load", win.title)
	}
}

// TestRequests checks the headers the browser sends a page, the image it
// shows and the page a link of it goes to, and the Referer of each.
func TestRequests(t *testing.T) {
	var mu sync.Mutex
	got := map[string]http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got[r.URL.Path] = r.Header.Clone()
		mu.Unlock()
		switch r.URL.Path {
		case "/a":
			io.WriteString(w, `<!doctype html><body style="margin:0"><a href="/b#x" style="display:block;height:30px">b</a><img src="/i.png">`)
		case "/b":
			io.WriteString(w, `<!doctype html><p>b`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	win := &fakeWindow{w: 640, h: 300}
	b, err := New(win, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/a")
	step(b)
	step(b, click(5, barHeight+10)...)
	for path, want := range map[string]map[string]string{
		"/a":     {"Accept": accept[page.KindDocument], "Referer": ""},
		"/i.png": {"Accept": accept[page.KindImage], "Referer": srv.URL + "/a"},
		"/b":     {"Accept": accept[page.KindDocument], "Referer": srv.URL + "/a"},
	} {
		mu.Lock()
		h := got[path]
		mu.Unlock()
		if h == nil {
			t.Errorf("%s not asked for", path)
			continue
		}
		want["User-Agent"] = js.UserAgent
		want["Accept-Language"] = js.AcceptLanguage(js.Languages())
		for k, v := range want {
			if h.Get(k) != v {
				t.Errorf("%s: %s %q, want %q", path, k, h.Get(k), v)
			}
		}
	}
}

// TestScriptHeaders checks that the headers a script sets on
// XMLHttpRequest and fetch are sent, but for those the Fetch standard
// keeps from scripts.
func TestScriptHeaders(t *testing.T) {
	var mu sync.Mutex
	got := map[string]http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got[r.URL.Path] = r.Header.Clone()
		mu.Unlock()
		if r.URL.Path == "/" {
			io.WriteString(w, `<!doctype html><script>
const x = new XMLHttpRequest();
x.open('GET', '/x');
x.setRequestHeader('accept', 'application/json');
x.setRequestHeader('Cookie', 'c=1');
x.setRequestHeader('x-test', 'a');
x.send();
fetch('/f', {headers: {'Sec-Fetch-Mode': 'x', 'User-Agent': 'x', 'X-Two': 'b'}});
</script>`)
		}
	}))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	step(b)
	b.rt.Advance(0)
	for path, want := range map[string]map[string]string{
		"/x": {"Accept": "application/json", "Cookie": "", "X-Test": "a", "Referer": srv.URL + "/"},
		"/f": {"Accept": "*/*", "Sec-Fetch-Mode": "cors", "User-Agent": js.UserAgent, "X-Two": "b"},
	} {
		mu.Lock()
		h := got[path]
		mu.Unlock()
		if h == nil {
			t.Errorf("%s not asked for", path)
			continue
		}
		for k, v := range want {
			if h.Get(k) != v {
				t.Errorf("%s: %s %q, want %q", path, k, h.Get(k), v)
			}
		}
	}
}

func TestReferrer(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{"https://a.test/p?q#f", "https://a.test/x", "https://a.test/p?q"},
		{"https://u:p@a.test/p", "https://a.test/x", "https://a.test/p"},
		{"https://a.test/p?q", "https://b.test/x", "https://a.test/"},
		{"https://a.test/p", "http://a.test/x", ""},
		{"http://a.test/p", "https://b.test/x", "http://a.test/"},
		{"file:///tmp/a.html", "https://b.test/x", ""},
		{"", "https://b.test/x", ""},
	} {
		to, err := url.Parse(c.to)
		if err != nil {
			t.Fatal(err)
		}
		if got := referrer(c.from, to); got != c.want {
			t.Errorf("referrer(%q, %q) = %q, want %q", c.from, c.to, got, c.want)
		}
	}
}

func TestAcceptLanguage(t *testing.T) {
	if got := js.AcceptLanguage([]string{"fr-FR", "fr", "en-US", "en"}); got != "fr-FR,fr;q=0.9,en-US;q=0.8,en;q=0.7" {
		t.Errorf("Accept-Language %q", got)
	}
	t.Setenv("LANGUAGE", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "de_AT.UTF-8")
	if got := js.Languages(); strings.Join(got, ",") != "de-AT,de" {
		t.Errorf("languages %v", got)
	}
}

// handleWindow is a fakeWindow whose handle fails with err, n times.
type handleWindow struct {
	fakeWindow
	err error
	n   int
}

func (h *handleWindow) Handle() (window.Handle, error) {
	h.n++
	return window.Handle{}, h.err
}

func TestGPUFallback(t *testing.T) {
	var warns []string
	newB := func(win Window, mode GPUMode) *Browser {
		b, err := New(win, Options{GPU: mode, Console: func(level, msg string) { warns = append(warns, msg) }})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		return b
	}

	b := newB(&handleWindow{fakeWindow: fakeWindow{w: 64, h: 48}, err: window.ErrUnsupported}, GPUAuto)
	if b.gpu != nil || b.opt.GPU != GPUOff || len(warns) != 0 {
		t.Fatalf("a window without a handle: gpu %v, mode %v, warnings %q", b.gpu, b.opt.GPU, warns)
	}

	win := &handleWindow{fakeWindow: fakeWindow{w: 64, h: 48}, err: errors.New("no surface")}
	b = newB(win, GPUAuto)
	b.show()
	b.show()
	if win.n != 1 || b.gpuWait != gpuRetry || len(warns) != 1 {
		t.Fatalf("after a failure: %d tries, wait %v, warnings %q", win.n, b.gpuWait, warns)
	}
	if win.frame == nil {
		t.Fatal("nothing shown on the CPU")
	}
	for range 10 {
		b.gpuAt = time.Time{}
		b.show()
	}
	if win.n != 11 || b.gpuWait != gpuRetryMax || len(warns) != 1 {
		t.Fatalf("after more failures: %d tries, wait %v, warnings %q", win.n, b.gpuWait, warns)
	}
}

// wheelWindow turns the wheel twice once the page is shown, records where
// the page is scrolled at each frame shown, and closes after a while.
type wheelWindow struct {
	fakeWindow
	b      *Browser
	turned time.Time
	ready  bool
	ys     []float64
}

func (w *wheelWindow) Poll(wait time.Duration) []window.Event {
	if wait < 0 || wait > 10*time.Millisecond {
		wait = 10 * time.Millisecond
	}
	time.Sleep(wait)
	switch {
	case w.turned.IsZero() && w.ready:
		w.turned = time.Now()
		return []window.Event{{Kind: window.Wheel, X: 100, Y: 200, DY: 53}, {Kind: window.Wheel, X: 100, Y: 200, DY: 53}}
	case !w.turned.IsZero() && (time.Since(w.turned) > 600*time.Millisecond && w.ys[len(w.ys)-1] == 106 || time.Since(w.turned) > 5*time.Second):
		return []window.Event{{Kind: window.Close}}
	}
	return nil
}

func (w *wheelWindow) Show(img *image.RGBA, at image.Point) error {
	if p := w.b.rt.Page(); p != nil {
		_, y := p.ScrollPosition()
		h, scrolls := p.UserScroll()
		w.ready = scrolls && h > 0
		if w.ready {
			w.ys = append(w.ys, y)
		}
	}
	return w.fakeWindow.Show(img, at)
}

func TestWheelGlides(t *testing.T) {
	win := &wheelWindow{fakeWindow: fakeWindow{w: 640, h: 300}}
	b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) {
		return []byte(`<!doctype html><body style="margin:0"><div style="height:3000px">tall</div>`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	win.b = b
	if err := b.Run("http://test/tall"); err != nil {
		t.Fatal(err)
	}
	if got := win.ys[len(win.ys)-1]; got != 106 {
		t.Fatalf("scrolled to %v, want 106: %v", got, win.ys)
	}
	between := 0
	for _, y := range win.ys {
		if y > 0 && y < 106 {
			between++
		}
	}
	if between < 3 {
		t.Errorf("scrolled through %d frames, want the turn eased over several: %v", between, win.ys)
	}
}

// titleWindow closes once its title is want, or after a while.
type titleWindow struct {
	fakeWindow
	want  string
	start time.Time
}

func (w *titleWindow) Poll(wait time.Duration) []window.Event {
	if wait < 0 || wait > 10*time.Millisecond {
		wait = 10 * time.Millisecond
	}
	time.Sleep(wait)
	if w.title == w.want || time.Since(w.start) > 3*time.Second {
		return []window.Event{{Kind: window.Close}}
	}
	return nil
}

// TestScriptsRunWithAllInHand checks that a page whose module script has
// arrived by the time it is painted runs it, rather than wait for
// something else to wake the browser.
func TestScriptsRunWithAllInHand(t *testing.T) {
	win := &titleWindow{fakeWindow: fakeWindow{w: 640, h: 300}, want: "ran", start: time.Now()}
	b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) {
		switch r.URL {
		case "http://test/m":
			return []byte(`<!doctype html><title>M</title><script type=module src="http://test/m.js"></script>`), nil
		case "http://test/m.js":
			return []byte(`document.title = "ran"`), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.Run("http://test/m"); err != nil {
		t.Fatal(err)
	}
	if win.title != "ran" {
		t.Fatalf("title %q: the module script did not run", win.title)
	}
}

// TestNavigateWhileParsing checks that a page whose script navigates
// while the page is parsed goes on to the page it asks for once it is
// shown, rather than wait for something else to wake the browser, as
// Google's interstitial does when its check is done.
func TestNavigateWhileParsing(t *testing.T) {
	win := &titleWindow{fakeWindow: fakeWindow{w: 640, h: 300}, want: "B", start: time.Now()}
	b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) {
		switch r.URL {
		case "http://test/a":
			return []byte(`<!doctype html><title>A</title><script>location.replace("b")</script>`), nil
		case "http://test/b":
			return []byte(pages["http://test/b"]), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	start := time.Now()
	if err := b.Run("http://test/a"); err != nil {
		t.Fatal(err)
	}
	if win.title != "B" || time.Since(start) > time.Second {
		t.Fatalf("title %q after %v: the navigation waited", win.title, time.Since(start).Round(time.Millisecond))
	}
}

func TestCoalesceWheels(t *testing.T) {
	w := func(x, y, dy float64) window.Event { return window.Event{Kind: window.Wheel, X: x, Y: y, DY: dy} }
	got := coalesce([]window.Event{w(5, 5, 10), w(5, 5, 20), w(5, 5, -5), {Kind: window.MouseMove, X: 6, Y: 6}, w(6, 6, 7), w(9, 9, 1)})
	want := []window.Event{w(5, 5, 25), {Kind: window.MouseMove, X: 6, Y: 6}, w(6, 6, 7), w(9, 9, 1)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("coalesce: %+v, want %+v", got, want)
	}
}

// TestDropFiles drops a file from outside on a page, as the window
// reports it, below the toolbar.
func TestDropFiles(t *testing.T) {
	b, _ := newTest(t)
	b.visit("http://test/drop")
	step(b)
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("dropped"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths := []string{path, filepath.Join(t.TempDir(), "missing.png")}
	step(b, window.Event{Kind: window.DragOver, X: 10, Y: 20, Paths: paths},
		window.Event{Kind: window.DragOver, X: 10, Y: barHeight + 20, Paths: paths},
		window.Event{Kind: window.DragOver, X: 12, Y: barHeight + 30, Paths: paths},
		window.Event{Kind: window.Drop, X: 12, Y: barHeight + 30, Paths: paths})
	b.rt.Advance(10 * time.Millisecond)
	step(b)
	v, err := b.rt.Run("t", "document.title")
	if err != nil {
		t.Fatal(err)
	}
	if want := "dragenter,dragover,dragover 1 note.txt text/plain dropped"; v.String() != want {
		t.Errorf("title %q, want %q", v.String(), want)
	}
}
