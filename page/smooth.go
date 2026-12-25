package page

import (
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/internal/scrollcurve"
)

// A ScrollBehavior is how a scroll a script asks for moves, as the
// behavior of its options says: as the scroll-behavior of what scrolls
// has it, at once, or smoothly.
type ScrollBehavior uint8

const (
	ScrollAuto ScrollBehavior = iota
	ScrollInstant
	ScrollSmooth
)

// A smoothing is what the scrolls of a Scrolling call moved: each target
// and where it was before, with whether a scroll event was due for it
// then and the animation it had.
type smoothing struct {
	moved []smoothed
}

type smoothed struct {
	t    scrollTarget
	from [2]float64
	due  bool
	anim *wheelAnim
}

// Scrolling runs scroll, which scrolls the viewports and boxes of the
// page as a script asks, each moving as behavior b says. One that is to
// move smoothly goes back to where it was and glides from there to where
// scroll put it, as Blink's ProgrammaticScrollAnimator animates a smooth
// scroll from its first frame, unless it already glides there; so a
// scroll that moves boxes inside others to bring something into view
// glides them all to where they come to.
func (p *Page) Scrolling(b ScrollBehavior, scroll func()) {
	if b == ScrollInstant || p.smoothing != nil {
		scroll()
		return
	}
	s := &smoothing{}
	p.smoothing = s
	scroll()
	p.smoothing = nil
	for _, m := range s.moved {
		to := p.offset(m.t)
		if to == m.from || b == ScrollAuto && !p.smoothStyle(m.t) {
			continue
		}
		p.scrollTargetTo(m.t, m.from)
		p.undue(m.t, m.due)
		if a := m.anim; a != nil && a.script && a.c.Target() == to {
			p.wheelAnims = append(p.wheelAnims, *a)
			continue
		}
		p.wheelAnims = append(p.wheelAnims, wheelAnim{t: m.t, c: scrollcurve.NewScript(m.from, to), script: true, waits: true})
	}
}

// moving notes that a scroll a script asks for moves t, for Scrolling,
// with the animation it has, which the scroll stops.
func (p *Page) moving(t scrollTarget) {
	s := p.smoothing
	if s == nil || slices.ContainsFunc(s.moved, func(m smoothed) bool { return m.t == t }) {
		return
	}
	m := smoothed{t: t, from: p.offset(t), due: p.scrollDue(t)}
	if i := p.animOf(t); i >= 0 {
		a := p.wheelAnims[i]
		m.anim = &a
	}
	s.moved = append(s.moved, m)
}

// scrollDue reports whether a scroll event is due for t.
func (p *Page) scrollDue(t scrollTarget) bool {
	switch t.kind {
	case toViewport:
		return p.scrolled
	case toBox:
		return slices.Contains(p.boxScrolled, t.n)
	case toFrameDoc:
		return p.frameDocs[t.n].scrolled
	}
	return false
}

// undue has a scroll event due for t only if due, as before a scroll
// Scrolling took back.
func (p *Page) undue(t scrollTarget, due bool) {
	if due {
		return
	}
	if i := slices.Index(p.scrollOrder, t); i >= 0 {
		p.scrollOrder = slices.Delete(p.scrollOrder, i, i+1)
	}
	switch t.kind {
	case toViewport:
		p.scrolled = false
	case toBox:
		if i := slices.Index(p.boxScrolled, t.n); i >= 0 {
			p.boxScrolled = slices.Delete(p.boxScrolled, i, i+1)
		}
	case toFrameDoc:
		if fd, ok := p.frameDocs[t.n]; ok {
			fd.scrolled = false
			p.frameDocs[t.n] = fd
		}
	}
}

// smoothStyle reports whether t's scroll-behavior is smooth: the root
// element's, for a viewport.
func (p *Page) smoothStyle(t scrollTarget) bool {
	var el dom.Ref
	switch t.kind {
	case toViewport:
		el = p.DocumentElement().ref()
	case toBox:
		el = t.n
	case toFrameDoc:
		for c := p.doc.FirstChild(t.n); c != 0; c = p.doc.Next(c) {
			if p.doc.IsElement(c) {
				el = c
				break
			}
		}
	}
	return el != 0 && p.node(el).ext().SmoothScroll
}
