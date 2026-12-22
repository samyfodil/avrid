package desktop

import (
	"context"
	"runtime"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// A MenuItem is an item of the app's menu bar: a command, a submenu, or a
// separator. The menu bar's items are its menus: their Labels the titles,
// their Items the menus'.
type MenuItem struct {
	// Label is the item's text. An & before a letter makes it the item's
	// access key on Windows, && an &.
	Label string
	// Key is the shortcut that chooses the item too: modifiers and a key
	// joined by "+", as "CmdOrCtrl+S" or "Shift+F5"; CmdOrCtrl is Cmd on
	// macOS and Ctrl elsewhere. A Role's item has the system's if it has
	// none.
	Key string
	// Action is called as the user chooses the item, on the page's
	// goroutine of the window they chose it in, with that window's
	// context.
	Action func(ctx context.Context)
	// Items are a submenu's items.
	Items                        []MenuItem
	Separator, Disabled, Checked bool
	// Role makes the item a standard one, which does what the system's
	// does rather than call Action.
	Role Role
}

// Role is what a standard menu item does.
type Role uint8

const (
	NoRole Role = iota
	// Undo, Redo, Cut, Copy, Paste and SelectAll act on the page as
	// their shortcuts do.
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
	// CloseWindow asks to close the window, as its close button does.
	CloseWindow
	// Quit quits the app, once the first window's OnBeforeClose lets it.
	Quit
	// Maximize maximizes the window, or gives it back the size and place
	// it had: macOS's Zoom.
	Maximize
)

// windowRoles are the roles the window does.
var windowRoles = map[Role]window.Role{
	Undo: window.Undo, Redo: window.Redo, Cut: window.Cut, Copy: window.Copy, Paste: window.Paste,
	SelectAll: window.SelectAll, Minimize: window.Minimize, Hide: window.Hide, HideOthers: window.HideOthers,
	ShowAll: window.ShowAll, Maximize: window.Maximize,
}

// AppMenu is macOS's application menu, which the system titles with the
// app's name: Hide, Hide Others, Show All and Quit, after items.
func AppMenu(items ...MenuItem) MenuItem {
	if len(items) > 0 {
		items = append(items, MenuItem{Separator: true})
	}
	return MenuItem{Label: "App", Items: append(items,
		MenuItem{Label: "Hide", Role: Hide},
		MenuItem{Label: "Hide Others", Role: HideOthers},
		MenuItem{Label: "Show All", Role: ShowAll},
		MenuItem{Separator: true},
		MenuItem{Label: "Quit", Role: Quit})}
}

// EditMenu is the standard Edit menu.
func EditMenu() MenuItem {
	return MenuItem{Label: "&Edit", Items: []MenuItem{
		{Label: "&Undo", Role: Undo},
		{Label: "&Redo", Role: Redo},
		{Separator: true},
		{Label: "Cu&t", Role: Cut},
		{Label: "&Copy", Role: Copy},
		{Label: "&Paste", Role: Paste},
		{Label: "Select &All", Role: SelectAll},
	}}
}

// WindowMenu is the standard Window menu: Minimize and Close.
func WindowMenu() MenuItem {
	return MenuItem{Label: "&Window", Items: []MenuItem{
		{Label: "Minimize", Role: Minimize},
		{Label: "Close", Role: CloseWindow},
	}}
}

// defaultMenu is the menu bar of an app that has none: macOS's App, Edit
// and Window menus there, which a Mac app has, and none elsewhere.
func defaultMenu() []MenuItem {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return []MenuItem{AppMenu(), EditMenu(), WindowMenu()}
}

// SetMenu gives the app's windows the menu bar items, nil none; it is safe
// to call from any goroutine, and Options.Menu sets the first. The items
// are copied.
func (a *App) SetMenu(items []MenuItem) {
	native, chosen := windowMenu(items)
	a.mu.Lock()
	a.menu, a.chosen = native, chosen
	a.menuGen++
	frames := []*frame{a.main.frame}
	for _, w := range a.windows {
		frames = append(frames, w.frame)
	}
	a.mu.Unlock()
	for _, f := range frames {
		if f != nil {
			f.Wake()
		}
	}
}

// windowMenu is items as the window package has them, each command's ID
// its index in chosen.
func windowMenu(items []MenuItem) ([]window.MenuItem, []MenuItem) {
	var chosen []MenuItem
	var conv func([]MenuItem) []window.MenuItem
	conv = func(items []MenuItem) []window.MenuItem {
		if items == nil {
			return nil
		}
		out := make([]window.MenuItem, len(items))
		for i, it := range items {
			o := window.MenuItem{Label: it.Label, Key: it.Key, Separator: it.Separator, Disabled: it.Disabled,
				Checked: it.Checked, Role: windowRoles[it.Role], ID: -1, Items: conv(it.Items)}
			if o.Key == "" {
				switch it.Role {
				case CloseWindow:
					o.Key = "CmdOrCtrl+W"
				case Quit:
					o.Key = "CmdOrCtrl+Q"
				}
			}
			if len(it.Items) == 0 && !it.Separator && o.Role == window.NoRole {
				o.ID = len(chosen)
				chosen = append(chosen, it)
			}
			out[i] = o
		}
		return out
	}
	return conv(items), chosen
}

// menuSetter is a window that shows a menu, as a *window.Window does.
type menuSetter interface {
	SetMenu(items []window.MenuItem) error
}

var _ menuSetter = (*window.Window)(nil)

// remenu gives the window the app's menu, if it changed since it last
// did.
func (f *frame) remenu() {
	a := f.w.app
	a.mu.Lock()
	gen, items := a.menuGen, a.menu
	a.mu.Unlock()
	if gen == f.menuGen {
		return
	}
	f.menuGen = gen
	if m, ok := f.Window.(menuSetter); ok {
		if err := m.SetMenu(items); err != nil {
			a.report(err)
		}
	}
}

// choose does what the item of the app's menu numbered id does, chosen
// in w.
func (w *Window) choose(id int) {
	a := w.app
	a.mu.Lock()
	var it MenuItem
	ok := id >= 0 && id < len(a.chosen)
	if ok {
		it = a.chosen[id]
	}
	a.mu.Unlock()
	if ok {
		w.act(it)
	}
}

// act does what the command it does, chosen in w.
func (w *Window) act(it MenuItem) {
	switch {
	case it.Role == CloseWindow:
		w.ask()
	case it.Role == Quit:
		w.app.main.ask()
	case it.Action != nil:
		w.Do(func(*page.Page) { it.Action(w.ctx) })
	}
}
