package html

import "github.com/samyfodil/avrid/dom"

// The DOM work that runs while parsing a customizable select: when an option
// finishes parsing and is its select's selected option, its children are
// cloned into the select's selectedcontent elements.

// removed runs when e leaves the stack of open elements.
func (p *parser) removed(e *open) {
	p.count(e, -1)
	if p.selectedContent && e.is(dom.TagOption) {
		p.optionDone(e.n)
	}
}

func (p *parser) optionDone(opt dom.Ref) {
	d := p.doc
	sel := d.Parent(opt)
	for sel != 0 && !d.IsHTML(sel, dom.TagSelect) {
		sel = d.Parent(sel)
	}
	if sel == 0 {
		return
	}
	if _, multiple := d.Attr(sel, "multiple"); multiple || d.SelectedOption(sel) != opt {
		return
	}
	for n := next(d, sel, sel); n != 0; n = next(d, n, sel) {
		if !d.IsHTML(n, dom.TagSelectedcontent) || contains(d, opt, n) {
			continue
		}
		for c := d.FirstChild(n); c != 0; c = d.FirstChild(n) {
			d.Remove(c)
		}
		for c := d.FirstChild(opt); c != 0; c = d.Next(c) {
			if cl := cloneTree(d, c); cl != 0 {
				d.Append(n, cl)
			}
		}
	}
}

// contains reports whether n is an inclusive descendant of root. Misnested
// markup can put a selectedcontent inside the option it would copy, and
// copying an option into itself doubles it on every pass.
func contains(d *dom.Document, root, n dom.Ref) bool {
	for ; n != 0; n = d.Parent(n) {
		if n == root {
			return true
		}
	}
	return false
}

// next is the node after n in tree order within root, or 0.
func next(d *dom.Document, n, root dom.Ref) dom.Ref {
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for n != root {
		if s := d.Next(n); s != 0 {
			return s
		}
		n = d.Parent(n)
	}
	return 0
}

// cloneTree deep-copies n, leaving out the elements a selectedcontent never
// shows (scripts, frames, embedded content).
func cloneTree(d *dom.Document, n dom.Ref) dom.Ref {
	switch d.Kind(n) {
	case dom.KindText:
		return d.NewText(d.Data(n))
	case dom.KindComment:
		return d.NewComment(d.Data(n))
	case dom.KindElement:
	default:
		return 0
	}
	if d.NS(n) == dom.NSHTML || d.NS(n) == dom.NSSVG {
		switch d.Tag(n) {
		case dom.TagScript:
			return 0
		case dom.TagFrame, dom.TagIframe, dom.TagEmbed, dom.TagObject:
			if d.NS(n) == dom.NSHTML {
				return 0
			}
		}
	}
	c := d.Clone(n)
	for k := d.FirstChild(n); k != 0; k = d.Next(k) {
		if kc := cloneTree(d, k); kc != 0 {
			d.Append(c, kc)
		}
	}
	return c
}
