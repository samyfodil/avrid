package page

import (
	"encoding/json"
	"slices"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// FormAssociate makes element n a form-associated custom element, as a
// definition whose formAssociated is true does to the elements it upgrades
// or makes: listed, labelable, submittable and resettable.
func (n Node) FormAssociate() {
	if n.Type() == ElementNode && !n.p.doc.FormAssociated(n.ref()) {
		n.p.doc.FormAssociate(n.ref())
		n.p.attrChanged(n.ref(), "value")
	}
}

// FormAssociated reports whether n is a form-associated custom element.
func (n Node) FormAssociated() bool {
	return n.Type() == ElementNode && n.p.doc.FormAssociated(n.ref())
}

// faceValue is the submission value the ElementInternals of a
// form-associated custom element gave it: entries of their own names if
// list, else one entry, which the element's name names, and the files of
// the entries.
type faceValue struct {
	entries []FormEntry
	files   []File
	list    bool
}

// SetFormValue gives form-associated custom element n its submission
// value, as ElementInternals' setFormValue does: entries, of their own
// names, if list (a FormData), else entries[0], a string or file, which n
// submits under its name; none if entries is empty and list unset.
func (n Node) SetFormValue(entries []FormEntry, list bool) {
	if !n.FormAssociated() {
		return
	}
	r := n.ref()
	if len(entries) == 0 && !list {
		delete(n.p.faceValues, r)
		return
	}
	if !list {
		entries = entries[:1]
	}
	v := &faceValue{list: list, entries: make([]FormEntry, len(entries))}
	for _, e := range entries {
		if e.File != nil {
			v.files = append(v.files, *e.File)
		}
	}
	k := 0
	for i, e := range entries {
		e.Control = Node{}
		if e.File != nil {
			e.File = &v.files[k]
			e.Value = e.File.Name
			k++
		}
		v.entries[i] = e
	}
	if n.p.faceValues == nil {
		n.p.faceValues = map[dom.Ref]*faceValue{}
	}
	n.p.faceValues[r] = v
}

// FaceFiles are the files of form-associated custom element n's
// submission value, in its order, those of the entries it submits.
func (n Node) FaceFiles() []File {
	if !n.FormAssociated() {
		return nil
	}
	if v := n.p.faceValues[n.ref()]; v != nil {
		return v.files
	}
	return nil
}

// faceEntries appends to out the entries form-associated custom element c
// of name name submits, as HTML's entry construction algorithm for it
// has them: its value's entries if it is a list, else its value under its
// name if it has one.
func (p *Page) faceEntries(c Node, name string, out []FormEntry) []FormEntry {
	v := p.faceValues[c.ref()]
	if v == nil || !v.list && name == "" {
		return out
	}
	for _, e := range v.entries {
		if !v.list {
			e.Name = name
		}
		e.Control = c
		out = append(out, e)
	}
	return out
}

// SetFaceValidity gives form-associated custom element n the validity
// states v and validation message msg, as ElementInternals' setValidity
// does.
func (n Node) SetFaceValidity(v css.Validity, msg string) {
	if !n.FormAssociated() {
		return
	}
	n.p.doc.SetFaceValidity(n.ref(), uint16(v), msg)
	n.p.attrChanged(n.ref(), "value")
}

// SetCustomStates gives element n the custom states of its
// ElementInternals' CustomStateSet, which :state() matches.
func (n Node) SetCustomStates(states []string) {
	if n.Type() != ElementNode {
		return
	}
	n.p.doc.SetCustomStates(n.ref(), states)
	n.p.attrChanged(n.ref(), "class")
}

// A FaceState is the form owner of a form-associated custom element and
// whether it is disabled, which its formAssociatedCallback and
// formDisabledCallback follow.
type FaceState struct {
	Element, Form Node
	Disabled      bool
}

// FaceStates are the form-associated custom elements of the document's
// page, those in the document first, in tree order, with their form owners
// and whether each is disabled. If detached is not zero, those in its tree
// have the form owner and disabledness they would have were it taken out
// of its parent, as a node is before it moves.
func (p *Page) FaceStates(detached Node) []FaceState {
	d := p.doc
	refs := d.FormAssociatedElements(nil)
	if len(refs) == 0 {
		return nil
	}
	ns := make([]Node, len(refs))
	for i, r := range refs {
		ns[i] = p.node(r)
	}
	slices.SortStableFunc(ns, func(a, b Node) int {
		switch ca, cb := a.IsConnected(), b.IsConnected(); {
		case ca != cb:
			if ca {
				return -1
			}
			return 1
		case a.Precedes(b):
			return -1
		case b.Precedes(a):
			return 1
		}
		return 0
	})
	out := make([]FaceState, 0, len(ns))
	for _, n := range ns {
		r := n.ref()
		s := FaceState{Element: n}
		if !detached.IsZero() && (r == detached.ref() || detached.Contains(n)) {
			s.Form, s.Disabled = p.detachedFace(r, detached.ref())
		} else {
			s.Form, s.Disabled = n.FormOwner(), css.Disabled(d, r)
		}
		out = append(out, s)
	}
	return out
}

// detachedFace is the form owner of element r, in the tree of top, and
// whether it is disabled, were top taken out of its parent: out of a
// document, its form attribute names nothing, and it belongs to its
// nearest ancestor form, as HTML's reset the form owner has it.
func (p *Page) detachedFace(r, top dom.Ref) (Node, bool) {
	d := p.doc
	var form Node
	for a := r; a != top; {
		a = d.Parent(a)
		if d.IsHTML(a, dom.TagForm) {
			form = p.node(a)
			break
		}
	}
	if has(d, r, "disabled") {
		return form, true
	}
	child := r
	for a := r; a != top; child = a {
		a = d.Parent(a)
		if d.IsHTML(a, dom.TagFieldset) && has(d, a, "disabled") {
			if d.IsHTML(child, dom.TagLegend) && firstLegend(d, a) == child {
				continue
			}
			return form, true
		}
	}
	return form, false
}

func has(d *dom.Document, r dom.Ref, name string) bool {
	_, ok := d.Attr(r, name)
	return ok
}

func firstLegend(d *dom.Document, fieldset dom.Ref) dom.Ref {
	for c := d.FirstChild(fieldset); c != 0; c = d.Next(c) {
		if d.IsHTML(c, dom.TagLegend) {
			return c
		}
	}
	return 0
}

// OnFaceReset sets fn to be called with each form-associated custom
// element a form resets, for its formResetCallback.
func (p *Page) OnFaceReset(fn func(n Node)) { p.onFaceReset = fn }

// SetInternalsAria sets, or takes away if !ok, the value of role or ARIA
// attribute name that element n's ElementInternals gives it, which the
// accessibility tree reads where n has no such attribute of its own.
func (n Node) SetInternalsAria(name, v string, ok bool) {
	if n.Type() != ElementNode {
		return
	}
	r := n.ref()
	m := n.p.internalsAria[r]
	if !ok {
		delete(m, name)
		return
	}
	if m == nil {
		if n.p.internalsAria == nil {
			n.p.internalsAria = map[dom.Ref]map[string]string{}
		}
		m = map[string]string{}
		n.p.internalsAria[r] = m
	}
	m[name] = v
}

// ariaAttr is element n's role or ARIA attribute name, or else the value
// its ElementInternals gives it, as Blink's AXObject reads them.
func (n Node) ariaAttr(name string) (string, bool) {
	if v, ok := n.Attr(name); ok {
		return v, true
	}
	v, ok := n.p.internalsAria[n.ref()][name]
	return v, ok
}

// SetFaceState keeps st as the state of form-associated custom element n
// a session history entry keeps, as Blink's ElementInternals'
// SaveFormControlState makes it of its submission value and state.
func (n Node) SetFaceState(st []string) {
	if !n.FormAssociated() {
		return
	}
	if n.p.faceStates == nil {
		n.p.faceStates = map[dom.Ref][]string{}
	}
	n.p.faceStates[n.ref()] = st
}

// SavedFormState keeps state, the state of the document's form controls
// FormState gave, for RestoreFormState and TakeFaceState, if it keeps
// none yet.
func (p *Page) SavedFormState(state []byte) {
	if p.savedForm != nil || len(state) == 0 {
		return
	}
	var s formState
	if json.Unmarshal(state, &s) == nil {
		p.savedForm = s
	}
}

// TakeFaceState takes the next state kept of form-associated custom
// element n's form, name and type, nil if none, as Blink's
// RestoreControlStateOnUpgrade does as a definition upgrades it.
func (n Node) TakeFaceState() []string {
	p := n.p
	if p.savedForm == nil || !n.FormAssociated() || !n.IsConnected() || !n.savesState() {
		return nil
	}
	keys := formKeys{p: p}
	for _, c := range p.stateful() {
		keys.key(c)
	}
	m := p.savedForm[keys.key(n)]
	k := n.stateKey()
	if len(m[k]) == 0 {
		return nil
	}
	st := m[k][0]
	m[k] = m[k][1:]
	return st
}

// OnFaceRestore sets fn to be called with each form-associated custom
// element whose state RestoreFormState restores, and the state.
func (p *Page) OnFaceRestore(fn func(n Node, st []string)) { p.onFaceRestore = fn }

// focusWithin reports whether the focused element is n or in it.
func (n Node) focusWithin() bool {
	for f := n.p.Focused(); !f.IsZero(); f = f.Parent() {
		if f == n {
			return true
		}
	}
	return false
}
