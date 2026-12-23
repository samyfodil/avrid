//go:build darwin

package host

import (
	"fmt"
	"image"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

var mainCalls = make(chan func())

// TestMain runs the tests on other goroutines and what they ask onMain to
// on the main thread, which AppKit needs.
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

// TestCocoaShared checks that a Poll of one window ends for another's
// clicks and Wake, which go to that window.
func TestCocoaShared(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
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
		win := b.b.(*cocoaWindow).win
		checkShared(t, a, b, MouseDown, func() {
			pool := send(class("NSAutoreleasePool"), "new")
			defer send(pool, "drain")
			ev := cocoa.sendMouseEvent(class("NSEvent"), sel("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:"),
				1, point{10, 30}, 0, 0, uint64(send(win, "windowNumber")), 0, 0, 1, 1)
			send(cocoa.app, "postEvent:atStart:", ev, 0)
		})
	})
}

// TestCocoaMenu gives a window a menu bar, which becomes AppKit's, and
// chooses an item of it as a click does.
func TestCocoaMenu(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() {
		w, err := Open("avrid menu test", 200, 150)
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		b := w.b.(*cocoaWindow)
		if err := w.SetMenu([]MenuItem{
			{Label: "App", Items: []MenuItem{{Label: "Hide", Role: Hide}}},
			{Label: "&File", Items: []MenuItem{
				{Label: "&Save", ID: 7, Key: "CmdOrCtrl+Shift+S"},
				{Separator: true},
				{Label: "Quit", ID: 9, Disabled: true},
			}},
		}); err != nil {
			t.Error(err)
			return
		}
		pool := send(class("NSAutoreleasePool"), "new")
		defer send(pool, "drain")
		if send(cocoa.app, "mainMenu") != b.menu {
			t.Error("the window's menu bar is not AppKit's")
		}
		file := send(send(b.menu, "itemAtIndex:", 1), "submenu")
		save := send(file, "itemAtIndex:", 0)
		if got := goString(send(file, "title")); got != "File" {
			t.Errorf("the menu is titled %q", got)
		}
		if got, mask := goString(send(save, "keyEquivalent")), send(save, "keyEquivalentModifierMask"); got != "s" || mask != 1<<20|1<<17 {
			t.Errorf("Save's key equivalent is %q, %#x", got, mask)
		}
		if sendBool(send(file, "itemAtIndex:", 2), "isEnabled") {
			t.Error("Quit is enabled")
		}
		w.Poll(0)
		send(file, "performActionForItemAtIndex:", 0)
		var got []Event
		for deadline := time.Now().Add(2 * time.Second); len(got) == 0 && time.Now().Before(deadline); {
			for _, e := range w.Poll(100 * time.Millisecond) {
				if e.Kind == Menu {
					got = append(got, e)
				}
			}
		}
		if len(got) != 1 || got[0].Item != 7 {
			t.Errorf("choosing Save: %+v", got)
		}
	})
}

// TestCocoaTray shows a status item, clicks it, gives it a menu and
// chooses its items.
func TestCocoaTray(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() {
		var clicks int
		var chosen []int
		tray, err := NewTray(TrayOptions{Icon: image.NewNRGBA(image.Rect(0, 0, 64, 64)), Tooltip: "tip",
			OnClick: func() { clicks++ }, OnMenu: func(id int) { chosen = append(chosen, id) }})
		if err != nil {
			t.Error(err)
			return
		}
		defer tray.Close()
		b := tray.b.(*cocoaTray)
		pool := send(class("NSAutoreleasePool"), "new")
		defer send(pool, "drain")
		if send(b.button, "image") == 0 {
			t.Error("no image")
		}
		if got := goString(send(b.button, "toolTip")); got != "tip" {
			t.Errorf("tooltip %q", got)
		}
		send(b.button, "performClick:", 0)
		if clicks != 1 {
			t.Errorf("%d clicks", clicks)
		}
		if err := tray.SetMenu([]MenuItem{{Label: "&Open", ID: 5}, {Separator: true}, {Label: "Off", ID: 6, Disabled: true}}); err != nil {
			t.Fatal(err)
		}
		menu := send(b.item, "menu")
		if menu == 0 {
			t.Fatal("no menu")
		}
		if got := goString(send(send(menu, "itemAtIndex:", 0), "title")); got != "Open" {
			t.Errorf("the first item is %q", got)
		}
		if sendBool(send(menu, "itemAtIndex:", 2), "isEnabled") {
			t.Error("Off is enabled")
		}
		send(menu, "performActionForItemAtIndex:", 0)
		if !slices.Equal(chosen, []int{5}) {
			t.Errorf("chosen %v", chosen)
		}
		if err := tray.SetMenu(nil); err != nil || send(b.item, "menu") != 0 {
			t.Errorf("no menu: %v", err)
		}
		send(b.button, "performClick:", 0)
		if clicks != 2 {
			t.Errorf("%d clicks with the menu gone", clicks)
		}
		if err := tray.SetTooltip("new"); err != nil || goString(send(b.button, "toolTip")) != "new" {
			t.Errorf("SetTooltip: %v", err)
		}
	})
}

// TestCocoa opens a window, reads back the image Show gave its layer and
// clicks it. It runs with AVRID_COCOA_TEST set, not to open windows on
// every test run.
func TestCocoa(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() { testCocoa(t) })
}

func testCocoa(t *testing.T) {
	w, err := openCocoa(Options{Title: "avrid window test", Width: 64, Height: 48})
	if err != nil {
		t.Error(err)
		return
	}
	defer w.close()
	img := image.NewRGBA(image.Rect(0, 0, 64, 80))
	for y := range 80 {
		for x := range 64 {
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = uint8(4*x), uint8(3*y), 99, 255
		}
	}
	exposed := false
	for _, e := range w.poll(0, nil) {
		exposed = exposed || e.Kind == Expose
	}
	if !exposed {
		t.Error("no Expose on opening")
	}
	if err := w.show(img, image.Pt(0, 20)); err != nil {
		t.Error(err)
		return
	}

	cg, err := cfunc.Open("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	if err != nil {
		t.Error(err)
		return
	}
	cf, err := cfunc.Open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	if err != nil {
		t.Error(err)
		return
	}
	var provider, bytesPerRow func(img uintptr) uintptr
	var copyData, release func(uintptr) uintptr
	var bytePtr func(data uintptr) *byte
	if err := bindC(func() {
		provider = cfunc.Fn1[uintptr, uintptr](cg, "CGImageGetDataProvider")
		bytesPerRow = cfunc.Fn1[uintptr, uintptr](cg, "CGImageGetBytesPerRow")
		copyData = cfunc.Fn1[uintptr, uintptr](cg, "CGDataProviderCopyData")
		release = cfunc.Fn1[uintptr, uintptr](cf, "CFRelease")
		bytePtr = cfunc.Fn1[*byte, uintptr](cf, "CFDataGetBytePtr")
	}); err != nil {
		t.Error(err)
		return
	}
	contents := send(send(w.view, "layer"), "contents")
	stride := bytesPerRow(contents)
	data := copyData(provider(contents))
	defer release(data)
	px := unsafe.Slice(bytePtr(data), int(stride)*48)
	for _, p := range [][2]int{{0, 0}, {63, 0}, {10, 47}, {33, 21}} {
		o := p[1]*int(stride) + 4*p[0]
		got := [3]byte{px[o], px[o+1], px[o+2]}
		want := [3]byte{uint8(4 * p[0]), uint8(3 * (p[1] + 20)), 99}
		if got != want {
			t.Errorf("pixel %v: %v, want %v", p, got, want)
		}
	}

	// A click at (10, 5), AppKit's y counted up from the bottom.
	for _, typ := range []uint64{1, 2} {
		ev := cocoa.sendMouseEvent(class("NSEvent"), sel("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:"),
			typ, point{10, 43}, macShift, 0, uint64(send(w.win, "windowNumber")), 0, 0, 1, 1)
		send(cocoa.app, "postEvent:atStart:", ev, 0)
	}
	var got []Event
	deadline := time.Now().Add(2 * time.Second)
	for len(got) < 2 && time.Now().Before(deadline) {
		for _, e := range w.poll(100*time.Millisecond, nil) {
			if e.Kind == MouseDown || e.Kind == MouseUp {
				got = append(got, e)
			}
		}
	}
	// AppKit takes a posted event's position through the window's place on
	// the screen, which can move it by part of a pixel.
	if len(got) != 2 || got[0].Kind != MouseDown || got[1].Kind != MouseUp {
		t.Errorf("click: %+v", got)
		return
	}
	for _, e := range got {
		if e.Button != 0 || math.Abs(e.X-10) > 1 || math.Abs(e.Y-5) > 1 || e.Mods != (Mods{Shift: true}) {
			t.Errorf("click %+v, want the main button at (10, 5) with Shift", e)
		}
	}

	// AppKit tells whether a window shows as it gets to it, which can be
	// after the windows of a test before have gone.
	for deadline := time.Now().Add(3 * time.Second); w.hidden && time.Now().Before(deadline); {
		w.poll(100*time.Millisecond, nil)
	}
	if w.hidden {
		t.Error("the window did not show")
		return
	}
	for _, c := range []struct {
		do   string
		want Kind
	}{{"miniaturize:", Hidden}, {"deminiaturize:", Visible}} {
		send(w.win, c.do, 0)
		seen := false
		for deadline := time.Now().Add(3 * time.Second); !seen && time.Now().Before(deadline); {
			for _, e := range w.poll(100*time.Millisecond, nil) {
				seen = seen || e.Kind == c.want
			}
		}
		if !seen {
			t.Errorf("%s: no %v", c.do, c.want)
		}
	}
}

// TestCocoaDrop drags files over a window's view and drops them, as the
// Finder does, with drag info of its own: a pasteboard holding their URLs.
func TestCocoaDrop(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() { testCocoaDrop(t) })
}

func testCocoaDrop(t *testing.T) {
	w, err := openCocoa(Options{Title: "avrid drop test", Width: 64, Height: 48})
	if err != nil {
		t.Error(err)
		return
	}
	defer w.close()
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	paths := []string{"/tmp/a b.png", "/usr/bin/true"}
	urls := send(class("NSMutableArray"), "array")
	for _, p := range paths {
		send(urls, "addObject:", send(class("NSURL"), "fileURLWithPath:", nsString(p)))
	}
	pb := send(class("NSPasteboard"), "pasteboardWithUniqueName")
	send(pb, "clearContents")
	send(pb, "writeObjects:", urls)
	// The drag info is a window that answers draggingLocation as it does
	// mouseLocationOutsideOfEventStream, a point a Go function cannot
	// return.
	lib, err := cfunc.Open("/usr/lib/libobjc.A.dylib")
	if err != nil {
		t.Fatal(err)
	}
	var impOf func(class, sel uintptr) unsafe.Pointer
	if err := bindC(func() { impOf = cfunc.Fn2[unsafe.Pointer, uintptr, uintptr](lib, "class_getMethodImplementation") }); err != nil {
		t.Fatal(err)
	}
	info := cocoa.allocClass(class("NSWindow"), &cstring("AvridTestDragInfo")[0], 0)
	loc := impOf(class("NSWindow"), sel("mouseLocationOutsideOfEventStream"))
	cocoa.addMethod(info, sel("draggingLocation"), loc, &cstring("{CGPoint=dd}@:")[0])
	cocoa.addMethod(info, sel("draggingPasteboard"), cfunc.Callback2(func(self, cmd uintptr) uintptr { return pb }), &cstring("@@:")[0])
	cocoa.registerClass(info)
	sender := send(send(info, "alloc"), "init")
	defer send(sender, "release")
	if op := send(w.view, "draggingEntered:", sender); op != 1 {
		t.Errorf("draggingEntered: %d, want copy", op)
	}
	send(w.view, "draggingUpdated:", sender)
	send(w.view, "draggingExited:", sender)
	send(w.view, "draggingEntered:", sender)
	if ok := send(w.view, "performDragOperation:", sender) & 0xff; ok != 1 {
		t.Errorf("performDragOperation: %d, want YES", ok)
	}
	var kinds []Kind
	for _, e := range w.poll(0, nil) {
		switch e.Kind {
		case DragOver, Drop:
			if !slices.Equal(e.Paths, paths) {
				t.Errorf("%v: paths %q, want %q", e.Kind, e.Paths, paths)
			}
		case DragLeave:
		default:
			continue
		}
		kinds = append(kinds, e.Kind)
	}
	if want := []Kind{DragOver, DragOver, DragLeave, DragOver, Drop}; !slices.Equal(kinds, want) {
		t.Errorf("events %v, want %v", kinds, want)
	}
	// A link dragged from a browser: its URL, its text and its HTML.
	item := send(send(class("NSPasteboardItem"), "alloc"), "init")
	defer send(item, "release")
	for typ, v := range map[string]string{urlType: "https://Example.com", textType: "Example", htmlType: "<a href=x>Example</a>"} {
		send(item, "setString:forType:", nsString(v), nsString(typ))
	}
	send(pb, "clearContents")
	send(pb, "writeObjects:", send(class("NSArray"), "arrayWithObject:", item))
	if ok := send(w.view, "performDragOperation:", sender) & 0xff; ok != 1 {
		t.Errorf("performDragOperation of a link: %d, want YES", ok)
	}
	want := []DragItem{{Type: "text/plain", Data: "Example"}, {Type: "text/uri-list", Data: "https://example.com/"}, {Type: "text/html", Data: "<a href=x>Example</a>"}}
	var got []DragItem
	for _, e := range w.poll(0, nil) {
		if e.Kind == Drop {
			got = e.Items
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("link drop %q, want %q", got, want)
	}
}

// TestCocoaFullscreen puts the window in fullscreen and out of it, then
// takes it out as the user would, with the window's own toggle.
func TestCocoaFullscreen(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() { testCocoaFullscreen(t) })
}

func testCocoaFullscreen(t *testing.T) {
	w, err := openCocoa(Options{Title: "avrid fullscreen test", Width: 64, Height: 48})
	if err != nil {
		t.Error(err)
		return
	}
	defer w.close()
	// until polls the window until done reports true of the events since
	// it was called, or 10 s go by.
	until := func(what string, done func(evs []Event) bool) []Event {
		var evs []Event
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			evs = append(evs, w.poll(50*time.Millisecond, nil)...)
			if done(evs) {
				return evs
			}
		}
		t.Errorf("%s: gave up, events %+v", what, evs)
		return evs
	}
	// settle pumps the window's events while AppKit ends its animation,
	// which takes a moment after the resize.
	settle := func() {
		for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); {
			w.poll(50*time.Millisecond, nil)
		}
	}
	sized := func(width, height int) func([]Event) bool {
		return func(evs []Event) bool {
			return len(evs) > 0 && w.w == width && w.h == height && w.inFullscreen() == (width != 64)
		}
	}
	screen := sendRect(send(w.win, "screen"), "frame")
	sw, sh := int(screen.Size.X), int(screen.Size.Y)
	if err := w.setFullscreen(true); err != nil {
		t.Error(err)
		return
	}
	until("fullscreen", sized(sw, sh))
	settle()
	if err := w.setFullscreen(false); err != nil {
		t.Error(err)
	}
	if evs := until("windowed", sized(64, 48)); slices.ContainsFunc(evs, func(e Event) bool { return e.Kind == Windowed }) {
		t.Errorf("Windowed for SetFullscreen(false): %+v", evs)
	}
	settle()
	w.setFullscreen(true)
	until("fullscreen again", sized(sw, sh))
	settle()
	send(w.win, "toggleFullScreen:", 0)
	until("the user's", func(evs []Event) bool {
		return slices.ContainsFunc(evs, func(e Event) bool { return e.Kind == Windowed }) && w.w == 64
	})
	if w.fullOn {
		t.Error("still asked fullscreen after the user took it out")
	}
}

// TestCocoaWake checks that Wake ends a Poll that waits for events.
func TestCocoaWake(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() {
		w, err := openCocoa(Options{Title: "avrid window test", Width: 64, Height: 48})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.close()
		checkWake(t, w)
	})
}

// TestCocoaGeometry sizes, bounds and moves a window, and closes it as a
// user would, which only asks to.
func TestCocoaGeometry(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() { testCocoaGeometry(t) })
}

func testCocoaGeometry(t *testing.T) {
	b, err := openCocoa(Options{Title: "avrid geometry test", Width: 200, Height: 150})
	if err != nil {
		t.Error(err)
		return
	}
	defer b.close()
	w := &Window{b: b}
	waitFor := func(what string, ok func(Event) bool) bool {
		t.Helper()
		var seen []Event
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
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
	if min := sendSize(b.win, "contentMinSize"); min != (point{250, 200}) {
		t.Errorf("contentMinSize %v", min)
	}
	if max := sendSize(b.win, "contentMaxSize"); max.X != 400 || max.Y < 1e30 {
		t.Errorf("contentMaxSize %v", max)
	}

	// Below the menu bar, which AppKit keeps windows out from under.
	if err := w.SetPosition(40, 80); err != nil {
		t.Error(err)
	}
	moved(40, 80)
	if err := w.Center(); err != nil {
		t.Error(err)
	}
	waitFor("Move as it centers", func(e Event) bool { return e.Kind == Move })
	screen := sendRect(send(b.win, "screen"), "frame")
	f := sendRect(b.win, "frame")
	if x := f.Origin.X + f.Size.X/2 - screen.Origin.X; math.Abs(x-screen.Size.X/2) > 1 {
		t.Errorf("centered at x %v of %v", x, screen.Size.X)
	}

	send(b.win, "performClose:", 0)
	waitFor("Close", func(e Event) bool { return e.Kind == Close })
	if !sendBool(b.win, "isVisible") {
		t.Error("the window closed as the user asked it to")
	}
}

func sendSize(obj uintptr, selector string) point { return sendPoint(obj, selector) }

// TestCocoaClipboard copies in one window and pastes in another, from a
// goroutine other than the windows', and checks that the pasteboard has
// what was copied for other programs, as pbpaste reads it.
func TestCocoaClipboard(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	checkClipboard(t, sysClip{}, childClip{t}, nil)
	out, err := exec.Command("pbpaste").Output()
	if err != nil || string(out) != "copied back" {
		t.Errorf("pbpaste: %q %v", out, err)
	}
	if err := exec.Command("sh", "-c", "printf 'from pbcopy' | pbcopy").Run(); err != nil {
		t.Fatal(err)
	}
	if got, err := sysClipboard(); err != nil || got.Text != "from pbcopy" {
		t.Errorf("after pbcopy: %q %v", got, err)
	}
}

// childWindow does nothing: the pasteboard needs no window.
func childWindow(t *testing.T) func() { return func() {} }

// TestCocoaIcon gives a window an icon and checks that it is the app's.
func TestCocoaIcon(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() {
		w, err := Open("avrid icon test", 64, 48)
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
		for y := range 40 {
			for x := range 20 {
				copy(img.Pix[img.PixOffset(x, y):], []byte{255, 0, 0, 255})
			}
		}
		if err := w.SetIcon(img); err != nil {
			t.Error(err)
			return
		}
		pool := send(class("NSAutoreleasePool"), "new")
		defer send(pool, "drain")
		icon := send(cocoa.app, "applicationIconImage")
		if size := sendSize(icon, "size"); size != (point{40, 40}) {
			t.Errorf("the app's icon is %v", size)
		}
		rep := send(send(send(class("NSBitmapImageRep"), "alloc"), "initWithData:", send(icon, "TIFFRepresentation")), "autorelease")
		if n := send(rep, "pixelsWide"); n != 40 {
			t.Errorf("the app's icon is %d px wide", n)
		}
		left, right := send(rep, "colorAtX:y:", 5, 20), send(rep, "colorAtX:y:", 35, 20)
		if r, a := sendFloat(left, "redComponent"), sendFloat(left, "alphaComponent"); r < 0.99 || a < 0.99 {
			t.Errorf("left: red %v, alpha %v", r, a)
		}
		if a := sendFloat(right, "alphaComponent"); a != 0 {
			t.Errorf("right: alpha %v", a)
		}
		if err := w.SetIcon(image.NewNRGBA(image.Rect(0, 0, 2048, 1024))); err != nil {
			t.Error(err)
			return
		}
		if size := sendSize(send(cocoa.app, "applicationIconImage"), "size"); size != (point{dockIcon, dockIcon / 2}) {
			t.Errorf("a 2048x1024 icon is %v", size)
		}
		if err := w.SetIcon(nil); err != nil {
			t.Error(err)
			return
		}
		if size := sendSize(send(cocoa.app, "applicationIconImage"), "size"); size == (point{dockIcon, dockIcon / 2}) {
			t.Error("the icon stayed after SetIcon(nil)")
		}
	})
}

// TestCocoaDragOut begins a dragging session out of the window from a
// press of the main button: its pasteboard has what Chrome's provider
// writes, and the session, with no button held, ends with no drop.
func TestCocoaDragOut(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() { testCocoaDragOut(t) })
}

func testCocoaDragOut(t *testing.T) {
	w, err := openCocoa(Options{Title: "avrid drag test", Width: 64, Height: 48})
	if err != nil {
		t.Error(err)
		return
	}
	defer w.close()
	w.poll(50*time.Millisecond, nil)
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	const leftMouseDown = 1
	e := cocoa.sendMouseEvent(class("NSEvent"), sel("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:"),
		leftMouseDown, point{10, 10}, 0, 0, uint64(send(w.win, "windowNumber")), 0, 0, 1, 1)
	w.down = send(e, "retain")
	o := offerOf(DragData{Items: []DragItem{{Type: "text/plain", Data: "hi"}, {Type: "text/uri-list", Data: "https://a.test/"}, {Type: "text/html", Data: "<b>hi</b>"}}, Files: []string{"/usr/bin/true"}})
	s := w.beginDrag(o, opCopy|opMove)
	if s == 0 {
		t.Error("no dragging session")
		return
	}
	if got := dragOutOps(w.view, 0, 0, 0); got != nsDragCopy|nsDragMove {
		t.Errorf("operations %d, want copy and move", got)
	}
	pb := send(s, "draggingPasteboard")
	all := send(pb, "pasteboardItems")
	var got []string
	for i := range send(all, "count") {
		item := send(all, "objectAtIndex:", i)
		for _, typ := range []string{textType, urlType, htmlType, fileURLType} {
			if v := send(item, "stringForType:", nsString(typ)); v != 0 {
				got = append(got, fmt.Sprintf("%d %s %s", i, typ, goString(v)))
			}
		}
	}
	want := []string{"0 " + textType + " hi", "0 " + urlType + " https://a.test/", "0 " + htmlType + " <b>hi</b>", "1 " + fileURLType + " file:///usr/bin/true"}
	if !slices.Equal(got, want) {
		t.Errorf("pasteboard %q, want %q", got, want)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		for _, e := range w.poll(50*time.Millisecond, nil) {
			if e.Kind == DragEnd {
				if e.Effect != "none" {
					t.Errorf("ended with %q, want none", e.Effect)
				}
				return
			}
		}
	}
	t.Error("the session did not end")
}

// TestCocoaSheets shows the open and save panels as sheets on a window
// and ends them: the panels have the dialog's settings, and give what a
// panel accepted, or nothing where it was cancelled.
func TestCocoaSheets(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to open a window")
	}
	onMain(func() { testCocoaSheets(t) })
}

func testCocoaSheets(t *testing.T) {
	w, err := openCocoa(Options{Title: "avrid sheet test", Width: 300, Height: 200})
	if err != nil {
		t.Error(err)
		return
	}
	defer w.close()
	dir := t.TempDir()
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	// sheet shows the dialog, and once its sheet is on the window checks
	// it with look, then ends it with code.
	sheet := func(save bool, d FileDialog, code uintptr, look func(panel uintptr)) []string {
		res := make(chan []string, 1)
		go func() {
			var paths []string
			var err error
			if save {
				var p string
				p, err = saveFile(d, w.win)
				if p != "" {
					paths = []string{p}
				}
			} else {
				paths, err = openFiles(d, w.win)
			}
			if err != nil {
				t.Error(err)
			}
			res <- paths
		}()
		ended := false
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
			w.poll(20*time.Millisecond, nil)
			if s := send(w.win, "attachedSheet"); s != 0 && !ended {
				look(s)
				send(w.win, "endSheet:returnCode:", s, code)
				ended = true
			}
			select {
			case paths := <-res:
				return paths
			default:
			}
		}
		t.Error("the sheet did not end")
		return nil
	}
	pathOf := func(u uintptr) string { return strings.TrimSuffix(goString(send(u, "path")), "/") }
	paths := sheet(false, FileDialog{Title: "Pick some", Folder: dir, Multiple: true, Filters: []FileFilter{{Types: "image/*,.md"}}}, 0, func(p uintptr) {
		got := fmt.Sprint(sendBool(p, "canChooseFiles"), sendBool(p, "canChooseDirectories"), sendBool(p, "allowsMultipleSelection"),
			" ", goString(send(p, "message")), " ", pathOf(send(p, "directoryURL")), " ", send(send(p, "allowedContentTypes"), "count"))
		if want := fmt.Sprint(true, false, true, " Pick some ", dir, " ", 2); got != want {
			t.Errorf("open panel %s, want %s", got, want)
		}
	})
	if paths != nil {
		t.Errorf("a cancelled open panel gave %q", paths)
	}
	sheet(false, FileDialog{Directory: true}, 0, func(p uintptr) {
		if !sendBool(p, "canChooseDirectories") || sendBool(p, "canChooseFiles") {
			t.Error("a folder panel chooses files")
		}
	})
	paths = sheet(true, FileDialog{Title: "Export", Folder: dir, Name: "out.md", Filters: []FileFilter{{Types: ".md"}}}, 1, func(p uintptr) {
		if got := goString(send(p, "nameFieldStringValue")); got != "out.md" {
			t.Errorf("save panel name %q", got)
		}
	})
	if want := filepath.Join(dir, "out.md"); len(paths) != 1 || paths[0] != want {
		t.Errorf("save panel gave %q, want %s", paths, want)
	}
}
