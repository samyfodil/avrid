package style

import (
	"bytes"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// pseudoTable is the node styling made for each element's ::before and
// ::after, kept from render to render with the styles, so that styling
// again inserts the same nodes: what was laid out with them stays
// comparable with the tree.
type pseudoTable struct {
	a     *pagemem.Arena
	slots pagemem.Vec[pseudoSlot]
	n     int
}

type pseudoSlot struct {
	el, node dom.Ref
	kind     uint32
}

func newPseudoTable(a *pagemem.Arena) pseudoTable {
	return pseudoTable{a: a, slots: pagemem.MakeVec[pseudoSlot](a, 64)}
}

// at is element el's slot for pseudo-element kind, added empty if it has
// none.
func (t *pseudoTable) at(el dom.Ref, kind uint32) *pseudoSlot {
	if 2*(t.n+1) > t.slots.Len() {
		old := t.slots
		t.slots = pagemem.MakeVec[pseudoSlot](t.a, 2*old.Len())
		for _, s := range old.Slice() {
			if s.el != 0 {
				*t.find(s.el, s.kind) = s
			}
		}
	}
	s := t.find(el, kind)
	if s.el == 0 {
		s.el, s.kind = el, kind
		t.n++
	}
	return s
}

func (t *pseudoTable) find(el dom.Ref, kind uint32) *pseudoSlot {
	ss := t.slots.Slice()
	mask := uint64(len(ss) - 1)
	h := (uint64(el)*2 + uint64(kind)) * 0x9e3779b97f4a7c15
	for i := h >> 32 & mask; ; i = (i + 1) & mask {
		if s := &ss[i]; s.el == 0 || s.el == el && s.kind == kind {
			return s
		}
	}
}

// PseudoNode is the node the last Compute made for element el's
// pseudo-element kind, a ::before, ::after or ::backdrop, if it keeps
// them, 0 if not. Out of the tree, it is the one layout boxed.
func (k *Computer) PseudoNode(el dom.Ref, kind uint8) dom.Ref {
	if t := &k.c.pseudos; t.a != nil {
		return t.find(el, uint32(kind)).node
	}
	return 0
}

// pseudoNode is the node of n's pseudo-element kind, named name, with
// style ref and the text c.text: the one styling made before, out of the
// tree since, if it kept it.
func (c *computer) pseudoNode(n dom.Ref, kind uint8, name []byte, ref pagemem.Ref) dom.Ref {
	d := c.doc
	var slot *pseudoSlot
	if c.pseudos.a != nil {
		slot = c.pseudos.at(n, uint32(kind))
	}
	text := c.text.Slice()
	if slot != nil && slot.node != 0 && d.Parent(slot.node) == 0 && string(d.Name(slot.node)) == string(name) {
		pn := slot.node
		t := d.FirstChild(pn)
		if t != 0 && (len(text) == 0 || d.Kind(t) != dom.KindText || d.Next(t) != 0 || !bytes.Equal(d.Data(t), text)) {
			for k := t; k != 0; k = d.FirstChild(pn) {
				d.Remove(k)
			}
			t = 0
		}
		if t == 0 && len(text) > 0 {
			t = d.NewText(text)
			d.Append(pn, t)
		}
		d.SetAux(pn, ref)
		if t != 0 {
			d.SetAux(t, ref)
		}
		return pn
	}
	pn := d.NewElement(dom.NSNone, dom.TagNone, name)
	d.SetAux(pn, ref)
	if len(text) > 0 {
		t := d.NewText(text)
		d.SetAux(t, ref)
		d.Append(pn, t)
	}
	if slot != nil {
		slot.node = pn
	}
	return pn
}
