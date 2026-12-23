package window

import (
	"image"
	"image/draw"
	"sync"
)

// TrayOptions configure a Tray.
type TrayOptions struct {
	// Icon is the icon's image, which is scaled to the size the system
	// gives it.
	Icon image.Image
	// Tooltip is the text shown as the pointer rests on the icon.
	Tooltip string
	// Menu is the menu the icon shows: as the user right-clicks it on
	// Windows and Linux, and clicks it on macOS. Its items' Keys and Roles
	// do not apply.
	Menu []MenuItem
	// OnClick is called as the user clicks the icon, but on macOS while it
	// has a menu, which the click shows instead.
	OnClick func()
	// OnMenu is called with the ID of the item of the menu the user chose.
	OnMenu func(id int)
}

// A Tray is an icon of the program's in the system's tray: the
// notification area on Windows, a status item of the menu bar on macOS,
// and a StatusNotifierItem on Linux, which the desktop's panel shows if it
// hosts them (KDE's, and GNOME's with an extension). Its callbacks are
// called on the goroutine that polls the windows on Windows and macOS,
// during a Poll, and on a goroutine of the package's on Linux; they
// should not block. On Windows and macOS, a Tray is made and changed on
// the goroutine its windows are.
type Tray struct {
	b       trayBackend
	onClick func()
	onMenu  func(int)

	mu sync.Mutex
	// items are the menu's items, numbered as walkMenu numbers them.
	items []MenuItem
}

type trayBackend interface {
	setIcon(img *image.NRGBA) error
	setTooltip(text string) error
	// setMenu shows items, which the user's choosing gives chosen with
	// their numbers.
	setMenu(items []MenuItem) error
	close() error
}

// NewTray shows an icon in the system's tray; it fails if the system has
// no tray to show it in.
func NewTray(opt TrayOptions) (*Tray, error) {
	t := &Tray{onClick: opt.OnClick, onMenu: opt.OnMenu}
	t.items = trayItems(&opt.Menu)
	b, err := newTray(t, opt, iconImage(opt.Icon))
	if err != nil {
		return nil, err
	}
	t.b = b
	return t, nil
}

// trayItems leaves out items' Keys and Roles, in a copy, returning their
// numbering.
func trayItems(items *[]MenuItem) []MenuItem {
	*items = cloneMenu(*items)
	var flat []MenuItem
	walkMenu(*items, 0, func(_ int, it *MenuItem) {
		it.Key, it.Role = "", NoRole
		flat = append(flat, *it)
	})
	return flat
}

// SetIcon changes the icon's image.
func (t *Tray) SetIcon(img image.Image) error { return t.b.setIcon(iconImage(img)) }

// SetTooltip changes the icon's tooltip.
func (t *Tray) SetTooltip(text string) error { return t.b.setTooltip(text) }

// SetMenu changes the icon's menu, nil none.
func (t *Tray) SetMenu(items []MenuItem) error {
	flat := trayItems(&items)
	t.mu.Lock()
	t.items = flat
	t.mu.Unlock()
	return t.b.setMenu(items)
}

// Close takes the icon out of the tray.
func (t *Tray) Close() error { return t.b.close() }

func (t *Tray) clicked() {
	if t.onClick != nil {
		t.onClick()
	}
}

// chosen calls OnMenu for the menu's item numbered n.
func (t *Tray) chosen(n int) {
	t.mu.Lock()
	ok := n >= 0 && n < len(t.items)
	var it MenuItem
	if ok {
		it = t.items[n]
	}
	t.mu.Unlock()
	if ok && !it.Separator && !it.Disabled && len(it.Items) == 0 && t.onMenu != nil {
		t.onMenu(it.ID)
	}
}

// iconImage is img as non-premultiplied RGBA from (0, 0), its rows next
// to each other, a 1×1 transparent one if nil.
func iconImage(img image.Image) *image.NRGBA {
	if img == nil {
		return image.NewNRGBA(image.Rect(0, 0, 1, 1))
	}
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) && n.Stride == 4*n.Rect.Dx() {
		return n
	}
	b := img.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(n, n.Rect, img, b.Min, draw.Src)
	return n
}

// scaleIcon is src scaled to w×h, each pixel the average of those of src
// it covers, weighted by their alpha.
func scaleIcon(src *image.NRGBA, w, h int) *image.NRGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	if sw == w && sh == h {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0 := y * sh / h
		y1 := max((y+1)*sh/h, y0+1)
		for x := range w {
			x0 := x * sw / w
			x1 := max((x+1)*sw/w, x0+1)
			var r, g, b, a, n uint64
			for sy := y0; sy < y1; sy++ {
				p := src.Pix[src.PixOffset(x0, sy):]
				for sx := x0; sx < x1; sx++ {
					al := uint64(p[3])
					r, g, b, a, n = r+uint64(p[0])*al, g+uint64(p[1])*al, b+uint64(p[2])*al, a+al, n+1
					p = p[4:]
				}
			}
			o := dst.PixOffset(x, y)
			if a > 0 {
				dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2] = uint8(r/a), uint8(g/a), uint8(b/a)
			}
			dst.Pix[o+3] = uint8(a / n)
		}
	}
	return dst
}
