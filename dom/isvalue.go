package dom

// isValue is an element's is value, the name of the customized built-in
// element it is to be: none unless has.
type isValue struct {
	v   string
	has bool
}

// IsValue is element n's is value, ok if it has one: the one
// createElement gave it, else its is attribute as it was made, as the
// HTML parser and cloning give it.
func (d *Document) IsValue(n Ref) (v string, ok bool) {
	if e, set := d.isValues[n]; set {
		return e.v, e.has
	}
	a, ok := d.Attr(n, "is")
	return string(a), ok
}

// SetIsValue gives element n the is value v, or none unless has, as
// createElement does.
func (d *Document) SetIsValue(n Ref, v string, has bool) {
	if d.isValues == nil {
		d.isValues = map[Ref]isValue{}
	}
	d.isValues[n] = isValue{v, has}
}

// isChanging keeps element n's is value, its is attribute until now, as
// the attribute of namespace ns named name is about to change.
func (d *Document) isChanging(n Ref, ns Namespace, name []byte) {
	if ns != NSNone || string(name) != "is" {
		return
	}
	if _, set := d.isValues[n]; set {
		return
	}
	v, ok := d.IsValue(n)
	d.SetIsValue(n, v, ok)
}

// IsValueApart reports whether element n has an is value that its
// attributes do not show, which its HTML serialization then writes.
func (d *Document) IsValueApart(n Ref) (string, bool) {
	e, set := d.isValues[n]
	if !set || !e.has {
		return "", false
	}
	if _, ok := d.Attr(n, "is"); ok {
		return "", false
	}
	return e.v, true
}
