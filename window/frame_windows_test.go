//go:build windows

package window

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

// TestWin32Frameless opens a frameless window and checks that it keeps
// the frame's styles, for the system's snapping and resizing, with its
// client area over all of it; that its edges hit test as borders to
// resize from; that it maximizes into its monitor's work area and back;
// and that fullscreen and back keeps it frameless.
func TestWin32Frameless(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() { testWin32Frameless(t) })
}

func testWin32Frameless(t *testing.T) {
	b, err := openWin32(Options{Title: "avrid frameless test", Width: 200, Height: 150, Frameless: true})
	if err != nil {
		t.Error(err)
		return
	}
	defer b.close()
	w := &Window{b: b}
	w.Poll(0)
	rects := func() (outer, client winRect) {
		getWindowRect.Call(b.hwnd, uintptr(unsafe.Pointer(&outer)))
		getClientRect.Call(b.hwnd, uintptr(unsafe.Pointer(&client)))
		return outer, client
	}
	size := func(r winRect) [2]int32 { return [2]int32{r.right - r.left, r.bottom - r.top} }
	style, _, _ := getWindowLong.Call(b.hwnd, ^uintptr(15))
	if style&wsOverlappedWindow != wsOverlappedWindow {
		t.Errorf("style %#x", style)
	}
	outer, client := rects()
	if size(outer) != [2]int32{200, 150} || size(client) != size(outer) {
		t.Errorf("window %+v, client area %+v", outer, client)
	}
	if ww, wh := w.Size(); ww != 200 || wh != 150 {
		t.Errorf("size %d×%d", ww, wh)
	}

	hit := func(x, y int32) uintptr {
		r, _, _ := sendMessage.Call(b.hwnd, wmNcHitTest, 0, uintptr(uint16(x))|uintptr(uint16(y))<<16)
		return r
	}
	l, tp, r, bt := outer.left, outer.top, outer.right-1, outer.bottom-1
	mx, my := (l+r)/2, (tp+bt)/2
	for _, c := range []struct {
		x, y int32
		want uintptr
	}{
		{mx, my, 1}, {l, my, 10}, {r, my, 11}, {mx, tp, 12}, {l + 1, tp + 1, 13}, {r, tp, 14},
		{mx, bt, 15}, {l, bt, 16}, {r - 1, bt - 1, 17}, {mx, tp + 20, 1},
	} {
		if got := hit(c.x, c.y); got != c.want {
			t.Errorf("hit test at (%d, %d) of %+v: %d, want %d", c.x, c.y, outer, got, c.want)
		}
	}

	resized := func(what string, ok func(Event) bool) {
		t.Helper()
		var seen []Event
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			for _, e := range w.Poll(50 * time.Millisecond) {
				if e.Kind == Resize && ok(e) {
					return
				}
				seen = append(seen, e)
			}
		}
		t.Errorf("no Resize %s; saw %+v", what, seen)
	}
	work, _ := workArea(b.hwnd)
	if err := w.ToggleMaximize(); err != nil {
		t.Error(err)
	}
	resized("to the work area", func(e Event) bool {
		return e.Width == int(work.right-work.left) && e.Height == int(work.bottom-work.top)
	})
	if z, _, _ := isZoomed.Call(b.hwnd); z == 0 {
		t.Error("not maximized")
	}
	var at [2]int32
	clientToScreen.Call(b.hwnd, uintptr(unsafe.Pointer(&at)))
	if at != [2]int32{work.left, work.top} {
		t.Errorf("maximized client area at %v, work area %+v", at, work)
	}
	if got := hit(work.left, work.top); got != 1 {
		t.Errorf("maximized, the corner hit tests as %d", got)
	}
	if err := w.ToggleMaximize(); err != nil {
		t.Error(err)
	}
	resized("back to 200×150", func(e Event) bool { return e.Width == 200 && e.Height == 150 })

	if err := w.SetFullscreen(true); err != nil {
		t.Error(err)
	}
	resized("to fullscreen", func(e Event) bool { return e.Width > 200 })
	if err := w.SetFullscreen(false); err != nil {
		t.Error(err)
	}
	resized("out of fullscreen", func(e Event) bool { return e.Width == 200 && e.Height == 150 })
	if outer, client := rects(); size(outer) != [2]int32{200, 150} || size(client) != size(outer) {
		t.Errorf("out of fullscreen, window %+v, client area %+v", outer, client)
	}
	if err := w.SetSize(300, 200); err != nil {
		t.Error(err)
	}
	resized("to 300×200", func(e Event) bool { return e.Width == 300 && e.Height == 200 })
	if outer, _ := rects(); size(outer) != [2]int32{300, 200} {
		t.Errorf("sized to 300×200, the window is %+v", outer)
	}
	// With the main button not held, it does nothing.
	if err := w.StartMove(); err != nil {
		t.Error(err)
	}
}
