//go:build darwin

package host

import (
	"errors"
	"image"
	"math"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

// AppKit delivers events only to the main thread, which init, running
// on it, keeps for the main goroutine.
func init() { runtime.LockOSThread() }

func open(opt Options) (backend, error) { return openCocoa(opt) }

type point struct{ X, Y float64 }

type rect struct {
	Origin, Size point
}

// cocoa is the Objective-C runtime and the AppKit and Core Graphics
// functions the windows use.
var cocoa struct {
	loaded bool
	err    error
	// runtime loads the runtime and the functions, from any goroutine.
	runtime    sync.Once
	runtimeErr error

	getClass, selRegister func(name *byte) uintptr
	// The runtime's functions that make a class and change an object's.
	getObjClass   func(obj uintptr) uintptr
	setObjClass   func(obj, class uintptr) uintptr
	allocClass    func(super uintptr, name *byte, extra uint64) uintptr
	addMethod     func(class, sel uintptr, imp unsafe.Pointer, types *byte) uint8
	registerClass func(class uintptr) cfunc.Void
	// sendN is objc_msgSend with N integer or pointer arguments.
	send0         func(obj, sel uintptr) uintptr
	send1         func(obj, sel, a uintptr) uintptr
	send2         func(obj, sel, a, b uintptr) uintptr
	send3         func(obj, sel, a, b, c uintptr) uintptr
	send4         func(obj, sel, a, b, c, d uintptr) uintptr
	send5         func(obj, sel, a, b, c, d, e uintptr) uintptr
	sendStr       func(obj, sel uintptr) *byte
	sendF         func(obj, sel uintptr, f float64) uintptr
	sendRetF      func(obj, sel uintptr) float64
	sendPoint     func(obj, sel uintptr) point
	sendWithPoint func(obj, sel uintptr, p point) cfunc.Void
	sendRect      func(obj, sel uintptr) rect
	sendWithRect  func(obj, sel uintptr, r rect, b uint64) cfunc.Void
	sendInitRect  func(obj, sel uintptr, r rect, style, backing, deferred uint64) uintptr
	// sendMouseEvent and sendOtherEvent make an NSEvent.
	sendMouseEvent func(class, sel uintptr, typ uint64, at point, flags uint64, stamp float64,
		window, ctx, number, clicks uint64, pressure float32) uintptr
	sendOtherEvent func(class, sel uintptr, typ uint64, at point, flags uint64, stamp float64,
		window, ctx, subtype, data1, data2 uint64) uintptr
	// names guards classes and sels, for the clipboard's calls, which
	// come from any goroutine.
	names                        sync.Mutex
	classes, sels                map[string]uintptr
	app, pastDate, futureDate    uintptr
	mode                         uintptr
	colorSpace                   unsafe.Pointer
	bitmapContext                func(data unsafe.Pointer, width, height, bits, rowBytes uint64, space unsafe.Pointer, info uint32) unsafe.Pointer
	contextData, contextImg      func(ctx unsafe.Pointer) unsafe.Pointer
	contextRowBytes              func(ctx unsafe.Pointer) uint64
	contextRelease, imageRelease func(unsafe.Pointer) cfunc.Void
}

// loadCocoa loads what the package calls and sets the app up, on the
// main thread.
func loadCocoa() error {
	if cocoa.loaded {
		return cocoa.err
	}
	cocoa.loaded = true
	cocoa.err = func() error {
		if err := loadRuntime(); err != nil {
			return err
		}
		defer newPool().drain()
		cocoa.app = send(class("NSApplication"), "sharedApplication")
		// A regular app, with a Dock icon, which gets the keyboard.
		send(cocoa.app, "setActivationPolicy:", 0)
		send(cocoa.app, "finishLaunching")
		cocoa.pastDate = send(send(class("NSDate"), "distantPast"), "retain")
		cocoa.futureDate = send(send(class("NSDate"), "distantFuture"), "retain")
		cocoa.mode = send(nsString("kCFRunLoopDefaultMode"), "retain")
		return nil
	}()
	return cocoa.err
}

// loadRuntime loads the Objective-C runtime, AppKit, and the functions the
// package calls, once, from any goroutine: the clipboard needs no more.
func loadRuntime() error {
	cocoa.runtime.Do(func() { cocoa.runtimeErr = loadFuncs() })
	return cocoa.runtimeErr
}

func loadFuncs() error {
	objc, err := cfunc.Open("/usr/lib/libobjc.A.dylib")
	if err != nil {
		return err
	}
	for _, fw := range []string{"AppKit", "QuartzCore"} {
		if _, err := cfunc.Open("/System/Library/Frameworks/" + fw + ".framework/" + fw); err != nil {
			return err
		}
	}
	cg, err := cfunc.Open("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	if err != nil {
		return err
	}
	srgb, err := cg.Symbol("kCGColorSpaceSRGB")
	if err != nil {
		return err
	}
	var createSpace func(name unsafe.Pointer) unsafe.Pointer
	if err := bindC(func() {
		cocoa.getClass = cfunc.Fn1[uintptr, *byte](objc, "objc_getClass")
		cocoa.selRegister = cfunc.Fn1[uintptr, *byte](objc, "sel_registerName")
		cocoa.getObjClass = cfunc.Fn1[uintptr, uintptr](objc, "object_getClass")
		cocoa.setObjClass = cfunc.Fn2[uintptr, uintptr, uintptr](objc, "object_setClass")
		cocoa.allocClass = cfunc.Fn3[uintptr, uintptr, *byte, uint64](objc, "objc_allocateClassPair")
		cocoa.addMethod = cfunc.Fn4[uint8, uintptr, uintptr, unsafe.Pointer, *byte](objc, "class_addMethod")
		cocoa.registerClass = cfunc.Fn1[cfunc.Void, uintptr](objc, "objc_registerClassPair")
		const name = "objc_msgSend"
		msg, err := objc.Symbol(name)
		if err != nil {
			panic(err)
		}
		type u = uintptr
		cocoa.send0 = cfunc.Fn2At[u, u, u](msg, name)
		cocoa.send1 = cfunc.Fn3At[u, u, u, u](msg, name)
		cocoa.send2 = cfunc.Fn4At[u, u, u, u, u](msg, name)
		cocoa.send3 = cfunc.Fn5At[u, u, u, u, u, u](msg, name)
		cocoa.send4 = cfunc.Fn6At[u, u, u, u, u, u, u](msg, name)
		cocoa.send5 = cfunc.Fn7At[u, u, u, u, u, u, u, u](msg, name)
		cocoa.sendStr = cfunc.Fn2At[*byte, u, u](msg, name)
		cocoa.sendF = cfunc.Fn3At[u, u, u, float64](msg, name)
		cocoa.sendRetF = cfunc.Fn2At[float64, u, u](msg, name)
		cocoa.sendPoint = cfunc.Fn2At[point, u, u](msg, name)
		cocoa.sendWithPoint = cfunc.Fn3At[cfunc.Void, u, u, point](msg, name)
		cocoa.sendInitRect = cfunc.Fn6At[u, u, u, rect, uint64, uint64, uint64](msg, name)
		cocoa.sendWithRect = cfunc.Fn4At[cfunc.Void, u, u, rect, uint64](msg, name)
		cocoa.sendMouseEvent = cfunc.Fn11At[u, u, u, uint64, point, uint64, float64, uint64, uint64, uint64, uint64, float32](msg, name)
		cocoa.sendOtherEvent = cfunc.Fn11At[u, u, u, uint64, point, uint64, float64, uint64, uint64, uint64, uint64, uint64](msg, name)
		// A rect is returned in memory on amd64, which objc_msgSend_stret
		// is for.
		if runtime.GOARCH == "amd64" {
			cocoa.sendRect = cfunc.Fn2[rect, u, u](objc, "objc_msgSend_stret")
		} else {
			cocoa.sendRect = cfunc.Fn2At[rect, u, u](msg, name)
		}
		cocoa.bitmapContext = cfunc.Fn7[unsafe.Pointer, unsafe.Pointer, uint64, uint64, uint64, uint64, unsafe.Pointer, uint32](cg, "CGBitmapContextCreate")
		cocoa.contextData = cfunc.Fn1[unsafe.Pointer, unsafe.Pointer](cg, "CGBitmapContextGetData")
		cocoa.contextRowBytes = cfunc.Fn1[uint64, unsafe.Pointer](cg, "CGBitmapContextGetBytesPerRow")
		cocoa.contextImg = cfunc.Fn1[unsafe.Pointer, unsafe.Pointer](cg, "CGBitmapContextCreateImage")
		cocoa.contextRelease = cfunc.Fn1[cfunc.Void, unsafe.Pointer](cg, "CGContextRelease")
		cocoa.imageRelease = cfunc.Fn1[cfunc.Void, unsafe.Pointer](cg, "CGImageRelease")
		createSpace = cfunc.Fn1[unsafe.Pointer, unsafe.Pointer](cg, "CGColorSpaceCreateWithName")
	}); err != nil {
		return err
	}
	cocoa.colorSpace = createSpace(*(*unsafe.Pointer)(srgb))
	if cocoa.colorSpace == nil {
		return errors.New("window: no sRGB color space")
	}
	cocoa.classes, cocoa.sels = map[string]uintptr{}, map[string]uintptr{}
	return nil
}

func cstring(s string) []byte { return append([]byte(s), 0) }

func class(name string) uintptr {
	cocoa.names.Lock()
	defer cocoa.names.Unlock()
	c, ok := cocoa.classes[name]
	if !ok {
		c = cocoa.getClass(&cstring(name)[0])
		cocoa.classes[name] = c
	}
	return c
}

func sel(name string) uintptr {
	cocoa.names.Lock()
	defer cocoa.names.Unlock()
	s, ok := cocoa.sels[name]
	if !ok {
		s = cocoa.selRegister(&cstring(name)[0])
		cocoa.sels[name] = s
	}
	return s
}

// An autoreleasePool is an NSAutoreleasePool, its goroutine kept on the
// thread it was made on until it is drained: the runtime keeps a stack of
// pools for each thread, and one drained on another thread, or out of
// turn with one another goroutine made there, crashes the process.
type autoreleasePool uintptr

// newPool makes a pool for the calling goroutine, on any thread, for
// defer newPool().drain().
func newPool() autoreleasePool {
	runtime.LockOSThread()
	return autoreleasePool(send(class("NSAutoreleasePool"), "new"))
}

func (p autoreleasePool) drain() {
	send(uintptr(p), "drain")
	runtime.UnlockOSThread()
}

// onThread runs fn in a pool of its own, for the calls that come from any
// goroutine.
func onThread(fn func()) {
	defer newPool().drain()
	fn()
}

// send sends the message selector to obj with integer or pointer args.
func send(obj uintptr, selector string, args ...uintptr) uintptr {
	s := sel(selector)
	switch a := args; len(a) {
	case 0:
		return cocoa.send0(obj, s)
	case 1:
		return cocoa.send1(obj, s, a[0])
	case 2:
		return cocoa.send2(obj, s, a[0], a[1])
	case 3:
		return cocoa.send3(obj, s, a[0], a[1], a[2])
	case 4:
		return cocoa.send4(obj, s, a[0], a[1], a[2], a[3])
	default:
		return cocoa.send5(obj, s, a[0], a[1], a[2], a[3], a[4])
	}
}

func sendBool(obj uintptr, selector string) bool { return send(obj, selector)&0xff != 0 }

func sendFloat(obj uintptr, selector string) float64 {
	return cocoa.sendRetF(obj, sel(selector))
}

func sendPoint(obj uintptr, selector string) point {
	return cocoa.sendPoint(obj, sel(selector))
}

func sendWithPoint(obj uintptr, selector string, p point) {
	cocoa.sendWithPoint(obj, sel(selector), p)
}

func sendRect(obj uintptr, selector string) rect {
	return cocoa.sendRect(obj, sel(selector))
}

// nsString is s as an autoreleased NSString.
func nsString(s string) uintptr {
	b := cstring(s)
	str := send(class("NSString"), "stringWithUTF8String:", uintptr(unsafe.Pointer(&b[0])))
	runtime.KeepAlive(b)
	return str
}

// goString is NSString s as a Go string.
func goString(s uintptr) string {
	if s == 0 {
		return ""
	}
	p := cocoa.sendStr(s, sel("UTF8String"))
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

type cocoaWindow struct {
	win, view uintptr
	// metal is the CAMetalLayer a GPU draws the view with, once it does.
	metal        uintptr
	w, h         int
	key, inside  bool
	closed       bool
	hidden       bool
	pending      []Event
	lastX, lastY float64
	// fullOn is the window asked to be fullscreen, fullShown it shown so.
	fullOn, fullShown bool
	// at is where the window was last, known once it is.
	at      [2]int
	atKnown bool
	// menu is the window's menu bar, if it has one.
	menu uintptr
	// down is the main button's last NSEvent pressing it, retained, for
	// a move, and sizing the resize the window does as the pointer moves.
	down   uintptr
	sizing *cocoaSizing
	// frameless is the window opened so, and moving it made movable for
	// a move, until the button is released.
	frameless, moving bool
	// outOps are the operations the drag out of the window allows, while
	// one is under way.
	outOps uint64
}

// cocoaSizing is a resize from edge, which the pointer started at mouse,
// in screen coordinates, with the window's frame then frame, around a
// content view of size content.
type cocoaSizing struct {
	edge           Edge
	mouse, content point
	frame          rect
}

func openCocoa(opt Options) (*cocoaWindow, error) {
	if err := loadCocoa(); err != nil {
		return nil, err
	}
	title, width, height := opt.Title, opt.Width, opt.Height
	defer newPool().drain()
	r := rect{Size: point{float64(width), float64(height)}}
	// Titled, closable, miniaturizable and resizable, buffered; frameless,
	// with the content view under the title bar too.
	style := uint64(15)
	if opt.Frameless {
		style |= 1 << 15
	}
	win := cocoa.sendInitRect(send(class("NSWindow"), "alloc"), sel("initWithContentRect:styleMask:backing:defer:"), r, style, 2, 0)
	if win == 0 {
		return nil, errors.New("window: AppKit made no window")
	}
	w := &cocoaWindow{win: win, w: width, h: height, frameless: opt.Frameless}
	if opt.Frameless {
		// A title bar not seen, with no title or buttons, which moves the
		// window only as the program has it.
		send(win, "setTitlebarAppearsTransparent:", 1)
		send(win, "setTitleVisibility:", 1)
		for b := range uintptr(3) {
			send(send(win, "standardWindowButton:", b), "setHidden:", 1)
		}
		send(win, "setMovable:", 0)
		sendWithPoint(win, "setContentSize:", point{float64(width), float64(height)})
	}
	send(win, "setReleasedWhenClosed:", 0)
	send(win, "setAcceptsMouseMovedEvents:", 1)
	send(win, "setBackgroundColor:", send(class("NSColor"), "whiteColor"))
	send(win, "setTitle:", nsString(title))
	// NSWindowCollectionBehaviorFullScreenPrimary: fullscreen in a space
	// of its own.
	send(win, "setCollectionBehavior:", send(win, "collectionBehavior")|1<<7)
	w.view = send(win, "contentView")
	send(w.view, "setWantsLayer:", 1)
	w.askToClose()
	w.acceptDrops()
	send(win, "center")
	send(win, "makeKeyAndOrderFront:", 0)
	send(cocoa.app, "activateIgnoringOtherApps:", 1)
	w.pending = append(w.pending, Event{Kind: Expose})
	return w, nil
}

func (w *cocoaWindow) poll(timeout time.Duration, into []Event) []Event {
	defer newPool().drain()
	runMainJobs()
	into = append(into, w.pending...)
	w.pending = w.pending[:0]
	if w.closed {
		return append(into, Event{Kind: Closed})
	}
	if len(into) == 0 && timeout != 0 && !cocoaPending() {
		until := cocoa.futureDate
		if timeout > 0 {
			until = cocoa.sendF(class("NSDate"), sel("dateWithTimeIntervalSinceNow:"), timeout.Seconds())
		}
		if e := nextEvent(until); e != 0 {
			into = w.route(e, into)
		}
	}
	for e := nextEvent(cocoa.pastDate); e != 0; e = nextEvent(cocoa.pastDate) {
		into = w.route(e, into)
	}
	runMainJobs()
	into = append(into, w.pending...)
	w.pending = w.pending[:0]
	return w.check(into)
}

// route has the window e is for translate it: w into into, another into
// its pending, for its poll. Those for no window of the package's, as the
// mouse leaving, are w's.
func (w *cocoaWindow) route(e uintptr, into []Event) []Event {
	if o := closing.windows[send(e, "window")]; o != nil && o != w {
		o.pending = o.event(e, o.pending)
		return into
	}
	return w.event(e, into)
}

// cocoaPending is whether a window has events routed to it its poll has
// yet to return.
func cocoaPending() bool {
	for _, w := range closing.windows {
		if len(w.pending) > 0 {
			return true
		}
	}
	return false
}

func nextEvent(until uintptr) uintptr {
	const all = ^uintptr(0)
	return send(cocoa.app, "nextEventMatchingMask:untilDate:inMode:dequeue:", all, until, cocoa.mode, 1)
}

// check adds the events for what changed about the window outside its
// events: its size, whether it has the keyboard and whether it was closed.
func (w *cocoaWindow) check(into []Event) []Event {
	if w.moving && send(class("NSEvent"), "pressedMouseButtons")&1 == 0 {
		w.moving = false
		send(w.win, "setMovable:", 0)
	}
	b := sendRect(w.view, "bounds")
	if width, height := int(b.Size.X), int(b.Size.Y); width != w.w || height != w.h {
		w.w, w.h = width, height
		into = append(into, Event{Kind: Resize, Width: width, Height: height}, Event{Kind: Expose})
	}
	if full := w.inFullscreen(); full != w.fullShown {
		w.fullShown = full
		if !full && w.fullOn {
			w.fullOn = false
			into = append(into, Event{Kind: Windowed})
		}
	}
	if key := sendBool(w.win, "isKeyWindow"); key != w.key {
		w.key = key
		if key && w.menu != 0 {
			send(cocoa.app, "setMainMenu:", w.menu)
		}
		k := Blur
		if key {
			k = Focus
		}
		into = append(into, Event{Kind: k})
	}
	if !w.closed && !sendBool(w.win, "isVisible") && !sendBool(w.win, "isMiniaturized") {
		w.closed = true
		into = append(into, Event{Kind: Closed})
	}
	if x, y, _ := w.position(); !w.closed && !sendBool(w.win, "isMiniaturized") && (!w.atKnown || [2]int{x, y} != w.at) {
		w.at, w.atKnown = [2]int{x, y}, true
		into = append(into, Event{Kind: Move, X: float64(x), Y: float64(y)})
	}
	// Minimized, covered, or on another space, the window's occlusion
	// state lacks NSWindowOcclusionStateVisible.
	if hidden := send(w.win, "occlusionState")&(1<<1) == 0; !w.closed && hidden != w.hidden {
		w.hidden = hidden
		k := Visible
		if hidden {
			k = Hidden
		}
		into = append(into, Event{Kind: k})
	}
	return into
}

// event adds the events NSEvent e makes to into, and passes e on to AppKit
// unless it is a key's, which AppKit would beep at with no one to take it.
func (w *cocoaWindow) event(e uintptr, into []Event) []Event {
	t := send(e, "type")
	if t != 10 && t != 11 && t != 12 {
		send(cocoa.app, "sendEvent:", e)
	}
	flags := uint64(send(e, "modifierFlags"))
	m := macMods(flags)
	switch t {
	case 1, 2, 3, 4, 25, 26, 5, 6, 7, 27, 22:
		x, y, in := w.mouse(e)
		switch {
		case t == 1 && in:
			if w.down != 0 {
				send(w.down, "release")
			}
			w.down = send(e, "retain")
		case t == 6 && w.sizing != nil:
			w.resizeTo(sendPoint(class("NSEvent"), "mouseLocation"))
		case t == 2:
			w.sizing = nil
		}
		switch t {
		case 5:
			if in {
				w.inside = true
				return append(into, Event{Kind: MouseMove, X: x, Y: y, Mods: m})
			}
			if w.inside {
				w.inside = false
				return append(into, Event{Kind: MouseLeave})
			}
		case 6, 7, 27:
			return append(into, Event{Kind: MouseMove, X: x, Y: y, Mods: m})
		case 22:
			if !in {
				return into
			}
			dx, dy := sendFloat(e, "scrollingDeltaX"), sendFloat(e, "scrollingDeltaY")
			precise := sendBool(e, "hasPreciseScrollingDeltas")
			if !precise {
				// Chrome on macOS scrolls 40 px a line.
				dx, dy = 40*dx, 40*dy
			}
			return append(into, Event{Kind: Wheel, X: x, Y: y, DX: -dx, DY: -dy, Precise: precise, Mods: m})
		default:
			button := 0
			switch t {
			case 3, 4:
				button = 2
			case 25, 26:
				button = map[uintptr]int{2: 1, 3: 3, 4: 4}[send(e, "buttonNumber")]
				if button == 0 {
					return into
				}
			}
			kind := MouseUp
			if t == 1 || t == 3 || t == 25 {
				if !in {
					return into
				}
				kind = MouseDown
			}
			return append(into, Event{Kind: kind, X: x, Y: y, Button: button, Mods: m})
		}
	case 10, 11:
		code := uint16(send(e, "keyCode"))
		chars := "characters"
		if m.Ctrl || m.Meta {
			chars = "charactersIgnoringModifiers"
		}
		kind := KeyDown
		if t == 11 {
			kind = KeyUp
		}
		return append(into, Event{Kind: kind, Key: macKey(code, goString(send(e, chars))), Code: macCodes[code], Mods: m})
	case 12:
		code := uint16(send(e, "keyCode"))
		down, ok := macModifierDown(code, flags)
		if !ok {
			return into
		}
		kind := KeyUp
		if down {
			kind = KeyDown
		}
		return append(into, Event{Kind: kind, Key: macNamedKeys[code], Code: macCodes[code], Mods: m})
	}
	return into
}

// mouse is where mouse event e happened in the window, from its top left
// corner, and whether that is inside it.
func (w *cocoaWindow) mouse(e uintptr) (x, y float64, in bool) {
	if send(e, "window") != w.win {
		return w.lastX, w.lastY, false
	}
	p := sendPoint(e, "locationInWindow")
	x, y = p.X, float64(w.h)-p.Y
	w.lastX, w.lastY = x, y
	return x, y, x >= 0 && y >= 0 && x < float64(w.w) && y < float64(w.h)
}

func (w *cocoaWindow) show(img *image.RGBA, at image.Point) error {
	ww, wh := w.w, w.h
	if ww <= 0 || wh <= 0 {
		return nil
	}
	defer newPool().drain()
	// RGB with the fourth byte skipped.
	const info = 5
	ctx := cocoa.bitmapContext(nil, uint64(ww), uint64(wh), 8, uint64(4*ww), cocoa.colorSpace, info)
	if ctx == nil {
		return errors.New("window: no bitmap context")
	}
	defer cocoa.contextRelease(ctx)
	data := cocoa.contextData(ctx)
	stride := int(cocoa.contextRowBytes(ctx))
	dst := unsafe.Slice((*byte)(data), stride*wh)
	for i := range dst {
		dst[i] = 0xff
	}
	r := image.Rect(at.X, at.Y, at.X+ww, at.Y+wh).Intersect(img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(dst[(y-at.Y)*stride+4*(r.Min.X-at.X):], img.Pix[img.PixOffset(r.Min.X, y):img.PixOffset(r.Max.X, y)])
	}
	cgImg := cocoa.contextImg(ctx)
	if cgImg == nil {
		return errors.New("window: no image")
	}
	defer cocoa.imageRelease(cgImg)
	tx := class("CATransaction")
	send(tx, "begin")
	send(tx, "setDisableActions:", 1)
	send(send(w.view, "layer"), "setContents:", uintptr(cgImg))
	send(tx, "commit")
	return nil
}

func (w *cocoaWindow) setTitle(title string) error {
	defer newPool().drain()
	send(w.win, "setTitle:", nsString(title))
	return nil
}

// setIcon sets the app's icon, which the Dock shows, as all its windows
// share it, or gives it back its own for nil. It is drawn at most
// dockIcon px across, the size the Dock magnifies it to on a Retina
// display, so a larger one is scaled down to that before it is encoded.
func (w *cocoaWindow) setIcon(img *image.NRGBA) error {
	defer newPool().drain()
	if img == nil {
		send(cocoa.app, "setApplicationIconImage:", 0)
		return nil
	}
	if s := max(img.Rect.Dx(), img.Rect.Dy()); s > dockIcon {
		img = scaleIcon(img, img.Rect.Dx()*dockIcon/s, img.Rect.Dy()*dockIcon/s)
	}
	ns, err := nsImage(img)
	if err != nil {
		return err
	}
	send(cocoa.app, "setApplicationIconImage:", ns)
	send(ns, "release")
	return nil
}

// dockIcon is the most px across the Dock draws the app's icon: 256 pt,
// its largest magnification, at 2 px a point.
const dockIcon = 512

// macCursors are the NSCursor class methods giving the cursors shown for
// CSS cursor keywords.
var macCursors = map[string]string{
	"default": "arrowCursor", "pointer": "pointingHandCursor", "text": "IBeamCursor",
	"vertical-text": "IBeamCursorForVerticalLayout", "crosshair": "crosshairCursor", "cell": "crosshairCursor",
	"grab": "openHandCursor", "grabbing": "closedHandCursor", "move": "openHandCursor", "all-scroll": "openHandCursor",
	"not-allowed": "operationNotAllowedCursor", "no-drop": "operationNotAllowedCursor", "copy": "dragCopyCursor",
	"alias": "dragLinkCursor", "context-menu": "contextualMenuCursor", "col-resize": "resizeLeftRightCursor",
	"ew-resize": "resizeLeftRightCursor", "e-resize": "resizeRightCursor", "w-resize": "resizeLeftCursor",
	"row-resize": "resizeUpDownCursor", "ns-resize": "resizeUpDownCursor", "n-resize": "resizeUpCursor",
	"s-resize": "resizeDownCursor",
}

// setFullscreen shows the window fullscreen in a space of its own, as
// AppKit does, or as it was.
func (w *cocoaWindow) setFullscreen(on bool) error {
	if on == w.fullOn {
		return nil
	}
	w.fullOn = on
	if on != w.inFullscreen() {
		send(w.win, "toggleFullScreen:", 0)
	}
	return nil
}

// inFullscreen reports whether the window's style has
// NSWindowStyleMaskFullScreen.
func (w *cocoaWindow) inFullscreen() bool { return send(w.win, "styleMask")&(1<<14) != 0 }

func (w *cocoaWindow) setCursor(c string) error {
	name, ok := macCursors[c]
	if !ok {
		name = "arrowCursor"
	}
	send(send(class("NSCursor"), name), "set")
	return nil
}

func (w *cocoaWindow) size() (width, height int) { return w.w, w.h }

func (w *cocoaWindow) setSize(width, height int) error {
	if !w.inFullscreen() {
		sendWithPoint(w.win, "setContentSize:", point{float64(width), float64(height)})
	}
	return nil
}

func (w *cocoaWindow) setSizeLimits(min, max [2]int) error {
	most := func(n int) float64 {
		if n <= 0 {
			return math.MaxFloat32
		}
		return float64(n)
	}
	sendWithPoint(w.win, "setContentMinSize:", point{float64(min[0]), float64(min[1])})
	sendWithPoint(w.win, "setContentMaxSize:", point{most(max[0]), most(max[1])})
	return nil
}

// mainHeight is the height of the main screen, whose bottom left corner
// AppKit's screen coordinates go up from.
func mainHeight() float64 {
	return sendRect(send(send(class("NSScreen"), "screens"), "objectAtIndex:", 0), "frame").Size.Y
}

func (w *cocoaWindow) position() (x, y int, err error) {
	f := sendRect(w.win, "frame")
	return int(math.Round(f.Origin.X)), int(math.Round(mainHeight() - f.Origin.Y - f.Size.Y)), nil
}

func (w *cocoaWindow) setPosition(x, y int) error {
	sendWithPoint(w.win, "setFrameTopLeftPoint:", point{float64(x), mainHeight() - float64(y)})
	return nil
}

func (w *cocoaWindow) center() error {
	send(w.win, "center")
	return nil
}

// drag has AppKit move the window from the main button's press, while
// it is held; AppKit has no resize to start, so the window resizes
// itself as the button's drags come.
func (w *cocoaWindow) dialogOwner() uintptr { return w.win }

func (w *cocoaWindow) drag(edge Edge) error {
	if send(class("NSEvent"), "pressedMouseButtons")&1 == 0 || w.down == 0 {
		return nil
	}
	if edge == 0 {
		// A frameless window, which its title bar does not move, is
		// movable while the button is held.
		if w.frameless {
			send(w.win, "setMovable:", 1)
			w.moving = true
		}
		send(w.win, "performWindowDragWithEvent:", w.down)
		return nil
	}
	w.sizing = &cocoaSizing{edge: edge, mouse: sendPoint(class("NSEvent"), "mouseLocation"),
		content: point{float64(w.w), float64(w.h)}, frame: sendRect(w.win, "frame")}
	return nil
}

// resizeTo resizes the window from the sizing's edge as far as the
// pointer moved, to at, its opposite edges staying, within its bounds.
func (w *cocoaWindow) resizeTo(at point) {
	s := w.sizing
	dx, dy := at.X-s.mouse.X, at.Y-s.mouse.Y
	f := s.frame
	extra := point{f.Size.X - s.content.X, f.Size.Y - s.content.Y}
	least, most := sendPoint(w.win, "contentMinSize"), sendPoint(w.win, "contentMaxSize")
	fit := func(n, lo, hi, extra float64) float64 { return max(min(n-extra, hi), lo, 1) + extra }
	width, height := f.Size.X, f.Size.Y
	switch {
	case s.edge&EdgeRight != 0:
		width = fit(f.Size.X+dx, least.X, most.X, extra.X)
	case s.edge&EdgeLeft != 0:
		width = fit(f.Size.X-dx, least.X, most.X, extra.X)
	}
	// AppKit's y goes up the screen.
	switch {
	case s.edge&EdgeTop != 0:
		height = fit(f.Size.Y+dy, least.Y, most.Y, extra.Y)
	case s.edge&EdgeBottom != 0:
		height = fit(f.Size.Y-dy, least.Y, most.Y, extra.Y)
	}
	r := rect{Origin: f.Origin, Size: point{width, height}}
	if s.edge&EdgeLeft != 0 {
		r.Origin.X = f.Origin.X + f.Size.X - width
	}
	if s.edge&EdgeBottom != 0 {
		r.Origin.Y = f.Origin.Y + f.Size.Y - height
	}
	cocoa.sendWithRect(w.win, sel("setFrame:display:"), r, 1)
}

// closing is how the windows ask to close: their delegate, whose
// windowShouldClose: queues a Close and keeps them open. A delegate
// rather than a class of their own, as the drop views have, since AppKit
// observes windows by changing their class.
var closing struct {
	delegate uintptr
	windows  map[uintptr]*cocoaWindow
}

// askToClose has the window's close button, and Command-W, queue a Close
// rather than close it.
func (w *cocoaWindow) askToClose() {
	if closing.delegate == 0 {
		c := cocoa.allocClass(class("NSObject"), &cstring("AvridWindowDelegate")[0], 0)
		if c == 0 {
			return
		}
		types := "c@:@"
		if runtime.GOARCH == "arm64" {
			types = "B@:@"
		}
		cocoa.addMethod(c, sel("windowShouldClose:"), cfunc.Callback3(shouldClose), &cstring(types)[0])
		cocoa.registerClass(c)
		closing.delegate, closing.windows = send(c, "new"), map[uintptr]*cocoaWindow{}
	}
	send(w.win, "setDelegate:", closing.delegate)
	closing.windows[w.win] = w
}

func shouldClose(_, _, sender uintptr) uintptr {
	if w := closing.windows[sender]; w != nil {
		w.pending = append(w.pending, Event{Kind: Close})
		wake()
	}
	return 0
}

func (w *cocoaWindow) wake() { wake() }

func (w *cocoaWindow) close() error {
	if w.down != 0 {
		send(w.down, "release")
		w.down = 0
	}
	w.sizing = nil
	w.dropMenu()
	delete(dnd.views, w.view)
	delete(closing.windows, w.win)
	if w.win != 0 {
		send(w.win, "setDelegate:", 0)
		send(w.win, "close")
		send(w.win, "release")
		w.win, w.closed = 0, true
	}
	if w.metal != 0 {
		send(w.metal, "release")
		w.metal = 0
	}
	return nil
}

// handle gives the view a CAMetalLayer of its own for a GPU to draw.
func (w *cocoaWindow) handle() (Handle, error) {
	if w.closed {
		return Handle{}, errors.New("window: closed")
	}
	if w.metal == 0 {
		defer newPool().drain()
		l := send(class("CAMetalLayer"), "layer")
		if l == 0 {
			return Handle{}, errors.New("window: no CAMetalLayer")
		}
		w.metal = send(l, "retain")
		send(w.view, "setLayer:", w.metal)
		send(w.view, "setWantsLayer:", 1)
	}
	return Handle{Kind: Metal, Window: w.metal}, nil
}
