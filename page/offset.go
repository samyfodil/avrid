package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// Offset is element n's offsetParent and its offsetLeft, offsetTop,
// offsetWidth and offsetHeight, as Chrome gives them. The parent is the
// nearest ancestor that is positioned, transformed or filtered, the body,
// or for a box not positioned, a table or cell; for a fixed box, the
// nearest that is transformed or filtered. It is zero for the root, the
// body, a box with no such ancestor, or an element without a box. The
// position is from the parent's padding edge, or of the page if the
// parent is the body and not positioned, or for a fixed box without a
// parent of the viewport, and ignores transforms and scrolling.
func (n Node) Offset() (parent Node, x, y, w, h float64) {
	if m, ok := n.viewed(); ok {
		m.p.in(func() { parent, x, y, w, h = m.Offset() })
		return n.p.node(parent.ref()), x, y, w, h
	}
	if n.Type() != ElementNode {
		return Node{}, 0, 0, 0, 0
	}
	x, y, w, h, ok := n.LayoutBounds()
	if !ok {
		return Node{}, 0, 0, 0, 0
	}
	p := n.p
	d := p.doc
	r := n.ref()
	if d.IsHTML(r, dom.TagBody) || d.IsHTML(r, dom.TagHTML) {
		return Node{}, 0, 0, w, h
	}
	s := p.offsetStyle(r)
	if s == nil {
		return Node{}, x, y, w, h
	}
	dx, dy := p.moved(r)
	x, y = x-dx, y-dy
	fixed := s.Position == style.PosFixed
	static := s.Position == style.PosStatic
	for a := d.Parent(r); a != 0 && d.IsElement(a); a = d.Parent(a) {
		as := p.offsetStyle(a)
		if as == nil {
			continue
		}
		body := d.IsHTML(a, dom.TagBody)
		if !body && !d.IsHTML(a, dom.TagHTML) {
			if k := p.scrollerOf(a); k != nil {
				x, y = x+float64(k.Left), y+float64(k.Top)
			}
		}
		switch {
		case fixed:
			if !p.holdsFixed(as) {
				continue
			}
		case !body && as.Position == style.PosStatic && !p.holdsFixed(as) &&
			!(static && (d.IsHTML(a, dom.TagTable) || d.IsHTML(a, dom.TagTd) || d.IsHTML(a, dom.TagTh))):
			continue
		}
		parent = p.node(a)
		if body && as.Position == style.PosStatic {
			return parent, x, y, w, h
		}
		px, py, _, _, ok := parent.LayoutBounds()
		if !ok {
			return parent, x, y, w, h
		}
		if !body {
			px += float64(as.Border[style.Left])
			py += float64(as.Border[style.Top])
		}
		return parent, x - px, y - py, w, h
	}
	if fixed {
		sx, sy := p.ScrollPosition()
		x, y = x-sx, y-sy
	}
	return Node{}, x, y, w, h
}

// moved is how far the transforms of box r moved it where layout placed
// it, by whole pixels.
func (p *Page) moved(r dom.Ref) (dx, dy float64) {
	if p.list == nil {
		return 0, 0
	}
	ms := p.list.Moved.Slice()
	for i := len(ms) - 1; i >= 0; i-- {
		if ms[i].N == r {
			return float64(ms[i].DX), float64(ms[i].DY)
		}
	}
	return 0, 0
}

func (p *Page) offsetStyle(r dom.Ref) *style.Style {
	sr := p.styleOf(r)
	if sr == 0 {
		return nil
	}
	return style.Get(p.mem, sr)
}

// holdsFixed reports whether a box styled s is the containing block of
// fixed boxes: transformed, filtered or with content-visibility.
func (p *Page) holdsFixed(s *style.Style) bool {
	if s.Ext == 0 {
		return false
	}
	x := s.X(p.mem)
	return x.Transform != 0 || x.Filter != 0 || x.Backdrop != 0 || x.ContentVis != 0
}

// Client is n's clientWidth and clientHeight for a box that does not
// scroll its overflow: its padding box; zero for an inline box that is
// not replaced or for no box.
func (n Node) Client() (w, h float64) {
	if m, ok := n.viewed(); ok {
		m.p.in(func() { w, h = m.Client() })
		return
	}
	w, h, _, _ = n.clientBox()
	return w, h
}

// ClientEdges is the width of an element's left and top borders, which
// its clientLeft and clientTop are: zero for an inline box or none.
func (n Node) ClientEdges() (left, top float64) {
	if m, ok := n.viewed(); ok {
		m.p.in(func() { left, top = m.ClientEdges() })
		return
	}
	_, _, left, top = n.clientBox()
	return left, top
}

func (n Node) clientBox() (w, h, left, top float64) {
	if n.Type() != ElementNode {
		return 0, 0, 0, 0
	}
	_, _, w, h, ok := n.LayoutBounds()
	if !ok {
		return 0, 0, 0, 0
	}
	s := n.p.offsetStyle(n.ref())
	if s == nil || s.Display == style.DisplayInline && !replaced[n.LocalName()] {
		return 0, 0, 0, 0
	}
	w -= float64(s.Border[style.Left] + s.Border[style.Right])
	h -= float64(s.Border[style.Top] + s.Border[style.Bottom])
	return max(w, 0), max(h, 0), float64(s.Border[style.Left]), float64(s.Border[style.Top])
}
