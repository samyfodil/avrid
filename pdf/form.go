package pdf

import (
	"strings"
	"unicode/utf16"
)

// FieldKind is the kind of an interactive form field (§12.7.4).
type FieldKind int

// The kinds of form field.
const (
	FieldText FieldKind = iota + 1
	FieldCheckBox
	FieldRadio
	FieldPushButton
	FieldCombo
	FieldList
	FieldSignature
)

// Field flags (§12.7.3.1, Tables 226, 229, 231 and 233).
const (
	FieldReadOnly        = 1
	FieldRequired        = 1 << 1
	FieldMultiline       = 1 << 12
	FieldPassword        = 1 << 13
	FieldNoToggleToOff   = 1 << 14
	FieldEditable        = 1 << 18
	FieldMultiSelect     = 1 << 21
	FieldDoNotScroll     = 1 << 23
	FieldComb            = 1 << 24
	FieldRadiosInUnison  = 1 << 25
	FieldCommitOnSelChng = 1 << 26
)

// The field flags its kind is read from (§12.7.4.2.1, §12.7.4.4).
const (
	ffRadio = 1 << 15
	ffPush  = 1 << 16
	ffCombo = 1 << 17
)

// fieldKind is the kind of a field of type ft with flags
// (CPDF_FormField::InitFieldFlags), 0 for none.
func fieldKind(ft Name, flags int) FieldKind {
	switch ft {
	case "Tx":
		return FieldText
	case "Btn":
		switch {
		case flags&ffPush != 0:
			return FieldPushButton
		case flags&ffRadio != 0:
			return FieldRadio
		}
		return FieldCheckBox
	case "Ch":
		if flags&ffCombo != 0 {
			return FieldCombo
		}
		return FieldList
	case "Sig":
		return FieldSignature
	}
	return 0
}

// maxFormNodes bounds the field tree a form is read from.
const maxFormNodes = 1 << 14

// A Form is a document's interactive form (§12.7): its fields, their
// widgets, and each page's widgets in the order Tab goes through them.
type Form struct {
	Fields  []Field
	Widgets []Widget
	// Order is each page's widgets, indices in Widgets, in tab order.
	Order [][]int
	// NeedAppearances is the form's NeedAppearances.
	NeedAppearances bool
}

// A Field is a terminal form field: its dictionary, fully qualified
// name, kind, flags (inherited, §12.7.3.1), and widgets.
type Field struct {
	Ref    Ref
	Name   string
	Kind   FieldKind
	Flags  int
	MaxLen int
	// Align is its quadding: 0 left, 1 centred, 2 right.
	Align int
	// Options are a choice field's, export values and the text shown.
	Options []Option
	// Widgets are indices in the form's Widgets.
	Widgets []int
}

// An Option is a choice field's item.
type Option struct{ Export, Label string }

// A Widget is a form field's widget annotation on a page: its rectangle
// in default user space, lower left then upper right, and a check box's
// or radio button's on state.
type Widget struct {
	Ref   Ref
	Field int
	Page  int
	Rect  [4]float64
	On    Name
	// Hidden is set for a widget that is not shown or cannot be used:
	// hidden, no-view or invisible (§12.5.3).
	Hidden bool
}

// Form reads the document's interactive form, nil if it has none. It is
// read as PDFium's CPDF_InteractiveForm loads it: the fields from the
// form's Fields, a node whose kids have names being a field's parent,
// and the widgets of each page in its Annots' order, or by rows or
// columns as its Tabs say (CPDFSDK_AnnotIterator).
func (d *Document) Form() *Form {
	acro, ok := d.resolve(d.catalog()["AcroForm"]).(Dict)
	if !ok {
		return nil
	}
	f := &Form{}
	f.NeedAppearances, _ = d.resolve(acro["NeedAppearances"]).(bool)
	annotPage := map[int]int{}
	for i, p := range d.pages {
		annots, _ := d.resolve(p["Annots"]).(Array)
		for k, o := range annots {
			if r, ok := o.(Ref); ok && k < maxAnnots {
				if _, seen := annotPage[r.Num]; !seen {
					annotPage[r.Num] = i
				}
			}
		}
	}
	seen := map[int]bool{}
	nodes := 0
	var walk func(o Object, name string, depth int)
	walk = func(o Object, name string, depth int) {
		r, isRef := o.(Ref)
		n, ok := d.resolve(o).(Dict)
		if !ok || depth > 32 || nodes >= maxFormNodes || isRef && seen[r.Num] {
			return
		}
		nodes++
		if isRef {
			seen[r.Num] = true
		}
		if t, ok := d.resolve(n["T"]).(String); ok {
			if name != "" {
				name += "."
			}
			name += TextString(t)
		}
		kids, _ := d.resolve(n["Kids"]).(Array)
		parent := false
		for _, k := range kids {
			if kd, ok := d.resolve(k).(Dict); ok {
				if _, named := kd["T"]; named {
					parent = true
					break
				}
			}
		}
		if parent {
			for _, k := range kids {
				walk(k, name, depth+1)
			}
			return
		}
		if !isRef {
			return
		}
		fi := len(f.Fields)
		fld := Field{Ref: r, Name: name}
		ft, _ := d.fieldAttr(n, "FT").(Name)
		ff, _ := num(d.fieldAttr(n, "Ff"))
		fld.Flags = int(ff)
		if fld.Kind = fieldKind(ft, fld.Flags); fld.Kind == 0 {
			return
		}
		if v, ok := num(d.fieldAttr(n, "MaxLen")); ok && v > 0 {
			fld.MaxLen = int(min(v, 1<<20))
		}
		if v, ok := num(d.fieldAttr(n, "Q")); ok && v >= 0 && v <= 2 {
			fld.Align = int(v)
		}
		values, labels := d.options(n)
		for k := range values {
			fld.Options = append(fld.Options, Option{string(values[k]), string(labels[k])})
		}
		widgets := kids
		if len(kids) == 0 {
			widgets = Array{r}
		}
		for _, k := range widgets {
			kr, ok := k.(Ref)
			a, isDict := d.resolve(k).(Dict)
			if !ok || !isDict {
				continue
			}
			if sub, _ := d.resolve(a["Subtype"]).(Name); sub != "Widget" {
				continue
			}
			if kr != r && seen[kr.Num] {
				continue
			}
			seen[kr.Num] = true
			pg, ok := annotPage[kr.Num]
			if !ok {
				continue
			}
			rc, ok := d.rectOf(a["Rect"])
			if !ok {
				continue
			}
			w := Widget{Ref: kr, Field: fi, Page: pg, Rect: [4]float64{rc.x0, rc.y0, rc.x1, rc.y1}}
			flags, _ := num(d.resolve(a["F"]))
			w.Hidden = int(flags)&(1|2|32) != 0
			if fld.Kind == FieldCheckBox || fld.Kind == FieldRadio {
				ap, _ := d.resolve(a["AP"]).(Dict)
				w.On = d.onState(a, kr, ap)
			}
			fld.Widgets = append(fld.Widgets, len(f.Widgets))
			f.Widgets = append(f.Widgets, w)
		}
		if len(fld.Widgets) > 0 {
			f.Fields = append(f.Fields, fld)
		}
	}
	fields, _ := d.resolve(acro["Fields"]).(Array)
	for _, o := range fields {
		walk(o, "", 0)
	}
	f.Order = make([][]int, len(d.pages))
	byNum := map[int]int{}
	for k, w := range f.Widgets {
		byNum[w.Ref.Num] = k
	}
	for i, p := range d.pages {
		annots, _ := d.resolve(p["Annots"]).(Array)
		var order []int
		for k, o := range annots {
			if r, ok := o.(Ref); ok && k < maxAnnots {
				if w, ok := byNum[r.Num]; ok && f.Widgets[w].Page == i {
					order = append(order, w)
				}
			}
		}
		switch tabs, _ := d.resolve(p["Tabs"]).(Name); tabs {
		case "R":
			order = f.byRows(order, 1, 3)
		case "C":
			order = f.byRows(order, 0, 2)
		}
		f.Order[i] = order
	}
	return f
}

// byRows orders widgets in rows, as CPDFSDK_AnnotIterator's row (or, with
// axis 0, column) order has it: the widget reaching highest, the last of
// those that reach as high, then the others whose middle is within its
// extent, in the order they came; again for those left.
func (f *Form) byRows(order []int, lo, hi int) []int {
	left := append([]int(nil), order...)
	out := make([]int, 0, len(order))
	top := func(w int) float64 {
		if hi == 3 {
			return f.Widgets[w].Rect[3]
		}
		return -f.Widgets[w].Rect[0]
	}
	for len(left) > 0 {
		k := len(left) - 1
		for i := len(left) - 2; i >= 0; i-- {
			if top(left[i]) > top(left[k]) {
				k = i
			}
		}
		r := f.Widgets[left[k]].Rect
		out = append(out, left[k])
		left = append(left[:k], left[k+1:]...)
		rest := left[:0]
		for _, w := range left {
			c := (f.Widgets[w].Rect[lo] + f.Widgets[w].Rect[hi]) / 2
			if c > r[lo] && c < r[hi] {
				out = append(out, w)
			} else {
				rest = append(rest, w)
			}
		}
		left = rest
	}
	return out
}

// Value is a text field's or combo box's value, the export value of a
// choice field's first selected item, or the state a button field is in.
func (d *Document) Value(f *Field) string {
	a, _ := d.resolve(f.Ref).(Dict)
	switch v := d.fieldAttr(a, "V").(type) {
	case String:
		return TextString(v)
	case Name:
		return string(v)
	case Array:
		if len(v) > 0 {
			if s, ok := d.resolve(v[0]).(String); ok {
				return TextString(s)
			}
		}
	}
	return ""
}

// Selected is the indices of a choice field's selected items, as
// CPDF_FormField::GetSelectedIndex finds them.
func (d *Document) Selected(f *Field) []int {
	a, _ := d.resolve(f.Ref).(Dict)
	values, _ := d.options(a)
	sel := d.selected(a, values)
	out := sel[:0]
	for _, k := range sel {
		if k >= 0 && k < len(f.Options) {
			out = append(out, k)
		}
	}
	return out
}

// State is the appearance state a check box's or radio button's widget
// is in: its AS, Off if it has none.
func (d *Document) State(w *Widget) Name {
	a, _ := d.resolve(w.Ref).(Dict)
	if s, ok := d.resolve(a["AS"]).(Name); ok {
		return s
	}
	return "Off"
}

// pdfDocEncode is s in PDFDocEncoding, if all its characters are in it.
func pdfDocEncode(s string) (String, bool) {
	out := make(String, 0, len(s))
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r < 0x7f || r >= 0xa1 && r <= 0xff && r != 0xad:
			out = append(out, byte(r))
		default:
			c, ok := pdfDocCode(r)
			if !ok {
				return nil, false
			}
			out = append(out, c)
		}
	}
	return out, true
}

func pdfDocCode(r rune) (byte, bool) {
	for i, x := range pdfDocLow {
		if x == r {
			return byte(0x18 + i), true
		}
	}
	for i, x := range pdfDocHigh {
		if x == r && x != 0 {
			return byte(0x80 + i), true
		}
	}
	return 0, false
}

// EncodeText is s as a text string, as PDFium's PDF_EncodeText writes
// one: in PDFDocEncoding if it can be, else UTF-16BE after its byte order
// mark.
func EncodeText(s string) String {
	if b, ok := pdfDocEncode(s); ok {
		return b
	}
	u := utf16.Encode([]rune(strings.ToValidUTF8(s, "\uFFFD")))
	out := make(String, 2, 2+2*len(u))
	out[0], out[1] = 0xfe, 0xff
	for _, c := range u {
		out = append(out, byte(c>>8), byte(c))
	}
	return out
}
