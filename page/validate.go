package page

import (
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// WillValidate reports whether element n is a candidate for constraint
// validation.
func (n Node) WillValidate() bool {
	return n.Type() == ElementNode && css.WillValidate(n.p.doc, n.ref())
}

// Validity is the validity states element n suffers from.
func (n Node) Validity() css.Validity {
	if n.Type() != ElementNode {
		return 0
	}
	return css.ValidityOf(n.p.doc, n.ref())
}

// ValidationMessage is the message Chrome shows for invalid element n,
// "" if it is valid or no candidate for constraint validation.
func (n Node) ValidationMessage() string {
	if n.Type() != ElementNode {
		return ""
	}
	return css.ValidationMessage(n.p.doc, n.ref())
}

// SetCustomValidity gives listed element n a custom error of message msg,
// its line breaks made line feeds, or takes it away if msg is empty.
func (n Node) SetCustomValidity(msg string) {
	if n.Type() != ElementNode || !n.listed() {
		return
	}
	msg = strings.ReplaceAll(msg, "\r\n", "\n")
	msg = strings.ReplaceAll(msg, "\r", "\n")
	if n.p.doc.CustomValidity(n.ref()) == msg {
		return
	}
	n.p.doc.SetCustomValidity(n.ref(), msg)
	n.p.attrChanged(n.ref(), "value")
}

// CheckValidity checks element n's constraints, as checkValidity does: of
// a form, those of its submittable elements, firing invalid at each that
// is invalid; of a listed element, its own. It reports whether all were
// met.
func (n Node) CheckValidity() bool {
	if n.Type() != ElementNode {
		return true
	}
	if n.p.doc.IsHTML(n.ref(), dom.TagForm) {
		return n.p.checkForm(n, nil)
	}
	return n.checkValidity(nil)
}

// ReportValidity checks element n's constraints as CheckValidity does
// and, as reportValidity does, focuses the first invalid element no
// listener of its invalid event canceled it for, if it can take focus.
func (n Node) ReportValidity() bool {
	if n.Type() != ElementNode {
		return true
	}
	if n.p.doc.IsHTML(n.ref(), dom.TagForm) {
		return n.p.validateInteractively(n)
	}
	var unhandled []Node
	ok := n.checkValidity(&unhandled)
	if !ok && len(unhandled) > 0 && (!n.FormAssociated() || n.validationAnchor().Focusable()) {
		n.showValidation()
	}
	return ok
}

// checkValidity fires invalid at element n if it is a candidate for
// constraint validation that is invalid, adding it to unhandled if no
// listener canceled the event and it is still connected, as Blink's
// ListedElement does.
func (n Node) checkValidity(unhandled *[]Node) bool {
	d := n.p.doc
	if !css.WillValidate(d, n.ref()) || css.ValidityOf(d, n.ref()) == 0 {
		return true
	}
	if n.Dispatch(&Event{Type: "invalid", Cancelable: true, Trusted: true}) && unhandled != nil && n.IsConnected() {
		*unhandled = append(*unhandled, n)
	}
	return false
}

// checkForm checks the constraints of form f's submittable elements, as
// Blink's CheckInvalidControlsAndCollectUnhandled does, reporting whether
// all were met.
func (p *Page) checkForm(f Node, unhandled *[]Node) bool {
	d := p.doc
	els := append([]dom.Ref(nil), p.formElements(f)...)
	invalid := 0
	for _, r := range els {
		if p.formOwner(r) != f.ref() || d.IsHTML(r, dom.TagFieldset) || d.IsHTML(r, dom.TagOutput) || d.IsHTML(r, dom.TagObject) {
			continue
		}
		if !p.node(r).checkValidity(unhandled) && p.formOwner(r) == f.ref() {
			invalid++
		}
	}
	return invalid == 0
}

// validateInteractively checks form f's constraints and, if one is not
// met, focuses the first element that is invalid and can take focus, as
// Chrome does before it submits a form and for reportValidity.
func (p *Page) validateInteractively(f Node) bool {
	var unhandled []Node
	if p.checkForm(f, &unhandled) {
		return true
	}
	for _, n := range unhandled {
		a := n.validationAnchor()
		if _, _, _, _, ok := a.Bounds(); ok && a.Focusable() {
			n.showValidation()
			break
		}
	}
	return false
}

// showValidation focuses element n's validation anchor, where Chrome
// shows its validation message.
func (n Node) showValidation() { n.validationAnchor().Focus() }

// validationAnchor is where element n's validation message shows, as
// Blink's ValidationAnchor has it: the element its ElementInternals'
// setValidity gave, or n.
func (n Node) validationAnchor() Node {
	if a := n.p.doc.FaceAnchor(n.ref()); a != 0 {
		return n.p.node(a)
	}
	return n
}

// SetValidators gives the page what checks pattern attributes and URLs,
// which a script engine answers: pattern whether value matches regular
// expression pattern as a whole with the v flag, and whether pattern is
// valid; absoluteURL whether v parses as an absolute URL.
func (p *Page) SetValidators(pattern func(pattern, value []byte) (match, valid bool), absoluteURL func(v []byte) bool) {
	p.doc.Pattern, p.doc.AbsoluteURL = pattern, absoluteURL
}
