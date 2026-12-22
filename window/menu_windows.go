package window

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	createMenu      = user32.NewProc("CreateMenu")
	createPopupMenu = user32.NewProc("CreatePopupMenu")
	appendMenu      = user32.NewProc("AppendMenuW")
	setMenuProc     = user32.NewProc("SetMenu")
	destroyMenu     = user32.NewProc("DestroyMenu")
	drawMenuBar     = user32.NewProc("DrawMenuBar")
	getClientRect   = user32.NewProc("GetClientRect")
)

// setMenu gives the window a menu bar of items, keeping its client area's
// size, which the bar would take from: an item's command is its number
// one up, WM_COMMAND's for a menu being 16 bits.
func (w *win32Window) setMenu(items []MenuItem) error {
	var bar uintptr
	if len(items) > 0 {
		r, _, err := createMenu.Call()
		if r == 0 {
			return err
		}
		bar = r
		n := 0
		if err := appendItems(bar, items, &n); err != nil {
			destroyMenu.Call(bar)
			return err
		}
	}
	var client winRect
	getClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&client)))
	old := w.hmenu
	if r, _, err := setMenuProc.Call(w.hwnd, bar); r == 0 {
		if bar != 0 {
			destroyMenu.Call(bar)
		}
		return err
	}
	w.hmenu = bar
	if old != 0 {
		destroyMenu.Call(old)
	}
	drawMenuBar.Call(w.hwnd)
	if !w.full {
		return w.setSize(int(client.right), int(client.bottom))
	}
	return nil
}

// appendItems adds items to menu, numbered from *n as walkMenu numbers
// them.
func appendItems(menu uintptr, items []MenuItem, n *int) error {
	const mfGrayed, mfChecked, mfPopup, mfSeparator = 0x1, 0x8, 0x10, 0x800
	for i := range items {
		it := &items[i]
		id := *n
		*n++
		flags := uintptr(0)
		if it.Disabled {
			flags |= mfGrayed
		}
		if it.Checked {
			flags |= mfChecked
		}
		label := it.Label
		if k, ok := parseKey(it.Key); ok && len(it.Items) == 0 {
			label += "\t" + k.label()
		}
		text, err := windows.UTF16PtrFromString(label)
		if err != nil {
			return err
		}
		var r uintptr
		switch {
		case it.Separator:
			r, _, err = appendMenu.Call(menu, mfSeparator, 0, 0)
		case len(it.Items) > 0:
			sub, _, serr := createPopupMenu.Call()
			if sub == 0 {
				return serr
			}
			if err := appendItems(sub, it.Items, n); err != nil {
				destroyMenu.Call(sub)
				return err
			}
			r, _, err = appendMenu.Call(menu, flags|mfPopup, sub, uintptr(unsafe.Pointer(text)))
		default:
			r, _, err = appendMenu.Call(menu, flags, uintptr(id+1), uintptr(unsafe.Pointer(text)))
		}
		if r == 0 {
			return err
		}
	}
	return nil
}

// do minimizes the window, or maximizes or restores it; the other roles
// are macOS's.
func (w *win32Window) do(role Role) error {
	if role == Maximize {
		show := uintptr(3) // SW_MAXIMIZE
		if z, _, _ := isZoomed.Call(w.hwnd); z != 0 {
			show = 9 // SW_RESTORE
		}
		showWindow.Call(w.hwnd, show)
		return nil
	}
	if role == Minimize {
		showWindow.Call(w.hwnd, 6) // SW_MINIMIZE
	}
	return nil
}
