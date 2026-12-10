package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/pagemem"
)

// NewFrameDocument makes the document of a frame's window that shows
// about:blank, empty until FillFrameDocument, apart from the page's, and
// the event target of its window, at which the events of its nodes end
// their path as the page's end at the page's window. Its nodes are
// connected, as the page's are, until CloseFrameDocument.
func (p *Page) NewFrameDocument() (doc, window Node) {
	doc = p.node(p.doc.NewDocument())
	window = p.node(p.doc.NewDocument())
	if p.frameDocs == nil {
		p.frameDocs = map[dom.Ref]dom.Ref{}
	}
	p.frameDocs[doc.ref()] = window.ref()
	return doc, window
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
	if doc.p == p {
		delete(p.frameDocs, doc.ref())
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

// forwardFrames follows the frames' documents and windows to where a
// compaction moved them, forgetting those it let go.
func (p *Page) forwardFrames(fwd func(dom.Ref) dom.Ref) {
	if len(p.frameDocs) == 0 {
		return
	}
	m := make(map[dom.Ref]dom.Ref, len(p.frameDocs))
	for d, w := range p.frameDocs {
		if d, w = fwd(d), fwd(w); d != 0 && w != 0 {
			m[d] = w
		}
	}
	p.frameDocs = m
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
}

// Close parses what is left of the input to its end, as document.close
// does.
func (d *DocStream) Close() {
	if d.s == nil {
		return
	}
	d.p.ungenerate()
	d.s.Close()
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
