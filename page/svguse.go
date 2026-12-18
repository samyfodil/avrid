package page

import (
	"cmp"
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// Limits on <use> instances: how deep they nest and how many nodes they
// add to a document.
const (
	maxUseDepth = 8
	maxUseNodes = 1 << 16
)

type useItem struct {
	n     dom.Ref
	depth int32
}

// svgUses gives each SVG <use> element a copy of the element it references
// as its content, the way its shadow tree would be: styled from the <use>,
// it inherits the <use>'s properties. Copies of <use> elements are given
// theirs in turn, up to maxUseDepth.
func svgUses(d *dom.Document, scratch *pagemem.Arena) {
	var t useTable
	if t.build(d, scratch) {
		t.clone(d, scratch, t.uses.Slice(), nil)
	}
}

// useTable is a document's <use> elements and its elements found by id.
type useTable struct {
	uses  pagemem.Vec[dom.Ref]
	slots []dom.Ref
}

// build finds the document's <use> elements, not looking inside them, and
// the elements with ids, reporting whether there are both.
func (t *useTable) build(d *dom.Document, scratch *pagemem.Arena) bool {
	t.uses = pagemem.NewVec[dom.Ref](scratch, 16)
	ids := 0
	for n := d.FirstChild(d.Root); n != 0; {
		if d.Kind(n) == dom.KindElement {
			if _, ok := d.Attr(n, "id"); ok {
				ids++
			}
			if isUse(d, n) {
				t.uses.Push(n)
				n = nextSkip(d, n, d.Root)
				continue
			}
		}
		n = nextNode(d, n, d.Root)
	}
	if t.uses.Len() == 0 || ids == 0 {
		return t.uses.Len() > 0
	}
	size := 16
	for size < 2*ids {
		size *= 2
	}
	slots := pagemem.MakeVec[dom.Ref](scratch, size)
	t.slots = slots.Slice()
	for n := d.FirstChild(d.Root); n != 0; {
		if d.Kind(n) != dom.KindElement {
			n = nextNode(d, n, d.Root)
			continue
		}
		if id, ok := d.Attr(n, "id"); ok && len(id) > 0 {
			i := idHash(id) & uint32(size-1)
			for ; t.slots[i] != 0; i = (i + 1) & uint32(size-1) {
				if v, _ := d.Attr(t.slots[i], "id"); string(v) == string(id) {
					break
				}
			}
			if t.slots[i] == 0 {
				t.slots[i] = n
			}
		}
		if isUse(d, n) {
			n = nextSkip(d, n, d.Root)
		} else {
			n = nextNode(d, n, d.Root)
		}
	}
	return true
}

// target is the SVG element <use> u references, 0 for none.
func (t *useTable) target(d *dom.Document, u dom.Ref) dom.Ref {
	href, ok := useHref(d, u)
	if !ok || len(href) < 2 || href[0] != '#' || len(t.slots) == 0 {
		return 0
	}
	id := href[1:]
	size := uint32(len(t.slots))
	for i := idHash(id) & (size - 1); t.slots[i] != 0; i = (i + 1) & (size - 1) {
		if v, _ := d.Attr(t.slots[i], "id"); string(v) == string(id) {
			if d.NS(t.slots[i]) != dom.NSSVG || contains(d, t.slots[i], u) {
				return 0
			}
			return t.slots[i]
		}
	}
	return 0
}

// clone gives each of uses a copy of its target, and the <use> elements in
// the copies theirs, calling made with each of uses and its copy.
func (t *useTable) clone(d *dom.Document, scratch *pagemem.Arena, uses []dom.Ref, made func(u, target, root dom.Ref)) {
	queue := pagemem.NewVec[useItem](scratch, len(uses))
	for _, u := range uses {
		queue.Push(useItem{n: u})
	}
	added := 0
	for k := 0; k < queue.Len(); k++ {
		u := *queue.At(k)
		target := t.target(d, u.n)
		if target == 0 {
			continue
		}
		added = cloneInto(d, target, u.n, &queue, u.depth+1, added, 0)
		if made != nil && u.depth == 0 {
			made(u.n, target, d.LastChild(u.n))
		}
		if added >= maxUseNodes {
			return
		}
	}
}

// useClone is the copy of its target a page gave <use> element u.
type useClone struct {
	u, root, target dom.Ref
	sum             uint64 // of the target's subtree when copied
}

// refreshUses gives the document's <use> elements copies of their targets,
// as svgUses does, again for each whose target or its subtree changed.
func (p *Page) refreshUses(scratch *pagemem.Arena) {
	d := p.doc
	if !d.HasUses || d.Version() == p.usesAt {
		return
	}
	mark := scratch.Mark()
	defer scratch.Release(mark)
	var t useTable
	t.build(d, scratch)
	uses := t.uses.Slice()
	old := p.useClones.Slice()
	now := pagemem.NewVec[useClone](scratch, len(uses))
	stale := pagemem.NewVec[dom.Ref](scratch, len(uses))
	for _, u := range uses {
		target := t.target(d, u)
		var c useClone
		if i, ok := slices.BinarySearchFunc(old, u, func(c useClone, u dom.Ref) int { return cmp.Compare(c.u, u) }); ok {
			c = old[i]
		}
		has := c.root != 0 && d.Parent(c.root) == u
		if target == 0 {
			if has {
				d.Remove(c.root)
			}
			continue
		}
		sum := subtreeSum(d, target)
		if has && c.target == target && c.sum == sum {
			now.Push(c)
			continue
		}
		if has {
			d.Remove(c.root)
		}
		now.Push(useClone{u: u, target: target, sum: sum})
		stale.Push(u)
	}
	if stale.Len() > 0 {
		recs := now.Slice()
		t.clone(d, scratch, stale.Slice(), func(u, target, root dom.Ref) {
			for i := range recs {
				if recs[i].u == u {
					recs[i].root = root
					break
				}
			}
		})
	}
	recs := now.Slice()
	slices.SortFunc(recs, func(a, b useClone) int { return cmp.Compare(a.u, b.u) })
	p.useArena.Reset()
	p.useClones = pagemem.NewVec[useClone](&p.useArena, len(recs))
	p.useClones.AppendSlice(recs)
	p.usesAt = d.Version()
}

// subtreeSum is a hash of element n's subtree as cloneInto copies it.
func subtreeSum(d *dom.Document, n dom.Ref) uint64 {
	h := uint64(14695981039346656037)
	mix := func(b []byte) {
		for _, c := range b {
			h = (h ^ uint64(c)) * 1099511628211
		}
		h = (h ^ 0xff) * 1099511628211
	}
	for k := n; k != 0; {
		switch d.Kind(k) {
		case dom.KindText:
			mix(d.Data(k))
		case dom.KindElement:
			mix(d.Name(k))
			for _, a := range d.Attrs(k) {
				h = (h ^ uint64(a.NS)) * 1099511628211
				mix(d.AttrName(&a))
				mix(d.AttrValue(&a))
			}
			if !isUse(d, k) || k == n {
				if c := d.FirstChild(k); c != 0 {
					h = (h ^ 0xfe) * 1099511628211
					k = c
					continue
				}
			}
		}
		for ; k != n; k = d.Parent(k) {
			if s := d.Next(k); s != 0 {
				break
			}
			h = (h ^ 0xfd) * 1099511628211
		}
		if k == n {
			break
		}
		k = d.Next(k)
	}
	return h
}

func isUse(d *dom.Document, n dom.Ref) bool {
	return d.NS(n) == dom.NSSVG && string(d.Name(n)) == "use"
}

// nextSkip is the node after n and its subtree in tree order inside root,
// or 0.
func nextSkip(d *dom.Document, n, root dom.Ref) dom.Ref {
	for ; n != root && n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

// cloneInto appends a deep copy of n to parent, queueing the <use>
// elements in it at depth, and returns the count of nodes added so far.
func cloneInto(d *dom.Document, n, parent dom.Ref, uses *pagemem.Vec[useItem], depth int32, added, level int) int {
	if added >= maxUseNodes || level > 64 {
		return added
	}
	switch d.Kind(n) {
	case dom.KindText:
		d.AppendNewText(parent, d.Data(n))
		return added + 1
	case dom.KindElement:
	default:
		return added
	}
	c := d.Clone(n)
	d.Append(parent, c)
	added++
	if d.NS(c) == dom.NSSVG && string(d.Name(c)) == "use" {
		if depth < maxUseDepth {
			uses.Push(useItem{n: c, depth: depth})
		}
		return added
	}
	for k := d.FirstChild(n); k != 0; k = d.Next(k) {
		added = cloneInto(d, k, c, uses, depth, added, level+1)
	}
	return added
}

// useHref is the reference of <use> n: its href, or else its xlink:href.
func useHref(d *dom.Document, n dom.Ref) ([]byte, bool) {
	if v, ok := d.Attr(n, "href"); ok {
		return v, true
	}
	attrs := d.Attrs(n)
	for i := range attrs {
		if attrs[i].NS == dom.NSXLink && string(d.AttrName(&attrs[i])) == "href" {
			return d.AttrValue(&attrs[i]), true
		}
	}
	return nil, false
}

// contains reports whether n is a or inside it.
func contains(d *dom.Document, a, n dom.Ref) bool {
	for ; n != 0; n = d.Parent(n) {
		if n == a {
			return true
		}
	}
	return false
}

// nextNode is the node after n in tree order inside root, or 0.
func nextNode(d *dom.Document, n, root dom.Ref) dom.Ref {
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for ; n != root && n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

func idHash(b []byte) uint32 {
	h := uint32(2166136261)
	for _, c := range b {
		h = (h ^ uint32(c)) * 16777619
	}
	return h
}
