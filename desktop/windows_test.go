package desktop

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// closingWindow is a fakeWindow the app opens for NewWindow, which says
// once it is closed.
type closingWindow struct {
	*fakeWindow
	closed atomic.Bool
}

func (w *closingWindow) Close() error {
	w.closed.Store(true)
	return nil
}

// TestWindows checks the windows NewWindow opens: that they show their
// pages beside the first, which events go to and come from, that their
// runtime acts on them, that OnBeforeClose keeps them open, that closing
// one leaves the others and that closing the first closes them all.
func TestWindows(t *testing.T) {
	var mu sync.Mutex
	var ready []string
	src := `<!doctype html><script>window.got = []; runtime.EventsOn('ping', d => got.push(d));</script>`
	a, err := New(Options{Title: "Main", Assets: fstest.MapFS{"index.html": {Data: []byte(src)}},
		OnDomReady: func(ctx context.Context, p *page.Page) {
			mu.Lock()
			ready = append(ready, WindowFromContext(ctx).Title()+" "+p.URL())
			mu.Unlock()
		}})
	if err != nil {
		t.Fatal(err)
	}
	main := newFakeWindow()
	// The windows wake one Poll, as a thread's do.
	var opened []*closingWindow
	a.openNative = func(window.Options) (browser.Window, error) {
		w := &closingWindow{fakeWindow: &fakeWindow{evs: make(chan window.Event, 16), wakes: main.wakes}}
		mu.Lock()
		opened = append(opened, w)
		mu.Unlock()
		return w, nil
	}
	var asked atomic.Int32
	var second *Window
	// Asked for before the app runs, it opens once the first has.
	second = a.NewWindow(WindowOptions{Title: "Second", URL: "index.html?second", OnBeforeClose: func(ctx context.Context) bool {
		if WindowFromContext(ctx) != second {
			t.Error("OnBeforeClose's context is not its window's")
		}
		return asked.Add(1) == 1
	}})
	done := make(chan error, 1)
	go func() { done <- a.run(main, false) }()
	defer func() {
		a.Quit()
		<-done
	}()
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	eval := func(w *Window, src string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a.mu.Lock()
		b := w.tab
		a.mu.Unlock()
		if b == nil {
			t.Fatalf("%s is not open", w.Title())
		}
		v, err := b.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	loaded := func(w *Window) bool {
		a.mu.Lock()
		open := w.tab != nil
		a.mu.Unlock()
		return open && eval(w, `typeof got`) == `"object"`
	}
	until("the windows did not load", func() bool { return loaded(a.Window()) && loaded(second) })
	if got := eval(second, `location.search`); got != `"?second"` {
		t.Errorf("the second window shows %s", got)
	}
	mu.Lock()
	if strings.Join(ready, ",") != "Main "+Origin+"/,Second "+Origin+"/index.html?second" &&
		strings.Join(ready, ",") != "Second "+Origin+"/index.html?second,Main "+Origin+"/" {
		t.Errorf("OnDomReady saw %q", ready)
	}
	mu.Unlock()

	// Go's events go to every window, a page's to the others and Go.
	pongs := make(chan any, 4)
	off := a.On("ping", func(d any) { pongs <- d })
	defer off()
	a.Emit("ping", 1)
	eval(second, `runtime.EventsEmit('ping', 2)`)
	for _, w := range []*Window{a.Window(), second} {
		until(w.Title()+" did not get the events", func() bool { return eval(w, `got.join()`) == `"1,2"` })
	}
	for _, want := range []any{1, 2.0} {
		if got := <-pongs; got != want {
			t.Errorf("Go got %v (%T), want %v", got, got, want)
		}
	}

	// The runtime acts on its own window.
	eval(second, `runtime.WindowSetTitle('Renamed')`)
	until("the second window was not retitled", func() bool {
		opened[0].mu.Lock()
		defer opened[0].mu.Unlock()
		return len(opened[0].titles) > 0 && opened[0].titles[len(opened[0].titles)-1] == "Renamed"
	})
	if a.Window().Title() != "Main" {
		t.Errorf("the first window's title became %q", a.Window().Title())
	}

	// OnBeforeClose keeps it open once; then it closes alone.
	ask := func(w *fakeWindow) {
		w.evs <- window.Event{Kind: window.Close}
		w.Wake()
	}
	ask(opened[0].fakeWindow)
	until("OnBeforeClose was not asked", func() bool { return asked.Load() == 1 })
	time.Sleep(100 * time.Millisecond)
	if opened[0].closed.Load() {
		t.Fatal("the window closed though OnBeforeClose kept it open")
	}
	ask(opened[0].fakeWindow)
	until("the second window did not close", func() bool { return opened[0].closed.Load() })
	a.mu.Lock()
	if second.tab != nil || len(a.windows) != 0 || len(a.events.sinks) != 1 {
		t.Errorf("the closed window is kept: tab %v, %d windows, %d sinks", second.tab, len(a.windows), len(a.events.sinks))
	}
	a.mu.Unlock()
	if got := eval(a.Window(), `1 + 1`); got != "2" {
		t.Errorf("the first window, after the second closed: %s", got)
	}

	// A page closes its own window.
	third := a.NewWindow(WindowOptions{Title: "Third"})
	until("the third window did not load", func() bool { return loaded(third) })
	eval(third, `setTimeout(runtime.WindowClose)`)
	until("WindowClose did not close the window", func() bool { return opened[1].closed.Load() })

	// Closing the first closes the others and ends the app.
	a.NewWindow(WindowOptions{Title: "Fourth"})
	until("the fourth window did not open", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(opened) == 3
	})
	ask(main)
	select {
	case err := <-done:
		done <- err
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the app did not end as its first window closed")
	}
	if !opened[2].closed.Load() {
		t.Error("the fourth window stayed open after the first closed")
	}
	if w := a.NewWindow(WindowOptions{}); !w.closed {
		t.Error("a window asked for once the app ended is open")
	}
}

// iconWindow is a fakeWindow that hands on the icons it is given.
type iconWindow struct {
	*fakeWindow
	icons chan image.Image
}

func (w *iconWindow) SetIcon(img image.Image) error {
	w.icons <- img
	return nil
}

// TestWindowIcons checks that the app's windows, the first and those
// NewWindow opens, are given its icon, and that one it cannot decode is
// reported.
func TestWindowIcons(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 4, 3)))
	a, err := New(Options{Title: "Main", Icon: buf.Bytes(), Assets: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}})
	if err != nil {
		t.Fatal(err)
	}
	main := &iconWindow{fakeWindow: newFakeWindow(), icons: make(chan image.Image, 1)}
	second := &iconWindow{fakeWindow: &fakeWindow{evs: make(chan window.Event, 16), wakes: main.wakes}, icons: make(chan image.Image, 1)}
	a.openNative = func(window.Options) (browser.Window, error) { return second, nil }
	a.NewWindow(WindowOptions{Title: "Second"})
	done := make(chan error, 1)
	go func() { done <- a.run(main, false) }()
	defer func() {
		a.Quit()
		<-done
	}()
	for _, w := range []*iconWindow{main, second} {
		select {
		case img := <-w.icons:
			if img.Bounds().Dx() != 4 || img.Bounds().Dy() != 3 {
				t.Errorf("an icon of %v", img.Bounds())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a window was given no icon")
		}
	}

	errs := make(chan error, 1)
	opt := Options{Icon: []byte("not an image"), Assets: fstest.MapFS{}}
	opt.Browser.Error = func(err error) { errs <- err }
	if _, err := New(opt); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errs:
		if !strings.Contains(err.Error(), "desktop: icon:") {
			t.Errorf("reported %v", err)
		}
	default:
		t.Error("a bad icon was not reported")
	}
}
