package viewer

import (
	"context"
	"errors"
	"image"
	"image/color"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/host"
)

// testWindow is a window whose Poll waits as a host.Window's does, for
// an event, its timeout or Wake, and which keeps what it shows.
type testWindow struct {
	w, h   int
	events chan host.Event
	wakes  chan struct{}

	mu            sync.Mutex
	frame         *image.RGBA
	title, cursor string
}

func newTestWindow(w, h int) *testWindow {
	return &testWindow{w: w, h: h, events: make(chan host.Event, 64), wakes: make(chan struct{}, 1)}
}

func (f *testWindow) Poll(timeout time.Duration) []host.Event {
	var wait <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		wait = t.C
	}
	var es []host.Event
	if timeout != 0 {
		select {
		case e := <-f.events:
			es = append(es, e)
		case <-f.wakes:
		case <-wait:
		}
	}
	for {
		select {
		case e := <-f.events:
			es = append(es, e)
		default:
			return es
		}
	}
}

func (f *testWindow) Wake() {
	select {
	case f.wakes <- struct{}{}:
	default:
	}
}

func (f *testWindow) Show(img *image.RGBA, at image.Point) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.frame = image.NewRGBA(img.Rect)
	copy(f.frame.Pix, img.Pix)
	return nil
}

func (f *testWindow) SetTitle(t string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.title = t
	return nil
}

func (f *testWindow) SetCursor(c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursor = c
	return nil
}

func (f *testWindow) Size() (int, int) { return f.w, f.h }

func (f *testWindow) send(es ...host.Event) {
	for _, e := range es {
		f.events <- e
	}
}

func (f *testWindow) seen() (title, cursor string, frame *image.RGBA) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.title, f.cursor, f.frame
}

func click(x, y float64) []host.Event {
	return []host.Event{
		{Kind: host.MouseMove, X: x, Y: y},
		{Kind: host.MouseDown, X: x, Y: y},
		{Kind: host.MouseUp, X: x, Y: y},
	}
}

func key(k string, m host.Mods) []host.Event {
	return []host.Event{{Kind: host.KeyDown, Key: k, Mods: m}, {Kind: host.KeyUp, Key: k, Mods: m}}
}

func typeText(win *testWindow, s string) {
	for _, r := range s {
		win.send(key(string(r), host.Mods{})...)
	}
}

var pages = map[string]string{
	"http://test/a": `<!doctype html><title>A</title><body style="margin:0"><a href="b" style="display:block;height:30px">to b</a>`,
	"http://test/b": `<!doctype html><title>B</title><p>b`,
	"http://test/c": `<!doctype html><title>C</title><p>c`,
	// loop counts its showings in its title, and loops for good soon
	// after each.
	"http://test/loop": `<!doctype html><script>
sessionStorage.n = +(sessionStorage.n || 0) + 1;
document.title = 'loop ' + sessionStorage.n;
onpageshow = () => setTimeout(() => { for (;;) {} }, 100);
</script>`,
}

// newTestViewer is a viewer of pages in a testWindow, running until the
// test ends.
func newTestViewer(t *testing.T) (*Viewer, *testWindow, chan error) {
	t.Helper()
	b, err := browser.Launch(browser.LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	c, err := b.NewContext(browser.ContextOptions{Fetch: func(r *browser.Request) ([]byte, error) {
		if p, ok := pages[r.URL]; ok {
			return []byte(p), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	win := newTestWindow(640, 300)
	v, err := open(c, win, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan error, 1)
	go func() { ran <- v.Run() }()
	t.Cleanup(func() {
		v.Page().Close()
		select {
		case <-ran:
		case <-time.After(10 * time.Second):
			t.Error("the viewer still runs after its page closed")
		}
	})
	return v, win, ran
}

// onPage runs fn on the page's goroutine, where the toolbar lives, as the
// page's console handlers run there, reporting whether the page ran it.
func onPage[T any](v *Viewer, fn func() T) (T, bool) {
	p, ran := v.Page(), make(chan T, 1)
	p.OnConsole(func(m browser.ConsoleMessage) {
		if m.Text == "viewer probe" {
			ran <- fn()
		}
	})
	defer p.OnConsole(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var none T
	if _, err := p.Evaluate(ctx, "console.log('viewer probe')", nil); err != nil {
		return none, false
	}
	select {
	case got := <-ran:
		return got, true
	default:
		return none, false
	}
}

// bar is what the toolbar shows.
type bar struct {
	url                    string
	back, forward, focused bool
	start, end             int
}

func (v *Viewer) shown() (bar, bool) {
	return onPage(v, func() bar {
		t := v.bar
		s := bar{url: t.address.Value(), back: !t.back.HasAttr("disabled"), forward: !t.forward.HasAttr("disabled"),
			focused: t.addressFocused()}
		s.start, s.end, _ = t.address.Selection()
		return s
	})
}

// eventually waits for ok to hold, failing the test with what last was
// if it does not within 5 s.
func eventually[T any](t *testing.T, what string, get func() (T, bool), ok func(T) bool) T {
	t.Helper()
	var last T
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if v, got := get(); got {
			last = v
			if ok(v) {
				return v
			}
		}
	}
	t.Fatalf("%s: last %+v", what, last)
	return last
}

// at waits for the toolbar to show url, with back and forward enabled as
// they say, and the page to be there.
func at(t *testing.T, v *Viewer, url string, back, forward bool) {
	t.Helper()
	atPage(t, v, url, url, back, forward)
}

// atPage is at for a page whose document is at page.
func atPage(t *testing.T, v *Viewer, url, page string, back, forward bool) {
	t.Helper()
	eventually(t, "at "+url, v.shown, func(s bar) bool {
		return s.url == url && s.back == back && s.forward == forward && !s.focused
	})
	eventually(t, "the page at "+page, func() (string, bool) {
		u, err := v.Page().URL(context.Background())
		return u, err == nil
	}, func(u string) bool { return u == page })
}

// bounds is the middle of the toolbar's element n.
func bounds(t *testing.T, v *Viewer, n func(*toolbar) boxed) (x, y float64) {
	t.Helper()
	b, ran := onPage(v, func() [5]float64 {
		x, y, w, h, ok := n(v.bar).Bounds()
		if !ok {
			return [5]float64{}
		}
		return [5]float64{x, y, w, h, 1}
	})
	if !ran || b[4] == 0 {
		t.Fatal("no bounds")
	}
	return b[0] + b[2]/2, b[1] + b[3]/2
}

type boxed = interface {
	Bounds() (x, y, w, h float64, ok bool)
}

func backButton(t *toolbar) boxed    { return t.back }
func forwardButton(t *toolbar) boxed { return t.forward }
func reloadButton(t *toolbar) boxed  { return t.reload }
func addressField(t *toolbar) boxed  { return t.address }

func titled(t *testing.T, win *testWindow, want string) {
	t.Helper()
	eventually(t, "title "+want, func() (string, bool) {
		title, _, _ := win.seen()
		return title, true
	}, func(s string) bool { return s == want })
}

// TestViewer goes back, forward, to typed addresses and reloads through
// the toolbar, with its buttons, its address field and the browser's
// keys, checking that it follows the page.
func TestViewer(t *testing.T) {
	v, win, _ := newTestViewer(t)
	if _, err := v.Page().Goto(context.Background(), "http://test/a", browser.GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	at(t, v, "http://test/a", false, false)
	titled(t, win, "A")
	// The toolbar on top, the page below it.
	eventually(t, "the toolbar and the page shown", func() (*image.RGBA, bool) {
		_, _, f := win.seen()
		return f, f != nil
	}, func(f *image.RGBA) bool {
		return f.RGBAAt(1, 1) == color.RGBA{0xf1, 0xf3, 0xf4, 0xff} && f.RGBAAt(600, barHeight+100) == color.RGBA{0xff, 0xff, 0xff, 0xff}
	})

	win.send(click(5, barHeight+10)...)
	at(t, v, "http://test/b", true, false)
	win.send(click(bounds(t, v, backButton))...)
	at(t, v, "http://test/a", false, true)
	win.send(click(bounds(t, v, forwardButton))...)
	at(t, v, "http://test/b", true, false)

	// Ctrl+L selects the address, and a URL typed there and Enter goes to
	// it.
	win.send(key("l", host.Mods{Ctrl: true})...)
	eventually(t, "the address selected", v.shown, func(s bar) bool {
		return s.focused && s.start == 0 && s.end == len("http://test/b")
	})
	typeText(win, "http://test/c")
	win.send(key("Enter", host.Mods{})...)
	at(t, v, "http://test/c", true, false)
	titled(t, win, "C")

	// The first click into the address selects all of it, and Escape puts
	// it back.
	win.send(click(bounds(t, v, addressField))...)
	eventually(t, "the address selected by a click", v.shown, func(s bar) bool {
		return s.focused && s.start == 0 && s.end == len("http://test/c")
	})
	typeText(win, "junk")
	eventually(t, "junk typed", v.shown, func(s bar) bool { return s.url == "junk" })
	win.send(key("Escape", host.Mods{})...)
	at(t, v, "http://test/c", true, false)

	// A page that does not load says so, its address in the bar, the page
	// at Chrome's error page.
	win.send(key("l", host.Mods{Ctrl: true})...)
	eventually(t, "the address focused", v.shown, func(s bar) bool { return s.focused })
	typeText(win, "nowhere.test")
	win.send(key("Enter", host.Mods{})...)
	atPage(t, v, "https://nowhere.test", "chrome-error://chromewebdata/", true, false)
	titled(t, win, "nowhere.test")

	// Alt+Left and the mouse's back button go back, its forward button
	// forward, and a reload keeps the history.
	win.send(key("ArrowLeft", host.Mods{Alt: true})...)
	at(t, v, "http://test/c", true, true)
	win.send(host.Event{Kind: host.MouseDown, Button: 3, X: 5, Y: 100}, host.Event{Kind: host.MouseUp, Button: 3, X: 5, Y: 100})
	at(t, v, "http://test/b", true, true)
	win.send(host.Event{Kind: host.MouseDown, Button: 4, X: 5, Y: 100}, host.Event{Kind: host.MouseUp, Button: 4, X: 5, Y: 100})
	at(t, v, "http://test/c", true, true)
	win.send(key("F5", host.Mods{})...)
	at(t, v, "http://test/c", true, true)

	// Hovering the toolbar's buttons shows their cursor, its field its.
	cursor := func(want string) {
		t.Helper()
		eventually(t, "cursor "+want, func() (string, bool) {
			_, c, _ := win.seen()
			return c, true
		}, func(c string) bool { return c == want })
	}
	x, y := bounds(t, v, reloadButton)
	win.send(host.Event{Kind: host.MouseMove, X: x, Y: y})
	cursor("default")
	x, y = bounds(t, v, addressField)
	win.send(host.Event{Kind: host.MouseMove, X: x, Y: y})
	cursor("text")
}

// TestViewerCloses checks that Ctrl+W closes the page, ending Run.
func TestViewerCloses(t *testing.T) {
	_, win, ran := newTestViewer(t)
	win.send(key("w", host.Mods{Ctrl: true})...)
	select {
	case err := <-ran:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
		ran <- err
	case <-time.After(10 * time.Second):
		t.Fatal("Ctrl+W did not end Run")
	}
}

// TestViewerStopsScript checks that the toolbar and the browser's keys
// take a page stuck in a script elsewhere, as Chrome's do: back and
// forward, the reload button, an address typed in, and Ctrl+W.
func TestViewerStopsScript(t *testing.T) {
	v, win, ran := newTestViewer(t)
	ctx := context.Background()
	if _, err := v.Page().Goto(ctx, "http://test/a", browser.GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Page().Goto(ctx, "http://test/loop", browser.GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	titled(t, win, "loop 1")
	time.Sleep(300 * time.Millisecond)
	win.send(key("ArrowLeft", host.Mods{Alt: true})...)
	titled(t, win, "A")
	win.send(key("ArrowRight", host.Mods{Alt: true})...)
	titled(t, win, "loop 2")
	time.Sleep(300 * time.Millisecond)
	win.send(click(92, 20)...)
	titled(t, win, "loop 3")
	time.Sleep(300 * time.Millisecond)
	win.send(key("l", host.Mods{Ctrl: true})...)
	typeText(win, "http://test/b")
	win.send(key("Enter", host.Mods{})...)
	titled(t, win, "B")
	win.send(key("ArrowLeft", host.Mods{Alt: true})...)
	titled(t, win, "loop 4")
	time.Sleep(300 * time.Millisecond)
	win.send(key("w", host.Mods{Ctrl: true})...)
	select {
	case err := <-ran:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
		ran <- err
	case <-time.After(10 * time.Second):
		t.Fatal("Ctrl+W did not end Run")
	}
}
