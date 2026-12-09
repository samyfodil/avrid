package page

import (
	"bytes"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// CollectionKind is what a Collection holds.
type CollectionKind uint8

const (
	// ChildNodes is a node's children, a NodeList.
	ChildNodes CollectionKind = iota
	// ChildElements is a node's element children.
	ChildElements
	// ByTagName is the elements inside a node of a qualified name, all of
	// them for "*": getElementsByTagName.
	ByTagName
	// ByClassName is the elements inside a node of all the classes of a
	// whitespace-separated list: getElementsByClassName.
	ByClassName
	// ByName is the HTML elements of the document of a name, a NodeList:
	// getElementsByName.
	ByName
	// Forms, Images, Links, Anchors, Embeds and Scripts are the document's
	// forms, images, a and area elements with an href, a elements with a
	// name, embeds and scripts.
	Forms
	Images
	Links
	Anchors
	Embeds
	Scripts
	// Areas is a map's areas.
	Areas
	// FieldsetElements is the listed elements inside a fieldset.
	FieldsetElements
	// DatalistOptions is the options inside a datalist.
	DatalistOptions
	// Rows is a table's rows, those of its thead first and of its tfoot
	// last, or a table section's.
	Rows
	// TBodies is a table's tbody children.
	TBodies
	// Cells is a row's td and th children.
	Cells
	// None holds nothing: document.applets.
	None
	// Static is a list of nodes that never changes, as querySelectorAll
	// gives.
	Static
	// ByTagNameNS is the elements inside a node of a namespace and local
	// name, either "*" for any, given as the namespace, a NUL and the local
	// name: getElementsByTagNameNS.
	ByTagNameNS
)

// A Collection is the nodes a live DOM collection or NodeList holds, as
// of the document's last version it read, or a static list of nodes.
type Collection struct {
	p       *Page
	root    Node
	kind    CollectionKind
	arg     string
	version uint64
	refs    []dom.Ref
	static  []Node
}

// NewCollection is the collection of kind of root, arg being the tag name,
// classes or name of ByTagName, ByClassName and ByName.
func (n Node) NewCollection(kind CollectionKind, arg string) *Collection {
	return &Collection{p: n.p, root: n, kind: kind, arg: arg, version: ^uint64(0)}
}

// NewStatic is the collection of nodes ns, which never changes.
func (p *Page) NewStatic(ns []Node) *Collection {
	return &Collection{p: p, kind: Static, static: ns}
}

func (c *Collection) update() {
	d := c.p.doc
	if c.kind == Static || c.version == d.Version() {
		return
	}
	c.version = d.Version()
	c.refs = c.refs[:0]
	if !c.root.node() {
		return
	}
	root := c.root.ref()
	add := func(r dom.Ref) { c.refs = append(c.refs, r) }
	children := func(of dom.Ref, f func(dom.Ref) bool) {
		for k := d.FirstChild(of); k != 0; k = d.Next(k) {
			if f(k) {
				add(k)
			}
		}
	}
	html := func(t dom.Tag) func(dom.Ref) bool { return func(r dom.Ref) bool { return d.IsHTML(r, t) } }
	switch c.kind {
	case ChildNodes:
		children(root, func(dom.Ref) bool { return true })
	case ChildElements:
		children(root, d.IsElement)
	case Rows:
		if !d.IsHTML(root, dom.TagTable) {
			children(root, html(dom.TagTr))
			break
		}
		for _, t := range [...]dom.Tag{dom.TagThead, dom.TagTbody, dom.TagTfoot} {
			for k := d.FirstChild(root); k != 0; k = d.Next(k) {
				switch {
				case d.IsHTML(k, t):
					children(k, html(dom.TagTr))
				case t == dom.TagTbody && d.IsHTML(k, dom.TagTr):
					add(k)
				}
			}
		}
	case TBodies:
		children(root, html(dom.TagTbody))
	case Cells:
		children(root, func(r dom.Ref) bool { return d.IsHTML(r, dom.TagTd) || d.IsHTML(r, dom.TagTh) })
	case None:
	default:
		match := c.matcher()
		for k := d.FirstChild(root); k != 0; k = nextIn(d, root, k) {
			if d.IsElement(k) && !css.IsPseudo(d, k) && match(k) {
				add(k)
			}
		}
	}
}

// matcher is the filter of the elements inside the root that c holds.
func (c *Collection) matcher() func(dom.Ref) bool {
	d := c.p.doc
	attr := func(r dom.Ref, name string) bool {
		_, ok := d.Attr(r, name)
		return ok
	}
	switch c.kind {
	case ByTagName:
		if c.arg == "*" {
			return func(dom.Ref) bool { return true }
		}
		lower := strings.ToLower(c.arg)
		return func(r dom.Ref) bool {
			if d.NS(r) == dom.NSHTML {
				return string(d.Name(r)) == lower
			}
			return string(d.Name(r)) == c.arg
		}
	case ByTagNameNS:
		ns, local, _ := strings.Cut(c.arg, "\x00")
		space, known := namespaces[ns]
		return func(r dom.Ref) bool {
			return (ns == "*" || known && d.NS(r) == space) && (local == "*" || string(d.Name(r)) == local)
		}
	case ByClassName:
		want := strings.Fields(strings.Trim(c.arg, " \t\n\f\r"))
		quirks := d.Mode == dom.Quirks
		return func(r dom.Ref) bool {
			if len(want) == 0 {
				return false
			}
			v, ok := d.Attr(r, "class")
			if !ok {
				return false
			}
			for _, w := range want {
				if !hasToken(v, w, quirks) {
					return false
				}
			}
			return true
		}
	case ByName:
		return func(r dom.Ref) bool {
			v, ok := d.Attr(r, "name")
			return ok && d.NS(r) == dom.NSHTML && string(v) == c.arg
		}
	case Forms:
		return func(r dom.Ref) bool { return d.IsHTML(r, dom.TagForm) }
	case Images:
		return func(r dom.Ref) bool { return d.IsHTML(r, dom.TagImg) }
	case Links:
		return func(r dom.Ref) bool {
			return (d.IsHTML(r, dom.TagA) || d.IsHTML(r, dom.TagArea)) && attr(r, "href")
		}
	case Anchors:
		return func(r dom.Ref) bool { return d.IsHTML(r, dom.TagA) && attr(r, "name") }
	case Embeds:
		return func(r dom.Ref) bool { return d.IsHTML(r, dom.TagEmbed) }
	case Scripts:
		return func(r dom.Ref) bool { return d.IsHTML(r, dom.TagScript) }
	case Areas:
		return func(r dom.Ref) bool { return d.IsHTML(r, dom.TagArea) }
	case FieldsetElements:
		return func(r dom.Ref) bool { return listed(d, r) }
	case DatalistOptions:
		return func(r dom.Ref) bool { return d.IsHTML(r, dom.TagOption) }
	}
	return func(dom.Ref) bool { return false }
}

// hasToken reports whether whitespace-separated list v holds token w,
// ASCII case-insensitively in quirks mode as class selectors match.
func hasToken(v []byte, w string, fold bool) bool {
	for len(v) > 0 {
		i := bytes.IndexAny(v, " \t\n\f\r")
		t := v
		if i >= 0 {
			t, v = v[:i], v[i+1:]
		} else {
			v = nil
		}
		if string(t) == w || fold && bytes.EqualFold(t, []byte(w)) {
			return true
		}
	}
	return false
}

// Len is the number of nodes c holds.
func (c *Collection) Len() int {
	if c.kind == Static {
		return len(c.static)
	}
	c.update()
	return len(c.refs)
}

// Item is c's node i.
func (c *Collection) Item(i int) (Node, bool) {
	if c.kind == Static {
		if i < 0 || i >= len(c.static) {
			return Node{}, false
		}
		return c.static[i], true
	}
	c.update()
	if i < 0 || i >= len(c.refs) {
		return Node{}, false
	}
	return c.p.node(c.refs[i]), true
}

// ref is the node i of c's c.Len().
func (c *Collection) ref(i int) dom.Ref {
	if c.kind == Static {
		return c.static[i].ref()
	}
	return c.refs[i]
}

// Named is the first element of c whose id is name, or whose name is if
// it is an HTML element, as an HTMLCollection's namedItem finds it.
func (c *Collection) Named(name string) (Node, bool) {
	if name == "" {
		return Node{}, false
	}
	d := c.p.doc
	for i := range c.Len() {
		r := c.ref(i)
		if !d.IsElement(r) {
			continue
		}
		if id, ok := d.Attr(r, "id"); ok && string(id) == name {
			return c.p.node(r), true
		}
		if v, ok := d.Attr(r, "name"); ok && d.NS(r) == dom.NSHTML && string(v) == name {
			return c.p.node(r), true
		}
	}
	return Node{}, false
}

// Names appends to out the names an HTMLCollection lists for c: each
// element's id and then, of an HTML element, its name, in tree order,
// each once.
func (c *Collection) Names(out []string) []string {
	d := c.p.doc
	start := len(out)
	add := func(v []byte) {
		if len(v) == 0 {
			return
		}
		for _, n := range out[start:] {
			if n == string(v) {
				return
			}
		}
		out = append(out, string(v))
	}
	for i := range c.Len() {
		r := c.ref(i)
		if !d.IsElement(r) {
			continue
		}
		id, _ := d.Attr(r, "id")
		add(id)
		if d.NS(r) == dom.NSHTML {
			name, _ := d.Attr(r, "name")
			add(name)
		}
	}
	return out
}
