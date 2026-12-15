package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// onSearchCancel reports whether page point (x, y) is on the cancel button
// of search field t, one the user can press: with a value, enabled and not
// read-only.
func (p *Page) onSearchCancel(t Node, x, y float64) bool {
	if !t.isHTML() || !p.doc.IsHTML(t.ref(), dom.TagInput) || t.InputType() != "search" || t.Disabled() || t.HasAttr("readonly") || t.Value() == "" {
		return false
	}
	r := p.styleOf(t.ref())
	cx, cy, ok := p.origin(t, true)
	if r == 0 || !ok {
		return false
	}
	s := style.Get(p.mem, r)
	_, _, w, h, _ := t.Bounds()
	cw := w - float64(s.Border[style.Left]+s.Border[style.Right]+s.Pad[style.Left]+s.Pad[style.Right])
	ch := h - float64(s.Border[style.Top]+s.Border[style.Bottom]+s.Pad[style.Top]+s.Pad[style.Bottom])
	bx, size, _, _ := layout.CancelButton(p.mem, s, float32(cw))
	x0, y0 := cx+float64(bx), cy+(ch-float64(size))/2
	return size > 0 && x >= x0 && x < x0+float64(size) && y >= y0 && y < y0+float64(size)
}

// clearSearch empties search field t for the click on its cancel button,
// as Blink's does: input if it has focus, else change, then search.
func (p *Page) clearSearch(t Node) {
	if t.Value() != "" {
		p.noteEdit(t)
		t.SetValue("")
		if p.Focused() == t {
			t.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true})
		} else {
			p.commitEdit(t)
		}
	}
	t.Dispatch(&Event{Type: "search", Bubbles: true, Trusted: true})
}
