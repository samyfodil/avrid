package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// spinAt reports whether page point (x, y) is on the spin button of
// number input t, one the user can press, and whether on its down half.
// The button takes the end of t's content box, as wide as the layout
// draws it; it is as tall as the line of text centered in the content
// box, but here it is taken to fill it, its halves meeting at its middle
// either way.
func (p *Page) spinAt(t Node, x, y float64) (on, down bool) {
	if !t.isHTML() || !p.doc.IsHTML(t.ref(), dom.TagInput) || t.InputType() != "number" || t.Disabled() || t.HasAttr("readonly") {
		return false, false
	}
	r := p.styleOf(t.ref())
	cx, cy, ok := p.origin(t, true)
	if r == 0 || !ok {
		return false, false
	}
	s := style.Get(p.mem, r)
	_, _, w, h, _ := t.Bounds()
	cw := w - float64(s.Border[style.Left]+s.Border[style.Right]+s.Pad[style.Left]+s.Pad[style.Right])
	ch := h - float64(s.Border[style.Top]+s.Border[style.Bottom]+s.Pad[style.Top]+s.Pad[style.Bottom])
	sw := min(float64(layout.SpinWidth(p.mem, s)), cw)
	x0 := cx + cw - sw
	if s.RTL() {
		x0 = cx
	}
	if sw <= 0 || x < x0 || x >= x0+sw || y < cy || y >= cy+ch {
		return false, false
	}
	return true, y >= cy+ch/2
}

// spinPress has the main button pressed at (x, y), the mousedown not
// canceled, press number input t's spin button if it is there, as
// Blink's does: t takes focus with its text all selected, steps up or
// down, and captures the pointer; held, it steps again after
// repeatDelay, then every repeatEvery, up or down as the mouse is over
// the button's top or bottom half, until released. It reports whether
// it pressed it.
func (p *Page) spinPress(t Node, x, y float64) bool {
	on, down := p.spinAt(t, x, y)
	if !on {
		return false
	}
	p.events.pressing = true
	p.setFocus(t, false)
	p.events.pressing = false
	if p.Focused() == t {
		s := p.selOf(t)
		s.start, s.end, s.back = 0, len(t.Value()), false
		p.selMoved(s)
	}
	ev := &p.events
	ev.spinning, ev.spinDown, ev.spinNext = t, down, p.holdNow()
	t.SetPointerCapture()
	p.changed()
	p.spin(t, spinBy(down))
	return true
}

func spinBy(down bool) int64 {
	if down {
		return -1
	}
	return 1
}

// spinMove notes the mouse at y over the spin button held, which steps
// up or down as it is over its top or bottom half, wherever it is across.
func (p *Page) spinMove(x, y float64) {
	t := p.events.spinning
	if t.IsZero() {
		return
	}
	_, cy, ok := p.origin(t, true)
	r := p.styleOf(t.ref())
	if !ok || r == 0 {
		return
	}
	s := style.Get(p.mem, r)
	_, _, _, h, _ := t.Bounds()
	ch := h - float64(s.Border[style.Top]+s.Border[style.Bottom]+s.Pad[style.Top]+s.Pad[style.Bottom])
	if down := y >= cy+ch/2; down != p.events.spinDown {
		p.events.spinDown = down
		p.changed()
	}
}

// spinHeld steps the number input whose spin button is held again for
// each time it repeats until the time now.
func (p *Page) spinHeld() {
	ev := &p.events
	for !ev.spinning.IsZero() && ev.spinNext.due(p) {
		p.spin(ev.spinning, spinBy(ev.spinDown))
	}
}

// spinEnd releases the spin button held, firing change at its input if
// the presses changed its value.
func (p *Page) spinEnd() {
	t := p.events.spinning
	if t.IsZero() {
		return
	}
	p.events.spinning = Node{}
	t.ReleasePointerCapture()
	p.changed()
	p.commitEdit(t)
}

// spinWheel steps number input t up for the wheel turned up by dy, or
// down for it turned down, if t has focus and the user can change it, as
// Blink's spin button takes the wheel, reporting whether it took it.
func (p *Page) spinWheel(t Node, dy float64) bool {
	if dy == 0 || p.Focused() != t || t.InputType() != "number" || t.Disabled() || t.HasAttr("readonly") {
		return false
	}
	p.spin(t, spinBy(dy > 0))
	return true
}
