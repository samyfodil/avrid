package page

import (
	"cmp"
	"math"
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
)

// maxContainerPasses bounds how many more times a page with container
// queries is styled and laid out.
const maxContainerPasses = 4

// containerSizes is the content box size of each query container from the
// last layout, sorted by node, kept from render to render of a live page:
// styled with the sizes the last frame settled on, a page whose layout
// gives them again needs no other pass.
type containerSizes struct {
	boxes, next []layout.ContainerBox
	// of is the document and its sheets the sizes are of.
	of    *dom.Document
	sheet uint64
	ok    bool
}

// keep reports whether c has sizes for doc with the sheets of key, and
// forgets them if it has others.
func (c *containerSizes) keep(doc *dom.Document, key uint64) bool {
	if c.of != doc || c.sheet != key {
		c.reset()
	}
	return c.ok
}

func (c *containerSizes) reset() { c.boxes, c.ok, c.of = c.boxes[:0], false, nil }

// update takes the sizes of a new layout of doc with the sheets of key
// and reports whether they differ from the last ones.
func (c *containerSizes) update(doc *dom.Document, key uint64, boxes []layout.ContainerBox) bool {
	b := append(c.next[:0], boxes...)
	slices.SortStableFunc(b, func(x, y layout.ContainerBox) int { return cmp.Compare(x.Node, y.Node) })
	n := 0
	for i := range b {
		if n > 0 && b[n-1].Node == b[i].Node {
			b[n-1] = b[i]
			continue
		}
		b[n] = b[i]
		n++
	}
	b = b[:n]
	changed := !slices.Equal(c.boxes, b)
	c.boxes, c.next = b, c.boxes
	c.of, c.sheet, c.ok = doc, key, true
	return changed
}

// id identifies the sizes c has, never 0.
func (c *containerSizes) id() uint64 {
	h := uint64(14695981039346656037)
	for _, b := range c.boxes {
		for _, v := range [3]uint64{uint64(b.Node), uint64(math.Float32bits(b.W)), uint64(math.Float32bits(b.H))} {
			h = (h ^ v) * 1099511628211
		}
	}
	return h | 1
}

func (c *containerSizes) size(n dom.Ref) (w, h float32, ok bool) {
	i, found := slices.BinarySearchFunc(c.boxes, n, func(x layout.ContainerBox, n dom.Ref) int { return cmp.Compare(x.Node, n) })
	if !found {
		return 0, 0, false
	}
	return c.boxes[i].W, c.boxes[i].H, true
}
