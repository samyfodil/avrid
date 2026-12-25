package page

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
)

// Node is a node of a page's document, or the page's window as an event
// target. The zero Node is none. Nodes are comparable: two are the same
// node when equal. A node the document no longer holds stays valid, out of
// the tree, while a Node of it is held.
type Node struct {
	p *Page
	h *handle
}

// NodeType is a node's type, numbered as the DOM's nodeType.
type NodeType int

const (
	ElementNode  NodeType = 1
	TextNode     NodeType = 3
	PINode       NodeType = 7
	CommentNode  NodeType = 8
	DocumentNode NodeType = 9
	DoctypeNode  NodeType = 10
	FragmentNode NodeType = 11
	// WindowNode is the window, which only takes event listeners.
	WindowNode NodeType = -1
)

// The DOM's errors, by their names.
var (
	ErrHierarchy    = errors.New("HierarchyRequestError: the node cannot be inserted there")
	ErrNotFound     = errors.New("NotFoundError: the node is not a child of this node")
	ErrSyntax       = errors.New("SyntaxError: not a valid selector")
	ErrInvalidChar  = errors.New("InvalidCharacterError: not a valid name")
	ErrNotSupported = errors.New("NotSupportedError: not supported for this node")
	ErrShadowHost   = errors.New("NotSupportedError: Shadow root cannot be created on a host which already hosts a shadow tree.")
	// ErrMovedOnBlur is removing a focused node that a blur listener moved.
	ErrMovedOnBlur = errors.New("NotFoundError: Failed to execute 'removeChild' on 'Node': The node to be removed is no longer a child of this node. Perhaps it was moved in a 'blur' event handler?")
)

const windowRef = ^dom.Ref(0)

// Document is the page's document node.
func (p *Page) Document() Node { return p.node(p.doc.Root) }

// TreeVersion is a number that changes whenever the tree of any of the
// page's documents does, or a name, attribute or text in one.
func (p *Page) TreeVersion() uint64 { return p.doc.Version() }

// Edits counts the changes scripts made to the document (dom.Edits).
func (p *Page) Edits() uint64 { return p.doc.Edits() }

// QuietEdits stops on, and resumes on false, counting the changes made to
// the document as edits, for those CSSOM makes to style attributes.
func (p *Page) QuietEdits(on bool) { p.doc.Quiet(on) }

// Window is the page's window, as an event target.
func (p *Page) Window() Node { return p.node(windowRef) }

// DocumentElement is the root element, or the zero Node.
func (p *Page) DocumentElement() Node {
	for c := p.Document().FirstChild(); !c.IsZero(); c = c.NextSibling() {
		if c.Type() == ElementNode {
			return c
		}
	}
	return Node{}
}

// Body is the document's body element, or the zero Node.
func (p *Page) Body() Node { return p.rootChild(dom.TagBody) }

// Head is the document's head element, or the zero Node.
func (p *Page) Head() Node { return p.rootChild(dom.TagHead) }

func (p *Page) rootChild(t dom.Tag) Node {
	for c := p.DocumentElement().FirstChild(); !c.IsZero(); c = c.NextSibling() {
		if p.doc.IsHTML(c.ref(), t) {
			return c
		}
	}
	return Node{}
}

// ElementByID is the first element in tree order with id, or the zero
// Node.
func (p *Page) ElementByID(id string) Node {
	p.ungenerate()
	d := p.doc
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.IsElement(n) {
			if v, ok := d.Attr(n, "id"); ok && string(v) == id {
				return p.node(n)
			}
		}
	}
	return Node{}
}

// CreateElement makes an HTML element named name, out of the tree.
func (p *Page) CreateElement(name string) (Node, error) {
	return p.CreateElementNS("http://www.w3.org/1999/xhtml", name)
}

// The namespaces an element can be made in.
var namespaces = map[string]dom.Namespace{
	"":                                   dom.NSNone,
	"http://www.w3.org/1999/xhtml":       dom.NSHTML,
	"http://www.w3.org/2000/svg":         dom.NSSVG,
	"http://www.w3.org/1998/Math/MathML": dom.NSMathML,
}

// namespaceURLs are the URLs of namespaces, by Namespace.
var namespaceURLs = func() []string {
	var urls []string
	for k, v := range namespaces {
		for int(v) >= len(urls) {
			urls = append(urls, "")
		}
		urls[v] = k
	}
	return urls
}()

// CreateElementNS makes an element named name in namespace ns, out of the
// tree. An HTML name is taken in lower case.
func (p *Page) CreateElementNS(ns, name string) (Node, error) {
	if !validName(name) {
		return Node{}, ErrInvalidChar
	}
	space, ok := namespaces[ns]
	if !ok {
		return Node{}, ErrNotSupported
	}
	if space == dom.NSHTML {
		name = strings.ToLower(name)
	}
	b := []byte(name)
	return p.node(p.doc.NewElement(space, dom.LookupTag(b), b)), nil
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == ':' || r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= 0xc0:
		case i > 0 && (r == '-' || r == '.' || r >= '0' && r <= '9' || r == 0xb7):
		default:
			return false
		}
	}
	return true
}

// CreateTextNode makes a text node holding s, out of the tree.
func (p *Page) CreateTextNode(s string) Node { return p.node(p.doc.NewText([]byte(s))) }

// CreateComment makes a comment holding s, out of the tree.
func (p *Page) CreateComment(s string) Node { return p.node(p.doc.NewComment([]byte(s))) }

// CreatePI makes a processing instruction of target holding data.
func (p *Page) CreatePI(target, data string) Node {
	return p.node(p.doc.NewPI([]byte(target), []byte(data)))
}

// CreateFragment makes an empty document fragment.
func (p *Page) CreateFragment() Node { return p.node(p.doc.NewFragment()) }

// CreateDocument makes a document apart from the page's, holding the tree
// HTML src parses into, scripting disabled, as DOMParser and
// createHTMLDocument make one: nothing renders it and its scripts do not
// run. With shadows its declarative shadow roots are attached, as
// parseHTMLUnsafe has them.
func (p *Page) CreateDocument(src string, shadows bool) Node {
	n := p.doc.NewDocument()
	html.ParseInto(p.doc, n, []byte(src), &p.scratch, html.Options{})
	p.scratch.Reset()
	if shadows {
		p.doc.AttachShadowsIn(n)
	}
	return p.node(n)
}

// Page is the page n belongs to.
func (n Node) Page() *Page { return n.p }

func (n Node) IsZero() bool { return n.p == nil || n.ref() == 0 }

// node reports whether n is a node of a document, not the zero Node or
// the window, and readies the tree to be read.
func (n Node) node() bool {
	if n.p == nil || n.ref() == 0 || n.ref() == windowRef {
		return false
	}
	n.p.ungenerate()
	return true
}

func (n Node) wrap(r dom.Ref) Node {
	if r == 0 {
		return Node{}
	}
	return n.p.node(r)
}

func (n Node) Type() NodeType {
	if n.ref() == windowRef && n.p != nil {
		return WindowNode
	}
	if !n.node() {
		return 0
	}
	switch n.p.doc.Kind(n.ref()) {
	case dom.KindElement:
		return ElementNode
	case dom.KindText:
		return TextNode
	case dom.KindComment:
		return CommentNode
	case dom.KindPI:
		return PINode
	case dom.KindDocument:
		return DocumentNode
	case dom.KindDoctype:
		return DoctypeNode
	case dom.KindFragment:
		return FragmentNode
	}
	return 0
}

// LocalName is an element's name, as it was made.
func (n Node) LocalName() string {
	if n.Type() != ElementNode {
		return ""
	}
	return n.p.name(n.p.doc.Name(n.ref()))
}

// name is element name b as a string, the same string for each element
// of a name.
func (p *Page) name(b []byte) string {
	if s, ok := p.names[string(b)]; ok {
		return s
	}
	s := string(b)
	if len(p.names) < maxNames {
		if p.names == nil {
			p.names = map[string]string{}
		}
		p.names[s] = s
	}
	return s
}

// maxNames is how many element names a page keeps, as many as a page
// made by people uses, short of one that makes names for each element.
const maxNames = 4096

// HasToken reports whether attribute attr of an element, as a set of
// tokens split at ASCII white space, has token, as DOMTokenList's
// contains finds it.
func (n Node) HasToken(attr, token string) bool {
	if token == "" {
		return false
	}
	i := n.attr(attr)
	if i < 0 {
		return false
	}
	v := n.p.doc.AttrValue(&n.p.doc.Attrs(n.ref())[i])
	for len(v) > 0 {
		j := 0
		for j < len(v) && !asciiSpace(rune(v[j])) {
			j++
		}
		if string(v[:j]) == token {
			return true
		}
		for j < len(v) && asciiSpace(rune(v[j])) {
			j++
		}
		v = v[j:]
	}
	return false
}

// NodeName is the DOM's nodeName: an HTML element's name in upper case.
// DoctypeIDs are the public and system identifiers of n, a doctype, ""
// for one it has not or a node that is no doctype.
func (n Node) DoctypeIDs() (public, system string) {
	if n.Type() != DoctypeNode {
		return "", ""
	}
	pub, sys := n.p.doc.DoctypeIDs(n.ref())
	return string(pub), string(sys)
}

func (n Node) NodeName() string {
	switch n.Type() {
	case ElementNode:
		if n.p.doc.NS(n.ref()) == dom.NSHTML {
			return strings.ToUpper(n.LocalName())
		}
		return n.LocalName()
	case TextNode:
		return "#text"
	case CommentNode:
		return "#comment"
	case DocumentNode:
		return "#document"
	case FragmentNode:
		return "#document-fragment"
	case DoctypeNode:
		return string(n.p.doc.Data(n.ref()))
	case PINode:
		return string(n.p.doc.PITarget(n.ref()))
	}
	return ""
}

// Namespace is an element's namespace URI.
func (n Node) Namespace() string {
	if n.Type() != ElementNode {
		return ""
	}
	if sp := n.p.doc.NS(n.ref()); int(sp) < len(namespaceURLs) {
		return namespaceURLs[sp]
	}
	return ""
}

func (n Node) Parent() Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.doc.Parent(n.ref()))
}

// Root is the root of the tree n is in, n if it has no parent, not
// leaving a shadow tree: the DOM's getRootNode.
func (n Node) Root() Node {
	if !n.node() {
		return Node{}
	}
	d, r := n.p.doc, n.ref()
	for p := d.Parent(r); p != 0; p = d.Parent(r) {
		r = p
	}
	return n.wrap(r)
}

// TreeRoot is the root of n's tree, or, from a shadow tree, of its host's,
// the shadow-including root: a document, or a node out of one, a
// template's contents among them.
func (n Node) TreeRoot() Node {
	if !n.node() {
		return Node{}
	}
	d, r := n.p.doc, n.ref()
	for {
		for p := d.Parent(r); p != 0; p = d.Parent(r) {
			r = p
		}
		h := d.ShadowHost(r)
		if h == 0 {
			return n.wrap(r)
		}
		r = h
	}
}

// TemplateOf is the template element whose contents n is, the zero Node
// if it is none's.
func (n Node) TemplateOf() Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.doc.TemplateOf(n.ref()))
}

func (n Node) FirstChild() Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.doc.FirstChild(n.ref()))
}

func (n Node) LastChild() Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.doc.LastChild(n.ref()))
}

func (n Node) NextSibling() Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.doc.Next(n.ref()))
}

func (n Node) PreviousSibling() Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.doc.Prev(n.ref()))
}

// ChildNodes are n's children, in order.
func (n Node) ChildNodes() []Node {
	if !n.node() {
		return nil
	}
	d := n.p.doc
	k := 0
	for r := d.FirstChild(n.ref()); r != 0; r = d.Next(r) {
		k++
	}
	if k == 0 {
		return nil
	}
	out := make([]Node, 0, k)
	for r := d.FirstChild(n.ref()); r != 0; r = d.Next(r) {
		out = append(out, n.wrap(r))
	}
	return out
}

// Children are n's element children, in order.
func (n Node) Children() []Node {
	if !n.node() {
		return nil
	}
	d := n.p.doc
	k := 0
	for r := d.FirstChild(n.ref()); r != 0; r = d.Next(r) {
		if d.IsElement(r) {
			k++
		}
	}
	if k == 0 {
		return nil
	}
	out := make([]Node, 0, k)
	for r := d.FirstChild(n.ref()); r != 0; r = d.Next(r) {
		if d.IsElement(r) {
			out = append(out, n.wrap(r))
		}
	}
	return out
}

// Contains reports whether o is n or inside it.
func (n Node) Contains(o Node) bool {
	return n.node() && o.p == n.p && n.p.within(o.ref(), n.ref())
}

// IsConnected reports whether n is in its page's document or that of a
// frame's window NewFrameDocument made, or in a shadow tree whose host is.
func (n Node) IsConnected() bool { return n.node() && n.p.connectedAnywhere(n.ref()) }

// Connected reports whether n is connected as the DOM's isConnected has
// it: the root of its tree, across shadow roots, is a document, one no
// window shows, as createHTMLDocument makes, as well. IsConnected is
// whether a window's document holds it.
func (n Node) Connected() bool {
	return n.node() && (n.p.connected(n.ref()) || n.p.doc.Kind(n.p.shadowTop(n.ref())) == dom.KindDocument)
}

// inPage reports whether n is in its page's document, or in a shadow tree
// whose host is: one the page styles, lays out and lets the user reach.
func (n Node) inPage() bool { return n.node() && n.p.connected(n.ref()) }

// ShadowInit is what a shadow root is attached with.
type ShadowInit = dom.ShadowInit

const (
	ShadowClosed         = dom.ShadowClosed
	ShadowDelegatesFocus = dom.ShadowDelegatesFocus
	ShadowSerializable   = dom.ShadowSerializable
	ShadowClonable       = dom.ShadowClonable
)

// AttachShadow gives element n a shadow root attached with init, which it
// returns, as attachShadow does: an element of a kind that cannot host one,
// or that has one, fails with ErrNotSupported.
func (n Node) AttachShadow(init ShadowInit) (Node, error) {
	if !n.node() {
		return Node{}, ErrNotSupported
	}
	d := n.p.doc
	if r := n.ref(); d.Kind(r) != dom.KindElement || !d.CanHost(r) {
		return Node{}, ErrNotSupported
	}
	if root, _ := d.ShadowRoot(n.ref()); root != 0 {
		return Node{}, ErrShadowHost
	}
	root := d.AttachShadow(n.ref(), init)
	n.p.changed()
	return n.wrap(root), nil
}

// ShadowInit is what element n's shadow root was attached with.
func (n Node) ShadowInit() ShadowInit {
	if !n.node() {
		return 0
	}
	return n.p.doc.ShadowInitOf(n.ref())
}

// ShadowRoot is element n's shadow root, the zero Node for none, and
// whether it is closed.
func (n Node) ShadowRoot() (Node, bool) {
	if !n.node() {
		return Node{}, false
	}
	r, closed := n.p.doc.ShadowRoot(n.ref())
	return n.wrap(r), closed
}

// Host is the host of n if n is a shadow root, else the zero Node.
func (n Node) Host() Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.doc.ShadowHost(n.ref()))
}

// Define marks element n, a custom element, as defined, for :defined.
func (n Node) Define() {
	if n.node() && n.p.doc.Kind(n.ref()) == dom.KindElement {
		n.p.doc.Define(n.ref())
		if n.p.connected(n.ref()) {
			n.p.changed()
		}
	}
}

// CustomElements is the custom elements of n's tree and the shadow trees
// in it, n among them, in shadow-including tree order: the HTML elements
// whose name is a valid custom element name, and those with an is
// value.
func (n Node) CustomElements() []Node {
	if !n.node() {
		return nil
	}
	d := n.p.doc
	var out []Node
	var walk func(r dom.Ref)
	walk = func(r dom.Ref) {
		if d.Kind(r) == dom.KindElement {
			if _, is := d.IsValue(r); is || d.CustomName(r) {
				out = append(out, n.p.node(r))
			}
			if s, _ := d.ShadowRoot(r); s != 0 {
				walk(s)
			}
		}
		for c := d.FirstChild(r); c != 0; c = d.Next(c) {
			walk(c)
		}
	}
	walk(n.ref())
	return out
}

// AssignedSlot is the slot of its parent's shadow tree n is assigned to,
// the zero Node for none.
func (n Node) AssignedSlot() Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.doc.AssignedSlot(n.ref()))
}

// container reports whether n can hold children.
func (n Node) container() bool {
	switch n.Type() {
	case ElementNode, DocumentNode, FragmentNode:
		return true
	}
	return false
}

// AppendChild moves c, or a fragment's children, to the end of n's.
func (n Node) AppendChild(c Node) error { return n.InsertBefore(c, Node{}) }

// InsertBefore moves c, or a fragment's children, into n before child
// ref, or at the end if ref is the zero Node.
func (n Node) InsertBefore(c, ref Node) error {
	if !n.container() || !c.node() || c.p != n.p || c.Contains(n) {
		return ErrHierarchy
	}
	switch c.Type() {
	case DocumentNode, WindowNode:
		return ErrHierarchy
	}
	d := n.p.doc
	if !ref.IsZero() && (ref.p != n.p || d.Parent(ref.ref()) != n.ref()) {
		return ErrNotFound
	}
	if c == ref {
		return nil
	}
	if c.Type() == FragmentNode {
		first, last := d.FirstChild(c.ref()), dom.Ref(0)
		for k := first; k != 0; k = d.FirstChild(c.ref()) {
			d.Remove(k)
			d.InsertBefore(n.ref(), k, ref.ref())
			n.p.detailsInserted(k)
			last = k
		}
		n.p.inserted(first, last)
	} else {
		if d.Parent(c.ref()) != 0 {
			// Blur handlers, and the unload handlers of the frames it
			// holds, may move what is being inserted.
			stale := func() bool { return !ref.IsZero() && d.Parent(ref.ref()) != n.ref() || c.Contains(n) }
			n.p.dropFocus(c.ref())
			if stale() {
				return ErrNotFound
			}
			n.p.leaving(c.ref())
			if stale() {
				return ErrNotFound
			}
		}
		d.Remove(c.ref())
		d.InsertBefore(n.ref(), c.ref(), ref.ref())
		n.p.detailsInserted(c.ref())
		n.p.inserted(c.ref(), c.ref())
	}
	n.p.sheetText(n.ref())
	n.p.mutated()
	return nil
}

// RemoveChild takes child c out of n.
func (n Node) RemoveChild(c Node) error {
	if !n.node() || c.Parent() != n {
		return ErrNotFound
	}
	n.p.dropFocus(c.ref())
	if c.Parent() != n {
		return ErrMovedOnBlur
	}
	n.p.leaving(c.ref())
	if c.Parent() != n {
		return ErrNotFound
	}
	n.p.doc.Remove(c.ref())
	n.p.sheetText(n.ref())
	n.p.mutated()
	return nil
}

// ReplaceChild puts c in place of child old.
func (n Node) ReplaceChild(c, old Node) error {
	if old.Parent() != n {
		return ErrNotFound
	}
	if c == old {
		return nil
	}
	ref := old.NextSibling()
	if ref == c {
		ref = c.NextSibling()
	}
	if err := n.RemoveChild(old); err != nil {
		return err
	}
	return n.InsertBefore(c, ref)
}

// Remove takes n out of its parent, if it has one.
func (n Node) Remove() {
	if p := n.Parent(); !p.IsZero() {
		p.RemoveChild(n)
	}
}

// Attribute is an element's attribute: Name is its qualified name, NS
// its namespace URL, empty for none.
type Attribute struct{ Name, Value, NS, Prefix, Local string }

// Attrs are an element's attributes, in order.
func (n Node) Attrs() []Attribute {
	if n.Type() != ElementNode {
		return nil
	}
	d := n.p.doc
	as := d.Attrs(n.ref())
	out := make([]Attribute, len(as))
	for i := range as {
		a := &as[i]
		out[i] = Attribute{string(d.AttrQName(nil, a)), string(d.AttrValue(a)), string(d.AttrURL(a)), string(d.AttrPrefix(a)), string(d.AttrName(a))}
	}
	return out
}

// attr is the index of n's attribute name, or -1: one without a prefix
// whose local name is name, lower-cased on an HTML element, or one with a
// prefix whose qualified name is name as it is, as Chrome finds them.
func (n Node) attr(name string) int {
	if n.Type() != ElementNode {
		return -1
	}
	d := n.p.doc
	lower := name
	if d.NS(n.ref()) == dom.NSHTML {
		lower = strings.ToLower(name)
	}
	as := d.Attrs(n.ref())
	var q []byte
	for i := range as {
		a := &as[i]
		if p := d.AttrPrefix(a); len(p) == 0 {
			if string(d.AttrName(a)) == lower {
				return i
			}
		} else if len(name) == len(p)+1+int(a.NameLen) {
			if q = d.AttrQName(q[:0], a); string(q) == name {
				return i
			}
		}
	}
	return -1
}

// attrNS is the index of n's attribute named local in the namespace at
// url, or -1.
func (n Node) attrNS(url, local string) int {
	if n.Type() != ElementNode {
		return -1
	}
	d := n.p.doc
	ns := dom.NamespaceOf(url)
	as := d.Attrs(n.ref())
	for i := range as {
		a := &as[i]
		if a.NS == ns && string(d.AttrName(a)) == local && (ns != dom.NSOther || string(d.AttrURL(a)) == url) {
			return i
		}
	}
	return -1
}

// AttrNamed is the attribute of n that Attr(name) reads.
func (n Node) AttrNamed(name string) (Attribute, bool) {
	i := n.attr(name)
	if i < 0 {
		return Attribute{}, false
	}
	return n.Attrs()[i], true
}

// AttrNS is the value of n's attribute named local in the namespace at
// url, empty for none, if it has it.
func (n Node) AttrNS(url, local string) (string, bool) {
	i := n.attrNS(url, local)
	if i < 0 {
		return "", false
	}
	return string(n.p.doc.AttrValue(&n.p.doc.Attrs(n.ref())[i])), true
}

// Attr is the value of an element's attribute name, if it has it.
func (n Node) Attr(name string) (string, bool) {
	i := n.attr(name)
	if i < 0 {
		return "", false
	}
	a := &n.p.doc.Attrs(n.ref())[i]
	return string(n.p.doc.AttrValue(a)), true
}

func (n Node) HasAttr(name string) bool { return n.attr(name) >= 0 }

// SetAttr sets an element's attribute name to value.
func (n Node) SetAttr(name, value string) error {
	if n.Type() != ElementNode {
		return ErrNotSupported
	}
	if !validName(name) {
		return ErrInvalidChar
	}
	i := n.attr(name)
	if i < 0 && n.p.doc.NS(n.ref()) == dom.NSHTML {
		name = strings.ToLower(name)
	}
	return n.setAttr(i, dom.NSNone, 0, name, value)
}

// SetAttrNS sets n's attribute named local in the namespace at url, empty
// for none, to value, adding it with prefix if n lacks it. The caller has
// checked the names.
func (n Node) SetAttrNS(url, prefix, local, value string) error {
	if n.Type() != ElementNode {
		return ErrNotSupported
	}
	ns := dom.NamespaceOf(url)
	i := n.attrNS(url, local)
	var ext uint32
	if i < 0 {
		ext = n.p.doc.AttrExt(ns, []byte(url), []byte(prefix), []byte(local))
	}
	return n.setAttr(i, ns, ext, local, value)
}

// setAttr sets n's attribute i to value, or adds one if i is -1.
func (n Node) setAttr(i int, ns dom.Namespace, ext uint32, name, value string) error {
	d := n.p.doc
	if i >= 0 {
		a := &d.Attrs(n.ref())[i]
		ns, name = a.NS, string(d.AttrName(a))
	}
	if ns != dom.NSNone {
		if i >= 0 {
			if string(d.AttrValue(&d.Attrs(n.ref())[i])) != value {
				d.SetAttrValue(n.ref(), i, []byte(value))
			} else {
				d.Edited(n.ref())
			}
		} else {
			d.AddAttrExt(n.ref(), ns, ext, []byte(name), []byte(value))
		}
		n.p.attrChanged(n.ref(), "")
		return nil
	}
	lower := strings.ToLower(name)
	old := ""
	if lower == "popover" {
		old = n.p.popoverType(n.ref())
	}
	if i >= 0 {
		if string(d.AttrValue(&d.Attrs(n.ref())[i])) == value {
			d.Edited(n.ref())
			n.p.reload(n.ref(), lower, false)
			return nil
		}
		d.SetAttrValue(n.ref(), i, []byte(value))
	} else {
		d.AddAttrExt(n.ref(), dom.NSNone, ext, []byte(name), []byte(value))
		if name == "open" && d.IsHTML(n.ref(), dom.TagDetails) {
			n.p.attrChanged(n.ref(), name)
			n.p.detailsOpened(n.ref(), true)
			return nil
		}
	}
	n.p.reload(n.ref(), lower, true)
	n.p.attrChanged(n.ref(), name)
	n.p.layerAttr(n.ref(), lower, old)
	if lower == "disabled" {
		if f := n.p.Focused(); !f.IsZero() && css.Disabled(d, f.ref()) {
			n.p.setFocus(Node{}, false)
		}
	}
	if name == "name" && d.IsHTML(n.ref(), dom.TagDetails) && n.HasAttr("open") && n.p.openInGroup(n.ref()) != 0 {
		n.RemoveAttr("open")
	}
	return nil
}

// RemoveAttr removes an element's attribute name, if it has it.
func (n Node) RemoveAttr(name string) { n.removeAttr(n.attr(name)) }

// RemoveAttrNS removes n's attribute named local in the namespace at url,
// if it has it.
func (n Node) RemoveAttrNS(url, local string) { n.removeAttr(n.attrNS(url, local)) }

func (n Node) removeAttr(i int) {
	if i < 0 {
		return
	}
	d := n.p.doc
	a := d.Attrs(n.ref())[i]
	if a.NS != dom.NSNone {
		d.RemoveAttr(n.ref(), i)
		n.p.attrChanged(n.ref(), "")
		return
	}
	name := string(d.AttrName(&a))
	old := n.p.popoverType(n.ref())
	d.RemoveAttr(n.ref(), i)
	n.p.reload(n.ref(), strings.ToLower(name), true)
	n.p.attrChanged(n.ref(), name)
	if name == "open" && d.IsHTML(n.ref(), dom.TagDetails) {
		n.p.detailsOpened(n.ref(), false)
	}
	n.p.layerAttr(n.ref(), strings.ToLower(name), old)
}

// ToggleAttr removes attribute name if n has it, else adds it empty, and
// reports whether n has it now.
func (n Node) ToggleAttr(name string) bool {
	if n.HasAttr(name) {
		n.RemoveAttr(name)
		return false
	}
	n.SetAttr(name, "")
	return n.HasAttr(name)
}

// ID is an element's id attribute.
func (n Node) ID() string {
	v, _ := n.Attr("id")
	return v
}

// Classes are the class names of an element's class attribute.
func (n Node) Classes() []string {
	v, _ := n.Attr("class")
	return strings.Fields(v)
}

// HasClass reports whether an element has class c.
func (n Node) HasClass(c string) bool {
	for _, k := range n.Classes() {
		if k == c {
			return true
		}
	}
	return false
}

// SetClass adds class c to an element, or with on false, removes it.
func (n Node) SetClass(c string, on bool) {
	cs := n.Classes()
	out := cs[:0]
	for _, k := range cs {
		if k != c {
			out = append(out, k)
		}
	}
	if on {
		out = append(out, c)
	}
	if on != n.HasClass(c) {
		n.SetAttr("class", strings.Join(out, " "))
	}
}

// Text is the DOM's textContent: the text of n's descendant text nodes,
// or a character node's data.
func (n Node) Text() string {
	switch n.Type() {
	case TextNode, CommentNode, PINode:
		return string(n.p.doc.Data(n.ref()))
	case ElementNode, FragmentNode:
		var b []byte
		d := n.p.doc
		for k := d.FirstChild(n.ref()); k != 0; k = nextIn(d, n.ref(), k) {
			if d.Kind(k) == dom.KindText {
				b = append(b, d.Data(k)...)
			}
		}
		return string(b)
	}
	return ""
}

// nextIn is the node after k in tree order within root, or 0.
func nextIn(d *dom.Document, root, k dom.Ref) dom.Ref {
	if c := d.FirstChild(k); c != 0 {
		return c
	}
	for ; k != root && k != 0; k = d.Parent(k) {
		if s := d.Next(k); s != 0 {
			return s
		}
	}
	return 0
}

// SetText sets the DOM's textContent: a character node's data, or an
// element's children to one text node holding s.
func (n Node) SetText(s string) {
	switch n.Type() {
	case TextNode, CommentNode, PINode:
		n.p.doc.SetData(n.ref(), []byte(s))
		n.p.sheetText(n.p.doc.Parent(n.ref()))
		n.p.mutated()
	case ElementNode, FragmentNode:
		n.removeChildren()
		if s != "" {
			n.p.doc.Append(n.ref(), n.p.doc.NewText([]byte(s)))
		}
		n.p.sheetText(n.ref())
		n.p.mutated()
	}
}

func (n Node) removeChildren() {
	d := n.p.doc
	for k := d.FirstChild(n.ref()); k != 0; k = d.FirstChild(n.ref()) {
		n.p.dropFocus(k)
		if d.Parent(k) != n.ref() {
			continue
		}
		n.p.leaving(k)
		if d.Parent(k) != n.ref() {
			continue
		}
		d.Remove(k)
	}
}

// Clone copies n, and with deep its descendants, out of the tree.
func (n Node) Clone(deep bool) Node {
	if !n.node() {
		return Node{}
	}
	return n.wrap(n.p.clone(n.ref(), deep))
}

func (p *Page) clone(r dom.Ref, deep bool) dom.Ref {
	d := p.doc
	var c dom.Ref
	switch d.Kind(r) {
	case dom.KindElement:
		c = d.Clone(r)
		if root, _ := d.ShadowRoot(r); root != 0 {
			if init := d.ShadowInitOf(r); init&dom.ShadowClonable != 0 && d.CanHost(c) {
				cr := d.AttachShadow(c, init)
				for k := d.FirstChild(root); k != 0; k = d.Next(k) {
					d.Append(cr, p.clone(k, true))
				}
			}
		}
	case dom.KindText:
		c = d.NewText(d.Data(r))
	case dom.KindComment:
		c = d.NewComment(d.Data(r))
	case dom.KindPI:
		c = d.NewPI(d.PITarget(r), d.Data(r))
	case dom.KindFragment, dom.KindDocument:
		c = d.NewFragment()
	case dom.KindDoctype:
		pub, sys := d.DoctypeIDs(r)
		return d.NewDoctype(d.Data(r), pub, sys)
	}
	if deep {
		for k := d.FirstChild(r); k != 0; k = d.Next(k) {
			d.Append(c, p.clone(k, true))
		}
	}
	return c
}

// SetInnerHTML replaces n's children with the nodes HTML fragment src
// parses into, in n's context.
func (n Node) SetInnerHTML(src string) error { return n.setHTML(src, false) }

// SetHTMLUnsafe is SetInnerHTML with the declarative shadow roots of src
// attached.
func (n Node) SetHTMLUnsafe(src string) error { return n.setHTML(src, true) }

func (n Node) setHTML(src string, shadows bool) error {
	if !n.container() {
		return ErrNotSupported
	}
	p := n.p
	ctx := n.ref()
	if n.Type() != ElementNode {
		ctx = p.Body().ref()
		if ctx == 0 {
			return ErrNotSupported
		}
	}
	f := html.ParseFragment(p.doc, ctx, []byte(src), &p.scratch, html.Options{Scripting: p.opt.Scripting})
	p.scratch.Reset()
	if shadows {
		p.doc.AttachShadowsIn(f)
	}
	if c := n.Content(); !c.IsZero() {
		// A template's are its contents'.
		n = c
	}
	n.removeChildren()
	p.doc.MoveChildren(f, n.ref())
	p.inserted(p.doc.FirstChild(n.ref()), p.doc.LastChild(n.ref()))
	p.mutated()
	return nil
}

// InnerHTML serializes n's children as HTML.
func (n Node) InnerHTML() string {
	if !n.container() {
		return ""
	}
	if c := n.Content(); !c.IsZero() {
		n = c
	}
	var b strings.Builder
	d := n.p.doc
	for k := d.FirstChild(n.ref()); k != 0; k = d.Next(k) {
		serialize(&b, d, k, nil)
	}
	return b.String()
}

// GetHTML serializes n's children as HTML, as getHTML does: the shadow
// roots of n and of the elements in it that are serializable, with
// serializable, and those of roots, inside their hosts as declarative
// ones.
func (n Node) GetHTML(serializable bool, roots []Node) string {
	if !n.container() {
		return ""
	}
	sh := &shadowsOut{all: serializable}
	for _, r := range roots {
		if r.p == n.p {
			sh.roots = append(sh.roots, r.ref())
		}
	}
	d := n.p.doc
	var b strings.Builder
	if d.Kind(n.ref()) == dom.KindElement {
		if c := n.Content(); !c.IsZero() {
			n = c
		} else {
			sh.shadow(&b, d, n.ref())
		}
	}
	for k := d.FirstChild(n.ref()); k != 0; k = d.Next(k) {
		serialize(&b, d, k, sh)
	}
	return b.String()
}

// shadowsOut is the shadow roots getHTML serializes: all serializable ones
// with all, and roots.
type shadowsOut struct {
	all   bool
	roots []dom.Ref
	// xml leaves out the is values that are not attributes, as an XML
	// serialization does.
	xml bool
}

// shadow serializes the shadow root of host, if sh takes it, as a
// declarative one.
func (sh *shadowsOut) shadow(b *strings.Builder, d *dom.Document, host dom.Ref) {
	root, closed := d.ShadowRoot(host)
	if root == 0 {
		return
	}
	init := d.ShadowInitOf(host)
	if !(sh.all && init&dom.ShadowSerializable != 0) && !slices.Contains(sh.roots, root) {
		return
	}
	mode := `<template shadowrootmode="open"`
	if closed {
		mode = `<template shadowrootmode="closed"`
	}
	b.WriteString(mode)
	for _, f := range [...]struct {
		init dom.ShadowInit
		attr string
	}{{dom.ShadowDelegatesFocus, ` shadowrootdelegatesfocus=""`}, {dom.ShadowSerializable, ` shadowrootserializable=""`}, {dom.ShadowClonable, ` shadowrootclonable=""`}} {
		if init&f.init != 0 {
			b.WriteString(f.attr)
		}
	}
	b.WriteByte('>')
	for k := d.FirstChild(root); k != 0; k = d.Next(k) {
		serialize(b, d, k, sh)
	}
	b.WriteString("</template>")
}

// OuterHTML serializes n as HTML.
func (n Node) OuterHTML() string {
	if !n.node() {
		return ""
	}
	var b strings.Builder
	serialize(&b, n.p.doc, n.ref(), nil)
	return b.String()
}

// IsValue is element n's is value, ok if it has one (dom.IsValue).
func (n Node) IsValue() (string, bool) {
	if !n.node() {
		return "", false
	}
	return n.p.doc.IsValue(n.ref())
}

// SetIsValue gives element n the is value v, or none unless has, as
// createElement does.
func (n Node) SetIsValue(v string, has bool) {
	if n.node() {
		n.p.doc.SetIsValue(n.ref(), v, has)
	}
}

// OuterMarkup serializes n as OuterHTML does but for the is values that
// are not attributes, which XMLSerializer leaves out.
func (n Node) OuterMarkup() string {
	if !n.node() {
		return ""
	}
	var b strings.Builder
	serialize(&b, n.p.doc, n.ref(), &shadowsOut{xml: true})
	return b.String()
}

var voidTags = map[dom.Tag]bool{
	dom.TagArea: true, dom.TagBase: true, dom.TagBr: true, dom.TagCol: true, dom.TagEmbed: true,
	dom.TagHr: true, dom.TagImg: true, dom.TagInput: true, dom.TagLink: true, dom.TagMeta: true,
	dom.TagSource: true, dom.TagTrack: true, dom.TagWbr: true,
}

var rawTags = map[dom.Tag]bool{
	dom.TagStyle: true, dom.TagScript: true, dom.TagXmp: true, dom.TagIframe: true,
	dom.TagNoembed: true, dom.TagNoframes: true, dom.TagPlaintext: true,
}

// serialize writes node r as the HTML fragment serialization algorithm
// does.
// serialize serializes node r as HTML, with the shadow roots sh takes,
// none if nil.
func serialize(b *strings.Builder, d *dom.Document, r dom.Ref, sh *shadowsOut) {
	switch d.Kind(r) {
	case dom.KindText:
		if p := d.Parent(r); p != 0 && d.NS(p) == dom.NSHTML && rawTags[d.Tag(p)] {
			b.Write(d.Data(r))
		} else {
			escape(b, d.Data(r), false)
		}
	case dom.KindComment:
		b.WriteString("<!--")
		b.Write(d.Data(r))
		b.WriteString("-->")
	case dom.KindPI:
		b.WriteString("<?")
		b.Write(d.PITarget(r))
		b.WriteByte(' ')
		b.Write(d.Data(r))
		b.WriteString("?>")
	case dom.KindDoctype:
		b.WriteString("<!DOCTYPE ")
		b.Write(d.Data(r))
		b.WriteString(">")
	case dom.KindDocument, dom.KindFragment:
		for k := d.FirstChild(r); k != 0; k = d.Next(k) {
			serialize(b, d, k, sh)
		}
	case dom.KindElement:
		name := d.Name(r)
		b.WriteByte('<')
		b.Write(name)
		if v, ok := d.IsValueApart(r); ok && (sh == nil || !sh.xml) {
			b.WriteString(` is="`)
			escape(b, []byte(v), true)
			b.WriteByte('"')
		}
		as := d.Attrs(r)
		var q []byte
		for i := range as {
			b.WriteByte(' ')
			q = d.AttrQName(q[:0], &as[i])
			b.Write(q)
			b.WriteString(`="`)
			escape(b, d.AttrValue(&as[i]), true)
			b.WriteByte('"')
		}
		b.WriteByte('>')
		isHTML := d.NS(r) == dom.NSHTML
		if isHTML && voidTags[d.Tag(r)] {
			return
		}
		kids := r
		if isHTML && d.Tag(r) == dom.TagTemplate && d.HasTemplate(r) {
			kids = d.TemplateContents(r)
		} else if sh != nil {
			sh.shadow(b, d, r)
		}
		for k := d.FirstChild(kids); k != 0; k = d.Next(k) {
			serialize(b, d, k, sh)
		}
		b.WriteString("</")
		b.Write(name)
		b.WriteByte('>')
	}
}

func escape(b *strings.Builder, s []byte, attr bool) {
	for len(s) > 0 {
		r, n := utf8.DecodeRune(s)
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == 0xa0:
			b.WriteString("&nbsp;")
		case r == '"' && attr:
			b.WriteString("&quot;")
		case r == '<' && !attr:
			b.WriteString("&lt;")
		case r == '>' && !attr:
			b.WriteString("&gt;")
		default:
			b.Write(s[:n])
		}
		s = s[n:]
	}
}

// query gives fn selector list sel compiled, as the page keeps it, and
// resets the page's scratch memory after.
func (p *Page) query(sel string, fn func(q *css.Query)) error {
	p.ungenerate()
	defer p.scratch.Reset()
	q := p.queries[sel]
	if q == nil {
		a := &p.queryArena
		if a.Memory() == nil {
			a.Init(p.mem)
		}
		if len(p.queries) == maxQueries || a.Pages() > maxQueryPages {
			clear(p.queries)
			a.Reset()
		}
		m := a.Mark()
		var ok bool
		if q, ok = css.ParseQuery(a, []byte(sel)); !ok {
			a.Release(m)
			return ErrSyntax
		}
		if p.queries == nil {
			p.queries = map[string]*css.Query{}
		}
		p.queries[sel] = q
	}
	q.Again()
	fn(q)
	return nil
}

// A page keeps up to maxQueries selector lists parsed, as many as Blink's
// SelectorQueryCache keeps, in up to maxQueryPages pages of its memory.
const (
	maxQueries    = 256
	maxQueryPages = 16
)

// QuerySelectorAll is the elements inside n that match selector list sel,
// in tree order.
func (n Node) QuerySelectorAll(sel string) ([]Node, error) {
	var out []Node
	if !n.node() {
		return nil, nil
	}
	err := n.p.query(sel, func(q *css.Query) {
		d := n.p.doc
		scope := n.ref()
		if d.Kind(scope) != dom.KindElement {
			scope = 0
		}
		for k := d.FirstChild(n.ref()); k != 0; k = nextIn(d, n.ref(), k) {
			if q.Match(d, scope, k) {
				out = append(out, n.p.node(k))
			}
		}
	})
	return out, err
}

// QuerySelector is the first element inside n that matches selector list
// sel, or the zero Node.
func (n Node) QuerySelector(sel string) (Node, error) {
	var out Node
	if !n.node() {
		return out, nil
	}
	err := n.p.query(sel, func(q *css.Query) {
		d := n.p.doc
		scope := n.ref()
		if d.Kind(scope) != dom.KindElement {
			scope = 0
		}
		for k := d.FirstChild(n.ref()); k != 0; k = nextIn(d, n.ref(), k) {
			if q.Match(d, scope, k) {
				out = n.p.node(k)
				return
			}
		}
	})
	return out, err
}

// Matches reports whether element n matches selector list sel.
func (n Node) Matches(sel string) (bool, error) {
	var ok bool
	if n.Type() != ElementNode {
		return false, nil
	}
	err := n.p.query(sel, func(q *css.Query) { ok = q.Match(n.p.doc, n.ref(), n.ref()) })
	return ok, err
}

// MatchEach reports, for each of elements ns, of the page, whether it
// matches selector list sel, parsed once for them all.
func (p *Page) MatchEach(sel string, ns []Node) ([]bool, error) {
	ok := make([]bool, len(ns))
	err := p.query(sel, func(q *css.Query) {
		for i, n := range ns {
			if n.p == p && n.Type() == ElementNode {
				ok[i] = q.Match(p.doc, n.ref(), n.ref())
			}
		}
	})
	return ok, err
}

// Closest is n or its nearest ancestor element that matches selector list
// sel, or the zero Node.
func (n Node) Closest(sel string) (Node, error) {
	var out Node
	if n.Type() != ElementNode {
		return out, nil
	}
	err := n.p.query(sel, func(q *css.Query) {
		d := n.p.doc
		for k := n.ref(); k != 0; k = d.Parent(k) {
			if q.Match(d, n.ref(), k) {
				out = n.p.node(k)
				return
			}
		}
	})
	return out, err
}
