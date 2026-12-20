package page

import (
	"cmp"
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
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
// theirs in turn, up to maxUseDepth. It returns the elements of the
// copies with those they copy, as style.Env takes them.
func svgUses(d *dom.Document, scratch *pagemem.Arena) []style.Copy {
	var t useTable
	if !t.build(d, scratch) {
		return nil
	}
	t.copies = pagemem.NewVec[style.Copy](scratch, 16)
	t.clone(d, scratch, t.uses.Slice(), nil)
	return sortCopies(t.copies.Slice())
}

func sortCopies(cs []style.Copy) []style.Copy {
	slices.SortFunc(cs, func(a, b style.Copy) int { return cmp.Compare(a.Node, b.Node) })
	return cs
}

// useTable is a document's <use> elements and its elements found by id.
type useTable struct {
	uses   pagemem.Vec[dom.Ref]
	slots  []dom.Ref
	copies pagemem.Vec[style.Copy] // the elements copied, if made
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
			if !copied(d, t.slots[i]) || contains(d, t.slots[i], u) {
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
		added = cloneInto(d, target, u.n, &queue, u.depth+1, added, 0, &t.copies)
		if made != nil && u.depth == 0 {
			made(u.n, target, d.LastChild(u.n))
		}
		if added >= maxUseNodes {
			return
		}
	}
}

// useClone is the copy of its target a page gave <use> element u. It is
// kept out of the tree, as scripts do not see it, but while the page is
// styled and laid out.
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
	p.ungenerate()
	mark := scratch.Mark()
	defer scratch.Release(mark)
	var t useTable
	t.build(d, scratch)
	uses := t.uses.Slice()
	old := p.useClones.Slice()
	now := pagemem.NewVec[useClone](scratch, len(uses))
	stale := pagemem.NewVec[dom.Ref](scratch, len(uses))
	t.copies = pagemem.NewVec[style.Copy](scratch, 16)
	oldCopies := p.useCopies.Slice()
	for _, u := range uses {
		target := t.target(d, u)
		if target == 0 {
			continue
		}
		var c useClone
		if i, ok := slices.BinarySearchFunc(old, u, func(c useClone, u dom.Ref) int { return cmp.Compare(c.u, u) }); ok {
			c = old[i]
		}
		sum := subtreeSum(d, target)
		if c.root != 0 && c.target == target && c.sum == sum {
			now.Push(c)
			for k := c.root; k != 0; k = nextNode(d, k, c.root) {
				if i, ok := slices.BinarySearchFunc(oldCopies, k, func(c style.Copy, n dom.Ref) int { return cmp.Compare(c.Node, n) }); ok {
					t.copies.Push(oldCopies[i])
				}
			}
			continue
		}
		now.Push(useClone{u: u, target: target, sum: sum})
		stale.Push(u)
	}
	recs := now.Slice()
	if stale.Len() > 0 {
		t.clone(d, scratch, stale.Slice(), func(u, target, root dom.Ref) {
			for i := range recs {
				if recs[i].u == u {
					recs[i].root = root
					d.Remove(root)
					break
				}
			}
		})
	}
	slices.SortFunc(recs, func(a, b useClone) int { return cmp.Compare(a.u, b.u) })
	p.useArena.Reset()
	p.useClones = pagemem.NewVec[useClone](&p.useArena, len(recs))
	p.useClones.AppendSlice(recs)
	copies := sortCopies(t.copies.Slice())
	p.useCopies = pagemem.NewVec[style.Copy](&p.useArena, len(copies))
	p.useCopies.AppendSlice(copies)
	p.usesAt = d.Version()
}

// attachUses puts the copies of the <use> elements in the tree, each in
// its element; unstyled with fresh, as the page is styled.
func (p *Page) attachUses(fresh bool) {
	d := p.doc
	if p.useClones.Len() == 0 || p.usesIn {
		return
	}
	d.Hold(true)
	defer d.Hold(false)
	for _, c := range p.useClones.Slice() {
		if c.root == 0 {
			continue
		}
		for k := c.root; fresh && k != 0; k = nextNode(d, k, c.root) {
			d.SetAux(k, 0)
		}
		d.Append(c.u, c.root)
	}
	p.usesIn = true
}

// detachUses takes the copies attachUses put in the tree out again.
func (p *Page) detachUses() {
	if !p.usesIn {
		return
	}
	d := p.doc
	d.Hold(true)
	defer d.Hold(false)
	for _, c := range p.useClones.Slice() {
		if c.root != 0 {
			d.Remove(c.root)
		}
	}
	p.usesIn = false
}

// useHost is the <use> element whose copy n is in, n if it is in none.
func (p *Page) useHost(n dom.Ref) dom.Ref {
	if p.useClones.Len() == 0 {
		return n
	}
	d := p.doc
	top := n
	for t := d.Parent(top); t != 0; t = d.Parent(top) {
		top = t
	}
	for _, c := range p.useClones.Slice() {
		if c.root == top {
			return c.u
		}
	}
	return n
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

// copied reports whether element n is one a <use> element's copy has,
// as SVGUseElement's IsDisallowedElement allows them: the copy leaves out
// the others and their subtrees.
func copied(d *dom.Document, n dom.Ref) bool {
	if d.NS(n) != dom.NSSVG {
		return false
	}
	switch string(d.Name(n)) {
	case "a", "circle", "desc", "ellipse", "g", "image", "line", "metadata", "path", "polygon", "polyline",
		"rect", "svg", "switch", "symbol", "text", "textPath", "title", "tspan", "use":
		return true
	}
	return false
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
// It notes in copies, if made, the element each element it makes copies.
func cloneInto(d *dom.Document, n, parent dom.Ref, uses *pagemem.Vec[useItem], depth int32, added, level int, copies *pagemem.Vec[style.Copy]) int {
	if added >= maxUseNodes || level > 64 {
		return added
	}
	switch d.Kind(n) {
	case dom.KindText:
		d.AppendNewText(parent, d.Data(n))
		return added + 1
	case dom.KindElement:
		if !copied(d, n) {
			return added
		}
	default:
		return added
	}
	c := d.Clone(n)
	d.Append(parent, c)
	added++
	if copies.Cap() > 0 {
		copies.Push(style.Copy{Node: c, Of: n})
	}
	if d.NS(c) == dom.NSSVG && string(d.Name(c)) == "use" {
		if depth < maxUseDepth {
			uses.Push(useItem{n: c, depth: depth})
		}
		return added
	}
	for k := d.FirstChild(n); k != 0; k = d.Next(k) {
		added = cloneInto(d, k, c, uses, depth, added, level+1, copies)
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
