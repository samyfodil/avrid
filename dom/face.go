package dom

import "slices"

// faceState is what a form-associated custom element keeps outside page
// memory: the validity flags and message its ElementInternals' setValidity
// gave it.
type faceState struct {
	validity uint16
	message  string
	// form and disabled are its form owner and disabledness as its
	// callbacks were last told.
	form     Ref
	disabled bool
}

// FormAssociate marks element n as a form-associated custom element.
func (d *Document) FormAssociate(n Ref) {
	if d.faces == nil {
		d.faces = map[Ref]*faceState{}
	}
	if d.faces[n] == nil {
		d.faces[n] = &faceState{}
		// Its name is a control's now, which forms look up.
		d.namesStale = true
		d.valueChanged(n)
	}
}

// FormAssociated reports whether element n is a form-associated custom
// element.
func (d *Document) FormAssociated(n Ref) bool { return d.faces[n] != nil }

// EachFace calls f with each of the document's form-associated custom
// elements, in no order, and the form owner and disabledness it keeps for
// it, which f may change.
func (d *Document) EachFace(f func(n Ref, form *Ref, disabled *bool)) {
	for n, s := range d.faces {
		f(n, &s.form, &s.disabled)
	}
}

// SetFaceValidity sets the validity flags and message of form-associated
// custom element n.
func (d *Document) SetFaceValidity(n Ref, flags uint16, msg string) {
	if s := d.faces[n]; s != nil {
		s.validity, s.message = flags, msg
		d.valueChanged(n)
	}
}

// FaceValidity is the validity flags and message setValidity gave
// form-associated custom element n.
func (d *Document) FaceValidity(n Ref) (uint16, string) {
	if s := d.faces[n]; s != nil {
		return s.validity, s.message
	}
	return 0, ""
}

// SetCustomStates sets element n's custom states, for :state(). An element
// need not be form-associated to have them.
func (d *Document) SetCustomStates(n Ref, states []string) {
	if d.states == nil {
		d.states = map[Ref][]string{}
	}
	// Styles read the states as they read a control's value.
	d.valueChanged(n)
	if len(states) == 0 {
		delete(d.states, n)
		return
	}
	d.states[n] = slices.Clone(states)
}

// HasCustomState reports whether element n's custom states hold state.
func (d *Document) HasCustomState(n Ref, state []byte) bool {
	for _, s := range d.states[n] {
		if s == string(state) {
			return true
		}
	}
	return false
}
