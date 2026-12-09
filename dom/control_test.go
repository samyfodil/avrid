package dom

import (
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// TestControls checks input and text area state against what Chrome 143
// does: values apart from the value attribute, sanitized by type and
// resanitized as attributes change, checkedness apart from the checked
// attribute, radio groups by form and tree, clones, resets and Compact.
func TestControls(t *testing.T) {
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	d := New(pagemem.NewArena(m))
	el := func(parent Ref, tag Tag, attrs ...string) Ref {
		n := d.NewElement(NSHTML, tag, nil)
		for _, a := range attrs {
			k, v, _ := strings.Cut(a, "=")
			d.AddAttr(n, NSNone, []byte(k), []byte(v))
		}
		if parent != 0 {
			d.Append(parent, n)
		}
		return n
	}
	index := func(n Ref, name string) int {
		for i := range d.Attrs(n) {
			if string(d.AttrName(&d.Attrs(n)[i])) == name {
				return i
			}
		}
		return -1
	}
	set := func(n Ref, name, v string) {
		if i := index(n, name); i >= 0 {
			d.SetAttrValue(n, i, []byte(v))
			return
		}
		d.AddAttr(n, NSNone, []byte(name), []byte(v))
	}
	unset := func(n Ref, name string) {
		if i := index(n, name); i >= 0 {
			d.RemoveAttr(n, i)
		}
	}
	value := func(what string, n Ref, want string) {
		t.Helper()
		if got := string(d.ScriptValue(n)); got != want {
			t.Errorf("%s: value %q, want %q", what, got, want)
		}
	}
	root := el(0, TagHTML)
	d.Append(d.Root, root)
	body := el(root, TagBody)

	for _, c := range []struct{ typ, attrs, in, want string }{
		{"text", "", "a\r\nb\nc", "abc"},
		{"url", "", " http://x/\n ", "http://x/"},
		{"email", "", " a@b ", "a@b"},
		{"email", "multiple", " a@b , c@d ", "a@b,c@d"},
		{"number", "", "1e3", "1e3"},
		{"number", "", "1.", ""},
		{"number", "", " 1", ""},
		{"range", "", "", "50"},
		{"range", "", "120", "100"},
		{"range", "min=0 max=10 step=3", "8", "9"},
		{"range", "min=0 max=10 step=3", "10", "9"},
		{"range", "min=0.5 max=10", "3", "3.5"},
		{"range", "min=0.5 max=10", "2.9", "2.5"},
		{"range", "min=0 max=1 step=0.1", "0.35", "0.4"},
		{"range", "step=any", "33.25", "33.25"},
		{"range", "min=-10 max=10", "-0.2", "0"},
		{"color", "", "#ABCDEF", "#abcdef"},
		{"color", "", "red", "#000000"},
		{"date", "", "2024-02-30", ""},
		{"date", "", "2024-02-29", "2024-02-29"},
		{"month", "", "2024-13", ""},
		{"week", "", "2020-W53", "2020-W53"},
		{"week", "", "2021-W53", ""},
		{"time", "", "13:30:00.500", "13:30:00.500"},
		{"time", "", "24:00", ""},
		{"datetime-local", "", "2024-05-01 13:30:00", "2024-05-01T13:30"},
		{"datetime-local", "", "2024-05-01T13:30:05.120", "2024-05-01T13:30:05.12"},
	} {
		in := el(body, TagInput, "type="+c.typ)
		for _, a := range strings.Fields(c.attrs) {
			k, v, _ := strings.Cut(a, "=")
			set(in, k, v)
		}
		d.SetValue(in, []byte(c.in))
		value(c.typ+" "+c.attrs+" "+c.in, in, c.want)
		d.Remove(in)
	}

	in := el(body, TagInput, "value=a")
	value("attribute", in, "a")
	set(in, "value", "b")
	value("attribute changed", in, "b")
	d.SetValue(in, []byte(strings.Repeat("x", 40)))
	set(in, "value", "c")
	value("dirty", in, strings.Repeat("x", 40))
	if !d.ValueDirty(in) {
		t.Error("value set by a script is not dirty")
	}
	set(in, "type", "checkbox")
	value("checkbox, the dirty value its attribute", in, strings.Repeat("x", 40))
	set(in, "value", "c")
	set(in, "type", "text")
	value("back to text", in, "c")

	r := el(body, TagInput, "type=range", "value=30")
	set(r, "max", "20")
	value("range max lowered", r, "20")
	unset(r, "max")
	value("range max removed", r, "20")

	ta := el(body, TagTextarea)
	d.Append(ta, d.NewText([]byte("one\r\ntwo")))
	value("text area", ta, "one\ntwo")
	d.SetValue(ta, []byte("three"))
	d.Append(ta, d.NewText([]byte("!")))
	value("text area dirty", ta, "three")

	f := el(body, TagForm)
	checked := func(what string, want string, rs ...Ref) {
		t.Helper()
		var b strings.Builder
		for _, r := range rs {
			if d.Checked(r) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		if b.String() != want {
			t.Errorf("%s: %s, want %s", what, b.String(), want)
		}
	}
	a := el(f, TagInput, "type=radio", "name=q", "checked")
	b := el(f, TagInput, "type=radio", "name=q", "checked")
	c := el(body, TagInput, "type=radio", "name=q", "checked")
	checked("parsed", "011", a, b, c)
	d.SetChecked(a, true)
	checked("set", "101", a, b, c)
	set(b, "checked", "")
	checked("attribute of a dirty radio", "101", a, b, c)
	e := el(f, TagInput, "type=radio", "name=Q", "checked")
	checked("other name", "1011", a, b, c, e)
	set(c, "form", "")
	d.SetChecked(c, true)
	checked("form attribute naming none", "1011", a, b, c, e)

	frag := d.NewElement(NSHTML, TagDiv, nil)
	x := el(frag, TagInput, "type=radio", "name=z", "checked")
	y := el(frag, TagInput, "type=radio", "name=z", "checked")
	checked("detached", "11", x, y)
	d.SetChecked(y, false)
	d.SetChecked(y, true)
	checked("detached, set", "01", x, y)
	d.SetChecked(x, false)
	d.SetChecked(x, true)
	d.Append(body, frag)
	z := el(frag, TagInput, "type=radio", "name=z", "checked")
	checked("joined", "001", x, y, z)

	cb := el(body, TagInput, "type=checkbox", "checked", "value=v")
	d.SetChecked(cb, false)
	d.SetIndeterminate(cb, true)
	cl := d.Clone(cb)
	if d.Checked(cl) || !d.Indeterminate(cl) {
		t.Error("clone lost checkedness or indeterminate")
	}
	d.SetValue(in, []byte("dirty"))
	ci := d.Clone(in)
	value("clone", ci, "dirty")
	if !d.ValueDirty(ci) {
		t.Error("clone's value is not dirty")
	}

	d.ResetControl(cb)
	if !d.Checked(cb) {
		t.Error("reset checkbox is not checked")
	}
	d.ResetControl(in)
	value("reset", in, "c")
	if d.ValueDirty(in) {
		t.Error("reset value is dirty")
	}

	d.SetValue(in, []byte("kept"))
	move := d.Compact(pagemem.NewArena(m), pagemem.NewArena(m), nil)
	in, ta, a, b = move(in), move(ta), move(a), move(b)
	value("compacted", in, "kept")
	value("compacted text area", ta, "three")
	checked("compacted radios", "10", a, b)
	d.SetValue(in, []byte(strings.Repeat("y", 100)))
	value("compacted, grown", in, strings.Repeat("y", 100))
}
