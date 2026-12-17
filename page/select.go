package page

import (
	"slices"
	"strings"

	"github.com/samyfodil/avrid/dom"
)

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
	p, s := n.p, n.p.doc.OwnerSelect(n.ref())
	b := p.listOf(s)
	p.doc.SetSelected(n.ref(), v)
	p.attrChanged(n.ref(), "selected")
	if b != nil {
		_, multiple := p.doc.Attr(s, "multiple")
		p.didSelect(s, b, n, v, !multiple)
	}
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
	p := n.p
	b := p.listOf(n.ref())
	p.doc.SetSelectedIndex(n.ref(), i)
	p.attrChanged(n.ref(), "selected")
	if b != nil {
		var o Node
		if opts := p.options(n, false); i >= 0 && i < len(opts) {
			o = p.node(opts[i])
		}
		p.didSelect(n.ref(), b, o, !o.IsZero(), true)
	}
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

// Choose selects the options of select n in opts, and no others, as a
// user's choice of them does: input and then change fire at n if that
// changed which are selected, as Chrome's HTMLSelectElement dispatches
// them for a user's choice. A select without multiple takes the first of
// opts.
func (n Node) Choose(opts []Node) {
	p := n.p
	was := slices.Clone(p.options(n, true))
	if _, multiple := n.Attr("multiple"); multiple {
		want := map[Node]bool{}
		for _, o := range opts {
			want[o] = true
		}
		for _, r := range slices.Clone(p.options(n, false)) {
			if o := p.node(r); o.Selected() != want[o] {
				o.SetSelected(want[o])
			}
		}
	} else if len(opts) > 0 {
		opts[0].SetSelected(true)
	}
	if slices.Equal(was, p.options(n, true)) {
		return
	}
	n.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true})
	n.fireChange()
}

// OptionLabel is option n's label: its label attribute, or else its text
// with its whitespace stripped and collapsed, as option.label gives it.
func (n Node) OptionLabel() string {
	if v, ok := n.Attr("label"); ok {
		return v
	}
	return strings.Join(strings.FieldsFunc(n.Text(), asciiSpace), " ")
}

// OptionValue is option n's value: its value attribute, or else its text
// with its whitespace stripped and collapsed, as option.value gives it.
func (n Node) OptionValue() string {
	if v, ok := n.Attr("value"); ok {
		return v
	}
	return strings.Join(strings.FieldsFunc(n.Text(), asciiSpace), " ")
}

func asciiSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' }
