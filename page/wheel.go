package page

import (
	"math"
	"runtime"
	"slices"
	"time"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/internal/scrollcurve"
	"github.com/samyfodil/avrid/layout"
)

// A scrollTarget is what a wheel scrolls: the viewport, box n, or the
// viewport of n, an about:blank frame's document; or nothing.
type scrollTarget struct {
	kind uint8
	n    dom.Ref
}

const (
	toNothing uint8 = iota
	toViewport
	toBox
	toFrameDoc
)

// inner reports whether t is in the page rather than its viewport.
func (t scrollTarget) inner() bool { return t.kind == toBox || t.kind == toFrameDoc }

// A wheelAnim is a scroll a wheel animates, as Blink's ScrollAnimator
// does a notch's, or the keys, or a script's smooth scroll, which script
// says: of t, along c from start on the page's clock, or from the next
// frame while waits.
type wheelAnim struct {
	t             scrollTarget
	c             scrollcurve.Curve
	start         time.Duration
	script, waits bool
}

// A wheelLatch is the target the notches of a wheel's turn scroll, as
// Chrome latches the scroll of each of its gestures to one: chosen by
// the first, which first scrolled, and took tells whether that scrolled,
// moved whether the turn has moved it yet.
type wheelLatch struct {
	on          bool
	t           scrollTarget
	first       [2]float64
	took, moved bool
}

// boxAt is where box n is scrolled to and its scroller, in the view of
// the about:blank frame it is in if it is in one: nil if it does not
// scroll its overflow.
func (p *Page) boxAt(n dom.Ref) (at [2]int32, k *layout.Scroller) {
	if !p.view && len(p.frameDocs) > 0 && p.inFrame(p.shadowTop(n)) {
		if m, ok := p.node(n).viewed(); ok {
			m.p.in(func() { at, k = m.p.boxAt(n) })
			return at, k
		}
	}
	return p.scrolls[n], p.scrollerOf(n)
}

// offset is where t is scrolled to.
func (p *Page) offset(t scrollTarget) [2]float64 {
	switch t.kind {
	case toViewport:
		return [2]float64{float64(p.scrollX), float64(p.scroll)}
	case toBox:
		at, _ := p.boxAt(t.n)
		return [2]float64{float64(at[0]), float64(at[1])}
	case toFrameDoc:
		return [2]float64{0, float64(p.frameDocs[t.n].scroll)}
	}
	return [2]float64{}
}

// clampTo is offset at of t within how far it scrolls, along the axes
// the user may scroll it; along the others, where it is.
func (p *Page) clampTo(t scrollTarget, at [2]float64) [2]float64 {
	cur := p.offset(t)
	axis := func(i int, user bool, lo, hi float64) {
		if !user {
			at[i] = cur[i]
			return
		}
		at[i] = min(max(at[i], lo), hi)
	}
	switch t.kind {
	case toViewport:
		axis(0, p.list != nil && userAxis(p.list.OverflowX), 0, float64(p.maxScrollX()))
		axis(1, p.userScrolls(), 0, float64(p.maxScroll()))
	case toBox:
		_, k := p.boxAt(t.n)
		if k == nil {
			return cur
		}
		const far = 1 << 30
		l0, t0 := k.Clamp(-far, -far)
		l1, t1 := k.Clamp(far, far)
		axis(0, userAxis(k.OverflowX), float64(l0), float64(l1))
		axis(1, userAxis(k.OverflowY), float64(t0), float64(t1))
	case toFrameDoc:
		v := p.viewFor(t.n)
		if v == nil {
			return cur
		}
		axis(0, false, 0, 0)
		axis(1, v.userScrolls(), 0, float64(v.maxScroll()))
	default:
		return cur
	}
	return at
}

// scrollTargetTo scrolls t to offset at, to the nearest pixel.
func (p *Page) scrollTargetTo(t scrollTarget, at [2]float64) {
	switch t.kind {
	case toViewport:
		p.scrollTo(at[1])
		p.scrollToX(at[0])
	case toBox:
		p.scrollBox(t.n, int32(math.Round(at[0])), int32(math.Round(at[1])))
	case toFrameDoc:
		p.setFrameDocScroll(t.n, int(math.Round(at[1])))
	}
}

// canTake reports whether t can scroll by d from where it is, as Blink
// asks of each box on a wheel's way as a gesture begins.
func (p *Page) canTake(t scrollTarget, d [2]float64) bool {
	cur := p.offset(t)
	return p.clampTo(t, [2]float64{cur[0] + d[0], cur[1] + d[1]}) != cur
}

// animOf is the index of t's wheel animation, -1 if it has none.
func (p *Page) animOf(t scrollTarget) int {
	return slices.IndexFunc(p.wheelAnims, func(a wheelAnim) bool { return a.t == t })
}

// stopWheel ends t's wheel animation, if it has one, where it is, as a
// scroll that is not the wheel's cancels it in Blink.
func (p *Page) stopWheel(t scrollTarget) {
	p.moving(t)
	if i := p.animOf(t); i >= 0 {
		p.wheelAnims = slices.Delete(p.wheelAnims, i, i+1)
	}
}

// scrollNow is the time on the page's clock a wheel turned now turns
// at: the time of the last frame, and since, what the clock of the
// page's scripts saw go by.
func (p *Page) scrollNow() time.Duration {
	if !p.scrollTicked {
		return p.now
	}
	t := p.scrollTick
	if p.events.clock != nil && p.scrollClock >= 0 {
		t += time.Duration((p.events.clock() - p.scrollClock) * float64(time.Millisecond))
	}
	return max(t, p.scrollTick)
}

// userScroll scrolls t by d as a notch of a wheel does, or the keys if
// keys is set, animated as Blink's ScrollAnimator animates it: on to d
// beyond where an animation it has goes, within how far it scrolls. It
// reports whether t took the scroll: it has an animation, which latches
// a gesture's notches to it even once it goes no farther, or it can move.
func (p *Page) userScroll(t scrollTarget, d [2]float64, keys bool) bool {
	if i := p.animOf(t); i >= 0 && p.wheelAnims[i].script {
		p.wheelAnims = slices.Delete(p.wheelAnims, i, i+1)
	}
	if i := p.animOf(t); i >= 0 {
		a := &p.wheelAnims[i]
		to := a.c.Target()
		if to2 := p.clampTo(t, [2]float64{to[0] + d[0], to[1] + d[1]}); to2 != to {
			a.c.Retarget(p.scrollNow()-a.start, to2)
		}
		return true
	}
	cur := p.offset(t)
	to := p.clampTo(t, [2]float64{cur[0] + d[0], cur[1] + d[1]})
	if to == cur {
		return false
	}
	c := scrollcurve.New(cur, to)
	if keys {
		c = scrollcurve.NewKeys(cur, to)
	}
	p.wheelAnims = append(p.wheelAnims, wheelAnim{t: t, c: c, start: p.scrollNow()})
	return true
}

// AnimateScrolls moves the scrolls the wheel animates on to where they
// are at t on the page's clock, as Blink ticks its scroll animations as
// a frame begins, before its scroll events.
func (p *Page) AnimateScrolls(t time.Duration) {
	p.scrollTick, p.scrollClock, p.scrollTicked = t, -1, true
	if p.events.clock != nil {
		p.scrollClock = p.events.clock()
	}
	p.scrollEnds, p.endsNext = append(p.scrollEnds, p.endsNext...), p.endsNext[:0]
	keep := p.wheelAnims[:0]
	for _, a := range p.wheelAnims {
		if a.waits {
			a.start, a.waits = t, false
		}
		e := t - a.start
		p.scrollTargetTo(a.t, p.clampTo(a.t, a.c.At(e)))
		switch {
		case e <= a.c.Duration():
			keep = append(keep, a)
		case p.held(a.t):
			p.latch.moved = true
		default:
			p.endsNext = append(p.endsNext, a.t)
		}
	}
	clear(p.wheelAnims[len(keep):])
	p.wheelAnims = keep
}

// held reports whether the turn of the wheel going on holds t, which
// ends its scroll only once the turn ends.
func (p *Page) held(t scrollTarget) bool { return p.latch.on && p.latch.t == t }

// targetOf is the scroll target whose scroll events fire at n: the
// viewport, at the document; a frame's, at its document; or box n.
func (p *Page) targetOf(n Node) scrollTarget {
	switch r := n.ref(); {
	case r == p.doc.Root:
		return scrollTarget{kind: toViewport}
	case p.frameDocs[r].el != 0:
		return scrollTarget{toFrameDoc, r}
	default:
		return scrollTarget{toBox, r}
	}
}

// ScrollEnds reports whether a scrollend event follows the scroll event
// that fires at n as a frame renders, as in Chrome: unless it scrolls on,
// animated or held by a turn of the wheel, or its animation has just
// ended, which ends it as the next frame renders.
func (p *Page) ScrollEnds(n Node) bool {
	t := p.targetOf(n)
	if i := slices.Index(p.scrollEnds, t); i >= 0 {
		p.scrollEnds = slices.Delete(p.scrollEnds, i, i+1)
		return true
	}
	if p.held(t) {
		p.latch.moved = true
		return false
	}
	return p.animOf(t) < 0 && !slices.Contains(p.endsNext, t)
}

// EndedScrolls is where the scrollend events fire, as a frame renders,
// of the scrolls that ended with no scroll event in it: the documents of
// viewports and the boxes, in the order they ended.
func (p *Page) EndedScrolls() []Node {
	if len(p.scrollEnds) == 0 {
		return nil
	}
	ns := make([]Node, len(p.scrollEnds))
	for i, t := range p.scrollEnds {
		ns[i] = p.node(t.n)
		if t.kind == toViewport {
			ns[i] = p.Document()
		}
	}
	p.scrollEnds = p.scrollEnds[:0]
	return ns
}

// WheelEnded ends the turn of the wheel going on, as Chrome's
// MouseWheelPhaseHandler ends one half a second after its last notch:
// what it scrolled, once still, has its scrollend event as the next
// frame renders.
func (p *Page) WheelEnded() {
	l := &p.latch
	if !l.on {
		return
	}
	l.on = false
	if l.moved && p.animOf(l.t) < 0 {
		p.endsNext = append(p.endsNext, l.t)
	}
}

// Glided scrolls the viewport by dy px for a turn of the wheel the
// window's goroutine glides it for, held by that turn until WheelEnded.
func (p *Page) Glided(dy float64) {
	if v := (scrollTarget{kind: toViewport}); !p.held(v) {
		p.latch = wheelLatch{on: true, t: v, took: true}
	}
	p.Wheel(0, dy)
}

// WheelTurned turns the wheel at page point (x, y) by (dx, dy) px with
// modifiers m held, a notch of a mouse's wheel rather than a touchpad's
// exact scroll, which WheelAt is: as WheelAt but that it scrolls the
// target the turn it is part of latched to, which begins says it begins,
// animated, as Chrome scrolls for the notches of a wheel. It reports
// whether that is a box rather than the viewport.
func (p *Page) WheelTurned(x, y, dx, dy float64, m Mods, begins bool) bool {
	return p.wheelAt(x, y, dx, dy, m, func(c *Page, fx, fy float64) {
		c.WheelTurned(fx, fy, dx, dy, m, begins)
	}, func(n Node) bool { return p.turnScroll(n, dx, dy, m, begins) })
}

// turnScroll scrolls for a notch of the wheel turned by (dx, dy) over n
// with modifiers m: what the turn it is part of latched to, which begins
// a turn, or one that has not scrolled and turns the other way. Chrome
// latches it to the first from n up that can scroll that way, or that
// keeps a wheel from going on with overscroll-behavior, or else the
// viewport. It reports whether that is a box rather than the viewport.
func (p *Page) turnScroll(n Node, dx, dy float64, m Mods, begins bool) bool {
	if m.Shift && dx == 0 && runtime.GOOS != "darwin" {
		dx, dy = dy, 0
	}
	d := [2]float64{dx, dy}
	l := &p.latch
	if begins || !l.on || !l.took && !sameWay(d, l.first) {
		*l = wheelLatch{on: true, t: p.latchFor(n, d), first: d}
		l.took = p.userScroll(l.t, d, false)
		return l.t.inner()
	}
	p.userScroll(l.t, d, false)
	return l.t.inner()
}

// sameWay reports whether a turn by a goes the way one by b does along
// each axis, as Chrome asks whether a wheel turned back.
func sameWay(a, b [2]float64) bool {
	for i := range a {
		if !(a[i] == 0 && b[i] == 0 || a[i]*b[i] > 0) {
			return false
		}
	}
	return true
}

// latchFor is what a turn of the wheel by d over n latches to.
func (p *Page) latchFor(n Node, d [2]float64) scrollTarget {
	var t scrollTarget
	if !n.IsZero() && p.scrollChain(n.ref(), func(a dom.Ref, doc bool) bool {
		if doc {
			t = scrollTarget{toFrameDoc, a}
			return p.canTake(t, d)
		}
		t = scrollTarget{toBox, a}
		return p.canTake(t, d) || p.contained(a, d[0], d[1])
	}) {
		return t
	}
	return scrollTarget{kind: toViewport}
}

// WheelHeard has the page hear the wheel turned at page point (x, y) by
// (dx, dy) px with modifiers m held, for which its viewport scrolls apart
// from it, as Chrome's compositor scrolls it first: a wheel event that
// cannot be canceled, at the element there, if a listener for it is on
// its way, and the step of a focused number input under it.
func (p *Page) WheelHeard(x, y, dx, dy float64, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	if n := p.targetAt(x, y); !n.IsZero() && p.listened(n, "wheel", true) {
		n.Dispatch(&Event{Type: "wheel", Bubbles: true, Trusted: true, X: x, Y: y,
			Buttons: p.events.held, Mods: m, DeltaX: dx, DeltaY: dy})
		p.spinWheel(n, dy)
	}
}

// A WheelRegion is a rectangle of the viewport, as last rendered, over
// which the wheel may scroll something other than it, which the page is
// asked about first, as Chrome's compositor hands the main thread a
// wheel turned over a region it cannot settle itself: a box that scrolls
// up if Up is set and down if Down is, one that keeps a wheel from going
// on, the frame of another document, or a listener that may cancel the
// wheel, any way, which Always says.
type WheelRegion struct {
	X0, Y0, X1, Y1   float64
	Up, Down, Always bool
}

// WheelRegions adds to into the page's WheelRegions.
func (p *Page) WheelRegions(into []WheelRegion) []WheelRegion {
	if p.list == nil {
		return into
	}
	sx, sy := p.ScrollPosition()
	add := func(n dom.Ref, r WheelRegion) {
		x, y, w, h, ok := p.node(n).Bounds()
		if !ok || w <= 0 || h <= 0 {
			return
		}
		r.X0, r.Y0, r.X1, r.Y1 = x-sx, y-sy, x+w-sx, y+h-sy
		into = append(into, r)
	}
	whole := false
	for r, ls := range p.events.byNode {
		if !slices.ContainsFunc(ls, func(l *listener) bool { return l.typ == "wheel" && !l.removed && !l.opt.Passive }) {
			continue
		}
		if r == windowRef || r == p.doc.Root || r == p.DocumentElement().ref() {
			whole = true
			continue
		}
		if p.doc.IsElement(r) && p.connectedAnywhere(r) {
			add(r, WheelRegion{Always: true})
		}
	}
	if whole {
		w, h := p.Viewport()
		into = append(into, WheelRegion{X1: float64(w), Y1: float64(h), Always: true})
	}
	for _, fd := range p.frameDocs {
		add(fd.el, WheelRegion{Always: true})
	}
	for el := range p.liveFrames {
		add(el, WheelRegion{Always: true})
	}
	for _, k := range p.list.Scrollers.Slice() {
		t := scrollTarget{toBox, k.Node}
		up, down := p.canTake(t, [2]float64{0, -1}), p.canTake(t, [2]float64{0, 1})
		always := p.contained(k.Node, 0, 1)
		if up || down || always {
			add(k.Node, WheelRegion{Up: up, Down: down, Always: always})
		}
	}
	return into
}
