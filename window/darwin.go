//go:build darwin

package window

import (
	"errors"
	"image"
	"math"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
	"github.com/go-webgpu/goffi/types"
)

// AppKit delivers events only to the main thread, which init, running
// on it, keeps for the main goroutine.
func init() { runtime.LockOSThread() }

func open(title string, width, height int) (backend, error) { return openCocoa(title, width, height) }

var (
	f32T   = types.FloatTypeDescriptor
	pointT = &types.TypeDescriptor{Kind: types.StructType, Members: []*types.TypeDescriptor{f64T, f64T}}
	rectT  = &types.TypeDescriptor{Kind: types.StructType, Members: []*types.TypeDescriptor{pointT, pointT}}
)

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

	getClass, selRegister *cfunc
	// The runtime's functions that make a class and change an object's.
	getObjClass, setObjClass, allocClass, addMethod, registerClass *cfunc
	// send[n] is objc_msgSend with n integer or pointer arguments.
	send                       [6]*cfunc
	sendF, sendRetF, sendPoint *cfunc
	// sendWithPoint sends a point or a size.
	sendWithPoint          *cfunc
	sendRect, sendInitRect *cfunc
	sendMouseEvent         *cfunc
	sendOtherEvent         *cfunc
	// names guards classes and sels, for the clipboard's calls, which
	// come from any goroutine.
	names                        sync.Mutex
	classes, sels                map[string]uintptr
	app, pastDate, futureDate    uintptr
	mode                         uintptr
	colorSpace                   unsafe.Pointer
	bitmapContext, contextData   *cfunc
	contextRowBytes, contextImg  *cfunc
	contextRelease, imageRelease *cfunc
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
		pool := send(class("NSAutoreleasePool"), "new")
		defer send(pool, "drain")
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
	lib := ffi.LoadLibrary
	objc, err := lib("/usr/lib/libobjc.A.dylib")
	if err != nil {
		return err
	}
	for _, fw := range []string{"AppKit", "QuartzCore"} {
		if _, err := lib("/System/Library/Frameworks/" + fw + ".framework/" + fw); err != nil {
			return err
		}
	}
	cg, err := lib("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	if err != nil {
		return err
	}
	sym := func(lib unsafe.Pointer, name string) unsafe.Pointer {
		p, e := ffi.GetSymbol(lib, name)
		if e != nil && err == nil {
			err = e
		}
		return p
	}
	cocoa.getClass = newCfunc(sym(objc, "objc_getClass"), ptrT, ptrT)
	cocoa.selRegister = newCfunc(sym(objc, "sel_registerName"), ptrT, ptrT)
	msg := sym(objc, "objc_msgSend")
	for n := range cocoa.send {
		args := []*types.TypeDescriptor{ptrT, ptrT}
		for range n {
			args = append(args, u64T)
		}
		cocoa.send[n] = newCfunc(msg, u64T, args...)
	}
	cocoa.sendF = newCfunc(msg, u64T, ptrT, ptrT, f64T)
	cocoa.sendRetF = newCfunc(msg, f64T, ptrT, ptrT)
	cocoa.sendPoint = newCfunc(msg, pointT, ptrT, ptrT)
	cocoa.sendWithPoint = newCfunc(msg, voidT, ptrT, ptrT, pointT)
	cocoa.sendInitRect = newCfunc(msg, u64T, ptrT, ptrT, rectT, u64T, u64T, u64T)
	cocoa.sendMouseEvent = newCfunc(msg, u64T, ptrT, ptrT, u64T, pointT, u64T, f64T, u64T, u64T, u64T, u64T, f32T)
	cocoa.sendOtherEvent = newCfunc(msg, u64T, ptrT, ptrT, u64T, pointT, u64T, f64T, u64T, u64T, u64T, u64T, u64T)
	cocoa.getObjClass = newCfunc(sym(objc, "object_getClass"), ptrT, ptrT)
	cocoa.setObjClass = newCfunc(sym(objc, "object_setClass"), ptrT, ptrT, ptrT)
	cocoa.allocClass = newCfunc(sym(objc, "objc_allocateClassPair"), ptrT, ptrT, ptrT, u64T)
	cocoa.addMethod = newCfunc(sym(objc, "class_addMethod"), u64T, ptrT, ptrT, ptrT, ptrT)
	cocoa.registerClass = newCfunc(sym(objc, "objc_registerClassPair"), voidT, ptrT)
	// A rect is returned in memory on amd64, which objc_msgSend_stret
	// is for.
	if runtime.GOARCH == "amd64" {
		cocoa.sendRect = newCfunc(sym(objc, "objc_msgSend_stret"), rectT, ptrT, ptrT)
	} else {
		cocoa.sendRect = newCfunc(msg, rectT, ptrT, ptrT)
	}
	cocoa.bitmapContext = newCfunc(sym(cg, "CGBitmapContextCreate"), ptrT, ptrT, u64T, u64T, u64T, u64T, ptrT, u32T)
	cocoa.contextData = newCfunc(sym(cg, "CGBitmapContextGetData"), ptrT, ptrT)
	cocoa.contextRowBytes = newCfunc(sym(cg, "CGBitmapContextGetBytesPerRow"), u64T, ptrT)
	cocoa.contextImg = newCfunc(sym(cg, "CGBitmapContextCreateImage"), ptrT, ptrT)
	cocoa.contextRelease = newCfunc(sym(cg, "CGContextRelease"), voidT, ptrT)
	cocoa.imageRelease = newCfunc(sym(cg, "CGImageRelease"), voidT, ptrT)
	srgb := sym(cg, "kCGColorSpaceSRGB")
	createSpace := sym(cg, "CGColorSpaceCreateWithName")
	if err != nil {
		return err
	}
	name := *(*unsafe.Pointer)(srgb)
	newCfunc(createSpace, ptrT, ptrT).call(unsafe.Pointer(&cocoa.colorSpace), unsafe.Pointer(&name))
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
		b := cstring(name)
		p := unsafe.Pointer(&b[0])
		cocoa.getClass.call(unsafe.Pointer(&c), unsafe.Pointer(&p))
		cocoa.classes[name] = c
	}
	return c
}

func sel(name string) uintptr {
	cocoa.names.Lock()
	defer cocoa.names.Unlock()
	s, ok := cocoa.sels[name]
	if !ok {
		b := cstring(name)
		p := unsafe.Pointer(&b[0])
		cocoa.selRegister.call(unsafe.Pointer(&s), unsafe.Pointer(&p))
		cocoa.sels[name] = s
	}
	return s
}

// send sends the message selector to obj with integer or pointer args.
func send(obj uintptr, selector string, args ...uintptr) uintptr {
	s := sel(selector)
	ptrs := make([]unsafe.Pointer, 2+len(args))
	ptrs[0], ptrs[1] = unsafe.Pointer(&obj), unsafe.Pointer(&s)
	for i := range args {
		ptrs[2+i] = unsafe.Pointer(&args[i])
	}
	var ret uintptr
	cocoa.send[len(args)].call(unsafe.Pointer(&ret), ptrs...)
	return ret
}

func sendBool(obj uintptr, selector string) bool { return send(obj, selector)&0xff != 0 }

func sendFloat(obj uintptr, selector string) float64 {
	s := sel(selector)
	var ret float64
	cocoa.sendRetF.call(unsafe.Pointer(&ret), unsafe.Pointer(&obj), unsafe.Pointer(&s))
	return ret
}

func sendPoint(obj uintptr, selector string) point {
	s := sel(selector)
	var ret point
	cocoa.sendPoint.call(unsafe.Pointer(&ret), unsafe.Pointer(&obj), unsafe.Pointer(&s))
	return ret
}

func sendWithPoint(obj uintptr, selector string, p point) {
	s := sel(selector)
	cocoa.sendWithPoint.call(nil, unsafe.Pointer(&obj), unsafe.Pointer(&s), unsafe.Pointer(&p))
}

func sendRect(obj uintptr, selector string) rect {
	s := sel(selector)
	var ret rect
	cocoa.sendRect.call(unsafe.Pointer(&ret), unsafe.Pointer(&obj), unsafe.Pointer(&s))
	return ret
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
	obj, selector := s, sel("UTF8String")
	var p *byte
	cocoa.send[0].call(unsafe.Pointer(&p), unsafe.Pointer(&obj), unsafe.Pointer(&selector))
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
}

func openCocoa(title string, width, height int) (*cocoaWindow, error) {
	if err := loadCocoa(); err != nil {
		return nil, err
	}
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	win := send(class("NSWindow"), "alloc")
	s := sel("initWithContentRect:styleMask:backing:defer:")
	r := rect{Size: point{float64(width), float64(height)}}
	// Titled, closable, miniaturizable and resizable, buffered.
	style, backing, deferred := uint64(15), uint64(2), uint64(0)
	cocoa.sendInitRect.call(unsafe.Pointer(&win), unsafe.Pointer(&win), unsafe.Pointer(&s), unsafe.Pointer(&r),
		unsafe.Pointer(&style), unsafe.Pointer(&backing), unsafe.Pointer(&deferred))
	if win == 0 {
		return nil, errors.New("window: AppKit made no window")
	}
	w := &cocoaWindow{win: win, w: width, h: height}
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
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	into = append(into, w.pending...)
	w.pending = w.pending[:0]
	if w.closed {
		return append(into, Event{Kind: Closed})
	}
	if len(into) == 0 && timeout != 0 && !cocoaPending() {
		until := cocoa.futureDate
		if timeout > 0 {
			c, s, secs := class("NSDate"), sel("dateWithTimeIntervalSinceNow:"), timeout.Seconds()
			cocoa.sendF.call(unsafe.Pointer(&until), unsafe.Pointer(&c), unsafe.Pointer(&s), unsafe.Pointer(&secs))
		}
		if e := nextEvent(until); e != 0 {
			into = w.route(e, into)
		}
	}
	for e := nextEvent(cocoa.pastDate); e != 0; e = nextEvent(cocoa.pastDate) {
		into = w.route(e, into)
	}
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
			if !sendBool(e, "hasPreciseScrollingDeltas") {
				// Chrome on macOS scrolls 40 px a line.
				dx, dy = 40*dx, 40*dy
			}
			return append(into, Event{Kind: Wheel, X: x, Y: y, DX: -dx, DY: -dy, Mods: m})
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
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	var ctx, nilData unsafe.Pointer
	width, height, bits, rowBytes := uint64(ww), uint64(wh), uint64(8), uint64(4*ww)
	// RGB with the fourth byte skipped.
	info := uint32(5)
	cocoa.bitmapContext.call(unsafe.Pointer(&ctx), unsafe.Pointer(&nilData), unsafe.Pointer(&width),
		unsafe.Pointer(&height), unsafe.Pointer(&bits), unsafe.Pointer(&rowBytes),
		unsafe.Pointer(&cocoa.colorSpace), unsafe.Pointer(&info))
	if ctx == nil {
		return errors.New("window: no bitmap context")
	}
	defer cocoa.contextRelease.call(nil, unsafe.Pointer(&ctx))
	var data unsafe.Pointer
	cocoa.contextData.call(unsafe.Pointer(&data), unsafe.Pointer(&ctx))
	cocoa.contextRowBytes.call(unsafe.Pointer(&rowBytes), unsafe.Pointer(&ctx))
	stride := int(rowBytes)
	dst := unsafe.Slice((*byte)(data), stride*wh)
	for i := range dst {
		dst[i] = 0xff
	}
	r := image.Rect(at.X, at.Y, at.X+ww, at.Y+wh).Intersect(img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(dst[(y-at.Y)*stride+4*(r.Min.X-at.X):], img.Pix[img.PixOffset(r.Min.X, y):img.PixOffset(r.Max.X, y)])
	}
	var cgImg unsafe.Pointer
	cocoa.contextImg.call(unsafe.Pointer(&cgImg), unsafe.Pointer(&ctx))
	if cgImg == nil {
		return errors.New("window: no image")
	}
	defer cocoa.imageRelease.call(nil, unsafe.Pointer(&cgImg))
	tx := class("CATransaction")
	send(tx, "begin")
	send(tx, "setDisableActions:", 1)
	send(send(w.view, "layer"), "setContents:", uintptr(cgImg))
	send(tx, "commit")
	return nil
}

func (w *cocoaWindow) setTitle(title string) error {
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	send(w.win, "setTitle:", nsString(title))
	return nil
}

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
		name := cstring("AvridWindowDelegate")
		c := objc(cocoa.allocClass, class("NSObject"), uintptr(unsafe.Pointer(&name[0])), 0)
		runtime.KeepAlive(name)
		if c == 0 {
			return
		}
		types := "c@:@"
		if runtime.GOARCH == "arm64" {
			types = "B@:@"
		}
		t := cstring(types)
		objc(cocoa.addMethod, c, sel("windowShouldClose:"), ffi.NewCallback(shouldClose), uintptr(unsafe.Pointer(&t[0])))
		runtime.KeepAlive(t)
		objc(cocoa.registerClass, c)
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
		pool := send(class("NSAutoreleasePool"), "new")
		defer send(pool, "drain")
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
