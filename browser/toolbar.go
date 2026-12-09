package browser

import (
	"image"

	"github.com/samyfodil/avrid/page"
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
// and the address field. It is a page of its own, driven from Go.
type toolbar struct {
	p                              *page.Page
	back, forward, reload, address page.Node
}

func newToolbar(b *Browser) (*toolbar, error) {
	p, err := page.Open([]byte(toolbarHTML), page.Options{Width: b.w, Height: barHeight, MinHeight: barHeight,
		MaxHeight: barHeight, CJKFonts: b.opt.CJKFonts})
	if err != nil {
		return nil, err
	}
	t := &toolbar{p: p, back: p.ElementByID("back"), forward: p.ElementByID("forward"),
		reload: p.ElementByID("reload"), address: p.ElementByID("address")}
	on := func(n page.Node, typ string, fn func(*page.Event)) {
		n.AddEventListener(typ, fn, page.ListenerOptions{})
	}
	on(t.back, "click", func(*page.Event) { b.later(b.goBack) })
	on(t.forward, "click", func(*page.Event) { b.later(b.goForward) })
	on(t.reload, "click", func(*page.Event) { b.later(b.reload) })
	on(t.address, "keydown", func(e *page.Event) {
		switch e.Key {
		case "Enter":
			e.PreventDefault()
			u := URL(t.address.Value())
			b.later(func() {
				b.focusPage()
				b.visit(u)
			})
		case "Escape":
			e.PreventDefault()
			b.later(b.focusPage)
		}
	})
	return t, nil
}

// The toolbar's methods do nothing for a nil toolbar, a bare browser's.

// image is the toolbar's pixels, rendered again if it changed.
func (t *toolbar) image() *image.RGBA {
	if t.p.Dirty() {
		t.p.Render()
	}
	return t.p.Image()
}

func (t *toolbar) setURL(u string) {
	if t != nil && t.address.Value() != u {
		t.address.SetValue(u)
	}
}

// setHistory enables the back and forward buttons that have somewhere to
// go.
func (t *toolbar) setHistory(back, forward bool) {
	if t == nil {
		return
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

func (t *toolbar) addressFocused() bool {
	if t == nil {
		return false
	}
	f := t.p.Focused()
	return !f.IsZero() && f.Handle() == t.address.Handle()
}

// editAddress gives the address field the keyboard, its text selected.
func (t *toolbar) editAddress() {
	if t != nil {
		t.address.Focus()
		t.address.Select()
	}
}

func (t *toolbar) blur() {
	if t != nil {
		t.address.Blur()
	}
}

func (t *toolbar) dirty() bool { return t != nil && t.p.Dirty() }

// setFocus tells the toolbar whether the window has the keyboard.
func (t *toolbar) setFocus(on bool) {
	if t != nil {
		t.p.SetWindowFocus(on)
	}
}

func (t *toolbar) resize(w int) {
	if t != nil {
		t.p.SetViewport(w, barHeight)
	}
}

func (t *toolbar) close() {
	if t != nil {
		t.p.Close()
	}
}
