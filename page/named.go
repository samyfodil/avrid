package page

// WindowNamed appends to out the elements named name, as the window's
// named properties find them (HTML "named access on the Window object"):
// in tree order, the elements that give the window name
// (dom.Document.WindowNames).
func (p *Page) WindowNamed(name string, out []Node) []Node {
	if name == "" {
		return out
	}
	p.ungenerate()
	d := p.doc
	if !d.HasWindowName(name) {
		return out
	}
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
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
	if name == "" {
		return out
	}
	p.ungenerate()
	d := p.doc
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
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
	p.ungenerate()
	d := p.doc
	seen := map[string]bool{}
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		id, nm := d.DocumentNames(n)
		for _, v := range [...][]byte{id, nm} {
			if len(v) > 0 && !seen[string(v)] {
				seen[string(v)] = true
				f(string(v), true)
			}
		}
	}
	d.WatchDocumentNames(func(name []byte, added bool) { f(string(name), added) })
}
