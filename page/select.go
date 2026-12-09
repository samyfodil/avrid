package page

import "github.com/samyfodil/avrid/dom"

// optionsCache is a select's options, and those of them selected, as of a
// version of its document.
type optionsCache struct {
	s        Node
	version  uint64
	all, sel []dom.Ref
}

func (p *Page) options(s Node, selected bool) []dom.Ref {
	c := &p.opts
	if d := p.doc; c.s != s || c.version != d.Version() {
		c.s, c.version, c.all, c.sel = s, d.Version(), c.all[:0], c.sel[:0]
		d.EachOption(s.ref(), func(o dom.Ref) {
			c.all = append(c.all, o)
			if d.Selected(o) {
				c.sel = append(c.sel, o)
			}
		})
	}
	if selected {
		return c.sel
	}
	return c.all
}

// SelectLength is the number of select s's options, or of those selected.
func (p *Page) SelectLength(s Node, selected bool) int { return len(p.options(s, selected)) }

// SelectItem is select s's option i, or its selected option i.
func (p *Page) SelectItem(s Node, selected bool, i int) (Node, bool) {
	os := p.options(s, selected)
	if i < 0 || i >= len(os) {
		return Node{}, false
	}
	return p.node(os[i]), true
}

// SelectNamed is the first of select s's options, or of those selected,
// whose id or name is name, as HTMLCollection's namedItem finds it.
func (p *Page) SelectNamed(s Node, selected bool, name string) (Node, bool) {
	if name == "" {
		return Node{}, false
	}
	for _, o := range p.options(s, selected) {
		if namedBy(p.doc, o, name) {
			return p.node(o), true
		}
	}
	return Node{}, false
}

// SelectNames appends to out the names of select s's options, or of those
// selected, an HTMLCollection lists: each one's id and then its name, in
// tree order, each once.
func (p *Page) SelectNames(s Node, selected bool, out []string) []string {
	d := p.doc
	start := len(out)
	add := func(v []byte) {
		if len(v) == 0 {
			return
		}
		for _, n := range out[start:] {
			if n == string(v) {
				return
			}
		}
		out = append(out, string(v))
	}
	for _, o := range p.options(s, selected) {
		id, _ := d.Attr(o, "id")
		add(id)
		name, _ := d.Attr(o, "name")
		add(name)
	}
	return out
}

// Selected reports option n's selectedness.
func (n Node) Selected() bool { return n.p.doc.Selected(n.ref()) }

// SetSelected sets option n's selectedness, as a script setting its
// selected does.
func (n Node) SetSelected(v bool) {
	n.p.doc.SetSelected(n.ref(), v)
	n.p.attrChanged(n.ref(), "selected")
}

// SetSelectedness sets option n's selectedness, as the Option constructor
// does, leaving it not dirty.
func (n Node) SetSelectedness(v bool) {
	n.p.doc.SetSelectedness(n.ref(), v)
	n.p.attrChanged(n.ref(), "selected")
}

// SelectedIndex is the index of select n's first selected option, -1 if
// none is.
func (n Node) SelectedIndex() int { return n.p.doc.SelectedIndex(n.ref()) }

// SetSelectedIndex selects option i of select n alone, none if it has no
// option i, as a script setting its selectedIndex or value does.
func (n Node) SetSelectedIndex(i int) {
	n.p.doc.SetSelectedIndex(n.ref(), i)
	n.p.attrChanged(n.ref(), "selected")
}

// OptionIndex is option n's index among its select's options, 0 if it has
// no select.
func (n Node) OptionIndex() int { return n.p.doc.OptionIndex(n.ref()) }

// OwnerSelect is the select among whose options option n is, zero if
// none.
func (n Node) OwnerSelect() Node {
	if s := n.p.doc.OwnerSelect(n.ref()); s != 0 {
		return n.p.node(s)
	}
	return Node{}
}
