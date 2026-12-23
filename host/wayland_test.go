//go:build linux && (amd64 || arm64)

package host

import (
	"fmt"
	"image"
	"io"
	"math"
	"net"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestWayland opens a window on the Wayland compositor, shows an image
// in it and has the compositor take it. It runs with AVRID_WAYLAND_TEST
// set, not to open windows on every test run.
func TestWayland(t *testing.T) {
	if os.Getenv("AVRID_WAYLAND_TEST") == "" {
		t.Skip("set AVRID_WAYLAND_TEST to open a window")
	}
	w, err := openWayland(Options{Title: "avrid window test", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	img := image.NewRGBA(image.Rect(0, 0, 64, 80))
	for y := range 80 {
		for x := range 64 {
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = uint8(4*x), uint8(3*y), 99, 255
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for exposed := false; !exposed; {
		if time.Now().After(deadline) {
			t.Fatal("the window was never shown")
		}
		for _, e := range w.poll(100*time.Millisecond, nil) {
			exposed = exposed || e.Kind == Expose
		}
	}
	ww, wh := w.size()
	if err := w.show(img, image.Pt(0, 20)); err != nil {
		t.Fatal(err)
	}
	if err := w.roundtrip(); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	b := w.buffers
	w.mu.Unlock()
	if len(b) != 1 {
		t.Fatalf("%d buffers", len(b))
	}
	for _, b := range b {
		if b.w != ww || b.h != wh {
			t.Errorf("buffer %dx%d for a %dx%d window", b.w, b.h, ww, wh)
		}
		if got, want := [4]byte(b.data[4*(21*ww+33):]), [4]byte{99, uint8(3 * 41), 4 * 33, 0xff}; got != want {
			t.Errorf("pixel (33, 21): %v, want %v", got, want)
		}
	}
	if err := w.setTitle("avrid window test 2"); err != nil {
		t.Error(err)
	}
	if err := w.roundtrip(); err != nil {
		t.Error(err)
	}
	// Fill the window at the size the compositor gave it, which input
	// goes to.
	for _, e := range w.poll(200*time.Millisecond, nil) {
		if e.Kind == Close || e.Kind == Closed {
			t.Fatal("closed")
		}
	}
	if err := w.show(img, image.Pt(0, 0)); err != nil {
		t.Fatal(err)
	}
	testWaylandInput(t, w)
}

// testWaylandInput moves, clicks and types on w through the virtual
// pointer and keyboard of wlroots compositors.
func testWaylandInput(t *testing.T, w *wlWindow) {
	w.mu.Lock()
	vpm, vkm := w.globals["zwlr_virtual_pointer_manager_v1"], w.globals["zwp_virtual_keyboard_manager_v1"]
	w.mu.Unlock()
	if vpm.name == 0 || vkm.name == 0 {
		t.Log("the compositor has no virtual pointer or keyboard: not checking input")
		return
	}
	pm, km, ptr, kbd := w.newID(), w.newID(), w.newID(), w.newID()
	w.send(w.registry, 0, -1, vpm.name, "zwlr_virtual_pointer_manager_v1", uint32(1), pm)
	w.send(w.registry, 0, -1, vkm.name, "zwp_virtual_keyboard_manager_v1", uint32(1), km)
	w.send(pm, 0, -1, w.seat, ptr)
	w.send(km, 0, -1, w.seat, kbd)

	keymapText := defaultKeymap(t)
	fd, err := unix.MemfdCreate("keymap", unix.MFD_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	unix.Write(fd, append([]byte(keymapText), 0))
	w.send(kbd, 0, fd, uint32(1), uint32(len(keymapText)+1))
	unix.Close(fd)
	// The seat gets the devices, and the window takes them.
	for range 2 {
		if err := w.roundtrip(); err != nil {
			t.Fatal(err)
		}
	}
	w.mu.Lock()
	hasPointer, hasKeyboard := w.pointer != 0, w.keyboard != 0
	w.mu.Unlock()
	if !hasPointer || !hasKeyboard {
		t.Fatalf("pointer %v, keyboard %v", hasPointer, hasKeyboard)
	}

	var got []Event
	collect := func(until func() bool) {
		deadline := time.Now().Add(2 * time.Second)
		for !until() && time.Now().Before(deadline) {
			got = append(got, w.poll(50*time.Millisecond, nil)...)
		}
	}
	last := func(k Kind) (Event, bool) {
		for i := len(got) - 1; i >= 0; i-- {
			if got[i].Kind == k {
				return got[i], true
			}
		}
		return Event{}, false
	}
	// Positions in a 4096×4096 extent, which the compositor scales to its
	// outputs: two of them give the scale and where the window is.
	moveTo := func(x, y float64) Event {
		got = got[:0]
		w.send(ptr, 1, -1, uint32(0), uint32(x), uint32(y), uint32(4096), uint32(4096))
		w.send(ptr, 4, -1)
		collect(func() bool { _, ok := last(MouseMove); return ok })
		// The pointer entering reports where it was before: take where
		// it moves after.
		got = append(got, w.poll(100*time.Millisecond, nil)...)
		e, ok := last(MouseMove)
		if !ok {
			t.Fatalf("no pointer motion: %+v", got)
		}
		return e
	}
	a, b := moveTo(2048, 2048), moveTo(2560, 2560)
	sx, sy := (b.X-a.X)/512, (b.Y-a.Y)/512
	if sx <= 0 || sy <= 0 {
		t.Fatalf("pointer at %v then %v", a, b)
	}
	if at := moveTo(2048+(10-a.X)/sx, 2048+(5-a.Y)/sy); math.Abs(at.X-10) > 1 || math.Abs(at.Y-5) > 1 {
		t.Fatalf("pointer at %v, not (10, 5)", at)
	}
	got = got[:0]
	w.send(ptr, 2, -1, uint32(0), uint32(0x110), uint32(1))
	w.send(ptr, 4, -1)
	w.send(ptr, 2, -1, uint32(0), uint32(0x110), uint32(0))
	w.send(ptr, 4, -1)
	collect(func() bool { _, ok := last(MouseUp); return ok })
	down, _ := last(MouseDown)
	up, _ := last(MouseUp)
	for _, e := range []Event{down, up} {
		if e.Button != 0 || math.Abs(e.X-10) > 1 || math.Abs(e.Y-5) > 1 {
			t.Errorf("button %+v, want the main one at (10, 5)", e)
		}
	}
	if down.Kind != MouseDown || up.Kind != MouseUp {
		t.Errorf("no click: %+v", got)
	}

	got = got[:0]
	// The A key, then Shift held and A again.
	key := func(code, state uint32) { w.send(kbd, 1, -1, uint32(0), code, state) }
	key(30, 1)
	key(30, 0)
	key(42, 1)
	w.send(kbd, 2, -1, uint32(1), uint32(0), uint32(0), uint32(0))
	key(30, 1)
	key(30, 0)
	key(42, 0)
	w.send(kbd, 2, -1, uint32(0), uint32(0), uint32(0), uint32(0))
	var keys []Event
	collect(func() bool {
		keys = keys[:0]
		for _, e := range got {
			if e.Kind == KeyDown || e.Kind == KeyUp {
				keys = append(keys, e)
			}
		}
		return len(keys) >= 6
	})
	want := []Event{
		{Kind: KeyDown, Key: "a", Code: "KeyA"}, {Kind: KeyUp, Key: "a", Code: "KeyA"},
		{Kind: KeyDown, Key: "Shift", Code: "ShiftLeft", Mods: Mods{Shift: true}},
		{Kind: KeyDown, Key: "A", Code: "KeyA", Mods: Mods{Shift: true}},
		{Kind: KeyUp, Key: "A", Code: "KeyA", Mods: Mods{Shift: true}},
		{Kind: KeyUp, Key: "Shift", Code: "ShiftLeft"},
	}
	if len(keys) != len(want) {
		t.Fatalf("keys %+v, want %+v", keys, want)
	}
	for i := range want {
		if !reflect.DeepEqual(keys[i], want[i]) {
			t.Errorf("key %d: %+v, want %+v", i, keys[i], want[i])
		}
	}
}

// TestWaylandSuspended has the compositor configure the window suspended
// and back, which is it hidden and seen again.
func TestWaylandSuspended(t *testing.T) {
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
	w := &wlWindow{conn: c.(*net.UnixConn), xdgSurface: 4, toplevel: 5, configured: true, w: 64, h: 48}
	configure := func(states ...uint32) []Kind {
		a := le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, 64), 48), uint32(4*len(states)))
		for _, s := range states {
			a = le.AppendUint32(a, s)
		}
		out, _ := w.event(5, 0, a, nil, nil)
		out, _ = w.event(4, 0, le.AppendUint32(nil, 1), nil, out)
		var kinds []Kind
		for _, e := range out {
			kinds = append(kinds, e.Kind)
		}
		return kinds
	}
	for i, c := range []struct {
		states []uint32
		want   []Kind
	}{
		{[]uint32{4}, nil},
		{[]uint32{9}, []Kind{Hidden}},
		{[]uint32{4, 9}, nil},
		{[]uint32{4}, []Kind{Visible}},
	} {
		if got := configure(c.states...); !slices.Equal(got, c.want) {
			t.Errorf("configure %d, states %v: %v, want %v", i, c.states, got, c.want)
		}
	}
}

// TestWaylandDrop drags files over the window and drops them, the test
// playing the compositor: it sends the data device's events and writes
// the uri-list to the pipe the window asks for it on.
func TestWaylandDrop(t *testing.T) {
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
	w := &wlWindow{conn: c.(*net.UnixConn), events: make(chan Event, 16), surface: 3}
	w.dnd.device, w.dnd.version = 9, 3
	const offer = 0xff000001
	str := func(b []byte, s string) []byte {
		b = le.AppendUint32(b, uint32(len(s)+1))
		b = append(append(b, s...), 0)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	fixed := func(b []byte, v float64) []byte { return le.AppendUint32(b, uint32(int32(v*256))) }
	ev := func(obj uint32, op uint16, a []byte) {
		w.mu.Lock()
		defer w.mu.Unlock()
		out, _ := w.event(obj, op, a, nil, nil)
		for _, e := range out {
			w.events <- e
		}
	}
	// The window asks for the uri-list with a pipe, after accepting it.
	var requests []string
	served := make(chan struct{})
	go func() {
		defer close(served)
		buf, oob := make([]byte, 512), make([]byte, unix.CmsgSpace(4))
		for {
			n, oobn, _, _, err := unix.Recvmsg(fds[1], buf, oob, 0)
			if err != nil || n == 0 {
				return
			}
			for b := buf[:n]; len(b) >= 8; {
				size := int(le.Uint32(b[4:]) >> 16)
				requests = append(requests, fmt.Sprintf("%#x/%d", le.Uint32(b), le.Uint32(b[4:])&0xffff))
				if le.Uint32(b[4:])&0xffff == 1 && oobn > 0 {
					msgs, _ := unix.ParseSocketControlMessage(oob[:oobn])
					pipe, _ := unix.ParseUnixRights(&msgs[0])
					mime := string(b[12 : 12+le.Uint32(b[8:])-1])
					unix.Write(pipe[0], []byte(map[string]string{
						"text/uri-list": "file:///tmp/x.png\r\nfile:///home/u/a%20b.txt\r\n",
						"text/plain":    "file:///tmp/x.png",
						"text/html":     "<i>x</i>",
					}[mime]))
					unix.Close(pipe[0])
				}
				if le.Uint32(b[4:])&0xffff == 3 {
					return
				}
				b = b[size:]
			}
		}
	}()
	ev(9, 0, le.AppendUint32(nil, offer))
	ev(offer, 0, str(nil, "text/plain"))
	ev(offer, 0, str(nil, "text/uri-list"))
	ev(offer, 0, str(nil, "text/html"))
	ev(9, 1, le.AppendUint32(fixed(fixed(le.AppendUint32(le.AppendUint32(nil, 7), 3), 10.5), 20), offer))
	next := func() Event {
		select {
		case e := <-w.events:
			return e
		case <-time.After(2 * time.Second):
			t.Fatal("no event")
		}
		return Event{}
	}
	// A file manager's text is the files' URI, which Chrome takes as
	// the drag's URL, though not as its text.
	paths := []string{"/tmp/x.png", "/home/u/a b.txt"}
	items := []DragItem{{Type: "text/uri-list", Data: "file:///tmp/x.png"}, {Type: "text/html", Data: "<i>x</i>"}}
	if got, want := next(), (Event{Kind: DragOver, X: 10.5, Y: 20, Items: items, Paths: paths}); !reflect.DeepEqual(got, want) {
		t.Fatalf("enter: %+v, want %+v", got, want)
	}
	ev(9, 3, fixed(fixed(le.AppendUint32(nil, 0), 30), 40))
	if got, want := next(), (Event{Kind: DragOver, X: 30, Y: 40, Items: items, Paths: paths}); !reflect.DeepEqual(got, want) {
		t.Fatalf("motion: %+v, want %+v", got, want)
	}
	ev(9, 4, nil)
	if got, want := next(), (Event{Kind: Drop, X: 30, Y: 40, Items: items, Paths: paths}); !reflect.DeepEqual(got, want) {
		t.Fatalf("drop: %+v, want %+v", got, want)
	}
	ev(9, 2, nil)
	select {
	case e := <-w.events:
		t.Errorf("after the drop: %+v", e)
	case <-served:
	}
	// accept, set_actions, receive of each type, finish.
	if want := []string{"0xff000001/0", "0xff000001/4", "0xff000001/1", "0xff000001/1", "0xff000001/1", "0xff000001/3"}; !slices.Equal(requests, want) {
		t.Errorf("requests %v, want %v", requests, want)
	}
}

// TestWaylandFullscreen checks the requests the window makes to go in and
// out of fullscreen and the events it reports as the compositor
// configures it, against a fake compositor on a socketpair.
func TestWaylandFullscreen(t *testing.T) {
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
	w := &wlWindow{conn: c.(*net.UnixConn), surface: 3, xdgSurface: 4, toplevel: 5, wmBase: 6, registry: 7, w: 640, h: 480, configured: true}
	request := func() string {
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
	configure := func(width, height int, states ...uint32) []Event {
		a := le.AppendUint32(le.AppendUint32(nil, uint32(width)), uint32(height))
		a = le.AppendUint32(a, uint32(4*len(states)))
		for _, s := range states {
			a = le.AppendUint32(a, s)
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		out, _ := w.event(5, 0, a, nil, nil)
		out, _ = w.event(4, 0, le.AppendUint32(nil, 99), nil, out)
		if got := request(); got != "4/4 99" {
			t.Errorf("ack: %s", got)
		}
		return out
	}
	check := func(what string, got []Event, want ...Event) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}
	if err := w.setFullscreen(true); err != nil {
		t.Fatal(err)
	}
	if got := request(); got != "5/11 0" {
		t.Errorf("set_fullscreen: %s", got)
	}
	check("fullscreen", configure(1920, 1080, 2, 4), Event{Kind: Resize, Width: 1920, Height: 1080}, Event{Kind: Expose})
	if err := w.setFullscreen(true); err != nil {
		t.Fatal(err)
	}
	if err := w.setFullscreen(false); err != nil {
		t.Fatal(err)
	}
	if got := request(); got != "5/12" {
		t.Errorf("unset_fullscreen: %s", got)
	}
	check("windowed", configure(0, 0, 4), Event{Kind: Resize, Width: 640, Height: 480}, Event{Kind: Expose})
	w.setFullscreen(true)
	request()
	check("fullscreen again", configure(1920, 1080, 2), Event{Kind: Resize, Width: 1920, Height: 1080}, Event{Kind: Expose})
	check("compositor's", configure(0, 0), Event{Kind: Windowed}, Event{Kind: Resize, Width: 640, Height: 480}, Event{Kind: Expose})
	if w.fullOn {
		t.Error("still asked fullscreen after the compositor took it out")
	}
}

// TestWaylandFullscreenCompositor puts a window in fullscreen and out of
// it on a real compositor. It runs with AVRID_WAYLAND_TEST set.
func TestWaylandFullscreenCompositor(t *testing.T) {
	if os.Getenv("AVRID_WAYLAND_TEST") == "" {
		t.Skip("set AVRID_WAYLAND_TEST to open a window")
	}
	w, err := openWayland(Options{Title: "avrid fullscreen test", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	settle := func() (int, int) {
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
			for _, e := range w.poll(100*time.Millisecond, nil) {
				if e.Kind == Resize || e.Kind == Expose {
					ww, wh := w.size()
					img = image.NewRGBA(image.Rect(0, 0, ww, wh))
					w.show(img, image.Point{})
				}
			}
		}
		return w.size()
	}
	w.show(img, image.Point{})
	bw, bh := settle()
	if err := w.setFullscreen(true); err != nil {
		t.Fatal(err)
	}
	fw, fh := settle()
	if !w.fullShown || fw <= bw && fh <= bh {
		t.Errorf("fullscreen: shown %v, %dx%d from %dx%d", w.fullShown, fw, fh, bw, bh)
	}
	if err := w.setFullscreen(false); err != nil {
		t.Fatal(err)
	}
	if ww, wh := settle(); w.fullShown || ww != bw || wh != bh {
		t.Errorf("windowed: shown %v, %dx%d, want %dx%d", w.fullShown, ww, wh, bw, bh)
	}
	t.Logf("windowed %dx%d, fullscreen %dx%d", bw, bh, fw, fh)
}

// TestWaylandWake checks that Wake ends a Poll that waits for events.
func TestWaylandWake(t *testing.T) {
	if os.Getenv("AVRID_WAYLAND_TEST") == "" {
		t.Skip("set AVRID_WAYLAND_TEST to open a window")
	}
	w, err := openWayland(Options{Title: "avrid window test", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	checkWake(t, w)
}

// TestWaylandSize checks that a window takes the size it is given, which
// a floating one chooses, and asks for the bounds it is given.
func TestWaylandSize(t *testing.T) {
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
	b := &wlWindow{conn: c.(*net.UnixConn), events: make(chan Event, 16), surface: 3, xdgSurface: 4, toplevel: 5, w: 640, h: 480, configured: true}
	w := &Window{b: b}
	// requests reads the n requests the window sent.
	requests := func(n int) []string {
		t.Helper()
		var got []string
		var buf []byte
		for len(got) < n {
			p := make([]byte, 64)
			k, err := unix.Read(fds[1], p)
			if err != nil {
				t.Fatal(err)
			}
			for buf = append(buf, p[:k]...); len(buf) >= 8 && len(buf) >= int(le.Uint32(buf[4:])>>16); {
				size := int(le.Uint32(buf[4:]) >> 16)
				s := fmt.Sprintf("%d/%d", le.Uint32(buf), le.Uint32(buf[4:])&0xffff)
				for a := buf[8:size]; len(a) >= 4; a = a[4:] {
					s += fmt.Sprintf(" %d", le.Uint32(a))
				}
				got, buf = append(got, s), buf[size:]
			}
		}
		return got
	}
	events := func() []Event {
		var got []Event
		for {
			select {
			case e := <-b.events:
				got = append(got, e)
			default:
				return got
			}
		}
	}
	check := func(what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}
	if err := w.SetSize(800, 600); err != nil {
		t.Fatal(err)
	}
	check("SetSize", events(), []Event{{Kind: Resize, Width: 800, Height: 600}, {Kind: Expose}})
	if err := w.SetMinSize(300, 200); err != nil {
		t.Fatal(err)
	}
	check("set_min_size, set_max_size", requests(2), []string{"5/8 300 200", "5/7 0 0"})
	check("SetMinSize", events(), []Event{{Kind: Expose}})
	if err := w.SetSize(100, 100); err != nil {
		t.Fatal(err)
	}
	check("SetSize below the minimum", events(), []Event{{Kind: Resize, Width: 300, Height: 200}, {Kind: Expose}})
	if err := w.SetMaxSize(400, 0); err != nil {
		t.Fatal(err)
	}
	check("bounded", requests(2), []string{"5/8 300 200", "5/7 400 0"})
	events()
	b.fullOn = true
	if err := w.SetSize(350, 250); err != nil {
		t.Fatal(err)
	}
	check("SetSize fullscreen", events(), []Event(nil))
	check("size to go back to", b.windowed, [2]int{350, 250})
	if _, _, err := w.Position(); err != ErrUnsupported {
		t.Errorf("Position: %v", err)
	}
	if err := w.SetPosition(1, 2); err != ErrUnsupported {
		t.Errorf("SetPosition: %v", err)
	}
	if err := w.Minimize(); err != nil {
		t.Fatal(err)
	}
	check("set_minimized", requests(1), []string{"5/13"})
}

// TestWaylandClipboard copies in one window and pastes in another,
// through the compositor's selection, under sway, whose two windows
// side by side a virtual pointer moves the user's attention between.
func TestWaylandClipboard(t *testing.T) {
	if os.Getenv("AVRID_WAYLAND_TEST") == "" {
		t.Skip("set AVRID_WAYLAND_TEST to open a window")
	}
	t.Setenv("AVRID_WINDOW", "wayland")
	a, err := Open("avrid copy", 64, 48)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	// b is another program's window: a connection of its own that the
	// package's clipboard does not go through.
	bw, err := openWayland(Options{Title: "avrid paste", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	defer bw.close()
	b := &Window{b: bw}
	// a2 is the program's second window, which copies, then closes.
	a2, err := Open("avrid copy too", 64, 48)
	if err != nil {
		t.Fatal(err)
	}
	defer a2.Close()
	wa := a.b.(*wlWindow)
	wa.mu.Lock()
	vpm := wa.globals["zwlr_virtual_pointer_manager_v1"]
	wa.mu.Unlock()
	if vpm.name == 0 {
		t.Skip("the compositor has no virtual pointer")
	}
	wa.mu.Lock()
	pm, ptr := wa.newID(), wa.newID()
	wa.send(wa.registry, 0, -1, vpm.name, "zwlr_virtual_pointer_manager_v1", uint32(1), pm)
	wa.send(pm, 0, -1, wa.seat, ptr)
	wa.mu.Unlock()
	// tiles are the windows open, left to right as the compositor tiles
	// them.
	tiles := []*Window{a, b, a2}
	// settle has the windows take what the compositor sent them, and
	// reports whether the pointer moved in to.
	settle := func(to *Window) bool {
		moved := false
		for _, w := range tiles {
			if err := w.b.(*wlWindow).roundtrip(); err != nil {
				t.Fatal(err)
			}
			for _, e := range w.Poll(0) {
				moved = moved || w == to && e.Kind == MouseMove
			}
		}
		return moved
	}
	// Shown, the windows are mapped, and tiled side by side in the order
	// they map; shown again at the sizes tiling gives them, they take the
	// pointer anywhere in their tiles.
	show := func() {
		for _, w := range tiles {
			ww, wh := w.Size()
			if err := w.Show(image.NewRGBA(image.Rect(0, 0, ww, wh)), image.Point{}); err != nil {
				t.Fatal(err)
			}
			settle(nil)
		}
		for range 3 {
			settle(nil)
		}
	}
	for _, w := range tiles {
		deadline := time.Now().Add(5 * time.Second)
		for exposed := false; !exposed; {
			if time.Now().After(deadline) {
				t.Fatal("a window was never shown")
			}
			for _, e := range w.Poll(100 * time.Millisecond) {
				exposed = exposed || e.Kind == Expose
			}
		}
	}
	show()
	show()
	// into moves the pointer 40 px into w's tile, which is in what it
	// shows of any size: the output is 1024×768, in an extent of
	// 4096×4096. The pointer goes by another tile, for it to come in to
	// w. The pointer moving in moves the keyboard's focus, which brings
	// the selection.
	into := func(w *Window) {
		i := slices.Index(tiles, w)
		at := func(i int) uint32 { return uint32((i*1024/len(tiles) + 40) * 4) }
		for _, x := range []uint32{at((i + 1) % len(tiles)), at(i)} {
			wa.send(ptr, 1, -1, uint32(0), x, uint32((25+40)*4096/768), uint32(4096), uint32(4096))
			wa.send(ptr, 4, -1)
		}
		for deadline := time.Now().Add(2 * time.Second); !settle(w); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the pointer never moved in")
			}
		}
		settle(nil)
	}
	checkClipboard(t, sysClip{}, bw, func(c clipper) {
		if c == (sysClip{}) {
			into(a)
		} else {
			into(b)
		}
	})
	// The program copies in a2, which closes: a takes the clipboard over
	// as the keyboard comes to it.
	into(a2)
	handed := clipData{Text: "handed over"}
	if err := setSysClipboard(handed); err != nil {
		t.Fatal(err)
	}
	settle(nil)
	if got, held := a2.b.(*wlWindow).held(); !held || !got.same(handed) {
		t.Fatalf("the window acted in last holds %q, %v", got, held)
	}
	a2.Close()
	tiles = tiles[:2]
	settle(nil)
	if got, err := sysClipboard(); err != nil || !got.same(handed) {
		t.Errorf("the program pastes %q, %v", got, err)
	}
	into(a)
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if got, held := wa.held(); held && got.same(handed) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a never took the clipboard over")
		}
	}
	into(b)
	if got, err := bw.clipboard(); err != nil || !got.same(handed) {
		t.Errorf("another program pastes %q, %v", got, err)
	}
}

// TestWaylandClipboardProtocol checks the requests the window makes to
// paste the selection and to set it, and its answers to the compositor
// asking for what it set, against a fake compositor on a socketpair.
func TestWaylandClipboardProtocol(t *testing.T) {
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
	w := &wlWindow{conn: c.(*net.UnixConn), events: make(chan Event, 16), surface: 3, dataManager: 8, input: 77}
	w.dnd.device, w.dnd.version = 9, 3
	const offer = 0xff000001
	str := func(s string) []byte {
		b := le.AppendUint32(nil, uint32(len(s)+1))
		b = append(append(b, s...), 0)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	ev := func(obj uint32, op uint16, a []byte, fds ...int) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.event(obj, op, a, fds, nil)
	}
	// The compositor answers each receive with the data of its type.
	var mu sync.Mutex
	var requests []string
	served := make(chan struct{})
	// The compositor stops reading before its socket closes, lest it read
	// from a socket of another test that then has the descriptor.
	defer func() {
		c.Close()
		<-served
	}()
	go func() {
		defer close(served)
		buf, oob := make([]byte, 4096), make([]byte, unix.CmsgSpace(4))
		for {
			n, oobn, _, _, err := unix.Recvmsg(fds[1], buf, oob, 0)
			if err != nil || n == 0 {
				return
			}
			for b := buf[:n]; len(b) >= 8; {
				size := int(le.Uint32(b[4:]) >> 16)
				obj, op := le.Uint32(b), le.Uint32(b[4:])&0xffff
				req := fmt.Sprintf("%d/%d", obj, op)
				if obj == 9 && op == 1 {
					req += fmt.Sprintf(" %d %d", le.Uint32(b[8:]), le.Uint32(b[12:]))
				} else if size > 12 && le.Uint32(b[8:]) > 0 && int(le.Uint32(b[8:])) <= size-12 {
					req += " " + strings.TrimRight(string(b[12:12+le.Uint32(b[8:])]), "\x00")
				}
				if obj == offer && op == 1 && oobn > 0 {
					msgs, _ := unix.ParseSocketControlMessage(oob[:oobn])
					pipe, _ := unix.ParseUnixRights(&msgs[0])
					unix.Write(pipe[0], []byte("pasted "+req[len("4278190081/1 "):]))
					unix.Close(pipe[0])
				}
				mu.Lock()
				requests = append(requests, req)
				mu.Unlock()
				b = b[size:]
			}
		}
	}()
	took := func() []string {
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		r := requests
		requests = nil
		return r
	}

	if got, err := w.clipboard(); err != nil || !got.same(clipData{}) {
		t.Errorf("with no selection: %q %v", got, err)
	}
	ev(9, 0, le.AppendUint32(nil, offer))
	ev(offer, 0, str("text/html"))
	ev(offer, 0, str("text/plain"))
	ev(offer, 0, str("UTF8_STRING"))
	ev(9, 5, le.AppendUint32(nil, offer))
	want := clipData{Text: "pasted UTF8_STRING", HTML: "pasted text/html"}
	if got, err := w.clipboard(); err != nil || !got.same(want) {
		t.Errorf("pasted %q %v, want %q", got, err, want)
	}
	if got, want := took(), []string{"4278190081/1 UTF8_STRING", "4278190081/1 text/html"}; !slices.Equal(got, want) {
		t.Errorf("receives %q, want %q", got, want)
	}

	set := clipData{Text: "copied", HTML: "<b>copied</b>"}
	if err := w.setClipboard(set); err != nil {
		t.Fatal(err)
	}
	src := w.clip.source
	s := fmt.Sprint(src)
	if got, want := took(), []string{"8/0", s + "/0 text/plain;charset=utf-8", s + "/0 UTF8_STRING", s + "/0 text/plain", s + "/0 TEXT", s + "/0 STRING", s + "/0 text/html", s + "/0 " + wlOwn, "9/1 " + s + " 77"}; !slices.Equal(got, want) {
		t.Errorf("setting: %q, want %q", got, want)
	}
	if got, err := w.clipboard(); err != nil || !got.same(set) {
		t.Errorf("the window holding the selection pastes %q %v", got, err)
	}
	for _, c := range []struct{ typ, data string }{{"text/html", set.HTML}, {"UTF8_STRING", set.Text}} {
		r, wr, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		wfd, err := unix.Dup(int(wr.Fd()))
		wr.Close()
		if err != nil {
			t.Fatal(err)
		}
		ev(src, 1, str(c.typ), wfd)
		r.SetReadDeadline(time.Now().Add(2 * time.Second))
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(got) != c.data {
			t.Errorf("sent %q as %s (%v), want %q", got, c.typ, err, c.data)
		}
	}
	// Another client took the selection: the window lets the source go
	// and pastes what the compositor offers.
	ev(src, 2, nil)
	if got, want := took(), []string{s + "/1"}; !slices.Equal(got, want) {
		t.Errorf("cancelled: %q, want %q", got, want)
	}
	if got, err := w.clipboard(); err != nil || got.Text != "pasted UTF8_STRING" {
		t.Errorf("after the cancel: %q %v", got, err)
	}
}

// TestWaylandIcon checks the requests that give a toplevel an icon, none
// without the compositor's xdg_toplevel_icon_manager_v1, and the
// premultiplied pixels of its buffers.
func TestWaylandIcon(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[1])
	if err := unix.SetsockoptTimeval(fds[1], unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 5}); err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fds[0]), "wayland")
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b := &wlWindow{conn: c.(*net.UnixConn), shm: 2, surface: 4, toplevel: 5}
	b.ids.Store(10)
	img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := range 40 {
		for x := range 20 {
			copy(img.Pix[img.PixOffset(x, y):], []byte{200, 100, 50, 128})
		}
	}
	if err := b.setIcon(img); err != nil {
		t.Fatal(err)
	}
	b.icons = 3
	if err := b.setIcon(img); err != nil {
		t.Fatal(err)
	}
	if err := b.setIcon(nil); err != nil {
		t.Fatal(err)
	}

	size := 0
	for _, s := range iconSizes {
		size += 4 * s * s
	}
	want := []string{fmt.Sprintf("2/0 11 %d", size), "3/1 12"}
	off := 0
	for i, s := range iconSizes {
		id := 13 + i
		want = append(want, fmt.Sprintf("11/0 %d %d %d %d %d 0", id, off, s, s, 4*s), fmt.Sprintf("12/2 %d 1", id))
		off += 4 * s * s
	}
	want = append(want, "11/1", "3/2 5 12", "12/0")
	for i := range iconSizes {
		want = append(want, fmt.Sprintf("%d/0", 13+i))
	}
	want = append(want, "4/6", "3/2 5 0", "4/6")
	var got []string
	var buf []byte
	pool := -1
	for len(got) < len(want) {
		p, oob := make([]byte, 4096), make([]byte, unix.CmsgSpace(4))
		n, oobn, _, _, err := unix.Recvmsg(fds[1], p, oob, 0)
		if err != nil {
			t.Fatalf("after %q: %v", got, err)
		}
		if oobn > 0 {
			msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
			if err != nil {
				t.Fatal(err)
			}
			rights, err := unix.ParseUnixRights(&msgs[0])
			if err != nil {
				t.Fatal(err)
			}
			pool = rights[0]
			defer unix.Close(pool)
		}
		for buf = append(buf, p[:n]...); len(buf) >= 8 && len(buf) >= int(le.Uint32(buf[4:])>>16); {
			m := int(le.Uint32(buf[4:]) >> 16)
			s := fmt.Sprintf("%d/%d", le.Uint32(buf), le.Uint32(buf[4:])&0xffff)
			for a := buf[8:m]; len(a) >= 4; a = a[4:] {
				s += fmt.Sprintf(" %d", le.Uint32(a))
			}
			got, buf = append(got, s), buf[m:]
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("requests:\n%q\nwant\n%q", got, want)
	}
	if pool < 0 {
		t.Fatal("no pool's memory was sent")
	}
	data, err := unix.Mmap(pool, 0, size, unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Munmap(data)
	off = 0
	for _, s := range iconSizes {
		row := data[off+4*s*(s/2):]
		if left, right := [4]byte(row[4:]), [4]byte(row[4*(s-2):]); left != [4]byte{25, 50, 100, 128} || right != [4]byte{} {
			t.Errorf("%d px: pixels %v and %v", s, left, right)
		}
		off += 4 * s * s
	}
}

// TestWaylandDragOut drags data out of the window with a data source,
// against a fake compositor: the source offers what Chrome's provider
// does, writes each type asked of it, and the drag ends with the effect
// of the action the compositor picked.
func TestWaylandDragOut(t *testing.T) {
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
	w := &wlWindow{conn: c.(*net.UnixConn), events: make(chan Event, 16), surface: 3, dataManager: 8, press: 77}
	w.dnd.device, w.dnd.version = 9, 3
	w.ids.Store(0xff000000)
	o := offerOf(DragData{Items: []DragItem{{Type: "text/plain", Data: "hi"}, {Type: "text/uri-list", Data: "https://a.test/"}, {Type: "text/html", Data: "<b>hi</b>"}}})
	if err := w.dragOut(o, opCopy|opMove); err != nil {
		t.Fatal(err)
	}
	if err := w.dragOut(o, opCopy); err == nil {
		t.Error("a second drag out started")
	}
	src := w.out.source
	ev := func(op uint16, a []byte, fds []int) []Event {
		w.mu.Lock()
		defer w.mu.Unlock()
		out, _ := w.outEvent(op, a, fds, nil)
		return out
	}
	str := func(s string) []byte {
		b := le.AppendUint32(nil, uint32(len(s)+1))
		b = append(append(b, s...), 0)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	got := map[string]string{}
	for _, mime := range []string{"text/x-moz-url", "text/html", "text/plain;charset=utf-8"} {
		var p [2]int
		if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
			t.Fatal(err)
		}
		ev(1, str(mime), []int{p[1]})
		r := os.NewFile(uintptr(p[0]), "read")
		b, _ := io.ReadAll(r)
		r.Close()
		got[mime] = string(b)
	}
	if want := map[string]string{"text/x-moz-url": "https://a.test/", "text/html": "<b>hi</b>", "text/plain;charset=utf-8": "hi"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	ev(5, le.AppendUint32(nil, wlActionMove), nil)
	ev(3, nil, nil)
	if out := ev(4, nil, nil); !reflect.DeepEqual(out, []Event{{Kind: DragEnd, Effect: "move"}}) {
		t.Errorf("finished with %+v, want a move", out)
	}
	if w.out.source != 0 {
		t.Error("the drag is still out")
	}
	// create_data_source, its offers and actions, start_drag with the
	// press's serial, and the source destroyed at the end.
	time.Sleep(50 * time.Millisecond)
	buf := make([]byte, 4096)
	n, err := unix.Read(fds[1], buf)
	if err != nil {
		t.Fatal(err)
	}
	var reqs []string
	for b := buf[:n]; len(b) >= 8; b = b[le.Uint32(b[4:])>>16:] {
		r := fmt.Sprintf("%d/%d", le.Uint32(b), le.Uint32(b[4:])&0xffff)
		switch {
		case le.Uint32(b) == src && le.Uint32(b[4:])&0xffff == 0:
			r += " " + string(b[12:12+le.Uint32(b[8:])-1])
		case le.Uint32(b) == 9:
			r += fmt.Sprintf(" %d %d %d %d", le.Uint32(b[8:]), le.Uint32(b[12:]), le.Uint32(b[16:]), le.Uint32(b[20:]))
		}
		reqs = append(reqs, r)
	}
	s := fmt.Sprint(src)
	want := []string{"8/0", s + "/0 text/x-moz-url", s + "/0 text/html", s + "/0 text/plain;charset=utf-8", s + "/0 text/plain", s + "/2",
		"9/0 " + s + " 3 0 77", s + "/1"}
	if !slices.Equal(reqs, want) {
		t.Errorf("requests %q, want %q", reqs, want)
	}
}

// TestWaylandExport has the window's toplevel exported with xdg_foreign
// for a dialog of the desktop portal's, against a fake compositor: the
// portal's parent is the handle the compositor gives, asked for once.
func TestWaylandExport(t *testing.T) {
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
	w := &wlWindow{conn: c.(*net.UnixConn), events: make(chan Event, 16), surface: 3, exporter: 10, callbacks: map[uint32]chan struct{}{}}
	w.ids.Store(0xff000000)
	str := func(s string) []byte {
		b := le.AppendUint32(nil, uint32(len(s)+1))
		b = append(append(b, s...), 0)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	// The compositor answers export_toplevel with the handle, and the
	// sync after it.
	var reqs []string
	served := make(chan struct{})
	go func() {
		defer close(served)
		buf := make([]byte, 512)
		var export uint32
		for {
			n, err := unix.Read(fds[1], buf)
			if err != nil || n == 0 {
				return
			}
			for b := buf[:n]; len(b) >= 8; b = b[le.Uint32(b[4:])>>16:] {
				obj, op := le.Uint32(b), le.Uint32(b[4:])&0xffff
				reqs = append(reqs, fmt.Sprintf("%d/%d %d", obj, op, le.Uint32(b[8:])))
				w.mu.Lock()
				switch {
				case obj == 10 && op == 1:
					export = le.Uint32(b[8:])
				case obj == 1 && op == 0:
					w.event(export, 0, str("h-42"), nil, nil)
					w.event(le.Uint32(b[8:]), 0, le.AppendUint32(nil, 0), nil, nil)
					w.mu.Unlock()
					return
				}
				w.mu.Unlock()
			}
		}
	}()
	if got := w.dialogOwner(); got != "wayland:h-42" {
		t.Errorf("dialogOwner %q, want wayland:h-42", got)
	}
	<-served
	if got := w.dialogOwner(); got != "wayland:h-42" {
		t.Errorf("dialogOwner again %q", got)
	}
	if len(reqs) != 2 || !strings.HasPrefix(reqs[0], "10/1 ") || !strings.HasPrefix(reqs[1], "1/0 ") {
		t.Errorf("requests %q, want export_toplevel and a sync", reqs)
	}
	if (&wlWindow{}).dialogOwner() != "" {
		t.Error("a handle with no exporter")
	}
}
