package page

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// docSel is the document's selection as scripts keep it, for layout to
// paint: from (start, so) to (end, eo), UTF-16 offsets in text nodes or
// child indexes in other nodes; where its caret is when collapsed, in
// text node or <br> caret at offset caretAt, on the line before a wrap
// there if upstream; and the last text, <br> or atom it has that shows.
type docSel struct {
	start, end, caret, last dom.Ref
	so, eo, caretAt         int
	upstream                bool
}

// forward is s with its nodes where a collection copied them, or no
// selection if it left a boundary point's.
func (s docSel) forward(fwd func(dom.Ref) dom.Ref) docSel {
	s.start, s.end, s.caret, s.last = fwd(s.start), fwd(s.end), fwd(s.caret), fwd(s.last)
	if s.start == 0 || s.end == 0 {
		return docSel{}
	}
	return s
}

// shows reports whether layout draws something of selection s.
func (s docSel) shows() bool {
	return s.start != 0 && (s.start != s.end || s.so != s.eo) || s.caret != 0
}

// PaintSelection notes the document's selection, from (start, so) to (end,
// eo), the boundary points of its range, or none if start is zero; and,
// collapsed, the text node or <br> caret that its caret is drawn in, at
// UTF-16 offset caretAt, on the line before a wrap there if upstream, or
// zero; and last, the last text with a character selected that shows,
// <br> or atom that it has, past which no line's end is selected. The
// page is drawn again when what it shows of it changes.
func (p *Page) PaintSelection(start Node, so int, end Node, eo int, caret Node, caretAt int, upstream bool, last Node) {
	p.noteSelection(&p.docSel, newDocSel(start, so, end, eo, caret, caretAt, upstream, last))
}

// PaintSelectionIn is PaintSelection for the selection of doc, the
// document of an about:blank frame of the page, which its view paints.
func (p *Page) PaintSelectionIn(doc, start Node, so int, end Node, eo int, caret Node, caretAt int, upstream bool, last Node) {
	fd, ok := p.frameDocs[doc.ref()]
	if !ok || doc.p != p {
		return
	}
	p.noteSelection(&fd.sel, newDocSel(start, so, end, eo, caret, caretAt, upstream, last))
	p.frameDocs[doc.ref()] = fd
}

func newDocSel(start Node, so int, end Node, eo int, caret Node, caretAt int, upstream bool, last Node) docSel {
	if start.ref() == 0 {
		return docSel{}
	}
	return docSel{start: start.ref(), so: so, end: end.ref(), eo: eo, caret: caret.ref(), caretAt: caretAt, upstream: upstream, last: last.ref()}
}

// noteSelection sets *at, a selection to paint, to s, the page to be
// drawn again if what it shows of it changes.
func (p *Page) noteSelection(at *docSel, s docSel) {
	if s == *at {
		return
	}
	if s.shows() || at.shows() {
		p.changed()
	}
	*at = s
}

// caretHolder is the element the caret is drawn in the editing host of,
// where the keys go: the focused element, or the body of the document
// whose window has focus, in design mode; for a view, of its own
// document alone.
func (p *Page) caretHolder() Node {
	if f := p.Focused(); !f.IsZero() || !p.view {
		return p.keyTarget()
	}
	if p.focusFrame == p.root {
		return p.bodyOf(p.root)
	}
	return Node{}
}

// docSelection is what layout paints of the document's selection: the
// selected bytes of each text node in it, the <br>s it has and the
// starts and ends of elements before the last of it that shows, or its caret where it is
// collapsed in the focused editing host of a focused window; nil if
// nothing.
func (p *Page) docSelection() *layout.DocSelection {
	ds := p.selected()
	if ds == nil || ds.Texts == nil {
		return ds
	}
	d, s := p.doc, p.docSel
	if !p.alive(s.last) {
		clear(ds.Ends)
		clear(ds.Starts)
		return ds
	}
	for a := s.last; a != 0; a = d.Parent(a) {
		delete(ds.Ends, a)
	}
	stop := nodeAfter(d, s.end)
	if d.IsElement(s.end) {
		if c := childAt(d, s.end, s.eo); c != 0 {
			stop = c
		}
	}
	for r := nodeAfter(d, s.last); r != 0 && r != stop; r = next(d, r) {
		delete(ds.Ends, r)
		delete(ds.Starts, r)
	}
	return ds
}

// nodeAfter is the node after n and what it holds in tree order, or zero.
func nodeAfter(d *dom.Document, n dom.Ref) dom.Ref {
	for ; n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

// selected is docSelection before it leaves out the ends past the last
// of the selection that shows: none while a focused text field holds
// the selection, as one that is elsewhere does not.
func (p *Page) selected() *layout.DocSelection {
	s := p.docSel
	d := p.doc
	if f := p.Focused(); !s.shows() || !p.alive(s.start) || !p.alive(s.end) || f.IsTextField() && !f.selectionAway() {
		return nil
	}
	if s.start == s.end && s.so == s.eo {
		c := p.node(s.caret)
		if !p.alive(s.caret) || d.Blurred || c.EditingHost().IsZero() || c.EditingHost() != p.caretHolder() {
			return nil
		}
		ds := &layout.DocSelection{Caret: s.caret, Upstream: s.upstream}
		switch {
		case d.Kind(s.caret) == dom.KindText:
			ds.CaretAt = int32(byteAtUnit(d.Data(s.caret), s.caretAt))
		case p.atomic(s.caret):
			ds.CaretAt = int32(min(s.caretAt, 1))
		}
		return ds
	}
	ds := &layout.DocSelection{Texts: map[dom.Ref][2]int32{}, Ends: map[dom.Ref]bool{}, Starts: map[dom.Ref]bool{}}
	ends := map[dom.Ref]bool{}
	for a := s.end; a != 0; a = d.Parent(a) {
		ends[a] = true
	}
	text := func(n dom.Ref, a, b int) {
		data := d.Data(n)
		lo, hi := byteAtUnit(data, a), len(data)
		if b >= 0 {
			hi = byteAtUnit(data, b)
		}
		if lo < hi {
			ds.Texts[n] = [2]int32{int32(lo), int32(hi)}
		}
	}
	// all adds what node n has, all of it in the selection.
	all := func(n dom.Ref) {
		for r := n; r != 0; r = nextNode(d, r, n) {
			switch {
			case d.Kind(r) == dom.KindText:
				text(r, 0, -1)
			case d.IsHTML(r, dom.TagBr):
				ds.Texts[r] = [2]int32{0, 1}
			}
			if d.IsElement(r) {
				ds.Ends[r], ds.Starts[r] = true, true
			}
		}
	}
	var n, parent dom.Ref
	if d.Kind(s.start) == dom.KindText {
		if s.start == s.end {
			text(s.start, s.so, s.eo)
			return ds
		}
		text(s.start, s.so, -1)
		n, parent = d.Next(s.start), d.Parent(s.start)
	} else {
		n, parent = childAt(d, s.start, s.so), s.start
	}
	stop := dom.Ref(0)
	if parent == s.end {
		stop = childAt(d, s.end, s.eo)
	}
	for steps := 0; steps < 1<<22; steps++ {
		switch {
		case n == 0:
			if parent == s.end || parent == 0 {
				return ds
			}
			ds.Ends[parent] = true
			n, parent = d.Next(parent), d.Parent(parent)
			if parent == s.end {
				stop = childAt(d, s.end, s.eo)
			}
			continue
		case parent == s.end && n == stop:
			return ds
		case n == s.end && d.Kind(n) == dom.KindText:
			text(n, 0, s.eo)
			return ds
		case ends[n]:
			ds.Starts[n] = true
			parent, n = n, d.FirstChild(n)
			if parent == s.end {
				stop = childAt(d, s.end, s.eo)
			}
			continue
		}
		all(n)
		n = d.Next(n)
	}
	return ds
}

// selectable is document selection ds without the text and <br>s
// user-select: none keeps from being selected, which the styles of the
// tree as laid out say.
func (p *Page) selectable(ds *layout.DocSelection) *layout.DocSelection {
	if ds != nil {
		for n := range ds.Texts {
			if p.unselectable(n) {
				delete(ds.Texts, n)
			}
		}
	}
	return ds
}

// unselectable reports whether user-select: none keeps text or <br> n
// from being selected, outside editable content, so that its selection
// is not painted. It reads the tree as it is, flattened or not.
func (p *Page) unselectable(n dom.Ref) bool {
	e := p.doc.Parent(n)
	r := p.styleOf(e)
	if r == 0 || style.Get(p.mem, r).X(p.mem).Paint.Flags&style.UserSelectNone == 0 {
		return false
	}
	return !p.contentEditable(e)
}

// childAt is the child of n at index i, or zero past its last.
func childAt(d *dom.Document, n dom.Ref, i int) dom.Ref {
	c := d.FirstChild(n)
	for ; c != 0 && i > 0; i-- {
		c = d.Next(c)
	}
	return c
}

// alive reports whether node n is still in the document.
func (p *Page) alive(n dom.Ref) bool {
	return n != 0 && p.node(n).IsConnected()
}
