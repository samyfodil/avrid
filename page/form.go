package page

import (
	"hash/maphash"
	"math/rand/v2"
	"net/url"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// FormOwner is the form listed element n belongs to: the form its form
// attribute names, else the form it is in; zero if none.
func (n Node) FormOwner() Node {
	if n.Type() != ElementNode || !n.listed() {
		return Node{}
	}
	if f := n.p.formOwner(n.ref()); f != 0 {
		return n.p.node(f)
	}
	return Node{}
}

// formOwner is the form listed element r belongs to, as FormOwner has it,
// 0 if none.
func (p *Page) formOwner(r dom.Ref) dom.Ref {
	d := p.doc
	if id, ok := d.Attr(r, "form"); ok && p.connected(r) {
		// The first element of the id in its tree, a shadow tree's if it is
		// in one.
		if f := p.byIDInTree(r, string(id)); f != 0 && d.IsHTML(f, dom.TagForm) {
			return f
		}
		return 0
	}
	return ancestorForm(d, r)
}

// ancestorForm is the nearest form element element r is in, 0 if none.
func ancestorForm(d *dom.Document, r dom.Ref) dom.Ref {
	for a := d.Parent(r); a != 0; a = d.Parent(a) {
		if d.IsHTML(a, dom.TagForm) {
			return a
		}
	}
	return 0
}

// listed reports whether element n is one a form lists.
func (n Node) listed() bool { return listed(n.p.doc, n.ref()) }

func listed(d *dom.Document, r dom.Ref) bool {
	return d.IsHTML(r, dom.TagInput) || d.IsHTML(r, dom.TagButton) || d.IsHTML(r, dom.TagSelect) ||
		d.IsHTML(r, dom.TagTextarea) || d.IsHTML(r, dom.TagFieldset) || d.IsHTML(r, dom.TagOutput) || d.IsHTML(r, dom.TagObject) ||
		d.FormAssociated(r)
}

// InputType is input n's type, lower case, "text" if it names none it
// knows.
func (n Node) InputType() string {
	t, _ := n.Attr("type")
	t = strings.ToLower(strings.TrimSpace(t))
	switch t {
	case "hidden", "search", "tel", "url", "email", "password", "date", "month", "week", "time", "datetime-local",
		"number", "range", "color", "checkbox", "radio", "file", "submit", "image", "reset", "button":
		return t
	}
	return "text"
}

// isResetButton reports whether n is a button that resets its form: a
// button or input of type reset.
func (n Node) isResetButton() bool {
	d := n.p.doc
	switch {
	case d.IsHTML(n.ref(), dom.TagButton):
		t, _ := n.Attr("type")
		return strings.EqualFold(strings.TrimSpace(t), "reset")
	case d.IsHTML(n.ref(), dom.TagInput):
		return d.TypeOf(n.ref()) == dom.InputReset
	}
	return false
}

// Reset resets form f, as its reset() does: a reset event goes first,
// and unless it is canceled, each of its controls takes its default
// value, checkedness and selectedness again.
func (f Node) Reset() {
	p := f.p
	if !f.node() || !p.doc.IsHTML(f.ref(), dom.TagForm) {
		return
	}
	if !f.Dispatch(&Event{Type: "reset", Bubbles: true, Cancelable: true, Trusted: true}) {
		return
	}
	var faces []Node
	for _, r := range append([]dom.Ref(nil), p.formElements(f)...) {
		if p.doc.FormAssociated(r) {
			faces = append(faces, p.node(r))
			continue
		}
		p.doc.ResetControl(r)
		p.attrChanged(r, "value")
	}
	if p.onFaceReset != nil {
		for _, n := range faces {
			p.onFaceReset(n)
		}
	}
}

// Checked reports input n's checkedness.
func (n Node) Checked() bool {
	return n.node() && n.p.doc.IsHTML(n.ref(), dom.TagInput) && n.p.doc.Checked(n.ref())
}

// SetChecked sets input n's checkedness, as a script setting its checked
// does.
func (n Node) SetChecked(on bool) {
	if n.node() && n.p.doc.IsHTML(n.ref(), dom.TagInput) {
		n.setChecked(on)
	}
}

// Indeterminate reports whether input n is indeterminate.
func (n Node) Indeterminate() bool {
	return n.node() && n.p.doc.IsHTML(n.ref(), dom.TagInput) && n.p.doc.Indeterminate(n.ref())
}

// SetIndeterminate sets whether input n is indeterminate.
func (n Node) SetIndeterminate(on bool) {
	if n.node() && n.p.doc.IsHTML(n.ref(), dom.TagInput) {
		n.p.doc.SetIndeterminate(n.ref(), on)
		n.p.attrChanged(n.ref(), "checked")
	}
}

// IsSubmitButton reports whether n is a button that submits its form: a
// button whose type is submit, or none it knows without a commandfor, or
// an input of type submit or image.
func (n Node) IsSubmitButton() bool {
	d := n.p.doc
	switch {
	case d.IsHTML(n.ref(), dom.TagButton):
		t, _ := n.Attr("type")
		t = strings.ToLower(strings.TrimSpace(t))
		return t == "submit" || t != "reset" && t != "button" && !n.HasAttr("commandfor")
	case d.IsHTML(n.ref(), dom.TagInput):
		t := n.InputType()
		return t == "submit" || t == "image"
	}
	return false
}

// formCache is the elements of form f as the document was at version,
// and of a form of many, a chained hash index of their ids and names:
// heads has the first entry of each hash, entries are in tree order.
type formCache struct {
	f       Node
	version uint64
	refs    []dom.Ref
	heads   map[uint64]int32
	entries []nameEntry
}

// nameEntry is the element of index el, and the next entry of its
// hash's chain, -1 if none.
type nameEntry struct{ el, next int32 }

// manyControls is the number of elements past which a form's are looked
// up by name in an index rather than one by one.
const manyControls = 64

// formElements are the elements of form f's elements collection, in tree
// order: the listed elements of its tree whose form owner it is, but
// image buttons. They stay valid until the document changes.
func (p *Page) formElements(f Node) []dom.Ref {
	p.ungenerate()
	d := p.doc
	c := &p.forms
	if c.f == f && c.version == d.Version() {
		return c.refs
	}
	refs := c.refs[:0]
	top := f.ref()
	for d.Parent(top) != 0 {
		top = d.Parent(top)
	}
	for r := top; r != 0; r = nextNode(d, r, top) {
		if !listed(d, r) || p.formOwner(r) != f.ref() {
			continue
		}
		if t, _ := d.Attr(r, "type"); d.IsHTML(r, dom.TagInput) && strings.EqualFold(strings.TrimSpace(string(t)), "image") {
			continue
		}
		refs = append(refs, r)
	}
	clear(c.heads)
	*c = formCache{f, d.Version(), refs, c.heads, c.entries[:0]}
	return refs
}

// controlsNamed appends to out form f's elements named name by their id
// or name, in tree order.
func (p *Page) controlsNamed(f Node, name string, out []Node) []Node {
	d := p.doc
	refs := p.formElements(f)
	if len(refs) <= manyControls {
		for _, r := range refs {
			if namedBy(d, r, name) {
				out = append(out, p.node(r))
			}
		}
		return out
	}
	c := &p.forms
	if len(c.entries) == 0 {
		if c.heads == nil {
			c.heads = map[uint64]int32{}
		}
		add := func(i int, v []byte) {
			if len(v) == 0 {
				return
			}
			h := maphash.Bytes(formSeed, v)
			next, ok := c.heads[h]
			if !ok {
				next = -1
			}
			c.heads[h] = int32(len(c.entries))
			c.entries = append(c.entries, nameEntry{int32(i), next})
		}
		for i := len(refs) - 1; i >= 0; i-- {
			id, _ := d.Attr(refs[i], "id")
			nm, _ := d.Attr(refs[i], "name")
			add(i, id)
			if string(nm) != string(id) {
				add(i, nm)
			}
		}
	}
	last := int32(-1)
	e, ok := c.heads[maphash.String(formSeed, name)]
	for ; ok && e >= 0; e = c.entries[e].next {
		if i := c.entries[e].el; i != last && namedBy(d, refs[i], name) {
			out = append(out, p.node(refs[i]))
			last = i
		}
	}
	return out
}

var formSeed = maphash.MakeSeed()

// FormLength is the number of form f's elements (HTMLFormElement's
// length).
func (p *Page) FormLength(f Node) int { return len(p.formElements(f)) }

// FormElement is form f's element i (HTMLFormElement's indexed getter).
func (p *Page) FormElement(f Node, i int) (Node, bool) {
	refs := p.formElements(f)
	if i < 0 || i >= len(refs) {
		return Node{}, false
	}
	return p.node(refs[i]), true
}

// FormControlsNamed appends to out form f's elements named name by their
// id or name, in tree order, as its elements collection names them.
func (p *Page) FormControlsNamed(f Node, name string, out []Node) []Node {
	if !p.mayNameInForm(f, name) {
		return out
	}
	return p.controlsNamed(f, name, out)
}

// FormControlsNames appends to out the names form f's elements collection
// has: each element's id and then its name, in tree order, each once.
func (p *Page) FormControlsNames(f Node, out []string) []string {
	d := p.doc
	seen := map[string]bool{}
	for _, r := range p.formElements(f) {
		id, _ := d.Attr(r, "id")
		nm, _ := d.Attr(r, "name")
		for _, v := range [...][]byte{id, nm} {
			if len(v) > 0 && !seen[string(v)] {
				seen[string(v)] = true
				out = append(out, string(v))
			}
		}
	}
	return out
}

// FormNamed appends to out the elements form f's named getter finds for
// name, in tree order: its elements of the id or name, or if there are
// none the img elements of the form of the id or name (HTML's "past names
// map" aside).
func (p *Page) FormNamed(f Node, name string, out []Node) []Node {
	if !p.mayNameInForm(f, name) {
		return out
	}
	d := p.doc
	start := len(out)
	if out = p.controlsNamed(f, name, out); len(out) > start {
		return out
	}
	for r := f.ref(); r != 0; r = nextNode(d, r, f.ref()) {
		if d.IsHTML(r, dom.TagImg) && namedBy(d, r, name) && ancestorForm(d, r) == f.ref() {
			out = append(out, p.node(r))
		}
	}
	return out
}

// mayNameInForm reports whether an element of form f's tree may give it
// name, which an element of the document gives it only if the document
// counts it.
func (p *Page) mayNameInForm(f Node, name string) bool {
	return name != "" && (!p.connected(f.ref()) || p.doc.HasFormName(name))
}

// namedBy reports whether element r's id or name is name.
func namedBy(d *dom.Document, r dom.Ref, name string) bool {
	id, _ := d.Attr(r, "id")
	nm, _ := d.Attr(r, "name")
	return string(id) == name || string(nm) == name
}

// FormOf is the form element n belongs to: a listed element's form owner,
// an img element's nearest ancestor form, else zero.
func (n Node) FormOf() Node {
	if n.IsZero() || n.Type() != ElementNode {
		return Node{}
	}
	if n.p.doc.IsHTML(n.ref(), dom.TagImg) {
		if f := ancestorForm(n.p.doc, n.ref()); f != 0 {
			return n.p.node(f)
		}
		return Node{}
	}
	return n.FormOwner()
}

// controls are the elements form f lists, in tree order.
func (p *Page) controls(f Node) []Node {
	var out []Node
	d := p.doc
	top := f.ref()
	for d.Parent(top) != 0 {
		top = d.Parent(top)
	}
	for r := top; r != 0; r = nextNode(d, r, top) {
		if d.Kind(r) != dom.KindElement {
			continue
		}
		if n := p.node(r); n.listed() && n.FormOwner() == f {
			out = append(out, n)
		}
	}
	return out
}

// defaultButton is form f's first submit button, or zero.
func (p *Page) defaultButton(f Node) Node {
	for _, c := range p.controls(f) {
		if c.IsSubmitButton() {
			return c
		}
	}
	return Node{}
}

// implicitSubmit submits the form of text input t as pressing Enter in it
// does: by clicking the form's default button, or if it has none, by
// submitting it when t is the only field that blocks that.
func (p *Page) implicitSubmit(t Node) {
	f := t.FormOwner()
	if f.IsZero() {
		return
	}
	if b := p.defaultButton(f); !b.IsZero() {
		if !css.Disabled(p.doc, b.ref()) {
			p.activate(b, &Event{Type: "click", Bubbles: true, Cancelable: true, Trusted: true})
		}
		return
	}
	blocking := 0
	for _, c := range p.controls(f) {
		if p.doc.IsHTML(c.ref(), dom.TagInput) {
			switch c.InputType() {
			case "text", "search", "url", "tel", "email", "password", "date", "month", "week", "time", "datetime-local", "number":
				blocking++
			}
		}
	}
	if blocking == 1 {
		p.submit(f, Node{}, true, true)
	}
}

// Submit submits form n as submitter (zero: the form itself) does. With
// event, as a button or requestSubmit does, a submit event goes first,
// which may cancel it; form.submit() fires none. The page then goes, by
// OnNavigate, to the form's action with its data as the query, or with
// the post method by OnPost, with its data as the body, encoded as its
// enctype names.
func (n Node) Submit(submitter Node, event bool) {
	if n.Type() == ElementNode && n.p.doc.IsHTML(n.ref(), dom.TagForm) {
		n.p.submit(n, submitter, event, false)
	}
}

// submit submits form f as submitter s does, as Submit, user set when the
// user's own action submits it, with no script running.
func (p *Page) submit(f, s Node, event, user bool) {
	if !f.node() || !p.connectedAnywhere(f.ref()) || p.constructing[f.ref()] {
		return
	}
	if event {
		for _, r := range p.formElements(f) {
			if p.doc.IsHTML(r, dom.TagInput) || p.doc.IsHTML(r, dom.TagSelect) || p.doc.IsHTML(r, dom.TagTextarea) {
				p.doc.ForceUserValidity(r)
			}
		}
		p.attrChanged(f.ref(), "value")
	}
	if event && !f.HasAttr("novalidate") && (s.IsZero() || !s.HasAttr("formnovalidate")) && !p.validateInteractively(f) {
		return
	}
	if event && !f.Dispatch(&Event{Type: "submit", Bubbles: true, Cancelable: true, Trusted: true, RelatedTarget: s}) {
		return
	}
	entries, ok := p.entryList(f, s, user)
	if !ok {
		return
	}
	attr := func(form, own string) string {
		if !s.IsZero() && !p.doc.IsHTML(s.ref(), dom.TagForm) {
			if v, ok := s.Attr(form); ok {
				return v
			}
		}
		v, _ := f.Attr(own)
		return v
	}
	method := strings.ToLower(strings.TrimSpace(attr("formmethod", "method")))
	target, ok := "", false
	if !s.IsZero() && !p.doc.IsHTML(s.ref(), dom.TagForm) {
		target, ok = s.Attr("formtarget")
	}
	if !ok {
		if target, ok = f.Attr("target"); !ok {
			target = p.baseTarget(f.ref())
		}
	}
	if method == "dialog" {
		p.submitDialog(f, s)
		return
	}
	if method == "post" && p.onPost == nil || method != "post" && p.onNavigate == nil {
		return
	}
	// No action is the document's URL, not its base, as HTML has it.
	action := strings.TrimSpace(attr("formaction", "action"))
	base := p.baseOf(f.ref())
	if action == "" {
		base, action = nil, "about:blank"
		if !p.inFrame(p.shadowTop(f.ref())) {
			action = p.DocumentURL()
		}
	}
	var u *url.URL
	var err error
	if base != nil {
		u, err = base.Parse(action)
	} else {
		u, err = url.Parse(action)
	}
	if err != nil {
		return
	}
	switch u.Scheme {
	case "http", "https", "file", "ftp", "data":
	default:
		return
	}
	from := f
	if !s.IsZero() {
		from = s
	}
	if method != "post" {
		u.RawQuery = urlencoded(entries)
		u.ForceQuery = true
		p.onNavigate(from, u.String(), target)
		return
	}
	switch strings.ToLower(strings.TrimSpace(attr("formenctype", "enctype"))) {
	case "multipart/form-data":
		boundary := formBoundary()
		p.onPost(from, u.String(), target, "multipart/form-data; boundary="+boundary, multipart(entries, boundary))
	case "text/plain":
		p.onPost(from, u.String(), target, "text/plain", plain(entries))
	default:
		p.onPost(from, u.String(), target, "application/x-www-form-urlencoded", []byte(urlencoded(entries)))
	}
}

// OnPost sets fn to be called with where a form that posts sends a
// navigable, the target it names, its submitter (the form itself when it
// has none), and the body it sends there, of content type typ.
func (p *Page) OnPost(fn func(from Node, url, target, typ string, body []byte)) { p.onPost = fn }

// A FormEntry is a name and value a form submits: Value, or File, if
// set, whose name Value is. Control is the control it is of, zero for one
// a script made; a file input's files are its entries in order.
type FormEntry struct {
	Name, Value string
	File        *File
	Control     Node
}

// formData is the entries form f submits as submitter s: the names and
// values of its controls that have names and are not disabled, and of
// those with a dirname, their directionality.
func (p *Page) formData(f, s Node) []FormEntry {
	var out []FormEntry
	d := p.doc
	for _, c := range p.controls(f) {
		name, _ := c.Attr("name")
		r := c.ref()
		if css.Disabled(d, r) || inDatalist(c) {
			continue
		}
		isInput := d.IsHTML(r, dom.TagInput)
		typ := ""
		if isInput {
			typ = c.InputType()
		}
		if c.IsSubmitButton() || d.IsHTML(r, dom.TagButton) || typ == "reset" || typ == "button" {
			if c != s {
				continue
			}
			if typ == "image" {
				if name != "" {
					name += "."
				}
				out = append(out, FormEntry{Name: name + "x", Value: "0", Control: c}, FormEntry{Name: name + "y", Value: "0", Control: c})
				continue
			}
		}
		if d.FormAssociated(r) {
			out = p.faceEntries(c, name, out)
			continue
		}
		if name == "" {
			continue
		}
		switch {
		case d.IsHTML(r, dom.TagSelect):
			for _, o := range selectedOptions(c) {
				out = append(out, FormEntry{Name: name, Value: optionValue(o), Control: c})
			}
		case d.IsHTML(r, dom.TagTextarea):
			out = append(out, FormEntry{Name: name, Value: c.ControlValue(), Control: c})
		case isInput && (typ == "checkbox" || typ == "radio"):
			if d.Checked(r) {
				v, ok := c.Attr("value")
				if !ok {
					v = "on"
				}
				out = append(out, FormEntry{Name: name, Value: v, Control: c})
			}
		case isInput && typ == "file":
			fs, _ := c.Files()
			if len(fs) == 0 {
				out = append(out, FormEntry{Name: name, File: &File{Type: "application/octet-stream"}, Control: c})
			}
			for i := range fs {
				out = append(out, FormEntry{Name: name, Value: fs[i].Name, File: &fs[i], Control: c})
			}
		case isInput && typ == "hidden" && strings.EqualFold(name, "_charset_"):
			out = append(out, FormEntry{Name: name, Value: "UTF-8", Control: c})
		case isInput && typ != "image":
			out = append(out, FormEntry{Name: name, Value: c.ControlValue(), Control: c})
		case d.IsHTML(r, dom.TagButton):
			v, _ := c.Attr("value")
			out = append(out, FormEntry{Name: name, Value: v, Control: c})
		}
		if dn, ok := c.Attr("dirname"); ok && dn != "" && css.ValueDirected(d, r) {
			out = append(out, FormEntry{Name: dn, Value: css.Directionality(d, r), Control: c})
		}
	}
	return out
}

// entryList is the entry list form f makes for submitter s, as HTML's
// constructing the entry list does: one a formdata event, fired by
// OnFormData's function as the user's action if user is set, may change.
// ok is false while f is making one already.
func (p *Page) entryList(f, s Node, user bool) (entries []FormEntry, ok bool) {
	entries, ok = f.StartEntries(s)
	if !ok || p.onFormData == nil {
		f.EndEntries()
		return entries, ok
	}
	defer f.EndEntries()
	return p.onFormData(f, entries, user), true
}

// StartEntries begins the entry list of form n for submitter s, zero for
// none, as a script making a FormData of it does: it is n's entries, for
// a formdata event to change until EndEntries. ok is false while n is
// making one already.
func (n Node) StartEntries(s Node) (entries []FormEntry, ok bool) {
	p := n.p
	r := n.ref()
	if p.constructing[r] {
		return nil, false
	}
	if p.constructing == nil {
		p.constructing = map[dom.Ref]bool{}
	}
	p.constructing[r] = true
	return p.formData(n, s), true
}

// EndEntries ends the entry list form n is making.
func (n Node) EndEntries() { delete(n.p.constructing, n.ref()) }

// OnFormData sets fn to be called with each form whose entry list it
// makes as it submits, and the entries: fn fires the formdata event that
// may change them, as the user's own action if user is set, and gives
// them back.
func (p *Page) OnFormData(fn func(form Node, entries []FormEntry, user bool) []FormEntry) {
	p.onFormData = fn
}

func inDatalist(n Node) bool {
	for a := n.Parent(); !a.IsZero(); a = a.Parent() {
		if a.Type() == ElementNode && a.LocalName() == "datalist" {
			return true
		}
	}
	return false
}

// selectedOptions are the options select s submits: those selected and
// not disabled.
func selectedOptions(s Node) []Node {
	d := s.p.doc
	var out []Node
	d.EachOption(s.ref(), func(o dom.Ref) {
		if d.Selected(o) && !d.OptionDisabled(o) {
			out = append(out, s.p.node(o))
		}
	})
	return out
}

func optionValue(o Node) string {
	if v, ok := o.Attr("value"); ok {
		return v
	}
	return strings.Join(strings.Fields(o.Text()), " ")
}

// urlencoded serializes entries as application/x-www-form-urlencoded:
// spaces as +, and the bytes other than ASCII letters, digits and *-._
// percent-encoded; newlines become CRLF first.
func urlencoded(entries []FormEntry) string {
	var b strings.Builder
	enc := func(s string) {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
		s = strings.ReplaceAll(s, "\n", "\r\n")
		for i := 0; i < len(s); i++ {
			c := s[i]
			switch {
			case c == ' ':
				b.WriteByte('+')
			case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '*' || c == '-' || c == '.' || c == '_':
				b.WriteByte(c)
			default:
				b.WriteByte('%')
				b.WriteByte("0123456789ABCDEF"[c>>4])
				b.WriteByte("0123456789ABCDEF"[c&15])
			}
		}
	}
	for i, e := range entries {
		if i > 0 {
			b.WriteByte('&')
		}
		enc(e.Name)
		b.WriteByte('=')
		enc(e.Value)
	}
	return b.String()
}

// plain serializes entries as text/plain: name=value lines ended by
// CRLF.
func plain(entries []FormEntry) []byte {
	var b []byte
	for _, e := range entries {
		b = append(append(append(append(b, e.Name...), '='), e.Value...), "\r\n"...)
	}
	return b
}

// formBoundary is a multipart boundary as Chrome makes them.
func formBoundary() string {
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b := []byte("----WebKitFormBoundary")
	for range 16 {
		b = append(b, chars[rand.IntN(len(chars))])
	}
	return string(b)
}

// multipart serializes entries as multipart/form-data parted by
// boundary, names and file names escaped as Chrome escapes them, a file
// picked in a folder named by its path from it, as FormData::
// EncodeMultiPartFormData names it.
func multipart(entries []FormEntry, boundary string) []byte {
	esc := strings.NewReplacer("\n", "%0A", "\r", "%0D", `"`, "%22")
	var b []byte
	for _, e := range entries {
		b = append(b, "--"+boundary+"\r\nContent-Disposition: form-data; name=\""+esc.Replace(e.Name)+"\""...)
		if e.File != nil {
			typ := e.File.Type
			if typ == "" {
				typ = "application/octet-stream"
			}
			name := e.File.Name
			if e.File.RelativePath != "" {
				name = e.File.RelativePath
			}
			b = append(b, "; filename=\""+esc.Replace(name)+"\"\r\nContent-Type: "+typ+"\r\n\r\n"...)
			b = append(b, e.File.Data...)
		} else {
			v := strings.ReplaceAll(strings.ReplaceAll(e.Value, "\r\n", "\n"), "\r", "\n")
			b = append(b, "\r\n\r\n"+strings.ReplaceAll(v, "\n", "\r\n")...)
		}
		b = append(b, "\r\n"...)
	}
	return append(b, "--"+boundary+"--\r\n"...)
}

// IsContentEditable reports whether element n's content is editable by
// its contenteditable attribute or its nearest ancestor's that has one,
// as isContentEditable has it.
func (n Node) IsContentEditable() bool { return n.node() && n.p.contentEditable(n.ref()) }

// contentEditable is IsContentEditable for node r in the tree as it is,
// flattened or not.
func (p *Page) contentEditable(r dom.Ref) bool {
	d := p.doc
	for e := r; e != 0 && d.IsElement(e); e = d.Parent(e) {
		if v, ok := d.Attr(e, "contenteditable"); ok {
			switch strings.ToLower(strings.TrimSpace(string(v))) {
			case "", "true", "plaintext-only":
				return true
			case "false":
				return false
			}
		}
	}
	return p.designing(r)
}

// designing reports whether the document node n is in, the page's or a
// frame's, is in design mode.
func (p *Page) designing(n dom.Ref) bool {
	return len(p.designDocs) > 0 && p.designDocs[p.shadowTop(n)]
}
