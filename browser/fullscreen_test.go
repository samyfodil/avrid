package browser

import (
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// fsWindow is a fake window that can fill the screen, noting each time
// it is asked to fill it or not.
// fsWindow is a window that fills an 800×400 screen, reporting its new
// size as the next events.
type fsWindow struct {
	fakeWindow
	asked  []bool
	events []window.Event
}

func (f *fsWindow) SetFullscreen(on bool) error {
	f.asked = append(f.asked, on)
	f.w, f.h = 640, 300
	if on {
		f.w, f.h = 800, 400
	}
	f.events = append(f.events, window.Event{Kind: window.Resize, Width: f.w, Height: f.h})
	return nil
}

// fullscreenServer serves testdata/fullscreen.html as pageServer serves
// a page, and the document of its frames at /frame.
func fullscreenServer(t *testing.T, result chan<- string) http.Handler {
	frame, err := os.ReadFile("testdata/fullscreen-frame.html")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", pageServer(t, "fullscreen", result))
	mux.HandleFunc("/frame", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(frame)
	})
	return mux
}

// fullscreenPage opens testdata/fullscreen.html in a browser whose window
// can fill the screen, and runs it until its script is ready for clicks.
func fullscreenPage(t *testing.T) (*Tab, *fsWindow, chan string) {
	t.Helper()
	result := make(chan string, 1)
	srv := httptest.NewServer(fullscreenServer(t, result))
	t.Cleanup(srv.Close)
	win := &fsWindow{fakeWindow: fakeWindow{w: 640, h: 300}}
	b, err := New(win, Options{Chrome: newTestChrome(t, 640)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if underRace {
		b.visit(srv.URL + "/?slow=20")
	} else {
		b.visit(srv.URL + "/")
	}
	runUntil(t, b, func() bool { return logged(b, "ready") })
	return b, win, result
}

// runUntil runs the browser until done reports it is, a frame each turn
// the page wants one, the window's events coming the turn after it made
// them, as a window manager answers the browser after the page has.
func runUntil(t *testing.T, b *Tab, done func() bool) {
	t.Helper()
	var evs []window.Event
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		if done() {
			return
		}
		step(b, evs...)
		b.rt.Advance(20 * time.Millisecond)
		if b.rt.WantsFrame() {
			if err := b.rt.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		evs = nil
		if f, ok := b.win.(*fsWindow); ok {
			evs, f.events = f.events, nil
		}
		time.Sleep(time.Millisecond)
	}
	v, _ := b.rt.Run("out", "typeof out === 'object' ? out.join('\\n') : ''")
	t.Fatalf("timed out; the page logged:\n%s", v.String())
}

// stepsDone reports whether the page's script has run its first k
// steps, one for each click.
func stepsDone(b *Tab, k int) bool {
	v, err := b.rt.Run("steps", "window.stepsDone === "+strconv.Itoa(k))
	return err == nil && v.ToBoolean()
}

// logged reports whether the page's script logged a line starting with s.
func logged(b *Tab, s string) bool {
	v, err := b.rt.Run("logged", "typeof out === 'object' && out.some(l => l.startsWith("+strconv.Quote(s)+"))")
	return err == nil && v.ToBoolean()
}

// TestFullscreen requests elements fullscreen, in the page and in frames
// of other origins with and without allowfullscreen, checking what the
// page sees against Chrome's, and that the window fills the screen with
// no toolbar while the page shows an element fullscreen.
func TestFullscreen(t *testing.T) {
	b, win, result := fullscreenPage(t)
	for k := 1; k <= 8; k++ {
		step(b, click(20, 240)...)
		runUntil(t, b, func() bool { return stepsDone(b, k) })
		if k == 1 {
			w, h := b.rt.Page().Viewport()
			if !b.fullscreen || w != 800 || h != 400 {
				t.Errorf("fullscreen: %v, viewport %dx%d; want true, 800x400", b.fullscreen, w, h)
			}
		}
	}
	runUntil(t, b, func() bool { return logged(b, "frames ") })
	step(b, click(450, 100)...)
	runUntil(t, b, func() bool { return logged(b, "frame x error") })
	step(b, click(450, 220)...)
	var got string
	runUntil(t, b, func() bool {
		select {
		case got = <-result:
			return true
		default:
			return false
		}
	})
	compareLines(t, "fullscreen", got)
	if w, h := b.rt.Page().Viewport(); b.fullscreen || w != 640 || h != 260 {
		t.Errorf("after: fullscreen %v, viewport %dx%d; want false, 640x260", b.fullscreen, w, h)
	}
	want := slices.Repeat([]bool{true, false}, 7)
	if !slices.Equal(win.asked, want) {
		t.Errorf("window asked to fill the screen %v, want %v", win.asked, want)
	}
}

// TestFullscreenEscape presses Escape while the page shows an element
// fullscreen, which takes it out of fullscreen as the browser's key: the
// page sees the change but not the key.
func TestFullscreenEscape(t *testing.T) {
	b, win, _ := fullscreenPage(t)
	if _, err := b.rt.Run("sizes", "var sizes = [], size = what => sizes.push(what + ' ' + innerWidth + 'x' + innerHeight); "+
		"addEventListener('fullscreenchange', () => size('change')); addEventListener('resize', () => size('resize')); "+
		"a.requestFullscreen = new Proxy(a.requestFullscreen, { apply: (f, t, args) => f.apply(t, args).then(v => (size('resolved'), v)) })"); err != nil {
		t.Fatal(err)
	}
	step(b, click(20, 240)...)
	runUntil(t, b, func() bool { return stepsDone(b, 1) })
	if _, err := b.rt.Run("keys", "addEventListener('keydown', e => out.push('keydown ' + e.key)); addEventListener('keyup', e => out.push('keyup ' + e.key))"); err != nil {
		t.Fatal(err)
	}
	step(b, window.Event{Kind: window.KeyDown, Key: "Escape", Code: "Escape"}, window.Event{Kind: window.KeyUp, Key: "Escape", Code: "Escape"})
	if _, err := b.rt.Run("escaped", "setTimeout(() => { log('escaped', name(document.fullscreenElement)); flush('escape'); }, 100)"); err != nil {
		t.Fatal(err)
	}
	runUntil(t, b, func() bool { return logged(b, "escape ") })
	v, err := b.rt.Run("out", "out.slice(out.findIndex(l => l.startsWith('enter')) + 1).join('\\n')")
	if err != nil {
		t.Fatal(err)
	}
	want := "keyup Escape\nescaped null\nescape fullscreenchange@a target=a true true false true Event path=5 fs=null ; ona ; " +
		"fullscreenchange@doc target=a true true false true Event path=5 fs=null ; ondoc ; fullscreenchange@win target=a true true false true Event path=5 fs=null"
	if got := v.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	// As in Chrome, the page goes in and out of fullscreen as the toolbar
	// goes and comes back, its window taking its new size after.
	want = "resolved 640x300,resize 640x300,change 640x300,resize 800x400,resize 800x360,change 800x360,resize 640x260"
	if v, err := b.rt.Run("sizes", "sizes.join()"); err != nil || v.String() != want {
		t.Errorf("sizes the page saw:\n%v\nwant\n%s", v, want)
	}
	if !slices.Equal(win.asked, []bool{true, false}) || b.fullscreen {
		t.Errorf("window asked %v, fullscreen %v; want [true false], false", win.asked, b.fullscreen)
	}
}
