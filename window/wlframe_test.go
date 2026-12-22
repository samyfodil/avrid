//go:build linux && (amd64 || arm64)

package window

import (
	"fmt"
	"image"
	"math"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestWaylandDrag checks the requests a window makes to be moved,
// resized and maximized, and that it makes none to be moved with the
// main button not held, against a fake compositor on a socketpair.
func TestWaylandDrag(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[1])
	f := os.NewFile(uintptr(fds[0]), "wayland")
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	w := &wlWindow{conn: c.(*net.UnixConn), surface: 3, xdgSurface: 4, toplevel: 5, seat: 8, pointer: 9, w: 640, h: 480, configured: true}
	request := func() string {
		t.Helper()
		b := make([]byte, 64)
		n, err := unix.Read(fds[1], b)
		if err != nil {
			t.Fatal(err)
		}
		b = b[:n]
		s := fmt.Sprintf("%d/%d", le.Uint32(b), le.Uint32(b[4:])&0xffff)
		for b = b[8:]; len(b) >= 4; b = b[4:] {
			s += fmt.Sprintf(" %d", le.Uint32(b))
		}
		return s
	}
	button := func(serial, code, state uint32) {
		a := le.AppendUint32(le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, serial), 0), code), state)
		w.mu.Lock()
		w.event(9, 3, a, nil, nil)
		w.mu.Unlock()
	}
	expect := func(what, want string) {
		t.Helper()
		if got := request(); got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}

	button(41, 0x110, 1)
	if err := w.drag(0); err != nil {
		t.Fatal(err)
	}
	expect("move", "5/5 8 41")
	button(42, 0x111, 1)
	if err := w.drag(EdgeBottom | EdgeRight); err != nil {
		t.Fatal(err)
	}
	expect("resize", "5/6 8 41 10")
	button(43, 0x110, 0)
	if err := w.drag(0); err != nil {
		t.Fatal(err)
	}
	if err := w.do(Maximize); err != nil {
		t.Fatal(err)
	}
	expect("maximize, with the button released", "5/9")
	states := le.AppendUint32(le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, 1920), 1080), 4), 1)
	w.mu.Lock()
	w.event(5, 0, states, nil, nil)
	w.event(4, 0, le.AppendUint32(nil, 7), nil, nil)
	w.mu.Unlock()
	expect("ack", "4/4 7")
	if err := w.do(Maximize); err != nil {
		t.Fatal(err)
	}
	expect("unmaximize", "5/10")
}

// TestWaylandMove opens a frameless window on a wlroots compositor, sway's
// say, which floats it, as its size is fixed, presses on it with the
// virtual pointer, moves it with StartMove and checks that the pointer
// is where it was on the screen but elsewhere on the window. It runs
// with AVRID_WAYLAND_TEST set.
func TestWaylandMove(t *testing.T) {
	if os.Getenv("AVRID_WAYLAND_TEST") == "" {
		t.Skip("set AVRID_WAYLAND_TEST to open a window")
	}
	b, err := openWayland(Options{Title: "avrid move test", Width: 200, Height: 150, Frameless: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	w := &Window{b: b}
	if err := w.SetMinSize(200, 150); err != nil {
		t.Fatal(err)
	}
	if err := w.SetMaxSize(200, 150); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 200, 150))
	var got []Event
	pump := func(d time.Duration) {
		for deadline := time.Now().Add(d); time.Now().Before(deadline); {
			for _, e := range w.Poll(20 * time.Millisecond) {
				if e.Kind == Expose || e.Kind == Resize {
					b.show(img, image.Point{})
				}
				got = append(got, e)
			}
		}
	}
	b.show(img, image.Point{})
	pump(500 * time.Millisecond)

	b.mu.Lock()
	vpm := b.globals["zwlr_virtual_pointer_manager_v1"]
	b.mu.Unlock()
	if vpm.name == 0 {
		t.Skip("the compositor has no virtual pointer")
	}
	pm, ptr := b.newID(), b.newID()
	b.send(b.registry, 0, -1, vpm.name, "zwlr_virtual_pointer_manager_v1", uint32(1), pm)
	b.send(pm, 0, -1, b.seat, ptr)
	if err := b.roundtrip(); err != nil {
		t.Fatal(err)
	}
	last := func() (Event, bool) {
		for i := len(got) - 1; i >= 0; i-- {
			if got[i].Kind == MouseMove {
				return got[i], true
			}
		}
		return Event{}, false
	}
	// Positions in a 4096×4096 extent, which the compositor scales to its
	// outputs, as testWaylandInput has them.
	moveTo := func(x, y float64) (Event, bool) {
		got = got[:0]
		b.send(ptr, 1, -1, uint32(0), uint32(x), uint32(y), uint32(4096), uint32(4096))
		b.send(ptr, 4, -1)
		pump(300 * time.Millisecond)
		return last()
	}
	moveTo(2000, 2000)
	a, ok := moveTo(2048, 2048)
	if !ok {
		t.Fatal("the pointer is not over the window")
	}
	at, ok := moveTo(2148, 2148)
	if !ok {
		t.Fatal("the pointer left the window")
	}
	sx, sy := (at.X-a.X)/100, (at.Y-a.Y)/100
	if sx <= 0 || sy <= 0 {
		t.Fatalf("pointer at %v then %v", a, at)
	}
	start, ok := moveTo(2048, 2048)
	if !ok {
		t.Fatal("the pointer left the window")
	}
	got = got[:0]
	b.send(ptr, 2, -1, uint32(0), uint32(0x110), uint32(1))
	b.send(ptr, 4, -1)
	pump(200 * time.Millisecond)
	if err := w.StartMove(); err != nil {
		t.Fatal(err)
	}
	pump(100 * time.Millisecond)
	// The pointer drags the window 30, 20 px right and down.
	for i := 1; i <= 5; i++ {
		b.send(ptr, 1, -1, uint32(0), uint32(2048+float64(6*i)/sx), uint32(2048+float64(4*i)/sy), uint32(4096), uint32(4096))
		b.send(ptr, 4, -1)
		pump(50 * time.Millisecond)
	}
	b.send(ptr, 2, -1, uint32(0), uint32(0x110), uint32(0))
	b.send(ptr, 4, -1)
	pump(200 * time.Millisecond)
	moveTo(2000, 2000)
	after, ok := moveTo(2048, 2048)
	if !ok {
		t.Fatal("the pointer is not over the window after the move")
	}
	if dx, dy := start.X-after.X, start.Y-after.Y; math.Abs(dx-30) > 2 || math.Abs(dy-20) > 2 {
		t.Errorf("the window moved %v, %v, want 30, 20 (pointer at %v on it, then %v)", dx, dy, start, after)
	}
}
