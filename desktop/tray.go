package desktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// TrayOptions configure an icon of the app's in the system's tray.
type TrayOptions struct {
	// Icon is the icon's image, a PNG, JPEG or GIF file, which is scaled
	// to the size the system gives it.
	Icon []byte
	// Tooltip is the text shown as the pointer rests on the icon.
	Tooltip string
	// Menu is the menu the icon shows: as the user right-clicks it on
	// Windows and Linux, and clicks it on macOS. Its items' Actions run as
	// those of the menu bar do, with the app's first window's context;
	// its CloseWindow and Quit ask to close that window, and the other
	// Roles do nothing there.
	Menu []MenuItem
	// OnClick is called as the user clicks the icon, but on macOS while it
	// has a menu, which the click shows instead, on the first window's
	// page's goroutine, with its context.
	OnClick func(ctx context.Context)
}

// A Tray is an icon of the app's in the system's tray: the notification
// area on Windows, a status item of the menu bar on macOS, and a
// StatusNotifierItem on Linux, which the desktop's panel shows if it hosts
// them (KDE's, and GNOME's with the AppIndicator extension). Its methods
// are safe to call from any goroutine: the icon does what they ask as
// the app next looks. It goes as the app quits.
type Tray struct {
	app *App
	opt TrayOptions

	// The rest is the app's mu's. native is the icon once it is shown,
	// ops what was asked of it since, chosen the commands of its menu.
	native  trayNative
	ops     []func(trayNative) error
	chosen  []MenuItem
	shown   bool
	closing bool
}

// trayNative is a tray icon of the system's, as a *window.Tray is.
type trayNative interface {
	SetIcon(image.Image) error
	SetTooltip(string) error
	SetMenu([]window.MenuItem) error
	Close() error
}

var _ trayNative = (*window.Tray)(nil)

func nativeTray(opt window.TrayOptions) (trayNative, error) { return window.NewTray(opt) }

// NewTray shows an icon in the system's tray, as the app next looks if it
// runs, else once Run has opened the first window; Options.Tray shows
// the first. A system with no tray to show it in has the app report so,
// as it reports its other errors.
func (a *App) NewTray(opt TrayOptions) *Tray {
	t := &Tray{app: a, opt: opt}
	a.mu.Lock()
	if a.ending {
		a.mu.Unlock()
		return t
	}
	a.trays = append(a.trays, t)
	f := a.main.frame
	a.mu.Unlock()
	if f != nil {
		f.Wake()
	}
	return t
}

// Tray is the icon Options.Tray shows, nil if none.
func (a *App) Tray() *Tray { return a.tray }

// SetIcon changes the icon's image, a PNG, JPEG or GIF file.
func (t *Tray) SetIcon(icon []byte) {
	t.do(func(n trayNative) error { return n.SetIcon(decodeIcon(t.app, "tray icon", icon)) })
}

// SetTooltip changes the icon's tooltip.
func (t *Tray) SetTooltip(text string) {
	t.do(func(n trayNative) error { return n.SetTooltip(text) })
}

// SetMenu changes the icon's menu, nil none.
func (t *Tray) SetMenu(items []MenuItem) {
	native, chosen := windowMenu(items)
	t.do(func(n trayNative) error {
		t.app.mu.Lock()
		t.chosen = chosen
		t.app.mu.Unlock()
		return n.SetMenu(native)
	})
}

// Close takes the icon out of the tray.
func (t *Tray) Close() {
	a := t.app
	a.mu.Lock()
	t.closing = true
	f := a.main.frame
	a.mu.Unlock()
	if f != nil {
		f.Wake()
	}
}

func (t *Tray) do(op func(trayNative) error) {
	a := t.app
	a.mu.Lock()
	t.ops = append(t.ops, op)
	f := a.main.frame
	a.mu.Unlock()
	if f != nil {
		f.Wake()
	}
}

// decodeIcon is icon decoded, nil, the app reporting why, if it cannot
// be: what says which icon it is.
func decodeIcon(a *App, what string, icon []byte) image.Image {
	if len(icon) == 0 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(icon))
	if err != nil {
		a.report(fmt.Errorf("desktop: %s: %w", what, err))
		return nil
	}
	return img
}

// lookTrays shows the trays NewTray asked for and does what was asked of
// them, on the goroutine the windows' events come to.
func (a *App) lookTrays() {
	a.mu.Lock()
	if a.main.tab == nil || len(a.trays) == 0 {
		a.mu.Unlock()
		return
	}
	trays := append([]*Tray(nil), a.trays...)
	a.mu.Unlock()
	for _, t := range trays {
		a.mu.Lock()
		shown, closing, ops := t.shown, t.closing, t.ops
		t.ops = nil
		a.mu.Unlock()
		if !shown && !closing {
			if err := t.show(); err != nil {
				a.report(fmt.Errorf("desktop: tray: %w", err))
				closing = true
			}
		}
		a.mu.Lock()
		n := t.native
		a.mu.Unlock()
		if n != nil {
			for _, op := range ops {
				if err := op(n); err != nil {
					a.report(fmt.Errorf("desktop: tray: %w", err))
				}
			}
		}
		if closing {
			a.dropTray(t)
		}
	}
}

// show shows the icon.
func (t *Tray) show() error {
	a := t.app
	native, chosen := windowMenu(t.opt.Menu)
	n, err := a.openTray(window.TrayOptions{
		Icon: decodeIcon(a, "tray icon", t.opt.Icon), Tooltip: t.opt.Tooltip, Menu: native,
		OnClick: t.clicked, OnMenu: t.choose,
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	t.shown = true
	if err != nil {
		return err
	}
	t.native, t.chosen = n, chosen
	return nil
}

// dropTray takes t out of the tray and forgets it.
func (a *App) dropTray(t *Tray) {
	a.mu.Lock()
	n := t.native
	t.native, t.closing, t.shown = nil, true, true
	for i, x := range a.trays {
		if x == t {
			a.trays = append(a.trays[:i], a.trays[i+1:]...)
			break
		}
	}
	a.mu.Unlock()
	if n != nil {
		n.Close()
	}
}

// endTrays takes the app's icons out of the tray as it quits.
func (a *App) endTrays() {
	a.mu.Lock()
	trays := a.trays
	a.trays = nil
	a.mu.Unlock()
	for _, t := range trays {
		a.dropTray(t)
	}
}

func (t *Tray) clicked() {
	if fn := t.opt.OnClick; fn != nil {
		main := t.app.main
		main.Do(func(*page.Page) { fn(main.ctx) })
	}
}

// choose does what the item of its menu numbered id does.
func (t *Tray) choose(id int) {
	a := t.app
	a.mu.Lock()
	var it MenuItem
	ok := id >= 0 && id < len(t.chosen)
	if ok {
		it = t.chosen[id]
	}
	a.mu.Unlock()
	if ok {
		a.main.act(it)
	}
}
