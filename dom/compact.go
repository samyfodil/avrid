package dom

import (
	"bytes"

	"github.com/samyfodil/avrid/pagemem"
)

// offFlags is a byte of a node record that keeps a binding's Flags
// between the bit by which Compact marks it copied, its new Ref then in
// its aux field, and the bit of a custom element defined.
const (
	offFlags = 3
	moved    = 1
	defined  = 0x80
)

// Flags are bits a binding keeps on a node, which stay with it.
type Flags uint8

// Flags are node n's Flags.
func (d *Document) Flags(n Ref) Flags { return Flags(d.u8(n+offFlags) >> 1 & 0x3f) }

// SetFlags sets node n's Flags to f, of six bits.
func (d *Document) SetFlags(n Ref, f Flags) {
	p := (*uint8)(d.ptr(n + offFlags))
	*p = *p&(moved|defined) | uint8(f&0x3f)<<1
}

// Define marks element n, a custom element, as defined: its definition
// upgraded it, or made it.
func (d *Document) Define(n Ref) {
	d.record(Change{Kind: ChangeDefined, Node: n})
	*(*uint8)(d.ptr(n + offFlags)) |= defined
}

// Undefined reports whether element n is a custom element no definition
// has upgraded, which :defined does not match.
func (d *Document) Undefined(n Ref) bool {
	return d.u8(n+offFlags)&defined == 0 && d.CustomName(n)
}

// CustomName reports whether element n is an HTML element whose name is a
// valid custom element name.
func (d *Document) CustomName(n Ref) bool {
	if d.Tag(n) != TagUnknown || d.NS(n) != NSHTML || d.Kind(n) != KindElement {
		return false
	}
	name := d.Name(n)
	if len(name) == 0 || name[0] < 'a' || name[0] > 'z' || bytes.IndexByte(name, '-') < 0 {
		return false
	}
	for _, c := range name {
		if c >= 'A' && c <= 'Z' {
			return false
		}
	}
	switch string(name) {
	case "annotation-xml", "color-profile", "font-face", "font-face-src", "font-face-uri",
		"font-face-format", "font-face-name", "missing-glyph":
		return false
	}
	return true
}

// Compactable reports whether Compact can copy the document: it has no
// shadow tree, and the tree is as the document has it, nothing unwrapped
// or split.
func (d *Document) Compactable() bool {
	return d.hosts.Len() == 0 && d.unwrapped.Len() == 0 && d.split.Len() == 0
}

// Compact copies into arena to the document's tree and the trees of
// nodes roots, each from its top, with their text, names and attributes,
// and nothing else of d's arena: what the document no longer reaches and
// no root holds is left behind. The document then lives in to. Each
// node's aux value is cleared. scratch holds the work list.
//
// It returns where each node went, 0 for one left behind, which reads
// the old arena: the caller moves its Refs, then frees it.
func (d *Document) Compact(to, scratch *pagemem.Arena, roots []Ref) func(Ref) Ref {
	d.changed()
	d.sheetVersion = d.version
	m := d.Mem
	queue := pagemem.NewVec[Ref](scratch, 256)
	d.Nodes = 0
	move := func(n Ref) Ref {
		if n == 0 {
			return 0
		}
		if d.u8(n+offFlags)&moved != 0 {
			return d.u32(n + offAux)
		}
		r := to.AllocUninit(NodeSize, 8)
		copy(m.Slice(r, NodeSize), m.Slice(n, NodeSize))
		*(*uint8)(d.ptr(n + offFlags)) |= moved
		d.setU32(n+offAux, r)
		queue.Push(r)
		d.Nodes++
		return r
	}
	bytes := func(r Ref, n uint32) Ref {
		if n == 0 {
			return 0
		}
		return to.Bytes(m.Slice(r, n))
	}
	for _, r := range roots {
		for p := d.Parent(r); p != 0; p = d.Parent(r) {
			r = p
		}
		move(r)
	}
	d.Root = move(d.Root)
	for i := 0; i < queue.Len(); i++ {
		n := *queue.At(i)
		np := (*node)(d.ptr(n))
		np.parent, np.first, np.last = move(np.parent), move(np.first), move(np.last)
		np.next, np.prev = move(np.next), move(np.prev)
		np.aux = 0
		switch Kind(np.kind & kindMask) {
		case KindFragment:
			if np.kind&contentsBit != 0 {
				np.data = move(np.data)
			}
		case KindText, KindComment:
			np.data = bytes(np.data, np.len)
			if Kind(np.kind&kindMask) == KindText {
				np.extra = np.len
			}
		case KindPI:
			np.data = bytes(np.data, np.len)
			r := to.Alloc(8, 4)
			d.setU32(r, bytes(d.u32(np.attrs), d.u32(np.attrs+4)))
			d.setU32(r+4, d.u32(np.attrs+4))
			np.attrs = r
		case KindDoctype:
			np.data = bytes(np.data, np.len)
			if ids := np.attrs; ids != 0 {
				r := to.Alloc(16, 4)
				for k := Ref(0); k < 16; k += 8 {
					d.setU32(r+k, bytes(d.u32(ids+k), d.u32(ids+k+4)))
					d.setU32(r+k+4, d.u32(ids+k+4))
				}
				np.attrs = r
			}
		case KindElement:
			data := np.data
			np.data = bytes(np.data, np.len)
			if c := np.nattrs; c > 0 {
				r := to.AllocUninit(c*attrSize, 4)
				copy(m.Slice(r, c*attrSize), m.Slice(np.attrs, c*attrSize))
				for i := range c {
					a := (*Attr)(d.ptr(r + i*attrSize))
					a.Name, a.Value = bytes(a.Name, a.NameLen), bytes(a.Value, a.ValueLen)
					if a.Ext != 0 {
						e := *(*attrExt)(d.ptr(a.Ext))
						a.Ext = to.Alloc(attrExtSize, 4)
						*(*attrExt)(d.ptr(a.Ext)) = attrExt{bytes(e.URL, e.URLLen), e.URLLen, bytes(e.Prefix, e.PrefixLen), e.PrefixLen}
					}
				}
				np.attrs = r
			}
			switch {
			case np.ns != uint8(NSHTML):
			case Tag(np.tag) == TagTemplate:
				np.extra = move(np.extra)
			case np.len == 0 && (Tag(np.tag) == TagInput || Tag(np.tag) == TagTextarea):
				np.data = move(data)
			}
		}
	}
	for _, r := range []*Ref{&d.Focus, &d.Hover, &d.Active} {
		*r = movedTo(d, *r)
	}
	top := d.TopLayer[:0]
	for _, l := range d.TopLayer {
		if l.Ref = movedTo(d, l.Ref); l.Ref != 0 {
			top = append(top, l)
		}
	}
	d.TopLayer = top
	d.hosts, d.unwrapped, d.split = pagemem.Vec[Ref]{}, pagemem.Vec[Ref]{}, pagemem.Vec[Ref]{}
	d.changes = pagemem.Vec[Change]{}
	d.namesStale = true
	if len(d.ctl) > 0 {
		ctl := make(map[Ref]ctlState, len(d.ctl))
		for n, s := range d.ctl {
			if r := movedTo(d, n); r != 0 {
				ctl[r] = s
			}
		}
		d.ctl = ctl
	}
	d.faces, d.states, d.isValues = moveKeys(d, d.faces), moveKeys(d, d.states), moveKeys(d, d.isValues)
	for _, s := range d.faces {
		s.form, s.anchor = movedTo(d, s.form), movedTo(d, s.anchor)
	}
	return func(n Ref) Ref { return movedTo(d, n) }
}

// movedTo is where Compact copied node n, 0 if it left it.
func movedTo(d *Document, n Ref) Ref {
	if n == 0 || d.u8(n+offFlags)&moved == 0 {
		return 0
	}
	return d.u32(n + offAux)
}

func moveKeys[V any](d *Document, m map[Ref]V) map[Ref]V {
	if len(m) == 0 {
		return m
	}
	out := make(map[Ref]V, len(m))
	for n, v := range m {
		if r := movedTo(d, n); r != 0 {
			out[r] = v
		}
	}
	return out
}
