package page

import "github.com/samyfodil/avrid/dom"

// WindowNamed appends to out the elements named name, as the window's
// named properties find them (HTML "named access on the Window object"):
// in tree order, the elements that give the window name
// (dom.Document.WindowNames).
func (p *Page) WindowNamed(name string, out []Node) []Node {
	if name == "" {
		return out
	}
	p.ungenerate()
	if !p.doc.HasWindowName(name) {
		return out
	}
	return p.windowNamed(p.doc.Root, name, out)
}

// FrameWindowNamed is WindowNamed for the window of doc, the document of
// a frame's window, which NewFrameDocument made.
func (p *Page) FrameWindowNamed(doc Node, name string, out []Node) []Node {
	if fd, ok := p.frameDocs[doc.ref()]; !ok || fd.windowNames[name] == 0 {
		return out
	}
	p.ungenerate()
	return p.windowNamed(doc.ref(), name, out)
}

func (p *Page) windowNamed(root dom.Ref, name string, out []Node) []Node {
	d := p.doc
	for n := d.FirstChild(root); n != 0; n = next(d, n) {
		if id, nm := d.WindowNames(n); string(id) == name || string(nm) == name {
			out = append(out, p.node(n))
		}
	}
	return out
}

// DocumentNamed appends to out the elements named name, as the document's
// named properties find them (HTML's "Document" named properties): in tree
// order, the elements that give the document name
// (dom.Document.DocumentNames).
func (p *Page) DocumentNamed(name string, out []Node) []Node {
	return p.documentNamed(p.doc.Root, name, out)
}

// FrameDocumentNamed is DocumentNamed for doc, the document of a frame's
// window, which NewFrameDocument made.
func (p *Page) FrameDocumentNamed(doc Node, name string, out []Node) []Node {
	return p.documentNamed(doc.ref(), name, out)
}

func (p *Page) documentNamed(root dom.Ref, name string, out []Node) []Node {
	if name == "" {
		return out
	}
	p.ungenerate()
	d := p.doc
	for n := d.FirstChild(root); n != 0; n = next(d, n) {
		if id, nm := d.DocumentNames(n); string(id) == name || string(nm) == name {
			out = append(out, p.node(n))
		}
	}
	return out
}

// WatchDocumentNames calls f with the names the document's elements give
// it, in tree order, each once, an element's id before its name, added
// true; then has f called with each name they come to give it, and each
// they no longer give, as they change.
func (p *Page) WatchDocumentNames(f func(name string, added bool)) {
	p.namesNow(p.doc.Root, f)
	p.doc.WatchDocumentNames(func(name []byte, added bool) { f(string(name), added) })
}

// WatchFrameDocumentNames is WatchDocumentNames for doc, the document of a
// frame's window, which NewFrameDocument made, until CloseFrameDocument.
func (p *Page) WatchFrameDocumentNames(doc Node, f func(name string, added bool)) {
	fd, ok := p.frameDocs[doc.ref()]
	if !ok {
		return
	}
	p.namesNow(doc.ref(), f)
	fd.watch = f
	p.frameDocs[doc.ref()] = fd
}

// namesNow calls f with the names the elements of root's tree give it, in
// tree order, each once, an element's id before its name, added true.
func (p *Page) namesNow(root dom.Ref, f func(name string, added bool)) {
	p.ungenerate()
	d := p.doc
	seen := map[string]bool{}
	for n := d.FirstChild(root); n != 0; n = next(d, n) {
		id, nm := d.DocumentNames(n)
		for _, v := range [...][]byte{id, nm} {
			if len(v) > 0 && !seen[string(v)] {
				seen[string(v)] = true
				f(string(v), true)
			}
		}
	}
}
