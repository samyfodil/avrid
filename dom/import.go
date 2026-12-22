package dom

import "slices"

// Import makes in d a detached copy of node n of document src, without its
// children: an element's name, attributes, is value, custom states and,
// for an input or text area, its value, checkedness and dirtiness, as
// Blink's CloneNonAttributePropertiesFrom has them, a text node's,
// comment's or processing instruction's data, a doctype's name and
// identifiers, and a document an empty fragment.
func (d *Document) Import(src *Document, n Ref) Ref {
	switch src.Kind(n) {
	case KindElement:
		var name []byte
		if src.u32(n+offLen) != 0 {
			name = src.Name(n)
		}
		c := d.NewElement(src.NS(n), src.Tag(n), name)
		attrs := src.Attrs(n)
		for i := range attrs {
			a := &attrs[i]
			var ext uint32
			if a.Ext != 0 {
				ext = d.AttrExt(a.NS, src.AttrURL(a), src.AttrPrefix(a), src.AttrName(a))
			}
			d.AddAttrExt(c, a.NS, ext, src.AttrName(a), src.AttrValue(a))
		}
		if v, ok := src.isValues[n]; ok {
			d.SetIsValue(c, v.v, v.has)
		}
		if s := src.states[n]; len(s) > 0 {
			if d.states == nil {
				d.states = map[Ref][]string{}
			}
			d.states[c] = slices.Clone(s)
		}
		if vn := src.valueNode(n); vn != 0 {
			d.storeValue(c, src.Data(vn))
		}
		if src.isInput(n) || src.isTextarea(n) {
			bits := uint8(ctlValueDirty)
			if src.isInput(n) {
				bits |= ctlExplicit | ctlChecked | ctlCheckDirty | ctlIndeterminate
			}
			p := (*uint8)(d.ptr(c + offKind))
			*p = *p&^bits | src.u8(n+offKind)&bits
		}
		*(*uint8)(d.ptr(c + offFlags)) |= src.u8(n+offFlags) & defined
		d.SetFlags(c, src.Flags(n))
		return c
	case KindText:
		c := d.NewText(src.Data(n))
		d.SetFlags(c, src.Flags(n))
		return c
	case KindComment:
		return d.NewComment(src.Data(n))
	case KindPI:
		return d.NewPI(src.PITarget(n), src.Data(n))
	case KindDoctype:
		pub, sys := src.DoctypeIDs(n)
		return d.NewDoctype(src.Data(n), pub, sys)
	}
	return d.NewFragment()
}
