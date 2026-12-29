package browser

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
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
	"http://test/fk": `<!doctype html><body style="margin:0"><iframe id=f style="border:0;width:200px;height:100px"></iframe><div style="height:600px"></div>
<script>const d = f.contentDocument; d.open(); d.write('<body style="margin:0"><div style="height:300px"></div>'); d.close();</script>`,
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

// barHeight is testChrome's height, px.
const barHeight = 40

// testChrome is a chrome barHeight px tall of a plain color, with a
// field right of x 600 that Ctrl+L gives the keyboard to and Escape takes
// it from, which keeps where the tab last said it is.
type testChrome struct {
	p             *page.Page
	field         page.Node
	url           string
	back, forward bool
}

func newTestChrome(t *testing.T, width int) *testChrome {
	t.Helper()
	p, err := page.Open([]byte(`<!doctype html><body style="margin:0;background:#f1f3f4">
<input id=f style="position:absolute;left:600px;top:0;width:30px;height:30px">`),
		page.Options{Width: width, Height: barHeight, MinHeight: barHeight, MaxHeight: barHeight})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	c := &testChrome{p: p, field: p.ElementByID("f")}
	c.field.AddEventListener("keydown", func(e *page.Event) {
		if e.Key == "Escape" {
			c.field.Blur()
		}
	}, page.ListenerOptions{})
	return c
}

func (c *testChrome) Page() *page.Page { return c.p }
func (c *testChrome) Height() int      { return barHeight }

func (c *testChrome) Shortcut(e window.Event) bool {
	if e.Kind == window.KeyDown && e.Mods.Ctrl && e.Key == "l" {
		c.field.Focus()
		return true
	}
	return false
}

func (c *testChrome) Location(u string, back, forward bool) {
	c.url, c.back, c.forward = u, back, forward
}

// newTest is a tab with a testChrome above its page, in a window that
// keeps what it shows.
func newTest(t *testing.T) (*Tab, *fakeWindow) {
	t.Helper()
	win := &fakeWindow{w: 640, h: 300}
	b, err := New(win, Options{Chrome: newTestChrome(t, 640), Fetch: func(r *Request) ([]byte, error) {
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
func step(b *Tab, evs ...window.Event) {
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

func clickButton(t *testing.T, b *Tab, n interface {
	Bounds() (x, y, w, h float64, ok bool)
}) {
	t.Helper()
	x, y, w, h, ok := n.Bounds()
	if !ok {
		t.Fatal("no button")
	}
	step(b, click(x+w/2, y+h/2)...)
}

func typeText(b *Tab, s string) {
	for _, r := range s {
		step(b, window.Event{Kind: window.KeyDown, Key: string(r)}, window.Event{Kind: window.KeyUp, Key: string(r)})
	}
}

func key(k string, m window.Mods) []window.Event {
	return []window.Event{{Kind: window.KeyDown, Key: k, Mods: m}, {Kind: window.KeyUp, Key: k, Mods: m}}
}

// chromeOf is b's testChrome.
func chromeOf(b *Tab) *testChrome { return b.chrome.(*testChrome) }

// checkAt checks that tab b is at url, as its chrome shows, with history
// to go back and forward to as back and forward say.
func checkAt(t *testing.T, b *Tab, url string, back, forward bool) {
	t.Helper()
	c := chromeOf(b)
	if b.url != url || c.url != url {
		t.Errorf("at %q, the chrome shows %q, want %q", b.url, c.url, url)
	}
	if c.back != back || c.forward != forward {
		t.Errorf("at %q, back %v and forward %v, want %v and %v", url, c.back, c.forward, back, forward)
	}
}

// goBack, goForward and reload go back, forward and reload as the
// chrome has the tab do, and wait for the page.
func goBack(b *Tab)    { b.later(b.goBack); step(b) }
func goForward(b *Tab) { b.later(b.goForward); step(b) }
func reload(b *Tab)    { b.later(b.reload); step(b) }

func TestBrowser(t *testing.T) {
	b, win := newTest(t)
	b.visit("http://test/a")
	step(b)
	checkAt(t, b, "http://test/a", false, false)
	if win.title != "A" {
		t.Errorf("title %q", win.title)
	}
	// The chrome on top, the page below it.
	if got := win.frame.RGBAAt(1, 1); got != (color.RGBA{0xf1, 0xf3, 0xf4, 0xff}) {
		t.Errorf("chrome pixel %v", got)
	}
	if got := win.frame.RGBAAt(600, barHeight+100); got != (color.RGBA{0xff, 0xff, 0xff, 0xff}) {
		t.Errorf("page pixel %v", got)
	}

	step(b, click(5, barHeight+10)...)
	checkAt(t, b, "http://test/b", true, false)
	goBack(b)
	checkAt(t, b, "http://test/a", false, true)
	goForward(b)
	checkAt(t, b, "http://test/b", true, false)
	b.visit("http://test/c")
	step(b)
	checkAt(t, b, "http://test/c", true, false)
	if win.title != "C" {
		t.Errorf("title %q", win.title)
	}

	// A page that does not load says so, at its address, titled with its
	// host.
	b.visit(URL("nowhere.test"))
	step(b)
	checkAt(t, b, "https://nowhere.test", true, false)
	if win.title != "nowhere.test" {
		t.Errorf("title %q", win.title)
	}

	// Back, and a reload keeps the history.
	goBack(b)
	checkAt(t, b, "http://test/c", true, true)
	reload(b)
	checkAt(t, b, "http://test/c", true, true)
}

// TestSessionHistory checks that the chrome's location follows the
// page's own entries in its session history, made by fragments and
// pushState, and that back and forward go through them before the pages
// around it.
func TestSessionHistory(t *testing.T) {
	b, win := newTest(t)
	check := func(url string, back, forward bool) {
		t.Helper()
		checkAt(t, b, url, back, forward)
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
	goBack(b)
	b.rt.Advance(0)
	b.rt.Frame()
	step(b)
	check("http://test/h#x", true, true)
	if win.title != "pop null http://test/h#x" {
		t.Errorf("title %q", win.title)
	}
	goBack(b)
	check("http://test/h", false, true)
	goForward(b)
	goForward(b)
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
	goBack(b)
	check("http://test/h?p", true, true)
	// The entry keeps the state it was pushed with.
	if v, err := b.rt.Run("t", "history.length + ' ' + history.state"); err != nil || v.String() != "4 1" {
		t.Errorf("history.length %v %v", v, err)
	}
	goBack(b)
	check("http://test/h#x", true, true)
	goBack(b)
	check("http://test/h", false, true)
	goForward(b)
	goForward(b)
	check("http://test/h?p", true, true)
	// Going to the address of a fragment of the page goes to it there, as
	// an entry that leaves none forward, firing popstate in the page.
	b.visit("http://test/h?p#y")
	step(b)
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
	reload(b)
	check("http://test/h?p#y", true, false)
	goBack(b)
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
	if w, _ := chromeOf(b).p.Viewport(); w != 400 {
		t.Errorf("chrome width %d", w)
	}
}

// TestGrownWindowKeepsTheBackground grows the window of pages shorter
// than it, shrinks it and grows it again: the canvas color fills the
// viewport, in the frame shown before the page renders again as after,
// and the viewport's height and 100vh follow, as Chrome 143 has them.
func TestGrownWindowKeepsTheBackground(t *testing.T) {
	for _, c := range []struct {
		src  string
		body int // body's height, px, 0 for the viewport's
	}{
		{`<!doctype html><body style="background: #ccc">hello`, 18},
		{`<!doctype html><body style="background: #ccc; min-height: 100vh; margin: 0">hello`, 0},
		{`<!doctype html><html style="background: #ccc">hello`, 18},
	} {
		b, win := newTest(t)
		pages["http://test/grown"] = c.src
		b.visit("http://test/grown")
		step(b)
		h := win.frame.Rect.Dy()
		resize := func(height int) {
			t.Helper()
			step(b, window.Event{Kind: window.Resize, Width: 400, Height: height})
			step(b)
			for _, y := range []int{barHeight + 5, h - 5, h + 5, height - 5} {
				if y >= height {
					continue
				}
				if r, _, _, _ := win.frame.At(150, y).RGBA(); r>>8 != 0xcc {
					t.Errorf("%s: at %d of %d: %#x, want 0xcc", c.src, y, win.frame.Rect.Dy(), r>>8)
				}
			}
			if err := b.rt.Frame(); err != nil {
				t.Fatal(err)
			}
			step(b)
			vh, body := height-barHeight, c.body
			if body == 0 {
				body = vh
			}
			want := fmt.Sprintf("[%d,%d,%d]", vh, vh, body)
			if v, err := b.rt.Run("t", "JSON.stringify([innerHeight, document.documentElement.scrollHeight, document.body.getBoundingClientRect().height])"); err != nil || v.String() != want {
				t.Errorf("%s: window %d tall: %v %v, want %s", c.src, height, v, err, want)
			}
		}
		resize(h + 200)
		resize(h)
		resize(h + 200)
	}
}

// TestGrownWindowPaintsTheCanvas grows the window of a page shorter than
// it whose canvas is a pattern: once the page renders again, the pattern
// covers the viewport, as Chrome 143 paints it.
func TestGrownWindowPaintsTheCanvas(t *testing.T) {
	b, win := newTest(t)
	pages["http://test/grown"] = `<!doctype html><html style="background: repeating-linear-gradient(#ccc 0 10px, #888 10px 20px)">hello`
	b.visit("http://test/grown")
	step(b)
	h := win.frame.Rect.Dy()
	for _, height := range []int{h + 200, h, h + 200} {
		step(b, window.Event{Kind: window.Resize, Width: 400, Height: height})
		if err := b.rt.Frame(); err != nil {
			t.Fatal(err)
		}
		step(b)
		// The pattern repeats down tiles as tall as the root, 34 px.
		for y, want := range map[int]uint32{5: 0xcc, 15: 0x88, 255: 0x88, 265: 0xcc, 285: 0x88, 455: 0x88} {
			if y >= height-barHeight {
				continue
			}
			if r, _, _, _ := win.frame.At(150, barHeight+y).RGBA(); r>>8 != want {
				t.Errorf("window %d tall: at %d of the page: %#x, want %#x", height, y, r>>8, want)
			}
		}
	}
}

func TestURL(t *testing.T) {
	// A file's path keeps the drive Windows puts it on.
	root, err := filepath.Abs("/")
	if err != nil {
		t.Fatal(err)
	}
	drive := filepath.VolumeName(root)
	if drive != "" {
		drive += "/"
	}
	for in, want := range map[string]string{
		"example.com":          "https://example.com",
		" example.com/a?b=c ":  "https://example.com/a?b=c",
		"localhost:8080/x":     "https://localhost:8080/x",
		"https://example.com/": "https://example.com/",
		"about:blank":          "about:blank",
		"/tmp/x.html":          "file:///" + drive + "tmp/x.html",
		"/tmp/x.html#end":      "file:///" + drive + "tmp/x.html#end",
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
	b, err := New(win, Options{Chrome: newTestChrome(t, 640), Fetch: func(r *Request) ([]byte, error) {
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
	if got := chromeOf(b).url; got != "http://test/slow" {
		t.Errorf("the chrome's location while loading %q", got)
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
	step(b, click(5, 10)...)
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
	seen := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return got["/x"] != nil && got["/f"] != nil
	}
	for end := time.Now().Add(10 * time.Second); !seen() && time.Now().Before(end); {
		step(b)
		b.rt.Advance(0)
		time.Sleep(time.Millisecond)
	}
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
	newB := func(win Window, mode GPUMode) *Tab {
		b, err := New(win, Options{GPU: mode, Console: func(level, msg string) { warns = append(warns, msg) }})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		return b
	}

	b := newB(&handleWindow{fakeWindow: fakeWindow{w: 64, h: 48}, err: window.ErrUnsupported}, GPUAuto)
	b.show()
	if b.gpu != nil || b.opt.GPU != GPUOff || len(warns) != 0 {
		t.Fatalf("a window without a handle: gpu %v, mode %v, warnings %q", b.gpu, b.opt.GPU, warns)
	}

	win := &handleWindow{fakeWindow: fakeWindow{w: 64, h: 48}, err: errors.New("no surface")}
	b = newB(win, GPUAuto)
	if win.n != 0 {
		t.Fatalf("%d tries before the first frame, whose outcome a console set after the tab is made misses", win.n)
	}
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
	b      *Tab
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

// stagedWindow hands the tab the events of each stage once the page's
// title is the stage's, and closes once it is the last stage's, or after
// a while.
type stagedWindow struct {
	fakeWindow
	stages []stage
	start  time.Time
}

type stage struct {
	at  string
	evs []window.Event
}

func (w *stagedWindow) Poll(wait time.Duration) []window.Event {
	if wait < 0 || wait > 10*time.Millisecond {
		wait = 10 * time.Millisecond
	}
	time.Sleep(wait)
	if time.Since(w.start) > 5*time.Second {
		return []window.Event{{Kind: window.Close}}
	}
	if len(w.stages) > 0 && w.title == w.stages[0].at {
		evs := w.stages[0].evs
		w.stages = w.stages[1:]
		if evs == nil {
			return []window.Event{{Kind: window.Close}}
		}
		return evs
	}
	return nil
}

// TestWheelScrollsBox turns the wheel, after the mouse moves, over a box
// that scrolls, in a page whose viewport cannot scroll and in one whose
// viewport can: the box scrolls a whole notch each way, up from where it
// is as down, and the viewport stays put, as in Chrome.
func TestWheelScrollsBox(t *testing.T) {
	for name, rest := range map[string]string{"fixed": "", "scrolls": `<div style="height:3000px"></div>`} {
		t.Run(name, func(t *testing.T) {
			at := func(x, y float64) []window.Event {
				return []window.Event{{Kind: window.MouseMove, X: x, Y: y}}
			}
			turn := func(dy float64) []window.Event {
				return append(at(100, 100), window.Event{Kind: window.Wheel, X: 100, Y: 100, DY: dy})
			}
			win := &stagedWindow{fakeWindow: fakeWindow{w: 640, h: 300}, start: time.Now(), stages: []stage{
				{"200 0", turn(-53)},
				{"147 0", append(at(120, 120), turn(53)...)},
				{"200 0", nil},
			}}
			app := "#app{height:100%;overflow:hidden}"
			if rest != "" {
				app = ""
			}
			b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) {
				return []byte(`<!doctype html><style>html,body{height:100%;margin:0}` + app + `#box{height:200px;overflow:auto}</style>
<div id=app><div id=box><div style="height:2000px"></div></div>` + rest + `</div><script>
const show = () => document.title = box.scrollTop + ' ' + scrollY;
box.scrollTop = 200;
show();
box.onscroll = onscroll = show;
</script>`), nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			if err := b.Run("http://test/box"); err != nil {
				t.Fatal(err)
			}
			if len(win.stages) > 0 {
				t.Fatalf("the page's title is %q, waiting for %q", win.title, win.stages[0].at)
			}
		})
	}
}

// TestWheelCompositor turns the wheel as the window's goroutine takes
// it: over a box in a page that scrolls too, which only the box takes,
// the page never drawn scrolled; over the page, which the window's
// goroutine glides, the page hearing each notch once, with all it
// turns; and over a listener that cancels it, which nothing scrolls for.
func TestWheelCompositor(t *testing.T) {
	const src = `<!doctype html><style>body{margin:0}#box{height:100px;overflow:auto}#halt{height:50px}</style>
<div id=box><div style="height:2000px"></div></div><div id=halt></div><div style="height:3000px"></div><script>
let n = 0, sum = 0, moved = 0, canceled = 0;
const show = () => document.title = [box.scrollTop, scrollY, n, sum, moved, canceled].join(' ');
addEventListener('wheel', e => { n++; sum += e.deltaY; show(); });
halt.addEventListener('wheel', e => { if (e.cancelable) { e.preventDefault(); canceled++; } }, {passive: false});
box.onscroll = show;
onscroll = () => { moved = Math.max(moved, scrollY); show(); };
show();
</script>`
	w := func(y float64) window.Event { return window.Event{Kind: window.Wheel, X: 100, Y: y, DY: 120} }
	for name, stages := range map[string][]stage{
		"box":    {{"0 0 0 0 0 0", []window.Event{w(50)}}, {"120 0 1 120 0 0", nil}},
		"page":   {{"0 0 0 0 0 0", []window.Event{w(200), w(200)}}, {"0 240 2 240 240 0", nil}},
		"cancel": {{"0 0 0 0 0 0", []window.Event{w(125)}}, {"0 0 1 120 0 1", nil}},
	} {
		t.Run(name, func(t *testing.T) {
			win := &stagedWindow{fakeWindow: fakeWindow{w: 640, h: 300}, start: time.Now(), stages: stages}
			b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) { return []byte(src), nil }})
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			if err := b.Run("http://test/wheel"); err != nil {
				t.Fatal(err)
			}
			if len(win.stages) > 0 {
				t.Fatalf("the page's title is %q, waiting for %q", win.title, win.stages[0].at)
			}
		})
	}
}

// TestWheelScrollEnd checks a turn of the wheel ends its scroll as
// Chrome's does, once the turn ends, half a second after its last notch:
// one scrollend for all its notches, at the box it latched to or at the
// document for the viewport the window's goroutine glides.
func TestWheelScrollEnd(t *testing.T) {
	const src = `<!doctype html><style>body{margin:0}#box{height:100px;overflow:auto}</style>
<div id=box><div style="height:2000px"></div></div><div style="height:3000px"></div><script>
let last = 0, ends = [];
const show = () => document.title = [box.scrollTop, scrollY, ends.join()].join(' ');
addEventListener('wheel', () => last = performance.now(), {passive: true});
const end = e => { ends.push((e.target === document ? 'doc' : e.target.id) + ':' + (performance.now() - last >= 450)); show(); };
addEventListener('scrollend', end);
box.addEventListener('scrollend', end);
show();
</script>`
	w := func(y float64) window.Event { return window.Event{Kind: window.Wheel, X: 100, Y: y, DY: 120} }
	for name, stages := range map[string][]stage{
		"box":  {{"0 0", []window.Event{w(50), w(50)}}, {"240 0 box:true", nil}},
		"page": {{"0 0", []window.Event{w(200), w(200)}}, {"0 240 doc:true", nil}},
	} {
		t.Run(name, func(t *testing.T) {
			win := &stagedWindow{fakeWindow: fakeWindow{w: 640, h: 300}, start: time.Now(), stages: stages}
			b, err := New(win, Options{Fetch: func(r *Request) ([]byte, error) { return []byte(src), nil }})
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			if err := b.Run("http://test/scrollend"); err != nil {
				t.Fatal(err)
			}
			if len(win.stages) > 0 {
				t.Fatalf("the page's title is %q, waiting for %q", win.title, win.stages[0].at)
			}
		})
	}
}

// TestWheelGestures checks how notches of the wheel group into the
// turns Chrome latches: apart by less than half a second, within 10px
// of the first, with the same keys held, and on the same way unless the
// first scrolled.
func TestWheelGestures(t *testing.T) {
	t0 := time.Now()
	e := window.Event{Kind: window.Wheel, X: 100, Y: 100, DY: 120}
	g := gesture{on: true, last: t0, x: 100, y: 100, dy: 120}
	for _, c := range []struct {
		name   string
		e      window.Event
		at     time.Duration
		glides bool
		want   bool
	}{
		{"next", e, 100 * time.Millisecond, false, false},
		{"late", e, 500 * time.Millisecond, false, true},
		{"moved", window.Event{X: 108, Y: 107, DY: 120}, 0, false, true},
		{"near", window.Event{X: 106, Y: 107, DY: 120}, 0, false, false},
		{"keys", window.Event{X: 100, Y: 100, DY: 120, Mods: window.Mods{Shift: true}}, 0, false, true},
		{"back", window.Event{X: 100, Y: 100, DY: -120}, 0, false, true},
		{"back, scrolled", window.Event{X: 100, Y: 100, DY: -120}, 0, true, false},
	} {
		g := g
		g.glides = c.glides
		if got := g.begins(c.e, t0.Add(c.at)); got != c.want {
			t.Errorf("%s: begins %v, want %v", c.name, got, c.want)
		}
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
	give := 3 * time.Second
	if underRace {
		give = 30 * time.Second
	}
	if w.title == w.want || time.Since(w.start) > give {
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
	limit := time.Second
	if underRace {
		limit = 10 * time.Second
	}
	start := time.Now()
	if err := b.Run("http://test/a"); err != nil {
		t.Fatal(err)
	}
	if win.title != "B" || time.Since(start) > limit {
		t.Fatalf("title %q after %v: the navigation waited", win.title, time.Since(start).Round(time.Millisecond))
	}
}

// TestAboveChromelessPage moves the mouse above a tab without a toolbar,
// as a drag or a resize from the window's top edge does: it stays in the
// page.
func TestAboveChromelessPage(t *testing.T) {
	win := &fakeWindow{w: 640, h: 300}
	b, err := New(win, Options{Fetch: func(*Request) ([]byte, error) {
		return []byte(`<!doctype html><a href=#>link</a>`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit("https://a.test/")
	step(b)
	step(b, window.Event{Kind: window.MouseMove, X: 20, Y: -5})
	step(b, window.Event{Kind: window.MouseMove, X: 20, Y: 10}, window.Event{Kind: window.MouseDown, X: 20, Y: 10}, window.Event{Kind: window.MouseMove, X: 20, Y: -40})
	step(b, window.Event{Kind: window.MouseUp, X: 20, Y: -40})
	if b.over != inPage {
		t.Errorf("over %v, want the page", b.over)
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

// TestFrameKeyScroll presses the keys that scroll in an about:blank frame
// the window's focus went to with a click, and checks how far they scroll
// the frame and the page against Chrome 143: the frame, a page of it at a
// time for paging, then the page once the frame can scroll no further.
func TestFrameKeyScroll(t *testing.T) {
	b, _ := newTest(t)
	b.visit("http://test/fk")
	step(b)
	y := float64(b.barH()) + 30
	step(b, window.Event{Kind: window.MouseDown, X: 50, Y: y}, window.Event{Kind: window.MouseUp, X: 50, Y: y})
	for _, k := range []struct {
		key   string
		shift bool
		want  string
	}{
		{"ArrowDown", false, "40 0"}, {"PageDown", false, "127 0"}, {"ArrowUp", false, "87 0"}, {"End", false, "200 0"},
		{"ArrowDown", false, "200 40"}, {"Home", false, "0 40"}, {" ", false, "87 40"}, {" ", true, "0 40"},
	} {
		m := window.Mods{Shift: k.shift}
		step(b, window.Event{Kind: window.KeyDown, Key: k.key, Mods: m}, window.Event{Kind: window.KeyUp, Key: k.key, Mods: m})
		b.rt.Advance(200 * time.Millisecond)
		if err := b.rt.Frame(); err != nil {
			t.Fatal(err)
		}
		got, err := b.rt.Run("keys", "f.contentWindow.scrollY + ' ' + scrollY")
		if err != nil {
			t.Fatal(err)
		}
		if got.String() != k.want {
			t.Errorf("%q shift %v: frame and page scrolled to %s, want %s", k.key, k.shift, got.String(), k.want)
		}
	}
}
