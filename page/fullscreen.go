package page

import (
	"slices"

	"github.com/samyfodil/avrid/dom"
)

// The Fullscreen API's state of a document: the elements of its top layer
// shown fullscreen, with dom.Layered.Fullscreen set, the last of them its
// fullscreen element, each asked for with the prefixed API or not, which
// names its events, and those events, queued for the next frame. Which
// elements of which documents go fullscreen, as frames' documents ask,
// and when, is for the embedder to say: see js.

// FullscreenCheck is why element n cannot be shown fullscreen, as Chrome
// words it, or "" if it can: the fullscreen element ready check, with
// enabled whether the permissions policy allows its document fullscreen,
// but for the user's activation, which the embedder checks next.
func (n Node) FullscreenCheck(enabled bool) string {
	p, r := n.p, n.ref()
	d := p.doc
	switch {
	case d.NS(r) != dom.NSHTML && !(d.NS(r) == dom.NSSVG && d.Tag(r) == dom.TagSvg):
		return "Element is not an HTML or SVG element"
	case d.IsHTML(r, dom.TagDialog):
		return "Dialog elements are invalid"
	case !p.connected(r):
		return "Element is not connected"
	case !enabled:
		return "Disallowed by permissions policy"
	case p.popoverShowing(r):
		return "The element is already open as a Popover, and therefore cannot be opened via the fullscreen API."
	}
	return ""
}

// EnterFullscreen shows element n fullscreen, unless it is the element
// shown fullscreen already: it hides the popovers n is not in, puts n on
// top of the top layer, prefixed noting whether it was asked for with the
// prefixed API and frame whether it is shown for its frame's document's
// fullscreen element, and queues its fullscreenchange event.
func (n Node) EnterFullscreen(prefixed, frame bool) {
	p, r := n.p, n.ref()
	if p.doc.FullscreenElement() == r {
		return
	}
	ls := &p.toplayer
	until := p.topmostPopoverAncestor(r, ls.hint, 0, false)
	if until == 0 {
		until = p.topmostPopoverAncestor(r, ls.auto, 0, false)
	}
	p.hideAllPopoversUntil(until, false, true)
	p.doc.RemoveTopLayer(r)
	p.addTopLayer(dom.Layered{Ref: r, Fullscreen: true, Frame: frame})
	p.layer(r).prefixed = prefixed
	p.queueFullscreen(r, "fullscreenchange", prefixed)
}

// FullscreenElement is the element the page shows fullscreen, the last
// shown of those it does, or the zero Node if none.
func (p *Page) FullscreenElement() Node { return p.node(p.doc.FullscreenElement()) }

// Fullscreens is how many elements the page shows fullscreen.
func (p *Page) Fullscreens() int {
	k := 0
	for _, l := range p.doc.TopLayer {
		if l.Fullscreen {
			k++
		}
	}
	return k
}

// FullscreenState reports whether element n is shown fullscreen, and
// whether as a frame element for its document's fullscreen element.
func (n Node) FullscreenState() (shown, frame bool) {
	l, ok := n.p.doc.Layer(n.ref())
	return ok && l.Fullscreen, l.Frame
}

// FullscreenForFrame reports whether the page's fullscreen element is a
// frame element shown fullscreen for its document's fullscreen element.
func (p *Page) FullscreenForFrame() bool {
	l, _ := p.doc.Layer(p.doc.FullscreenElement())
	return l.Frame
}

// ExitFullscreen queues the fullscreenchange event of the page's
// fullscreen element, if it has one, and takes that element, or with all
// every element, out of fullscreen.
func (p *Page) ExitFullscreen(all bool) {
	f := p.doc.FullscreenElement()
	if f == 0 {
		return
	}
	p.queueFullscreen(f, "fullscreenchange", p.layer(f).prefixed)
	if !all {
		p.unfullscreen(f)
		return
	}
	for _, l := range slices.Clone(p.doc.TopLayer) {
		if l.Fullscreen {
			p.unfullscreen(l.Ref)
		}
	}
}

// QueueFullscreenError queues the fullscreenerror event of a request to
// show n fullscreen, webkitfullscreenerror if it was prefixed.
func (n Node) QueueFullscreenError(prefixed bool) {
	n.p.queueFullscreen(n.ref(), "fullscreenerror", prefixed)
}

// OnFullscreenRemoved sets fn to be called as the page's fullscreen
// element leaves the document, to exit fullscreen as its embedder does,
// calling ExitFullscreen; without it the page calls that itself.
func (p *Page) OnFullscreenRemoved(fn func()) { p.onFullscreenRemoved = fn }

func (p *Page) unfullscreen(r dom.Ref) {
	p.removeTopLayer(r)
	p.layer(r).prefixed = false
}

// queueFullscreen queues event typ of element r, webkit-prefixed if
// prefixed, to be fired at r, or its document if r has left it.
func (p *Page) queueFullscreen(r dom.Ref, typ string, prefixed bool) {
	if prefixed {
		typ = "webkit" + typ
	}
	ls := &p.toplayer
	ls.frameEvents = append(ls.frameEvents, frameEvent{r: r, e: &Event{Type: typ, Bubbles: true, Composed: true, Trusted: true}, orDoc: true})
}

// fullscreenLeaving runs as the subtree at c leaves the tree: the
// elements in it shown fullscreen leave fullscreen, the page's
// fullscreen element last, as its document exits fullscreen.
func (p *Page) fullscreenLeaving(c dom.Ref) {
	f := p.doc.FullscreenElement()
	if f == 0 {
		return
	}
	for _, l := range slices.Clone(p.doc.TopLayer) {
		if l.Fullscreen && l.Ref != f && p.within(l.Ref, c) {
			p.unfullscreen(l.Ref)
		}
	}
	if !p.within(f, c) {
		return
	}
	if p.onFullscreenRemoved != nil {
		p.onFullscreenRemoved()
	} else {
		p.ExitFullscreen(false)
	}
}
