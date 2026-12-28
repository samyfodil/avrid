// Package dom stores a page's document tree in its linear memory. A node is a
// fixed 48-byte record addressed by its offset (a Ref); text, names and
// attributes live in the same memory. The Go side holds only the arena and a
// few document-level fields.
package dom

import (
	"sync/atomic"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

type Ref = pagemem.Ref

// Node record layout.
const (
	offKind   = 0  // u8
	offNS     = 1  // u8
	offTag    = 2  // u8
	offParent = 4  // u32
	offFirst  = 8  // u32
	offLast   = 12 // u32
	offNext   = 16 // u32
	offPrev   = 20 // u32
	offData   = 24 // u32: text or comment bytes, a doctype's name, an element's name if not its Tag's
	offLen    = 28 // u32
	offAttrs  = 32 // u32: an element's Attr records, or a doctype's ids record
	offNAttrs = 36 // u32
	offExtra  = 40 // u32: a template's contents; a text node's capacity; another element's treeRec
	offAux    = 44 // u32: free for later passes (style ref)

	NodeSize = 48
)

type Kind uint8

const (
	KindDocument Kind = iota + 1
	KindElement
	KindText
	KindComment
	KindDoctype
	KindFragment
	// KindPI is a processing instruction, which only scripts make.
	KindPI
)

type Namespace uint8

const (
	NSNone Namespace = iota
	NSHTML
	NSSVG
	NSMathML
	NSXLink
	NSXML
	NSXMLNS
	// NSOther is any other namespace, an attribute's, whose URL its Ext
	// record holds.
	NSOther
)

// Namespace URLs.
const (
	URLHTML   = "http://www.w3.org/1999/xhtml"
	URLSVG    = "http://www.w3.org/2000/svg"
	URLMathML = "http://www.w3.org/1998/Math/MathML"
	URLXLink  = "http://www.w3.org/1999/xlink"
	URLXML    = "http://www.w3.org/XML/1998/namespace"
	URLXMLNS  = "http://www.w3.org/2000/xmlns/"
)

var nsURLs = [...]string{NSHTML: URLHTML, NSSVG: URLSVG, NSMathML: URLMathML, NSXLink: URLXLink, NSXML: URLXML, NSXMLNS: URLXMLNS, NSOther: ""}

// NamespaceOf is the Namespace of URL u: NSNone for the empty one,
// NSOther for one not listed.
func NamespaceOf(u string) Namespace {
	if u == "" {
		return NSNone
	}
	for i, v := range nsURLs {
		if v == u && i != 0 {
			return Namespace(i)
		}
	}
	return NSOther
}

// Mode is the document's quirks mode.
type Mode uint8

const (
	NoQuirks Mode = iota
	LimitedQuirks
	Quirks
)

// Attr is an attribute record in page memory: name and value bytes and the
// attribute's namespace.
type Attr struct {
	Name, NameLen   uint32 // the local name
	Value, ValueLen uint32
	NS              Namespace
	_               [3]byte
	// Ext, if not 0, is an attrExt record of the attribute's prefix and
	// namespace URL; without one the prefix is NS's usual one.
	Ext uint32
}

type attrExt struct {
	URL, URLLen       uint32
	Prefix, PrefixLen uint32
}

const (
	attrSize    = uint32(unsafe.Sizeof(Attr{}))
	attrExtSize = uint32(unsafe.Sizeof(attrExt{}))
)

type Document struct {
	Mem   *pagemem.Memory
	base  unsafe.Pointer // Mem's offset 0
	arena *pagemem.Arena
	Root  Ref
	Title string
	Mode  Mode
	Nodes int
	Ruby  bool // an HTML ruby element was made
	// Focus is the focused element, 0 for none, once Focused is set:
	// until then it is the one autofocus picks. FocusVisible says it
	// shows that it is, as :focus-visible: not when the mouse focused it.
	Focus                 Ref
	Focused, FocusVisible bool
	// Blurred says the window the document is shown in lacks the
	// keyboard, where :focus matches nothing and no caret shows.
	Blurred bool
	// HideCaret draws the caret transparent, as caret-color: transparent
	// would.
	HideCaret bool
	// TopLayer is the elements rendered above the others, the last on
	// top: dialogs shown modally and popovers showing.
	TopLayer []Layered
	// Hover is the element under the mouse, and Active the one it is
	// pressed on, for :hover and :active; 0 for none.
	Hover, Active Ref
	// FrameOwner is the frame element that shows document node doc, a
	// document of the tree other than Root's, or 0. :hover and :active
	// go up from an element of such a document to its frame element, as
	// in Chrome.
	FrameOwner func(doc Ref) Ref
	// FrameNames, as the elements of the tree of document node doc, one
	// other than Root's, come and go and change their id and name
	// attributes, adds delta to the count of name, a name they give doc's
	// window if window (WindowNames), else doc (DocumentNames); name is
	// valid during the call. Nil counts none.
	FrameNames func(doc Ref, name []byte, delta int32, window bool)
	// Designing reports whether the document node n is in, its own or a
	// frame's, is in design mode, all of its content editable; nil for
	// none.
	Designing func(n Ref) bool
	// Target is the element the fragment of the document's URL indicates,
	// for :target; 0 for none.
	Target Ref
	hosts  pagemem.Vec[Ref] // the hosts of the shadow trees, in order
	roots  pagemem.Vec[Ref] // their shadow roots
	// flat records what Flatten moved, from each tree's at flatAt, while
	// flattened is set.
	flat      pagemem.Vec[Ref]
	flatAt    pagemem.Vec[uint32]
	flattened bool
	// unwrapped are the elements Unwrap took out of the tree, in order.
	unwrapped pagemem.Vec[Ref]
	// split are the text nodes SplitText cut, in order.
	split pagemem.Vec[Ref]
	// version is d's Version, and held the depth of Hold.
	version uint64
	held    int
	// matchVersion is d's MatchVersion, and changes the changes made
	// since.
	matchVersion uint64
	changes      pagemem.Vec[Change]
	// sheetVersion is d's SheetVersion, and baseVersion its BaseVersion.
	sheetVersion uint64
	baseVersion  uint64
	// windowNames and documentNames count the names elements of the tree
	// give its window and itself, and controlNames the names of its
	// controls, recounted when namesStale; watchNames is
	// WatchDocumentNames's f.
	windowNames, documentNames, controlNames names
	namesStale                               bool
	hasOptions                               bool // an option element was ever created
	HasUses                                  bool // an SVG use element was ever created
	hasInputs                                bool // an input element was ever created
	// Pattern, if set, reports whether value matches regular expression
	// pattern as a pattern attribute is matched, as a whole with the v
	// flag, and whether pattern is valid; AbsoluteURL, if set, whether v
	// parses as an absolute URL. A script engine's regular expressions and
	// URL parser answer them.
	Pattern     func(pattern, value []byte) (match, valid bool)
	AbsoluteURL func(v []byte) bool
	ctl         map[Ref]ctlState
	faces       map[Ref]*faceState
	states      map[Ref][]string
	// edits counts the changes scripts make to the tree, its attributes
	// and its text, as Blink's DOM tree version does (see Edits), and
	// quiet those that count none while it is not 0.
	edits uint64
	quiet int
	// isValues are the is values of the elements whose is value is not
	// their is attribute (see IsValue).
	isValues map[Ref]isValue
	// san holds what sanitize makes of a value, until its next call.
	san        [64]byte
	watchNames func(name []byte, added bool)
}

// Change is a change made to a document's tree since its MatchVersion,
// at Version At: to an attribute of element Node, whose name and old
// value ChangeName and ChangeOld read, Had false if it had none; to
// Node's children, Child put in or taken out; or to the text in Node.
type Change struct {
	Kind          ChangeKind
	Had           bool
	_             [2]byte
	Node, Child   Ref
	name, nameLen uint32
	old, oldLen   uint32
	At            uint64
}

// ChangeName is the name of the attribute ch changed.
func (d *Document) ChangeName(ch *Change) []byte { return d.bytesView(ch.name, ch.nameLen) }

// ChangeOld is the value the attribute ch changed had before.
func (d *Document) ChangeOld(ch *Change) []byte { return d.bytesView(ch.old, ch.oldLen) }

// attrChange is the change to n's attribute a, which had a value if had.
func attrChange(n Ref, a *Attr, had bool) Change {
	ch := Change{Kind: ChangeAttr, Had: had, Node: n, name: a.Name, nameLen: a.NameLen}
	if had {
		ch.old, ch.oldLen = a.Value, a.ValueLen
	}
	return ch
}

// ChangeKind is what a Change changed.
type ChangeKind uint8

const (
	ChangeAttr ChangeKind = iota + 1
	ChangeChildren
	ChangeText
	// ChangeDefined is a custom element becoming defined, for :defined.
	ChangeDefined
)

// maxChanges bounds the changes MatchVersion leaves out.
const maxChanges = 4096

// versions numbers the changes to all documents, so that no two states
// of any document share a Version.
var versions atomic.Uint64

// Version identifies the state of d's tree, its names, attributes and
// text: it is a new number after each change made to them outside Hold.
func (d *Document) Version() uint64 { return d.version }

// MatchVersion is Version but for the changes Changes lists: what read
// the document as it was at MatchVersion or later finds there all that
// changed in its tree since.
func (d *Document) MatchVersion() uint64 { return d.matchVersion }

// Changes are the changes made to d's tree since MatchVersion, in order.
func (d *Document) Changes() []Change { return d.changes.Slice() }

// ForgetChanges drops the changes made at or before Version v, which no
// reader needs any longer, moving MatchVersion to v.
func (d *Document) ForgetChanges(v uint64) {
	if v <= d.matchVersion || v > d.version {
		return
	}
	chs := d.changes.Slice()
	i := 0
	for i < len(chs) && chs[i].At <= v {
		i++
	}
	d.changes.Truncate(copy(chs, chs[i:]))
	d.matchVersion = v
}

// SheetVersion identifies the state of what d's style sheets are read
// from: it is a new number after each change made outside Hold to a
// <style>, <link> or <base> element, its attributes, its text or its
// place in the tree.
func (d *Document) SheetVersion() uint64 { return d.sheetVersion }

// BaseVersion identifies the state of d's HTML base elements: it is a new
// number after each change made outside Hold to the attributes of one or
// its place in a tree.
func (d *Document) BaseVersion() uint64 { return d.baseVersion }

// sheetElement reports whether n is an element style sheets are read
// from.
func (d *Document) sheetElement(n Ref) bool {
	if d.Kind(n) != KindElement {
		return false
	}
	switch d.Tag(n) {
	case TagStyle:
		return d.NS(n) == NSHTML || d.NS(n) == NSSVG
	case TagLink, TagBase:
		return d.NS(n) == NSHTML
	}
	return false
}

// sheetMoved gives d a new SheetVersion if n, put in or taken out of
// parent, is or holds an element style sheets are read from, or parent
// is one, whose text they are, and a new BaseVersion if n is or holds a
// base element.
func (d *Document) sheetMoved(parent, n Ref) {
	if d.held != 0 {
		return
	}
	if parent != 0 && d.sheetElement(parent) {
		d.sheetVersion = d.version
		return
	}
	for c := n; c != 0; {
		if d.sheetElement(c) {
			d.sheetVersion = d.version
			if d.Tag(c) == TagBase {
				d.baseVersion++
				return
			}
		}
		if k := d.FirstChild(c); k != 0 {
			c = k
			continue
		}
		for c != n && d.Next(c) == 0 {
			c = d.Parent(c)
		}
		if c == n {
			return
		}
		c = d.Next(c)
	}
}

// sheetAttrs gives d a new SheetVersion if element n, whose attributes
// changed, is one style sheets are read from, and a new BaseVersion if
// it is a base element.
func (d *Document) sheetAttrs(n Ref) {
	if d.held == 0 && d.sheetElement(n) {
		d.sheetVersion = d.version
		if d.Tag(n) == TagBase {
			d.baseVersion++
		}
	}
}

// Hold stops on, and resumes on false, numbering the changes made to d,
// for those undone before anything else reads it, as styling's own are.
// Holds nest.
func (d *Document) Hold(on bool) {
	if on {
		d.held++
	} else {
		d.held--
	}
}

func (d *Document) changed() {
	if d.held == 0 {
		d.version = versions.Add(1)
		d.matchVersion = d.version
		d.changes.Truncate(0)
	}
}

// record is changed for change ch alone, which it lists unless it is
// outside the document's tree, where nothing matches. Those in shadow
// trees, and past maxChanges, it leaves to changed.
func (d *Document) record(ch Change) {
	if d.held != 0 {
		return
	}
	d.Edited(ch.Node)
	if d.Shadows() > 0 || d.changes.Len() == maxChanges {
		d.changed()
		return
	}
	d.version = versions.Add(1)
	if !d.inTree(ch.Node) {
		return
	}
	ch.At = d.version
	if d.changes.Cap() == 0 {
		d.changes = pagemem.NewVec[Change](d.arena, 16)
	}
	d.changes.Push(ch)
}

// inTree reports whether n is the document's root or in its tree.
func (d *Document) inTree(n Ref) bool {
	for ; n != d.Root; n = d.Parent(n) {
		if n == 0 {
			return false
		}
	}
	return true
}

// attrsChanged is changed for setting element n's attribute records,
// which no selector reads while n is outside the document's tree, as
// record has it.
func (d *Document) attrsChanged(n Ref) {
	if d.held == 0 {
		d.Edited(n)
	}
	if d.held == 0 && d.Shadows() == 0 && !d.inTree(n) {
		d.version = versions.Add(1)
		return
	}
	d.changed()
}

func New(a *pagemem.Arena) *Document {
	d := &Document{}
	d.Init(a)
	return d
}

// Init makes d a new, empty document in arena a. The nodes of the
// document d was before stay in their arena: their Refs remain readable
// through any Document on the same memory.
func (d *Document) Init(a *pagemem.Arena) {
	*d = Document{Mem: a.Memory(), arena: a, version: versions.Add(1)}
	d.matchVersion, d.sheetVersion = d.version, d.version
	d.base = d.Mem.Ptr(0)
	d.Root = d.newNode(KindDocument, NSNone, TagNone)
}

// node is the record layout above.
type node struct {
	kind, ns, tag, _                                          uint8
	parent, first, last, next, prev, data, len, attrs, nattrs uint32
	extra, aux                                                uint32
}

func (d *Document) newNode(k Kind, ns Namespace, t Tag) Ref {
	n := d.arena.AllocUninit(NodeSize, 8)
	d.initNode(n, k, ns, t)
	d.Nodes++
	return n
}

// initNode clears the record at n and sets its kind, namespace and tag. It
// stores straight into the record: building a node value and copying it
// goes through the stack and stalls on reading back the fields just written.
func (d *Document) initNode(n Ref, k Kind, ns Namespace, t Tag) *node {
	np := (*node)(d.ptr(n))
	*np = node{}
	np.kind, np.ns, np.tag = uint8(k), uint8(ns), uint8(t)
	if t == TagRuby && ns == NSHTML {
		d.Ruby = true
	}
	switch t {
	case TagOption:
		d.hasOptions = true
	case TagInput:
		d.hasInputs = true
	}
	return np
}

func (d *Document) ptr(r Ref) unsafe.Pointer { return unsafe.Add(d.base, r) }
func (d *Document) u8(r Ref) uint8           { return *(*uint8)(d.ptr(r)) }
func (d *Document) u32(r Ref) uint32         { return *(*uint32)(d.ptr(r)) }
func (d *Document) setU32(r Ref, v uint32)   { *(*uint32)(d.ptr(r)) = v }

func (d *Document) bytesView(r Ref, n uint32) []byte {
	if n == 0 {
		return nil
	}
	return d.Mem.Slice(r, n)
}

// NewElement creates a detached element. name is stored only when it isn't
// t's own name (an unknown tag, or an adjusted SVG name).
func (d *Document) NewElement(ns Namespace, t Tag, name []byte) Ref {
	n := d.newNode(KindElement, ns, t)
	if name != nil && (t == TagUnknown || string(name) != tagNames[t]) {
		d.setData(n, name)
	}
	if ns == NSSVG && string(name) == "use" {
		d.HasUses = true
	}
	return n
}

// AppendNewElement creates an element t with no name of its own and appends
// it to parent.
func (d *Document) AppendNewElement(parent Ref, ns Namespace, t Tag) Ref {
	n := d.arena.AllocUninit(NodeSize, 8)
	last := d.u32(parent + offLast)
	np := d.initNode(n, KindElement, ns, t)
	np.parent, np.prev = parent, last
	d.link(parent, last, n)
	return n
}

// AppendNewText appends a text node holding a copy of b to parent.
func (d *Document) AppendNewText(parent Ref, b []byte) Ref {
	l := uint32(len(b))
	n := d.arena.AllocUninit(NodeSize+l, 8)
	var data Ref
	if l > 0 {
		data = n + NodeSize
		copy(d.Mem.Slice(data, l), b)
	}
	last := d.u32(parent + offLast)
	np := d.initNode(n, KindText, NSNone, TagNone)
	np.parent, np.prev, np.data, np.len, np.extra = parent, last, data, l, l
	d.link(parent, last, n)
	return n
}

// link finishes appending n, whose parent and prev are set, after last.
func (d *Document) link(parent, last, n Ref) {
	if last == 0 {
		d.setU32(parent+offFirst, n)
	} else {
		d.setU32(last+offNext, n)
	}
	d.setU32(parent+offLast, n)
	d.record(Change{Kind: ChangeChildren, Node: parent, Child: n})
	d.sheetMoved(parent, n)
	d.Nodes++
}

// NewFragment creates an empty document fragment.
func (d *Document) NewFragment() Ref { return d.newNode(KindFragment, NSNone, TagNone) }

// NewDocument makes a document node apart from d's own, which nothing
// renders: an inert document, as DOMParser makes.
func (d *Document) NewDocument() Ref { return d.newNode(KindDocument, NSNone, TagNone) }

// NewText creates a detached text node holding a copy of b.
func (d *Document) NewText(b []byte) Ref {
	l := uint32(len(b))
	n := d.arena.AllocUninit(NodeSize+l, 8)
	var data Ref
	if l > 0 {
		data = n + NodeSize
		copy(d.Mem.Slice(data, l), b)
	}
	np := d.initNode(n, KindText, NSNone, TagNone)
	np.data, np.len, np.extra = data, l, l
	d.Nodes++
	return n
}

// SplitText cuts text node n at byte at: n keeps the bytes before it, and
// a new text node with the rest, sharing n's storage and aux value, follows
// it.
func (d *Document) SplitText(n Ref, at int) Ref {
	d.changed()
	data, l := d.DataRef(n)
	t := d.newNode(KindText, NSNone, TagNone)
	rest := l - uint32(at)
	if rest > 0 {
		d.setU32(t+offData, data+uint32(at))
	}
	d.setU32(t+offLen, rest)
	d.setU32(t+offExtra, rest)
	d.setU32(n+offLen, uint32(at))
	d.setU32(n+offExtra, uint32(at))
	d.SetAux(t, d.Aux(n))
	if p := d.Parent(n); p != 0 {
		d.InsertBefore(p, t, d.Next(n))
	}
	if d.split.Cap() == 0 {
		d.split = pagemem.NewVec[Ref](d.arena, 4)
	}
	d.split.Push(n)
	return t
}

// Rejoin undoes SplitText: each node it cut takes back the text that
// went to the node after it, which leaves the tree.
func (d *Document) Rejoin() {
	d.changed()
	for i := d.split.Len() - 1; i >= 0; i-- {
		n := *d.split.At(i)
		t := d.Next(n)
		if t == 0 {
			continue
		}
		l := d.u32(n+offLen) + d.u32(t+offLen)
		if d.u32(n+offLen) == 0 {
			d.setU32(n+offData, d.u32(t+offData))
		}
		d.setU32(n+offLen, l)
		d.setU32(n+offExtra, l)
		d.Remove(t)
	}
	d.split.Truncate(0)
}

// NewComment creates a detached comment node holding a copy of b.
func (d *Document) NewComment(b []byte) Ref {
	n := d.newNode(KindComment, NSNone, TagNone)
	d.setData(n, b)
	return n
}

// NewPI creates a detached processing instruction of target holding a
// copy of data.
func (d *Document) NewPI(target, data []byte) Ref {
	n := d.newNode(KindPI, NSNone, TagNone)
	d.setData(n, data)
	t := d.arena.Alloc(8, 4)
	d.setU32(t, d.arena.Bytes(target))
	d.setU32(t+4, uint32(len(target)))
	d.setU32(n+offAttrs, t)
	return n
}

// PITarget is a processing instruction's target.
func (d *Document) PITarget(n Ref) []byte {
	t := d.u32(n + offAttrs)
	return d.bytesView(d.u32(t), d.u32(t+4))
}

// NewDoctype creates a detached doctype node.
func (d *Document) NewDoctype(name, public, system []byte) Ref {
	n := d.newNode(KindDoctype, NSNone, TagNone)
	d.setData(n, name)
	ids := d.arena.Alloc(16, 4)
	d.setU32(ids, d.arena.Bytes(public))
	d.setU32(ids+4, uint32(len(public)))
	d.setU32(ids+8, d.arena.Bytes(system))
	d.setU32(ids+12, uint32(len(system)))
	d.setU32(n+offAttrs, ids)
	return n
}

// DoctypeIDs is a doctype's public and system identifiers.
func (d *Document) DoctypeIDs(n Ref) (public, system []byte) {
	ids := d.u32(n + offAttrs)
	return d.bytesView(d.u32(ids), d.u32(ids+4)), d.bytesView(d.u32(ids+8), d.u32(ids+12))
}

func (d *Document) setData(n Ref, b []byte) {
	d.setU32(n+offData, d.arena.Bytes(b))
	d.setU32(n+offLen, uint32(len(b)))
}

// AppendText appends b to text node n. A node that keeps growing gets
// doubling capacity, so repeated appends stay linear.
func (d *Document) AppendText(n Ref, b []byte) {
	d.record(Change{Kind: ChangeText, Node: d.Parent(n)})
	d.sheetMoved(d.Parent(n), n)
	m := d.Mem
	data, l, c := d.u32(n+offData), d.u32(n+offLen), d.u32(n+offExtra)
	need := l + uint32(len(b))
	switch {
	case need <= c:
	case d.arena.Extend(data, c, need-c):
		c = need
	default:
		c = max(2*need, 64)
		r := d.arena.AllocUninit(c, 1)
		copy(m.Slice(r, l), m.Slice(data, l))
		data = r
	}
	copy(m.Slice(data+l, uint32(len(b))), b)
	d.setU32(n+offData, data)
	d.setU32(n+offLen, need)
	d.setU32(n+offExtra, c)
}

// SetAttrs gives element n count attribute records, to be filled with SetAttr.
func (d *Document) SetAttrs(n Ref, count int) {
	d.attrsChanged(n)
	d.sheetAttrs(n)
	ch := d.namesChanging(n, NSNone, nil)
	defer d.namesChanged(n, ch)
	if count == 0 {
		return
	}
	d.setU32(n+offAttrs, d.arena.Alloc(uint32(count)*attrSize, 4))
	d.setU32(n+offNAttrs, uint32(count))
}

// NewAttrs gives element n count attribute records and a copy of b, the
// bytes their names and values will point into. The caller fills every
// record, adding base to offsets within b, then calls AttrsSet.
func (d *Document) NewAttrs(n Ref, count int, b []byte) (recs []Attr, base Ref) {
	d.attrsChanged(n)
	d.sheetAttrs(n)
	d.namesChanging(n, NSNone, nil)
	rs := uint32(count) * attrSize
	r := d.arena.AllocUninit(rs+uint32(len(b)), 4)
	base = r + rs
	copy(d.Mem.Slice(base, uint32(len(b))), b)
	d.setU32(n+offAttrs, r)
	d.setU32(n+offNAttrs, uint32(count))
	return unsafe.Slice((*Attr)(d.ptr(r)), count), base
}

// SetAttr fills attribute record i of n.
func (d *Document) SetAttr(n Ref, i int, ns Namespace, name, value []byte) {
	d.attrsChanged(n)
	d.sheetAttrs(n)
	var ch bool
	if d.nameAttr(&d.Attrs(n)[i]) {
		ch = d.namesChanging(n, NSNone, nil)
	} else {
		ch = d.namesChanging(n, ns, name)
	}
	d.setAttr(n, i, ns, 0, name, value)
	d.namesChanged(n, ch)
}

func (d *Document) setAttr(n Ref, i int, ns Namespace, ext uint32, name, value []byte) {
	a := (*Attr)(d.ptr(d.u32(n+offAttrs) + uint32(i)*attrSize))
	*a = Attr{
		Name: d.arena.Bytes(name), NameLen: uint32(len(name)),
		Value: d.arena.Bytes(value), ValueLen: uint32(len(value)), NS: ns, Ext: ext,
	}
}

// AttrExt is the Ext of an attribute named local in namespace ns, at
// url, with prefix: 0 if ns gives both.
func (d *Document) AttrExt(ns Namespace, url, prefix, local []byte) uint32 {
	if ns != NSOther && string(prefix) == string(defaultPrefix(ns, local)) {
		return 0
	}
	r := d.arena.Alloc(attrExtSize, 4)
	*(*attrExt)(d.ptr(r)) = attrExt{d.arena.Bytes(url), uint32(len(url)), d.arena.Bytes(prefix), uint32(len(prefix))}
	return r
}

// defaultPrefix is the prefix of an attribute in ns named local that has
// no Ext.
func defaultPrefix(ns Namespace, local []byte) []byte {
	switch ns {
	case NSXLink:
		return prefixXLink
	case NSXML:
		return prefixXML
	case NSXMLNS:
		if string(local) != "xmlns" {
			return prefixXMLNS
		}
	}
	return nil
}

var prefixXLink, prefixXML, prefixXMLNS = []byte("xlink"), []byte("xml"), []byte("xmlns")

var nsURLBytes = func() (b [len(nsURLs)][]byte) {
	for i, u := range nsURLs {
		b[i] = []byte(u)
	}
	return
}()

// AttrPrefix is a's namespace prefix, empty for none.
func (d *Document) AttrPrefix(a *Attr) []byte {
	if a.Ext == 0 {
		return defaultPrefix(a.NS, d.AttrName(a))
	}
	e := (*attrExt)(d.ptr(a.Ext))
	return d.bytesView(e.Prefix, e.PrefixLen)
}

// AttrURL is the URL of a's namespace, empty for none.
func (d *Document) AttrURL(a *Attr) []byte {
	if a.NS != NSOther {
		return nsURLBytes[a.NS]
	}
	e := (*attrExt)(d.ptr(a.Ext))
	return d.bytesView(e.URL, e.URLLen)
}

// AttrQName appends a's qualified name to b: its prefix, a colon and its
// local name, or its local name alone.
func (d *Document) AttrQName(b []byte, a *Attr) []byte {
	if p := d.AttrPrefix(a); len(p) > 0 {
		b = append(append(b, p...), ':')
	}
	return append(b, d.AttrName(a)...)
}

// AddAttr appends an attribute to n. The record array is copied, never
// grown in place, so elements cloned from n keep theirs.
func (d *Document) AddAttr(n Ref, ns Namespace, name, value []byte) {
	d.AddAttrExt(n, ns, 0, name, value)
}

// AddAttrExt is AddAttr with the attribute's Ext.
func (d *Document) AddAttrExt(n Ref, ns Namespace, ext uint32, name, value []byte) {
	d.isChanging(n, ns, name)
	ch := d.namesChanging(n, ns, name)
	defer d.namesChanged(n, ch)
	defer d.selectChanged(n, d.selectChanging(n))
	if ns == NSNone {
		defer d.inputChanged(n, name, d.inputChanging(n, name))
	}
	old := d.Attrs(n)
	r := d.arena.Alloc(uint32(len(old)+1)*attrSize, 4)
	if len(old) > 0 {
		copy(d.Mem.Slice(r, uint32(len(old))*attrSize), d.Mem.Slice(d.u32(n+offAttrs), uint32(len(old))*attrSize))
	}
	d.setU32(n+offAttrs, r)
	d.setU32(n+offNAttrs, uint32(len(old)+1))
	d.setAttr(n, len(old), ns, ext, name, value)
	d.record(attrChange(n, &d.Attrs(n)[len(old)], false))
	d.sheetAttrs(n)
}

// SetAttrValue sets the value of n's attribute i. Like AddAttr, it copies
// the record array.
func (d *Document) SetAttrValue(n Ref, i int, value []byte) {
	a := d.Attrs(n)[i]
	d.isChanging(n, a.NS, d.AttrName(&a))
	ch := d.namesChanging(n, a.NS, d.AttrName(&a))
	defer d.namesChanged(n, ch)
	defer d.selectChanged(n, d.selectChanging(n))
	if a.NS == NSNone {
		defer d.inputChanged(n, d.AttrName(&a), d.inputChanging(n, d.AttrName(&a)))
	}
	d.copyAttrs(n, len(d.Attrs(n)))
	d.setAttr(n, i, a.NS, a.Ext, d.AttrName(&a), value)
	d.record(attrChange(n, &a, true))
	d.sheetAttrs(n)
}

// RemoveAttr removes n's attribute i, copying the record array.
func (d *Document) RemoveAttr(n Ref, i int) {
	a := d.Attrs(n)[i]
	d.isChanging(n, a.NS, d.AttrName(&a))
	ch := d.namesChanging(n, a.NS, d.AttrName(&a))
	defer d.namesChanged(n, ch)
	defer d.selectChanged(n, d.selectChanging(n))
	if a.NS == NSNone {
		defer d.inputChanged(n, d.AttrName(&a), d.inputChanging(n, d.AttrName(&a)))
	}
	d.record(attrChange(n, &a, true))
	d.sheetAttrs(n)
	c := len(d.Attrs(n))
	d.copyAttrs(n, c)
	recs := d.Attrs(n)
	copy(recs[i:], recs[i+1:])
	d.setU32(n+offNAttrs, uint32(c-1))
}

func (d *Document) copyAttrs(n Ref, c int) {
	r := d.arena.Alloc(uint32(c)*attrSize, 4)
	copy(d.Mem.Slice(r, uint32(c)*attrSize), d.Mem.Slice(d.u32(n+offAttrs), uint32(c)*attrSize))
	d.setU32(n+offAttrs, r)
}

// SetData replaces the bytes of text or comment node n with a copy of b.
func (d *Document) SetData(n Ref, b []byte) {
	d.record(Change{Kind: ChangeText, Node: d.Parent(n)})
	d.sheetMoved(d.Parent(n), n)
	d.setData(n, b)
	if d.Kind(n) == KindText {
		d.setU32(n+offExtra, uint32(len(b)))
	}
}

// Attrs views n's attribute records in place.
func (d *Document) Attrs(n Ref) []Attr {
	c := d.u32(n + offNAttrs)
	if d.Kind(n) != KindElement || c == 0 {
		return nil
	}
	return unsafe.Slice((*Attr)(d.ptr(d.u32(n+offAttrs))), c)
}

func (d *Document) AttrName(a *Attr) []byte  { return d.bytesView(a.Name, a.NameLen) }
func (d *Document) AttrValue(a *Attr) []byte { return d.bytesView(a.Value, a.ValueLen) }

// Attr finds n's attribute with no namespace and the given name.
func (d *Document) Attr(n Ref, name string) ([]byte, bool) {
	attrs := d.Attrs(n)
	for i := range attrs {
		if attrs[i].NS == NSNone && string(d.AttrName(&attrs[i])) == name {
			return d.AttrValue(&attrs[i]), true
		}
	}
	return nil, false
}

// Clone creates a detached copy of element n without children; the copy
// shares n's name and attribute records.
func (d *Document) Clone(n Ref) Ref {
	c := d.newNode(KindElement, d.NS(n), d.Tag(n))
	for _, off := range [...]uint32{offData, offLen, offAttrs, offNAttrs} {
		d.setU32(c+off, d.u32(n+off))
	}
	d.cloneControl(n, c)
	if v, ok := d.isValues[n]; ok {
		d.isValues[c] = v
	}
	return c
}

// Append makes child the last child of parent.
func (d *Document) Append(parent, child Ref) { d.InsertBefore(parent, child, 0) }

// InsertBefore inserts detached child into parent before ref (0: at the end).
func (d *Document) InsertBefore(parent, child, ref Ref) {
	m := d
	m.setU32(child+offParent, parent)
	var prev Ref
	if ref == 0 {
		prev = m.u32(parent + offLast)
		m.setU32(parent+offLast, child)
	} else {
		prev = m.u32(ref + offPrev)
		m.setU32(ref+offPrev, child)
	}
	if prev == 0 {
		m.setU32(parent+offFirst, child)
	} else {
		m.setU32(prev+offNext, child)
	}
	m.setU32(child+offPrev, prev)
	m.setU32(child+offNext, ref)
	d.record(Change{Kind: ChangeChildren, Node: parent, Child: child})
	d.sheetMoved(parent, child)
	d.countTree(parent, child, 1)
	d.optionsEntering(child, child)
	d.inputsEntering(child, child)
}

// Remove detaches n from its parent, if any.
func (d *Document) Remove(n Ref) {
	m := d
	parent := m.u32(n + offParent)
	if parent == 0 {
		return
	}
	d.record(Change{Kind: ChangeChildren, Node: parent, Child: n})
	d.sheetMoved(parent, n)
	d.countTree(parent, n, -1)
	defer d.optionsLeft(d.optionsLeaving(n, n), true)
	prev, next := m.u32(n+offPrev), m.u32(n+offNext)
	if prev == 0 {
		m.setU32(parent+offFirst, next)
	} else {
		m.setU32(prev+offNext, next)
	}
	if next == 0 {
		m.setU32(parent+offLast, prev)
	} else {
		m.setU32(next+offPrev, prev)
	}
	m.setU32(n+offParent, 0)
	m.setU32(n+offPrev, 0)
	m.setU32(n+offNext, 0)
}

// MoveChildren appends all of from's children to to, in order.
func (d *Document) MoveChildren(from, to Ref) {
	m := d
	first := m.u32(from + offFirst)
	if first == 0 {
		return
	}
	fromIn, toIn := d.inTree(from), d.inTree(to)
	defer d.optionsLeft(d.optionsLeaving(first, m.u32(from+offLast)), false)
	if fromIn {
		for c := first; c != 0; c = m.u32(c + offNext) {
			d.record(Change{Kind: ChangeChildren, Node: from, Child: c})
		}
	}
	if root := d.namesRoot(from); root != 0 && d.held == 0 {
		for c := first; c != 0; c = m.u32(c + offNext) {
			d.countSubtree(root, c, -1)
		}
	}
	d.sheetMoved(from, 0)
	for c := first; c != 0; c = m.u32(c + offNext) {
		d.sheetMoved(to, c)
		m.setU32(c+offParent, to)
	}
	last := m.u32(from + offLast)
	if tl := m.u32(to + offLast); tl != 0 {
		m.setU32(tl+offNext, first)
		m.setU32(first+offPrev, tl)
	} else {
		m.setU32(to+offFirst, first)
	}
	m.setU32(to+offLast, last)
	m.setU32(from+offFirst, 0)
	m.setU32(from+offLast, 0)
	d.optionsEntering(first, last)
	d.inputsEntering(first, last)
	switch {
	case toIn:
		for c := first; c != 0; c = m.u32(c + offNext) {
			d.record(Change{Kind: ChangeChildren, Node: to, Child: c})
		}
	case !fromIn && d.held == 0:
		d.Edited(to)
		d.version = versions.Add(1)
	}
	if root := d.namesRoot(to); root != 0 && d.held == 0 {
		for c := first; c != 0; c = m.u32(c + offNext) {
			d.countSubtree(root, c, 1)
		}
	}
}

// TemplateContents is template element n's contents fragment, created on
// first use, which keeps n in its data field, marked contentsBit.
func (d *Document) TemplateContents(n Ref) Ref {
	f := d.u32(n + offExtra)
	if f == 0 {
		f = d.NewFragment()
		*(*uint8)(d.ptr(f + offKind)) |= contentsBit
		d.setU32(f+offData, n)
		d.setU32(n+offExtra, f)
	}
	return f
}

// contentsBit marks in its kind byte a fragment that is a template's
// contents.
const contentsBit = 0x08

// TemplateOf is the template whose contents fragment n is, 0 if it is
// none's.
func (d *Document) TemplateOf(n Ref) Ref {
	if d.Kind(n) != KindFragment || d.u8(n+offKind)&contentsBit == 0 {
		return 0
	}
	return d.u32(n + offData)
}

func (d *Document) Kind(n Ref) Kind          { return Kind(d.u8(n+offKind) & kindMask) }
func (d *Document) NS(n Ref) Namespace       { return Namespace(d.u8(n + offNS)) }
func (d *Document) Tag(n Ref) Tag            { return Tag(d.u8(n + offTag)) }
func (d *Document) Parent(n Ref) Ref         { return d.u32(n + offParent) }
func (d *Document) FirstChild(n Ref) Ref     { return d.u32(n + offFirst) }
func (d *Document) LastChild(n Ref) Ref      { return d.u32(n + offLast) }
func (d *Document) Next(n Ref) Ref           { return d.u32(n + offNext) }
func (d *Document) Prev(n Ref) Ref           { return d.u32(n + offPrev) }
func (d *Document) Aux(n Ref) uint32         { return d.u32(n + offAux) }
func (d *Document) SetAux(n Ref, v uint32)   { d.setU32(n+offAux, v) }
func (d *Document) IsHTML(n Ref, t Tag) bool { return d.Tag(n) == t && d.NS(n) == NSHTML }
func (d *Document) IsElement(n Ref) bool     { return d.Kind(n) == KindElement }
func (d *Document) HasTemplate(n Ref) bool   { return d.u32(n+offExtra) != 0 }
func (d *Document) Is(n Ref, ns Namespace, t Tag) bool {
	return d.Tag(n) == t && d.NS(n) == ns
}

// Name is an element's local name.
func (d *Document) Name(n Ref) []byte {
	if l := d.u32(n + offLen); l != 0 {
		return d.Mem.Slice(d.u32(n+offData), l)
	}
	return d.Tag(n).Name()
}

// DataRef is where Data lives: its offset and length.
func (d *Document) DataRef(n Ref) (Ref, uint32) {
	return d.u32(n + offData), d.u32(n + offLen)
}

// Data is a text or comment node's bytes or a doctype's name, aliasing page
// memory.
func (d *Document) Data(n Ref) []byte {
	return d.bytesView(d.u32(n+offData), d.u32(n+offLen))
}
