//go:build windows

package host

import (
	"encoding/binary"
	"fmt"
	"image"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"
)

var getPixel = gdi32.NewProc("GetPixel")

var mainCalls = make(chan func())

// TestMain runs the tests on other goroutines and what they ask onMain to
// on the main thread, where the package's windows get their messages.
func TestMain(m *testing.M) {
	done := make(chan int)
	go func() { done <- m.Run() }()
	for {
		select {
		case f := <-mainCalls:
			f()
		case code := <-done:
			os.Exit(code)
		}
	}
}

func onMain(f func()) {
	done := make(chan struct{})
	mainCalls <- func() { f(); close(done) }
	<-done
}

// TestWin32Shared checks that a Poll of one window ends for another's
// keys and Wake, which go to that window.
func TestWin32Shared(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() {
		a, err := Open("avrid shared a", 64, 48)
		if err != nil {
			t.Error(err)
			return
		}
		defer a.Close()
		b, err := Open("avrid shared b", 64, 48)
		if err != nil {
			t.Error(err)
			return
		}
		defer b.Close()
		hwnd := b.b.(*win32Window).hwnd
		checkShared(t, a, b, KeyDown, func() { postMessage.Call(hwnd, wmKeyDown, 0x41, 1) })
	})
}

// TestWin32Menu gives a window a menu bar, which keeps its client area's
// size, and chooses an item of it, as a click does.
func TestWin32Menu(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() {
		w, err := Open("avrid menu test", 200, 150)
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		b := w.b.(*win32Window)
		if err := w.SetMenu([]MenuItem{{Label: "&File", Items: []MenuItem{
			{Label: "&Save", ID: 7, Key: "Ctrl+S"},
			{Separator: true},
			{Label: "Quit", ID: 9},
		}}}); err != nil {
			t.Error(err)
			return
		}
		if b.hmenu == 0 {
			t.Error("no menu bar")
		}
		var r winRect
		getClientRect.Call(b.hwnd, uintptr(unsafe.Pointer(&r)))
		if r.right != 200 || r.bottom != 150 {
			t.Errorf("with a menu bar, the client area is %d×%d", r.right, r.bottom)
		}
		w.Poll(0)
		// Quit is numbered 3, its command 4.
		postMessage.Call(b.hwnd, wmCommand, 4, 0)
		var got []Event
		for deadline := time.Now().Add(2 * time.Second); len(got) == 0 && time.Now().Before(deadline); {
			for _, e := range w.Poll(100 * time.Millisecond) {
				if e.Kind == Menu {
					got = append(got, e)
				}
			}
		}
		if len(got) != 1 || got[0].Item != 9 {
			t.Errorf("choosing Quit: %+v", got)
		}
		if err := w.SetMenu(nil); err != nil || b.hmenu != 0 {
			t.Errorf("no menu: %v, %v", err, b.hmenu)
		}
		getClientRect.Call(b.hwnd, uintptr(unsafe.Pointer(&r)))
		if r.right != 200 || r.bottom != 150 {
			t.Errorf("with the menu bar gone, the client area is %d×%d", r.right, r.bottom)
		}
	})
}

// TestWin32 opens a window, reads back what Show drew and sends it a click
// and a key. It runs with AVRID_WIN32_TEST set, not to open windows on
// every test run.
func TestWin32(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() { testWin32(t) })
}

func testWin32(t *testing.T) {
	w, err := openWin32(Options{Title: "avrid window test", Width: 200, Height: 48})
	if err != nil {
		t.Error(err)
		return
	}
	defer w.close()
	if ww, wh := w.size(); ww != 200 || wh != 48 {
		t.Errorf("size %dx%d", ww, wh)
	}
	img := image.NewRGBA(image.Rect(0, 0, 64, 80))
	for y := range 80 {
		for x := range 64 {
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = uint8(4*x), uint8(3*y), 99, 255
		}
	}
	exposed := false
	for deadline := time.Now().Add(2 * time.Second); !exposed && time.Now().Before(deadline); {
		for _, e := range w.poll(100*time.Millisecond, nil) {
			exposed = exposed || e.Kind == Expose
		}
	}
	if err := w.show(img, image.Pt(0, 20)); err != nil {
		t.Error(err)
		return
	}
	dc, _, _ := getDC.Call(w.hwnd)
	for _, p := range [][2]int{{0, 0}, {63, 0}, {10, 47}, {33, 21}} {
		c, _, _ := getPixel.Call(dc, uintptr(p[0]), uintptr(p[1]))
		// A desktop no one is logged in to, as over ssh, draws nothing.
		if !exposed && c == 0xffffffff {
			t.Log("no desktop to draw on: not checking pixels")
			break
		}
		want := uintptr(99)<<16 | uintptr(uint8(3*(p[1]+20)))<<8 | uintptr(4*p[0])
		if c != want {
			t.Errorf("pixel %v: %06x, want %06x", p, c, want)
		}
	}
	releaseDC.Call(w.hwnd, dc)

	at := uintptr(5<<16 | 10)
	postMessage.Call(w.hwnd, wmLButtonDown, 1, at)
	postMessage.Call(w.hwnd, wmLButtonUp, 0, at)
	// The A key, scan code 0x1e, pressed and released.
	postMessage.Call(w.hwnd, wmKeyDown, 'A', 1|0x1e<<16)
	postMessage.Call(w.hwnd, wmKeyUp, 'A', 1|0x1e<<16|3<<30)
	var got []Event
	deadline := time.Now().Add(2 * time.Second)
	for len(got) < 4 && time.Now().Before(deadline) {
		for _, e := range w.poll(100*time.Millisecond, nil) {
			switch e.Kind {
			case MouseDown, MouseUp, KeyDown, KeyUp:
				e.Mods = Mods{}
				got = append(got, e)
			}
		}
	}
	want := []Event{
		{Kind: MouseDown, X: 10, Y: 5}, {Kind: MouseUp, X: 10, Y: 5},
		{Kind: KeyDown, Key: "a", Code: "KeyA"}, {Kind: KeyUp, Key: "a", Code: "KeyA"},
	}
	if len(got) != len(want) {
		t.Errorf("events %+v, want %+v", got, want)
		return
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("event %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestWin32Minimize has the window minimized and restored.
func TestWin32Minimize(t *testing.T) {
	w := &win32Window{w: 200, h: 48}
	for _, m := range []struct {
		wParam, lParam uintptr
		want           []Event
	}{
		{1, 0, []Event{{Kind: Hidden}}},
		{0, 48<<16 | 200, []Event{{Kind: Visible}}},
		{2, 60<<16 | 300, []Event{{Kind: Resize, Width: 300, Height: 60}}},
	} {
		w.queue = w.queue[:0]
		w.message(wmSize, m.wParam, m.lParam)
		if !reflect.DeepEqual(w.queue, m.want) {
			t.Errorf("WM_SIZE %d: %v, want %v", m.wParam, w.queue, m.want)
		}
	}
}

var (
	moveMemory     = kernel32.NewProc("RtlMoveMemory")
	clientToScreen = user32.NewProc("ClientToScreen")
	isWindow       = user32.NewProc("IsWindow")
)

// hdrop is an HDROP of paths dropped at (x, y), as Explorer makes them: a
// DROPFILES and the paths after it.
func hdrop(paths []string, x, y uint32) uintptr {
	return global(dropFiles(paths, x, y))
}

func dropFiles(paths []string, x, y uint32) []byte {
	var list []uint16
	for _, p := range paths {
		list = append(append(list, utf16.Encode([]rune(p))...), 0)
	}
	list = append(list, 0)
	b := make([]byte, 20+2*len(list))
	binary.LittleEndian.PutUint32(b, 20)
	binary.LittleEndian.PutUint32(b[4:], x)
	binary.LittleEndian.PutUint32(b[8:], y)
	binary.LittleEndian.PutUint32(b[16:], 1)
	for i, c := range list {
		binary.LittleEndian.PutUint16(b[20+2*i:], c)
	}
	return b
}

// global is b in global memory.
func global(b []byte) uintptr {
	h, _, _ := globalAlloc.Call(0x0042, uintptr(len(b))) // GMEM_MOVEABLE | GMEM_ZEROINIT
	if h == 0 {
		return 0
	}
	p, _, _ := globalLock.Call(h)
	moveMemory.Call(p, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	globalUnlock.Call(h)
	return h
}

// TestDropFiles drops files on the window as Explorer does.
func TestDropFiles(t *testing.T) {
	paths := []string{`C:\Users\u\a b.png`, `D:\é.txt`}
	h := hdrop(paths, 12, 34)
	if h == 0 {
		t.Fatal("no memory for the HDROP")
	}
	w := &win32Window{}
	if _, ok := w.message(wmDropFiles, h, 0); !ok {
		t.Fatal("WM_DROPFILES not handled")
	}
	if want := []Event{{Kind: Drop, X: 12, Y: 34, Paths: paths}}; !reflect.DeepEqual(w.queue, want) {
		t.Errorf("events %+v, want %+v", w.queue, want)
	}
}

// fakeData is an IDataObject that has the files of paths as an HDROP,
// and the data of formats.
type fakeData struct {
	vtbl    *[4]uintptr
	paths   []string
	formats map[string][]byte
}

var (
	fakeDataMethods = [4]uintptr{
		syscall.NewCallback(func(uintptr, uintptr, *uintptr) uintptr { return eNoInterface }),
		syscall.NewCallback(func(uintptr) uintptr { return 1 }),
		syscall.NewCallback(func(uintptr) uintptr { return 1 }),
		syscall.NewCallback(fakeGetData),
	}
	fakes = map[uintptr]*fakeData{}
)

func fakeGetData(this uintptr, f *formatEtc, m *stgMedium) uintptr {
	d := fakes[this]
	if d == nil || f.tymed&tymedHGlobal == 0 {
		return 0x80040064 // DV_E_FORMATETC
	}
	var b []byte
	for name, data := range d.formats {
		if dragFormats()[name] == f.format {
			b = data
		}
	}
	switch {
	case f.format == cfHDrop && len(d.paths) > 0:
		b = dropFiles(d.paths, 0, 0)
	case b == nil:
		return 0x80040064
	}
	h := global(b)
	if h == 0 {
		return 0x8007000e // E_OUTOFMEMORY
	}
	*m = stgMedium{tymed: tymedHGlobal, handle: h}
	return sOK
}

// TestDropTarget drags files over the window as OLE does, through the
// methods of the drop target it registers: out of it and then dropped,
// a link, and nothing it takes.
func TestDropTarget(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() { testDropTarget(t) })
}

func testDropTarget(t *testing.T) {
	w, err := openWin32(Options{Title: "avrid drop test", Width: 200, Height: 100})
	if err != nil {
		t.Error(err)
		return
	}
	defer w.close()
	if w.target == nil {
		t.Error("no drop target registered")
		return
	}
	w.poll(0, nil)
	target := uintptr(unsafe.Pointer(w.target))
	m := w.target.vtbl
	var out uintptr
	if r, _, _ := syscall.SyscallN(m[0], target, uintptr(unsafe.Pointer(&iidDropTarget)), uintptr(unsafe.Pointer(&out))); r != sOK || out != target {
		t.Errorf("QueryInterface(IDropTarget): %#x, %#x", r, out)
	}
	syscall.SyscallN(m[2], target)
	at := func(x, y int32) uintptr {
		pt := [2]int32{x, y}
		clientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&pt)))
		return uintptr(uint32(pt[0])) | uintptr(uint32(pt[1]))<<32
	}
	paths := []string{`C:\Users\u\a b.png`, `D:\é.txt`}
	files := &fakeData{vtbl: &fakeDataMethods, paths: paths}
	text := &fakeData{vtbl: &fakeDataMethods, formats: map[string][]byte{"image/x-none": {1}}}
	wide := func(s string) []byte {
		var b []byte
		for _, c := range append(utf16.Encode([]rune(s)), 0) {
			b = append(b, byte(c), byte(c>>8))
		}
		return b
	}
	link := &fakeData{vtbl: &fakeDataMethods, formats: map[string][]byte{
		"CF_UNICODETEXT":          wide("Example"),
		"UniformResourceLocatorW": wide("https://Example.com"),
		"HTML Format":             cfHTML("<a href=x>Example</a>"),
	}}
	items := []DragItem{{Type: "text/plain", Data: "Example"}, {Type: "text/uri-list", Data: "https://example.com/"}, {Type: "text/html", Data: "<a href=x>Example</a>"}}
	for _, f := range []*fakeData{files, text, link} {
		fakes[uintptr(unsafe.Pointer(f))] = f
	}
	defer clear(fakes)
	for _, d := range []struct {
		data *fakeData
		drop bool
		want []Event
	}{
		{files, false, []Event{{Kind: DragOver, X: 10, Y: 20, Paths: paths}, {Kind: DragOver, X: 40, Y: 25, Paths: paths}, {Kind: DragLeave}}},
		{files, true, []Event{{Kind: DragOver, X: 10, Y: 20, Paths: paths}, {Kind: DragOver, X: 40, Y: 25, Paths: paths}, {Kind: Drop, X: 41, Y: 26, Paths: paths}}},
		{text, false, nil},
		{text, true, nil},
		{link, true, []Event{{Kind: DragOver, X: 10, Y: 20, Items: items}, {Kind: DragOver, X: 40, Y: 25, Items: items}, {Kind: Drop, X: 41, Y: 26, Items: items}}},
	} {
		want := uint32(1) // DROPEFFECT_COPY
		if d.data == text {
			want = 0
		}
		drag := func(name string, method int, args ...uintptr) {
			effect := uint32(7) // DROPEFFECT_COPY | DROPEFFECT_MOVE | DROPEFFECT_LINK
			args = append(append([]uintptr{target}, args...), uintptr(unsafe.Pointer(&effect)))
			if r, _, _ := syscall.SyscallN(m[method], args...); r != sOK {
				t.Errorf("%s: %#x", name, r)
			}
			if effect != want {
				t.Errorf("%s: effect %d, want %d", name, effect, want)
			}
		}
		w.queue = w.queue[:0]
		data := uintptr(unsafe.Pointer(d.data))
		drag("DragEnter", 3, data, 1, at(10, 20))
		drag("DragOver", 4, 1, at(40, 25))
		if d.drop {
			drag("Drop", 6, data, 0, at(41, 26))
		} else if r, _, _ := syscall.SyscallN(m[5], target); r != sOK {
			t.Errorf("DragLeave: %#x", r)
		}
		var got []Event
		for _, e := range w.queue {
			if e.Kind == DragOver || e.Kind == DragLeave || e.Kind == Drop {
				got = append(got, e)
			}
		}
		if !reflect.DeepEqual(got, d.want) {
			t.Errorf("events %+v, want %+v", got, d.want)
		}
	}
}

// TestWin32Fullscreen puts the window over its whole monitor, with no
// frame, and back as it was.
func TestWin32Fullscreen(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() { testWin32Fullscreen(t) })
}

func testWin32Fullscreen(t *testing.T) {
	w, err := openWin32(Options{Title: "avrid fullscreen test", Width: 200, Height: 48})
	if err != nil {
		t.Error(err)
		return
	}
	defer w.close()
	w.poll(0, nil)
	var mi struct {
		size          uint32
		monitor, work winRect
		flags         uint32
	}
	mi.size = uint32(unsafe.Sizeof(mi))
	mon, _, _ := monitorFromWindow.Call(w.hwnd, 2)
	getMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	sw, sh := int(mi.monitor.right-mi.monitor.left), int(mi.monitor.bottom-mi.monitor.top)
	var before winRect
	getWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&before)))
	resized := func() []Event {
		var got []Event
		for deadline := time.Now().Add(3 * time.Second); len(got) == 0 && time.Now().Before(deadline); {
			for _, e := range w.poll(50*time.Millisecond, nil) {
				if e.Kind == Resize {
					got = append(got, e)
				}
			}
		}
		return got
	}
	if err := w.setFullscreen(true); err != nil {
		t.Error(err)
		return
	}
	if got, want := resized(), []Event{{Kind: Resize, Width: sw, Height: sh}}; !reflect.DeepEqual(got, want) {
		t.Errorf("fullscreen: %+v, want %+v", got, want)
	}
	style, _, _ := getWindowLong.Call(w.hwnd, ^uintptr(15))
	if style&wsOverlappedWindow != 0 {
		t.Errorf("fullscreen style %#x keeps the frame", style)
	}
	if err := w.setFullscreen(false); err != nil {
		t.Error(err)
	}
	if got, want := resized(), []Event{{Kind: Resize, Width: 200, Height: 48}}; !reflect.DeepEqual(got, want) {
		t.Errorf("windowed: %+v, want %+v", got, want)
	}
	var after winRect
	getWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&after)))
	if after != before {
		t.Errorf("windowed at %+v, want %+v", after, before)
	}
}

// TestWin32Wake checks that Wake ends a Poll that waits for events.
func TestWin32Wake(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() {
		w, err := openWin32(Options{Title: "avrid window test", Width: 64, Height: 48})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.close()
		checkWake(t, w)
	})
}

// TestWin32Geometry sizes, bounds and moves a window, and closes it as a
// user would, which only asks to.
func TestWin32Geometry(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() { testWin32Geometry(t) })
}

func testWin32Geometry(t *testing.T) {
	b, err := openWin32(Options{Title: "avrid geometry test", Width: 200, Height: 150})
	if err != nil {
		t.Error(err)
		return
	}
	defer b.close()
	w := &Window{b: b}
	w.Poll(0)
	waitFor := func(what string, ok func(Event) bool) bool {
		t.Helper()
		var seen []Event
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			for _, e := range w.Poll(50 * time.Millisecond) {
				if ok(e) {
					return true
				}
				seen = append(seen, e)
			}
		}
		t.Errorf("no %s; saw %+v", what, seen)
		return false
	}
	resized := func(width, height int) {
		t.Helper()
		waitFor(fmt.Sprintf("Resize to %d×%d", width, height), func(e Event) bool {
			return e.Kind == Resize && e.Width == width && e.Height == height
		})
	}
	moved := func(x, y int) {
		t.Helper()
		if !waitFor(fmt.Sprintf("Move to (%d, %d)", x, y), func(e Event) bool {
			return e.Kind == Move && e.X == float64(x) && e.Y == float64(y)
		}) {
			return
		}
		if gx, gy, err := w.Position(); gx != x || gy != y || err != nil {
			t.Errorf("Position: %d, %d, %v, want %d, %d", gx, gy, err, x, y)
		}
	}
	if err := w.SetSize(300, 220); err != nil {
		t.Error(err)
	}
	resized(300, 220)
	if err := w.SetMinSize(250, 200); err != nil {
		t.Error(err)
	}
	if err := w.SetMaxSize(400, 0); err != nil {
		t.Error(err)
	}
	if err := w.SetSize(500, 100); err != nil {
		t.Error(err)
	}
	resized(400, 200)
	// The outer sizes the user can drag the window to.
	var info [5][2]int32
	info[4] = [2]int32{5000, 5000}
	sendMessage.Call(b.hwnd, wmMinMaxInfo, 0, uintptr(unsafe.Pointer(&info)))
	minW, minH := b.outer(250, 200)
	maxW, _ := b.outer(400, 1)
	if info[3] != [2]int32{int32(minW), int32(minH)} || info[4][0] != int32(maxW) {
		t.Errorf("WM_GETMINMAXINFO: min %v, max %v, want %d×%d and %d wide", info[3], info[4], minW, minH, maxW)
	}

	if err := w.SetPosition(40, 50); err != nil {
		t.Error(err)
	}
	moved(40, 50)
	var mi struct {
		size          uint32
		monitor, work winRect
		flags         uint32
	}
	mi.size = uint32(unsafe.Sizeof(mi))
	mon, _, _ := monitorFromWindow.Call(b.hwnd, 2)
	getMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	ow, oh := b.outer(400, 200)
	a := mi.work
	if err := w.Center(); err != nil {
		t.Error(err)
	}
	moved(int(a.left)+(int(a.right-a.left)-ow)/2, int(a.top)+(int(a.bottom-a.top)-oh)/2)

	postMessage.Call(b.hwnd, wmClose, 0, 0)
	waitFor("Close", func(e Event) bool { return e.Kind == Close })
	if ok, _, _ := isWindow.Call(b.hwnd); ok == 0 {
		t.Error("the window closed as the user asked it to")
	}
}

// TestCFHTML checks that HTML put on the clipboard as CF_HTML reads back
// as the fragment it was, and that a fragment is read from a header
// whose numbers are padded as other programs pad them.
func TestCFHTML(t *testing.T) {
	for _, frag := range []string{"<b>copié</b>", "", "a<!--StartFragment-->b"} {
		if got := htmlFragment(cfHTML(frag)); got != frag {
			t.Errorf("%q read back as %q", frag, got)
		}
	}
	doc := "<html><body><!--StartFragment--><i>x</i><!--EndFragment--></body></html>"
	head := "Version:1.0\r\nStartHTML:%08d\r\nEndHTML:%08d\r\nStartFragment:%08d\r\nEndFragment:%08d\r\nSourceURL:about:blank\r\n"
	n := len(fmt.Sprintf(head, 0, 0, 0, 0))
	from := n + strings.Index(doc, "<i>")
	b := fmt.Sprintf(head, n, n+len(doc), from, from+len("<i>x</i>")) + doc
	if got := htmlFragment([]byte(b + "\x00")); got != "<i>x</i>" {
		t.Errorf("fragment %q", got)
	}
}

// TestWin32Clipboard copies in one window and pastes in another, from a
// goroutine other than the windows'.
func TestWin32Clipboard(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	// No window is open, nor does the main thread take messages: the
	// helper window's thread takes those the clipboard sends it.
	checkClipboard(t, sysClip{}, childClip{t}, nil)
	if err := setSysClipboard(clipData{Text: "ours"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := (childClip{t}).setClipboard(clipData{Text: "from another"}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("another program copying took %v", d)
	}
	if got, err := sysClipboard(); err != nil || got.Text != "from another" {
		t.Errorf("pasted %q %v", got, err)
	}
}

// childWindow does nothing: the clipboard needs no window.
func childWindow(t *testing.T) func() { return func() {} }

var (
	getIconInfo = user32.NewProc("GetIconInfo")
	getObject   = gdi32.NewProc("GetObjectW")
)

// TestWin32Icon gives a window an icon and checks that it has it, big and
// small, at the system's sizes.
func TestWin32Icon(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() {
		w, err := Open("avrid icon test", 64, 48)
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		b := w.b.(*win32Window)
		const wmGetIcon, iconSmall, iconBig = 0x007f, 0, 1
		if r, _, _ := sendMessage.Call(b.hwnd, wmGetIcon, iconBig, 0); r != 0 {
			t.Errorf("an icon %#x before SetIcon", r)
		}
		if err := w.SetIcon(image.NewNRGBA(image.Rect(0, 0, 40, 40))); err != nil {
			t.Error(err)
			return
		}
		for i, c := range []struct{ which, metric uintptr }{{iconBig, smCxIcon}, {iconSmall, smCxSmIcon}} {
			icon, _, _ := sendMessage.Call(b.hwnd, wmGetIcon, c.which, 0)
			if icon == 0 || icon != b.icons[i] {
				t.Errorf("WM_GETICON %d: %#x, want %#x", c.which, icon, b.icons[i])
				continue
			}
			var ii struct {
				icon        int32
				x, y        uint32
				mask, color uintptr
			}
			if r, _, err := getIconInfo.Call(icon, uintptr(unsafe.Pointer(&ii))); r == 0 {
				t.Error(err)
				continue
			}
			var bm struct {
				typ, width, height, widthBytes int32
				planes, bitsPixel              uint16
				bits                           uintptr
			}
			getObject.Call(ii.color, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
			deleteObject.Call(ii.mask)
			deleteObject.Call(ii.color)
			want, _, _ := getSystemMetrics.Call(c.metric)
			if bm.width != int32(want) || bm.height != int32(want) {
				t.Errorf("WM_GETICON %d: %dx%d, want %d px", c.which, bm.width, bm.height, want)
			}
		}
		if err := w.SetIcon(nil); err != nil {
			t.Error(err)
		}
		for _, which := range []uintptr{iconBig, iconSmall} {
			if r, _, _ := sendMessage.Call(b.hwnd, wmGetIcon, which, 0); r != 0 {
				t.Errorf("WM_GETICON %d: %#x after SetIcon(nil)", which, r)
			}
		}
		if b.icons != [2]uintptr{} {
			t.Errorf("icons %v kept after SetIcon(nil)", b.icons)
		}
		w.Close()
		if err := w.SetIcon(image.NewNRGBA(image.Rect(0, 0, 40, 40))); err != nil {
			t.Error(err)
		}
		if b.icons != [2]uintptr{} {
			t.Errorf("icons %v made for a closed window", b.icons)
		}
	})
}

// TestDragOutData builds the data object a drag out of a window offers
// and reads it back as a drop target reads what is dragged over it.
func TestDragOutData(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to use OLE")
	}
	onMain(func() {
		if r, _, _ := oleInitialize.Call(0); int32(r) < 0 {
			t.Errorf("OleInitialize: %#x", r)
			return
		}
		defer oleUninitialize.Call()
		exe, err := os.Executable()
		if err != nil {
			t.Error(err)
			return
		}
		o := offerOf(DragData{Items: []DragItem{{Type: "text/plain", Data: "hé"}, {Type: "text/uri-list", Data: "https://a.test/"}, {Type: "text/html", Data: "<b>hi</b>"}}, Files: []string{exe}})
		obj, err := dataObject(winOffer(o))
		if err != nil {
			t.Error(err)
			return
		}
		defer syscall.SyscallN(obj.vtbl[2], uintptr(unsafe.Pointer(obj)))
		got := draggedData(obj).event(Event{})
		want := Event{Items: []DragItem{{Type: "text/plain", Data: "hé"}, {Type: "text/uri-list", Data: "https://a.test/"}, {Type: "text/html", Data: "<b>hi</b>"}}, Paths: []string{exe}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("read back %+v, want %+v", got, want)
		}
		// Without the button held, a drag out does nothing.
		w := &win32Window{}
		if err := w.dragOut(o, opCopy); err != errNotHeld || len(w.queue) != 0 {
			t.Errorf("drag out with no button held: %v, %+v", err, w.queue)
		}
	})
}
