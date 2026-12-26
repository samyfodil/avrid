package dom

import (
	"hash/maphash"

	"github.com/samyfodil/avrid/pagemem"
)

// names counts the names the elements of a document's tree give its
// window or the document itself, by hash: how many elements give each,
// kept as elements enter and leave the tree and change their id and name
// attributes outside Hold, as Blink keeps its named item counts. It is an
// open-addressing table in the document's arena, half full at most.
type names struct {
	slots pagemem.Vec[nameSlot]
	n     int
}

// nameSlot is a name's hash, never 0, and count; hash 0 is a free slot.
type nameSlot struct {
	hash  uint64
	count int32
	_     int32
}

var nameSeed = maphash.MakeSeed()

func nameHash(name []byte) uint64 { return maphash.Bytes(nameSeed, name) | 1 }

// find is the slot of hash h, or the free one it would go in.
func (ns *names) find(h uint64) (*nameSlot, bool) {
	mask := uint32(ns.slots.Len() - 1)
	for i := uint32(h) & mask; ; i = (i + 1) & mask {
		s := ns.slots.At(int(i))
		if s.hash == h || s.hash == 0 {
			return s, s.hash == h
		}
	}
}

func (ns *names) has(h uint64) bool {
	if ns.n == 0 {
		return false
	}
	_, ok := ns.find(h)
	return ok
}

// add adds delta to name's count, reporting whether name came to be
// counted or stopped being.
func (ns *names) add(a *pagemem.Arena, name []byte, delta int32) bool {
	if len(name) == 0 {
		return false
	}
	h := nameHash(name)
	if ns.slots.Len() == 0 {
		ns.slots = pagemem.MakeVec[nameSlot](a, 16)
	}
	s, ok := ns.find(h)
	if !ok {
		if delta <= 0 {
			return false
		}
		if 2*(ns.n+1) > ns.slots.Len() {
			ns.grow(a)
			s, _ = ns.find(h)
		}
		*s = nameSlot{hash: h, count: delta}
		ns.n++
		return true
	}
	if s.count += delta; s.count > 0 {
		return false
	}
	ns.remove(s)
	return true
}

func (ns *names) grow(a *pagemem.Arena) {
	old := ns.slots
	ns.slots = pagemem.MakeVec[nameSlot](a, 2*old.Len())
	for _, s := range old.Slice() {
		if s.hash != 0 {
			t, _ := ns.find(s.hash)
			*t = s
		}
	}
}

// remove frees slot s, moving back the slots after it that would not be
// found past a free one.
func (ns *names) remove(s *nameSlot) {
	slots := ns.slots.Slice()
	mask := uint32(len(slots) - 1)
	i := uint32(0)
	for &slots[i] != s {
		i++
	}
	for j := (i + 1) & mask; slots[j].hash != 0; j = (j + 1) & mask {
		if home := uint32(slots[j].hash) & mask; (j-home)&mask >= (j-i)&mask {
			slots[i] = slots[j]
			i = j
		}
	}
	slots[i] = nameSlot{}
	ns.n--
}

// staleNames, after a Compact, recounts the names of the tree, in d's
// arena, before they are next read or counted.
func (d *Document) staleNames() {
	if !d.namesStale {
		return
	}
	d.namesStale = false
	d.windowNames, d.documentNames, d.controlNames = names{}, names{}, names{}
	watch := d.watchNames
	d.watchNames = nil
	d.countSubtree(d.Root, d.Root, 1)
	d.watchNames = watch
}

// WatchDocumentNames has f called with each name elements of the tree
// come to give the document, added true, and each they no longer give,
// as they change: Blink's NamedItemAdded and NamedItemRemoved. name is
// valid during the call.
func (d *Document) WatchDocumentNames(f func(name []byte, added bool)) { d.watchNames = f }

// HasWindowName reports whether an element of the document's tree may
// give its window name, as WindowNames has it.
func (d *Document) HasWindowName(name string) bool {
	d.staleNames()
	return d.windowNames.has(maphash.String(nameSeed, name) | 1)
}

// HasFormName reports whether an element of the document's tree may give
// a form name: by its id, or as an img, object or other listed element by
// its name.
func (d *Document) HasFormName(name string) bool {
	d.staleNames()
	h := maphash.String(nameSeed, name) | 1
	return d.windowNames.has(h) || d.controlNames.has(h)
}

// controlName is the name of HTML button, fieldset, input, output, select
// or textarea element n, or of form-associated custom element n, which
// only forms look up.
func (d *Document) controlName(n Ref) []byte {
	if d.Kind(n) != KindElement || d.NS(n) != NSHTML {
		return nil
	}
	switch d.Tag(n) {
	case TagButton, TagFieldset, TagInput, TagOutput, TagSelect, TagTextarea:
		name, _ := d.Attr(n, "name")
		return name
	}
	if d.FormAssociated(n) {
		name, _ := d.Attr(n, "name")
		return name
	}
	return nil
}

// WindowNames are the names element n gives its window (HTML "named
// access on the Window object"), empty where it gives none: its id, of
// any namespace as Chrome has it, and the name of an HTML embed, form, img
// or object element.
func (d *Document) WindowNames(n Ref) (id, name []byte) {
	if d.Kind(n) != KindElement {
		return nil, nil
	}
	id, _ = d.Attr(n, "id")
	if d.NS(n) != NSHTML {
		return id, nil
	}
	switch d.Tag(n) {
	case TagEmbed, TagForm, TagImg, TagObject:
		name, _ = d.Attr(n, "name")
	}
	return id, name
}

// DocumentNames are the names element n gives its document (HTML's
// "Document" named properties), empty where it gives none: the name of an
// HTML embed, form, iframe, img or object element, and the id of an object
// element, or of an img element that has a name.
func (d *Document) DocumentNames(n Ref) (id, name []byte) {
	if d.Kind(n) != KindElement || d.NS(n) != NSHTML {
		return nil, nil
	}
	switch t := d.Tag(n); t {
	case TagEmbed, TagForm, TagIframe, TagImg, TagObject:
		name, _ = d.Attr(n, "name")
		if t == TagObject || t == TagImg && len(name) > 0 {
			id, _ = d.Attr(n, "id")
		}
	}
	return id, name
}

// countNames adds delta to the counts of the names element n gives.
func (d *Document) countNames(n Ref, delta int32) {
	if !d.hasNameAttr(n) {
		return
	}
	d.staleNames()
	id, name := d.WindowNames(n)
	d.windowNames.add(d.arena, id, delta)
	d.windowNames.add(d.arena, name, delta)
	d.controlNames.add(d.arena, d.controlName(n), delta)
	id, name = d.DocumentNames(n)
	for _, v := range [...][]byte{id, name} {
		if d.documentNames.add(d.arena, v, delta) && d.watchNames != nil {
			d.watchNames(v, delta > 0)
		}
	}
}

// namesRoot is the root of n's tree, whose names are counted: Root, or
// another document node when FrameNames counts the names of its tree;
// else 0.
func (d *Document) namesRoot(n Ref) Ref {
	for {
		p := d.Parent(n)
		if p == 0 {
			break
		}
		n = p
	}
	if n == d.Root || d.FrameNames != nil && d.Kind(n) == KindDocument {
		return n
	}
	return 0
}

// countNamesIn is countNames for element n of the tree of root.
func (d *Document) countNamesIn(root, n Ref, delta int32) {
	if root == d.Root {
		d.countNames(n, delta)
		return
	}
	if !d.hasNameAttr(n) {
		return
	}
	wid, wname := d.WindowNames(n)
	id, name := d.DocumentNames(n)
	for i, v := range [...][]byte{wid, wname, id, name} {
		if len(v) > 0 {
			d.FrameNames(root, v, delta, i < 2)
		}
	}
}

// countTree adds delta to the counts of the names the elements of n and
// its subtree give, if parent, which n is put in or taken out of, is in
// a tree whose names are counted.
func (d *Document) countTree(parent, n Ref, delta int32) {
	if d.held == 0 {
		if root := d.namesRoot(parent); root != 0 {
			d.countSubtree(root, n, delta)
		}
	}
}

// countSubtree adds delta to the counts of the names the elements of n
// and its subtree give, in the tree of root.
func (d *Document) countSubtree(root, n Ref, delta int32) {
	for c := n; c != 0; {
		d.countNamesIn(root, c, delta)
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

// namesChanging, if element n is in the tree and changing attribute name
// (any, if nil) may change the names it gives, takes them out of the
// counts, to be put back by namesChanged with what it returns.
func (d *Document) namesChanging(n Ref, ns Namespace, name []byte) bool {
	if d.held != 0 || ns != NSNone || name != nil && string(name) != "id" && string(name) != "name" ||
		name == nil && !d.hasNameAttr(n) {
		return false
	}
	root := d.namesRoot(n)
	if root == 0 {
		return false
	}
	d.countNamesIn(root, n, -1)
	return true
}

func (d *Document) namesChanged(n Ref, changing bool) {
	if changing {
		d.countNamesIn(d.namesRoot(n), n, 1)
	}
}

// AttrsSet counts the names element n gives once the records NewAttrs
// gave it are filled, which its caller then calls it for.
func (d *Document) AttrsSet(n Ref) {
	if d.held == 0 && d.hasNameAttr(n) {
		if root := d.namesRoot(n); root != 0 {
			d.countNamesIn(root, n, 1)
		}
	}
	d.inputAttrsSet(n)
}

// hasNameAttr reports whether n is an element with an id or name
// attribute.
func (d *Document) hasNameAttr(n Ref) bool {
	if d.Kind(n) != KindElement {
		return false
	}
	for i := range d.Attrs(n) {
		if d.nameAttr(&d.Attrs(n)[i]) {
			return true
		}
	}
	return false
}

// nameAttr reports whether attribute record a may be an id or name one.
func (d *Document) nameAttr(a *Attr) bool {
	if a.NS != NSNone {
		return false
	}
	name := d.AttrName(a)
	return string(name) == "id" || string(name) == "name"
}
