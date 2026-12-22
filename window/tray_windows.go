package window

import (
	"errors"
	"image"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shellNotifyIcon       = shell32.NewProc("Shell_NotifyIconW")
	createDIBSection      = gdi32.NewProc("CreateDIBSection")
	createBitmap          = gdi32.NewProc("CreateBitmap")
	deleteObject          = gdi32.NewProc("DeleteObject")
	createIconIndirect    = user32.NewProc("CreateIconIndirect")
	destroyIcon           = user32.NewProc("DestroyIcon")
	getSystemMetrics      = user32.NewProc("GetSystemMetrics")
	trackPopupMenu        = user32.NewProc("TrackPopupMenu")
	setForegroundWindow   = user32.NewProc("SetForegroundWindow")
	getCursorPos          = user32.NewProc("GetCursorPos")
	registerWindowMessage = user32.NewProc("RegisterWindowMessageW")
)

// trayMessage is the message the notification area sends the tray's
// window, its lParam the mouse's.
const trayMessage = 0x8001 // WM_APP+1

var win32Trays struct {
	class   *uint16
	proc    uintptr
	trays   map[uintptr]*win32Tray
	created uintptr
}

// A win32Tray is an icon in the notification area, which sends its
// messages to a window of its own that is never shown.
type win32Tray struct {
	t    *Tray
	hwnd uintptr
	data notifyIconData
	menu uintptr
}

// notifyIconData is NOTIFYICONDATAW.
type notifyIconData struct {
	size                       uint32
	hwnd                       uintptr
	id, flags, callbackMessage uint32
	icon                       uintptr
	tip                        [128]uint16
	state, stateMask           uint32
	info                       [256]uint16
	version                    uint32
	infoTitle                  [64]uint16
	infoFlags                  uint32
	guid                       [16]byte
	balloonIcon                uintptr
}

const nimAdd, nimModify, nimDelete = 0, 1, 2

func newTray(t *Tray, opt TrayOptions, icon *image.NRGBA) (trayBackend, error) {
	b, err := openWin32Tray(t)
	if err != nil {
		return nil, err
	}
	b.setTip(opt.Tooltip)
	if err := b.setIconOnly(icon); err != nil {
		b.close()
		return nil, err
	}
	if r, _, _ := shellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&b.data))); r == 0 {
		b.close()
		return nil, errors.New("window: the system has no notification area to show the icon in")
	}
	if err := b.setMenu(opt.Menu); err != nil {
		b.close()
		return nil, err
	}
	return b, nil
}

// openWin32Tray makes the tray's window, not yet adding its icon.
func openWin32Tray(t *Tray) (*win32Tray, error) {
	inst, _, err := getModuleHandle.Call(0)
	if inst == 0 {
		return nil, err
	}
	if win32Trays.class == nil {
		name := windows.StringToUTF16Ptr("avridTray")
		win32Trays.proc = syscall.NewCallback(trayProc)
		wc := struct {
			size, style            uint32
			proc                   uintptr
			clsExtra, wndExtra     int32
			inst, icon, cur, brush uintptr
			menu, class            *uint16
			iconSm                 uintptr
		}{proc: win32Trays.proc, inst: inst, class: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := registerClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			return nil, err
		}
		win32Trays.class = name
		win32Trays.trays = map[uintptr]*win32Tray{}
		// Explorer sends it to the top-level windows as it starts again,
		// for their icons to be added again.
		win32Trays.created, _, _ = registerWindowMessage.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	}
	hwnd, _, err := createWindowEx.Call(0, uintptr(unsafe.Pointer(win32Trays.class)), 0, 0, 0, 0, 0, 0, 0, 0, inst, 0)
	if hwnd == 0 {
		return nil, err
	}
	b := &win32Tray{t: t, hwnd: hwnd}
	b.data.size = uint32(unsafe.Sizeof(b.data))
	b.data.hwnd, b.data.id = hwnd, 1
	const nifMessage, nifIcon, nifTip = 1, 2, 4
	b.data.flags, b.data.callbackMessage = nifMessage|nifIcon|nifTip, trayMessage
	win32Trays.trays[hwnd] = b
	return b, nil
}

func trayProc(hwnd, m, wParam, lParam uintptr) uintptr {
	if b := win32Trays.trays[hwnd]; b != nil {
		switch {
		case m == trayMessage:
			switch lParam & 0xffff {
			case 0x0202: // WM_LBUTTONUP
				b.t.clicked()
			case 0x0205: // WM_RBUTTONUP
				b.popup()
			}
			return 0
		case m == wmCommand && wParam>>16 == 0:
			b.t.chosen(int(wParam&0xffff) - 1)
			return 0
		case m == win32Trays.created && m != 0:
			shellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&b.data)))
			return 0
		}
	}
	r, _, _ := defWindowProc.Call(hwnd, m, wParam, lParam)
	return r
}

// popup shows the menu at the pointer, which sends its window the
// WM_COMMAND of the item the user chose.
func (b *win32Tray) popup() {
	if b.menu == 0 {
		return
	}
	var pt struct{ x, y int32 }
	getCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// The menu goes away as the user clicks elsewhere only if its window
	// is the foreground one.
	setForegroundWindow.Call(b.hwnd)
	const tpmRightButton = 0x2
	trackPopupMenu.Call(b.menu, tpmRightButton, uintptr(pt.x), uintptr(pt.y), 0, b.hwnd, 0)
	postMessage.Call(b.hwnd, 0, 0, 0)
}

func (b *win32Tray) setTip(text string) {
	b.data.tip = [128]uint16{}
	s, _ := windows.UTF16FromString(text)
	if len(s) > 0 {
		s = s[:len(s)-1]
	}
	copy(b.data.tip[:127], s)
}

func (b *win32Tray) setTooltip(text string) error {
	b.setTip(text)
	return b.modify()
}

func (b *win32Tray) modify() error {
	if r, _, err := shellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&b.data))); r == 0 {
		return err
	}
	return nil
}

// setIconOnly makes the icon of the system's small icon size.
func (b *win32Tray) setIconOnly(img *image.NRGBA) error {
	icon, err := win32Icon(img, smCxSmIcon)
	if err != nil {
		return err
	}
	if b.data.icon != 0 {
		destroyIcon.Call(b.data.icon)
	}
	b.data.icon = icon
	return nil
}

func (b *win32Tray) setIcon(img *image.NRGBA) error {
	if err := b.setIconOnly(img); err != nil {
		return err
	}
	return b.modify()
}

func (b *win32Tray) setMenu(items []MenuItem) error {
	var menu uintptr
	if len(items) > 0 {
		r, _, err := createPopupMenu.Call()
		if r == 0 {
			return err
		}
		menu = r
		n := 0
		if err := appendItems(menu, items, &n); err != nil {
			destroyMenu.Call(menu)
			return err
		}
	}
	if b.menu != 0 {
		destroyMenu.Call(b.menu)
	}
	b.menu = menu
	return nil
}

func (b *win32Tray) close() error {
	if b.hwnd == 0 {
		return nil
	}
	shellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&b.data)))
	if b.menu != 0 {
		destroyMenu.Call(b.menu)
	}
	if b.data.icon != 0 {
		destroyIcon.Call(b.data.icon)
	}
	delete(win32Trays.trays, b.hwnd)
	destroyWindow.Call(b.hwnd)
	b.hwnd, b.menu, b.data.icon = 0, 0, 0
	return nil
}

// The GetSystemMetrics indices of the widths of the system's big and
// small icons, each followed by that of their height.
const smCxIcon, smCxSmIcon = 11, 49

// win32Icon is img as an icon of the system's size whose width
// GetSystemMetrics gives at metric, and height at metric+1, its alpha
// kept.
func win32Icon(img *image.NRGBA, metric uintptr) (uintptr, error) {
	w, _, _ := getSystemMetrics.Call(metric)
	h, _, _ := getSystemMetrics.Call(metric + 1)
	if w == 0 || h == 0 {
		w, h = 16, 16
		if metric == smCxIcon {
			w, h = 32, 32
		}
	}
	img = scaleIcon(img, int(w), int(h))
	// A top-down 32-bit BGRA bitmap.
	bi := struct {
		size          uint32
		width, height int32
		planes, bits  uint16
		compression   uint32
		sizeImage     uint32
		xppm, yppm    int32
		used, needed  uint32
	}{size: 40, width: int32(w), height: -int32(h), planes: 1, bits: 32}
	var pix unsafe.Pointer
	color, _, err := createDIBSection.Call(0, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&pix)), 0, 0)
	if color == 0 {
		return 0, err
	}
	defer deleteObject.Call(color)
	dst := unsafe.Slice((*byte)(pix), 4*int(w)*int(h))
	for i := 0; i < len(dst); i += 4 {
		dst[i], dst[i+1], dst[i+2], dst[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]
	}
	mask, _, err := createBitmap.Call(w, h, 1, 1, 0)
	if mask == 0 {
		return 0, err
	}
	defer deleteObject.Call(mask)
	ii := struct {
		icon        int32
		x, y        uint32
		mask, color uintptr
	}{icon: 1, mask: mask, color: color}
	icon, _, err := createIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	if icon == 0 {
		return 0, err
	}
	return icon, nil
}
