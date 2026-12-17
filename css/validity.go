package css

import (
	"bytes"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/samyfodil/avrid/decimal"
	"github.com/samyfodil/avrid/dom"
)

// Validity is the validity states a form control suffers from, in the
// order of ValidityState's members.
type Validity uint16

const (
	ValueMissing Validity = 1 << iota
	TypeMismatch
	PatternMismatch
	TooLong
	TooShort
	RangeUnderflow
	RangeOverflow
	StepMismatch
	BadInput
	CustomError
)

// WillValidate reports whether element e is a candidate for constraint
// validation, as Blink's willValidate has it: an input, select, text area,
// submit button or form-associated custom element, neither disabled,
// read-only nor in a datalist, an input of a type with a value to check.
func WillValidate(d *dom.Document, e dom.Ref) bool {
	switch {
	case d.FormAssociated(e):
	case d.IsHTML(e, dom.TagInput):
		switch d.TypeOf(e) {
		case dom.InputHidden, dom.InputButton, dom.InputReset, dom.InputImage:
			return false
		}
	case d.IsHTML(e, dom.TagButton):
		if t, _ := d.Attr(e, "type"); equalFold(t, "reset") || equalFold(t, "button") {
			return false
		}
	case d.IsHTML(e, dom.TagSelect), d.IsHTML(e, dom.TagTextarea):
	default:
		return false
	}
	if _, ok := d.Attr(e, "readonly"); ok || Disabled(d, e) {
		return false
	}
	for a := d.Parent(e); a != 0; a = d.Parent(a) {
		if d.IsHTML(a, dom.TagDatalist) {
			return false
		}
	}
	return true
}

func textField(t dom.InputType) bool {
	switch t {
	case dom.InputText, dom.InputSearch, dom.InputTel, dom.InputURL, dom.InputEmail, dom.InputPassword:
		return true
	}
	return false
}

// mutable reports whether control e is neither disabled nor read-only,
// which a text field must be to be missing its value.
func mutable(d *dom.Document, e dom.Ref) bool {
	_, ro := d.Attr(e, "readonly")
	return !ro && !Disabled(d, e)
}

// ValidityOf is the validity states element e suffers from. They do not
// hang on whether it is a candidate for constraint validation, but for a
// text area's lengths.
func ValidityOf(d *dom.Document, e dom.Ref) Validity {
	if d.FormAssociated(e) {
		v, _ := d.FaceValidity(e)
		return Validity(v)
	}
	var v Validity
	if d.CustomValidity(e) != "" {
		v |= CustomError
	}
	switch {
	case d.IsHTML(e, dom.TagInput):
		v |= inputValidity(d, e)
	case d.IsHTML(e, dom.TagTextarea):
		val := d.ScriptValue(e)
		if _, ok := d.Attr(e, "required"); ok && len(val) == 0 && mutable(d, e) {
			v |= ValueMissing
		}
		if d.LastEditByUser(e) && WillValidate(d, e) {
			v |= lengths(d, e, val)
		}
	case d.IsHTML(e, dom.TagSelect):
		if selectMissing(d, e) {
			v |= ValueMissing
		}
	}
	return v
}

func inputValidity(d *dom.Document, e dom.Ref) Validity {
	t := d.TypeOf(e)
	val := d.ScriptValue(e)
	var v Validity
	if inputMissing(d, e, t, val) {
		v |= ValueMissing
	}
	switch t {
	case dom.InputEmail:
		if _, bad := invalidEmail(d, e, val); bad {
			v |= TypeMismatch
		}
	case dom.InputURL:
		if len(val) > 0 && d.AbsoluteURL != nil && !d.AbsoluteURL(val) {
			v |= TypeMismatch
		}
	case dom.InputNumber:
		if badNumber(d, e, val) {
			v |= BadInput
		}
	}
	if textField(t) {
		if patternMismatch(d, e, t, val) {
			v |= PatternMismatch
		}
		if d.ValueDirty(e) && d.LastEditByUser(e) {
			v |= lengths(d, e, val)
		}
	}
	if !dom.Steppable(t) {
		return v
	}
	x := d.NumberOf(t, val)
	if !x.IsFinite() {
		return v
	}
	r, _ := d.StepRangeOf(e, true)
	if r.Reversed {
		if x.Greater(r.Max) && x.Less(r.Min) {
			v |= RangeUnderflow | RangeOverflow
		}
	} else {
		if x.Less(r.Min) {
			v |= RangeUnderflow
		}
		if x.Greater(r.Max) {
			v |= RangeOverflow
		}
	}
	if r.StepMismatch(x) {
		v |= StepMismatch
	}
	return v
}

func inputMissing(d *dom.Document, e dom.Ref, t dom.InputType, val []byte) bool {
	_, required := d.Attr(e, "required")
	switch t {
	case dom.InputRadio:
		return d.RadioGroupMissing(e)
	case dom.InputCheckbox:
		return required && !d.Checked(e)
	case dom.InputFile:
		return required && !d.HasFiles(e)
	case dom.InputColor, dom.InputRange, dom.InputHidden, dom.InputSubmit, dom.InputImage, dom.InputReset, dom.InputButton:
		return false
	}
	return required && len(val) == 0 && mutable(d, e)
}

// badNumber reports whether number input e holds text the user typed
// that is no number.
func badNumber(d *dom.Document, e dom.Ref, val []byte) bool {
	return len(val) == 0 && d.ValueDirty(e) && len(d.Value(e)) != 0
}

// nonNegative is HTML's non-negative integer of attribute v, -1 if it is
// none.
func nonNegative(v []byte, ok bool) int {
	if !ok {
		return -1
	}
	for len(v) > 0 && isWS(v[0]) {
		v = v[1:]
	}
	if len(v) > 0 && v[0] == '+' {
		v = v[1:]
	}
	n, k := 0, 0
	for ; k < len(v) && '0' <= v[k] && v[k] <= '9'; k++ {
		if n = n*10 + int(v[k]-'0'); n > 1<<31-1 {
			return -1
		}
	}
	if k == 0 {
		return -1
	}
	return n
}

func units(v []byte) int {
	n := 0
	for len(v) > 0 {
		r, size := utf8.DecodeRune(v)
		v = v[size:]
		n += utf16.RuneLen(r)
	}
	return n
}

func lengths(d *dom.Document, e dom.Ref, val []byte) Validity {
	n := units(val)
	if max := nonNegative(d.Attr(e, "maxlength")); max >= 0 && n > max {
		return TooLong
	}
	if min := nonNegative(d.Attr(e, "minlength")); min > 0 && n > 0 && n < min {
		return TooShort
	}
	return 0
}

func patternMismatch(d *dom.Document, e dom.Ref, t dom.InputType, val []byte) bool {
	pattern, ok := d.Attr(e, "pattern")
	if !ok || len(val) == 0 || d.Pattern == nil {
		return false
	}
	_, multiple := d.Attr(e, "multiple")
	if t != dom.InputEmail || !multiple {
		match, valid := d.Pattern(pattern, val)
		return valid && !match
	}
	for part := range bytes.SplitSeq(val, []byte{','}) {
		if len(part) == 0 {
			continue
		}
		if match, valid := d.Pattern(pattern, part); valid && !match {
			return true
		}
	}
	return false
}

// selectMissing reports whether select e suffers from being missing: it
// is required and has no option selected, or its placeholder label option.
func selectMissing(d *dom.Document, e dom.Ref) bool {
	if _, ok := d.Attr(e, "required"); !ok {
		return false
	}
	switch d.SelectedIndex(e) {
	case -1:
		return true
	case 0:
		return placeholderLabel(d, e)
	}
	return false
}

// placeholderLabel reports whether select e has a placeholder label
// option, as Blink's HasPlaceholderLabelOption has it: not multiple and of
// a display size of one, its first list item an option of an empty value.
func placeholderLabel(d *dom.Document, e dom.Ref) bool {
	if _, ok := d.Attr(e, "multiple"); ok || nonNegative(d.Attr(e, "size")) > 1 {
		return false
	}
	for k := d.FirstChild(e); k != 0; k = nextUnder(d, k, e) {
		switch {
		case d.IsHTML(k, dom.TagOption):
			if v, ok := d.Attr(k, "value"); ok {
				return len(v) == 0
			}
			for t := d.FirstChild(k); t != 0; t = nextUnder(d, t, k) {
				if d.Kind(t) == dom.KindText && len(bytes.Trim(d.Data(t), " \t\n\f\r")) != 0 {
					return false
				}
			}
			return true
		case d.IsHTML(k, dom.TagOptgroup), d.IsHTML(k, dom.TagHr):
			return false
		}
	}
	return false
}

func nextUnder(d *dom.Document, n, root dom.Ref) dom.Ref {
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for n != root && d.Next(n) == 0 {
		n = d.Parent(n)
	}
	if n == root {
		return 0
	}
	return d.Next(n)
}

// invalidEmail is the address of email input e's value that is not a
// valid email address, with bad set, as Blink's FindInvalidAddress finds
// it: the value, or of a multiple one, the first of its comma-separated
// addresses, which may be empty.
func invalidEmail(d *dom.Document, e dom.Ref, val []byte) (addr []byte, bad bool) {
	if len(val) == 0 {
		return nil, false
	}
	if _, ok := d.Attr(e, "multiple"); !ok {
		return val, !validEmail(val)
	}
	for part := range bytes.SplitSeq(val, []byte{','}) {
		part = bytes.Trim(part, " \t\n\f\r")
		if !validEmail(part) {
			return part, true
		}
	}
	return nil, false
}

func localChar(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return bytes.IndexByte([]byte("!#$%&'*+/=?^_`{|}~.-"), c) >= 0
}

func domainChar(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-'
}

// validEmail reports whether a is a valid email address as HTML has it:
// a local part of its characters, an at sign, and labels of letters,
// digits and hyphens of up to 63 characters each, starting and ending with
// a letter or digit, separated by dots.
func validEmail(a []byte) bool {
	at := bytes.IndexByte(a, '@')
	if at <= 0 {
		return false
	}
	for _, c := range a[:at] {
		if !localChar(c) {
			return false
		}
	}
	for label := range bytes.SplitSeq(a[at+1:], []byte{'.'}) {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !domainChar(c) {
				return false
			}
		}
	}
	return true
}

// ValidationMessage is element e's validation message, as Blink's
// validationMessage has it: none unless it is a candidate for constraint
// validation, else its custom error's, else that of the first state it
// suffers from, in Chrome's en-US strings.
func ValidationMessage(d *dom.Document, e dom.Ref) string {
	if d.FormAssociated(e) {
		// ElementInternals' message, candidate or not, as Chrome gives it.
		_, m := d.FaceValidity(e)
		return m
	}
	if !WillValidate(d, e) {
		return ""
	}
	if m := d.CustomValidity(e); m != "" {
		return m
	}
	switch {
	case d.IsHTML(e, dom.TagInput):
		return inputMessage(d, e)
	case d.IsHTML(e, dom.TagTextarea):
		v := ValidityOf(d, e)
		val := d.ScriptValue(e)
		switch {
		case v&ValueMissing != 0:
			return msgValueMissing
		case v&TooLong != 0:
			return tooLongText(units(val), nonNegative(d.Attr(e, "maxlength")))
		case v&TooShort != 0:
			return tooShortText(units(val), nonNegative(d.Attr(e, "minlength")))
		}
	case d.IsHTML(e, dom.TagSelect):
		if selectMissing(d, e) {
			return "Please select an item in the list."
		}
	}
	return ""
}

const msgValueMissing = "Please fill out this field."

func tooLongText(n, max int) string {
	return "Please shorten this text to " + strconv.Itoa(max) + " characters or less (you are currently using " +
		strconv.Itoa(n) + " characters)."
}

func tooShortText(n, min int) string {
	if n == 1 {
		return "Please lengthen this text to " + strconv.Itoa(min) + " characters or more (you are currently using 1 character)."
	}
	return "Please lengthen this text to " + strconv.Itoa(min) + " characters or more (you are currently using " +
		strconv.Itoa(n) + " characters)."
}

func inputMessage(d *dom.Document, e dom.Ref) string {
	t := d.TypeOf(e)
	v := inputValidity(d, e)
	val := d.ScriptValue(e)
	temporal := dom.Steppable(t) && t != dom.InputNumber && t != dom.InputRange
	switch {
	case v&BadInput != 0:
		return "Please enter a number."
	case v&ValueMissing != 0:
		switch t {
		case dom.InputCheckbox:
			return "Please check this box if you want to proceed."
		case dom.InputRadio:
			return "Please select one of these options."
		case dom.InputFile:
			if _, ok := d.Attr(e, "multiple"); ok {
				return "Please select one or more files."
			}
			return "Please select a file."
		}
		return msgValueMissing
	case v&TypeMismatch != 0:
		if t == dom.InputURL {
			return "Please enter a URL."
		}
		return emailMessage(d, e, val)
	case v&PatternMismatch != 0:
		return "Please match the requested format."
	case v&TooLong != 0:
		return tooLongText(units(val), nonNegative(d.Attr(e, "maxlength")))
	case v&TooShort != 0:
		return tooShortText(units(val), nonNegative(d.Attr(e, "minlength")))
	}
	if !dom.Steppable(t) {
		return ""
	}
	x := d.NumberOf(t, val)
	if !x.IsFinite() {
		return ""
	}
	r, _ := d.StepRangeOf(e, true)
	loc := func(x decimal.Decimal) string { return d.Localize(e, x) }
	switch {
	case r.Min.Greater(r.Max) && !r.Reversed:
		if temporal {
			return "Minimum date (" + loc(r.Min) + ") must come before Maximum date (" + loc(r.Max) + ")."
		}
		return "Minimum value (" + loc(r.Min) + ") must be less than the maximum value (" + loc(r.Max) + ")."
	case r.Reversed && x.Less(r.Min) && x.Greater(r.Max):
		return "Value must be between " + loc(r.Min) + " and " + loc(r.Max) + "."
	case !x.Equal(r.Min) && r.Min.Equal(r.Max):
		return "Value must be " + loc(r.Min) + "."
	case x.Less(r.Min):
		if temporal {
			return "Value must be " + loc(r.Min) + " or later."
		}
		return "Value must be greater than or equal to " + loc(r.Min) + "."
	case x.Greater(r.Max):
		if temporal {
			return "Value must be " + loc(r.Max) + " or earlier."
		}
		return "Value must be less than or equal to " + loc(r.Max) + "."
	case r.StepMismatch(x):
		c1 := r.Clamp(x)
		c2 := c1.Sub(r.Step)
		if c1.Less(x) {
			c2 = c1.Add(r.Step)
		}
		if !c2.IsFinite() || c2.Less(r.Min) || c2.Greater(r.Max) {
			return "Please enter a valid value. The nearest valid value is " + loc(c1) + "."
		}
		if c2.Less(c1) {
			c1, c2 = c2, c1
		}
		return "Please enter a valid value. The two nearest valid values are " + loc(c1) + " and " + loc(c2) + "."
	}
	return ""
}

// emailMessage is the message of email input e whose value val is no
// valid email address, as Blink's TypeMismatchText words it, telling what
// is wrong with the first invalid address.
func emailMessage(d *dom.Document, e dom.Ref, val []byte) string {
	a, _ := invalidEmail(d, e, val)
	if len(a) == 0 {
		return "Please enter a non-empty email address."
	}
	at := bytes.IndexByte(a, '@')
	if at < 0 {
		return "Please include an '@' in the email address. '" + string(a) + "' is missing an '@'."
	}
	local, domain := a[:at], a[at+1:]
	switch {
	case len(local) == 0:
		return "Please enter a part followed by '@'. '" + string(a) + "' is incomplete."
	case len(domain) == 0:
		return "Please enter a part following '@'. '" + string(a) + "' is incomplete."
	}
	if c, ok := firstBad(local, localChar); ok {
		return "A part followed by '@' should not contain the symbol '" + c + "'."
	}
	if c, ok := firstBad(domain, func(c byte) bool { return domainChar(c) || c == '.' }); ok {
		return "A part following '@' should not contain the symbol '" + c + "'."
	}
	if domain[0] == '.' || domain[len(domain)-1] == '.' || bytes.Contains(domain, []byte("..")) {
		return "'.' is used at a wrong position in '" + string(domain) + "'."
	}
	if _, ok := d.Attr(e, "multiple"); ok {
		return "Please enter a comma separated list of email addresses."
	}
	return "Please enter an email address."
}

// firstBad is the first character of s that ok refuses, any but ASCII
// refused.
func firstBad(s []byte, ok func(byte) bool) (string, bool) {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRune(s[i:])
		if r >= utf8.RuneSelf || !ok(s[i]) {
			return string(s[i : i+size]), true
		}
		i += size
	}
	return "", false
}

// InRange and OutOfRange report whether element e matches :in-range and
// :out-of-range: an input with a step range that is a candidate for
// constraint validation, whose value, if it has one, is within its
// limits, or not.
func InRange(d *dom.Document, e dom.Ref) bool    { return rangeState(d, e) == 1 }
func OutOfRange(d *dom.Document, e dom.Ref) bool { return rangeState(d, e) == 2 }

// rangeState is 1 for an input in range, 2 for one out of it, 0 for an
// element neither.
func rangeState(d *dom.Document, e dom.Ref) int {
	if !d.IsHTML(e, dom.TagInput) || !dom.Steppable(d.TypeOf(e)) || !WillValidate(d, e) {
		return 0
	}
	t := d.TypeOf(e)
	x := d.NumberOf(t, d.ScriptValue(e))
	if !x.IsFinite() {
		return 1
	}
	r, _ := d.StepRangeOf(e, true)
	in := false
	switch {
	case r.Reversed:
		in = !x.Less(r.Min) || !x.Greater(r.Max)
	case !r.HasLimits():
		return 0
	default:
		in = !x.Less(r.Min) && !x.Greater(r.Max)
	}
	if in {
		return 1
	}
	return 2
}

// Valid reports whether element e matches :valid, and Invalid :invalid: a
// candidate for constraint validation that suffers from no validity state,
// or does; a form or fieldset whose candidates all are valid, or not.
func Valid(d *dom.Document, e dom.Ref) bool   { return validState(d, e) == 1 }
func Invalid(d *dom.Document, e dom.Ref) bool { return validState(d, e) == 2 }

func validState(d *dom.Document, e dom.Ref) int {
	ok := true
	switch {
	case d.IsHTML(e, dom.TagForm):
		top := e
		for p := d.Parent(top); p != 0; p = d.Parent(top) {
			top = p
		}
		for k := top; k != 0 && ok; k = nextUnder(d, k, top) {
			ok = !listed(d, k) || d.FormOwner(k) != e || !WillValidate(d, k) || ValidityOf(d, k) == 0
		}
	case d.IsHTML(e, dom.TagFieldset):
		for k := d.FirstChild(e); k != 0 && ok; k = nextUnder(d, k, e) {
			ok = !listed(d, k) || !WillValidate(d, k) || ValidityOf(d, k) == 0
		}
	case d.FormAssociated(e):
		// Blink's HTMLElement::MatchesValidityPseudoClasses: a
		// form-associated custom element that is no candidate is valid.
		ok = !WillValidate(d, e) || ValidityOf(d, e) == 0
	case WillValidate(d, e):
		ok = ValidityOf(d, e) == 0
	default:
		return 0
	}
	if ok {
		return 1
	}
	return 2
}

func listed(d *dom.Document, e dom.Ref) bool {
	switch {
	case d.IsHTML(e, dom.TagInput), d.IsHTML(e, dom.TagButton), d.IsHTML(e, dom.TagSelect),
		d.IsHTML(e, dom.TagTextarea), d.IsHTML(e, dom.TagFieldset), d.IsHTML(e, dom.TagOutput),
		d.IsHTML(e, dom.TagObject):
		return true
	}
	return d.FormAssociated(e)
}
