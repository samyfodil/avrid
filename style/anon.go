package style

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// tableParent reports whether boxes of display d take only table parts as
// children, so that others are wrapped.
func tableParent(d Display) bool {
	return d == DisplayTable || d == DisplayInlineTable || d == DisplayRow ||
		d == DisplayRowGroup || d == DisplayHeaderGroup || d == DisplayFooterGroup
}

// anonymous wraps the children of element n, whose style is at ref, that
// are misplaced for its display in anonymous table boxes (CSS 2.1 section
// 17.2.1): table parts outside a table in a table, content in a table or
// row group in a row, and content in a row in a cell. Anonymous boxes are
// elements without a namespace, as pseudo-elements are, and inherit from n.
func (c *computer) anonymous(n dom.Ref, ref pagemem.Ref) {
	d := c.doc
	pd := c.style(ref).Display
	wrap := DisplayTable
	switch pd {
	case DisplayTable, DisplayInlineTable, DisplayRowGroup, DisplayHeaderGroup, DisplayFooterGroup:
		wrap = DisplayRow
	case DisplayRow:
		wrap = DisplayCell
	case DisplayInline:
		wrap = DisplayInlineTable
	case DisplayColumn, DisplayColumnGroup:
		return
	}
	inTable := tableParent(pd)
	// fits reports whether child k belongs in n as it is; neutral ones go
	// with the run around them.
	fits := func(k dom.Ref) (fit, neutral bool) {
		switch d.Kind(k) {
		case dom.KindElement:
		case dom.KindText:
			if blank(d.Data(k)) {
				return false, true
			}
			return !inTable, false
		default:
			return false, true
		}
		s := c.style(d.Aux(k))
		cd := s.Display
		switch {
		case cd == DisplayNone:
			return false, true
		case inTable && (s.Position == PosAbsolute || s.Position == PosFixed):
			return false, true
		case pd == DisplayTable || pd == DisplayInlineTable:
			return cd.TablePart() && cd != DisplayCell, false
		case pd == DisplayRow:
			return cd == DisplayCell, false
		case inTable:
			return cd == DisplayRow, false
		}
		return !cd.TablePart(), false
	}
	for k := d.FirstChild(n); k != 0; {
		if fit, neutral := fits(k); fit || neutral {
			k = d.Next(k)
			continue
		}
		last := k
		for m := d.Next(k); m != 0; m = d.Next(m) {
			fit, neutral := fits(m)
			if fit {
				break
			}
			if !neutral {
				last = m
			}
		}
		after := d.Next(last)
		s := inherit(c.style(ref))
		s.Display, s.Border = wrap, [4]float32{}
		aref := c.intern(&s)
		a := d.NewElement(dom.NSNone, dom.TagNone, nil)
		d.SetAux(a, aref)
		d.InsertBefore(n, a, k)
		for m := k; ; {
			next := d.Next(m)
			d.Remove(m)
			d.Append(a, m)
			if m == last {
				break
			}
			m = next
		}
		c.anonymous(a, aref)
		k = after
	}
}

func blank(b []byte) bool {
	for _, ch := range b {
		if ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' && ch != '\f' {
			return false
		}
	}
	return true
}

// Ungenerate undoes the changes Compute makes to d's tree, so that it can
// style d again: elements of display: contents come back, generated content
// goes, and anonymous table boxes and first letters give their children
// back.
func Ungenerate(d *dom.Document) {
	d.Hold(true)
	defer d.Hold(false)
	d.Rewrap()
	following := func(n dom.Ref, into bool) dom.Ref {
		if into {
			if k := d.FirstChild(n); k != 0 {
				return k
			}
		}
		for n != 0 && n != d.Root {
			if k := d.Next(n); k != 0 {
				return k
			}
			n = d.Parent(n)
		}
		return 0
	}
	for n := d.FirstChild(d.Root); n != 0; {
		if !css.IsPseudo(d, n) {
			n = following(n, true)
			continue
		}
		next := following(n, false)
		if name := d.Name(n); len(name) == 0 || string(name) == string(firstLetterName) {
			first, p := d.FirstChild(n), d.Parent(n)
			for k := first; k != 0; {
				kn := d.Next(k)
				d.Remove(k)
				d.InsertBefore(p, k, n)
				k = kn
			}
			if first != 0 {
				next = first
			}
		}
		d.Remove(n)
		n = next
	}
	d.Rejoin()
}
