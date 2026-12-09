package dom

import (
	"bytes"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

// A shadow root is a fragment that keeps its host in its extra field and
// its tree's number in its data field; the host's treeRec has the number
// too. The document keeps its trees apart, as scripts see them, and
// Flatten rearranges it into the flat tree that styles inherit along and
// boxes are made from, until Unflatten: a host's children are then its
// shadow tree's, and a slot's are the host's children assigned to it, or
// its own if none is. Children assigned to no slot leave the tree.
// Selectors still see the trees the nodes belong to: an element the flat
// tree moved, or one at the top of a shadow tree, keeps a treeRec, which
// its extra field points to.

// treeRec is the record of an element that hosts a shadow tree, sits at
// the top of one, or is a host's child the flat tree moved.
type treeRec struct {
	flags      uint32
	tree       uint32 // the shadow tree a top element is in
	shadow     uint32 // the shadow tree a host hosts
	host       Ref    // a top or moved element's host
	prev, next Ref    // a moved element's element siblings among its host's children
	slot       Ref    // the slot a moved element is assigned to, 0 for none
}

const (
	recTop = 1 << iota
	recMoved
	recClosed // a host whose shadow root is closed
	recDelegatesFocus
	recSerializable
	recClonable
)

// ShadowInit is what a shadow root is attached with.
type ShadowInit uint32

const (
	ShadowClosed         ShadowInit = recClosed
	ShadowDelegatesFocus ShadowInit = recDelegatesFocus
	ShadowSerializable   ShadowInit = recSerializable
	ShadowClonable       ShadowInit = recClonable
	shadowInits                     = ShadowClosed | ShadowDelegatesFocus | ShadowSerializable | ShadowClonable
)

// Shadows is how many shadow trees the document has.
func (d *Document) Shadows() int { return d.hosts.Len() }

// Host is the host of shadow tree t (1 up), 0 for the document's tree.
func (d *Document) Host(t uint32) Ref {
	if t == 0 || int(t) > d.hosts.Len() {
		return 0
	}
	return *d.hosts.At(int(t) - 1)
}

func (d *Document) rec(n Ref) *treeRec {
	if d.hosts.Len() == 0 || d.Kind(n) != KindElement || d.IsHTML(n, TagTemplate) {
		return nil
	}
	r := d.u32(n + offExtra)
	if r == 0 {
		return nil
	}
	return (*treeRec)(d.ptr(r))
}

func (d *Document) newRec(n Ref) *treeRec {
	if r := d.rec(n); r != nil {
		return r
	}
	r := d.arena.Alloc(uint32(unsafe.Sizeof(treeRec{})), 4)
	d.setU32(n+offExtra, r)
	return (*treeRec)(d.ptr(r))
}

// Tree is the shadow tree element n belongs to, 0 for the document's.
func (d *Document) Tree(n Ref) uint32 {
	for n != 0 {
		if r := d.rec(n); r != nil {
			switch {
			case r.flags&recMoved != 0:
				n = r.host
				continue
			case r.flags&recTop != 0:
				return r.tree
			}
		}
		n = d.Parent(n)
	}
	return 0
}

// Shadow is the shadow tree element n hosts, 0 for none.
func (d *Document) Shadow(n Ref) uint32 {
	if r := d.rec(n); r != nil {
		return r.shadow
	}
	return 0
}

// Moved reports the host, element siblings and assigned slot (0 for none)
// of element n if it is a host's child the flat tree moved.
func (d *Document) Moved(n Ref) (host, prev, next, slot Ref, ok bool) {
	if r := d.rec(n); r != nil && r.flags&recMoved != 0 {
		return r.host, r.prev, r.next, r.slot, true
	}
	return 0, 0, 0, 0, false
}

// AttachShadows attaches the declarative shadow roots of the document's
// templates, as its parser would have.
func (d *Document) AttachShadows() {
	d.AttachShadowsIn(d.Root)
}

// AttachShadowsIn attaches the declarative shadow roots of the templates
// inside top, and of those in the shadow trees they make.
func (d *Document) AttachShadowsIn(top Ref) {
	t := d.hosts.Len()
	d.attachIn(top)
	for ; t < d.hosts.Len(); t++ {
		d.attachIn(*d.roots.At(t))
	}
}

func (d *Document) attachIn(top Ref) {
	for n := d.FirstChild(top); n != 0; {
		if host := d.Parent(n); d.IsHTML(n, TagTemplate) && d.attach(n) {
			// The template left the tree: go on from its host's children.
			n = host
		}
		if c := d.FirstChild(n); c != 0 && !d.IsHTML(n, TagTemplate) {
			n = c
			continue
		}
		for n != top && d.Next(n) == 0 {
			n = d.Parent(n)
		}
		if n == top {
			return
		}
		n = d.Next(n)
	}
}

// attach attaches template t's contents as its parent's shadow root, if t
// declares one the parent can take, and reports whether it did. The
// template then leaves the tree.
func (d *Document) attach(t Ref) bool {
	mode, ok := d.Attr(t, "shadowrootmode")
	if !ok || !equalFoldASCII(mode, "open") && !equalFoldASCII(mode, "closed") {
		return false
	}
	host := d.Parent(t)
	if host == 0 || !d.CanHost(host) || d.Shadow(host) != 0 {
		return false
	}
	var init ShadowInit
	if equalFoldASCII(mode, "closed") {
		init |= ShadowClosed
	}
	for _, a := range [...]struct {
		name string
		init ShadowInit
	}{{"shadowrootdelegatesfocus", ShadowDelegatesFocus}, {"shadowrootserializable", ShadowSerializable}, {"shadowrootclonable", ShadowClonable}} {
		if _, ok := d.Attr(t, a.name); ok {
			init |= a.init
		}
	}
	d.Remove(t)
	root := d.AttachShadow(host, init)
	if c := d.u32(t + offExtra); c != 0 {
		d.MoveChildren(c, root)
	}
	return true
}

// AttachShadow gives element host, which CanHost and has none, an empty
// shadow root, which it returns.
func (d *Document) AttachShadow(host Ref, init ShadowInit) Ref {
	d.changed()
	if d.hosts.Cap() == 0 {
		d.hosts = pagemem.NewVec[Ref](d.arena, 4)
		d.roots = pagemem.NewVec[Ref](d.arena, 4)
	}
	root := d.NewFragment()
	d.hosts.Push(host)
	d.roots.Push(root)
	t := uint32(d.hosts.Len())
	d.setU32(root+offExtra, host)
	d.setU32(root+offData, t)
	r := d.newRec(host)
	r.shadow = t
	r.flags |= uint32(init & shadowInits)
	return root
}

// ShadowInitOf is what the shadow root element host has was attached
// with.
func (d *Document) ShadowInitOf(host Ref) ShadowInit {
	if r := d.rec(host); r != nil && r.shadow != 0 {
		return ShadowInit(r.flags) & shadowInits
	}
	return 0
}

// ShadowRoot is the shadow root element host has, 0 for none, and whether
// it is closed.
func (d *Document) ShadowRoot(host Ref) (Ref, bool) {
	r := d.rec(host)
	if r == nil || r.shadow == 0 {
		return 0, false
	}
	return *d.roots.At(int(r.shadow) - 1), r.flags&recClosed != 0
}

// ShadowHost is the host of n if n is a shadow root, else 0.
func (d *Document) ShadowHost(n Ref) Ref {
	if d.Kind(n) != KindFragment {
		return 0
	}
	return d.u32(n + offExtra)
}

// AssignedSlot is the slot of its parent's shadow tree that node n is
// assigned to, 0 for none, while the tree is not flat.
func (d *Document) AssignedSlot(n Ref) Ref {
	root, _ := d.ShadowRoot(d.Parent(n))
	if root == 0 || d.flattened {
		return 0
	}
	var name []byte
	switch d.Kind(n) {
	case KindElement:
		name, _ = d.Attr(n, "slot")
	case KindText:
	default:
		return 0
	}
	return d.findSlot(root, name)
}

// Flatten rearranges the tree into the flat tree, keeping what Unflatten
// needs to undo it in a, which the caller keeps until then. A shadow tree
// in another is flattened after it, so that a host's slots are found
// among its own tree's.
func (d *Document) Flatten(a *pagemem.Arena) {
	n := d.hosts.Len()
	if n == 0 || d.flattened {
		return
	}
	d.Hold(true)
	defer d.Hold(false)
	d.flattened = true
	d.flat = pagemem.NewVec[Ref](a, 64)
	d.flatAt = pagemem.NewVec[uint32](a, n)
	depth := pagemem.MakeVec[uint32](a, n+1)
	dp := depth.Slice()
	for t := 1; t <= n; t++ {
		d.depth(dp, uint32(t))
	}
	for level, left := uint32(1), n; left > 0; level++ {
		for t := 1; t <= n; t++ {
			if dp[t] == level {
				d.flatten(uint32(t))
				left--
			}
		}
	}
}

// depth is how many shadow trees deep tree t's host is, plus one, which
// it sets in dp.
func (d *Document) depth(dp []uint32, t uint32) uint32 {
	if dp[t] != 0 {
		return dp[t]
	}
	dp[t] = 1
	n := *d.hosts.At(int(t) - 1)
	for d.Parent(n) != 0 {
		n = d.Parent(n)
	}
	if d.ShadowHost(n) != 0 {
		dp[t] = d.depth(dp, d.u32(n+offData)) + 1
	}
	return dp[t]
}

// flatten moves shadow tree t's children into its host, and the host's
// children into the slots they are assigned to, recording host, the
// number of its children, the children, and for each slot assigned to,
// the slot, the number of its own children and them, those of each
// slot ending with a 0.
func (d *Document) flatten(t uint32) {
	host, root := *d.hosts.At(int(t) - 1), *d.roots.At(int(t) - 1)
	d.flatAt.Push(uint32(d.flat.Len()))
	d.flat.Push(host)
	at := d.flat.Len()
	d.flat.Push(0)
	var prev Ref
	for c := d.FirstChild(host); c != 0; c = d.Next(c) {
		d.flat.Push(c)
		if d.Kind(c) != KindElement || d.IsHTML(c, TagTemplate) {
			continue
		}
		r := d.newRec(c)
		r.flags |= recMoved
		r.host, r.prev, r.next, r.slot = host, prev, 0, 0
		if prev != 0 {
			d.rec(prev).next = c
		}
		prev = c
	}
	kids := d.flat.Len() - at - 1
	*d.flat.At(at) = Ref(kids)
	for i := range kids {
		c := *d.flat.At(at + 1 + i)
		d.Remove(c)
		var name []byte
		if d.Kind(c) == KindElement {
			name, _ = d.Attr(c, "slot")
		} else if d.Kind(c) != KindText {
			continue
		}
		s := d.findSlot(root, name)
		if s == 0 {
			continue
		}
		if r := d.newRec(s); r.flags&recSlotFilled == 0 {
			r.flags |= recSlotFilled
			d.flat.Push(s)
			for f := d.FirstChild(s); f != 0; f = d.FirstChild(s) {
				d.flat.Push(f)
				d.Remove(f)
			}
			d.flat.Push(0)
		}
		d.Append(s, c)
		if r := d.rec(c); r != nil {
			r.slot = s
		}
	}
	for c := d.FirstChild(root); c != 0; c = d.Next(c) {
		if d.Kind(c) == KindElement && !d.IsHTML(c, TagTemplate) {
			r := d.newRec(c)
			r.flags |= recTop
			r.tree, r.host = t, host
		}
	}
	d.MoveChildren(root, host)
}

// Unflatten undoes Flatten, the trees apart again.
func (d *Document) Unflatten() {
	if !d.flattened {
		return
	}
	d.Hold(true)
	defer d.Hold(false)
	for i := d.flatAt.Len() - 1; i >= 0; i-- {
		at := int(*d.flatAt.At(i))
		end := d.flat.Len()
		if i+1 < d.flatAt.Len() {
			end = int(*d.flatAt.At(i + 1))
		}
		host := *d.flat.At(at)
		kids := int(*d.flat.At(at + 1))
		light := at + 2
		for j := light + kids; j < end; {
			s := *d.flat.At(j)
			for c := d.FirstChild(s); c != 0; c = d.FirstChild(s) {
				d.Remove(c)
			}
			d.rec(s).flags &^= recSlotFilled
			for j++; *d.flat.At(j) != 0; j++ {
				d.Append(s, *d.flat.At(j))
			}
			j++
		}
		root, _ := d.ShadowRoot(host)
		d.MoveChildren(host, root)
		for c := d.FirstChild(root); c != 0; c = d.Next(c) {
			if r := d.rec(c); r != nil {
				r.flags &^= recTop
			}
		}
		for j := light; j < light+kids; j++ {
			c := *d.flat.At(j)
			if d.Parent(c) != 0 {
				d.Remove(c)
			}
			d.Append(host, c)
			if r := d.rec(c); r != nil {
				r.flags &^= recMoved
				r.slot = 0
			}
		}
	}
	d.flattened = false
	d.flat, d.flatAt = pagemem.Vec[Ref]{}, pagemem.Vec[uint32]{}
}

// recSlotFilled marks a slot that has been assigned a node.
const recSlotFilled = 1 << 8

// findSlot is the first slot in root's subtree named name, the default
// slot for none or an empty one.
func (d *Document) findSlot(root Ref, name []byte) Ref {
	for n := d.FirstChild(root); n != 0; {
		if d.IsHTML(n, TagSlot) {
			if s, _ := d.Attr(n, "name"); bytes.Equal(s, name) {
				return n
			}
		}
		if c := d.FirstChild(n); c != 0 && !d.IsHTML(n, TagTemplate) {
			n = c
			continue
		}
		for n != root && d.Next(n) == 0 {
			n = d.Parent(n)
		}
		if n == root {
			return 0
		}
		n = d.Next(n)
	}
	return 0
}

// CanHost reports whether element n may have a shadow root attached: a
// custom element or one of the HTML elements the DOM lists.
func (d *Document) CanHost(n Ref) bool {
	if d.Kind(n) != KindElement || d.NS(n) != NSHTML {
		return false
	}
	switch d.Tag(n) {
	case TagArticle, TagAside, TagBlockquote, TagBody, TagDiv, TagFooter, TagH1, TagH2, TagH3, TagH4,
		TagH5, TagH6, TagHeader, TagMain, TagNav, TagP, TagSection, TagSpan:
		return true
	case TagUnknown:
		name := d.Name(n)
		return len(name) > 0 && name[0] >= 'a' && name[0] <= 'z' && bytes.IndexByte(name, '-') > 0
	}
	return false
}

func equalFoldASCII(a []byte, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != b[i] {
			return false
		}
	}
	return true
}

// Unwrap puts element n's children in its place, n leaving the tree, as
// display: contents asks once the tree is styled. n keeps its links, which
// Rewrap restores it by.
func (d *Document) Unwrap(n Ref) {
	d.changed()
	p := d.Parent(n)
	if p == 0 {
		return
	}
	if d.unwrapped.Cap() == 0 {
		d.unwrapped = pagemem.NewVec[Ref](d.arena, 8)
	}
	d.unwrapped.Push(n)
	prev, next := d.Prev(n), d.Next(n)
	first, last := d.FirstChild(n), d.LastChild(n)
	if first == 0 {
		first, last = next, prev
	} else {
		for c := first; c != 0; c = d.Next(c) {
			d.setU32(c+offParent, p)
		}
		d.setU32(first+offPrev, prev)
		d.setU32(last+offNext, next)
	}
	if prev == 0 {
		d.setU32(p+offFirst, first)
	} else {
		d.setU32(prev+offNext, first)
	}
	if next == 0 {
		d.setU32(p+offLast, last)
	} else {
		d.setU32(next+offPrev, last)
	}
}

// Rewrap puts the elements Unwrap took out back, their children in them.
func (d *Document) Rewrap() {
	d.changed()
	for i := d.unwrapped.Len() - 1; i >= 0; i-- {
		n := *d.unwrapped.At(i)
		p, prev, next := d.Parent(n), d.Prev(n), d.Next(n)
		if first, last := d.FirstChild(n), d.LastChild(n); first != 0 {
			for c := first; ; c = d.Next(c) {
				d.setU32(c+offParent, n)
				if c == last {
					break
				}
			}
			d.setU32(first+offPrev, 0)
			d.setU32(last+offNext, 0)
		}
		if prev == 0 {
			d.setU32(p+offFirst, n)
		} else {
			d.setU32(prev+offNext, n)
		}
		if next == 0 {
			d.setU32(p+offLast, n)
		} else {
			d.setU32(next+offPrev, n)
		}
	}
	d.unwrapped.Truncate(0)
}
