package dom

import (
	"bytes"
)

// An input's checkedness, dirty checkedness and indeterminacy, and an
// input's or text area's dirty value flag, which HTML keeps apart from
// their checked and value attributes and children, are bits of the kind
// byte, as an option's selectedness is. The value of one whose value is
// its own, not its value attribute's or its text's, is a text node its
// data field points to, which an element of a known tag otherwise leaves
// unused (its name is its tag's): its parent is the element, but it is
// none of its children, so that layout lays it out as their text and no
// script sees it.
const (
	ctlExplicit      = optExplicit // the checkedness is ctlChecked, not the checked attribute's presence
	ctlChecked       = optSelected
	ctlCheckDirty    = optDirty
	ctlIndeterminate = 0x08
	ctlValueDirty    = 0x10
)

// InputType is an input element's type, as its type attribute names it.
type InputType uint8

const (
	InputText InputType = iota
	InputSearch
	InputTel
	InputURL
	InputEmail
	InputPassword
	InputDate
	InputMonth
	InputWeek
	InputTime
	InputDatetimeLocal
	InputNumber
	InputRange
	InputColor
	InputCheckbox
	InputRadio
	InputFile
	InputSubmit
	InputImage
	InputReset
	InputButton
	InputHidden
)

var inputTypes = [...]string{"text", "search", "tel", "url", "email", "password", "date", "month", "week", "time",
	"datetime-local", "number", "range", "color", "checkbox", "radio", "file", "submit", "image", "reset", "button", "hidden"}

func (t InputType) String() string { return inputTypes[t] }

// TypeOf is input n's type: the one its type attribute names, ASCII
// case-insensitively, else text.
func (d *Document) TypeOf(n Ref) InputType {
	v, ok := d.Attr(n, "type")
	if !ok {
		return InputText
	}
	for i, t := range inputTypes {
		if asciiFold(v, t) {
			return InputType(i)
		}
	}
	return InputText
}

// asciiFold reports whether v is s, ASCII case-insensitively.
func asciiFold(v []byte, s string) bool {
	if len(v) != len(s) {
		return false
	}
	for i := range len(v) {
		c := v[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != s[i] {
			return false
		}
	}
	return true
}

// ValueMode is how an input's value IDL attribute reads and writes.
type ValueMode uint8

const (
	// ModeValue is the value the element keeps.
	ModeValue ValueMode = iota
	// ModeDefault is its value attribute.
	ModeDefault
	// ModeDefaultOn is its value attribute, "on" if it has none.
	ModeDefaultOn
	// ModeFilename is the name of the file picked.
	ModeFilename
)

// Mode is the value mode of input type t.
func (t InputType) Mode() ValueMode {
	switch t {
	case InputHidden, InputSubmit, InputImage, InputReset, InputButton:
		return ModeDefault
	case InputCheckbox, InputRadio:
		return ModeDefaultOn
	case InputFile:
		return ModeFilename
	}
	return ModeValue
}

func (d *Document) isInput(n Ref) bool    { return d.IsHTML(n, TagInput) }
func (d *Document) isTextarea(n Ref) bool { return d.IsHTML(n, TagTextarea) }

// valueNode is the text node holding the value of input or text area n,
// 0 if its value is not its own.
func (d *Document) valueNode(n Ref) Ref {
	if d.Kind(n) != KindElement || d.u32(n+offLen) != 0 || !d.isInput(n) && !d.isTextarea(n) {
		return 0
	}
	return d.u32(n + offData)
}

// storeValue makes v the value of input or text area n.
func (d *Document) storeValue(n Ref, v []byte) {
	vn := d.u32(n + offData)
	l := uint32(len(v))
	if vn == 0 {
		c := max(l, 16)
		vn = d.arena.AllocUninit(NodeSize+c, 8)
		np := d.initNode(vn, KindText, NSNone, TagNone)
		np.parent, np.data, np.extra = n, vn+NodeSize, c
		d.setU32(n+offData, vn)
	} else if d.u32(vn+offExtra) < l {
		c := max(l, 2*d.u32(vn+offExtra))
		d.setU32(vn+offData, d.arena.AllocUninit(c, 1))
		d.setU32(vn+offExtra, c)
	}
	copy(d.Mem.Slice(d.u32(vn+offData), l), v)
	d.setU32(vn+offLen, l)
}

// dropValue makes the value of input or text area n its value
// attribute's or its text's.
func (d *Document) dropValue(n Ref) { d.setU32(n+offData, 0) }

// ValueText is the text node holding text area n's value when it is its
// own, 0 when its text is its value: what layout lays out in it.
func (d *Document) ValueText(n Ref) Ref { return d.valueNode(n) }

// Value is the value of input or text area n, aliasing page memory: an
// input's own value, else its value attribute's, a text area's own,
// else its text, nil for any other element. Of an input not in value
// mode it is its value attribute.
func (d *Document) Value(n Ref) []byte {
	if vn := d.valueNode(n); vn != 0 {
		return d.Data(vn)
	}
	if d.isTextarea(n) {
		return d.childText(n)
	}
	v, _ := d.Attr(n, "value")
	return v
}

// childText is the text of n's text children, aliasing page memory if
// there is one.
func (d *Document) childText(n Ref) []byte {
	var out []byte
	k := 0
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if d.Kind(c) != KindText {
			continue
		}
		if k++; k == 1 {
			out = d.Data(c)
		} else {
			out = append(out[:len(out):len(out)], d.Data(c)...)
		}
	}
	return out
}

// ValueDirty reports whether the value of input or text area n was set by
// a script or the user.
func (d *Document) ValueDirty(n Ref) bool { return d.u8(n+offKind)&ctlValueDirty != 0 }

var valueAttr = []byte("value")

// valueChanged records a change of n's value as one of its value
// attribute, which is what styles read it through.
func (d *Document) valueChanged(n Ref) {
	d.record(Change{Kind: ChangeAttr, Node: n, name: d.arena.Bytes(valueAttr), nameLen: uint32(len(valueAttr))})
}

// setValueKept makes v the value of input or text area n, reporting
// whether it changed, keeping it apart from its value attribute's only if
// they differ or keep is set.
func (d *Document) setValueKept(n Ref, v []byte, keep bool) bool {
	changed := !bytes.Equal(d.Value(n), v)
	if !keep && d.isInput(n) {
		if a, _ := d.Attr(n, "value"); bytes.Equal(a, v) {
			d.dropValue(n)
			if changed {
				d.valueChanged(n)
			}
			return changed
		}
	}
	if changed || d.valueNode(n) == 0 {
		d.storeValue(n, v)
	}
	if changed {
		d.valueChanged(n)
	}
	return changed
}

// SetValue sets the value of input or text area n as a script or the user
// does, sanitized, and makes it dirty, reporting whether it changed. An
// input not in value mode keeps its value in its value attribute, which
// is the caller's to set.
func (d *Document) SetValue(n Ref, v []byte) bool {
	switch {
	case d.isTextarea(n):
		v = normalizeNewlines(v)
	case d.isInput(n) && d.TypeOf(n).Mode() == ModeValue:
		v = d.sanitize(n, d.TypeOf(n), v)
	default:
		return false
	}
	*(*uint8)(d.ptr(n + offKind)) |= ctlValueDirty
	changed := d.setValueKept(n, v, true)
	d.setUserEdit(n, false)
	return changed
}

// EditValue sets the value of text field n as the user's editing does,
// making it dirty, reporting whether it changed: an input's newlines
// taken out but its text otherwise kept as typed, which ScriptValue
// sanitizes, as Chrome keeps a field's text apart from its value.
func (d *Document) EditValue(n Ref, v []byte) bool {
	switch {
	case d.isTextarea(n):
		v = normalizeNewlines(v)
	case d.isInput(n) && d.TypeOf(n).Mode() == ModeValue:
		v = stripNewlines(v)
	default:
		return false
	}
	*(*uint8)(d.ptr(n + offKind)) |= ctlValueDirty
	changed := d.setValueKept(n, v, true)
	d.setUserEdit(n, true)
	d.UserEdited(n)
	return changed
}

// valUserEdit, in the kind byte of an input's or text area's value node,
// says the user made its last change.
const valUserEdit = 0x80

func (d *Document) setUserEdit(n Ref, on bool) {
	if vn := d.valueNode(n); vn != 0 {
		p := (*uint8)(d.ptr(vn + offKind))
		if on {
			*p |= valUserEdit
		} else {
			*p &^= valUserEdit
		}
	}
}

// LastEditByUser reports whether the user made the last change to the
// value of input or text area n, which may then be too long or short.
func (d *Document) LastEditByUser(n Ref) bool {
	vn := d.valueNode(n)
	return vn != 0 && d.u8(vn+offKind)&valUserEdit != 0
}

// ctlState is what a listed element keeps outside page memory: the
// message setCustomValidity gave it, whether a file input has files, and
// how far the user interacted with it, as Blink's InteractedState counts:
// 1 once the user changed it, 2 once it then lost focus or fired change;
// force is set by trying to submit its form.
type ctlState struct {
	custom string
	files  bool
	user   uint8
	force  bool
}

func (d *Document) setCtl(n Ref, f func(*ctlState)) {
	if d.ctl == nil {
		d.ctl = map[Ref]ctlState{}
	}
	s := d.ctl[n]
	f(&s)
	if s == (ctlState{}) {
		delete(d.ctl, n)
		return
	}
	d.ctl[n] = s
}

// SetCustomValidity sets the message of element n's custom error, none if
// it is empty.
func (d *Document) SetCustomValidity(n Ref, msg string) {
	d.setCtl(n, func(s *ctlState) { s.custom = msg })
}

// CustomValidity is the message of element n's custom error, "" if it has
// none.
func (d *Document) CustomValidity(n Ref) string { return d.ctl[n].custom }

// UserEdited notes that the user changed control n, which then matches
// :user-valid or :user-invalid once it loses focus or fires change.
func (d *Document) UserEdited(n Ref) {
	if d.ctl[n].user == 0 {
		d.setCtl(n, func(s *ctlState) { s.user = 1 })
	}
}

// UserBlurred notes that control n lost focus or fired change, reporting
// whether it starts matching :user-valid or :user-invalid.
func (d *Document) UserBlurred(n Ref) bool {
	if d.ctl[n].user != 1 {
		return false
	}
	d.setCtl(n, func(s *ctlState) { s.user = 2 })
	return true
}

// ForceUserValidity makes control n match :user-valid or :user-invalid,
// as trying to submit its form does.
func (d *Document) ForceUserValidity(n Ref) {
	d.setCtl(n, func(s *ctlState) { s.force = true })
}

// UserInteracted reports whether control n matches :user-valid or
// :user-invalid, as it is valid or not.
func (d *Document) UserInteracted(n Ref) bool {
	s := d.ctl[n]
	return s.user == 2 || s.force
}

// SetHasFiles sets whether file input n has files picked.
func (d *Document) SetHasFiles(n Ref, on bool) {
	d.setCtl(n, func(s *ctlState) { s.files = on })
}

// HasFiles reports whether file input n has files picked.
func (d *Document) HasFiles(n Ref) bool { return d.ctl[n].files }

// ScriptValue is the value of input or text area n as scripts read it:
// an input's in value mode sanitized, a text area's with its newlines
// normalized, an input's value attribute in another mode.
func (d *Document) ScriptValue(n Ref) []byte {
	v := d.Value(n)
	switch {
	case d.isTextarea(n):
		return normalizeNewlines(v)
	case d.isInput(n) && d.TypeOf(n).Mode() == ModeValue && d.ValueDirty(n):
		return d.sanitize(n, d.TypeOf(n), v)
	}
	return v
}

// normalizeNewlines replaces each CR LF pair and each lone CR in v with an
// LF.
func normalizeNewlines(v []byte) []byte {
	if bytes.IndexByte(v, '\r') < 0 {
		return v
	}
	out := make([]byte, 0, len(v))
	for i := 0; i < len(v); i++ {
		if v[i] == '\r' {
			out = append(out, '\n')
			if i+1 < len(v) && v[i+1] == '\n' {
				i++
			}
			continue
		}
		out = append(out, v[i])
	}
	return out
}

// resanitize sanitizes input n's value again, as a change of what its
// sanitization reads does.
func (d *Document) resanitize(n Ref) {
	t := d.TypeOf(n)
	if t.Mode() != ModeValue {
		return
	}
	v := d.Value(n)
	if s := d.sanitize(n, t, v); !bytes.Equal(s, v) || d.ValueDirty(n) {
		d.setValueKept(n, s, d.ValueDirty(n))
	}
}

// Checked reports input n's checkedness.
func (d *Document) Checked(n Ref) bool {
	if b := d.u8(n + offKind); b&ctlExplicit != 0 {
		return b&ctlChecked != 0
	}
	_, ok := d.Attr(n, "checked")
	return ok
}

var checkedAttr = []byte("checked")

// setCheckedness sets input n's checkedness, recording a change of it as
// one of its checked attribute.
func (d *Document) setCheckedness(n Ref, v bool) {
	was := d.Checked(n)
	p := (*uint8)(d.ptr(n + offKind))
	*p = *p&^ctlChecked | ctlExplicit
	if v {
		*p |= ctlChecked
	}
	if was != v {
		d.record(Change{Kind: ChangeAttr, Node: n, name: d.arena.Bytes(checkedAttr), nameLen: uint32(len(checkedAttr))})
	}
}

// SetChecked sets input n's checkedness as a script or the user does,
// making it dirty, and takes the other radio buttons of its group's if it
// checks one, as Blink's setChecked does.
func (d *Document) SetChecked(n Ref, v bool) {
	*(*uint8)(d.ptr(n + offKind)) |= ctlCheckDirty
	if d.Checked(n) == v {
		return
	}
	d.setCheckedness(n, v)
	if v {
		d.uncheckOthers(n, true)
	}
}

// Indeterminate reports whether checkbox n is indeterminate, as its
// indeterminate IDL attribute sets it.
func (d *Document) Indeterminate(n Ref) bool { return d.u8(n+offKind)&ctlIndeterminate != 0 }

// SetIndeterminate sets whether input n is indeterminate.
func (d *Document) SetIndeterminate(n Ref, v bool) {
	if d.Indeterminate(n) == v {
		return
	}
	p := (*uint8)(d.ptr(n + offKind))
	*p ^= ctlIndeterminate
	d.record(Change{Kind: ChangeAttr, Node: n, name: d.arena.Bytes(checkedAttr), nameLen: uint32(len(checkedAttr))})
}

// IsShadowRoot reports whether fragment n is a shadow root.
func (d *Document) isShadowRoot(n Ref) bool {
	return d.Kind(n) == KindFragment && d.u32(n+offExtra) != 0
}

// treeTop is the top of the tree n is in: the document, a shadow root, or
// the root of a tree outside the document.
func (d *Document) treeTop(n Ref) Ref {
	for p := d.Parent(n); p != 0; p = d.Parent(n) {
		n = p
	}
	return n
}

// connected reports whether n is in the document, or a shadow tree of it.
func (d *Document) connected(n Ref) bool {
	for {
		t := d.treeTop(n)
		if t == d.Root {
			return true
		}
		if !d.isShadowRoot(t) {
			return false
		}
		n = d.u32(t + offExtra)
	}
}

// FormOwner is the form listed element n belongs to: the one its form
// attribute names in its tree if it is connected, else the form it is in;
// 0 if none.
func (d *Document) FormOwner(n Ref) Ref {
	if id, ok := d.Attr(n, "form"); ok && d.connected(n) {
		top := d.treeTop(n)
		for k := d.FirstChild(top); k != 0; k = nextIn(d, k, top) {
			if v, ok := d.Attr(k, "id"); ok && d.Kind(k) == KindElement && bytes.Equal(v, id) {
				if d.IsHTML(k, TagForm) {
					return k
				}
				return 0
			}
		}
		return 0
	}
	for a := d.Parent(n); a != 0; a = d.Parent(a) {
		if d.IsHTML(a, TagForm) {
			return a
		}
	}
	return 0
}

// radioGroup is the scope of input n's radio button group, its form or
// else the top of its tree, and its name; top is 0 if n is in no group: a
// radio button with a name, which has a form or is connected, as Blink
// groups them, or, if loose, is in any tree, as Blink groups those whose
// checkedness is set.
func (d *Document) radioGroup(n Ref, loose bool) (form, top Ref, name []byte) {
	if !d.isInput(n) || d.TypeOf(n) != InputRadio {
		return 0, 0, nil
	}
	name, _ = d.Attr(n, "name")
	if len(name) == 0 {
		return 0, 0, nil
	}
	if form = d.FormOwner(n); form != 0 {
		return form, d.treeTop(form), name
	}
	if !loose && !d.connected(n) {
		return 0, 0, nil
	}
	return 0, d.treeTop(n), name
}

// uncheckOthers takes the checkedness of the radio buttons of checked
// input n's group but n, as Blink's RadioButtonGroup does when one is
// checked, loose as radioGroup has it. It walks the tree the group is in.
func (d *Document) uncheckOthers(n Ref, loose bool) {
	if d.held != 0 || !d.Checked(n) {
		return
	}
	form, top, name := d.radioGroup(n, loose)
	if top == 0 {
		return
	}
	for k := d.FirstChild(top); k != 0; k = nextIn(d, k, top) {
		if k == n || !d.isInput(k) || !d.Checked(k) {
			continue
		}
		if v, _ := d.Attr(k, "name"); !bytes.Equal(v, name) || d.TypeOf(k) != InputRadio {
			continue
		}
		if f := d.FormOwner(k); f == form {
			*(*uint8)(d.ptr(k + offKind)) |= ctlCheckDirty
			d.setCheckedness(k, false)
		}
	}
}

// mayHoldInputs reports whether siblings first to last may be or hold
// input elements.
func (d *Document) mayHoldInputs(first, last Ref) bool {
	for n := first; n != 0; n = d.Next(n) {
		if d.Kind(n) == KindElement && (d.isInput(n) || d.hasInputs && d.FirstChild(n) != 0) {
			return true
		}
		if n == last {
			break
		}
	}
	return false
}

// inputsEntering takes the checkedness of the radio buttons whose groups
// the checked ones among siblings first to last joined, the last of them
// in tree order keeping its own, as they join one by one in Blink.
func (d *Document) inputsEntering(first, last Ref) {
	if d.held != 0 || !d.mayHoldInputs(first, last) {
		return
	}
	var checked []Ref
	for n := first; n != 0; n = d.Next(n) {
		for k := n; k != 0; k = nextIn(d, k, n) {
			if d.isInput(k) && d.Checked(k) && d.TypeOf(k) == InputRadio {
				checked = append(checked, k)
			}
		}
		if n == last {
			break
		}
	}
	for i := len(checked) - 1; i >= 0; i-- {
		d.uncheckOthers(checked[i], false)
	}
}

// inputAttrsSet settles input n once the parser gave it its attributes:
// its value sanitized, and its checkedness taken from the other radio
// buttons of its group if it is checked.
func (d *Document) inputAttrsSet(n Ref) {
	if d.held != 0 || !d.isInput(n) {
		return
	}
	d.resanitize(n)
	if d.Checked(n) {
		d.uncheckOthers(n, false)
	}
}

// inputChanging is what of input n a change of its attribute name may
// change, for inputChanged to compare: whether it has a checked
// attribute, and its type.
func (d *Document) inputChanging(n Ref, name []byte) uint32 {
	if d.held != 0 || !d.isInput(n) {
		return 0
	}
	switch string(name) {
	case "checked":
		if _, ok := d.Attr(n, "checked"); ok {
			return 1
		}
	case "type":
		return uint32(d.TypeOf(n))
	}
	return 0
}

// inputChanged updates input n once its attribute name changed, as
// Blink's attribute changes do: its checkedness follows its checked
// attribute until it is dirty, its value its value attribute until it is
// dirty, a change of type moves its value between modes and sanitizes it,
// and a radio button checked that joins a group takes the others'
// checkedness.
func (d *Document) inputChanged(n Ref, name []byte, was uint32) {
	if d.held != 0 || !d.isInput(n) {
		return
	}
	switch string(name) {
	case "checked":
		_, now := d.Attr(n, "checked")
		if now == (was == 1) || d.u8(n+offKind)&ctlCheckDirty != 0 {
			return
		}
		d.setCheckedness(n, now)
		if now {
			d.uncheckOthers(n, true)
		}
	case "type":
		if t := d.TypeOf(n); t != InputType(was) {
			d.typeChanged(n, InputType(was), t)
			if t == InputRadio && d.Checked(n) {
				d.uncheckOthers(n, false)
			}
		}
	case "name", "form":
		if d.Checked(n) {
			d.uncheckOthers(n, false)
		}
	case "value":
		if d.TypeOf(n).Mode() != ModeValue {
			return
		}
		if !d.ValueDirty(n) {
			a, _ := d.Attr(n, "value")
			d.setValueKept(n, d.sanitize(n, d.TypeOf(n), a), false)
		}
	case "min", "max", "step", "multiple":
		d.resanitize(n)
	}
}

// typeChanged moves input n's value as HTML's change of type from was to
// now does: a value of its own to its value attribute when it leaves
// value mode, its value attribute to its value when it enters it, and its
// value sanitized for its new type.
func (d *Document) typeChanged(n Ref, was, now InputType) {
	from, to := was.Mode(), now.Mode()
	switch {
	case from == ModeValue && to != ModeValue:
		v := d.Value(n)
		if (to == ModeDefault || to == ModeDefaultOn) && len(v) > 0 {
			if a, ok := d.Attr(n, "value"); !ok || !bytes.Equal(a, v) {
				v = bytes.Clone(v)
				d.setValueAttr(n, v)
			}
		}
		d.dropValue(n)
		*(*uint8)(d.ptr(n + offKind)) &^= ctlValueDirty
	case from != ModeValue && to == ModeValue:
		d.dropValue(n)
		*(*uint8)(d.ptr(n + offKind)) &^= ctlValueDirty
		a, _ := d.Attr(n, "value")
		d.setValueKept(n, d.sanitize(n, now, a), false)
	case to == ModeValue:
		d.resanitize(n)
	}
}

// setValueAttr sets n's value attribute to v.
func (d *Document) setValueAttr(n Ref, v []byte) {
	for i := range d.Attrs(n) {
		a := &d.Attrs(n)[i]
		if a.NS == NSNone && string(d.AttrName(a)) == "value" {
			d.SetAttrValue(n, i, v)
			return
		}
	}
	d.AddAttr(n, NSNone, valueAttr, v)
}

// cloneControl gives clone c of input or text area n n's value,
// checkedness, indeterminacy and dirtiness, as Blink's
// CloneNonAttributePropertiesFrom does.
func (d *Document) cloneControl(n, c Ref) {
	if d.u32(n+offLen) != 0 || !d.isInput(n) && !d.isTextarea(n) {
		return
	}
	d.setU32(c+offData, 0)
	if vn := d.valueNode(n); vn != 0 {
		d.storeValue(c, d.Data(vn))
	}
	bits := uint8(ctlValueDirty)
	if d.isInput(n) {
		bits |= ctlExplicit | ctlChecked | ctlCheckDirty | ctlIndeterminate
	}
	p := (*uint8)(d.ptr(c + offKind))
	*p = *p&^bits | d.u8(n+offKind)&bits
}

// ResetControl resets input, text area or select n as its form's reset
// does: an input's value and checkedness its attributes' again and not
// dirty, a text area's value its text, a select's options their selected
// attributes', as HTML's reset algorithms have them, and as if the user
// never interacted with it.
func (d *Document) ResetControl(n Ref) {
	if s, ok := d.ctl[n]; ok && (s.user != 0 || s.force) {
		d.setCtl(n, func(s *ctlState) { s.user, s.force = 0, false })
	}
	switch {
	case d.isInput(n):
		p := (*uint8)(d.ptr(n + offKind))
		*p &^= ctlValueDirty | ctlCheckDirty
		if d.TypeOf(n).Mode() == ModeValue {
			a, _ := d.Attr(n, "value")
			d.setValueKept(n, d.sanitize(n, d.TypeOf(n), a), false)
		} else {
			d.dropValue(n)
		}
		_, on := d.Attr(n, "checked")
		d.setCheckedness(n, on)
		if on {
			d.uncheckOthers(n, true)
		}
	case d.isTextarea(n):
		*(*uint8)(d.ptr(n + offKind)) &^= ctlValueDirty
		if d.valueNode(n) != 0 {
			was := bytes.Clone(d.Value(n))
			d.dropValue(n)
			if !bytes.Equal(was, d.Value(n)) {
				d.valueChanged(n)
			}
		}
	case d.IsHTML(n, TagSelect):
		it := optionIter{sel: n}
		for o := it.next(d); o != 0; o = it.next(d) {
			*(*uint8)(d.ptr(o + offKind)) &^= optDirty
			_, on := d.Attr(o, "selected")
			d.setSelectedness(o, on)
		}
		d.reset(n, false)
	}
}

// CheckedInGroup is the checked radio button of input n's group other
// than n, 0 if none is.
func (d *Document) CheckedInGroup(n Ref) Ref {
	form, top, name := d.radioGroup(n, true)
	if top == 0 {
		return 0
	}
	for k := d.FirstChild(top); k != 0; k = nextIn(d, k, top) {
		if k == n || !d.isInput(k) || !d.Checked(k) || d.TypeOf(k) != InputRadio {
			continue
		}
		if v, _ := d.Attr(k, "name"); bytes.Equal(v, name) && d.FormOwner(k) == form {
			return k
		}
	}
	return 0
}

// SameGroup reports whether inputs a and b are radio buttons of one
// group.
func (d *Document) SameGroup(a, b Ref) bool {
	fa, ta, na := d.radioGroup(a, true)
	fb, tb, nb := d.radioGroup(b, true)
	return ta != 0 && fa == fb && ta == tb && bytes.Equal(na, nb)
}

// RadioGroupMissing reports whether radio button n's group suffers from
// being missing, as Blink's RadioInputType has it: it has a name, one of
// its group has the required attribute and none is checked. A radio button
// neither connected nor in a form groups with those of its tree's that
// have no form either.
func (d *Document) RadioGroupMissing(n Ref) bool {
	if !d.isInput(n) || d.TypeOf(n) != InputRadio {
		return false
	}
	name, _ := d.Attr(n, "name")
	if len(name) == 0 {
		return false
	}
	form, top, _ := d.radioGroup(n, false)
	if top == 0 {
		form, top = 0, d.treeTop(n)
	}
	required := false
	for k := top; k != 0; k = nextIn(d, k, top) {
		if !d.isInput(k) || d.TypeOf(k) != InputRadio {
			continue
		}
		if v, _ := d.Attr(k, "name"); !bytes.Equal(v, name) || d.FormOwner(k) != form {
			continue
		}
		if d.Checked(k) {
			return false
		}
		if _, ok := d.Attr(k, "required"); ok {
			required = true
		}
	}
	return required
}

// UserChanged reports whether the user changed control n.
func (d *Document) UserChanged(n Ref) bool { return d.ctl[n].user != 0 }
