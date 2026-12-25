package page

import (
	"errors"
	"math"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/paint"
)

// The documents of a page's about:blank frames are in its own tree (see
// NewFrameDocument). Each that an iframe of the page's document shows is
// styled and laid out as a view: a page of its own but for its tree and
// memory, which are the page's, rendered as the page renders with the
// document's root and mode its own. That happens as the page restyles,
// its tree as the document has it, styling having changed nothing in it
// yet; the view gives its tree back so before the page styles its own.
// The page paints a view's layout where it paints the frame, over the
// page as a frame of its origin is painted.
//
// A view is laid out anew each time the page is, at the size the frame
// had in the page's last layout, but for a layout a script forces between
// frames, which paints nothing and leaves the views to the next render.
// What it loads is kept in its page's cache. It is not live: it has no
// scroll position, selection or layers, and what the CSSOM made of its
// sheets is not read. What its document's nodes are measured as is its
// layout's, in the frame's viewport (see viewed), and the mouse's events
// at the frame go to what is there in it.

// viewArenas are the arenas of a view of a frame's document: its
// docArena holds what it decodes, not the tree, which is its page's.
func (p *Page) viewArenas() []*pagemem.Arena {
	return []*pagemem.Arena{&p.docArena, &p.styleArena, &p.frameArena, &p.scratch, &p.sheetArena, &p.renderArena, &p.matchArena, &p.flatArena, &p.treeArena, &p.hiddenArena, &p.fbArena, &p.fixArena, &p.fadeArena, &p.barArena, &p.docSpare, &p.cacheArena, &p.useArena, &p.shaping.arena}
}

// layOutFrameDocs lays out views of the documents of the page's
// about:blank frames shown in its document, at their frames' sizes in
// the page's last layout, then of those shown in theirs, at their sizes
// in those views, and so on, in place of the views it had.
func (p *Page) layOutFrameDocs() {
	old := p.frameViews
	p.frameViews = nil
	due := make(map[dom.Ref]bool, len(p.frameDocs))
	for doc := range p.frameDocs {
		if p.doc.FirstChild(doc) != 0 {
			due[doc] = true
		}
	}
	for range maxFrameDepth {
		laid := false
		for doc := range due {
			fd := p.frameDocs[doc]
			var opt Options
			ok := false
			if p.connected(fd.el) {
				el := p.node(fd.el)
				if _, _, ok = p.FrameSize(el); ok {
					opt = p.FrameOptions(el, p.frameBase(doc))
				}
			} else if out, in := p.frameDocs[p.shadowTop(fd.el)]; in {
				ov, built := p.frameViews[out.el]
				if !built {
					// Its frame's document is not laid out yet.
					continue
				}
				if ov != nil {
					ov.in(func() {
						el := Node{ov, p.node(fd.el).h}
						if _, _, ok = ov.FrameSize(el); ok {
							opt = ov.FrameOptions(el, p.frameBase(doc))
						}
					})
				}
			}
			delete(due, doc)
			if !ok {
				continue
			}
			opt.bases = p.opt.bases
			if p.frameViews == nil {
				p.frameViews = map[dom.Ref]*Page{}
			}
			// One that fails is kept as nil, painted as nothing.
			p.frameViews[fd.el] = p.viewOf(doc, opt)
			laid = true
		}
		if !laid {
			break
		}
	}
	for _, v := range old {
		if v != nil {
			v.closeView()
		}
	}
}

// FrameDocumentShown reports whether iframe el shows a document of the
// page's that has something in it, laid out as the page is.
func (p *Page) FrameDocumentShown(el Node) bool { return el.p == p && p.frameDocShown(el.ref()) }

func (p *Page) frameDocShown(el dom.Ref) bool {
	for doc, fd := range p.frameDocs {
		if fd.el == el && p.doc.FirstChild(doc) != 0 {
			return true
		}
	}
	return false
}

// viewOf lays out document doc as a view with the options of the iframe
// that shows it, opt; nil if that fails.
func (p *Page) viewOf(doc dom.Ref, opt Options) *Page {
	v := &Page{mem: p.mem, fc: p.fc, doc: p.doc, view: true, host: p, root: doc, mode: p.frameDocMode(doc), docSel: p.frameDocs[doc].sel, designDocs: p.designDocs, focusFrame: p.focusFrame,
		cssom: p.cssom, sheetEpochs: p.sheetEpochs, constructed: p.constructed, adopted: p.adopted,
		scrolls: p.frameDocs[doc].boxes, bars: p.frameDocs[doc].bars}
	for _, a := range v.viewArenas() {
		a.Init(p.mem)
	}
	v.matches.Init(&v.matchArena)
	v.rasters.Init(p.mem)
	v.opt = opt
	// One that scrolls is laid out scrolled to where it is, its fixed
	// boxes in place, and painted there.
	v.opt.MaxHeight = v.opt.Height
	if v.opt.Scrolled {
		v.opt.MaxHeight = defaultMaxHeight
		v.scroll = p.frameDocs[doc].scroll
	}
	// What it loads is kept with what its page loads, which a frame of
	// the page's origin shares.
	v.opt.cache = p.opt.cache
	var err error
	v.in(func() {
		// Content that got shorter than it was scrolled moves it back,
		// as in Chrome.
		if err = v.renderView(); err == nil && v.scroll > v.maxScroll() {
			v.scroll = v.maxScroll()
			fd := p.frameDocs[doc]
			fd.scroll, fd.scrolled = v.scroll, true
			p.frameDocs[doc] = fd
			err = v.renderView()
		}
		v.ungenerate()
	})
	for _, r := range v.boxScrolled {
		p.boxMoved(r)
	}
	v.boxScrolled = v.boxScrolled[:0]
	if err != nil {
		v.closeView()
		return nil
	}
	return v
}

// renderView styles and lays out the view, recovering from running out
// of page memory.
func (v *Page) renderView() (err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok || !errors.Is(e, pagemem.ErrOutOfMemory) {
				panic(r)
			}
			err = e
		}
	}()
	return v.render()
}

// closeView gives the memory of view v back to its page's.
func (v *Page) closeView() {
	for _, a := range v.viewArenas() {
		a.Reset()
	}
	v.rasters.Reset()
	v.closed = true
}

// paintView paints view v, the document of a frame of its page, into
// img, the frame's image, over the page under it as ctx has it.
func (v *Page) paintView(img *layout.Image, pix []byte, ctx *frameCtx) {
	if v.list == nil {
		return
	}
	v.paintListAt(v.list, img, pix, ctx, v.scroll)
	if v.vbar.on {
		v.paintBar(pix, int(img.W), int(img.H), v.bar())
	}
	if v.vbar.hon {
		v.paintBar(pix, int(img.W), int(img.H), v.hbar())
	}
}

// paintBar paints view v's viewport scroll bar b over pix, the w×h image
// of its frame, rows 4 bytes apart more than its width.
func (v *Page) paintBar(pix []byte, w, h int, b layout.Bar) {
	bw, bh := int(b.Thick), int(b.Length)
	if !b.Vertical {
		bw, bh = int(b.Length+b.Corner), int(b.Thick)
	}
	x, y := int(b.X), int(b.Y)
	if x < 0 || y < 0 || x+bw > w || y+bh > h {
		return
	}
	b.X, b.Y = 0, 0
	defer v.scratch.Reset()
	defer v.barArena.Reset()
	l := layout.Bars(v.mem, &v.barArena, &v.scratch, bw, []layout.Bar{b})
	size := uint32(bw * bh * 4)
	fb := v.mem.Slice(v.barArena.Alloc(size, 64), size)
	paint.Paint(l, v.fc, v.mem, fb, bw, bh, &v.scratch, paint.Options{Workers: 1})
	rb := 4*w + 4
	for r := range bh {
		copy(pix[(y+r)*rb+4*x:][:4*bw], fb[r*4*bw:][:4*bw])
	}
}

// viewed is n homed in the view of the about:blank frame whose document
// holds it, laid out now if a layout a script forced left it to the next
// render; false for a node of the page's own document, or of a document
// no view shows. What is measured of it is in the frame's viewport, which
// does not scroll.
func (n Node) viewed() (Node, bool) {
	p := n.p
	if p == nil || p.view || len(p.frameDocs) == 0 || n.ref() == 0 || n.ref() == windowRef {
		return n, false
	}
	p.ungenerate()
	v := p.viewFor(p.shadowTop(n.ref()))
	if v == nil {
		return n, false
	}
	return Node{v, n.h}, true
}

// viewFor is the view of document doc, the document of an about:blank
// frame, laid out now if a layout a script forced left it to the next
// render; nil if no view shows it.
func (p *Page) viewFor(doc dom.Ref) *Page {
	if p.view {
		return nil
	}
	fd, ok := p.frameDocs[doc]
	if !ok || !p.layoutNow() {
		return nil
	}
	if p.viewsDue {
		p.ungenerate()
		p.layOutFrameDocs()
		p.viewsDue = false
	}
	return p.frameViews[fd.el]
}

// shownDoc is the document of the page's that iframe el shows, or 0.
func (p *Page) shownDoc(el dom.Ref) dom.Ref {
	for doc, fd := range p.frameDocs {
		if fd.el == el {
			return doc
		}
	}
	return 0
}

// ElementAtIn is the element at point (x, y) of the viewport of doc, the
// document of an about:blank frame of the page, as ElementAt has it for
// the page's: none outside the viewport.
func (p *Page) ElementAtIn(doc Node, x, y float64) Node {
	v := p.viewOfDoc(doc)
	if !v.inClient(x, y) {
		return Node{}
	}
	var n Node
	v.in(func() { n = v.ElementAt(x, y+float64(v.scroll)) })
	return p.node(n.ref())
}

// CaretAtIn is where the caret goes for point (x, y) of the viewport of
// doc, the document of an about:blank frame of the page, as CaretAt has
// it for the page's.
func (p *Page) CaretAtIn(doc Node, x, y float64) (n Node, offset int, ok bool) {
	v := p.viewOfDoc(doc)
	if !v.inClient(x, y) {
		return Node{}, 0, false
	}
	v.in(func() { n, offset, ok = v.CaretAt(x, y+float64(v.scroll)) })
	return p.node(n.ref()), offset, ok
}

// inClient reports whether view v's viewport, less its scroll bar, holds
// client point (x, y).
func (v *Page) inClient(x, y float64) bool {
	if v == nil {
		return false
	}
	w, h := v.ClientSize()
	return x >= 0 && y >= 0 && x < float64(w) && y < float64(h)
}

func (p *Page) viewOfDoc(doc Node) *Page {
	if doc.p != p || doc.ref() == 0 {
		return nil
	}
	p.ungenerate()
	return p.viewFor(doc.ref())
}

// targetAt is the element at page point (x, y) the mouse's events go to:
// ElementAt's, or if that is an iframe whose about:blank document a view
// shows, the element at the point in it, and so on down.
func (p *Page) targetAt(x, y float64) Node {
	n := p.ElementAt(x, y)
	for range maxFrameDepth {
		if len(p.frameDocs) == 0 || n.IsZero() {
			break
		}
		doc := p.shownDoc(n.ref())
		if doc == 0 {
			break
		}
		ox, oy, ok := p.docOrigin(doc)
		if !ok {
			break
		}
		in := p.ElementAtIn(p.node(doc), x-ox, y-oy)
		if in.IsZero() {
			break
		}
		n = in
	}
	return n
}

// docOrigin is the page point at the corner of the viewport of doc, the
// document of an about:blank frame: the corner of its iframe's content
// box, through the frames that iframe is in, as they are scrolled.
func (p *Page) docOrigin(doc dom.Ref) (x, y float64, ok bool) {
	for range maxFrameDepth {
		fd, in := p.frameDocs[doc]
		if !in {
			return x, y, true
		}
		// The iframe's corner in its document's content.
		ox, oy, at := p.FrameOrigin(p.node(fd.el))
		if !at {
			return 0, 0, false
		}
		x, y = x+ox, y+oy
		doc = p.shadowTop(fd.el)
		if p.inFrame(doc) {
			y -= p.FrameDocScroll(p.node(doc))
		}
	}
	return 0, 0, false
}

// ClientOrigin is the page point at the corner of the viewport of the
// document n is in, from which the client coordinates of its events are
// measured: the page's scroll position, or the corner of the content box
// of the about:blank frame that shows it.
func (n Node) ClientOrigin() (x, y float64) {
	if n.p == nil {
		return 0, 0
	}
	p := n.p
	if len(p.frameDocs) > 0 && n.node() {
		if doc := p.shadowTop(n.ref()); p.inFrame(doc) {
			if x, y, ok := p.docOrigin(doc); ok {
				return x, y
			}
		}
	}
	return p.ScrollPosition()
}

// in runs fn with the tree's root and mode those of v's document, as v
// is rendered with.
func (v *Page) in(fn func()) {
	d := v.doc
	root, mode := d.Root, d.Mode
	d.Root, d.Mode = v.root, v.mode
	defer func() { d.Root, d.Mode = root, mode }()
	fn()
}

// DocumentScroll is the scroll position of the viewport of the document n
// is in: its page's, or 0 in an about:blank frame's.
func (n Node) DocumentScroll() (x, y float64) {
	if m, ok := n.viewed(); ok {
		return m.p.ScrollPosition()
	}
	return n.p.ScrollPosition()
}

// DocumentViewport is the size of the viewport of the document n is in:
// its page's, or an about:blank frame's.
func (n Node) DocumentViewport() (w, h int) {
	if m, ok := n.viewed(); ok {
		return m.p.Viewport()
	}
	return n.p.Viewport()
}

// DocumentScrollSize is the size of the content the viewport of the
// document n is in scrolls, as its root element's scrollWidth and
// scrollHeight are: the page's, or an about:blank frame's.
func (n Node) DocumentScrollSize() (w, h int) {
	if m, ok := n.viewed(); ok {
		m.p.in(func() { w, h = m.p.ScrollSize() })
		return w, h
	}
	return n.p.ScrollSize()
}

// AXTreeIn is the accessibility tree of doc, the document of an
// about:blank frame of the page, as AXTree has the page's; nil if no view
// shows it.
func (p *Page) AXTreeIn(doc Node) *AXNode {
	v := p.viewOfDoc(doc)
	if v == nil {
		return nil
	}
	var root *AXNode
	v.in(func() {
		a := newAX(v)
		a.focused = v.node(p.Focused().ref())
		root = &AXNode{Node: v.Document(), Role: "document", Name: v.DocumentTitle()}
		a.children(v.Document(), root)
	})
	p.homeAX(root)
	return root
}

// homeAX gives the nodes of x, of a view's tree, to the page.
func (p *Page) homeAX(x *AXNode) {
	x.Node = p.node(x.Node.ref())
	for _, c := range x.Children {
		p.homeAX(c)
	}
}

// FrameDocScroll is how far the viewport of document doc, an about:blank
// frame's, is scrolled down.
func (p *Page) FrameDocScroll(doc Node) float64 {
	if doc.p != p {
		return 0
	}
	return float64(p.frameDocs[doc.ref()].scroll)
}

// ScrollFrameDocTo scrolls the viewport of document doc, an about:blank
// frame's, to y within its content, as its window's scrollTo does, to the
// nearest pixel, laying it out first.
func (p *Page) ScrollFrameDocTo(doc Node, y float64) {
	if doc.p != p {
		return
	}
	s := 0
	if v := p.viewFor(doc.ref()); v != nil {
		s = min(max(int(math.Round(y)), 0), v.maxScroll())
	}
	p.stopWheel(scrollTarget{toFrameDoc, doc.ref()})
	p.setFrameDocScroll(doc.ref(), s)
}

// setFrameDocScroll scrolls the viewport of document doc to s, which its
// view is laid out at again.
func (p *Page) setFrameDocScroll(doc dom.Ref, s int) {
	fd, ok := p.frameDocs[doc]
	if !ok || fd.scroll == s {
		return
	}
	fd.scroll, fd.scrolled = s, true
	p.frameDocs[doc] = fd
	p.viewsDue = true
	p.changed()
}

// FrameDocScrolled reports whether the viewport of document doc scrolled
// since the last call, for its scroll event.
func (p *Page) FrameDocScrolled(doc Node) bool {
	fd, ok := p.frameDocs[doc.ref()]
	if doc.p != p || !ok || !fd.scrolled {
		return false
	}
	fd.scrolled = false
	p.frameDocs[doc.ref()] = fd
	return true
}
