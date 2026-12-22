package window

import (
	"runtime"
	"strings"
)

// A MenuItem is an item of a window's menu: a command, a submenu, or a
// separator. A menu bar's items are its menus: their Labels the titles,
// their Items the menus'.
type MenuItem struct {
	// Label is the item's text.
	Label string
	// ID is the Item of the Menu event the item's choosing brings.
	ID int
	// Key is the shortcut that chooses the item too: modifiers and a key
	// joined by "+", the key a DOM key value, as "Ctrl+S", "Shift+F5" or
	// "CmdOrCtrl+Shift+Z". The modifiers are Ctrl, Alt (Option), Shift,
	// Cmd (Meta, Super) and CmdOrCtrl, which is Cmd on macOS and Ctrl
	// elsewhere; Plus is the + key. A Role's item has the system's if it
	// has none.
	Key string
	// Items are a submenu's items.
	Items                        []MenuItem
	Separator, Disabled, Checked bool
	// Role makes the item a standard one, which the window acts on itself
	// rather than sending a Menu event for.
	Role Role
}

// Role is what a standard menu item does.
type Role uint8

const (
	NoRole Role = iota
	// Undo, Redo, Cut, Copy, Paste and SelectAll give the window the
	// keys of their shortcuts, for the program to act on as if typed.
	Undo
	Redo
	Cut
	Copy
	Paste
	SelectAll
	// Minimize minimizes the window.
	Minimize
	// Hide hides the app, HideOthers the other apps, and ShowAll shows
	// them all again, on macOS; they do nothing elsewhere.
	Hide
	HideOthers
	ShowAll
	// Maximize maximizes the window, or gives it back the size and place
	// it had: macOS's Zoom.
	Maximize
)

// roleKeys are the system's shortcuts for the roles.
var roleKeys = map[Role]string{
	Undo: "CmdOrCtrl+Z", Redo: "CmdOrCtrl+Shift+Z", Cut: "CmdOrCtrl+X", Copy: "CmdOrCtrl+C",
	Paste: "CmdOrCtrl+V", SelectAll: "CmdOrCtrl+A", Minimize: "Cmd+M", Hide: "Cmd+H",
	HideOthers: "Cmd+Alt+H",
}

// typed is whether a role's item gives the window its shortcut's keys.
func (r Role) typed() bool { return r >= Undo && r <= SelectAll }

// A shortcut is a parsed MenuItem.Key.
type shortcut struct {
	mods Mods
	// key is the DOM key value, lower case for a letter.
	key string
}

// parseKey parses a MenuItem.Key, ok false for one it cannot.
func parseKey(s string) (k shortcut, ok bool) {
	if s == "" {
		return k, false
	}
	parts := strings.Split(s, "+")
	// "Ctrl++" ends with an empty part for the + key.
	if strings.HasSuffix(s, "++") {
		parts = append(parts[:len(parts)-2], "+")
	}
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(p) {
		case "ctrl", "control":
			k.mods.Ctrl = true
		case "alt", "option":
			k.mods.Alt = true
		case "shift":
			k.mods.Shift = true
		case "cmd", "command", "meta", "super":
			k.mods.Meta = true
		case "cmdorctrl", "commandorcontrol":
			if runtime.GOOS == "darwin" {
				k.mods.Meta = true
			} else {
				k.mods.Ctrl = true
			}
		default:
			return k, false
		}
	}
	key := parts[len(parts)-1]
	switch strings.ToLower(key) {
	case "":
		return k, false
	case "plus":
		key = "+"
	case "space":
		key = " "
	case "esc":
		key = "Escape"
	case "del":
		key = "Delete"
	case "return":
		key = "Enter"
	}
	if len([]rune(key)) == 1 {
		key = strings.ToLower(key)
	}
	k.key = key
	return k, true
}

// matches is whether key event e is k's keys.
func (k shortcut) matches(e Event) bool {
	if e.Mods != k.mods {
		return false
	}
	if len([]rune(k.key)) != 1 {
		return e.Key == k.key
	}
	if strings.ToLower(e.Key) == k.key {
		return true
	}
	// Shift or a layout's Alt may change the key's value: a letter's or
	// digit's physical key stands for it then.
	if c := k.key[0]; len(k.key) == 1 && (c >= 'a' && c <= 'z') {
		return e.Code == "Key"+strings.ToUpper(k.key)
	} else if c >= '0' && c <= '9' {
		return e.Code == "Digit"+k.key
	}
	return false
}

// event is the KeyDown or KeyUp of k's keys.
func (k shortcut) event(kind Kind) Event {
	e := Event{Kind: kind, Key: k.key, Mods: k.mods}
	if c := k.key[0]; len(k.key) == 1 && c >= 'a' && c <= 'z' {
		e.Code = "Key" + strings.ToUpper(k.key)
	}
	return e
}

// menuState is a window's menu: its items in order, a submenu before its
// own, which the window system's menu numbers the same way, and their
// shortcuts.
type menuState struct {
	items []*MenuItem
	keys  []shortcut
	has   []bool
	// taken are the codes of the keys whose KeyDown chose an item, whose
	// KeyUp is left out too.
	taken map[string]bool
}

// walkMenu calls fn with each item of items, numbered from n in order,
// a submenu before its own, returning the number after the last.
func walkMenu(items []MenuItem, n int, fn func(i int, it *MenuItem)) int {
	for i := range items {
		fn(n, &items[i])
		n++
		n = walkMenu(items[i].Items, n, fn)
	}
	return n
}

// SetMenu gives the window the menu bar items, each a menu, nil none,
// and its items' shortcuts: AppKit's menu bar on macOS while the window
// has the keyboard, the window's menu bar on Windows; Linux shows none,
// only taking the shortcuts. Choosing an item, but a Role's, gives the
// window a Menu event, its shortcut's KeyDown and KeyUp left out.
func (w *Window) SetMenu(items []MenuItem) error {
	items = cloneMenu(items)
	m := &menuState{taken: map[string]bool{}}
	walkMenu(items, 0, func(i int, it *MenuItem) {
		if it.Key == "" && it.Role != NoRole {
			it.Key = roleKeys[it.Role]
			if runtime.GOOS != "darwin" && (it.Role >= Minimize) {
				it.Key = ""
			}
		}
		k, ok := parseKey(it.Key)
		m.items, m.keys, m.has = append(m.items, it), append(m.keys, k), append(m.has, ok && len(it.Items) == 0)
	})
	w.menu = m
	if len(items) == 0 {
		w.menu = nil
	}
	return w.b.setMenu(items)
}

func cloneMenu(items []MenuItem) []MenuItem {
	if items == nil {
		return nil
	}
	out := append([]MenuItem(nil), items...)
	for i := range out {
		out[i].Items = cloneMenu(out[i].Items)
	}
	return out
}

// Minimize minimizes the window.
func (w *Window) Minimize() error { return w.b.do(Minimize) }

// chosen turns the menu's events into what they mean: a Menu event the
// window system sent, numbering its item, into one with the item's ID,
// or what its role does, and a KeyDown of an item's shortcut into the
// item's choosing.
func (w *Window) chosen(evs []Event) []Event {
	m := w.menu
	out := evs[:0]
	var typed []Event
	for _, e := range evs {
		switch e.Kind {
		case Menu:
			if e.Item < 0 || e.Item >= len(m.items) {
				continue
			}
			it := m.items[e.Item]
			if it.Disabled {
				continue
			}
			if it.Role.typed() {
				if m.has[e.Item] {
					typed = append(typed, m.keys[e.Item].event(KeyDown), m.keys[e.Item].event(KeyUp))
				}
				continue
			}
			if it.Role != NoRole {
				w.b.do(it.Role)
				continue
			}
			e.Item = it.ID
		case KeyDown:
			if i := m.match(e); i >= 0 {
				it := m.items[i]
				if it.Role.typed() {
					break
				}
				m.taken[e.Code] = true
				if it.Role != NoRole {
					w.b.do(it.Role)
					continue
				}
				e = Event{Kind: Menu, Item: it.ID}
			}
		case KeyUp:
			if m.taken[e.Code] {
				delete(m.taken, e.Code)
				continue
			}
		}
		out = append(out, e)
	}
	return append(out, typed...)
}

// match is the number of the enabled item whose shortcut e is, -1 if
// none.
func (m *menuState) match(e Event) int {
	for i, it := range m.items {
		if m.has[i] && !it.Disabled && m.keys[i].matches(e) {
			return i
		}
	}
	return -1
}

// label is k as a menu shows it after an item's label on Windows, as
// "Ctrl+Shift+S".
func (k shortcut) label() string {
	var b strings.Builder
	for _, m := range []struct {
		on   bool
		name string
	}{{k.mods.Ctrl, "Ctrl+"}, {k.mods.Alt, "Alt+"}, {k.mods.Shift, "Shift+"}, {k.mods.Meta, "Win+"}} {
		if m.on {
			b.WriteString(m.name)
		}
	}
	switch {
	case k.key == " ":
		b.WriteString("Space")
	case len([]rune(k.key)) == 1:
		b.WriteString(strings.ToUpper(k.key))
	default:
		b.WriteString(k.key)
	}
	return b.String()
}
