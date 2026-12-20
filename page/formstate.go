package page

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/dom"
)

// A formState is the state of a document's form controls that a session
// history entry keeps: by the key of each control's form, the states of
// its controls of each name and type, in tree order, as Chrome keeps it.
type formState map[string]map[string][][]string

// FormState is the state of the document's form controls that a session
// history entry keeps, for RestoreFormState to give back when the user
// goes back to it, as Chrome keeps it: the value of each input, text area
// and select, whether each check box and radio button is checked, and
// the paths of the files each file input read from the disk, but not of
// password and hidden inputs and of controls autocomplete is off for. It
// is nil if there are none.
func (p *Page) FormState() []byte {
	s := formState{}
	keys := formKeys{p: p}
	for _, c := range p.stateful() {
		k := keys.key(c)
		m := s[k]
		if m == nil {
			m = map[string][][]string{}
			s[k] = m
		}
		m[c.stateKey()] = append(m[c.stateKey()], c.controlState())
	}
	if len(s) == 0 {
		return nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil
	}
	return b
}

// RestoreFormState gives the document's form controls the state state,
// which FormState gave, as Chrome restores it once the page the user went
// back to is parsed: those of each form when its first control comes in
// tree order, a control taking the next state kept of its form, name and
// type, but no control that is disabled or read-only or that the user
// changed already, and with no events.
func (p *Page) RestoreFormState(state []byte) {
	p.SavedFormState(state)
	s := p.savedForm
	if s == nil {
		return
	}
	keys := formKeys{p: p}
	cs := p.stateful()
	byForm := map[Node][]Node{}
	for _, c := range cs {
		if f := c.stateForm(); !f.IsZero() {
			byForm[f] = append(byForm[f], c)
		}
	}
	restore := func(c Node) {
		m := s[keys.key(c)]
		k := c.stateKey()
		if len(m[k]) == 0 {
			return
		}
		st := m[k][0]
		m[k] = m[k][1:]
		if c.FormAssociated() {
			// Blink's IsDirtyControl: one the focus is in.
			if len(st) == 0 || c.Disabled() || c.HasAttr("readonly") || c.focusWithin() {
				return
			}
			if p.onFaceRestore != nil {
				p.onFaceRestore(c, st)
			}
			return
		}
		if len(st) == 0 || c.Disabled() || c.HasAttr("readonly") || p.doc.UserChanged(c.ref()) {
			return
		}
		c.restoreState(st)
	}
	done := map[Node]bool{}
	for _, c := range cs {
		f := c.stateForm()
		switch {
		case f.IsZero():
			restore(c)
		case !done[f]:
			done[f] = true
			for _, fc := range byForm[f] {
				restore(fc)
			}
		}
	}
}

// stateful are the document's form controls whose state a session history
// entry keeps, in tree order.
func (p *Page) stateful() []Node {
	d := p.doc
	var out []Node
	for n := d.Root; n != 0; n = nextNode(d, n, d.Root) {
		if d.IsHTML(n, dom.TagInput) || d.IsHTML(n, dom.TagSelect) || d.IsHTML(n, dom.TagTextarea) || d.FormAssociated(n) {
			if c := p.node(n); c.savesState() {
				out = append(out, c)
			}
		}
	}
	return out
}

// savesState reports whether a session history entry keeps the state of
// control c: not a password or hidden input, nor one autocomplete is off
// for, by its own autocomplete attribute or else its form's.
func (c Node) savesState() bool {
	if c.p.doc.IsHTML(c.ref(), dom.TagInput) {
		switch c.InputType() {
		case "password", "hidden":
			return false
		}
		if a, ok := c.Attr("autocomplete"); ok && a != "" {
			return !strings.EqualFold(a, "off")
		}
	}
	if f := c.FormOwner(); !f.IsZero() {
		a, _ := f.Attr("autocomplete")
		return !strings.EqualFold(a, "off")
	}
	return true
}

// stateForm is the form whose controls' states control c's is kept with:
// its form owner, none for one with a form attribute.
func (c Node) stateForm() Node {
	if c.HasAttr("form") {
		return Node{}
	}
	return c.FormOwner()
}

// stateKey is the name and type of control c, which its state is kept
// under.
func (c Node) stateKey() string {
	name, _ := c.Attr("name")
	d := c.p.doc
	switch {
	case d.IsHTML(c.ref(), dom.TagSelect):
		if c.HasAttr("multiple") {
			return name + "\nselect-multiple"
		}
		return name + "\nselect-one"
	case d.IsHTML(c.ref(), dom.TagTextarea):
		return name + "\ntextarea"
	case d.FormAssociated(c.ref()):
		// Blink's FormControlType of ElementInternals.
		return name + "\n" + c.LocalName()
	}
	return name + "\n" + c.InputType()
}

// controlState is the state of control c a session history entry keeps:
// whether a check box or radio button is checked, the value of a text
// area, or of an input whose value is not its default, the values and
// indexes of the options of a select selected, and the path, name and
// relative path of each file of a file input read from the disk, as
// Blink's File::AppendToControlState keeps them.
func (c Node) controlState() []string {
	d := c.p.doc
	switch {
	case d.IsHTML(c.ref(), dom.TagSelect):
		var st []string
		multiple := c.HasAttr("multiple")
		for i, o := range c.p.options(c, false) {
			if d.Selected(o) {
				st = append(st, c.p.node(o).OptionValue(), strconv.Itoa(i))
				if !multiple {
					break
				}
			}
		}
		return st
	case d.IsHTML(c.ref(), dom.TagTextarea):
		return []string{c.ControlValue()}
	case d.FormAssociated(c.ref()):
		return append([]string{}, c.p.faceStates[c.ref()]...)
	}
	switch c.InputType() {
	case "checkbox", "radio":
		if c.Checked() {
			return []string{"on"}
		}
		return []string{"off"}
	case "file":
		st := []string{}
		files, _ := c.Files()
		for _, f := range files {
			if f.Path != "" {
				st = append(st, f.Path, f.Name, "")
			}
		}
		return st
	}
	v := c.ControlValue()
	if def, _ := c.Attr("value"); v == def {
		return []string{}
	}
	return []string{v}
}

// restoreState gives control c the state st kept.
func (c Node) restoreState(st []string) {
	d := c.p.doc
	switch {
	case d.IsHTML(c.ref(), dom.TagSelect):
		c.restoreSelect(st)
	case d.IsHTML(c.ref(), dom.TagTextarea):
		c.SetValue(st[0])
	default:
		switch c.InputType() {
		case "checkbox", "radio":
			c.SetChecked(st[0] == "on")
		case "file":
			c.restoreFiles(st)
		default:
			c.SetValue(st[0])
		}
	}
}

// restoreFiles gives file input c the files st, triples of a path, a name
// and a relative path, names, as Blink's FileInputType restores them:
// read from the disk again, with no events.
func (c Node) restoreFiles(st []string) {
	open := c.p.opt.OpenFile
	if len(st)%3 != 0 || open == nil {
		return
	}
	var files []File
	for i := 0; i < len(st); i += 3 {
		if f, ok := open(st[i], st[i+1]); ok {
			files = append(files, f)
		}
	}
	c.setFiles(files)
}

// restoreSelect selects the options of select c that st, pairs of an
// option's value and its index, names: the option at that index if its
// value is still that, else the next with that value.
func (c Node) restoreSelect(st []string) {
	p := c.p
	os := p.options(c, false)
	if len(os) == 0 {
		return
	}
	var picked []dom.Ref
	from := 0
	for i := 0; i+1 < len(st); i += 2 {
		v := st[i]
		at, err := strconv.Atoi(st[i+1])
		if err != nil || at < 0 || at >= len(os) || p.node(os[at]).OptionValue() != v {
			at = -1
			for _, r := range [][2]int{{from, len(os)}, {0, from}} {
				for k := r[0]; k < r[1] && at < 0; k++ {
					if p.node(os[k]).OptionValue() == v {
						at = k
					}
				}
			}
		}
		if at < 0 {
			continue
		}
		picked = append(picked, os[at])
		from = at + 1
		if !c.HasAttr("multiple") {
			break
		}
	}
	if len(picked) == 0 && !c.HasAttr("multiple") {
		return
	}
	os = append([]dom.Ref(nil), os...)
	for _, o := range os {
		on := false
		for _, r := range picked {
			on = on || r == o
		}
		if !on && p.doc.Selected(o) {
			p.node(o).SetSelected(false)
		}
	}
	for _, o := range picked {
		p.node(o).SetSelected(true)
	}
}

// formKeys gives each form the key its controls' states are kept under,
// as Chrome's FormKeyGenerator does: its signature and how many forms with
// the same one came before it.
type formKeys struct {
	p    *Page
	keys map[Node]string
	next map[string]int
}

func (k *formKeys) key(c Node) string {
	f := c.stateForm()
	if f.IsZero() {
		return "No owner"
	}
	if s, ok := k.keys[f]; ok {
		return s
	}
	if k.keys == nil {
		k.keys, k.next = map[Node]string{}, map[string]int{}
	}
	sig := k.p.formSignature(f)
	s := sig + " #" + strconv.Itoa(k.next[sig])
	k.next[sig]++
	k.keys[f] = s
	return s
}

// formSignature is what tells form f apart from the document's other
// forms: the URL it submits to without its query, and the names of its
// first two named controls whose state is kept.
func (p *Page) formSignature(f Node) string {
	var b strings.Builder
	if a, ok := f.Attr("action"); ok {
		if base, err := url.Parse(p.BaseURL()); err == nil {
			if u, err := base.Parse(strings.TrimSpace(a)); err == nil {
				u.RawQuery, u.ForceQuery = "", false
				b.WriteString(u.String())
			}
		}
	}
	b.WriteString(" [")
	named := 0
	d := p.doc
	for _, r := range p.formElements(f) {
		c := p.node(r)
		if !(d.IsHTML(r, dom.TagInput) || d.IsHTML(r, dom.TagSelect) || d.IsHTML(r, dom.TagTextarea)) || c.stateForm() != f {
			continue
		}
		if name, _ := c.Attr("name"); name != "" {
			b.WriteString(name)
			b.WriteByte(' ')
			if named++; named == 2 {
				break
			}
		}
	}
	b.WriteByte(']')
	return b.String()
}
