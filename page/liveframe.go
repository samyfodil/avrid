package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// A live frame is the document of a frame element shown as a page of its
// own, which scripts may run in: the page draws its image in the frame's
// content box as it paints, and gives it the input that falls in that box
// or, once it has been clicked, the keys.

// SetFrame shows child, live, in frame element n in place of the document
// n's attributes name; nil goes back to that document.
func (p *Page) SetFrame(n Node, child *Page) {
	if n.p != p || n.ref() == 0 {
		return
	}
	if child == nil {
		if c := p.liveFrames[n.ref()]; c != nil {
			if p.events.frame == c {
				p.events.frame = nil
			}
			if p.events.keyFrame == c {
				p.events.keyFrame = nil
			}
			if p.events.heldFrame == c {
				p.events.heldFrame = nil
			}
		}
		delete(p.liveFrames, n.ref())
	} else {
		if p.liveFrames == nil {
			p.liveFrames = map[dom.Ref]*Page{}
		}
		p.liveFrames[n.ref()] = child
	}
	p.FramesChanged()
}

// FrameLoading leaves frame element n empty, rather than draw the document
// its attributes name, while the one to show live in it is on its way.
func (p *Page) FrameLoading(n Node) {
	if n.p != p || n.ref() == 0 || p.liveFrames[n.ref()] != nil {
		return
	}
	if p.liveFrames == nil {
		p.liveFrames = map[dom.Ref]*Page{}
	}
	p.liveFrames[n.ref()] = nil
	p.FramesChanged()
}

// FramesChanged marks the page to paint again, as a document shown live
// in one of its frames rendered anew.
func (p *Page) FramesChanged() {
	if p.list == nil || p.list.Copied {
		p.changed()
		return
	}
	p.repaint = true
}

// FrameSize is the size in px of the image frame element n's document is
// drawn into, its content box, as last laid out.
func (p *Page) FrameSize(n Node) (w, h int, ok bool) {
	if p.list == nil || n.p != p {
		return 0, 0, false
	}
	for _, f := range p.list.Frames.Slice() {
		if f.Node == n.ref() {
			img := (*layout.Image)(p.mem.Ptr(f.Image))
			return int(img.W), int(img.H), true
		}
	}
	return 0, 0, false
}

// FrameOptions are the options to open the document at url with, to show
// it live in frame element n: the page's, at the size of n's content box
// as last laid out, or 300×150, scrolled unless n says it is not, its
// canvas a frame's.
func (p *Page) FrameOptions(n Node, url string) Options {
	o := p.opt
	w, h, ok := p.FrameSize(n)
	if !ok {
		w, h = 300, 150
	}
	o.Width, o.Height, o.MinHeight, o.MaxHeight = w, h, h, 0
	o.BaseURL, o.Charset, o.Script, o.frame, o.cache = url, "", nil, nil, nil
	sc, _ := n.Attr("scrolling")
	o.Scrolled = !equalFoldStr(sc, "no")
	o.Frame = layout.FrameLight
	if style.Of(p.doc, n.ref()).Scheme == style.SchemeDark {
		o.Frame = layout.FrameDark
	}
	return o
}

// paintLive draws child's image into img, the image of the frame it is
// shown in, at that size.
func paintLive(child *Page, img *layout.Image, pix []byte) {
	w, h := int(img.W), int(img.H)
	child.SetViewport(w, h)
	if child.Render() != nil {
		return
	}
	ci := child.Image()
	_, sy := child.ScrollPosition()
	rb := 4 * w
	for y := range h {
		cy := y + int(sy)
		if cy < 0 || cy >= ci.Rect.Dy() {
			clear(pix[y*(rb+4):][:rb])
			continue
		}
		n := min(rb, 4*ci.Rect.Dx())
		copy(pix[y*(rb+4):][:n], ci.Pix[cy*ci.Stride:][:n])
		clear(pix[y*(rb+4)+n:][:rb-n])
	}
}

// frameAt is the live frame whose content box holds page point (x, y),
// its element and the point in its page, or while a button pressed in a
// frame is held, that frame's.
func (p *Page) frameAt(x, y float64) (*Page, Node, float64, float64) {
	if len(p.liveFrames) == 0 {
		return nil, Node{}, 0, 0
	}
	var n Node
	child := p.events.heldFrame
	if child != nil {
		for r, c := range p.liveFrames {
			if c == child {
				n = p.node(r)
			}
		}
	} else {
		n = p.ElementAt(x, y)
		if n.IsZero() {
			return nil, Node{}, 0, 0
		}
		if child = p.liveFrames[n.ref()]; child == nil {
			return nil, Node{}, 0, 0
		}
	}
	ox, oy, _, _, ok := n.Bounds()
	if !ok {
		return nil, Node{}, 0, 0
	}
	if r := p.styleOf(n.ref()); r != 0 {
		s := style.Get(p.mem, r)
		ox += float64(s.Border[style.Left] + s.Pad[style.Left])
		oy += float64(s.Border[style.Top] + s.Pad[style.Top])
	}
	sx, sy := child.ScrollPosition()
	return child, n, x - ox + sx, y - oy + sy
}

// intoFrame moves the mouse into live frame child, out of the one it was
// in.
func (p *Page) intoFrame(child *Page, m Mods) {
	if old := p.events.frame; old != nil && old != child {
		old.leaveFrames(m)
	}
	p.events.frame = child
}

// leaveFrames moves the mouse out of the page and the frames in it.
func (p *Page) leaveFrames(m Mods) {
	if c := p.events.frame; c != nil {
		c.leaveFrames(m)
		p.events.frame = nil
	}
	p.leave(-1, -1, m)
}

// FocusedFrame is the live frame that has the keys, or nil.
func (p *Page) FocusedFrame() *Page { return p.events.keyFrame }
