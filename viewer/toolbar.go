package viewer

import (
	"context"
	"image"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// barHeight is the toolbar's height, px.
const barHeight = 40

const toolbarHTML = `<!doctype html>
<html><head><style>
html, body { margin: 0; height: 40px; overflow: hidden }
body {
	display: flex; align-items: center; gap: 2px; box-sizing: border-box; padding: 0 8px;
	background: #f1f3f4; border-bottom: 1px solid #d3d6da; font: 14px sans-serif;
}
button {
	width: 32px; height: 32px; padding: 0; border: 0; border-radius: 16px; background: transparent;
	display: flex; align-items: center; justify-content: center;
}
button:hover { background: #e1e3e6 }
button:active { background: #d2d5d9 }
button:disabled { background: transparent; opacity: 0.35 }
svg { width: 18px; height: 18px; fill: none; stroke: #3c4043; stroke-width: 2; stroke-linecap: round; stroke-linejoin: round }
input {
	flex: 1; min-width: 0; height: 30px; margin-left: 6px; box-sizing: border-box; padding: 0 14px;
	border: 1px solid #e1e3e6; border-radius: 15px; background: #fff; color: #202124; font: inherit; outline: none;
}
input:focus { border: 2px solid #1a73e8; padding: 0 13px }
</style></head><body>
<button id=back disabled><svg viewBox="0 0 24 24"><path d="M15 5l-7 7 7 7"/></svg></button>
<button id=forward disabled><svg viewBox="0 0 24 24"><path d="M9 5l7 7-7 7"/></svg></button>
<button id=reload><svg viewBox="0 0 24 24"><path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4.5h-4.5"/></svg></button>
<input id=address spellcheck=false autocomplete=off>
</body></html>`

// toolbar is the strip above the page: back, forward and reload buttons
// and the address field. It is a page of its own, driven from Go, and the
// page's browser.Chrome, which drives the page through its methods.
type toolbar struct {
	p                              *page.Page
	back, forward, reload, address page.Node
	// page is the page the toolbar drives, and closed closes the window.
	page   *browser.Page
	closed func()
	// url is the address of the page, shown again when the field is left
	// unsent; selectOnUp is set from a press into the field that did not
	// have the keyboard, which selects all of it once released.
	url        string
	selectOnUp bool
}

var _ browser.Chrome = (*toolbar)(nil)

func newToolbar(width int, cjk [2][]byte) (*toolbar, error) {
	p, err := page.Open([]byte(toolbarHTML), page.Options{Width: width, Height: barHeight, MinHeight: barHeight,
		MaxHeight: barHeight, CJKFonts: cjk})
	if err != nil {
		return nil, err
	}
	t := &toolbar{p: p, back: p.ElementByID("back"), forward: p.ElementByID("forward"),
		reload: p.ElementByID("reload"), address: p.ElementByID("address")}
	on := func(n page.Node, typ string, fn func(*page.Event)) {
		n.AddEventListener(typ, fn, page.ListenerOptions{})
	}
	for _, c := range []struct {
		n  page.Node
		do func(ctx context.Context, p *browser.Page) error
	}{
		{t.back, goBack},
		{t.forward, goForward},
		{t.reload, reload},
	} {
		// A button leaves the keyboard where it is, as Chrome's do.
		on(c.n, "mousedown", func(e *page.Event) { e.PreventDefault() })
		on(c.n, "click", func(*page.Event) { t.do(c.do) })
	}
	on(t.address, "keydown", func(e *page.Event) {
		switch e.Key {
		case "Enter":
			e.PreventDefault()
			u := browser.URL(t.address.Value())
			t.url = u
			t.address.Blur()
			t.do(func(ctx context.Context, p *browser.Page) error {
				_, err := p.Goto(ctx, u, browser.GotoOptions{})
				return err
			})
		case "Escape":
			e.PreventDefault()
			t.address.Blur()
		}
	})
	// The field shows the page's address again once left, as Chrome's
	// omnibox does.
	on(t.address, "blur", func(*page.Event) { t.setURL(t.url) })
	// The first click into the field selects all of it.
	on(t.address, "mousedown", func(*page.Event) { t.selectOnUp = !t.addressFocused() })
	on(t.address, "mouseup", func(*page.Event) {
		if t.selectOnUp && t.addressFocused() {
			if s, end, _ := t.address.Selection(); s == end {
				t.address.Select()
			}
		}
		t.selectOnUp = false
	})
	return t, nil
}

func goBack(ctx context.Context, p *browser.Page) error {
	_, err := p.Back(ctx, browser.GotoOptions{})
	return err
}

func goForward(ctx context.Context, p *browser.Page) error {
	_, err := p.Forward(ctx, browser.GotoOptions{})
	return err
}

func reload(ctx context.Context, p *browser.Page) error {
	_, err := p.Reload(ctx, browser.GotoOptions{})
	return err
}

// do has fn act on the page, on a goroutine of its own, as the toolbar's
// methods run on the page's goroutine, which the page's methods wait for.
// What becomes of it shows in the page and the toolbar.
func (t *toolbar) do(fn func(ctx context.Context, p *browser.Page) error) {
	go fn(context.Background(), t.page)
}

func (t *toolbar) Page() *page.Page { return t.p }

func (t *toolbar) Height() int { return barHeight }

// Shortcut acts on the browser's own input, with Command for Control on
// macOS: Alt+Left, Command+[ or the mouse's back button go back,
// Alt+Right, Command+] or its forward button forward, F5 or Ctrl+R
// reload, Ctrl+L, Alt+D or F6 go to the address field, and Ctrl+Q or
// Ctrl+W close the window.
func (t *toolbar) Shortcut(e window.Event) bool {
	switch e.Kind {
	case window.MouseDown:
		if e.Button == 3 {
			t.do(goBack)
		} else {
			t.do(goForward)
		}
		return true
	case window.MouseUp:
		return true
	case window.KeyDown:
	default:
		return false
	}
	ctrl := e.Mods.Ctrl || e.Mods.Meta
	switch {
	case e.Mods.Alt && e.Key == "ArrowLeft" || e.Mods.Meta && e.Key == "[":
		t.do(goBack)
	case e.Mods.Alt && e.Key == "ArrowRight" || e.Mods.Meta && e.Key == "]":
		t.do(goForward)
	case e.Key == "F5" || ctrl && e.Key == "r":
		t.do(reload)
	case ctrl && e.Key == "l" || e.Mods.Alt && e.Key == "d" || e.Key == "F6":
		t.address.Focus()
		t.address.Select()
	case ctrl && (e.Key == "q" || e.Key == "w"):
		t.closed()
	default:
		return false
	}
	return true
}

// Location shows url in the address field, unless someone is typing
// there, and enables the back and forward buttons that have somewhere to
// go.
func (t *toolbar) Location(url string, back, forward bool) {
	t.url = url
	if !t.addressFocused() {
		t.setURL(url)
	}
	for _, c := range []struct {
		n  page.Node
		on bool
	}{{t.back, back}, {t.forward, forward}} {
		if c.on && c.n.HasAttr("disabled") {
			c.n.RemoveAttr("disabled")
		} else if !c.on && !c.n.HasAttr("disabled") {
			c.n.SetAttr("disabled", "")
		}
	}
}

func (t *toolbar) setURL(u string) {
	if t.address.Value() != u {
		t.address.SetValue(u)
	}
}

func (t *toolbar) addressFocused() bool {
	f := t.p.Focused()
	return !f.IsZero() && f.Handle() == t.address.Handle()
}

// image is the toolbar's pixels, for tests.
func (t *toolbar) image() *image.RGBA {
	if t.p.Dirty() {
		t.p.Render()
	}
	return t.p.Image()
}
