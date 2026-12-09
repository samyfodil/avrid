package page

import (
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
	uses := pagemem.NewVec[useItem](scratch, 16)
	ids := 0
	for n := d.FirstChild(d.Root); n != 0; n = nextNode(d, n, d.Root) {
		if d.Kind(n) != dom.KindElement {
			continue
		}
		if _, ok := d.Attr(n, "id"); ok {
			ids++
		}
		if d.NS(n) == dom.NSSVG && string(d.Name(n)) == "use" {
			uses.Push(useItem{n: n})
		}
	}
	if uses.Len() == 0 || ids == 0 {
		return
	}
	size := 16
	for size < 2*ids {
		size *= 2
	}
	table := pagemem.MakeVec[dom.Ref](scratch, size)
	slots := table.Slice()
	for n := d.FirstChild(d.Root); n != 0; n = nextNode(d, n, d.Root) {
		if d.Kind(n) != dom.KindElement {
			continue
		}
		id, ok := d.Attr(n, "id")
		if !ok || len(id) == 0 {
			continue
		}
		i := idHash(id) & uint32(size-1)
		for ; slots[i] != 0; i = (i + 1) & uint32(size-1) {
			if v, _ := d.Attr(slots[i], "id"); string(v) == string(id) {
				break
			}
		}
		if slots[i] == 0 {
			slots[i] = n
		}
	}
	added := 0
	for k := 0; k < uses.Len(); k++ {
		u := *uses.At(k)
		href, ok := useHref(d, u.n)
		if !ok || len(href) < 2 || href[0] != '#' {
			continue
		}
		id := href[1:]
		var target dom.Ref
		for i := idHash(id) & uint32(size-1); slots[i] != 0; i = (i + 1) & uint32(size-1) {
			if v, _ := d.Attr(slots[i], "id"); string(v) == string(id) {
				target = slots[i]
				break
			}
		}
		if target == 0 || d.NS(target) != dom.NSSVG || contains(d, target, u.n) {
			continue
		}
		added = cloneInto(d, target, u.n, &uses, u.depth+1, added, 0)
		if added >= maxUseNodes {
			return
		}
	}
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
