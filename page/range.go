package page

import (
	"github.com/samyfodil/avrid/decimal"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// slidable reports whether n is a range input the user may move.
func (n Node) slidable() bool {
	return n.isHTML() && n.p.doc.IsHTML(n.ref(), dom.TagInput) && n.InputType() == "range" && !n.Disabled()
}

// sliderOf is where range input n's thumb travels, in page px.
func (p *Page) sliderOf(n Node) (layout.Slider, bool) {
	x, y, ok := p.origin(n, true)
	r := p.styleOf(n.ref())
	if !ok || r == 0 {
		return layout.Slider{}, false
	}
	_, _, w, h, _ := n.Bounds()
	s := style.Get(p.mem, r)
	cw := float32(w) - s.Border[style.Left] - s.Border[style.Right] - s.Pad[style.Left] - s.Pad[style.Right]
	ch := float32(h) - s.Border[style.Top] - s.Border[style.Bottom] - s.Pad[style.Top] - s.Pad[style.Bottom]
	return layout.SliderIn(p.mem, s, [4]float32{float32(x), float32(y), cw, ch}), true
}

// slidePress has the main button pressed at (x, y) on range input t, the
// mousedown not canceled, start dragging its thumb, as Blink's slider
// does: t captures the pointer, and a press off the thumb first moves it
// there. It reports whether that changed t's value.
func (p *Page) slidePress(t Node, x, y float64) bool {
	if !t.slidable() {
		return false
	}
	g, ok := p.sliderOf(t)
	if !ok {
		return false
	}
	t.SetPointerCapture()
	p.events.sliding = t
	p.changed()
	if p.onThumb(t, &g, x, y) {
		p.events.partHeld = t
		return false
	}
	return p.slideTo(t, x)
}

// onThumb reports whether page point (x, y) is on the thumb of range
// input t, whose thumb travels along g.
func (p *Page) onThumb(t Node, g *layout.Slider, x, y float64) bool {
	r, _ := p.doc.StepRangeOf(t.ref(), true)
	frac := float32(0)
	if !r.Min.Equal(r.Max) {
		frac = float32(p.doc.NumberOf(dom.InputRange, p.doc.ScriptValue(t.ref())).Sub(r.Min).Div(r.Max.Sub(r.Min)).Float64())
	}
	hx := float64(g.ThumbX(frac))
	return x >= hx && x < hx+float64(g.Thumb[0]) && y >= float64(g.Top) && y < float64(g.Top+g.Thumb[1])
}

// notePart notes the mouse at page point (x, y) over element t, which is
// over its thumb if t is a range input the user can move, or its button
// if t is a file input, for that to look hovered.
func (p *Page) notePart(t Node, x, y float64) {
	var over Node
	if t.slidable() {
		if g, ok := p.sliderOf(t); ok && p.onThumb(t, &g, x, y) {
			over = t
		}
	} else if p.onFileButton(t, x, y) {
		over = t
	}
	if over != p.events.part {
		p.events.part = over
		p.changed()
	}
}

// onFileButton reports whether page point (x, y) is on the button of file
// input t, one the user can press.
func (p *Page) onFileButton(t Node, x, y float64) bool {
	if !t.isHTML() || !p.doc.IsHTML(t.ref(), dom.TagInput) || t.InputType() != "file" || t.Disabled() {
		return false
	}
	bx, by, bw, bh, ok := p.fileButton(t)
	return ok && x >= bx && x < bx+bw && y >= by && y < by+bh
}

// fileButton is the box layout gives the button of file input t, in page
// coordinates, and whether it has one.
func (p *Page) fileButton(t Node) (x, y, w, h float64, ok bool) {
	r := p.styleOf(t.ref())
	cx, cy, ok := p.origin(t, true)
	if r == 0 || !ok {
		return 0, 0, 0, 0, false
	}
	s := style.Get(p.mem, r)
	_, _, _, th, _ := t.Bounds()
	ch := th - float64(s.Border[style.Top]+s.Border[style.Bottom]+s.Pad[style.Top]+s.Pad[style.Bottom])
	if p.shaping.shaper == nil {
		p.shaping.shaper = layout.NewTextShaper(p.fc, &p.shaping.res, &p.shaping.arena)
	}
	by, bw, bh := p.shaping.shaper.FileButton(s, float32(ch))
	return cx, cy + float64(by), float64(bw), float64(bh), true
}

// partLook is the range thumbs and file buttons the mouse is over, or
// drags, and presses.
func (p *Page) partLook() layout.PartState {
	ev := &p.events
	if s := ev.sliding; !s.IsZero() {
		return layout.PartState{Hover: s.ref(), Press: ev.partHeld.ref()}
	}
	l := layout.PartState{Hover: ev.part.ref()}
	if p.doc.Active != 0 {
		l.Press = ev.partHeld.ref()
	}
	return l
}

// slideTo moves range input t's thumb to page x, as far as its track
// lets it, and fires input if that changes its value, which takes the
// step nearest the thumb's place, reporting whether it did.
func (p *Page) slideTo(t Node, x float64) bool {
	g, ok := p.sliderOf(t)
	if !ok {
		return false
	}
	r, _ := p.doc.StepRangeOf(t.ref(), true)
	frac := decimal.Float(g.RatioAt(float32(x)))
	if g.RTL {
		frac = decimal.Int(1).Sub(frac)
	}
	return p.userSets(t, r.Clamp(r.Min.Add(frac.Mul(r.Max.Sub(r.Min)))))
}

// slideEnd ends the drag of a range input's thumb, firing change at it if
// the drag changed its value.
func (p *Page) slideEnd() {
	t := p.events.sliding
	if t.IsZero() {
		return
	}
	p.events.sliding, p.events.partHeld = Node{}, Node{}
	t.ReleasePointerCapture()
	p.changed()
	p.commitEdit(t)
}

// userSets sets input t's number to v for the user, firing input if that
// changes its value, and reports whether it did.
func (p *Page) userSets(t Node, v decimal.Decimal) bool {
	var buf [64]byte
	s := string(p.doc.SerializeNumber(buf[:0], t.ref(), v))
	if s == string(p.doc.ScriptValue(t.ref())) {
		return false
	}
	p.noteEdit(t)
	t.SetValue(s)
	t.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true})
	return true
}

// slideKey moves range input t's value for key as Blink does, reporting
// whether it takes key: the arrows toward its end and up a step, toward
// its start and down a step down, Page Up and Page Down a tenth of its
// range, at least a step, and Home and End to its ends; input and change
// if that changes it.
func (p *Page) slideKey(t Node, key string) bool {
	if !t.slidable() {
		return false
	}
	d := p.doc
	r, _ := d.StepRangeOf(t.ref(), true)
	cur := d.NumberOf(dom.InputRange, d.ScriptValue(t.ref()))
	step := r.Step
	if !r.HasStep {
		step = r.Max.Sub(r.Min).Div(decimal.Int(100))
	}
	big := decimal.Max(r.Max.Sub(r.Min).Div(decimal.Int(10)), step)
	up, down := "ArrowRight", "ArrowLeft"
	if s := p.styleOf(t.ref()); s != 0 && style.Get(p.mem, s).RTL() {
		up, down = down, up
	}
	var v decimal.Decimal
	switch key {
	case up, "ArrowUp":
		v = cur.Add(step)
	case down, "ArrowDown":
		v = cur.Sub(step)
	case "PageUp":
		v = cur.Add(big)
	case "PageDown":
		v = cur.Sub(big)
	case "Home":
		v = r.Min
	case "End":
		v = r.Max
	default:
		return false
	}
	if p.userSets(t, r.Clamp(v)) {
		p.commitEdit(t)
	}
	return true
}

// spinKey steps number input t up for the up arrow and down for the
// down one, without Alt, as Blink does, reporting whether it takes key:
// input if that changes its value, then change if it is not what it was
// before the user's edits.
func (p *Page) spinKey(t Node, key string, m Mods) bool {
	if t.InputType() != "number" || t.Disabled() || t.HasAttr("readonly") {
		return false
	}
	switch {
	case key == "ArrowUp":
		p.spin(t, 1)
	case key == "ArrowDown" && !m.Alt:
		p.spin(t, -1)
	default:
		return false
	}
	p.commitEdit(t)
	return true
}

// spin steps number input t by n steps for the user, as Blink's
// StepUpFromLayoutObject does: from zero if it has no value, kept in
// range; to its minimum stepping up from below it, or its maximum down
// from above; not at all further past an end; else as stepUp does, once
// beforeinput lets it.
func (p *Page) spin(t Node, n int64) {
	d := p.doc
	r, ok := d.StepRangeOf(t.ref(), false)
	if !ok || !r.HasStep {
		return
	}
	p.noteEdit(t)
	cur := d.NumberOf(dom.InputNumber, d.ScriptValue(t.ref()))
	if !cur.IsFinite() {
		next := r.Step.Mul(decimal.Int(n))
		cur = decimal.Int(0)
		if lo := r.Min.Sub(next); cur.Less(lo) {
			cur = lo
		}
		if hi := r.Max.Sub(next); cur.Greater(hi) {
			cur = hi
		}
		t.setNumber(dom.InputNumber, cur)
	}
	switch {
	case n > 0 && cur.Less(r.Min):
		p.userSets(t, r.Min)
	case n < 0 && cur.Greater(r.Max):
		p.userSets(t, r.Max)
	case n > 0 && !cur.Less(r.Max), n < 0 && !cur.Greater(r.Min):
	default:
		// A step the wrong way is none; the user's steps are first
		// offered to beforeinput, as text the value is set to.
		v, ok := r.StepBy(cur, float64(n))
		if !ok || n < 0 && cur.Less(v) || n > 0 && cur.Greater(v) {
			return
		}
		var buf [64]byte
		e := &Event{Type: "beforeinput", Bubbles: true, Cancelable: true, Trusted: true, InputType: "insertText",
			InputData: string(d.SerializeNumber(buf[:0], t.ref(), v))}
		if t.Dispatch(e) {
			p.userSets(t, v)
		}
	}
}
