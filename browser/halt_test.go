package browser

import (
	"context"
	"errors"
	"image"
	"image/color"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// loopPage loops for good from a task soon after it is shown.
const loopPage = `<!doctype html><title>loop</title><script>onpageshow = () => setTimeout(() => { for (;;) {} }, 100)</script>`

// stuck has p's page start the endless loop loopPage runs.
func stuck(t *testing.T, p *Page, u string) {
	t.Helper()
	if _, err := p.Goto(context.Background(), u, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
}

// TestLongTask checks that a task that runs 8 s is left to end, as in
// Chrome, with no timeout set.
func TestLongTask(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/": `<!doctype html><script>
const end = performance.now() + 8000;
while (performance.now() < end) {}
document.title = 'ran';
</script>`})
	var mu sync.Mutex
	var errs []error
	p.OnError(func(err error) {
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if title, err := p.Title(ctx); title != "ran" || err != nil {
		t.Errorf("title %q, %v, want ran", title, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(errs) > 0 {
		t.Errorf("errors: %v", errs)
	}
}

// TestScriptTimeout checks that a context's script timeout stops a task
// that runs longer, and that the page goes on.
func TestScriptTimeout(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{ScriptTimeout: time.Second}, map[string]string{"/": `<!doctype html><script>
for (;;) {}
</script><script>document.title = 'after'</script>`})
	failed := make(chan error, 4)
	p.OnError(func(err error) { failed <- err })
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if title, err := p.Title(ctx); title != "after" || err != nil {
		t.Errorf("title %q, %v, want after", title, err)
	}
	select {
	case err := <-failed:
		if !strings.Contains(err.Error(), "deadline exceeded") {
			t.Errorf("the task failed with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("no error for the task stopped")
	}
}

// TestNavigationStopsScript checks that a page stuck in a script goes to
// another all the same, as Chrome's does, with nothing said of the script
// stopped, and that a call on it meanwhile fails with its context's error
// while the page lives on, busy in a script rather than hung.
func TestNavigationStopsScript(t *testing.T) {
	defer func(m time.Duration) { hangMargin = m }(hangMargin)
	hangMargin = 100 * time.Millisecond
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/loop": loopPage, "/b": `<!doctype html><title>B</title>`})
	failed := make(chan error, 4)
	p.OnError(func(err error) { failed <- err })
	stuck(t, p, srv.URL+"/loop")
	short, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := p.Title(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a call on the page stuck: %v, want context.DeadlineExceeded", err)
	}
	// Going to B leaves the page stuck, going back from B to it a page
	// that is not, and reloading it the page stuck again.
	for i, nav := range []func(ctx context.Context) error{
		func(ctx context.Context) error {
			_, err := p.Goto(ctx, srv.URL+"/b", GotoOptions{})
			return err
		},
		func(ctx context.Context) error {
			_, err := p.Back(ctx, GotoOptions{})
			return err
		},
		func(ctx context.Context) error {
			_, err := p.Reload(ctx, GotoOptions{})
			return err
		},
	} {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := nav(ctx)
		cancel()
		if err != nil {
			t.Fatalf("navigation %d: %v", i, err)
		}
		if d := time.Since(start); i != 1 && d < haltGrace {
			t.Errorf("navigation %d stopped the script after %v, before haltGrace", i, d)
		}
		time.Sleep(300 * time.Millisecond)
	}
	select {
	case err := <-failed:
		t.Errorf("a stopped script reported %v", err)
	default:
	}
}

// TestCloseStopsScript checks that a page stuck in a script closes, its
// goroutine ended rather than left.
func TestCloseStopsScript(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/loop": loopPage})
	if p.c.child != nil {
		t.Skip("the page's goroutine is the child's")
	}
	stuck(t, p, srv.URL+"/loop")
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.ended:
	default:
		t.Error("the page's goroutine did not end")
	}
}

// TestStopStopsScript checks that Stop ends Run on a page stuck in a
// script.
func TestStopStopsScript(t *testing.T) {
	b, err := NewHeadless(320, 200, Options{Fetch: func(*Request) ([]byte, error) { return []byte(loopPage), nil }})
	if err != nil {
		t.Fatal(err)
	}
	ran := running(t, b, "http://test/loop")
	time.Sleep(time.Second)
	b.Stop()
	select {
	case err := <-ran:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not end")
	}
}

// running runs b on a goroutine of its own, giving what Run returns; the
// test's end stops it and waits for it before closing b.
func running(t *testing.T, b *Tab, u string) <-chan error {
	ran, done := make(chan error, 1), make(chan struct{})
	go func() {
		ran <- b.Run(u)
		close(done)
	}()
	t.Cleanup(func() {
		b.Stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not end")
		}
		b.Close()
	})
	return ran
}

// waitWindow is a window whose Poll waits for its events, its timeout or
// Wake, as a window.Window's does.
type waitWindow struct {
	w, h   int
	events chan window.Event
	wakes  chan struct{}
	mu     sync.Mutex
	title  string
	frame  *image.RGBA
}

func newWaitWindow(w, h int) *waitWindow {
	return &waitWindow{w: w, h: h, events: make(chan window.Event, 64), wakes: make(chan struct{}, 1)}
}

func (w *waitWindow) Poll(timeout time.Duration) []window.Event {
	var wait <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		wait = t.C
	}
	var es []window.Event
	if timeout != 0 {
		select {
		case e := <-w.events:
			es = append(es, e)
		case <-w.wakes:
		case <-wait:
		}
	}
	for {
		select {
		case e := <-w.events:
			es = append(es, e)
		default:
			return es
		}
	}
}

func (w *waitWindow) Wake() {
	select {
	case w.wakes <- struct{}{}:
	default:
	}
}

func (w *waitWindow) Show(img *image.RGBA, at image.Point) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.frame = image.NewRGBA(img.Rect)
	copy(w.frame.Pix, img.Pix)
	return nil
}

func (w *waitWindow) SetCursor(string) error { return nil }
func (w *waitWindow) Size() (int, int)       { return w.w, w.h }

// titled waits for the window's title to be want.
func (w *waitWindow) titled(t *testing.T, want string) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		w.mu.Lock()
		title := w.title
		w.mu.Unlock()
		if title == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("title %q, want %q", title, want)
		}
	}
}

// at waits for the pixel at x, y of what the window shows to be want.
func (w *waitWindow) at(t *testing.T, what string, x, y int, want color.RGBA) {
	t.Helper()
	var got color.RGBA
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		w.mu.Lock()
		if w.frame != nil {
			got = w.frame.RGBAAt(x, y)
		}
		w.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%s: the pixel at %d,%d is %v, want %v", what, x, y, got, want)
		}
	}
}
func (w *waitWindow) SetTitle(t string) error {
	w.mu.Lock()
	w.title = t
	w.mu.Unlock()
	return nil
}

// TestWindowCloseStopsScript checks that closing the window of a page
// stuck in a script ends Run.
func TestWindowCloseStopsScript(t *testing.T) {
	win := newWaitWindow(320, 200)
	b, err := New(win, Options{Fetch: func(*Request) ([]byte, error) { return []byte(loopPage), nil }})
	if err != nil {
		t.Fatal(err)
	}
	ran := running(t, b, "http://test/loop")
	win.titled(t, "loop")
	time.Sleep(300 * time.Millisecond)
	win.events <- window.Event{Kind: window.Close}
	select {
	case err := <-ran:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("closing the window did not end Run")
	}
}

// TestHungDialog checks that a tab whose page leaves its input waiting
// hungDelay shows the Page Unresponsive dialog over it, which Wait closes
// until the input has waited as long again, and Exit page closes with the
// page, a page saying so in its place.
func TestHungDialog(t *testing.T) {
	defer func(d time.Duration) { hungDelay = d }(hungDelay)
	hungDelay = time.Second
	dp, err := page.Open(hungPage("loop"), page.Options{Width: hungW, Height: hungH, MinHeight: hungH, MaxHeight: hungH})
	if err != nil {
		t.Fatal(err)
	}
	center := func(id string) (int, int) {
		x, y, w, h, _ := dp.ElementByID(id).Bounds()
		return (640-hungW)/2 + int(x+w/2), barHeight + 8 + int(y+h/2)
	}
	wx, wy := center("wait")
	ex, ey := center("exit")
	dp.Close()
	win := newWaitWindow(640, 300)
	b, err := New(win, Options{Chrome: newTestChrome(t, 640), Fetch: func(*Request) ([]byte, error) { return []byte(loopPage), nil }})
	if err != nil {
		t.Fatal(err)
	}
	running(t, b, "http://test/loop")
	win.titled(t, "loop")
	time.Sleep(300 * time.Millisecond)
	click := func(x, y float64) {
		win.events <- window.Event{Kind: window.MouseMove, X: x, Y: y}
		win.events <- window.Event{Kind: window.MouseDown, X: x, Y: y}
		win.events <- window.Event{Kind: window.MouseUp, X: x, Y: y}
	}
	white, blue := color.RGBA{255, 255, 255, 255}, color.RGBA{0x1a, 0x73, 0xe8, 255}
	win.at(t, "the page", wx, wy, white)
	click(20, 200)
	win.at(t, "the dialog shown", wx, wy, blue)
	click(float64(wx), float64(wy))
	win.at(t, "the dialog waited", wx, wy, white)
	win.at(t, "the dialog shown again", wx, wy, blue)
	click(float64(ex), float64(ey))
	win.titled(t, "Aw, Snap!")
}
