//go:build darwin

package window

import (
	"math"
	"os"
	"testing"
	"time"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

// TestCocoaFrameless opens a frameless window and checks its style: a
// title bar not seen, with no buttons, the content view filling the
// window, which still gets the keyboard; that the resize the window does
// itself follows the pointer from each edge, within its bounds; that it
// zooms; and, where the system lets the test post mouse events, that
// StartMove moves it.
func TestCocoaFrameless(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() { testCocoaFrameless(t) })
}

func testCocoaFrameless(t *testing.T) {
	b, err := openCocoa(Options{Title: "avrid frameless test", Width: 200, Height: 150, Frameless: true})
	if err != nil {
		t.Error(err)
		return
	}
	defer b.close()
	w := &Window{b: b}
	var seen []Event
	waitFor := func(what string, ok func(Event) bool) bool {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			seen = append(seen, w.Poll(50*time.Millisecond)...)
			for _, e := range seen {
				if ok(e) {
					seen = seen[:0]
					return true
				}
			}
		}
		t.Errorf("no %s; saw %+v", what, seen)
		seen = seen[:0]
		return false
	}
	waitFor("Focus", func(e Event) bool { return e.Kind == Focus })
	if m := send(b.win, "styleMask"); m&(1<<15) == 0 || m&15 != 15 {
		t.Errorf("style mask %#x", m)
	}
	if !sendBool(b.win, "titlebarAppearsTransparent") || send(b.win, "titleVisibility") != 1 || sendBool(b.win, "isMovable") {
		t.Error("the title bar shows, or moves the window")
	}
	for i := range uintptr(3) {
		if !sendBool(send(b.win, "standardWindowButton:", i), "isHidden") {
			t.Errorf("button %d shows", i)
		}
	}
	f, v := sendRect(b.win, "frame"), sendRect(b.view, "bounds")
	if f.Size != v.Size || v.Size != (point{200, 150}) {
		t.Errorf("frame %v, content view %v", f.Size, v.Size)
	}
	if ww, wh := w.Size(); ww != 200 || wh != 150 {
		t.Errorf("size %d×%d", ww, wh)
	}

	if err := w.SetMinSize(150, 120); err != nil {
		t.Error(err)
	}
	for _, c := range []struct {
		edge          Edge
		dx, dy        float64
		width, height float64
		x, y          float64
	}{
		// AppKit's y goes up the screen.
		{EdgeBottom | EdgeRight, 30, -20, 230, 170, 0, -20},
		{EdgeTop | EdgeLeft, -10, 10, 240, 180, -10, 0},
		{EdgeLeft, 200, 0, 150, 180, 90, 0},
		{EdgeTop, 0, -100, 150, 120, 0, 0},
	} {
		start := sendRect(b.win, "frame")
		b.sizing = &cocoaSizing{edge: c.edge, mouse: point{500, 500}, content: point{start.Size.X, start.Size.Y}, frame: start}
		b.resizeTo(point{500 + c.dx, 500 + c.dy})
		b.sizing = nil
		got := sendRect(b.win, "frame")
		want := rect{Origin: point{start.Origin.X + c.x, start.Origin.Y + c.y}, Size: point{c.width, c.height}}
		if got != want {
			t.Errorf("resized from edge %d by %v, %v: %v, want %v", c.edge, c.dx, c.dy, got, want)
		}
		waitFor("Resize", func(e Event) bool {
			return e.Kind == Resize && e.Width == int(c.width) && e.Height == int(c.height)
		})
	}

	if err := w.ToggleMaximize(); err != nil {
		t.Error(err)
	}
	waitFor("Resize as it zooms", func(e Event) bool { return e.Kind == Resize && e.Width > 400 })
	if err := w.ToggleMaximize(); err != nil {
		t.Error(err)
	}
	waitFor("Resize back", func(e Event) bool { return e.Kind == Resize && e.Width == 150 && e.Height == 120 })

	// A press posted to the system, as the user's would come, on the
	// window, and the pointer dragged 40, 30 px with it held.
	var post func(typ uint32, x, y float64)
	if err := bindC(func() {
		cg, err := cfunc.Open("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
		if err != nil {
			panic(err)
		}
		create := cfunc.Fn4[unsafe.Pointer, unsafe.Pointer, uint32, point, uint32](cg, "CGEventCreateMouseEvent")
		postEvent := cfunc.Fn2[cfunc.Void, uint32, unsafe.Pointer](cg, "CGEventPost")
		release := cfunc.Fn1[cfunc.Void, unsafe.Pointer](cg, "CFRelease")
		post = func(typ uint32, x, y float64) {
			e := create(nil, typ, point{x, y}, 0)
			postEvent(0, e)
			release(e)
		}
	}); err != nil {
		t.Error(err)
		return
	}
	x0, y0, _ := w.Position()
	at := point{float64(x0) + 20, float64(y0) + 20}
	post(5, at.X, at.Y)
	post(1, at.X, at.Y)
	deadline := time.Now().Add(time.Second)
	for down := false; !down; {
		if time.Now().After(deadline) {
			// Not t.Skip, which would end the main goroutine.
			post(2, at.X, at.Y)
			t.Log("the system takes no posted mouse events from the test, which Accessibility has to trust: not moving it")
			return
		}
		for _, e := range w.Poll(20 * time.Millisecond) {
			down = down || e.Kind == MouseDown
		}
	}
	if err := w.StartMove(); err != nil {
		t.Error(err)
	}
	for i := 1; i <= 5; i++ {
		post(6, at.X+float64(8*i), at.Y+float64(6*i))
		w.Poll(30 * time.Millisecond)
	}
	post(2, at.X+40, at.Y+30)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		w.Poll(30 * time.Millisecond)
	}
	if x, y, _ := w.Position(); math.Abs(float64(x-x0-40)) > 1 || math.Abs(float64(y-y0-30)) > 1 {
		t.Errorf("at %d, %d after a drag of 40, 30 from %d, %d", x, y, x0, y0)
	}
}
