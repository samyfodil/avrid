package page

import (
	"image"
	"math"
	"runtime"
	"slices"
	"time"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/paint"
	"github.com/samyfodil/avrid/style"
)

// A page with Options.Scrolled is shown through its viewport, Height
// tall, as a browser window shows one: scrolled by ScrollTo or by the
// user, with a vertical scroll bar at its right that the layout leaves
// room for when the content overflows it, drawn by DrawViewport.

// Chrome's steps off macOS: an arrow or a line of the keyboard scrolls
// lineStep, a page pageFraction of the viewport; a held arrow or track
// scrolls again after repeatDelay, then every repeatEvery.
const (
	lineStep     = 40
	pageFraction = 0.875
	repeatDelay  = 250 * time.Millisecond
	repeatEvery  = 50 * time.Millisecond
)

// barState is the state of the scroll bars the mouse works.
type barState struct {
	// on is set when the last layout left room for the viewport's bar,
	// hon for its horizontal one, bodied once the document was laid out
	// with a body, and hidden while HideBars has the viewport show none.
	on, hon, bodied, hidden bool
	// press is the part pressed, while the mouse button is held, of the
	// vertical bar if vert, else the horizontal one, of box, or of the
	// viewport if box is 0; grab is where along the thumb it was pressed,
	// and at the mouse, where the bar is (see barPoint).
	press layout.BarPart
	box   dom.Ref
	vert  bool
	grab  int32
	at    [2]int32
	// hover is the part the mouse is over, of the bar hoverVert says of
	// hoverBox, and redraw is set when the viewport's bar looks different
	// since DrawViewport drew it.
	hover     layout.BarPart
	hoverBox  dom.Ref
	hoverVert bool
	redraw    bool
	// next times a held arrow or track's scrolls.
	next holdClock
}

// A holdClock times the repeats of a press held: the first repeatDelay
// after it, then every repeatEvery. The page's time stands still between
// the frames that set it, so a press is placed on it once it is next set,
// by what the clock of the page's scripts saw go by since; without that
// clock, at the page's time as it was pressed.
type holdClock struct {
	next time.Duration
	at   float64
}

// holdNow is a holdClock for a press now.
func (p *Page) holdNow() holdClock {
	h := holdClock{next: p.now + repeatDelay, at: -1}
	if p.events.clock != nil {
		h.at = p.events.clock()
	}
	return h
}

// due reports whether the press repeats by the page's time now, moving on
// to the repeat after it if so.
func (h *holdClock) due(p *Page) bool {
	if h.at >= 0 {
		gone := time.Duration((p.events.clock() - h.at) * float64(time.Millisecond))
		h.next, h.at = p.now-max(gone, 0)+repeatDelay, -1
	}
	if h.next > p.now {
		return false
	}
	h.next += repeatEvery
	return true
}

// ScrollPosition is how far the viewport is scrolled, in px, from the
// left and top of the page's canvas, where Node.Bounds places boxes:
// laid out first while a position RestoreScroll asked for waits for a
// layout.
func (p *Page) ScrollPosition() (x, y float64) {
	if p.restoring != nil {
		p.layoutNow()
	}
	return float64(p.scrollX), float64(p.scroll)
}

// WindowScroll is how far the viewport is scrolled as window.scrollX and
// scrollY count it, laid out first if fresh, as Blink lays out to tell
// them: x is ScrollPosition's less how far a right-to-left viewport
// scrolls across to the left of where it starts, which window.scrollX
// counts below 0.
func (p *Page) WindowScroll(fresh bool) (x, y float64) {
	if fresh {
		p.layoutNow()
	}
	return float64(p.scrollX - p.originX), float64(p.scroll)
}

// ScrollWindowTo is ScrollTo to (x, y) as window.scrollTo takes it (see
// WindowScroll).
func (p *Page) ScrollWindowTo(x, y float64) {
	p.layoutNow()
	p.ScrollTo(x+float64(p.originX), y)
}

// RestoreScroll has the viewport scrolled to (x, y), a position a session
// history entry kept as window.scrollTo takes it, as Chrome restores one:
// at the first layout that lets it scroll that far, else as far as it can
// once EndRestore says the page has loaded, unless the user scrolls it
// before.
func (p *Page) RestoreScroll(x, y float64) {
	p.restoring = &[2]float64{x, y}
	p.restoreScroll(false)
}

// EndRestore scrolls the viewport as far toward the position RestoreScroll
// asked for as it can, if it has not got there, as once a page has
// loaded.
func (p *Page) EndRestore() {
	if p.restoring != nil && p.layoutNow() {
		p.restoreScroll(true)
	}
	p.restoring = nil
}

// restoreScroll scrolls the viewport to the position RestoreScroll asked
// for, if the layout lets it get there or it is to go as far as it can.
func (p *Page) restoreScroll(clamp bool) {
	r := p.restoring
	if r == nil || p.list == nil || !clamp && int(math.Round(r[1])) > p.maxScroll() {
		return
	}
	p.restoring = nil
	p.scrollTo(r[1])
	p.scrollToX(r[0] + float64(p.originX))
}

// ScrollTo scrolls the viewport to (x, y), within the content, as
// window.scrollTo does, to the nearest pixel, as Chrome snaps a scroll
// offset; the next Scrolled reports it.
func (p *Page) ScrollTo(x, y float64) {
	// The page is laid out first, as Blink lays it out before it clamps a
	// scroll, so that one a script asks for before the first render is
	// clamped to the page's height then.
	p.layoutNow()
	p.stopWheel(scrollTarget{kind: toViewport})
	p.scrollTo(y)
	p.scrollToX(x)
}

// scrollToX is ScrollTo across to x by the layout there is: the canvas
// holds what the viewport scrolls across, so only the boxes fixed or
// sticky in it move.
func (p *Page) scrollToX(x float64) {
	// Rounded as window.scrollX counts it, as Chrome rounds an offset.
	s := min(max(int(math.Round(x-float64(p.originX)))+p.originX, 0), p.maxScrollX())
	if s != p.scrollX {
		p.scrollX = s
		p.viewportScrolled()
		p.repin()
		// Layout sticks boxes across where the viewport is scrolled.
		if p.list != nil && (p.list.FixedBg || p.list.Stickies.Len() > 0) {
			p.changed()
		}
	}
}

// scrollTo is ScrollTo to y by the layout there is, as a render scrolls.
func (p *Page) scrollTo(y float64) {
	s := min(max(int(math.Round(y)), 0), p.maxScroll())
	if s != p.scroll {
		p.scrolledUp = s < p.scroll
		p.scroll = s
		p.viewportScrolled()
		p.repin()
		if p.contentMoved(s) {
			p.changed()
		}
	}
}

// repin has the next render move the boxes fixed or sticky in the
// viewport to where it is scrolled to now, if it has any.
func (p *Page) repin() {
	if p.list != nil && (p.list.Pinned || p.list.FixedBg) {
		p.pinScroll = true
	}
}

// rescroll moves the content of the boxes that scroll their overflow,
// and the boxes fixed and sticky in the viewport, to where they are
// scrolled to in the layout kept, with what moved in it since, or lays
// the page out again if none is kept or it paints backgrounds fixed in
// the viewport.
func (p *Page) rescroll() error {
	p.pinScroll = false
	if p.list != nil && p.list.FixedBg {
		p.unlayout()
	}
	if !p.flow.Kept() || p.list == nil || !p.redrawKept(!p.redraw) {
		p.changed()
		p.dirty = false
		return p.render()
	}
	p.setList(p.flow.Order())
	if p.contentMoved(p.scroll) {
		p.unlayout()
		p.changed()
		p.dirty = false
		return p.render()
	}
	if p.list.Unlayered {
		if !p.flatten(p.list) {
			p.layerless()
		}
		p.unlayout()
		p.changed()
		p.dirty = false
		return p.render()
	}
	p.Stats.Moved = true
	p.img = image.RGBA{}
	p.unpainted = true
	return nil
}

// ScrollBy scrolls the viewport by (dx, dy), as window.scrollBy does.
func (p *Page) ScrollBy(dx, dy float64) {
	p.ScrollTo(float64(p.scrollX)+dx, float64(p.scroll)+dy)
}

// Wheel scrolls by (dx, dy) as the user does with the wheel or the
// keyboard, along each axis whose overflow is not hidden.
func (p *Page) Wheel(dx, dy float64) {
	p.restoring = nil
	if !p.userScrolls() {
		dy = 0
	}
	if p.list == nil || !userAxis(p.list.OverflowX) {
		dx = 0
	}
	if dx != 0 || dy != 0 {
		p.ScrollBy(dx, dy)
	}
}

// PageStep is how far paging scrolls the viewport, as Chrome pages it.
func (p *Page) PageStep() float64 { return float64(pageStep(p.opt.Height)) }

// A keyStep is the scroll a key asks for: by a line or a page of the
// scrollport it moves, or to its start or end, along x or y, back or on.
type keyStep struct {
	x, back bool
	by      uint8
}

const (
	byLine uint8 = iota
	byPage
	byEnd
)

// delta is how far s scrolls a scrollport visible long.
func (s keyStep) delta(visible int) float64 {
	d := float64(lineStep)
	switch s.by {
	case byPage:
		d = float64(pageStep(visible))
	case byEnd:
		d = 1 << 30
	}
	if s.back {
		return -d
	}
	return d
}

// scrollKey is the scroll key asks for with modifiers m, as Chrome maps
// keys to scrolls: none with Shift or Meta, with Control only Home's and
// End's, and with Alt, the arrows up and down page.
func scrollKey(key string, m Mods) (keyStep, bool) {
	if m.Shift || m.Meta {
		return keyStep{}, false
	}
	if m.Alt {
		switch key {
		case "ArrowUp":
			key = "PageUp"
		case "ArrowDown":
			key = "PageDown"
		default:
			return keyStep{}, false
		}
	}
	if m.Ctrl && key != "Home" && key != "End" {
		return keyStep{}, false
	}
	switch key {
	case "ArrowUp":
		return keyStep{back: true}, true
	case "ArrowDown":
		return keyStep{}, true
	case "ArrowLeft":
		return keyStep{x: true, back: true}, true
	case "ArrowRight":
		return keyStep{x: true}, true
	case "PageUp":
		return keyStep{back: true, by: byPage}, true
	case "PageDown":
		return keyStep{by: byPage}, true
	case "Home":
		return keyStep{back: true, by: byEnd}, true
	case "End":
		return keyStep{by: byEnd}, true
	}
	return keyStep{}, false
}

// keyScroll scrolls as s asks for key target t: from t if it has focus,
// or else from the node the mouse was last pressed on in its document,
// as in Chrome.
func (p *Page) keyScroll(t Node, s keyStep) {
	from := t.ref()
	if p.Focused().IsZero() {
		if n := p.events.pressed; !n.IsZero() && p.connectedAnywhere(n.ref()) && p.shadowTop(n.ref()) == p.shadowTop(from) {
			from = n.ref()
		}
	}
	p.keyScrollFrom(from, s)
}

// keyScrollFrom scrolls the first box from node from up that takes the
// scroll s asks for, or viewport of the about:blank frames it is in, or
// the page's viewport, animated as Blink animates a scroll of the keys.
// A scroll none of them takes is left in events.unscrolled for the page
// this one is shown in.
func (p *Page) keyScrollFrom(from dom.Ref, s keyStep) {
	p.restoring = nil
	moved := p.layoutNow() && p.scrollChain(from, func(a dom.Ref, doc bool) bool {
		if doc {
			v := p.viewFor(a)
			return !s.x && v != nil && p.userScroll(scrollTarget{toFrameDoc, a}, [2]float64{0, s.delta(v.opt.Height)}, true)
		}
		return p.keyBox(a, s)
	})
	view := scrollTarget{kind: toViewport}
	if !moved && !s.x {
		moved = p.userScroll(view, [2]float64{0, s.delta(p.opt.Height)}, true)
	}
	if !moved && s.x {
		cw, _ := p.ClientSize()
		moved = p.userScroll(view, [2]float64{s.delta(cw), 0}, true)
	}
	if !moved {
		p.events.unscrolled = &s
	}
}

// keyBox scrolls box n as s asks, along an axis the user may scroll it,
// reporting whether it took the scroll.
func (p *Page) keyBox(n dom.Ref, s keyStep) bool {
	_, k := p.boxAt(n)
	if k == nil {
		return false
	}
	var d [2]float64
	switch {
	case s.x && userAxis(k.OverflowX):
		d[0] = s.delta(int(k.W))
	case !s.x && userAxis(k.OverflowY):
		d[1] = s.delta(int(k.H))
	default:
		return false
	}
	return p.userScroll(scrollTarget{toBox, n}, d, true)
}

// scrollChain calls fn for the elements from node from up, across shadow
// roots, and for the documents of the about:blank frames it goes up
// through, each before its iframe, until fn reports that one scrolled.
func (p *Page) scrollChain(from dom.Ref, fn func(a dom.Ref, doc bool) bool) bool {
	d := p.doc
	for a := from; a != 0; {
		if d.IsElement(a) {
			if fn(a, false) {
				return true
			}
			a = d.Parent(a)
			continue
		}
		if fd, ok := p.frameDocs[a]; ok {
			if fn(a, true) {
				return true
			}
			a = fd.el
			continue
		}
		if h := d.ShadowHost(a); h != 0 {
			a = h
			continue
		}
		a = d.Parent(a)
	}
	return false
}

// pageStep is how far paging scrolls a scrollport visible long.
func pageStep(visible int) int {
	return max(int(float64(visible)*pageFraction), 1)
}

// ScrollPending reports whether the viewport scrolled since Scrolled was
// last called, or a box since ScrolledBoxes was.
func (p *Page) ScrollPending() bool { return p.scrolled || len(p.boxScrolled) > 0 }

// Scrolled reports whether the viewport scrolled since the last call,
// for a scroll event.
func (p *Page) Scrolled() bool {
	s := p.scrolled
	p.scrolled = false
	return s
}

// maxScroll is how far the viewport can scroll.
func (p *Page) maxScroll() int {
	if p.list == nil || !p.opt.Scrolled {
		return 0
	}
	_, ch := p.ClientSize()
	return max(p.docHeight()-ch, 0)
}

// maxScrollX is how far across the viewport scrolls.
func (p *Page) maxScrollX() int {
	if p.list == nil || !p.opt.Scrolled {
		return 0
	}
	if p.list.RTL {
		return p.list.OriginX
	}
	cw, _ := p.ClientSize()
	return max(p.list.ScrollW-cw, 0)
}

// docHeight is how tall the content the viewport scrolls is: the page's
// height, at least MinHeight less the room its horizontal bar takes, at
// most MaxHeight.
func (p *Page) docHeight() int {
	h := p.canvasHeight()
	if p.vbar.hon {
		h = min(max(p.list.Height, p.opt.MinHeight-p.barWidth(), 1), p.opt.MaxHeight)
	}
	return h
}

// UserScroll is how far the viewport scrolls and whether the user can
// scroll it, as of the last render.
func (p *Page) UserScroll() (int, bool) { return p.maxScroll(), p.userScrolls() }

// userScrolls reports whether the user can scroll the viewport.
func (p *Page) userScrolls() bool {
	if p.list == nil {
		return false
	}
	return userAxis(p.list.OverflowY)
}

// keepScroll keeps the viewport's scroll position in its content after a
// layout.
func (p *Page) keepScroll() {
	if s := min(p.scroll, p.maxScroll()); s != p.scroll {
		p.scroll = s
		p.viewportScrolled()
		p.repin()
	}
	if s := min(p.scrollX, p.maxScrollX()); s != p.scrollX {
		p.scrollX = s
		p.viewportScrolled()
		p.repin()
	}
}

// wantsBar reports whether the viewport shows a vertical scroll bar for
// list: with overflow-y scroll, or auto or visible when list overflows
// it, less the room its horizontal bar takes.
func (p *Page) wantsBar(list *layout.List) bool {
	if list.BarWidth == 0 {
		return false
	}
	switch list.OverflowY {
	case style.OverflowScroll:
		return true
	case style.OverflowHidden, style.OverflowClip:
		return false
	}
	h := p.opt.Height
	if p.vbar.hon {
		h -= int(list.BarWidth)
	}
	return list.Height > h
}

// HideBars has the viewport show no scroll bars while hide is set, the
// page laid out without them, as Chrome has it for a screenshot of the
// whole page.
func (p *Page) HideBars(hide bool) {
	if hide != p.vbar.hidden {
		p.vbar.hidden = hide
		p.dirty, p.relayout, p.touchedAll = true, true, true
	}
}

// SetTransparent leaves the page's canvas no color under its root's
// background, or puts its white back, as Chrome's default background is
// made transparent and restored: where the page has no background of its
// own it is then transparent, and its text grayscale antialiased.
func (p *Page) SetTransparent(on bool) {
	if on != p.transparent {
		p.transparent = on
		p.dirty, p.relayout, p.touchedAll = true, true, true
	}
}

// viewBars reports whether the viewport shows its vertical and
// horizontal scroll bars for list, laid out with those it shows, as Blink
// decides: none where both may come and go and the content fits the
// viewport without them.
func (p *Page) viewBars(list *layout.List) (v, h bool) {
	if p.vbar.hidden {
		return false, false
	}
	v, h = p.wantsBar(list), p.wantsHBar(list)
	auto := func(o uint8) bool { return o == style.OverflowAuto || o == style.OverflowVisible }
	if (v || h) && auto(list.OverflowX) && auto(list.OverflowY) && list.ScrollW <= p.opt.Width && list.Height <= p.opt.Height {
		return false, false
	}
	return v, h
}

// wantsHBar reports whether the viewport shows a horizontal scroll bar
// for list: with overflow-x scroll, or auto or visible when list
// overflows it, less the room its vertical bar takes.
func (p *Page) wantsHBar(list *layout.List) bool {
	if list.BarWidth == 0 {
		return false
	}
	switch list.OverflowX {
	case style.OverflowScroll:
		return true
	case style.OverflowHidden, style.OverflowClip:
		return false
	}
	w := p.opt.Width
	if p.vbar.on {
		w -= int(list.BarWidth)
	}
	return list.ScrollW > w
}

// barWidth is the thickness of the viewport's scroll bar, which the
// root's scrollbar-width sets.
func (p *Page) barWidth() int {
	if p.list == nil {
		return style.ScrollbarWidth
	}
	return int(p.list.BarWidth)
}

// bar is the viewport's vertical scroll bar, in the viewport.
func (p *Page) bar() layout.Bar {
	bw := p.barWidth()
	_, ch := p.ClientSize()
	b := layout.Bar{X: int32(p.opt.Width - bw), Length: int32(ch), Thick: int32(bw),
		Vertical: true, Visible: int32(ch), Total: int32(p.docHeight()), Pos: int32(p.scroll), Dark: p.list != nil && p.list.DarkBars}
	if p.list != nil {
		b.Colors = p.list.BarColors
	}
	b.Hover, b.Press = p.vbar.viewLook(true)
	return b
}

// hbar is the viewport's horizontal scroll bar, in the viewport.
func (p *Page) hbar() layout.Bar {
	bw := p.barWidth()
	cw, _ := p.ClientSize()
	sw, _ := p.scrollSize()
	b := layout.Bar{Y: int32(p.opt.Height - bw), Length: int32(cw), Thick: int32(bw),
		Visible: int32(cw), Total: int32(sw), Pos: int32(p.scrollX), Dark: p.list != nil && p.list.DarkBars}
	if p.list != nil {
		b.Colors = p.list.BarColors
	}
	if p.vbar.on {
		b.Corner = int32(bw)
	}
	b.Hover, b.Press = p.vbar.viewLook(false)
	return b
}

// current is the look of the bar the mouse is over or presses, if any.
func (b *barState) current() (layout.BarLook, bool) {
	switch {
	case b.press != layout.BarNone:
		l := layout.BarLook{Box: b.box, Vertical: b.vert, Press: b.press}
		if b.hoverBox == b.box && b.hoverVert == b.vert {
			l.Hover = b.hover
		}
		return l, true
	case b.hover != layout.BarNone:
		return layout.BarLook{Box: b.hoverBox, Vertical: b.hoverVert, Hover: b.hover}, true
	}
	return layout.BarLook{}, false
}

// viewLook is the part of the viewport's vertical bar, or horizontal one
// unless vert, the mouse is over and the part it presses.
func (b *barState) viewLook(vert bool) (hover, press layout.BarPart) {
	if l, ok := b.current(); ok && l.Box == 0 && l.Vertical == vert {
		return l.Hover, l.Press
	}
	return layout.BarNone, layout.BarNone
}

// viewLooks is the look of the viewport's bars.
func (b *barState) viewLooks() [4]layout.BarPart {
	h, p := b.viewLook(true)
	hh, hp := b.viewLook(false)
	return [4]layout.BarPart{h, p, hh, hp}
}

// boxLook is the look of the bar of a box, not the viewport, the mouse
// is over or presses, for layout.
func (b *barState) boxLook() layout.BarLook {
	if l, ok := b.current(); ok && l.Box != 0 {
		return l
	}
	return layout.BarLook{}
}

// relook draws the bars again that look different since the viewport's
// looked as view and a box's as box: the viewport's at the next
// DrawViewport, a box's by laying out again.
func (p *Page) relook(view [4]layout.BarPart, box layout.BarLook) {
	if p.vbar.viewLooks() != view {
		p.vbar.redraw = true
	}
	if p.vbar.boxLook() != box {
		p.changed()
	}
}

// barFor is the vertical or horizontal scroll bar of box, or of the
// viewport if box is 0, at its scroll position: in the viewport for the
// viewport's, in the page for a box's.
func (p *Page) barFor(box dom.Ref, vert bool) (layout.Bar, bool) {
	if box == 0 {
		if !vert {
			return p.hbar(), p.vbar.hon
		}
		return p.bar(), p.vbar.on
	}
	k := p.scrollerOf(box)
	if k == nil {
		return layout.Bar{}, false
	}
	v, h := p.scrollBars(k)
	at := p.scrolls[box]
	if vert {
		v.Pos = at[1]
		return v, v.Thick > 0
	}
	h.Pos += at[0] - k.Left
	return h, h.Thick > 0
}

// port is where the scrollport of scroller k is in the page, which a box
// fixed or sticky in the viewport it is in moves with the scroll.
func (p *Page) port(k *layout.Scroller) (x, y int32) {
	x, y = p.list.Port(k)
	dx, dy := p.list.ScrollerShift(k, p.scrollX, p.scroll)
	return x + dx, y + dy
}

// scrollBars are scroller k's bars in the page (see port).
func (p *Page) scrollBars(k *layout.Scroller) (v, h layout.Bar) {
	v, h = p.list.ScrollBars(k)
	dx, dy := p.list.ScrollerShift(k, p.scrollX, p.scroll)
	v.X, h.X, v.Y, h.Y = v.X+dx, h.X+dx, v.Y+dy, h.Y+dy
	return v, h
}

// barPoint is page point (x, y) where the bars of box are: in the
// viewport for the viewport's.
func (p *Page) barPoint(box dom.Ref, x, y float64) (int32, int32) {
	if box == 0 {
		return int32(x) - int32(p.scrollX), int32(y) - int32(p.scroll)
	}
	return int32(x), int32(y)
}

// along is how far along bar b point (x, y) is from its start.
func along(b *layout.Bar, x, y int32) int32 {
	if b.Vertical {
		return y - b.Y
	}
	return x - b.X
}

// barAt is the part of a scroll bar at page point (x, y), and whose bar
// it is: the viewport's if box is 0, and the vertical one if vert.
func (p *Page) barAt(x, y float64) (part layout.BarPart, box dom.Ref, vert bool) {
	if !p.layoutNow() {
		return layout.BarNone, 0, false
	}
	if p.vbar.on {
		b := p.bar()
		if part = b.Part(p.barPoint(0, x, y)); part != layout.BarNone {
			return part, 0, true
		}
	}
	if p.vbar.hon {
		b := p.hbar()
		if part = b.Part(p.barPoint(0, x, y)); part != layout.BarNone {
			return part, 0, false
		}
	}
	ks := p.list.Scrollers.Slice()
	for i := range ks {
		v, h := p.scrollBars(&ks[i])
		for _, b := range [2]layout.Bar{v, h} {
			if part = b.Part(int32(x), int32(y)); part != layout.BarNone && p.over(ks[i].Node, x, y) {
				b, _ = p.barFor(ks[i].Node, b.Vertical)
				return b.Part(int32(x), int32(y)), ks[i].Node, b.Vertical
			}
		}
	}
	return layout.BarNone, 0, false
}

// over reports whether what is at page point (x, y) is box n or in it.
func (p *Page) over(n dom.Ref, x, y float64) bool {
	d := p.doc
	for a := p.ElementAt(x, y).ref(); a != 0; a = d.Parent(a) {
		if a == n {
			return true
		}
	}
	return false
}

// barMouse passes a mouse event at page point (x, y) to the scroll bars,
// a press if down and a release if up, and reports whether a bar took
// it, so that the page gets none.
func (p *Page) barMouse(x, y float64, down, up bool) bool {
	b := &p.vbar
	defer p.relook(b.viewLooks(), b.boxLook())
	defer func() {
		b.hover, b.hoverBox, b.hoverVert = p.barAt(x, y)
	}()
	if b.press == layout.BarNone {
		part, box, vert := p.barAt(x, y)
		if !down || part == layout.BarNone {
			return part != layout.BarNone && !up
		}
		bar, _ := p.barFor(box, vert)
		bx, by := p.barPoint(box, x, y)
		b.press, b.box, b.vert, b.at, b.next = part, box, vert, [2]int32{bx, by}, p.holdNow()
		if part == layout.BarThumb {
			at, _ := bar.Thumb()
			b.grab = along(&bar, bx, by) - at
		} else {
			p.barStep()
		}
		return true
	}
	bx, by := p.barPoint(b.box, x, y)
	// Blink's Scrollbar::MoveThumb moves the thumb only by as far as the
	// mouse moved from where it was.
	moved := b.at != [2]int32{bx, by}
	b.at = [2]int32{bx, by}
	if b.press == layout.BarThumb && moved {
		if bar, ok := p.barFor(b.box, b.vert); ok {
			p.scrollAlong(b.box, b.vert, bar.Dragged(along(&bar, bx, by)-b.grab))
		}
	}
	if up {
		b.press = layout.BarNone
	}
	return true
}

// barStep scrolls as the bar part pressed does, once: by a line for an
// arrow, by a page towards the mouse for the track, until the thumb
// reaches it.
func (p *Page) barStep() {
	b := &p.vbar
	bar, ok := p.barFor(b.box, b.vert)
	if !ok {
		b.press = layout.BarNone
		return
	}
	var step int32
	switch b.press {
	case layout.BarBack:
		step = -lineStep
	case layout.BarForward:
		step = lineStep
	case layout.BarTrackBack, layout.BarTrackForward:
		if bar.Part(b.at[0], b.at[1]) != b.press {
			return
		}
		step = int32(pageStep(int(bar.Visible)))
		if b.press == layout.BarTrackBack {
			step = -step
		}
	}
	p.scrollAlong(b.box, b.vert, bar.Pos+step)
}

// scrollAlong scrolls box, or the viewport if 0, to pos along its
// vertical or horizontal bar.
func (p *Page) scrollAlong(box dom.Ref, vert bool, pos int32) {
	if box == 0 {
		p.restoring = nil
		if vert {
			p.ScrollTo(float64(p.scrollX), float64(pos))
		} else {
			p.ScrollTo(float64(pos), float64(p.scroll))
		}
		return
	}
	bar, ok := p.barFor(box, vert)
	if !ok {
		return
	}
	at := p.scrolls[box]
	if vert {
		at[1] = pos
	} else {
		at[0] += pos - bar.Pos
	}
	p.scrollBox(box, at[0], at[1])
}

// barHeld scrolls again for a bar arrow or track held until the time
// now.
func (p *Page) barHeld() {
	b := &p.vbar
	if b.press == layout.BarNone || b.press == layout.BarThumb {
		return
	}
	for b.press != layout.BarNone && b.next.due(p) {
		p.barStep()
	}
}

// reveal scrolls the boxes around element n that scroll their overflow,
// from the innermost, then the viewport, each to center n on an axis it
// is not wholly in view along, as Blink scrolls an element it focuses
// into view.
func (n Node) reveal() {
	p := n.p
	center := func(lo, size, plo, psize float64) float64 {
		if lo >= plo && lo+size <= plo+psize {
			return 0
		}
		return lo + size/2 - (plo + psize/2)
	}
	for a := n.Parent(); !a.IsZero() && a.Type() == ElementNode; a = a.Parent() {
		k, ok := a.ScrollBox()
		if !ok {
			continue
		}
		x, y, w, h, ok := n.Bounds()
		if !ok {
			return
		}
		dx, dy := center(x, w, float64(k.X), float64(k.W)), center(y, h, float64(k.Y), float64(k.H))
		if dx != 0 || dy != 0 {
			a.ScrollBoxTo(math.Round(float64(k.Left)+dx), math.Round(float64(k.Top)+dy))
		}
	}
	x, y, w, h, ok := n.Bounds()
	if !ok {
		return
	}
	sx, sy := p.ScrollPosition()
	cw, ch := p.ClientSize()
	if dx, dy := center(x, w, sx, float64(cw)), center(y, h, sy, float64(ch)); dx != 0 || dy != 0 {
		p.ScrollTo(math.Round(sx+dx), math.Round(sy+dy))
	}
}

// ScrollBox is a box that scrolls its overflow: where it is scrolled to,
// as its scrollLeft and scrollTop are, its scrollport, at (X, Y) in the
// page and W×H as its clientWidth and clientHeight are, and the size of
// what it scrolls, as its scrollWidth and scrollHeight are. RTL is set
// for one whose direction is right to left, which scrolls to the left of
// where it starts, as its scrollLeft counts below 0.
type ScrollBox struct {
	Left, Top, X, Y, W, H, ScrollW, ScrollH int
	RTL                                     bool
}

// ScrollBox is how n's box scrolls its overflow, if it does.
func (n Node) ScrollBox() (ScrollBox, bool) {
	if m, ok := n.viewed(); ok {
		var b ScrollBox
		m.p.in(func() { b, ok = m.ScrollBox() })
		return b, ok
	}
	if !n.node() || !n.p.layoutNow() {
		return ScrollBox{}, false
	}
	p := n.p
	k := p.scrollerOf(n.ref())
	if k == nil {
		return ScrollBox{}, false
	}
	x, y := p.port(k)
	return ScrollBox{Left: int(k.Left), Top: int(k.Top), X: int(x), Y: int(y), W: int(k.W), H: int(k.H),
		ScrollW: int(k.ScrollW), ScrollH: int(k.ScrollH), RTL: k.RTL}, true
}

// ScrollBoxTo scrolls n's box, if it scrolls its overflow, to (left, top)
// within its content, to the nearest pixel, as setting its scrollLeft
// and scrollTop does.
func (n Node) ScrollBoxTo(left, top float64) {
	if n.node() && n.p.layoutNow() {
		n.p.stopWheel(scrollTarget{toBox, n.ref()})
		n.p.scrollBox(n.ref(), int32(math.Round(left)), int32(math.Round(top)))
	}
}

// inView runs fn with the view of the about:blank frame document box n
// is in, if it is in one, and then has the page lay that out again if fn
// reports it scrolled n, which it notes for n's scroll event. It reports
// whether n is in one, and moved whether it scrolled.
func (p *Page) inView(n dom.Ref, fn func(v *Page) bool) (in, moved bool) {
	if p.view || len(p.frameDocs) == 0 || !p.inFrame(p.shadowTop(n)) {
		return false, false
	}
	m, ok := p.node(n).viewed()
	if !ok {
		return false, false
	}
	m.p.in(func() { moved = fn(m.p) })
	if moved {
		p.boxMoved(n)
		p.viewsDue = true
		p.changed()
	}
	return true, moved
}

// WheelAt turns the wheel at page point (x, y) by (dx, dy) px with
// modifiers m held: a wheel event at the element there, then unless it
// is canceled, a scroll of the innermost box there that scrolls its
// overflow and can scroll that way, or else of the viewport. It reports
// whether it scrolled a box rather than the viewport.
//
// The event can be canceled only if a listener for it that is not
// passive is on its way, as Chrome's compositor waits only for those;
// wheel listeners on the window, the document, its root and its body are
// passive unless they say otherwise. Where none is, the wheel scrolls
// first, as in Chrome, and the event goes to what is then at (x, y).
//
// A focused number input the user can change steps for the wheel turned
// over it, up for a turn up, when the page hears the wheel, as Chrome's
// does: instead of scrolling if a listener can cancel the wheel, else
// after it; that reports true too.
func (p *Page) WheelAt(x, y, dx, dy float64, m Mods) bool {
	return p.wheelAt(x, y, dx, dy, m, func(c *Page, fx, fy float64) {
		c.WheelAt(fx, fy, dx, dy, m)
	}, func(n Node) bool { return p.wheelScroll(n, dx, dy, m) })
}

// wheelAt is WheelAt with scroll scrolling for the wheel over n, and
// child turning the wheel at (fx, fy) in c, the page a frame at (x, y)
// shows, if one does.
func (p *Page) wheelAt(x, y, dx, dy float64, m Mods, child func(c *Page, fx, fy float64), scroll func(n Node) bool) bool {
	p.inputBegins()
	defer p.inputEnds()
	if c, _, fx, fy := p.frameAt(x, y); c != nil {
		child(c, fx, fy)
		return true
	}
	n := p.targetAt(x, y)
	wheel := func(n Node, cancelable bool) bool {
		return n.Dispatch(&Event{Type: "wheel", Bubbles: true, Cancelable: cancelable, Trusted: true, X: x, Y: y,
			Buttons: p.events.held, Mods: m, DeltaX: dx, DeltaY: dy})
	}
	if !n.IsZero() && p.blocking(n, "wheel") {
		if !wheel(n, true) {
			return false
		}
		if p.spinWheel(n, dy) {
			return true
		}
		if !p.connectedAnywhere(n.ref()) {
			n = p.targetAt(x, y)
		}
		return scroll(n)
	}
	// Chrome's compositor scrolls for a wheel no listener can cancel
	// first, and sends it on to the page only if one hears it at all,
	// where it goes to what is then under the mouse.
	heard := !n.IsZero() && p.listened(n, "wheel", true)
	sx, sy := p.ScrollPosition()
	inner := scroll(n)
	if heard {
		nx, ny := p.ScrollPosition()
		x, y = x+nx-sx, y+ny-sy
		if t := p.targetAt(x, y); !t.IsZero() {
			wheel(t, false)
			if p.spinWheel(t, dy) {
				inner = true
			}
		}
	}
	return inner
}

// wheelScroll scrolls for the wheel turned by (dx, dy) over n with
// modifiers m, the innermost box from n that can scroll that way or else
// the viewport, reporting whether it scrolled a box.
func (p *Page) wheelScroll(n Node, dx, dy float64, m Mods) bool {
	// With Shift down, Chrome scrolls across by a wheel turned only down,
	// but on macOS, whose system does that itself.
	if m.Shift && dx == 0 && runtime.GOOS != "darwin" {
		dx, dy = dy, 0
	}
	if !n.IsZero() && p.scrollChain(n.ref(), func(a dom.Ref, doc bool) bool {
		if doc {
			return p.wheelFrameDoc(a, dy)
		}
		return p.wheelBox(a, dx, dy) || p.contained(a, dx, dy)
	}) {
		return true
	}
	p.Wheel(dx, dy)
	return false
}

// wheelBox scrolls box n by (dx, dy) as the wheel does, if it scrolls its
// overflow, along the axes the user may scroll it, reporting whether it
// moved.
func (p *Page) wheelBox(n dom.Ref, dx, dy float64) bool {
	p.stopWheel(scrollTarget{toBox, n})
	if in, moved := p.inView(n, func(v *Page) bool { return v.wheelBox(n, dx, dy) }); in {
		return moved
	}
	k := p.scrollerOf(n)
	if k == nil {
		return false
	}
	at := p.scrolls[n]
	if userAxis(k.OverflowX) {
		at[0] += int32(dx)
	}
	if userAxis(k.OverflowY) {
		at[1] += int32(dy)
	}
	return p.scrollBox(n, at[0], at[1])
}

// contained reports whether box n scrolls by the wheel along the axis a
// wheel of (dx, dy) turns, mostly y, with overscroll-behavior other than
// auto, which keeps a wheel from going on to the boxes around it, as in
// Chrome.
func (p *Page) contained(n dom.Ref, dx, dy float64) bool {
	k := p.scrollerOf(n)
	if k == nil {
		return false
	}
	i, o := 1, k.OverflowY
	if dy == 0 {
		i, o = 0, k.OverflowX
	}
	return (dx != 0 || dy != 0) && userAxis(o) && p.node(n).ext().Overscroll[i] != style.OverscrollAuto
}

// wheelFrameDoc scrolls the viewport of document doc, an about:blank
// frame's, by dy, as the wheel does, reporting whether it moved.
func (p *Page) wheelFrameDoc(doc dom.Ref, dy float64) bool {
	v := p.viewFor(doc)
	if v == nil || !v.userScrolls() {
		return false
	}
	p.stopWheel(scrollTarget{toFrameDoc, doc})
	at := p.frameDocs[doc].scroll
	s := min(max(int(math.Round(float64(at)+dy)), 0), v.maxScroll())
	if s == at {
		return false
	}
	p.setFrameDocScroll(doc, s)
	return true
}

// userAxis reports whether the user can scroll an axis whose overflow is
// o.
func userAxis(o uint8) bool { return o != style.OverflowHidden && o != style.OverflowClip }

// scrollerOf is the scroller of box n in the last layout, nil if it does
// not scroll its overflow.
func (p *Page) scrollerOf(n dom.Ref) *layout.Scroller {
	if p.list == nil {
		return nil
	}
	ks := p.list.Scrollers.Slice()
	if p.scrollerAt == nil {
		p.scrollerAt = make(map[dom.Ref]int32, len(ks))
		for i := len(ks) - 1; i >= 0; i-- {
			p.scrollerAt[ks[i].Node] = int32(i)
		}
	}
	if i, ok := p.scrollerAt[n]; ok {
		return &ks[i]
	}
	return nil
}

// scrollBox scrolls box n to (left, top) within its content, reporting
// whether it moved.
func (p *Page) scrollBox(n dom.Ref, left, top int32) bool {
	if in, moved := p.inView(n, func(v *Page) bool { return v.scrollBox(n, left, top) }); in {
		return moved
	}
	k := p.scrollerOf(n)
	if k == nil {
		return false
	}
	var to [2]int32
	to[0], to[1] = k.Clamp(left, top)
	if to == p.scrolls[n] {
		return false
	}
	if p.scrolls == nil {
		p.scrolls = map[dom.Ref][2]int32{}
	}
	p.scrolls[n] = to
	p.pinScroll = true
	p.boxMoved(n)
	return true
}

// boxMoved notes that box n scrolled, for its scroll event.
func (p *Page) boxMoved(n dom.Ref) {
	if !slices.Contains(p.boxScrolled, n) {
		p.boxScrolled = append(p.boxScrolled, n)
	}
	p.due(scrollTarget{toBox, n})
}

// viewportScrolled notes that the viewport scrolled, for its scroll
// event.
func (p *Page) viewportScrolled() {
	p.scrolled = true
	p.due(scrollTarget{kind: toViewport})
}

// due notes a scroll event due for t, in the order they come due, as
// Blink queues them for the next frame, where a second one for the same
// target is not queued again.
func (p *Page) due(t scrollTarget) {
	if !slices.Contains(p.scrollOrder, t) {
		p.scrollOrder = append(p.scrollOrder, t)
	}
}

// ScrollEvents are where the scroll events due since the last call
// fire, in the order they came due: at the document for the viewport and
// for the viewport of a frame, and at a box for its own.
func (p *Page) ScrollEvents() []Node {
	var ns []Node
	for _, t := range p.scrollOrder {
		switch t.kind {
		case toViewport:
			if p.scrolled {
				ns = append(ns, p.Document())
			}
		case toBox:
			if slices.Contains(p.boxScrolled, t.n) {
				ns = append(ns, p.node(t.n))
			}
		case toFrameDoc:
			if fd, ok := p.frameDocs[t.n]; ok && fd.scrolled {
				fd.scrolled = false
				p.frameDocs[t.n] = fd
				ns = append(ns, p.node(t.n))
			}
		}
	}
	p.scrolled, p.boxScrolled, p.scrollOrder = false, p.boxScrolled[:0], p.scrollOrder[:0]
	return ns
}

// ScrolledBoxes are the boxes that scrolled since the last call, for
// their scroll events.
func (p *Page) ScrolledBoxes() []Node {
	if len(p.boxScrolled) == 0 {
		return nil
	}
	ns := make([]Node, len(p.boxScrolled))
	for i, n := range p.boxScrolled {
		ns[i] = p.node(n)
	}
	p.boxScrolled = p.boxScrolled[:0]
	return ns
}

// keepBoxScrolls keeps where the boxes are scrolled to within their
// content after a layout, forgetting those it did not lay out.
func (p *Page) keepBoxScrolls() {
	for n, at := range p.scrolls {
		k := p.scrollerOf(n)
		if k == nil {
			delete(p.scrolls, n)
			continue
		}
		if to := [2]int32{k.Left, k.Top}; to != at {
			p.scrolls[n] = to
			p.boxMoved(n)
		}
	}
}

// DrawViewport draws what the viewport shows into dst at at: the content
// at its scroll position, the boxes fixed in it that the page paints
// apart, and over them its scroll bar.
func (p *Page) DrawViewport(dst *image.RGBA, at image.Point) {
	p.layers = p.ViewportLayers(at, p.layers[:0])
	compose.Draw(dst, p.layers)
}

// SetAhead has ViewportLayers paint rows rows of the page above and below
// the viewport too, which a compositor can scroll to before the page is
// rendered again.
func (p *Page) SetAhead(rows int) { p.ahead = max(rows, 0) }

// PaintAhead paints, as Chrome rasters the tiles about its viewport
// while it is idle, bands of the page within rows rows above and below the
// viewport that do not hold what they draw: the nearest first, those the
// page last scrolled toward counting half as far as the others, and as
// many as it has taken to paint in budget, one at least. It reports
// whether it painted any: it does nothing while the page waits to render
// again or be painted where it is scrolled to.
func (p *Page) PaintAhead(rows int, budget time.Duration) bool {
	if !p.live || p.full || p.failed != nil || p.list == nil || p.dirty || p.redraw || p.unpainted ||
		p.valid == nil || len(p.img.Pix) == 0 {
		return false
	}
	v := p.visible
	defer func() { p.visible = v }()
	p.aheadRows = rows
	view := [2]int{p.scroll, p.scroll + p.opt.Height}
	p.visible = view
	if !p.paintedVisible() {
		return false
	}
	lo, hi := p.visibleBands(p.img.Rect.Dy())
	p.visible = [2]int{max(view[0]-rows, 0), view[1] + rows}
	b0, b1 := p.visibleBands(p.img.Rect.Dy())
	unpainted := func(b int) bool {
		if b < b0 || b >= b1 || b >= lo && b < hi {
			return false
		}
		if p.valid[b>>6]&(1<<(b&63)) == 0 {
			return true
		}
		for i := range p.faders {
			f := &p.faders[i]
			if k := b - f.top/paint.BandRows; k >= 0 && k < len(f.hashes) && f.valid[k>>6]&(1<<(k&63)) == 0 {
				return true
			}
		}
		return false
	}
	// toward is the band d bands past the viewport the way it last
	// scrolled, or the other way.
	toward := func(d int, ahead bool) int {
		if ahead != p.scrolledUp {
			return hi + d
		}
		return lo - 1 - d
	}
	b, step := -1, 1
	for d := 0; b < 0 && d < 2*(b1-b0); d++ {
		if k := toward(d, true); unpainted(k) {
			b = k
		} else if k := toward(d/2, false); d%2 == 0 && unpainted(k) {
			b = k
		}
	}
	if b < 0 {
		return false
	}
	if b < lo {
		step = -1
	}
	n := max(min(int(budget/max(p.bandCost, time.Microsecond)), aheadBands), 1)
	e := b + step
	for e != b+n*step && unpainted(e) {
		e += step
	}
	if step < 0 {
		b, e = e+1, b+1
	}
	p.visible = [2]int{b * paint.BandRows, e * paint.BandRows}
	st, t := p.Stats.Paint, mono.Now()
	p.paintingAhead = true
	err := p.paintSafe()
	took := mono.Since(t)
	p.paintingAhead, p.Stats.Paint = false, st
	p.Stats.Ahead += took
	if per := took / time.Duration(e-b); p.bandCost == 0 {
		p.bandCost = per
	} else {
		p.bandCost = (3*p.bandCost + per) / 4
	}
	return err == nil
}

// aheadBands is how many bands PaintAhead paints at most at once.
const aheadBands = 8

// IDs of the layers ViewportLayers gives: the page's content, its scroll
// bar and the planes of its fixed and sticky boxes, the plane's index
// added.
const (
	LayerContent = 1 + iota
	LayerBar
	LayerPlane
	// LayerFader, plus a plane's index, is the layer of a box drawn apart
	// for its opacity (see layout.List.Planes).
	LayerFader = 1 << 20
	// LayerHBar is the layer of the viewport's horizontal scroll bar.
	LayerHBar = LayerFader - 1
)

// ViewportLayers appends to into the layers that show the viewport, its
// top left at at, in the order a compositor draws them, as DrawViewport
// draws them. Their pixels are page memory, valid until the next call.
func (p *Page) ViewportLayers(at image.Point, into []compose.Layer) []compose.Layer {
	w, h := p.opt.Width, p.opt.Height
	p.vbar.redraw = false
	p.keepScroll()
	if p.pinScroll {
		// Its fixed and sticky boxes where the viewport is scrolled to.
		p.renderAgain(false)
	}
	p.visible = [2]int{max(p.scroll-p.ahead, 0), p.scroll + h + p.ahead}
	p.Image()
	p.barArena.Reset()
	part := image.Rect(p.scrollX, p.scroll, p.scrollX+w, p.scroll+h)
	into = p.contentLayers(at, part, true, p.gutter(), into)
	into = p.planeLayers(at, part, -1, true, into)
	if p.list != nil && p.failed == nil {
		view := image.Rect(at.X, at.Y, at.X+w, at.Y+h)
		if p.vbar.on {
			into = append(into, p.barLayer(at, view, p.bar(), LayerBar))
		}
		if p.vbar.hon {
			into = append(into, p.barLayer(at, view, p.hbar(), LayerHBar))
		}
	}
	return into
}

// DrawDocument draws part r of the document into dst at at, as the page
// shows it scrolled where it is: its fixed and sticky boxes where the
// viewport puts them, white past its end, and no scroll bar. It renders
// the page first if it changed, and paints what it draws that is not
// painted yet.
func (p *Page) DrawDocument(dst *image.RGBA, at image.Point, r image.Rectangle) {
	p.keepScroll()
	if p.live {
		p.renderAgain(false)
	}
	v := p.visible
	defer func() { p.visible = v }()
	p.visible = [2]int{max(r.Min.Y, 0), max(r.Max.Y, 0)}
	p.Image()
	if ps := p.reachingPlanes(); ps != nil {
		kept := p.planes
		p.planes = ps
		defer func() {
			p.planes = kept
			p.scratch.Reset()
		}()
	}
	p.layers = p.contentLayers(at, r, false, 0xffffffff, p.layers[:0])
	p.layers = p.planeLayers(at, r, -1, false, p.layers)
	compose.Draw(dst, p.layers)
}

// gutter is the color the viewport shows past the canvas last painted, as
// it does once it grows until the page renders again: the canvas color, as
// Chrome fills the gutter around its last frame
// (RenderWidgetHostViewAura::DelegatedFrameHostGetGutterColor), or white
// while the page has no opaque one.
func (p *Page) gutter() uint32 {
	if p.list == nil || p.failed != nil || p.list.Background>>24 != 0xff {
		return 0xffffffff
	}
	return p.list.Background
}

// contentLayers appends to into the layers of part part of the page's
// canvas, its top left at at, and color fill where it has none, with the
// versions of its bands if versions.
func (p *Page) contentLayers(at image.Point, part image.Rectangle, versions bool, fill uint32, into []compose.Layer) []compose.Layer {
	img := &p.img
	view := part.Sub(part.Min).Add(at)
	src := part.Intersect(img.Rect)
	if src.Empty() {
		src = image.Rectangle{}
	} else {
		c := compose.Layer{Pix: img.Pix, Stride: img.Stride, W: img.Rect.Dx(), H: img.Rect.Dy(),
			Src: src, At: src.Min.Sub(part.Min).Add(at), ID: LayerContent}
		if versions {
			c.Bands = p.bandVersions()
		}
		into = append(into, c)
	}
	// The fill around it: above and below, then left and right.
	in := src.Sub(part.Min).Add(at)
	if src.Empty() {
		in = image.Rect(view.Min.X, view.Max.Y, view.Min.X, view.Max.Y)
	}
	for _, r := range [4]image.Rectangle{
		image.Rect(view.Min.X, view.Min.Y, view.Max.X, in.Min.Y),
		image.Rect(view.Min.X, in.Max.Y, view.Max.X, view.Max.Y),
		image.Rect(view.Min.X, in.Min.Y, in.Min.X, in.Max.Y),
		image.Rect(in.Max.X, in.Min.Y, view.Max.X, in.Max.Y),
	} {
		if !r.Empty() {
			into = append(into, compose.Layer{Src: r, At: r.Min, Color: fill})
		}
	}
	return into
}

// planeLayers appends to into the layers of the planes the page draws
// over part part of its canvas, their top left at at, in the order they
// are painted: those of the runs of Order before upto, all if upto is -1,
// with the versions of their bands if versions. The planes fixed in the
// viewport are where it puts them, scrolled where it is.
func (p *Page) planeLayers(at image.Point, part image.Rectangle, upto int32, versions bool, into []compose.Layer) []compose.Layer {
	l := p.list
	if l == nil || p.failed != nil {
		return into
	}
	w, rows, img, left, top := part.Dx(), part.Dy(), &p.img, part.Min.X, part.Min.Y
	view := image.Rect(at.X, at.Y, at.X+w, at.Y+rows)
	cw, ih := img.Rect.Dx(), min(max(img.Rect.Dy()-top, 0), rows)
	fixedAt := at.Add(image.Pt(p.scrollX-left, p.scroll-top))
	qs := l.Planes.Slice()
	if len(qs) != len(p.faders) {
		qs = nil
	}
	var ps []plane
	if n := l.FixedLayers.Len(); n > 0 && len(p.planes) > 0 && p.planes[len(p.planes)-1].hi <= n {
		ps = p.planes
	}
	if upto < 0 {
		upto = int32(l.Order.Len())
	}
	i, k := 0, 0
	for i < len(qs) || k < len(ps) {
		if k < len(ps) && (i == len(qs) || l.FixedLayers.At(ps[k].lo).Lo < qs[i].Lo) {
			q := &ps[k]
			if l.FixedLayers.At(q.lo).Lo >= upto {
				break
			}
			if q.sticky >= 0 || q.reach || q.w == p.opt.Width && q.h == p.opt.Height {
				if pl, ok := p.planeLayer(fixedAt, view, q); ok {
					pl.ID = LayerPlane + uint64(k)
					if !versions {
						pl.Bands = nil
					}
					into = append(into, pl)
				}
			}
			k++
			continue
		}
		q, f := &qs[i], &p.faders[i]
		if q.Lo >= upto {
			break
		}
		i++
		x0, x1 := max(int(q.Rect[0]), left, 0), min(int(q.Rect[2]), cw, left+w)
		r0, r1 := max(f.top, top), min(f.top+f.rows, top+ih)
		if q.Alpha == 0 || x0 >= x1 || r0 >= r1 {
			continue
		}
		fl := compose.Layer{Pix: f.pix, Stride: 4 * cw, W: cw, H: f.rows, Src: image.Rect(x0, r0-f.top, x1, r1-f.top),
			At: image.Pt(at.X+x0-left, at.Y+r0-top), Over: true, Fade: q.Alpha, Surface: q.Surface, ID: LayerFader + uint64(i-1), Backdrop: f.bd}
		if versions {
			fl.Bands = p.faderVersions(f)
		}
		into = append(into, fl)
	}
	return into
}

// The canvas's bands are compose's: this does not compile otherwise.
const _ = uint(paint.BandRows-compose.BandRows) + uint(compose.BandRows-paint.BandRows)

// bandVersions are the versions of the bands of the page's canvas, as
// compose.Layer has them: where a band holds what the list draws, its
// hash mixed with how many times it was painted.
func (p *Page) bandVersions() []uint64 {
	if !p.live || p.valid == nil || len(p.hashes) == 0 {
		return nil
	}
	vs := u64s(p.mem, p.barArena.AllocUninit(uint32(8*len(p.hashes)), 8), len(p.hashes))
	for b, v := range p.hashes {
		v ^= p.painted[b] * 0x9e3779b97f4a7c15
		switch {
		case p.valid[b>>6]&(1<<(b&63)) == 0 || p.full:
			v = 0
		case v == 0:
			v = 1
		}
		vs[b] = v
	}
	return vs
}

// planeLayer is the layer that lays plane q over the viewport view, its
// top left at at.
func (p *Page) planeLayer(at image.Point, view image.Rectangle, q *plane) (compose.Layer, bool) {
	l := p.list
	if q.hi > l.FixedLayers.Len() || q.pix == nil {
		return compose.Layer{}, false
	}
	k := l.FixedLayers.At(q.lo).Rect
	for j := q.lo + 1; j < q.hi; j++ {
		f := l.FixedLayers.At(j).Rect
		k = [4]int32{min(k[0], f[0]), min(k[1], f[1]), max(k[2], f[2]), max(k[3], f[3])}
	}
	src := image.Rect(int(k[0]), int(k[1]), int(k[2]), int(k[3])).Add(image.Pt(q.ox, q.oy)).Intersect(image.Rect(0, 0, q.w, q.h))
	// Where the plane's top left is in the viewport, scrolled to y; a
	// sticky one is placed across where the layout stuck it.
	var stuck *layout.Sticky
	if q.sticky >= 0 {
		s := *l.Stickies.At(q.sticky)
		stuck = &s
	}
	left := p.scrollX
	place := func(y int) (image.Rectangle, image.Point, bool) {
		o := image.Pt(-q.ox, -q.oy)
		if stuck != nil {
			o = image.Pt(int(stuck.At[0])-left, int(stuck.At[1]+stuck.DY(float32(y)))-y)
		}
		fr := src.Add(o).Add(at).Intersect(view)
		return fr.Sub(o).Sub(at), fr.Min, !fr.Empty()
	}
	r, to, ok := place(p.scroll)
	if !ok && stuck == nil {
		return compose.Layer{}, false
	}
	pl := compose.Layer{Pix: q.pix, Stride: 4 * q.w, W: q.w, H: q.h, Src: r, At: to, Over: true, Bands: q.hashes, Backdrop: q.bd}
	if stuck != nil {
		s0 := p.scroll
		pl.Place = func(d int) (image.Rectangle, image.Point, bool) { return place(s0 + d) }
	}
	return pl, true
}

// barLayer is the layer id of the viewport's scroll bar b, painted in
// barArena, the viewport view, its top left at at.
func (p *Page) barLayer(at image.Point, view image.Rectangle, b layout.Bar, id uint64) compose.Layer {
	w, h := int(b.Thick), int(b.Length)
	if !b.Vertical {
		w, h = int(b.Length+b.Corner), int(b.Thick)
	}
	x, y := at.X+int(b.X), at.Y+int(b.Y)
	b.X, b.Y = 0, 0
	defer p.scratch.Reset()
	l := layout.Bars(p.mem, &p.barArena, &p.scratch, w, []layout.Bar{b})
	size := uint32(w * h * 4)
	fb := p.mem.Slice(p.barArena.Alloc(size, 64), size)
	paint.Paint(l, p.fc, p.mem, fb, w, h, &p.scratch, paint.Options{Workers: 1})
	r := image.Rect(x, y, x+w, y+h).Intersect(view)
	return compose.Layer{Pix: fb, Stride: 4 * w, W: w, H: h, Src: r.Sub(image.Pt(x, y)), At: r.Min, ID: id}
}

// held reports whether an arrow or the track of b is held.
func (b *barState) held() bool { return b.press != layout.BarNone && b.press != layout.BarThumb }

// ClientSize is the size of the viewport less its scroll bar, as the
// root element's clientWidth and clientHeight are.
func (p *Page) ClientSize() (w, h int) {
	w, h = p.opt.Width, p.opt.Height
	if p.vbar.on {
		w -= p.barWidth()
	}
	if p.vbar.hon {
		h -= p.barWidth()
	}
	return max(w, 0), max(h, 0)
}

// ScrollSize is the size of the content the viewport scrolls, as the
// root element's scrollWidth and scrollHeight are.
func (p *Page) ScrollSize() (w, h int) {
	if !p.layoutNow() {
		return p.ClientSize()
	}
	return p.scrollSize()
}

// scrollSize is ScrollSize by the layout there is.
func (p *Page) scrollSize() (w, h int) {
	w, h = p.ClientSize()
	if p.list != nil {
		w, h = max(w, p.list.ScrollW), max(h, p.docHeight())
	}
	return w, h
}

// maxBarPasses is how many times a render lays the page out again for
// the scroll bars of boxes whose overflow is auto.
const maxBarPasses = 2

// wantBars updates which boxes whose overflow is auto show scroll bars,
// those whose content overflows them in list, and reports whether that
// changed.
func (p *Page) wantBars(list *layout.List) bool {
	ks := list.Scrollers.Slice()
	if len(p.bars) > 0 {
		kept := make(map[dom.Ref]bool, len(ks))
		for i := range ks {
			kept[ks[i].Node] = true
		}
		for n := range p.bars {
			if !kept[n] {
				delete(p.bars, n)
			}
		}
	}
	changed := false
	for i := range ks {
		k := &ks[i]
		var want uint8
		if k.OverflowY == style.OverflowAuto && k.OverY {
			want |= style.BarVertical
		}
		if k.OverflowX == style.OverflowAuto && k.OverX {
			want |= style.BarHorizontal
		}
		if want == p.bars[k.Node] {
			continue
		}
		changed = true
		if want == 0 {
			delete(p.bars, k.Node)
			continue
		}
		if p.bars == nil {
			p.bars = map[dom.Ref]uint8{}
		}
		p.bars[k.Node] = want
	}
	return changed
}

// ScrollAlign is where ScrollIntoView brings a box in what shows it.
type ScrollAlign int

const (
	// ScrollStart, ScrollEnd, ScrollCenter and ScrollNearest are the
	// values of scrollIntoView's block option.
	ScrollStart ScrollAlign = iota
	ScrollEnd
	ScrollCenter
	ScrollNearest
	// ScrollIfNeeded and ScrollCenterIfNeeded are scrollIntoViewIfNeeded
	// with centerIfNeeded false and true: a box in view, or larger than
	// the view, stays; one partly in view has its closest edge brought
	// in, and one out of view the same, or centered.
	ScrollIfNeeded
	ScrollCenterIfNeeded
)

// ScrollIntoView scrolls each box around element n that scrolls its
// overflow, from the innermost, then the viewport of its document, to
// bring n's box, grown by its scroll-margin, into what it shows less its
// scroll-padding (the root element's for the viewport) as block says
// down and inline across, as scrollIntoView and scrollIntoViewIfNeeded
// do. In an about:blank frame it then does the same in the document
// around the frame's iframe, and so on up to the page, for n's box where
// the frames show it, as Chrome does; a frame's viewport scrolls only
// down.
func (n Node) ScrollIntoView(block, inline ScrollAlign) {
	if n.Type() != ElementNode {
		return
	}
	p := n.p
	from := n
	box := func() ([4]float64, bool) {
		x, y, w, h, ok := n.Bounds()
		m := n.ext().ScrollMargin
		l, t, r, b := float64(m[style.Left]), float64(m[style.Top]), float64(m[style.Right]), float64(m[style.Bottom])
		return [4]float64{x - l, y - t, w + l + r, h + t + b}, ok
	}
	for range maxFrameDepth {
		from.scrollIntoView(block, inline, box)
		doc := p.shadowTop(from.ref())
		if !p.inFrame(doc) {
			return
		}
		el := p.node(p.frameDocs[doc].el)
		inner := box
		box = func() ([4]float64, bool) {
			r, ok := inner()
			ox, oy, in := p.FrameOrigin(el)
			return [4]float64{ox + r[0], oy + r[1] - p.FrameDocScroll(p.node(doc)), r[2], r[3]}, ok && in
		}
		from = el
	}
}

// scrollIntoView is ScrollIntoView from element from for the box box
// gives, x, y, width and height in px of from's document, which it
// scrolls the boxes around from and the viewport of that document to
// bring in.
func (from Node) scrollIntoView(block, inline ScrollAlign, box func() ([4]float64, bool)) {
	p := from.p
	// in is the box in the viewport.
	in := func() ([4]float64, bool) {
		r, ok := box()
		sx, sy := from.DocumentScroll()
		return [4]float64{r[0] - sx, r[1] - sy, r[2], r[3]}, ok
	}
	view := p.viewportElement(from)
	for a := from.Parent(); !a.IsZero() && a.Type() == ElementNode && a != view; a = a.Parent() {
		s, ok := a.ScrollBox()
		r, ok2 := in()
		if !ok || !ok2 {
			continue
		}
		sx, sy := from.DocumentScroll()
		pad := a.scrollPadding(float64(s.W), float64(s.H))
		a.ScrollBoxTo(float64(s.Left)+inline.along(s.RTL, r[0], r[2], float64(s.X)-sx+pad[style.Left], float64(s.W)-pad[style.Left]-pad[style.Right]),
			float64(s.Top)+block.into(r[1], r[3], float64(s.Y)-sy+pad[style.Top], float64(s.H)-pad[style.Top]-pad[style.Bottom]))
	}
	r, ok := in()
	if !ok {
		return
	}
	doc := p.shadowTop(from.ref())
	vw, vh := from.DocumentViewport()
	if !p.inFrame(doc) {
		vw, vh = p.ClientSize()
	}
	var pad [4]float64
	for c := p.doc.FirstChild(doc); c != 0; c = p.doc.Next(c) {
		if p.doc.IsElement(c) {
			pad = p.node(c).scrollPadding(float64(vw), float64(vh))
			break
		}
	}
	dx := inline.along(p.list != nil && p.list.RTL, r[0], r[2], pad[style.Left], float64(vw)-pad[style.Left]-pad[style.Right])
	dy := block.into(r[1], r[3], pad[style.Top], float64(vh)-pad[style.Top]-pad[style.Bottom])
	x, s := from.DocumentScroll()
	switch {
	case p.inFrame(doc):
		if dy != 0 {
			p.ScrollFrameDocTo(p.node(doc), s+dy)
		}
	case dx != 0 || dy != 0:
		p.ScrollTo(x+dx, s+dy)
	}
}

// ext is element n's computed Ext, the initial one if it has no style.
func (n Node) ext() *style.Ext {
	var s style.Style
	if r := n.p.styleOf(n.ref()); r != 0 {
		s = *style.Get(n.p.mem, r)
	}
	return s.X(n.p.mem)
}

// scrollPadding is the scroll-padding at the top and bottom of element
// n's scrollport, size px tall.
func (n Node) scrollPadding(w, h float64) (pad [4]float64) {
	x := n.ext()
	for i := range pad {
		size := h
		if i == style.Left || i == style.Right {
			size = w
		}
		if x.ScrollPadSet&(1<<i) != 0 {
			pad[i] = max(float64(x.ScrollPad[i])+float64(x.ScrollPadPct[i])*size/100, 0)
		}
	}
	return pad
}

// along is into along an axis that runs right to left if rtl, which
// starts at its right.
func (align ScrollAlign) along(rtl bool, y, h, top, size float64) float64 {
	if rtl {
		return -align.into(-(y + h), h, -(top + size), size)
	}
	return align.into(y, h, top, size)
}

// into is how far to scroll a scrollport whose top is at top and that
// shows size, to bring the box at y, h tall, into it as align says.
func (align ScrollAlign) into(y, h, top, size float64) float64 {
	switch align {
	case ScrollEnd:
		return y + h - (top + size)
	case ScrollCenter:
		return y + h/2 - (top + size/2)
	case ScrollNearest:
		switch {
		case y >= top && y+h <= top+size:
			return 0
		case y < top || h > size:
			return y - top
		}
		return y + h - (top + size)
	case ScrollIfNeeded, ScrollCenterIfNeeded:
		seen := min(y+h, top+size) - max(y, top)
		switch {
		case seen >= h || seen >= size:
			return 0
		case seen <= 0 && align == ScrollCenterIfNeeded:
			return y + h/2 - (top + size/2)
		case y+h > top+size && h < size:
			return y + h - (top + size)
		}
	}
	return y - top
}
