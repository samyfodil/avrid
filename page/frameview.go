package page

import (
	"errors"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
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
// sheets is not read. Its boxes are not looked up yet: what is in it is
// not hit, measured or found visible.

// viewArenas are the arenas of a view of a frame's document: its
// docArena holds what it decodes, not the tree, which is its page's.
func (p *Page) viewArenas() []*pagemem.Arena {
	return []*pagemem.Arena{&p.docArena, &p.styleArena, &p.frameArena, &p.scratch, &p.sheetArena, &p.renderArena, &p.matchArena, &p.flatArena, &p.treeArena, &p.hiddenArena, &p.fbArena, &p.fixArena, &p.fadeArena, &p.barArena, &p.docSpare, &p.cacheArena}
}

// layOutFrameDocs lays out views of the documents of the page's
// about:blank frames shown in its document, at their frames' sizes in
// the page's last layout, in place of the views it had.
func (p *Page) layOutFrameDocs() {
	old := p.frameViews
	p.frameViews = nil
	for doc, fd := range p.frameDocs {
		el := p.node(fd.el)
		if _, _, ok := p.FrameSize(el); !ok || !p.connected(fd.el) || p.doc.FirstChild(doc) == 0 {
			continue
		}
		if p.frameViews == nil {
			p.frameViews = map[dom.Ref]*Page{}
		}
		// One that fails is kept as nil, painted as nothing.
		p.frameViews[fd.el] = p.viewOf(doc, el)
	}
	for _, v := range old {
		if v != nil {
			v.closeView()
		}
	}
}

// frameDocShown reports whether iframe el shows a document of the page's
// that has something in it.
func (p *Page) frameDocShown(el dom.Ref) bool {
	for doc, fd := range p.frameDocs {
		if fd.el == el && p.doc.FirstChild(doc) != 0 {
			return true
		}
	}
	return false
}

// viewOf lays out document doc, which iframe el shows, as a view at the
// size of el's content box; nil if that fails.
func (p *Page) viewOf(doc dom.Ref, el Node) *Page {
	v := &Page{mem: p.mem, fc: p.fc, doc: p.doc, view: true}
	for _, a := range v.viewArenas() {
		a.Init(p.mem)
	}
	v.matches.Init(&v.matchArena)
	v.rasters.Init(p.mem)
	v.opt = p.FrameOptions(el, p.BaseURL())
	v.opt.MaxHeight = v.opt.Height
	v.opt.Scrolled = false
	// What it loads is kept with what its page loads, which a frame of
	// the page's origin shares.
	v.opt.cache = p.opt.cache
	d := p.doc
	root, mode := d.Root, d.Mode
	d.Root, d.Mode = doc, p.frameDocMode(doc)
	defer func() { d.Root, d.Mode = root, mode }()
	if err := v.renderView(); err != nil {
		v.ungenerate()
		v.closeView()
		return nil
	}
	v.ungenerate()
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
	v.paintList(v.list, img, pix, ctx)
}
