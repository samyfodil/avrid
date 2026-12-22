//go:build linux

package window

import (
	"errors"
	"os"
	"slices"
	"testing"
	"time"
)

// TestX11Frameless opens a frameless window and checks that it asks for
// no decorations; under a window manager, which AVRID_X11_WM says runs,
// that it has no frame and that StartMove, on a press of the X server's
// XTEST pointer, moves it as the pointer moves.
func TestX11Frameless(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	b, err := openX11(Options{Title: "avrid frameless test", Width: 200, Height: 150, Frameless: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	w := &Window{b: b}
	motif, err := b.atom("_MOTIF_WM_HINTS")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := b.atoms32(b.win, motif, motif); err != nil || !slices.Equal(v, []uint32{2, 0, 0, 0, 0}) {
		t.Errorf("_MOTIF_WM_HINTS %v, %v", v, err)
	}
	var seen []Event
	waitFor := func(what string, ok func(Event) bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			seen = append(seen, w.Poll(50*time.Millisecond)...)
			for _, e := range seen {
				if ok(e) {
					seen = seen[:0]
					return
				}
			}
		}
		x, y, err := w.Position()
		t.Fatalf("no %s; at %d, %d (%v), saw %+v", what, x, y, err, seen)
	}
	pump := func() {
		for deadline := time.Now().Add(50 * time.Millisecond); time.Now().Before(deadline); {
			seen = append(seen, w.Poll(10*time.Millisecond)...)
		}
	}
	waitFor("Expose", func(e Event) bool { return e.Kind == Expose })
	if os.Getenv("AVRID_X11_WM") == "" {
		// With no window manager to ask, it cannot be moved.
		if err := w.StartMove(); !errors.Is(err, ErrUnsupported) {
			t.Logf("StartMove with no window manager: %v", err)
		}
		return
	}
	// The window manager says what frame it put around the window.
	for deadline := time.Now().Add(2 * time.Second); ; w.Poll(50 * time.Millisecond) {
		if v, err := b.atoms32(b.win, b.extents.Load(), 6); err == nil && len(v) == 4 {
			if v[0]+v[1]+v[2]+v[3] != 0 {
				t.Errorf("frame %v around a frameless window", v)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the window manager gave no _NET_FRAME_EXTENTS")
		}
	}
	if err := w.SetPosition(100, 80); err != nil {
		t.Fatal(err)
	}
	waitFor("Move to (100, 80)", func(e Event) bool { return e.Kind == Move && e.X == 100 && e.Y == 80 })

	rep, err := b.call(request(98, 0, u32s(5), []byte("XTEST"))) // QueryExtension
	if err != nil || rep[8] == 0 {
		t.Skipf("the X server has no XTEST: %v", err)
	}
	xtest := rep[9]
	fake := func(typ, detail uint8, x, y int) {
		t.Helper()
		body := make([]byte, 32)
		body[0], body[1] = typ, detail
		le.PutUint32(body[8:], b.root)
		le.PutUint16(body[20:], uint16(x))
		le.PutUint16(body[22:], uint16(y))
		if err := b.send(request(xtest, 2, body)); err != nil { // FakeInput
			t.Fatal(err)
		}
	}
	fake(6, 0, 120, 100)
	waitFor("MouseMove", func(e Event) bool { return e.Kind == MouseMove })
	fake(4, 1, 120, 100)
	waitFor("MouseDown", func(e Event) bool { return e.Kind == MouseDown })
	if err := w.StartMove(); err != nil {
		t.Fatal(err)
	}
	waitFor("MouseUp", func(e Event) bool { return e.Kind == MouseUp })
	pump()
	for i := 1; i <= 5; i++ {
		fake(6, 0, 120+8*i, 100+6*i)
		pump()
	}
	fake(5, 1, 160, 130)
	waitFor("Move to (140, 110)", func(e Event) bool { return e.Kind == Move && e.X == 140 && e.Y == 110 })
	if x, y, err := w.Position(); x != 140 || y != 110 || err != nil {
		t.Errorf("Position %d, %d, %v after the move", x, y, err)
	}

	// Its bottom right corner, at (339, 259), dragged 30, 20 px out.
	fake(6, 0, 335, 255)
	fake(4, 1, 335, 255)
	waitFor("MouseDown", func(e Event) bool { return e.Kind == MouseDown })
	if err := w.StartResize(EdgeBottom | EdgeRight); err != nil {
		t.Fatal(err)
	}
	pump()
	for i := 1; i <= 5; i++ {
		fake(6, 0, 335+6*i, 255+4*i)
		pump()
	}
	fake(5, 1, 365, 275)
	waitFor("Resize to 230×170", func(e Event) bool { return e.Kind == Resize && e.Width == 230 && e.Height == 170 })

	if err := w.ToggleMaximize(); err != nil {
		t.Fatal(err)
	}
	waitFor("Resize as it maximizes", func(e Event) bool { return e.Kind == Resize && e.Width > 1000 })
	if err := w.ToggleMaximize(); err != nil {
		t.Fatal(err)
	}
	waitFor("Resize back to 230×170", func(e Event) bool { return e.Kind == Resize && e.Width == 230 && e.Height == 170 })
}
