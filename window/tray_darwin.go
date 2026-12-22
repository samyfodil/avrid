package window

import (
	"bytes"
	"image"
	"image/png"
	"unsafe"
)

// A cocoaTray is a status item of the menu bar.
type cocoaTray struct {
	t      *Tray
	item   uintptr
	button uintptr
	menu   uintptr
}

// trays are the status items, by their buttons.
var trays = map[uintptr]*cocoaTray{}

func newTray(t *Tray, opt TrayOptions, icon *image.NRGBA) (trayBackend, error) {
	if err := loadCocoa(); err != nil {
		return nil, err
	}
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	menuTarget()
	bar := send(class("NSStatusBar"), "systemStatusBar")
	const variableLength = -1.0
	item := cocoa.sendF(bar, sel("statusItemWithLength:"), variableLength)
	if item == 0 {
		return nil, ErrUnsupported
	}
	send(item, "retain")
	b := &cocoaTray{t: t, item: item, button: send(item, "button")}
	trays[b.button] = b
	if err := b.setIcon(icon); err != nil {
		b.close()
		return nil, err
	}
	b.setTooltip(opt.Tooltip)
	b.setMenu(opt.Menu)
	return b, nil
}

// setIcon gives the button img at the menu bar's 18-point size, which
// its pixels show at two to a point on a Retina screen.
func (b *cocoaTray) setIcon(icon *image.NRGBA) error {
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	img, err := nsImage(scaleIcon(icon, 36, 36))
	if err != nil {
		return err
	}
	sendWithPoint(img, "setSize:", point{18, 18})
	send(b.button, "setImage:", img)
	send(img, "release")
	return nil
}

// nsImage is img as an NSImage, which its caller releases.
func nsImage(img *image.NRGBA) (uintptr, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return 0, err
	}
	p := buf.Bytes()
	data := send(class("NSData"), "dataWithBytes:length:", uintptr(unsafe.Pointer(&p[0])), uintptr(len(p)))
	ns := send(send(class("NSImage"), "alloc"), "initWithData:", data)
	if ns == 0 {
		return 0, ErrUnsupported
	}
	return ns, nil
}

func (b *cocoaTray) setTooltip(text string) error {
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	send(b.button, "setToolTip:", nsString(text))
	return nil
}

// setMenu gives the status item a menu, which a click shows, or none, a
// click then calling OnClick.
func (b *cocoaTray) setMenu(items []MenuItem) error {
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	if b.menu != 0 {
		forgetItems(b)
		send(b.menu, "release")
		b.menu = 0
	}
	if len(items) == 0 {
		send(b.item, "setMenu:", 0)
		send(b.button, "setTarget:", menus.target)
		send(b.button, "setAction:", sel("avridTray:"))
		return nil
	}
	b.menu = newMenu("")
	n := 0
	addItems(b.menu, items, &n, b)
	send(b.button, "setAction:", 0)
	send(b.item, "setMenu:", b.menu)
	return nil
}

func (b *cocoaTray) close() error {
	if b.item == 0 {
		return nil
	}
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	send(send(class("NSStatusBar"), "systemStatusBar"), "removeStatusItem:", b.item)
	if b.menu != 0 {
		forgetItems(b)
		send(b.menu, "release")
	}
	delete(trays, b.button)
	send(b.item, "release")
	b.item, b.menu = 0, 0
	return nil
}

func trayClicked(_, _, sender uintptr) uintptr {
	if b := trays[sender]; b != nil {
		b.t.clicked()
	}
	return 0
}
