package page

import (
	"weak"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/dom"
)

// Import is a copy in p's document, out of its tree, of node n of another
// page, with deep its descendants and their template contents, and the
// clonable shadow roots of n and those, as importNode makes it.
func (p *Page) Import(n Node, deep bool) Node {
	if !n.node() || n.Type() == WindowNode {
		return Node{}
	}
	p.ungenerate()
	return p.node(p.copyIn(n.p, n.ref(), deep, false, nil))
}

// Adopt moves node n of another page whose Handles p shares (see
// ShareHandles) out of its tree and into p's document, with its
// descendants, their template contents and shadow roots, as adoptNode
// does: each keeps its Handle, its Flags and its listeners, and Nodes held
// of it in n's page hold none. It returns n and the Handles that moved.
func (p *Page) Adopt(n Node) (Node, []uint32) {
	q := n.p
	if q == p || !n.node() || n.Type() == WindowNode || n.Type() == DocumentNode {
		return n, nil
	}
	n.Remove()
	p.ungenerate()
	var moved [][2]dom.Ref
	c := p.copyIn(q, n.ref(), true, true, &moved)
	var ids []uint32
	for _, m := range moved {
		if id := p.take(q, m[0], m[1]); id != 0 {
			ids = append(ids, id)
		}
	}
	return p.node(c), ids
}

// copyIn copies node r of page q into p's document: with deep its
// children, a template's contents, and its shadow root if all or it is
// clonable. Into moved go the pairs of each node and its copy.
func (p *Page) copyIn(q *Page, r dom.Ref, deep, all bool, moved *[][2]dom.Ref) dom.Ref {
	s, d := q.doc, p.doc
	c := d.Import(s, r)
	pair := func(a, b dom.Ref) {
		if moved != nil {
			*moved = append(*moved, [2]dom.Ref{a, b})
		}
	}
	pair(r, c)
	if s.Kind(r) == dom.KindElement {
		if root, _ := s.ShadowRoot(r); root != 0 {
			if init := s.ShadowInitOf(r); (all || init&dom.ShadowClonable != 0) && d.CanHost(c) {
				cr := d.AttachShadow(c, init)
				pair(root, cr)
				for k := s.FirstChild(root); k != 0; k = s.Next(k) {
					d.Append(cr, p.copyIn(q, k, true, all, moved))
				}
			}
		}
		if deep && s.IsHTML(r, dom.TagTemplate) && s.HasTemplate(r) {
			from, to := s.TemplateContents(r), d.TemplateContents(c)
			pair(from, to)
			for k := s.FirstChild(from); k != 0; k = s.Next(k) {
				d.Append(to, p.copyIn(q, k, true, all, moved))
			}
		}
	}
	if deep {
		for k := s.FirstChild(r); k != 0; k = s.Next(k) {
			d.Append(c, p.copyIn(q, k, true, all, moved))
		}
	}
	return c
}

// take has node to of p's document be what node from of q's was to
// Handles, listeners and a canvas's context, and returns its Handle, 0 if
// it has none.
func (p *Page) take(q *Page, from, to dom.Ref) (id uint32) {
	hs, qs := &p.handles, &q.handles
	if w, ok := qs.byRef[from]; ok {
		delete(qs.byRef, from)
		if h := w.Value(); h != nil {
			h.r, h.doc = to, p.doc
			if hs.byRef == nil {
				hs.byRef = make(map[dom.Ref]weak.Pointer[handle])
			}
			hs.byRef[to] = w
			if h.id != 0 {
				delete(qs.byID, h.id)
				if hs.byID == nil {
					hs.byID = make(map[uint32]weak.Pointer[handle])
				}
				hs.byID[h.id] = w
				id = h.id
				if c := q.canvases.byID[id]; c != nil {
					delete(q.canvases.byID, id)
					p.canvasInit()
					cs := &p.canvases
					c.Move(canvas.NewSurface(p.mem, c.Surface().W, c.Surface().H), cs.text, cs.def, func(f canvas.Font) canvas.Font {
						if g, ok := p.CanvasFont(f.Name); ok {
							return g
						}
						return f
					})
					cs.byID[id] = c
				}
			}
		}
	}
	if ls, ok := q.events.byNode[from]; ok {
		delete(q.events.byNode, from)
		if p.events.byNode == nil {
			p.events.byNode = map[dom.Ref][]*listener{}
		}
		p.events.byNode[to] = ls
		p.events.anim = p.events.anim || q.events.anim
	}
	return id
}
