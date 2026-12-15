package layout

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// SpinPress is the number input whose spin button the main button holds,
// at its down half if Down, else its up one.
type SpinPress struct {
	Box  dom.Ref
	Down bool
}

// SpinWidth is how wide the spin button at the end of the content box of
// a number input with style s is, shown or not: as wide as a scroll bar,
// as Chrome's takes the size of a scroll bar's arrow button, unless the
// author's style for it drops its look or its box.
func SpinWidth(mem *pagemem.Memory, s *style.Style) float32 {
	if r := s.X(mem).Inner; r != 0 {
		if sp := style.Get(mem, r); sp.Display == style.DisplayNone || sp.X(mem).NoAppearance {
			return 0
		}
	}
	return style.ScrollbarWidth
}

// spinShown reports whether number input n shows its spin button: while
// it is enabled and not read-only, and focused or under the mouse.
func (e *engine) spinShown(n dom.Ref) bool {
	d := e.doc
	if css.Disabled(d, n) {
		return false
	}
	if _, ro := d.Attr(n, "readonly"); ro {
		return false
	}
	if n == e.focus && !d.Blurred {
		return true
	}
	for h := d.Hover; h != 0; h = d.Parent(h) {
		if h == n {
			return true
		}
	}
	return false
}

// spin draws number input n's spin button over (x, y, w, h), as Chrome
// paints it: two scroll bar arrow buttons, up over down, each half its
// height in whole pixels, the one the main button holds pressed. Unlike
// a scroll bar's, an arrow the mouse is only over looks as it was.
func (e *engine) spin(n dom.Ref, s *style.Style, x, y, w, h float32) {
	track, ink, held := barColors(s.Scheme == style.SchemeDark)
	bx, by := snap(x), snap(y)
	bw, half := snap(x+w)-bx, (snap(y+h)-by)/2
	for i := range int32(2) {
		pressed := e.res != nil && e.res.Spin.Box == n && e.res.Spin.Down == (i == 1)
		color := ink
		if pressed {
			color = held
		}
		hy := by + i*half
		e.rect(float32(bx), float32(hy), float32(bw), float32(half), track)
		e.barArrow(bx, hy, bw, half, int(i), pressed, color)
	}
}
