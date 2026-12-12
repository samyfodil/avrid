package window

import (
	"runtime"
	"strings"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
)

// menus are the windows' menus: target is the object their items'
// action goes to, and items each item's window and number.
var menus struct {
	target uintptr
	items  map[uintptr]menuRef
}

type menuRef struct {
	w *cocoaWindow
	n int
}

// setMenu makes the window's menu bar, which is AppKit's while the window
// has the keyboard. Its items show their shortcuts; the keys themselves
// never reach AppKit's menus, as poll takes them.
func (w *cocoaWindow) setMenu(items []MenuItem) error {
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	w.dropMenu()
	if len(items) == 0 {
		return nil
	}
	if menus.target == 0 {
		name := cstring("AvridMenuTarget")
		c := objc(cocoa.allocClass, class("NSObject"), uintptr(unsafe.Pointer(&name[0])), 0)
		runtime.KeepAlive(name)
		t := cstring("v@:@")
		objc(cocoa.addMethod, c, sel("avridMenu:"), ffi.NewCallback(menuChosen), uintptr(unsafe.Pointer(&t[0])))
		runtime.KeepAlive(t)
		objc(cocoa.registerClass, c)
		menus.target, menus.items = send(c, "new"), map[uintptr]menuRef{}
	}
	bar := newMenu("")
	n := 0
	w.addItems(bar, items, &n)
	w.menu = bar
	if sendBool(w.win, "isKeyWindow") || send(cocoa.app, "mainMenu") == 0 {
		send(cocoa.app, "setMainMenu:", bar)
	}
	return nil
}

// newMenu is a menu titled title, retained, whose items are enabled as
// they say rather than as AppKit validates them.
func newMenu(title string) uintptr {
	m := send(send(class("NSMenu"), "alloc"), "initWithTitle:", nsString(title))
	send(m, "setAutoenablesItems:", 0)
	return m
}

// addItems adds items to menu, numbered from *n as walkMenu numbers them.
func (w *cocoaWindow) addItems(menu uintptr, items []MenuItem, n *int) {
	for i := range items {
		it := &items[i]
		id := *n
		*n++
		if it.Separator {
			send(menu, "addItem:", send(class("NSMenuItem"), "separatorItem"))
			continue
		}
		title := nsString(mnemonicless(it.Label))
		equiv, mask := "", uint64(0)
		if k, ok := parseKey(it.Key); ok && len(it.Items) == 0 {
			equiv, mask = macEquivalent(k)
		}
		action := sel("avridMenu:")
		if len(it.Items) > 0 {
			action = 0
		}
		item := send(send(class("NSMenuItem"), "alloc"), "initWithTitle:action:keyEquivalent:", title, action, nsString(equiv))
		send(item, "setKeyEquivalentModifierMask:", uintptr(mask))
		if action != 0 {
			send(item, "setTarget:", menus.target)
		}
		if it.Disabled {
			send(item, "setEnabled:", 0)
		}
		if it.Checked {
			send(item, "setState:", 1)
		}
		if len(it.Items) > 0 {
			sub := newMenu(mnemonicless(it.Label))
			w.addItems(sub, it.Items, n)
			send(item, "setSubmenu:", sub)
			send(sub, "release")
		}
		menus.items[item] = menuRef{w, id}
		send(menu, "addItem:", item)
		send(item, "release")
	}
}

// mnemonicless is a label without the & that marks its access key on
// Windows, && an &.
func mnemonicless(label string) string {
	if !strings.Contains(label, "&") {
		return label
	}
	var b strings.Builder
	for i := 0; i < len(label); i++ {
		if label[i] == '&' {
			if i+1 < len(label) && label[i+1] == '&' {
				b.WriteByte('&')
				i++
			}
			continue
		}
		b.WriteByte(label[i])
	}
	return b.String()
}

// macEquivalent is k as a menu item's key equivalent and its modifier
// mask.
func macEquivalent(k shortcut) (string, uint64) {
	var mask uint64
	if k.mods.Shift {
		mask |= 1 << 17
	}
	if k.mods.Ctrl {
		mask |= 1 << 18
	}
	if k.mods.Alt {
		mask |= 1 << 19
	}
	if k.mods.Meta {
		mask |= 1 << 20
	}
	if len([]rune(k.key)) == 1 {
		return k.key, mask
	}
	named := map[string]rune{"Enter": '\r', "Escape": 0x1b, "Tab": '\t', "Backspace": 0x7f, "Delete": 0xf728,
		"ArrowUp": 0xf700, "ArrowDown": 0xf701, "ArrowLeft": 0xf702, "ArrowRight": 0xf703,
		"Home": 0xf729, "End": 0xf72b, "PageUp": 0xf72c, "PageDown": 0xf72d}
	if r, ok := named[k.key]; ok {
		return string(r), mask
	}
	var f int
	if n, _ := strings.CutPrefix(k.key, "F"); n != k.key {
		for _, c := range n {
			if c < '0' || c > '9' {
				return "", 0
			}
			f = 10*f + int(c-'0')
		}
		if f >= 1 && f <= 35 {
			return string(rune(0xf704 + f - 1)), mask
		}
	}
	return "", 0
}

// dropMenu forgets the window's menu.
func (w *cocoaWindow) dropMenu() {
	if w.menu == 0 {
		return
	}
	for item, r := range menus.items {
		if r.w == w {
			delete(menus.items, item)
		}
	}
	send(w.menu, "release")
	w.menu = 0
}

func menuChosen(_, _, sender uintptr) uintptr {
	if r, ok := menus.items[sender]; ok && !r.w.closed {
		r.w.pending = append(r.w.pending, Event{Kind: Menu, Item: r.n})
		wake()
	}
	return 0
}

// do does what the macOS roles do.
func (w *cocoaWindow) do(role Role) error {
	switch role {
	case Minimize:
		send(w.win, "miniaturize:", 0)
	case Hide:
		send(cocoa.app, "hide:", 0)
	case HideOthers:
		send(cocoa.app, "hideOtherApplications:", 0)
	case ShowAll:
		send(cocoa.app, "unhideAllApplications:", 0)
	}
	return nil
}
