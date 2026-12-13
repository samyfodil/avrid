//go:build darwin

package window

import (
	"fmt"
	"image"
	"math"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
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
			c, s := class("NSEvent"), sel("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:")
			typ, at, flags, stamp, num, ctx, evnum, clicks, pressure := uint64(1), point{10, 30}, uint64(0), 0.0, uint64(send(win, "windowNumber")), uint64(0), uint64(0), uint64(1), float32(1)
			var ev uintptr
			cocoa.sendMouseEvent.call(unsafe.Pointer(&ev), unsafe.Pointer(&c), unsafe.Pointer(&s), unsafe.Pointer(&typ),
				unsafe.Pointer(&at), unsafe.Pointer(&flags), unsafe.Pointer(&stamp), unsafe.Pointer(&num),
				unsafe.Pointer(&ctx), unsafe.Pointer(&evnum), unsafe.Pointer(&clicks), unsafe.Pointer(&pressure))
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
	w, err := openCocoa("avrid window test", 64, 48)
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

	cg, err := ffi.LoadLibrary("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	if err != nil {
		t.Error(err)
		return
	}
	cf, err := ffi.LoadLibrary("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	if err != nil {
		t.Error(err)
		return
	}
	fn := func(lib unsafe.Pointer, name string) *cfunc {
		p, err := ffi.GetSymbol(lib, name)
		if err != nil {
			t.Error(err)
			return nil
		}
		return newCfunc(p, ptrT, ptrT)
	}
	contents := send(send(w.view, "layer"), "contents")
	var provider, data, bytes unsafe.Pointer
	var stride uintptr
	fn(cg, "CGImageGetDataProvider").call(unsafe.Pointer(&provider), unsafe.Pointer(&contents))
	fn(cg, "CGImageGetBytesPerRow").call(unsafe.Pointer(&stride), unsafe.Pointer(&contents))
	fn(cg, "CGDataProviderCopyData").call(unsafe.Pointer(&data), unsafe.Pointer(&provider))
	defer fn(cf, "CFRelease").call(nil, unsafe.Pointer(&data))
	fn(cf, "CFDataGetBytePtr").call(unsafe.Pointer(&bytes), unsafe.Pointer(&data))
	px := unsafe.Slice((*byte)(bytes), int(stride)*48)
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
		c, s := class("NSEvent"), sel("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:")
		at, flags, stamp, num, ctx, evnum, clicks, pressure := point{10, 43}, uint64(macShift), 0.0, uint64(send(w.win, "windowNumber")), uint64(0), uint64(0), uint64(1), float32(1)
		var ev uintptr
		cocoa.sendMouseEvent.call(unsafe.Pointer(&ev), unsafe.Pointer(&c), unsafe.Pointer(&s), unsafe.Pointer(&typ),
			unsafe.Pointer(&at), unsafe.Pointer(&flags), unsafe.Pointer(&stamp), unsafe.Pointer(&num),
			unsafe.Pointer(&ctx), unsafe.Pointer(&evnum), unsafe.Pointer(&clicks), unsafe.Pointer(&pressure))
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
	w, err := openCocoa("avrid drop test", 64, 48)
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
	lib, err := ffi.LoadLibrary("/usr/lib/libobjc.A.dylib")
	if err != nil {
		t.Fatal(err)
	}
	impOf, err := ffi.GetSymbol(lib, "class_getMethodImplementation")
	if err != nil {
		t.Fatal(err)
	}
	name := cstring("AvridTestDragInfo")
	info := objc(cocoa.allocClass, class("NSWindow"), uintptr(unsafe.Pointer(&name[0])), 0)
	loc := objc(newCfunc(impOf, ptrT, ptrT, ptrT), class("NSWindow"), sel("mouseLocationOutsideOfEventStream"))
	pt, obj := cstring("{CGPoint=dd}@:"), cstring("@@:")
	objc(cocoa.addMethod, info, sel("draggingLocation"), loc, uintptr(unsafe.Pointer(&pt[0])))
	objc(cocoa.addMethod, info, sel("draggingPasteboard"), ffi.NewCallback(func(self, cmd uintptr) uintptr { return pb }), uintptr(unsafe.Pointer(&obj[0])))
	objc(cocoa.registerClass, info)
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
	w, err := openCocoa("avrid fullscreen test", 64, 48)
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
		w, err := openCocoa("avrid window test", 64, 48)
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
	b, err := openCocoa("avrid geometry test", 200, 150)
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
	var a, b *Window
	onMain(func() {
		var err error
		if a, err = Open("avrid copy", 64, 48); err != nil {
			t.Error(err)
			return
		}
		if b, err = Open("avrid paste", 64, 48); err != nil {
			t.Error(err)
		}
	})
	defer onMain(func() {
		for _, w := range []*Window{a, b} {
			if w != nil {
				w.Close()
			}
		}
	})
	if a == nil || b == nil {
		return
	}
	checkClipboard(t, a, b, nil)
	out, err := exec.Command("pbpaste").Output()
	if err != nil || string(out) != "copied back" {
		t.Errorf("pbpaste: %q %v", out, err)
	}
	if err := exec.Command("sh", "-c", "printf 'from pbcopy' | pbcopy").Run(); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Clipboard(); err != nil || got.Text != "from pbcopy" {
		t.Errorf("after pbcopy: %q %v", got, err)
	}
}
