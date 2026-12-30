package page

import (
	"image"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/paint"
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
	o.BaseURL, o.DocumentURL, o.Charset, o.Script, o.frame, o.cache, o.bases, o.hrefFrom, o.PDFFile, o.PDFView = url, "", "", nil, nil, nil, nil, "", nil, nil
	o.sheetRefs, o.preloads, o.sheetLoads, o.sheetGens, o.loadDone = nil, nil, nil, nil, false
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
	sx, sy := child.ScrollPosition()
	rb, left := 4*w, 4*int(sx)
	for y := range h {
		cy := y + int(sy)
		if cy < 0 || cy >= ci.Rect.Dy() {
			clear(pix[y*(rb+4):][:rb])
			continue
		}
		n := min(rb, max(4*ci.Rect.Dx()-left, 0))
		copy(pix[y*(rb+4):][:n], ci.Pix[cy*ci.Stride+left:][:n])
		clear(pix[y*(rb+4)+n:][:rb-n])
	}
	// The boxes it draws apart, fixed in its viewport, over its content.
	if l := child.list; l != nil && l.Planes.Len()+l.FixedLayers.Len() > 0 {
		part := image.Rect(int(sx), int(sy), int(sx)+w, int(sy)+h)
		child.layers = child.planeLayers(image.Point{}, part, -1, false, child.layers[:0])
		compose.Draw(&image.RGBA{Pix: pix, Stride: rb + 4, Rect: image.Rect(0, 0, w, h)}, child.layers)
	}
}

// paintOver paints p, the page of a frame of its page's origin, into img,
// the image of the frame, over the page under it as ctx has it, as a
// frame loaded for a paint is. It does not for a page scrolled or with
// layers of its own, reporting whether it did.
func (p *Page) paintOver(img *layout.Image, pix []byte, ctx *frameCtx) bool {
	w, h := int(img.W), int(img.H)
	p.SetViewport(w, h)
	if p.Render() != nil {
		return false
	}
	sx, sy := p.ScrollPosition()
	list := p.list
	if sx != 0 || sy != 0 || list == nil || list.Planes.Len()+list.FixedLayers.Len() > 0 || list.Composited.Len() > 0 {
		return false
	}
	p.paintList(list, img, pix, ctx)
	return true
}

// paintList paints list, p's layout, into img, the image of the frame p
// is shown in, over the page under it as ctx has it.
func (p *Page) paintList(list *layout.List, img *layout.Image, pix []byte, ctx *frameCtx) {
	p.paintListAt(list, img, pix, ctx, 0)
}

// paintListAt is paintList for list scrolled to row scroll: it paints the
// bands of the rows the frame shows, from the one scroll is in.
func (p *Page) paintListAt(list *layout.List, img *layout.Image, pix []byte, ctx *frameCtx, scroll int) {
	w, h := int(img.W), int(img.H)
	top := scroll / paint.BandRows * paint.BandRows
	off := scroll - top
	rows := h + off
	scratch := &p.scratch
	fb := p.mem.Slice(scratch.AllocUninit(uint32(4*w*rows), 64), uint32(4*w*rows))
	frameCanvasAt(ctx, list, fb, w, rows, off)
	popt := paint.Options{Workers: p.opt.Workers, Tile: list.Tile, Over: true, LCD: ctx.lcd && !list.GrayText && !p.opt.GrayText, Shift: [2]int{int(ctx.x), int(ctx.y) - off}, Top: top}
	if list.Frames.Len() > 0 {
		fp := &framePainter{doc: p.doc, list: list, mem: p.mem, opt: &p.opt, live: p.liveFrames, ctx: *ctx}
		if h := p.host; h != nil {
			fp.live, fp.views, fp.page = h.liveFrames, h.frameViews, h
		}
		fp.tmp.Init(p.mem)
		popt.Frame = fp.paint
	}
	paint.Paint(list, p.fc, p.mem, fb, w, top+rows, scratch, popt)
	rb := 4 * w
	for y := range h {
		copy(pix[y*(rb+4):][:rb], fb[(y+off)*rb:][:rb])
	}
	scratch.Reset()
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
	ox, oy, ok := p.FrameOrigin(n)
	if !ok {
		return nil, Node{}, 0, 0
	}
	sx, sy := child.ScrollPosition()
	return child, n, x - ox + sx, y - oy + sy
}

// FrameOrigin is the page point where the document frame element n shows
// live is drawn: the corner of n's content box, as last laid out.
func (p *Page) FrameOrigin(n Node) (x, y float64, ok bool) { return p.origin(n, true) }

// PaddingOrigin is the page point of the corner of element n's padding
// box, its border box's inside its border.
func (p *Page) PaddingOrigin(n Node) (x, y float64, ok bool) { return p.origin(n, false) }

func (p *Page) origin(n Node, content bool) (x, y float64, ok bool) {
	if n.p != p {
		return 0, 0, false
	}
	if x, y, _, _, ok = n.Bounds(); !ok {
		return 0, 0, false
	}
	if r := p.styleOf(n.ref()); r != 0 {
		s := style.Get(p.mem, r)
		x += float64(s.Border[style.Left])
		y += float64(s.Border[style.Top])
		if content {
			x += float64(s.Pad[style.Left])
			y += float64(s.Pad[style.Top])
		}
	}
	return x, y, true
}

// ElementAtDeep is the element at page point (x, y), or if that is a
// frame element showing a document live, the element at the point in
// that document, and so on down.
func (p *Page) ElementAtDeep(x, y float64) Node {
	n := p.targetAt(x, y)
	if n.IsZero() {
		return n
	}
	c := p.liveFrames[n.ref()]
	if c == nil {
		return n
	}
	ox, oy, ok := p.FrameOrigin(n)
	if !ok {
		return n
	}
	sx, sy := c.ScrollPosition()
	if in := c.ElementAtDeep(x-ox+sx, y-oy+sy); !in.IsZero() {
		return in
	}
	return n
}

// FocusFrame gives the keys to the document frame element n shows live,
// as pressing a button in it does.
func (p *Page) FocusFrame(n Node) {
	c := p.liveFrames[n.ref()]
	if n.p != p || n.IsZero() || c == nil || p.events.keyFrame == c {
		return
	}
	if p.events.keyFrame == nil {
		p.setFocus(Node{}, false)
	}
	p.events.keyFrame = c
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
