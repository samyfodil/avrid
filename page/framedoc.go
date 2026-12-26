package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/pagemem"
)

// frameDoc is what the page keeps of the document of a frame's window:
// the event target of its window, the iframe that shows it, whether it
// is in no-quirks mode, and its selection, which its view paints.
type frameDoc struct {
	window, el dom.Ref
	standard   bool
	sel        docSel
	// base is the page's base URL when the document was made, which it
	// falls back to, as about:blank's does in Chrome, whatever the page's
	// is after, and lastBase its base URL as Page.rebase last noted it.
	base, lastBase string
	// scroll is how far its viewport is scrolled down, and scrolled set
	// if it scrolled since its last scroll event.
	scroll   int
	scrolled bool
	// boxes is where the boxes in it that scroll their overflow are
	// scrolled to, and bars which of those whose overflow is auto show
	// scroll bars, which its view lays it out with.
	boxes map[dom.Ref][2]int32
	bars  map[dom.Ref]uint8
	// names and windowNames count the names its elements give it and its
	// window (dom.Document.FrameNames), and watch is told of each name it
	// comes to have and no longer has.
	names, windowNames map[string]int32
	watch              func(name string, added bool)
}

// NewFrameDocument makes the document of the window of iframe el that
// shows about:blank, empty until FillFrameDocument, apart from the
// page's, and the event target of its window, at which the events of its
// nodes end their path as the page's end at the page's window. Its nodes
// are connected, as the page's are, until CloseFrameDocument.
func (p *Page) NewFrameDocument(el Node) (doc, window Node) {
	doc = p.node(p.doc.NewDocument())
	window = p.node(p.doc.NewDocument())
	if p.frameDocs == nil {
		p.frameDocs = map[dom.Ref]frameDoc{}
		p.doc.FrameOwner, p.doc.FrameNames = p.frameOwner, p.frameNames
	}
	base := p.BaseURL()
	p.frameDocs[doc.ref()] = frameDoc{window: window.ref(), el: el.ref(), base: base, lastBase: base, boxes: map[dom.Ref][2]int32{}, bars: map[dom.Ref]uint8{}}
	return doc, window
}

// frameBase is the base URL document doc, which NewFrameDocument made,
// falls back to.
func (p *Page) frameBase(doc dom.Ref) string {
	if fd, ok := p.frameDocs[doc]; ok && fd.base != "" {
		return fd.base
	}
	return p.BaseURL()
}

// frameOwner is the iframe that shows doc, a document NewFrameDocument
// made, or 0.
func (p *Page) frameOwner(doc dom.Ref) dom.Ref {
	if fd, ok := p.frameDocs[doc]; ok {
		return fd.el
	}
	return 0
}

// SetFrameDocumentQuirks sets the mode of doc, a document NewFrameDocument
// made: quirks, as about:blank's is, or no-quirks, as its parser found it
// once something wrote into it.
func (p *Page) SetFrameDocumentQuirks(doc Node, quirks bool) {
	if fd, ok := p.frameDocs[doc.ref()]; ok && doc.p == p {
		fd.standard = !quirks
		p.frameDocs[doc.ref()] = fd
		p.changed()
	}
}

// frameDocMode is the mode of doc, a document NewFrameDocument made.
func (p *Page) frameDocMode(doc dom.Ref) dom.Mode {
	if p.frameDocs[doc].standard {
		return dom.NoQuirks
	}
	return dom.Quirks
}

// FillFrameDocument gives doc, a document NewFrameDocument made, what
// about:blank holds: <html><head></head><body></body></html> with no
// doctype.
func (p *Page) FillFrameDocument(doc Node) {
	if doc.p != p || !p.inFrame(doc.ref()) {
		return
	}
	html.ParseInto(p.doc, doc.ref(), nil, &p.scratch, html.Options{})
	p.scratch.Reset()
}

// CloseFrameDocument takes document doc, which NewFrameDocument made, out
// of the page's frames: its nodes are no longer connected, nor do its
// events reach its window.
func (p *Page) CloseFrameDocument(doc Node) {
	if doc.p != p {
		return
	}
	if fd, ok := p.frameDocs[doc.ref()]; ok {
		if p.closedDocs == nil {
			p.closedDocs = map[dom.Ref]bool{}
		}
		p.closedDocs[doc.ref()], p.closedDocs[fd.window] = true, false
	}
	// Its iframe no longer paints it: a document that loads there, or
	// nothing.
	if fd, ok := p.frameDocs[doc.ref()]; ok {
		if v, ok := p.frameViews[fd.el]; ok {
			if v != nil {
				v.closeView()
			}
			delete(p.frameViews, fd.el)
			p.changed()
		}
	}
	delete(p.frameDocs, doc.ref())
	delete(p.designDocs, doc.ref())
	if p.focusFrame == doc.ref() {
		p.focusFrame = 0
	}
}

// inFrame reports whether r is the document of a frame's window.
func (p *Page) inFrame(r dom.Ref) bool {
	_, ok := p.frameDocs[r]
	return ok
}

// connectedAnywhere reports whether node r is in the page's document or
// in that of a frame's window, as the DOM has a node connected.
func (p *Page) connectedAnywhere(r dom.Ref) bool {
	if len(p.frameDocs) == 0 {
		return p.connected(r)
	}
	return p.connected(r) || p.inFrame(p.shadowTop(r))
}

// shadowTop is the root of the tree node r is in, across shadow roots.
func (p *Page) shadowTop(r dom.Ref) dom.Ref {
	d := p.doc
	for {
		if pr := d.Parent(r); pr != 0 {
			r = pr
		} else if h := d.ShadowHost(r); h != 0 {
			r = h
		} else {
			return r
		}
	}
}

// frameNames is the page's dom.Document.FrameNames: the counts of the
// names the elements of frames' documents give them.
func (p *Page) frameNames(doc dom.Ref, name []byte, delta int32, window bool) {
	fd, ok := p.frameDocs[doc]
	if !ok {
		return
	}
	if fd.names == nil {
		fd.names, fd.windowNames = map[string]int32{}, map[string]int32{}
		p.frameDocs[doc] = fd
	}
	counts := fd.names
	if window {
		counts = fd.windowNames
	}
	was := counts[string(name)]
	now := was + delta
	if now > 0 {
		counts[string(name)] = now
	} else {
		delete(counts, string(name))
	}
	if !window && fd.watch != nil && (was > 0) != (now > 0) {
		fd.watch(string(name), now > 0)
	}
}

// forwardFrames follows the frames' documents and windows to where a
// compaction moved them, forgetting those it let go.
func (p *Page) forwardFrames(fwd func(dom.Ref) dom.Ref) {
	p.focusFrame = fwd(p.focusFrame)
	for _, v := range p.frameViews {
		if v != nil {
			v.closeView()
		}
	}
	p.frameViews = nil
	if len(p.designDocs) > 0 {
		m := make(map[dom.Ref]bool, len(p.designDocs))
		for d := range p.designDocs {
			if d = fwd(d); d != 0 {
				m[d] = true
			}
		}
		p.designDocs = m
	}
	if len(p.frameDocs) == 0 {
		return
	}
	m := make(map[dom.Ref]frameDoc, len(p.frameDocs))
	for d, f := range p.frameDocs {
		if d, f.window, f.el = fwd(d), fwd(f.window), fwd(f.el); d != 0 && f.window != 0 {
			f.sel = f.sel.forward(fwd)
			f.boxes, f.bars = forwardKeys(f.boxes, fwd), forwardKeys(f.bars, fwd)
			m[d] = f
		}
	}
	p.frameDocs = m
}

// docOf is the document that holds node n, the page's or a frame's, or
// the root of the tree it is in.
func (p *Page) docOf(n Node) Node { return p.node(p.shadowTop(n.ref())) }

// bodyOf is the body of document doc, the page's or a frame's.
// viewportElement is the element whose box the viewport of the document
// n is in scrolls, the page's or an about:blank frame's: its root, or in
// quirks mode its body.
func (p *Page) viewportElement(n Node) Node {
	doc := p.shadowTop(n.ref())
	if !p.inFrame(doc) {
		if p.Quirks() {
			return p.Body()
		}
		return p.DocumentElement()
	}
	if !p.frameDocs[doc].standard {
		return p.bodyOf(doc)
	}
	for c := p.doc.FirstChild(doc); c != 0; c = p.doc.Next(c) {
		if p.doc.IsElement(c) {
			return p.node(c)
		}
	}
	return Node{}
}

func (p *Page) bodyOf(doc dom.Ref) Node { return p.node(bodyRef(p.doc, doc)) }

// bodyRef is the body or frameset child of document doc's element, or 0.
func bodyRef(d *dom.Document, doc dom.Ref) dom.Ref {
	for c := d.FirstChild(doc); c != 0; c = d.Next(c) {
		if d.IsElement(c) {
			for b := d.FirstChild(c); b != 0; b = d.Next(b) {
				if d.IsHTML(b, dom.TagBody) || d.IsHTML(b, dom.TagFrameset) {
					return b
				}
			}
			break
		}
	}
	return 0
}

// focusPoint is where focus is: the focused element, or the document of
// the frame whose window has focus, or 0 for the page's document.
func (p *Page) focusPoint() dom.Ref {
	if f := p.Focused(); !f.IsZero() {
		return f.ref()
	}
	return p.focusFrame
}

// ActiveIn is the activeElement of document doc, the page's or a
// frame's: its element that has focus, or the iframe whose document has
// it, or else its body.
func (p *Page) ActiveIn(doc Node) Node {
	for x := p.focusPoint(); x != 0; {
		top := p.shadowTop(x)
		if top == doc.ref() {
			if x != top {
				return p.node(x)
			}
			break
		}
		f, ok := p.frameDocs[top]
		if !ok {
			break
		}
		x = f.el
	}
	return p.bodyOf(doc.ref())
}

// HasFocusIn reports whether document doc, the page's or a frame's, has
// focus: the window has it, and it is where focus is or holds the iframe
// whose document is.
func (p *Page) HasFocusIn(doc Node) bool {
	if p.doc.Blurred {
		return false
	}
	x := p.focusPoint()
	if x == 0 {
		return doc.ref() == p.doc.Root
	}
	for x != 0 {
		top := p.shadowTop(x)
		if top == doc.ref() {
			return true
		}
		f, ok := p.frameDocs[top]
		if !ok {
			return false
		}
		x = f.el
	}
	return false
}

// FocusWindow gives focus to the window of frame document doc, as its
// window.focus() does: an element focused elsewhere loses it, and the
// keys go to its body, whose content, editable, has the caret at its
// start unless the selection is in it.
func (p *Page) FocusWindow(doc Node) {
	if doc.p != p || !p.inFrame(doc.ref()) {
		return
	}
	if f := p.Focused(); !f.IsZero() && p.shadowTop(f.ref()) != doc.ref() {
		p.setFocus(Node{}, false)
	}
	if p.focusFrame == doc.ref() && !p.Focused().IsZero() {
		return
	}
	p.focusFrame = doc.ref()
	if b := p.bodyOf(doc.ref()); !b.IsZero() && p.onEdit != nil && p.Focused().IsZero() && b.EditingHost() == b {
		p.onEdit(b, "focus", "")
	}
}

// keyTarget is the element the keys go to: the focused element, or the
// body of the document whose window has focus.
func (p *Page) keyTarget() Node {
	if f := p.Focused(); !f.IsZero() {
		return f
	}
	if p.focusFrame != 0 {
		return p.bodyOf(p.focusFrame)
	}
	return p.Body()
}

// SetDesignMode turns design mode on or off in document doc, the page's
// or a frame's, as its designMode does: on, all of its content is
// editable, as if its body were an editing host.
func (p *Page) SetDesignMode(doc Node, on bool) {
	if doc.p != p {
		return
	}
	if !on {
		delete(p.designDocs, doc.ref())
		return
	}
	if p.designDocs == nil {
		p.designDocs = map[dom.Ref]bool{}
		p.doc.Designing = p.designing
	}
	p.designDocs[doc.ref()] = true
}

// DocStream is the parser document.open makes for the document of a
// frame's window, which parses into it what document.write writes until
// document.close. The page is not compacted while one is open.
type DocStream struct {
	p      *Page
	s      *html.Stream
	arena  *pagemem.Arena
	quirks bool
}

// OpenDocument empties doc, the document of a frame's window, and starts
// a parser that writes into it what Write gives it until Close, as
// document.open does. script is called with each script element it
// closes, where a browser runs it, and a write that writes into the input
// after it, for document.write.
func (p *Page) OpenDocument(doc Node, script func(s Node, write func(string))) (*DocStream, error) {
	for c := doc.FirstChild(); !c.IsZero(); c = doc.FirstChild() {
		if err := doc.RemoveChild(c); err != nil {
			return nil, err
		}
	}
	a := new(pagemem.Arena)
	a.Init(p.scratch.Memory())
	d := &DocStream{p: p, arena: a}
	p.busy++
	d.s = html.NewStream(p.doc, doc.ref(), a, html.Options{Scripting: true, Script: func(n dom.Ref, in *html.Input) {
		p.syncBase(true)
		script(p.node(n), func(s string) {
			p.ungenerate()
			in.Write([]byte(s))
		})
		p.ungenerate()
	}})
	return d, nil
}

// Write parses s after what was written before, as document.write does
// with no script of the parser running: the scripts it holds run before
// Write returns.
func (d *DocStream) Write(s string) {
	if d.s == nil {
		return
	}
	d.p.ungenerate()
	d.s.Write([]byte(s))
	d.p.syncBase(true)
}

// Close parses what is left of the input to its end, as document.close
// does.
func (d *DocStream) Close() {
	if d.s == nil {
		return
	}
	d.p.ungenerate()
	d.s.Close()
	d.p.syncBase(true)
	d.Abandon()
}

// Abandon stops the parser where it is, as document.open does to the one
// it replaces.
func (d *DocStream) Abandon() {
	if d.s == nil {
		return
	}
	d.quirks = d.s.Quirks()
	d.s = nil
	d.arena.Reset()
	d.p.busy--
}

// Open reports whether the parser still takes input.
func (d *DocStream) Open() bool { return d.s != nil }

// Quirks reports whether the document is in quirks mode, as the doctype
// written, or the lack of one, puts it.
func (d *DocStream) Quirks() bool {
	if d.s != nil {
		return d.s.Quirks()
	}
	return d.quirks
}
