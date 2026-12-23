//go:build linux

package host

import (
	"fmt"
	"image"
	"io"
	"net"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestParseDisplay(t *testing.T) {
	for _, c := range []struct{ in, host, num string }{
		{":0", "", "0"}, {":1.0", "", "1"}, {"unix:2", "unix", "2"}, {"example.com:10.1", "example.com", "10"},
	} {
		host, num, err := parseDisplay(c.in)
		if err != nil || host != c.host || num != c.num {
			t.Errorf("%q: %q %q %v", c.in, host, num, err)
		}
	}
	for _, bad := range []string{"", "0", ":x"} {
		if _, _, err := parseDisplay(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestKeyLookup(t *testing.T) {
	// Keycodes 38 (a), 79 (keypad 7), 23 (Tab), 10 (1 and !), and 65
	// (space), as a US layout maps them.
	k := keymap{min: 8, max: 80, per: 2, syms: make([]uint32, 2*73)}
	set := func(code int, s0, s1 uint32) { k.syms[2*(code-8)], k.syms[2*(code-8)+1] = s0, s1 }
	set(38, 'a', 'A')
	set(79, 0xff95, 0xffb7)
	set(23, 0xff09, 0xfe20)
	set(10, '1', '!')
	set(65, ' ', 0)
	for _, c := range []struct {
		code      uint8
		state     uint16
		key, dcod string
	}{
		{38, 0, "a", "KeyA"}, {38, 1, "A", "KeyA"}, {38, 2, "A", "KeyA"}, {38, 3, "a", "KeyA"}, {38, 4, "a", "KeyA"},
		{79, 0, "Home", "Numpad7"}, {79, 16, "7", "Numpad7"}, {79, 17, "Home", "Numpad7"},
		{23, 0, "Tab", "Tab"}, {23, 1, "Tab", "Tab"},
		{10, 0, "1", "Digit1"}, {10, 1, "!", "Digit1"}, {10, 2, "1", "Digit1"},
		{65, 1, " ", "Space"},
	} {
		key, code := k.lookup(c.code, c.state)
		if key != c.key || code != c.dcod {
			t.Errorf("keycode %d state %#x: %q %q, want %q %q", c.code, c.state, key, code, c.key, c.dcod)
		}
	}
	if got := keysymKey(0xffc9); got != "F12" {
		t.Errorf("F12 is %q", got)
	}
	if got := keysymKey(0x010020ac); got != "€" {
		t.Errorf("euro sign is %q", got)
	}
}

// TestShow opens a window on the X server and reads back what Show drew.
// It runs with AVRID_X11_TEST set, not to open windows on every test run.
func TestShow(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	w, err := openX11(Options{Title: "avrid window test", Width: 64, Height: 48})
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
	if err := w.show(img, image.Pt(0, 20)); err != nil {
		t.Fatal(err)
	}
	geom := make([]byte, 8)
	le.PutUint16(geom[4:], 64)
	le.PutUint16(geom[6:], 48)
	rep, err := w.call(request(73, 2, u32s(w.win), geom, u32s(0xffffffff)))
	if err != nil {
		t.Fatal(err)
	}
	px := rep[32:]
	for _, p := range [][2]int{{0, 0}, {63, 0}, {10, 47}, {33, 21}} {
		got := le.Uint32(px[4*(p[1]*64+p[0]):]) & 0xffffff
		want := uint32(4*p[0])<<16 | uint32(uint8(3*(p[1]+20)))<<8 | 99
		if got != want {
			t.Errorf("pixel %v: %06x, want %06x", p, got, want)
		}
	}
}

// TestX11Mapping has the server unmap the window, as window managers do
// to the windows they minimize, and map it again.
func TestX11Mapping(t *testing.T) {
	c, s := net.Pipe()
	w := &x11Window{conn: c, events: make(chan Event, 4), replies: make(chan []byte, 1)}
	go w.read()
	for _, code := range []byte{18, 19} {
		if _, err := s.Write(append([]byte{code}, make([]byte, 31)...)); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	var got []Kind
	for e := range w.events {
		got = append(got, e.Kind)
	}
	if want := []Kind{Hidden, Visible}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// TestXdndDrop drags a file over the window and drops it, as a file
// manager does through XDND, from a connection of its own.
func TestXdndDrop(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	w, err := openX11(Options{Title: "avrid drop test", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	host, num, err := parseDisplay(os.Getenv("DISPLAY"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("unix", "/tmp/.X11-unix/X"+num)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	src := &x11Window{conn: c}
	if err := src.setup(host, num); err != nil {
		t.Fatal(err)
	}
	d := &w.dnd
	sw := src.newID()
	geom := make([]byte, 12)
	le.PutUint16(geom[4:], 1)
	le.PutUint16(geom[6:], 1)
	le.PutUint16(geom[10:], 1)
	msg := func(typ uint32, data ...uint32) []byte {
		ev := make([]byte, 32)
		ev[0], ev[1] = 33, 32
		le.PutUint32(ev[4:], w.win)
		le.PutUint32(ev[8:], typ)
		copy(ev[12:], u32s(data...))
		return request(25, 0, u32s(w.win, 0), ev)
	}
	if err := src.send(request(1, 0, u32s(sw, w.root), geom, u32s(0, 0)), request(22, 0, u32s(sw, d.selection, 0)),
		msg(d.enter, sw, xdndVersion<<24, d.types["text/uri-list"], d.types["text/html"], d.types["UTF8_STRING"]), msg(d.position, sw, 0, 10<<16|20, 0, d.actionCopy)); err != nil {
		t.Fatal(err)
	}
	// The source answers the window's request for what it drags, and
	// drops it once the window says it takes it.
	var status, finished []byte
	go func() {
		pkt := make([]byte, 32)
		for {
			if _, err := io.ReadFull(c, pkt); err != nil {
				return
			}
			switch pkt[0] & 0x7f {
			case 30:
				req, target, prop := le.Uint32(pkt[12:]), le.Uint32(pkt[20:]), le.Uint32(pkt[24:])
				data := map[uint32][]byte{
					d.types["text/uri-list"]: []byte("# dropped\r\nfile:///tmp/a%20b.txt\r\nhttp://Example.com\r\nfile://localhost/etc/hostname\r\n"),
					d.types["text/html"]:     []byte("<b>hi</b>"),
					d.types["UTF8_STRING"]:   []byte("file:///tmp/a%20b.txt"),
				}[target]
				notify := make([]byte, 32)
				notify[0] = 31
				copy(notify[4:], u32s(le.Uint32(pkt[4:]), req, le.Uint32(pkt[16:]), target, prop))
				src.send(request(18, 0, u32s(req, prop, target, 8, uint32(len(data))), data), request(25, 0, u32s(req, 0), notify))
			case 33:
				switch typ := le.Uint32(pkt[8:]); typ {
				case d.status:
					status = append([]byte(nil), pkt...)
					src.send(msg(d.drop, sw, 0, 0))
				case d.finished:
					finished = append([]byte(nil), pkt...)
					return
				}
			}
		}
	}()
	var got []Event
	deadline := time.Now().Add(5 * time.Second)
	for len(got) < 2 && time.Now().Before(deadline) {
		for _, e := range w.poll(100*time.Millisecond, nil) {
			if e.Kind == DragOver || e.Kind == Drop {
				got = append(got, e)
			}
		}
	}
	paths := []string{"/tmp/a b.txt", "/etc/hostname"}
	items := []DragItem{{Type: "text/uri-list", Data: "http://example.com/"}, {Type: "text/html", Data: "<b>hi</b>"}}
	want := []Event{{Kind: DragOver, X: 10, Y: 20, Items: items, Paths: paths}, {Kind: Drop, X: 10, Y: 20, Items: items, Paths: paths}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events %+v, want %+v", got, want)
	}
	time.Sleep(200 * time.Millisecond)
	if status == nil || le.Uint32(status[16:])&1 == 0 || le.Uint32(status[28:]) != d.actionCopy {
		t.Errorf("status %v: not taking the drop", status)
	}
	if finished == nil || le.Uint32(finished[16:])&1 == 0 {
		t.Errorf("finished %v: not accepted", finished)
	}
}

// TestX11Fullscreen checks the window covering the screen itself with no
// window manager, then asking one for _NET_WM_STATE_FULLSCREEN and
// reporting it taken out of fullscreen, against a raw connection that
// plays the window manager.
func TestX11Fullscreen(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	w, err := openX11(Options{Title: "avrid fullscreen test", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	next := func(kinds ...Kind) []Event {
		t.Helper()
		var got []Event
		deadline := time.Now().Add(5 * time.Second)
		for len(got) < len(kinds) && time.Now().Before(deadline) {
			for _, e := range w.poll(100*time.Millisecond, nil) {
				if slices.Contains(kinds, e.Kind) {
					got = append(got, e)
				}
			}
		}
		return got
	}
	root, err := w.call(request(14, 0, u32s(w.root)))
	if err != nil {
		t.Fatal(err)
	}
	sw, sh := int(le.Uint16(root[16:])), int(le.Uint16(root[18:]))
	if err := w.setFullscreen(true); err != nil {
		t.Fatal(err)
	}
	if got, want := next(Resize), []Event{{Kind: Resize, Width: sw, Height: sh}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("no window manager, fullscreen: %+v, want %+v", got, want)
	}
	if err := w.setFullscreen(false); err != nil {
		t.Fatal(err)
	}
	if got, want := next(Resize), []Event{{Kind: Resize, Width: 64, Height: 48}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("no window manager, windowed: %+v, want %+v", got, want)
	}

	host, num, err := parseDisplay(os.Getenv("DISPLAY"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("unix", "/tmp/.X11-unix/X"+num)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	wm := &x11Window{conn: c}
	if err := wm.setup(host, num); err != nil {
		t.Fatal(err)
	}
	state := w.netState.Load()
	fullscreen := func(on bool, width, height uint32) error {
		var data []byte
		if on {
			data = u32s(w.netFull)
		}
		return wm.send(request(18, 0, u32s(w.win, state, 4, 32, uint32(len(data)/4)), data),
			request(12, 0, u32s(w.win, 4|8), u32s(width, height)))
	}
	if err := wm.send(request(2, 0, u32s(w.root, 1<<11, 1<<20)),
		request(18, 0, u32s(w.root, w.netSupported, 4, 32, 1), u32s(w.netFull))); err != nil {
		t.Fatal(err)
	}
	defer wm.send(request(19, 0, u32s(w.root, w.netSupported)))
	asked := make(chan [2]uint32, 4)
	go func() {
		pkt := make([]byte, 32)
		for {
			if _, err := io.ReadFull(c, pkt); err != nil {
				return
			}
			if pkt[0]&0x7f == 33 && le.Uint32(pkt[4:]) == w.win && le.Uint32(pkt[8:]) == state {
				asked <- [2]uint32{le.Uint32(pkt[12:]), le.Uint32(pkt[16:])}
			}
		}
	}()
	if err := w.setFullscreen(true); err != nil {
		t.Fatal(err)
	}
	select {
	case a := <-asked:
		if a != [2]uint32{1, w.netFull} {
			t.Fatalf("asked the window manager for %v, want add fullscreen", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the window manager was not asked")
	}
	if err := fullscreen(true, 300, 200); err != nil {
		t.Fatal(err)
	}
	if got, want := next(Resize), []Event{{Kind: Resize, Width: 300, Height: 200}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("fullscreen: %+v, want %+v", got, want)
	}
	for deadline := time.Now().Add(2 * time.Second); ; {
		w.fs.mu.Lock()
		shown := w.fs.shown
		w.fs.mu.Unlock()
		if shown {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the window manager's state was not read")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := fullscreen(false, 64, 48); err != nil {
		t.Fatal(err)
	}
	got := next(Windowed, Resize)
	slices.SortFunc(got, func(a, b Event) int { return int(a.Kind) - int(b.Kind) })
	if want := []Event{{Kind: Resize, Width: 64, Height: 48}, {Kind: Windowed}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("taken out of fullscreen: %+v, want %+v", got, want)
	}
	if err := w.setFullscreen(false); err != nil {
		t.Fatal(err)
	}
	select {
	case a := <-asked:
		t.Errorf("asked the window manager for %v once out of fullscreen", a)
	case <-time.After(200 * time.Millisecond):
	}
}

// TestX11Wake checks that Wake ends a Poll that waits for events.
func TestX11Wake(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	w, err := openX11(Options{Title: "avrid window test", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	checkWake(t, w)
}

// TestX11Shared checks that a Poll of one window ends for another's
// events and Wake.
func TestX11Shared(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	t.Setenv("AVRID_WINDOW", "x11")
	a, err := Open("avrid shared a", 64, 48)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open("avrid shared b", 64, 48)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	size := 48
	checkShared(t, a, b, Resize, func() {
		size += 10
		b.SetSize(size, size)
	})
}

// TestX11Minimize minimizes a window under a window manager, which
// AVRID_X11_WM says runs, and checks that it is hidden.
func TestX11Minimize(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" || os.Getenv("AVRID_X11_WM") == "" {
		t.Skip("set AVRID_X11_TEST and AVRID_X11_WM to open a window under a window manager")
	}
	t.Setenv("AVRID_WINDOW", "x11")
	w, err := Open("avrid minimize test", 64, 48)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		w.Poll(50 * time.Millisecond)
	}
	if err := w.Minimize(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		for _, e := range w.Poll(100 * time.Millisecond) {
			if e.Kind == Hidden {
				return
			}
		}
	}
	t.Error("the minimized window was not hidden")
}

// TestX11Geometry sizes, bounds and moves a window, with no window
// manager or under one, and checks what the window says of it.
func TestX11Geometry(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	b, err := openX11(Options{Title: "avrid geometry test", Width: 200, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	w := &Window{b: b}
	waitFor := func(what string, ok func(Event) bool) {
		t.Helper()
		var seen []Event
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			for _, e := range w.Poll(100 * time.Millisecond) {
				if ok(e) {
					return
				}
				if e.Kind == Resize || e.Kind == Move {
					seen = append(seen, e)
				}
			}
		}
		t.Fatalf("no %s; saw %+v", what, seen)
	}
	resized := func(width, height int) {
		t.Helper()
		waitFor(fmt.Sprintf("Resize to %d×%d", width, height), func(e Event) bool {
			return e.Kind == Resize && e.Width == width && e.Height == height
		})
	}
	moved := func(x, y int) {
		t.Helper()
		waitFor(fmt.Sprintf("Move to (%d, %d)", x, y), func(e Event) bool {
			return e.Kind == Move && e.X == float64(x) && e.Y == float64(y)
		})
		if gx, gy, err := w.Position(); gx != x || gy != y || err != nil {
			t.Errorf("Position: %d, %d, %v, want %d, %d", gx, gy, err, x, y)
		}
	}
	hints := func() []uint32 {
		t.Helper()
		v, err := b.atoms32(b.win, 40, 41)
		if err != nil || len(v) < 9 {
			t.Fatalf("WM_NORMAL_HINTS: %v, %v", v, err)
		}
		return v
	}

	if err := w.SetSize(300, 220); err != nil {
		t.Fatal(err)
	}
	resized(300, 220)
	if err := w.SetMinSize(250, 200); err != nil {
		t.Fatal(err)
	}
	if v := hints(); v[0] != 16 || v[5] != 250 || v[6] != 200 {
		t.Errorf("WM_NORMAL_HINTS with a minimum size: %v", v)
	}
	if err := w.SetSize(100, 100); err != nil {
		t.Fatal(err)
	}
	resized(250, 200)
	if err := w.SetMaxSize(400, 0); err != nil {
		t.Fatal(err)
	}
	if v := hints(); v[0] != 48 || v[7] != 400 || v[8] != 1<<15-1 {
		t.Errorf("WM_NORMAL_HINTS with a maximum width: %v", v)
	}
	if err := w.SetSize(500, 300); err != nil {
		t.Fatal(err)
	}
	resized(400, 300)

	if err := w.SetPosition(40, 50); err != nil {
		t.Fatal(err)
	}
	moved(40, 50)
	root, err := b.call(request(14, 0, u32s(b.root)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := b.frame()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the window manager's frame: %v", f)
	if err := w.Center(); err != nil {
		t.Fatal(err)
	}
	moved((int(le.Uint16(root[16:]))-400-f[0]-f[1])/2, (int(le.Uint16(root[18:]))-300-f[2]-f[3])/2)
}

// TestX11Clipboard copies and pastes between the program and another,
// through the X server's CLIPBOARD selection, a text too big for one
// request too.
func TestX11Clipboard(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	t.Setenv("AVRID_WINDOW", "x11")
	// b is another program's clipboard: a helper window on a connection
	// of its own.
	b, err := openX11Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	checkClipboard(t, sysClip{}, b, nil)
}

// bareHelper is a helper window that answers no requests for the
// clipboard: the test does, as another program.
func bareHelper(t *testing.T) *x11Window {
	m, err := dialX11()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.close() })
	m.win = m.newID()
	geom := make([]byte, 12)
	le.PutUint16(geom[4:], 1)
	le.PutUint16(geom[6:], 1)
	le.PutUint16(geom[10:], 2)
	if err := m.send(request(1, 0, u32s(m.win, m.root), geom, u32s(0, 1<<11, evProperty))); err != nil {
		t.Fatal(err)
	}
	if err := m.initClip(); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestX11KeepClipboard checks that the helper hands the clipboard to a
// clipboard manager, which takes it as a program pasting does, and that
// it is told at once when none runs.
func TestX11KeepClipboard(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	t.Setenv("AVRID_WINDOW", "x11")
	kept := clipData{Text: "kept", HTML: "<i>kept</i>"}
	if err := setSysClipboard(kept); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	keepClipboard()
	if d := time.Since(start); d > clipWait/2 {
		t.Errorf("with no manager, keeping the clipboard took %v", d)
	}
	m := bareHelper(t)
	if err := m.send(request(22, 0, u32s(m.win, m.clip.manager, 0))); err != nil {
		t.Fatal(err)
	}
	if rep, err := m.call(request(23, 0, u32s(m.clip.manager))); err != nil || le.Uint32(rep[8:]) != m.win {
		t.Fatalf("the manager does not hold its selection (%v)", err)
	}
	saved := make(chan clipData, 1)
	go func() {
		for ev := range m.clip.asked {
			if ev[0]&0x7f != 30 || le.Uint32(ev[16:]) != m.clip.manager || le.Uint32(ev[20:]) != m.clip.saveTargets {
				continue
			}
			clip, err := m.clipboard()
			if err != nil {
				t.Error(err)
			}
			saved <- clip
			reply := make([]byte, 32)
			reply[0] = 31
			copy(reply[4:], ev[4:8])
			copy(reply[8:], ev[12:28])
			m.send(request(25, 0, u32s(le.Uint32(ev[12:]), 0), reply))
		}
	}()
	start = time.Now()
	keepClipboard()
	if d := time.Since(start); d > clipWait/2 {
		t.Errorf("keeping the clipboard took %v", d)
	}
	select {
	case got := <-saved:
		if !got.same(kept) {
			t.Errorf("the manager took %q, want %q", got, kept)
		}
	default:
		t.Error("the manager was never asked")
	}
}

// TestX11ClipboardMultiple asks the helper for its clipboard as several
// targets at once, one it cannot give.
func TestX11ClipboardMultiple(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	t.Setenv("AVRID_WINDOW", "x11")
	if err := setSysClipboard(clipData{Text: "several", HTML: "<b>several</b>"}); err != nil {
		t.Fatal(err)
	}
	m := bareHelper(t)
	c := &m.clip
	atom := func(name string) uint32 {
		a, err := m.atom(name)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	list, p1, p2, p3, bogus := atom("AVRID_LIST"), atom("AVRID_P1"), atom("AVRID_P2"), atom("AVRID_P3"), atom("AVRID_BOGUS")
	m.send(changeProperty(m.win, list, c.atomPair, 32, u32s(c.utf8, p1, c.html, p2, bogus, p3)))
	if err := m.send(request(24, 0, u32s(m.win, c.clipboard, c.multiple, list, 0))); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(clipWait)
	for done := false; !done; {
		select {
		case ev := <-c.got:
			done = ev[0]&0x7f == 31 && le.Uint32(ev[16:]) == c.multiple
			if done && le.Uint32(ev[20:]) != list {
				t.Fatal("the request was refused")
			}
		case <-timeout:
			t.Fatal("no answer")
		}
	}
	prop := func(p uint32) []byte {
		rep, err := m.call(request(20, 0, u32s(m.win, p, 0, 0, 1<<16)))
		if err != nil {
			t.Fatal(err)
		}
		n := int(le.Uint32(rep[16:])) * int(rep[1]) / 8
		return rep[32 : 32+n]
	}
	if got, want := prop(list), u32s(c.utf8, p1, c.html, p2, bogus, 0); !slices.Equal(got, want) {
		t.Errorf("the pairs are %v, want %v", got, want)
	}
	if got := string(prop(p1)); got != "several" {
		t.Errorf("the text is %q", got)
	}
	if got := string(prop(p2)); got != "<b>several</b>" {
		t.Errorf("the HTML is %q", got)
	}
}

func TestLatin1(t *testing.T) {
	if got := latin1([]byte("caf\xe9 \xa9")); got != "café ©" {
		t.Errorf("%q", got)
	}
}

// halfRed is a size×size image, its left half opaque red and its right
// half transparent.
func halfRed(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size / 2 {
			copy(img.Pix[img.PixOffset(x, y):], []byte{255, 0, 0, 255})
		}
	}
	return img
}

// TestNetWMIcon checks _NET_WM_ICON's sizes, which stop at the first that
// does not fit, and its pixels.
func TestNetWMIcon(t *testing.T) {
	b := netWMIcon(halfRed(40), 4*(2+16*16+2+32*32+2+48*48))
	var sizes []int
	for len(b) >= 8 {
		w, h := int(le.Uint32(b)), int(le.Uint32(b[4:]))
		if w != h || len(b) < 8+4*w*h {
			t.Fatalf("a %dx%d icon in %d bytes", w, h, len(b)-8)
		}
		p := b[8:]
		if left, right := le.Uint32(p[4*(w/2*w+1):]), le.Uint32(p[4*(w/2*w+w-2):]); left != 0xffff0000 || right != 0 {
			t.Errorf("%d px: pixels %#x and %#x", w, left, right)
		}
		sizes, b = append(sizes, w), b[8+4*w*h:]
	}
	if !slices.Equal(sizes, []int{16, 32, 48}) || len(b) != 0 {
		t.Errorf("sizes %v, %d bytes left", sizes, len(b))
	}
}

// TestX11Icon gives a window an icon and reads its _NET_WM_ICON back.
func TestX11Icon(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	t.Setenv("AVRID_WINDOW", "x11")
	win, err := Open("avrid icon test", 64, 48)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Close()
	if err := win.SetIcon(halfRed(40)); err != nil {
		t.Fatal(err)
	}
	w := win.b.(*x11Window)
	prop, err := w.atom("_NET_WM_ICON")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := w.call(request(20, 0, u32s(w.win, prop, 6, 0, 1<<20)))
	if err != nil {
		t.Fatal(err)
	}
	if rep[1] != 32 {
		t.Fatalf("_NET_WM_ICON has format %d", rep[1])
	}
	b := rep[32 : 32+4*le.Uint32(rep[16:])]
	var sizes []int
	for len(b) >= 8 {
		s := int(le.Uint32(b))
		if px := le.Uint32(b[8+4*(s/2*s):]); px != 0xffff0000 {
			t.Errorf("%d px: pixel %#x", s, px)
		}
		sizes, b = append(sizes, s), b[8+4*s*s:]
	}
	if !slices.Equal(sizes, iconSizes[:]) {
		t.Errorf("sizes %v", sizes)
	}
	if err := win.SetIcon(nil); err != nil {
		t.Fatal(err)
	}
	rep, err = w.call(request(20, 0, u32s(w.win, prop, 6, 0, 1<<20)))
	if err != nil {
		t.Fatal(err)
	}
	if typ := le.Uint32(rep[8:]); typ != 0 {
		t.Errorf("_NET_WM_ICON still has type %d after SetIcon(nil)", typ)
	}
}

// TestXdndDragOut drags data out of one window over another, both the
// package's, which takes it as XDND's target: the target gets it as
// Chrome's provider offers it, and the source the effect of the drop.
func TestXdndDragOut(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	src, err := openX11(Options{Title: "avrid drag source", Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer src.close()
	dst, err := openX11(Options{Title: "avrid drag target", Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer dst.close()
	if err := dst.setPosition(300, 0); err != nil {
		t.Fatal(err)
	}
	if err := src.setPosition(0, 0); err != nil {
		t.Fatal(err)
	}
	// WarpPointer, then a round trip for the server to have done it.
	if err := src.send(request(41, 0, u32s(0, src.root), make([]byte, 8), []byte{0x5e, 0x01, 50, 0})); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := src.call(request(38, 0, u32s(src.root))); err != nil {
		t.Fatal(err)
	}
	o := offerOf(DragData{Items: []DragItem{{Type: "text/plain", Data: "hi"}, {Type: "text/uri-list", Data: "https://a.test/x"}, {Type: "text/html", Data: "<b>hi</b>"}}})
	if err := src.dragOut(o, opCopy|opMove); err != nil {
		t.Fatal(err)
	}
	if err := src.dragOut(o, opCopy); err == nil {
		t.Error("a second drag out started")
	}
	var at [32]byte
	at[0] = 6
	le.PutUint16(at[20:], 350)
	le.PutUint16(at[22:], 50)
	src.out.msgs <- at
	// Where the target is, under a window manager's frame or not.
	rep, err := dst.call(request(40, 0, u32s(dst.root, dst.win), []byte{0x5e, 0x01, 50, 0})) // TranslateCoordinates
	if err != nil {
		t.Fatal(err)
	}
	wx, wy := float64(int16(le.Uint16(rep[12:]))), float64(int16(le.Uint16(rep[14:])))
	want := Event{Kind: DragOver, X: wx, Y: wy, Items: []DragItem{{Type: "text/plain", Data: "hi"}, {Type: "text/uri-list", Data: "https://a.test/x"}, {Type: "text/html", Data: "<b>hi</b>"}}}
	next := func(w *x11Window, kind Kind) Event {
		t.Helper()
		timeout := time.After(10 * time.Second)
		for {
			select {
			case e := <-w.events:
				if e.Kind == kind {
					return e
				}
			case <-timeout:
				t.Fatalf("no %v", kind)
			}
		}
	}
	if got := next(dst, DragOver); !reflect.DeepEqual(got, want) {
		t.Errorf("target got %+v, want %+v", got, want)
	}
	var up [32]byte
	up[0], up[1] = 5, 1
	src.out.msgs <- up
	want.Kind = Drop
	if got := next(dst, Drop); !reflect.DeepEqual(got, want) {
		t.Errorf("target got %+v, want %+v", got, want)
	}
	if got := next(src, DragEnd); got.Effect != "copy" {
		t.Errorf("source ended with %+v, want copy", got)
	}
	if src.out.phase.Load() != 0 {
		t.Error("the drag is still out")
	}
}
