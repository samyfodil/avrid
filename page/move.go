package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// eachNode calls f with each node of the document and its shadow trees.
func (p *Page) eachNode(f func(dom.Ref)) {
	doc := p.doc
	for n := doc.FirstChild(doc.Root); n != 0; n = next(doc, n) {
		f(n)
	}
	for t := 1; t <= doc.Shadows(); t++ {
		root, _ := doc.ShadowRoot(doc.Host(uint32(t)))
		for n := doc.FirstChild(root); n != 0; n = nextNode(doc, n, root) {
			f(n)
		}
	}
}

// unlayout drops the last layout, to lay out again.
func (p *Page) unlayout() {
	p.flow.Drop()
	p.frameArena.Reset()
	p.renderArena.Reset()
	p.setList(nil)
}

// kept is a node of the last layout and the style it was laid out with;
// past is set for an HTML element styled display: none with no SVG or
// MathML inside, whose subtree is not kept, as it draws nothing.
type kept struct {
	n    dom.Ref
	s    pagemem.Ref
	past bool
}

// eachShown calls f with each node of the document and its shadow trees,
// in tree order, but those under a node for which f returns false.
func (p *Page) eachShown(f func(dom.Ref) bool) {
	doc := p.doc
	walk := func(root dom.Ref) {
		for n := doc.FirstChild(root); n != 0; {
			if f(n) {
				n = nextNode(doc, n, root)
			} else {
				n = pastNode(doc, n, root)
			}
		}
	}
	walk(doc.Root)
	for t := 1; t <= doc.Shadows(); t++ {
		root, _ := doc.ShadowRoot(doc.Host(uint32(t)))
		walk(root)
	}
}

// pastNode is the node after n and its subtree in tree order below root.
func pastNode(d *dom.Document, n, root dom.Ref) dom.Ref {
	for ; n != root && n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

// unshown reports whether element n, styled s, draws nothing of its
// subtree: an HTML element styled display: none, whose descendants no
// other box may draw, as the SVG elements a paint server, clip path,
// mask, marker, filter or <use> names may be.
func (p *Page) unshown(n dom.Ref, s pagemem.Ref) bool {
	d := p.doc
	if s == 0 || d.Kind(n) != dom.KindElement || d.NS(n) != dom.NSHTML || (*style.Style)(p.mem.Ptr(s)).Display != style.DisplayNone {
		return false
	}
	return plainTree(d, n)
}

// plainTree reports whether n's subtree holds no element whose change may
// show under an element that draws nothing: SVG and MathML ones, which
// others may name, and <meta> and <base>, which the document reads.
func plainTree(d *dom.Document, n dom.Ref) bool {
	for c := n; c != 0; c = nextNode(d, c, n) {
		if d.Kind(c) != dom.KindElement {
			continue
		}
		if d.NS(c) != dom.NSHTML {
			return false
		}
		switch d.Tag(c) {
		case dom.TagMeta, dom.TagBase:
			return false
		}
	}
	return true
}

// hiddenChange reports whether a change at node n, with child c put in or
// taken out if not 0, changes nothing the last layout drew: n is in the
// subtree of an element it kept as drawing nothing, below no element that
// draws its descendants otherwise than as boxes, and neither n nor c's
// subtree holds an element whose change may show there.
func (p *Page) hiddenChange(n, c dom.Ref) bool {
	d := p.doc
	if c != 0 && !plainTree(d, c) {
		return false
	}
	hidden := false
	for a := n; a != 0 && a != d.Root; a = d.Parent(a) {
		if d.Kind(a) != dom.KindElement {
			continue
		}
		if d.NS(a) != dom.NSHTML {
			return false
		}
		switch d.Tag(a) {
		case dom.TagMeta, dom.TagBase, dom.TagSelect, dom.TagDatalist, dom.TagPicture, dom.TagVideo, dom.TagAudio,
			dom.TagObject, dom.TagEmbed, dom.TagIframe, dom.TagFrame, dom.TagFrameset, dom.TagTextarea:
			return false
		}
		if !hidden && p.unshown(a, pagemem.Ref(d.Aux(a))) {
			hidden = true
		}
	}
	return hidden
}

// mayMove reports whether the document changed since its last layout
// only in its elements' style and class attributes, or in the subtrees of
// elements that drew nothing, at the same size, so that if their styles
// changed only in their transforms, moving the layers of the boxes they
// transform draws it.
func (p *Page) mayMove() bool {
	d := p.doc
	if !p.flow.Kept() || p.relayout || p.list == nil || p.list.Copied || p.full || p.opt.frame != nil ||
		p.treeSize != [2]int{p.opt.Width, p.opt.Height} || d.MatchVersion() > p.treeVersion {
		return false
	}
	changes := d.Changes()
	for i := range changes {
		ch := &changes[i]
		if ch.At <= p.treeVersion {
			continue
		}
		switch ch.Kind {
		case dom.ChangeAttr:
			var buf [32]byte
			name := buf[:0]
			for _, c := range d.ChangeName(ch) {
				if 'A' <= c && c <= 'Z' {
					c += 'a' - 'A'
				}
				name = append(name, c)
			}
			if !restyles(string(name)) && !p.hiddenChange(ch.Node, 0) {
				return false
			}
		case dom.ChangeChildren:
			if !p.hiddenChange(ch.Node, ch.Child) {
				return false
			}
		case dom.ChangeText:
			if !p.hiddenChange(ch.Node, 0) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// keepTree keeps the nodes and styles the last layout laid out.
func (p *Page) keepTree() {
	p.strays, p.strayed, p.inkless = p.strays[:0], false, false
	p.treeArena.Reset()
	p.tree = pagemem.NewVec[kept](&p.treeArena, p.doc.Nodes)
	p.eachShown(func(n dom.Ref) bool {
		s := pagemem.Ref(p.doc.Aux(n))
		past := p.unshown(n, s)
		p.tree.Push(kept{n, s, past})
		return !past
	})
}

// moveLayers compares the document's styles with those it was last laid
// out with, and if they differ only in the parameters of transforms, in
// background positions and in opacities, moves the transformed boxes'
// layers and the gradients filling text and fades the boxes' layers in
// the layout kept, reporting whether it did. If only placing, it moves
// only the boxes, and if they would be where the list draws them, it
// keeps the list as it is and reports same. The subtrees of elements that
// drew nothing and still draw nothing it does not look into.
func (p *Page) moveLayers(only bool) (ok, same bool) {
	if !p.flow.Kept() {
		// The styles it was laid out with were forgotten.
		return false, false
	}
	doc, mem := p.doc, p.mem
	tree := p.tree.Slice()
	i, ok := 0, true
	p.moves, p.fades, p.paints, p.resvgs = p.moves[:0], p.fades[:0], p.paints[:0], p.resvgs[:0]
	clear(p.placed)
	p.inked = p.inked[:0]
	p.eachShown(func(n dom.Ref) bool {
		if !ok {
			return false
		}
		if i == len(tree) || tree[i].n != n {
			ok = false
			return false
		}
		t := tree[i]
		was, is := t.s, pagemem.Ref(doc.Aux(n))
		i++
		if t.past && is != 0 && (*style.Style)(mem.Ptr(is)).Display == style.DisplayNone {
			return false
		}
		ch := style.Changed(mem, was, is)
		if ch == style.Same {
			return !t.past
		}
		if root := p.drawnIn(n, was, is); root != 0 {
			if len(p.resvgs) == 0 || p.resvgs[len(p.resvgs)-1] != root {
				p.resvgs = append(p.resvgs, root)
			}
			return true
		}
		if ch&style.Other != 0 || t.past {
			ok = false
			return false
		}
		// A text node has its parent's style, whose box moves it.
		if ch&style.Moved != 0 && doc.IsElement(n) {
			s0, s := (*style.Style)(mem.Ptr(was)), (*style.Style)(mem.Ptr(is))
			p.moves = append(p.moves, move{n, s0.X(mem), s.X(mem), is})
		}
		if ch&style.Faded != 0 && doc.IsElement(n) {
			p.fades = append(p.fades, fade{n, (*style.Style)(mem.Ptr(is)).Opacity})
		}
		if ch&(style.Rounded|style.Recolored) != 0 && doc.IsElement(n) {
			p.paints = append(p.paints, repaint{n, ch, is})
		}
		if ch&style.Inked != 0 {
			if doc.IsElement(n) {
				if !p.inkOnly(n, is) {
					ok = false
					return false
				}
			} else {
				p.inked = append(p.inked, inked{n, was, is})
			}
		}
		if ch&style.Placed != 0 {
			if p.placed == nil {
				p.placed = map[pagemem.Ref]pagemem.Ref{}
			}
			if to, seen := p.placed[was]; seen && to != is {
				ok = false
			}
			p.placed[was] = is
		}
		return true
	})
	if !ok || i != len(tree) {
		return false, false
	}
	if len(p.placed) > 0 {
		// Layout found the text by the style record it was laid out with:
		// every box that had it must have the same new one.
		for _, t := range tree {
			if to, in := p.placed[t.s]; in && pagemem.Ref(doc.Aux(t.n)) != to {
				return false, false
			}
		}
	}
	if only && p.list != nil && p.sameMoves() {
		p.redraw = true
		return true, true
	}
	if !p.redrawKept(!only) {
		return false, false
	}
	p.redraw = only && (len(p.fades) > 0 || len(p.paints) > 0 || len(p.placed) > 0 || len(p.inked) > 0 || len(p.resvgs) > 0)
	return true, false
}

// drawnIn is the inline SVG root whose drawing alone node n's style,
// changed from record was to is, changes: n is an SVG element or text
// below the root, and neither it nor its ancestors are found by id other
// than to draw the root, nor do they name other elements than before. It
// is 0 if not.
func (p *Page) drawnIn(n dom.Ref, was, is pagemem.Ref) dom.Ref {
	d := p.doc
	if !d.IsElement(n) {
		n = d.Parent(n)
	}
	if n == 0 || d.NS(n) != dom.NSSVG || was == 0 || is == 0 || !sameNames(p.mem, was, is) {
		return 0
	}
	root := n
	for up := d.Parent(root); up != 0 && d.NS(up) == dom.NSSVG; up = d.Parent(root) {
		switch string(d.Name(root)) {
		case "foreignObject", "use":
			return 0
		}
		root = up
	}
	if root == n || d.Parent(root) == 0 || string(d.Name(root)) != "svg" {
		return 0
	}
	for a := n; a != root; a = d.Parent(a) {
		if _, has := d.Attr(a, "id"); has && !p.flow.DrawnBy(a, root) {
			return 0
		}
	}
	return root
}

// sameNames reports whether style records a and b name the same elements
// by id: paint servers, clip paths, masks, markers and filters.
func sameNames(m *pagemem.Memory, a, b pagemem.Ref) bool {
	xa, xb := (*style.Style)(m.Ptr(a)).X(m), (*style.Style)(m.Ptr(b)).X(m)
	pa, pb := &xa.Paint, &xb.Paint
	same := func(r, s pagemem.Ref) bool {
		return r == s || r != 0 && s != 0 && string(style.Server(m, r)) == string(style.Server(m, s))
	}
	if !same(pa.FillServer, pb.FillServer) || !same(pa.StrokeServer, pb.StrokeServer) || !same(pa.ClipPath, pb.ClipPath) || !same(pa.Mask, pb.Mask) {
		return false
	}
	for i := range pa.Markers {
		if !same(pa.Markers[i], pb.Markers[i]) {
			return false
		}
	}
	fa, fb := style.Filters(m, xa.Filter), style.Filters(m, xb.Filter)
	if len(fa) != len(fb) {
		return false
	}
	for i := range fa {
		if (fa[i].Kind == style.FilterURL) != (fb[i].Kind == style.FilterURL) ||
			fa[i].Kind == style.FilterURL && !same(pagemem.Ref(fa[i].Color), pagemem.Ref(fb[i].Color)) {
			return false
		}
	}
	return true
}

// sameMoves reports whether the boxes moved are where the list draws
// them.
func (p *Page) sameMoves() bool {
	if len(p.moves) != len(p.drawn) {
		return false
	}
	for i, m := range p.moves {
		if d := p.drawn[i]; d.n != m.n || style.Changed(p.mem, d.style, m.style)&(style.Moved|style.Other) != 0 {
			return false
		}
	}
	return true
}

// redrawKept moves the layers and commands of the boxes moved, and if
// all, fades and draws again those that changed otherwise, in the layout
// kept, from where they were laid out, reporting whether it could.
func (p *Page) redrawKept(all bool) bool {
	mem := p.mem
	p.flow.Restore()
	for _, m := range p.moves {
		if !p.flow.Move(m.n, m.ext0, m.ext) {
			return false
		}
	}
	p.drawn = append(p.drawn[:0], p.moves...)
	if all {
		for _, f := range p.fades {
			if !p.flow.Fade(f.n, f.o) {
				return false
			}
		}
		for _, r := range p.paints {
			s := (*style.Style)(mem.Ptr(r.style))
			if r.ch&style.Rounded != 0 && !p.flow.Round(r.n, s.X(mem)) || r.ch&style.Recolored != 0 && !p.flow.Recolor(r.n, s.Background) {
				return false
			}
		}
		for was, is := range p.placed {
			if !p.flow.Place(mem.Ptr(was), (*style.Style)(mem.Ptr(is)).X(mem)) {
				return false
			}
		}
		for _, n := range p.resvgs {
			if !p.flow.Redraw(n) {
				return false
			}
		}
		if len(p.inked) > 0 && !p.reink() {
			return false
		}
	}
	p.flow.Scroll(p.scrollX, p.scroll, p.scrolls)
	return true
}
