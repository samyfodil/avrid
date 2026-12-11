package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
)

// maxContentPasses bounds how many more times a render lays the page out
// for the boxes with content-visibility: auto that came near the viewport
// or left it.
const maxContentPasses = 8

// contentVis is what a page keeps of its boxes with content-visibility:
// auto: whether each is near enough the viewport to lay out its contents,
// for those whose state was determined, the content box sizes boxes with a
// contain-intrinsic-size of auto last had while laid out with their
// contents, the boxes whose state changed, for a
// contentvisibilityautostatechange event, and whether the last one fired
// at each said it skipped its contents.
type contentVis struct {
	shown    map[dom.Ref]bool
	sizes    map[dom.Ref][2]float32
	events   []dom.Ref
	notified map[dom.Ref]bool
}

// forward moves what c keeps to the nodes' new refs.
func (c *contentVis) forward(fwd func(dom.Ref) dom.Ref) {
	c.shown, c.sizes, c.notified = forwardKeys(c.shown, fwd), forwardKeys(c.sizes, fwd), forwardKeys(c.notified, fwd)
	events := c.events[:0]
	for _, n := range c.events {
		if n = fwd(n); n != 0 {
			events = append(events, n)
		}
	}
	c.events = events
}

func forwardKeys[V any](m map[dom.Ref]V, fwd func(dom.Ref) dom.Ref) map[dom.Ref]V {
	if m == nil {
		return nil
	}
	to := make(map[dom.Ref]V, len(m))
	for n, v := range m {
		if n = fwd(n); n != 0 {
			to[n] = v
		}
	}
	return to
}

func (c *contentVis) setShown(n dom.Ref, v bool) {
	if c.shown == nil {
		c.shown = map[dom.Ref]bool{}
	}
	c.shown[n] = v
}

func (c *contentVis) remember(n dom.Ref, v [2]float32) {
	if c.sizes == nil {
		c.sizes = map[dom.Ref][2]float32{}
	}
	c.sizes[n] = v
}

// showContent takes what list says of the boxes content-visibility may
// skip the contents of: it remembers the sizes of those laid out with
// them, and determines which boxes with content-visibility: auto are near
// the viewport scrolled down to scroll. It reports whether the list must be laid out again,
// with res, for a box that came near or left, or for res to have boxes
// to find them by.
func (p *Page) showContent(list *layout.List, res *layout.Resources, scroll int) bool {
	autos := list.Autos.Slice()
	anyAuto := false
	for _, a := range autos {
		if !a.Skipped {
			p.content.remember(a.Node, [2]float32{a.W, a.H})
		}
		anyAuto = anyAuto || a.Auto
	}
	if !res.Boxes && anyAuto {
		res.Boxes = true
		return true
	}
	near := p.nearViewport(list, scroll)
	if p.between {
		// A layout a script forces keeps them as they are until the
		// next frame looks.
		for n, shown := range near {
			if was, ok := p.content.shown[n]; !ok || was != shown {
				p.dirty, p.relayout = true, true
				break
			}
		}
		return false
	}
	if p.live {
		// A box starts skipped, as Chrome locks it before it first looks
		// where it is, which an event says unless it is shown before.
		for _, a := range autos {
			if _, ok := p.content.shown[a.Node]; a.Auto && !ok {
				p.content.events = append(p.content.events, a.Node)
			}
		}
	}
	changed := false
	for _, a := range autos {
		shown, ok := near[a.Node]
		if !ok {
			continue
		}
		delete(near, a.Node)
		if was := p.content.shown[a.Node]; was == shown {
			p.content.setShown(a.Node, shown)
			continue
		}
		p.content.setShown(a.Node, shown)
		changed = true
		if p.live {
			p.content.events = append(p.content.events, a.Node)
		}
	}
	res.Shown, res.Remembered = p.content.shown, p.content.sizes
	return changed
}

// nearViewport is whether each box with content-visibility: auto in list
// is near the viewport scrolled down to scroll, as Chrome finds with an
// intersection observer whose margins grow the viewport, and the boxes
// that clip the box, by one and a half times the viewport's size on each
// side; a box clipped to nothing, as in one that skips its contents, is
// not.
func (p *Page) nearViewport(list *layout.List, scroll int) map[dom.Ref]bool {
	var near map[dom.Ref]bool
	for _, a := range list.Autos.Slice() {
		if a.Auto {
			if near == nil {
				near = map[dom.Ref]bool{}
			}
			near[a.Node] = false
		}
	}
	if near == nil {
		return nil
	}
	mx, my := float32(p.opt.Width)*3/2, float32(p.opt.Height)*3/2
	sx := float32(p.scrollX)
	view := [4]float32{sx - mx, float32(scroll) - my, sx + float32(p.opt.Width) + mx, float32(scroll+p.opt.Height) + my}
	cmds := list.Cmds.Slice()
	for i := range cmds {
		c := &cmds[i]
		if c.Kind != layout.CmdBox || c.Color&layout.BoxGenerated != 0 {
			continue
		}
		n := dom.Ref(c.Mask)
		if v, ok := near[n]; !ok || v {
			continue
		}
		b := list.Box(c)
		r := [4]float32{b[0], b[1], b[0] + b[2], b[1] + b[3]}
		in := meets(r, view)
		for clip := c.Clip; in && clip != 0 && int(clip) <= len(cmds); clip = cmds[clip-1].Color {
			k := &cmds[clip-1]
			in = k.W > 0 && k.H > 0 && meets(r, [4]float32{float32(k.X) - mx, float32(k.Y) - my, float32(k.X+k.W) + mx, float32(k.Y+k.H) + my})
		}
		near[n] = in
	}
	return near
}

// meets reports whether rectangles a and b, x0, y0, x1, y1, meet, edges
// included.
func meets(a, b [4]float32) bool {
	return a[0] <= b[2] && a[2] >= b[0] && a[1] <= b[3] && a[3] >= b[1]
}

// contentMoved reports whether scrolling to scroll brings a box with
// content-visibility: auto near the viewport or takes one away.
func (p *Page) contentMoved(scroll int) bool {
	if p.list == nil || p.list.Autos.Len() == 0 {
		return false
	}
	for n, shown := range p.nearViewport(p.list, scroll) {
		if p.content.shown[n] != shown {
			return true
		}
	}
	return false
}

// FireContentVisibilityEvents fires contentvisibilityautostatechange at
// the boxes with content-visibility: auto whose contents the renders since
// the last call began or stopped skipping, Detail 1 if they skip them now,
// as Chrome does as a frame begins: at each box once, and only if that
// differs from what the last event at it said.
func (p *Page) FireContentVisibilityEvents() {
	c := &p.content
	events := c.events
	c.events = nil
	for _, n := range events {
		skipped := !c.shown[n]
		if was, ok := c.notified[n]; ok && was == skipped || !p.doc.IsElement(n) {
			continue
		}
		if c.notified == nil {
			c.notified = map[dom.Ref]bool{}
		}
		c.notified[n] = skipped
		detail := 0
		if skipped {
			detail = 1
		}
		p.node(n).Dispatch(&Event{Type: "contentvisibilityautostatechange", Bubbles: true, Cancelable: true, Trusted: true, Detail: detail})
	}
}

// SkipsContent reports whether element n, with content-visibility: auto,
// skips its contents: while far from the viewport, and until the page first
// looks where it is.
func (n Node) SkipsContent() bool {
	return n.node() && !n.p.content.shown[n.ref()]
}
