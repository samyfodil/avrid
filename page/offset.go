package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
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
// parent of the viewport, and ignores transforms and scrolling. An inline
// box on several lines is where its first part is, as wide and tall as
// all of them; a <br> or <wbr>, which Chrome lays out as text, has none.
func (n Node) Offset() (parent Node, x, y, w, h float64) {
	if m, ok := n.viewed(); ok {
		m.p.in(func() { parent, x, y, w, h = m.Offset() })
		return n.p.node(parent.ref()), x, y, w, h
	}
	parent, x, y, w, h = n.offset()
	if z := n.CSSZoom(); z != 1 {
		x, y, w, h = x/z, y/z, w/z, h/z
	}
	return parent, x, y, w, h
}

// CSSZoom is element n's effective zoom, which Blink's
// AdjustForAbsoluteZoom divides the geometry the DOM reads by: 1 for a
// node without a box.
func (n Node) CSSZoom() float64 {
	if n.Type() != ElementNode {
		return 1
	}
	if s := n.p.offsetStyle(n.ref()); s != nil {
		return float64(s.ZoomFactor())
	}
	return 1
}

func (n Node) offset() (parent Node, x, y, w, h float64) {
	if n.Type() != ElementNode {
		return Node{}, 0, 0, 0, 0
	}
	p := n.p
	d := p.doc
	r := n.ref()
	if d.IsHTML(r, dom.TagBr) || d.IsHTML(r, dom.TagWbr) {
		return Node{}, 0, 0, 0, 0
	}
	x, y, w, h, ok := n.LayoutBounds()
	if !ok {
		return Node{}, 0, 0, 0, 0
	}
	first := true
	n.eachBox(false, false, func(_ int, b [4]float64) {
		if first {
			x, y, first = b[0], b[1], false
		}
	})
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
		case as.ZoomFactor() != s.ZoomFactor():
			// Blink's offsetParent stops where the zoom changes.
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
			return parent, x - float64(p.originX), y, w, h
		}
		px, py, _, _, ok := parent.LayoutBounds()
		if !ok {
			return parent, x, y, w, h
		}
		if !body {
			bw, _ := p.borders(a, as)
			px += float64(bw[style.Left])
			py += float64(bw[style.Top])
		}
		return parent, x - px, y - py, w, h
	}
	if fixed {
		sx, sy := p.ScrollPosition()
		return Node{}, x - sx, y - sy, w, h
	}
	return Node{}, x - float64(p.originX), y, w, h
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

// borders is the border widths box r styled s is laid out with, and
// whether it is a table or cell in the collapsing border model, whose
// borders are half its edges.
func (p *Page) borders(r dom.Ref, s *style.Style) ([4]float32, bool) {
	if p.list != nil {
		cs := p.list.Collapsed.Slice()
		for i := len(cs) - 1; i >= 0; i-- {
			if cs[i].N == r {
				return cs[i].W, true
			}
		}
	}
	return s.Border, false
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
// scroll its overflow: its padding box, or a table's border box as
// Chrome gives it, having no table wrapper box to give that of; zero for
// an inline box that is not replaced or for no box.
func (n Node) Client() (w, h float64) {
	if m, ok := n.viewed(); ok {
		m.p.in(func() { w, h = m.Client() })
		return
	}
	w, h, _, _ = n.clientBox(false)
	z := n.CSSZoom()
	return w / z, h / z
}

// ScrollSize is n's scrollWidth and scrollHeight for a box that does
// not scroll its overflow: its padding box, grown right and down over the
// border boxes and down over the line boxes overflowing it, where layout
// and whole-pixel moves put them, but for those a box in it clips or that
// are positioned in a box outside it; zero for an inline box that is not
// replaced or for no box.
func (n Node) ScrollSize() (w, h float64) {
	if m, ok := n.viewed(); ok {
		m.p.in(func() { w, h = m.ScrollSize() })
		return
	}
	w, h = n.scrollSize()
	z := n.CSSZoom()
	return w / z, h / z
}

func (n Node) scrollSize() (w, h float64) {
	w, h, _, _ = n.clientBox(true)
	p := n.p
	r := n.ref()
	if (w == 0 && h == 0) || p.list == nil || p.list.Boxes.Len() == 0 {
		return w, h
	}
	cmds := p.list.Cmds.Slice()
	// The boxes are where the transforms in n's own space place them, as
	// the overflow of those in it takes them in, n's own and those it is
	// in leaving its size as it is.
	var ht *hitter
	if p.list.Spaces.Len() > 0 {
		ht = p.placing()
	}
	space := -1
	placed := func(i int32) [4]float64 {
		g := p.list.Box(&cmds[i])
		b := [4]float64{float64(g[0]), float64(g[1]), float64(g[0] + g[2]), float64(g[1] + g[3])}
		if ht != nil && g[2] > 0 && g[3] > 0 {
			b = ht.placeIn(uint32(i), b, space)
		}
		return [4]float64{b[0], b[1], b[2] - b[0], b[3] - b[1]}
	}
	var x0, y0 float64
	own := false
	for _, i := range p.boxesOf(r) {
		if cmds[i].Color&layout.BoxGenerated == 0 {
			if ht != nil {
				space = ht.in(uint32(i))
			}
			b := placed(i)
			s := p.offsetStyle(r)
			bw, collapsed := p.borders(r, s)
			x0, y0, own = b[0]+float64(bw[style.Left]), b[1]+float64(bw[style.Top]), true
			// A table's collapsed edges overflow its padding box by their
			// outer halves.
			if collapsed && (s.Display == style.DisplayTable || s.Display == style.DisplayInlineTable) {
				w, h = max(w, b[2]-float64(bw[style.Left])), max(h, b[3]-float64(bw[style.Top]))
			}
			break
		}
	}
	if !own {
		return w, h
	}
	// grow grows the size over box i, and the line box of a word, a space
	// or an atomic inline down as far as it reaches, where the relative
	// offsets of its inlines moved the box down by dy and left the line.
	grow := func(i int32, dy float32) {
		if b := placed(i); b[2] > 0 && b[3] > 0 {
			w, h = max(w, b[0]+b[2]-x0), max(h, b[1]+b[3]-y0)
		}
		k := int(cmds[i].Color >> 2)
		if k >= p.list.Words.Len() {
			return
		}
		if wd := p.list.Words.At(k); wd.Line != 0 && wd.Kind != layout.WordBreak {
			g := p.list.Box(&cmds[i])
			l := [4]float64{float64(g[0]), float64(g[1] + wd.Top - dy), float64(g[0] + g[2]), float64(g[1] + wd.Bottom - dy)}
			if ht != nil {
				l = ht.placeIn(uint32(i), l, space)
			}
			h = max(h, l[3]-y0)
		}
	}
	for _, i := range p.boxesOf(r) {
		if cmds[i].Color&layout.BoxGenerated != 0 {
			grow(i, 0)
		}
	}
	for d := nextNode(p.doc, r, r); d != 0; d = nextNode(p.doc, d, r) {
		if bs := p.boxesOf(d); len(bs) > 0 && p.overflowsInto(d, r) {
			dy := p.inlineShift(d)
			for _, i := range bs {
				grow(i, dy)
			}
		}
	}
	return w, h
}

// inlineShift is how far down relative positioning moves the boxes of k,
// a text node or an atomic inline, from its line: k's own offset and its
// inline ancestors'.
func (p *Page) inlineShift(k dom.Ref) float32 {
	d := p.doc
	dy := float32(0)
	for a := k; a != 0; a = d.Parent(a) {
		if !d.IsElement(a) || p.styleOf(a) == 0 {
			continue
		}
		s := style.Of(d, a)
		if a != k && s.Display != style.DisplayInline {
			break
		}
		if s.Position == style.PosRelative {
			_, y := layout.RelOffset(s, s.RTL(), 0, style.Auto)
			dy += y
		}
	}
	return dy
}

// overflowsInto reports whether the boxes of d, in box e, overflow into
// e: no box between clips them, and they are positioned in e or a box in
// it if positioned.
func (p *Page) overflowsInto(d, e dom.Ref) bool {
	abs, fixed := false, false
	for a := d; a != e; a = p.doc.Parent(a) {
		if a == 0 {
			return false
		}
		s := p.offsetStyle(a)
		if s == nil {
			continue
		}
		if a != d {
			if s.Position != style.PosStatic || p.holdsFixed(s) {
				abs = false
			}
			if p.holdsFixed(s) {
				fixed = false
			}
			if !abs && !fixed && (s.OverflowX() != style.OverflowVisible || s.OverflowY() != style.OverflowVisible) {
				return false
			}
		}
		switch s.Position {
		case style.PosAbsolute:
			abs = true
		case style.PosFixed:
			fixed = true
		}
	}
	es := p.offsetStyle(e)
	return es != nil && (!abs || es.Position != style.PosStatic || p.holdsFixed(es)) && (!fixed || p.holdsFixed(es))
}

// ClientEdges is the width of an element's left and top borders, which
// its clientLeft and clientTop are: zero for an inline box or none.
func (n Node) ClientEdges() (left, top float64) {
	if m, ok := n.viewed(); ok {
		m.p.in(func() { left, top = m.ClientEdges() })
		return
	}
	_, _, left, top = n.clientBox(true)
	z := n.CSSZoom()
	return left / z, top / z
}

func (n Node) clientBox(padding bool) (w, h, left, top float64) {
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
	bw, _ := n.p.borders(n.ref(), s)
	left, top = float64(bw[style.Left]), float64(bw[style.Top])
	// Chrome gives a table's border box, as it has no table wrapper box
	// for the padding box of.
	if !padding && (s.Display == style.DisplayTable || s.Display == style.DisplayInlineTable) {
		return w, h, left, top
	}
	w -= float64(bw[style.Left] + bw[style.Right])
	h -= float64(bw[style.Top] + bw[style.Bottom])
	return max(w, 0), max(h, 0), left, top
}
