//go:build windows

package host

import (
	"cmp"
	"errors"
	"image"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A thread's windows get their messages on that thread, which init,
// running on the main one, keeps for the main goroutine.
func init() { runtime.LockOSThread() }

func open(opt Options) (backend, error) { return openWin32(opt) }

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	getModuleHandle = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")

	registerClassEx   = user32.NewProc("RegisterClassExW")
	createWindowEx    = user32.NewProc("CreateWindowExW")
	defWindowProc     = user32.NewProc("DefWindowProcW")
	destroyWindow     = user32.NewProc("DestroyWindow")
	showWindow        = user32.NewProc("ShowWindow")
	peekMessage       = user32.NewProc("PeekMessageW")
	postMessage       = user32.NewProc("PostMessageW")
	translateMessage  = user32.NewProc("TranslateMessage")
	dispatchMessage   = user32.NewProc("DispatchMessageW")
	msgWait           = user32.NewProc("MsgWaitForMultipleObjects")
	adjustWindowRect  = user32.NewProc("AdjustWindowRectEx")
	setWindowText     = user32.NewProc("SetWindowTextW")
	sendMessage       = user32.NewProc("SendMessageW")
	loadCursor        = user32.NewProc("LoadCursorW")
	setCursor         = user32.NewProc("SetCursor")
	getDC             = user32.NewProc("GetDC")
	releaseDC         = user32.NewProc("ReleaseDC")
	beginPaint        = user32.NewProc("BeginPaint")
	endPaint          = user32.NewProc("EndPaint")
	trackMouseEvent   = user32.NewProc("TrackMouseEvent")
	setCapture        = user32.NewProc("SetCapture")
	releaseCapture    = user32.NewProc("ReleaseCapture")
	getKeyState       = user32.NewProc("GetKeyState")
	screenToClient    = user32.NewProc("ScreenToClient")
	getWindowLong     = user32.NewProc("GetWindowLongW")
	setWindowLong     = user32.NewProc("SetWindowLongW")
	getPlacement      = user32.NewProc("GetWindowPlacement")
	setPlacement      = user32.NewProc("SetWindowPlacement")
	setWindowPos      = user32.NewProc("SetWindowPos")
	getWindowRect     = user32.NewProc("GetWindowRect")
	monitorFromWindow = user32.NewProc("MonitorFromWindow")
	getMonitorInfo    = user32.NewProc("GetMonitorInfoW")
	isZoomed          = user32.NewProc("IsZoomed")
	setDIBitsToDevice = gdi32.NewProc("SetDIBitsToDevice")
	shell32           = windows.NewLazySystemDLL("shell32.dll")
	dragAcceptFiles   = shell32.NewProc("DragAcceptFiles")
	dragQueryFile     = shell32.NewProc("DragQueryFileW")
	dragQueryPoint    = shell32.NewProc("DragQueryPoint")
	dragFinish        = shell32.NewProc("DragFinish")
)

const (
	wmMove        = 0x0003
	wmSize        = 0x0005
	wmSetFocus    = 0x0007
	wmKillFocus   = 0x0008
	wmPaint       = 0x000f
	wmClose       = 0x0010
	wmCommand     = 0x0111
	wmEraseBkgnd  = 0x0014
	wmSetCursor   = 0x0020
	wmMinMaxInfo  = 0x0024
	wmNcCalcSize  = 0x0083
	wmNcHitTest   = 0x0084
	wmNcLBtnDown  = 0x00a1
	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmChar        = 0x0102
	wmDeadChar    = 0x0103
	wmSysKeyDown  = 0x0104
	wmSysKeyUp    = 0x0105
	wmSysDeadChar = 0x0107
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmMButtonDown = 0x0207
	wmMButtonUp   = 0x0208
	wmMouseWheel  = 0x020a
	wmXButtonDown = 0x020b
	wmXButtonUp   = 0x020c
	wmMouseHWheel = 0x020e
	wmMouseLeave  = 0x02a3
	wmDropFiles   = 0x0233

	wsOverlappedWindow = 0x00cf0000
	cwUseDefault       = 0x80000000
)

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

type winRect struct{ left, top, right, bottom int32 }

// winPlacement is WINDOWPLACEMENT.
type winPlacement struct {
	length, flags, show uint32
	min, max            [2]int32
	normal              winRect
}

type win32Window struct {
	hwnd uintptr
	// wakeTo is hwnd for wake, which other goroutines call.
	wakeTo atomic.Uintptr
	w, h   int
	queue  []Event
	// dragging is set while OLE's loop runs a drag out of the window.
	dragging bool
	inside   bool
	hidden   bool
	buttons  int
	cursor   uintptr
	// keys are the key values of the keys held, by scan code, for their
	// key up.
	keys   map[uint32]string
	buf    []byte
	target *dropTarget
	// full is the window shown fullscreen, style and placement what it
	// had before.
	full      bool
	style     uintptr
	placement winPlacement
	// min and max are the client sizes the user can give the window, 0
	// for no bound; at is where it was last, known once it moved.
	min, max [2]int
	at       [2]int
	atKnown  bool
	// hmenu is the window's menu bar, if it has one.
	hmenu uintptr
	// frameless is the window's client area covering its frame too.
	frameless bool
	// icons are the window's big and small icons, if SetIcon gave it them.
	icons [2]uintptr
}

var (
	win32Windows  = map[uintptr]*win32Window{}
	win32Creating *win32Window
	win32Class    *uint16
	win32Proc     = syscall.NewCallback(wndProc)
)

func openWin32(opt Options) (*win32Window, error) {
	title, width, height := opt.Title, opt.Width, opt.Height
	inst, _, err := getModuleHandle.Call(0)
	if inst == 0 {
		return nil, err
	}
	if win32Class == nil {
		name := windows.StringToUTF16Ptr("avrid")
		arrow, _, _ := loadCursor.Call(0, 32512)
		wc := struct {
			size, style            uint32
			proc                   uintptr
			clsExtra, wndExtra     int32
			inst, icon, cur, brush uintptr
			menu, class            *uint16
			iconSm                 uintptr
		}{proc: win32Proc, inst: inst, cur: arrow, class: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := registerClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			return nil, err
		}
		win32Class = name
	}
	r := winRect{right: int32(width), bottom: int32(height)}
	if !opt.Frameless {
		adjustWindowRect.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, 0)
	}
	w := &win32Window{w: width, h: height, keys: map[uint32]string{}, frameless: opt.Frameless}
	w.cursor, _, _ = loadCursor.Call(0, 32512)
	win32Creating = w
	hwnd, _, err := createWindowEx.Call(0, uintptr(unsafe.Pointer(win32Class)),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(title))), wsOverlappedWindow,
		cwUseDefault, cwUseDefault, uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0, 0, inst, 0)
	win32Creating = nil
	if hwnd == 0 {
		return nil, err
	}
	w.hwnd = hwnd
	w.wakeTo.Store(hwnd)
	win32Windows[hwnd] = w
	w.acceptDrops()
	showWindow.Call(hwnd, 5)
	return w, nil
}

func wndProc(hwnd, m, wParam, lParam uintptr) uintptr {
	w := win32Windows[hwnd]
	if w == nil {
		w = win32Creating
	}
	if w != nil {
		if r, ok := w.message(uint32(m), wParam, lParam); ok {
			return r
		}
	}
	r, _, _ := defWindowProc.Call(hwnd, m, wParam, lParam)
	return r
}

func held(vk uintptr) bool {
	r, _, _ := getKeyState.Call(vk)
	return r&0x8000 != 0
}

func win32Mods() Mods {
	return Mods{Alt: held(0x12), Ctrl: held(0x11), Meta: held(0x5b) || held(0x5c), Shift: held(0x10)}
}

func lowSigned(l uintptr) float64  { return float64(int16(uint16(l))) }
func highSigned(l uintptr) float64 { return float64(int16(uint16(l >> 16))) }

// message adds the events window message m makes to the queue, and reports
// its result when it is handled here, not by DefWindowProc.
func (w *win32Window) message(m uint32, wParam, lParam uintptr) (uintptr, bool) {
	switch m {
	case wmCommand:
		// A menu's item, numbered one up, rather than a control's.
		if wParam>>16 == 0 && lParam == 0 {
			w.queue = append(w.queue, Event{Kind: Menu, Item: int(wParam&0xffff) - 1})
			return 0, true
		}
	case wmClose:
		w.queue = append(w.queue, Event{Kind: Close})
		return 0, true
	case wmNcCalcSize:
		// The client area takes the frame, but for what of a maximized
		// window is off its monitor's work area. Either way lParam
		// starts with the window's rectangle, which the client area's
		// replaces.
		if !w.frameless {
			break
		}
		if z, _, _ := isZoomed.Call(w.hwnd); z != 0 && !w.full {
			if work, ok := workArea(w.hwnd); ok {
				r := (*winRect)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
				r.left, r.top = max(r.left, work.left), max(r.top, work.top)
				r.right, r.bottom = min(r.right, work.right), min(r.bottom, work.bottom)
			}
		}
		return 0, true
	case wmNcHitTest:
		if w.frameless {
			return w.hitTest(int32(lowSigned(lParam)), int32(highSigned(lParam))), true
		}
	case wmDropFiles:
		w.queue = append(w.queue, droppedFiles(wParam))
		return 0, true
	case wmSize:
		// 1 is SIZE_MINIMIZED.
		if hidden := wParam == 1; hidden != w.hidden {
			w.hidden = hidden
			if hidden {
				w.queue = append(w.queue, Event{Kind: Hidden})
			} else {
				w.queue = append(w.queue, Event{Kind: Visible})
			}
		}
		if wParam == 1 {
			break
		}
		width, height := int(uint16(lParam)), int(uint16(lParam>>16))
		if width != w.w || height != w.h {
			w.w, w.h = width, height
			w.queue = append(w.queue, Event{Kind: Resize, Width: width, Height: height})
		}
	case wmPaint:
		var ps [72]byte
		beginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
		endPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
		w.queue = append(w.queue, Event{Kind: Expose})
		return 0, true
	case wmEraseBkgnd:
		return 1, true
	case wmMove:
		// A minimized window is at (-32000, -32000).
		if x, y, err := w.position(); err == nil && (x != -32000 || y != -32000) && (!w.atKnown || [2]int{x, y} != w.at) {
			w.at, w.atKnown = [2]int{x, y}, true
			w.queue = append(w.queue, Event{Kind: Move, X: float64(x), Y: float64(y)})
		}
	case wmMinMaxInfo:
		// MINMAXINFO's ptMinTrackSize and ptMaxTrackSize, the outer sizes
		// the user can drag the window to.
		info := (*[5][2]int32)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
		if w.min != [2]int{} {
			ow, oh := w.outer(max(w.min[0], 1), max(w.min[1], 1))
			info[3] = [2]int32{int32(ow), int32(oh)}
		}
		if w.max != [2]int{} {
			ow, oh := w.outer(cmp.Or(w.max[0], 1<<15), cmp.Or(w.max[1], 1<<15))
			info[4] = [2]int32{int32(min(ow, int(info[4][0]))), int32(min(oh, int(info[4][1])))}
		}
		return 0, true
	case wmSetFocus:
		w.queue = append(w.queue, Event{Kind: Focus})
	case wmKillFocus:
		w.queue = append(w.queue, Event{Kind: Blur})
	case wmSetCursor:
		// Over the client area, the cursor the page asked for.
		if uint16(lParam) == 1 {
			setCursor.Call(w.cursor)
			return 1, true
		}
	case wmMouseMove:
		if !w.inside {
			w.inside = true
			tme := struct {
				size, flags uint32
				hwnd        uintptr
				hover       uint32
			}{flags: 2, hwnd: w.hwnd}
			tme.size = uint32(unsafe.Sizeof(tme))
			trackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
		}
		w.queue = append(w.queue, Event{Kind: MouseMove, X: lowSigned(lParam), Y: highSigned(lParam), Mods: win32Mods()})
		return 0, true
	case wmMouseLeave:
		w.inside = false
		w.queue = append(w.queue, Event{Kind: MouseLeave})
		return 0, true
	case wmLButtonDown, wmLButtonUp, wmRButtonDown, wmRButtonUp, wmMButtonDown, wmMButtonUp, wmXButtonDown, wmXButtonUp:
		var button int
		switch m {
		case wmRButtonDown, wmRButtonUp:
			button = 2
		case wmMButtonDown, wmMButtonUp:
			button = 1
		case wmXButtonDown, wmXButtonUp:
			button = 2 + int(uint16(wParam>>16))
		}
		kind := MouseUp
		switch m {
		case wmLButtonDown, wmRButtonDown, wmMButtonDown, wmXButtonDown:
			kind = MouseDown
			// Keep the mouse while a button is held, to report a drag
			// out of the window.
			if w.buttons == 0 {
				setCapture.Call(w.hwnd)
			}
			w.buttons++
		default:
			if w.buttons--; w.buttons <= 0 {
				w.buttons = 0
				releaseCapture.Call()
			}
		}
		w.queue = append(w.queue, Event{Kind: kind, X: lowSigned(lParam), Y: highSigned(lParam), Button: button, Mods: win32Mods()})
		return 1, true
	case wmMouseWheel, wmMouseHWheel:
		pt := [2]int32{int32(lowSigned(lParam)), int32(highSigned(lParam))}
		screenToClient.Call(w.hwnd, uintptr(unsafe.Pointer(&pt)))
		// Chrome on Windows scrolls 100 px a notch of 120.
		d := float64(int16(uint16(wParam>>16))) * 100 / 120
		e := Event{Kind: Wheel, X: float64(pt[0]), Y: float64(pt[1]), Mods: win32Mods()}
		if m == wmMouseWheel {
			e.DY = -d
		} else {
			e.DX = d
		}
		w.queue = append(w.queue, e)
		return 0, true
	}
	return 0, false
}

// key adds the event of key message m, with the character message that
// followed it, ch, for a key down.
func (w *win32Window) key(m *msg, ch *msg) {
	scan, ext := uint32(m.lParam>>16)&0xff, m.lParam&(1<<24) != 0
	code := winCode(scan, ext)
	mods := win32Mods()
	id := scan
	if ext {
		id |= 0x100
	}
	if m.message == wmKeyUp || m.message == wmSysKeyUp {
		key, ok := w.keys[id]
		if !ok {
			key = winKey(uint32(m.wParam), 0, mods.Ctrl, mods.Shift)
		}
		delete(w.keys, id)
		w.queue = append(w.queue, Event{Kind: KeyUp, Key: key, Code: code, Mods: mods})
		return
	}
	var r rune
	if ch != nil {
		r = rune(ch.wParam)
		if ch.message == wmDeadChar || ch.message == wmSysDeadChar {
			r = -1
		}
	}
	key := winKey(uint32(m.wParam), r, mods.Ctrl, mods.Shift)
	w.keys[id] = key
	w.queue = append(w.queue, Event{Kind: KeyDown, Key: key, Code: code, Mods: mods})
}

func (w *win32Window) poll(timeout time.Duration, into []Event) []Event {
	if w.hwnd == 0 {
		return append(into, Event{Kind: Closed})
	}
	if timeout != 0 && !win32Queued() {
		ms := uintptr(windows.INFINITE)
		if timeout > 0 {
			ms = uintptr((timeout + time.Millisecond - 1) / time.Millisecond)
		}
		// Any input, sent or posted message.
		msgWait.Call(0, 0, 0, ms, 0x04ff)
	}
	var m, ch msg
	for {
		if r, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
			break
		}
		if to := win32Windows[m.hwnd]; to != nil {
			switch m.message {
			case wmKeyDown, wmSysKeyDown:
				translateMessage.Call(uintptr(unsafe.Pointer(&m)))
				r, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&ch)), to.hwnd, wmChar, wmSysDeadChar, 1)
				if r != 0 {
					to.key(&m, &ch)
				} else {
					to.key(&m, nil)
				}
				// Alt+F4 closes the window as the system has it.
				if m.message == wmSysKeyDown && m.wParam == 0x73 {
					dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
				}
				continue
			case wmKeyUp, wmSysKeyUp:
				to.key(&m, nil)
				continue
			}
		}
		dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	into = append(into, w.queue...)
	w.queue = w.queue[:0]
	return into
}

// win32Queued is whether a window has events its poll has yet to return.
func win32Queued() bool {
	for _, w := range win32Windows {
		if len(w.queue) > 0 {
			return true
		}
	}
	return false
}

func (w *win32Window) show(img *image.RGBA, at image.Point) error {
	ww, wh := w.w, w.h
	if ww <= 0 || wh <= 0 || w.hwnd == 0 {
		return nil
	}
	if n := 4 * ww * wh; cap(w.buf) < n {
		w.buf = make([]byte, n)
	} else {
		w.buf = w.buf[:n]
	}
	for i := range w.buf {
		w.buf[i] = 0xff
	}
	r := image.Rect(at.X, at.Y, at.X+ww, at.Y+wh).Intersect(img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := img.Pix[img.PixOffset(r.Min.X, y):img.PixOffset(r.Max.X, y)]
		dst := w.buf[4*((y-at.Y)*ww+r.Min.X-at.X):]
		for i := 0; i < len(src); i += 4 {
			dst[i], dst[i+1], dst[i+2] = src[i+2], src[i+1], src[i]
		}
	}
	// A top-down 32-bit BGRX bitmap.
	bi := struct {
		size          uint32
		width, height int32
		planes, bits  uint16
		compression   uint32
		rest          [5]uint32
	}{width: int32(ww), height: -int32(wh), planes: 1, bits: 32}
	bi.size = uint32(unsafe.Sizeof(bi))
	dc, _, _ := getDC.Call(w.hwnd)
	if dc == 0 {
		return errors.New("window: no device context")
	}
	defer releaseDC.Call(w.hwnd, dc)
	n, _, err := setDIBitsToDevice.Call(dc, 0, 0, uintptr(ww), uintptr(wh), 0, 0, 0, uintptr(wh),
		uintptr(unsafe.Pointer(&w.buf[0])), uintptr(unsafe.Pointer(&bi)), 0)
	if n == 0 {
		return err
	}
	return nil
}

func (w *win32Window) setTitle(title string) error {
	p, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return err
	}
	setWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(p)))
	return nil
}

// setIcon gives the window img as its big icon, the taskbar's and the
// window switcher's, and its small one, its title bar's.
func (w *win32Window) setIcon(img *image.NRGBA) error {
	const wmSetIcon, iconSmall, iconBig = 0x0080, 0, 1
	if w.hwnd == 0 {
		return nil
	}
	if img == nil {
		sendMessage.Call(w.hwnd, wmSetIcon, iconBig, 0)
		sendMessage.Call(w.hwnd, wmSetIcon, iconSmall, 0)
		w.dropIcons()
		return nil
	}
	big, err := win32Icon(img, smCxIcon)
	if err != nil {
		return err
	}
	small, err := win32Icon(img, smCxSmIcon)
	if err != nil {
		destroyIcon.Call(big)
		return err
	}
	sendMessage.Call(w.hwnd, wmSetIcon, iconBig, big)
	sendMessage.Call(w.hwnd, wmSetIcon, iconSmall, small)
	w.dropIcons()
	w.icons = [2]uintptr{big, small}
	return nil
}

func (w *win32Window) dropIcons() {
	for _, icon := range w.icons {
		if icon != 0 {
			destroyIcon.Call(icon)
		}
	}
	w.icons = [2]uintptr{}
}

// win32Cursors are the system cursors shown for CSS cursor keywords.
var win32Cursors = map[string]uintptr{
	"default": 32512, "text": 32513, "vertical-text": 32513, "wait": 32514, "crosshair": 32515, "cell": 32515,
	"nwse-resize": 32642, "nw-resize": 32642, "se-resize": 32642, "nesw-resize": 32643, "ne-resize": 32643,
	"sw-resize": 32643, "ew-resize": 32644, "e-resize": 32644, "w-resize": 32644, "col-resize": 32644,
	"ns-resize": 32645, "n-resize": 32645, "s-resize": 32645, "row-resize": 32645, "move": 32646,
	"all-scroll": 32646, "not-allowed": 32648, "no-drop": 32648, "pointer": 32649, "progress": 32650,
	"help": 32651,
}

// setFullscreen shows the window over the whole of its monitor with no
// frame, or with the frame and where it had them before.
func (w *win32Window) setFullscreen(on bool) error {
	const gwlStyle = ^uintptr(15) // -16
	const noMove, noSize, noZOrder, frameChanged, noOwnerZOrder = 0x2, 0x1, 0x4, 0x20, 0x200
	if on == w.full {
		return nil
	}
	if !on {
		w.full = false
		setWindowLong.Call(w.hwnd, gwlStyle, w.style)
		setPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&w.placement)))
		setWindowPos.Call(w.hwnd, 0, 0, 0, 0, 0, noMove|noSize|noZOrder|noOwnerZOrder|frameChanged)
		return nil
	}
	var mi struct {
		size          uint32
		monitor, work winRect
		flags         uint32
	}
	mi.size = uint32(unsafe.Sizeof(mi))
	mon, _, _ := monitorFromWindow.Call(w.hwnd, 2) // MONITOR_DEFAULTTONEAREST
	if ok, _, err := getMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return err
	}
	w.placement = winPlacement{length: uint32(unsafe.Sizeof(winPlacement{}))}
	if ok, _, err := getPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&w.placement))); ok == 0 {
		return err
	}
	w.full = true
	w.style, _, _ = getWindowLong.Call(w.hwnd, gwlStyle)
	setWindowLong.Call(w.hwnd, gwlStyle, w.style&^wsOverlappedWindow)
	r := mi.monitor
	setWindowPos.Call(w.hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), noOwnerZOrder|frameChanged)
	return nil
}

func (w *win32Window) setCursor(c string) error {
	id, ok := win32Cursors[c]
	if !ok {
		id = 32512
	}
	w.cursor, _, _ = loadCursor.Call(0, id)
	if w.inside {
		setCursor.Call(w.cursor)
	}
	return nil
}

func (w *win32Window) size() (width, height int) { return w.w, w.h }

const (
	swpNoSize     = 0x1
	swpNoMove     = 0x2
	swpNoZOrder   = 0x4
	swpNoActivate = 0x10
)

// outer is the size of the window with a client area of width×height,
// its style's frame around it.
func (w *win32Window) outer(width, height int) (int, int) {
	const gwlStyle = ^uintptr(15) // -16
	if w.frameless {
		return width, height
	}
	style, _, _ := getWindowLong.Call(w.hwnd, gwlStyle)
	return outerStyled(style, w.hmenu != 0, width, height)
}

// setSize resizes the window, or, fullscreen, the size it goes back to.
func (w *win32Window) setSize(width, height int) error {
	if w.full {
		ow, oh := width, height
		if !w.frameless {
			ow, oh = outerStyled(w.style, w.hmenu != 0, width, height)
		}
		n := &w.placement.normal
		n.right, n.bottom = n.left+int32(ow), n.top+int32(oh)
		return nil
	}
	ow, oh := w.outer(width, height)
	if ok, _, err := setWindowPos.Call(w.hwnd, 0, 0, 0, uintptr(ow), uintptr(oh), swpNoMove|swpNoZOrder|swpNoActivate); ok == 0 {
		return err
	}
	return nil
}

// outerStyled is outer for a window of style, with a menu bar if menu.
func outerStyled(style uintptr, menu bool, width, height int) (int, int) {
	r := winRect{right: int32(width), bottom: int32(height)}
	bar := uintptr(0)
	if menu {
		bar = 1
	}
	adjustWindowRect.Call(uintptr(unsafe.Pointer(&r)), style, bar, 0)
	return int(r.right - r.left), int(r.bottom - r.top)
}

// setSizeLimits keeps them for WM_GETMINMAXINFO.
func (w *win32Window) setSizeLimits(min, max [2]int) error {
	w.min, w.max = min, max
	return nil
}

// position is the top left corner of the window's rectangle.
func (w *win32Window) position() (x, y int, err error) {
	var r winRect
	if ok, _, err := getWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return 0, 0, err
	}
	return int(r.left), int(r.top), nil
}

func (w *win32Window) setPosition(x, y int) error {
	if ok, _, err := setWindowPos.Call(w.hwnd, 0, uintptr(int32(x)), uintptr(int32(y)), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate); ok == 0 {
		return err
	}
	return nil
}

// center moves the window to the middle of the work area of the monitor
// it is most on.
func (w *win32Window) center() error {
	a, ok := workArea(w.hwnd)
	if !ok {
		return errors.New("window: no monitor")
	}
	var r winRect
	if ok, _, err := getWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return err
	}
	return w.setPosition(int(a.left+(a.right-a.left-(r.right-r.left))/2), int(a.top+(a.bottom-a.top-(r.bottom-r.top))/2))
}

// workArea is the work area of the monitor hwnd is most on.
func workArea(hwnd uintptr) (winRect, bool) {
	var mi struct {
		size          uint32
		monitor, work winRect
		flags         uint32
	}
	mi.size = uint32(unsafe.Sizeof(mi))
	mon, _, _ := monitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
	ok, _, _ := getMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	return mi.work, ok != 0
}

// hitTest is where on a frameless window screen point (x, y) is: on its
// edges, as wide as the system's resizing borders, for the system to
// resize it from there, unless it is maximized or fullscreen; else in
// its client area.
func (w *win32Window) hitTest(x, y int32) uintptr {
	const htClient = 1
	var r winRect
	if ok, _, _ := getWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 || w.full {
		return htClient
	}
	if z, _, _ := isZoomed.Call(w.hwnd); z != 0 {
		return htClient
	}
	frame, _, _ := getSystemMetrics.Call(32)  // SM_CXSIZEFRAME
	padded, _, _ := getSystemMetrics.Call(92) // SM_CXPADDEDBORDER
	b := int32(frame + padded)
	var edge Edge
	switch {
	case y < r.top+b:
		edge |= EdgeTop
	case y >= r.bottom-b:
		edge |= EdgeBottom
	}
	switch {
	case x < r.left+b:
		edge |= EdgeLeft
	case x >= r.right-b:
		edge |= EdgeRight
	}
	if edge == 0 {
		return htClient
	}
	return hitCodes[edge]
}

// hitCodes are WM_NCHITTEST's codes for the edges, HTCAPTION for none.
var hitCodes = map[Edge]uintptr{
	0: 2, EdgeLeft: 10, EdgeRight: 11, EdgeTop: 12, EdgeTop | EdgeLeft: 13, EdgeTop | EdgeRight: 14,
	EdgeBottom: 15, EdgeBottom | EdgeLeft: 16, EdgeBottom | EdgeRight: 17,
}

// drag has the system move the window, or resize it from edge, as the
// pointer moves, as pressing the main button on its title bar or that
// border does: with the window's capture of the mouse let go, the press
// posted as one there.
func (w *win32Window) drag(edge Edge) error {
	if !held(0x01) { // VK_LBUTTON
		return nil
	}
	var pt [2]int32
	if ok, _, err := getCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return err
	}
	w.buttons = 0
	releaseCapture.Call()
	postMessage.Call(w.hwnd, wmNcLBtnDown, hitCodes[edge], uintptr(uint16(pt[0]))|uintptr(uint16(pt[1]))<<16)
	return nil
}

// wake posts the window a WM_NULL, which ends the wait of a poll waiting
// for messages and does nothing once dispatched.
func (w *win32Window) wake() {
	if hwnd := w.wakeTo.Load(); hwnd != 0 {
		postMessage.Call(hwnd, 0, 0, 0)
	}
}

func (w *win32Window) close() error {
	if w.hwnd != 0 {
		w.revokeDrops()
		delete(win32Windows, w.hwnd)
		destroyWindow.Call(w.hwnd)
		w.dropIcons()
		w.wakeTo.Store(0)
		w.hwnd = 0
	}
	return nil
}

func (w *win32Window) dialogOwner() uintptr { return w.hwnd }

func (w *win32Window) handle() (Handle, error) {
	inst, _, err := getModuleHandle.Call(0)
	if inst == 0 {
		return Handle{}, err
	}
	return Handle{Kind: Win32, Display: inst, Window: w.hwnd}, nil
}

// droppedFiles is the drop of the files Explorer dropped on the window,
// whose HDROP it frees.
func droppedFiles(drop uintptr) Event {
	defer dragFinish.Call(drop)
	e := Event{Kind: Drop}
	var pt [2]int32
	dragQueryPoint.Call(drop, uintptr(unsafe.Pointer(&pt)))
	e.X, e.Y = float64(pt[0]), float64(pt[1])
	e.Paths = hdropPaths(drop)
	return e
}

// hdropPaths are the paths of the files in HDROP drop.
func hdropPaths(drop uintptr) []string {
	var paths []string
	n, _, _ := dragQueryFile.Call(drop, 0xffffffff, 0, 0)
	for i := range n {
		size, _, _ := dragQueryFile.Call(drop, i, 0, 0)
		buf := make([]uint16, size+1)
		dragQueryFile.Call(drop, i, uintptr(unsafe.Pointer(&buf[0])), size+1)
		paths = append(paths, windows.UTF16ToString(buf))
	}
	return paths
}
