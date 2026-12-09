package dom

import (
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// TestSelectedness checks a select's options, as Chrome lists them, and
// their selectedness through tree, attribute and script changes and a
// Compact, against Chrome's.
func TestSelectedness(t *testing.T) {
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	d := New(pagemem.NewArena(m))
	el := func(parent Ref, tag Tag, attrs ...string) Ref {
		n := d.NewElement(NSHTML, tag, nil)
		for _, a := range attrs {
			d.AddAttr(n, NSNone, []byte(a), nil)
		}
		if parent != 0 {
			d.Append(parent, n)
		}
		return n
	}
	label := map[Ref]string{}
	opt := func(parent Ref, name string, attrs ...string) Ref {
		o := el(parent, TagOption, attrs...)
		label[o] = name
		return o
	}
	state := func(sel Ref) string {
		var b strings.Builder
		d.EachOption(sel, func(o Ref) {
			b.WriteString(label[o])
			if d.Selected(o) {
				b.WriteByte('*')
			}
		})
		return b.String()
	}
	check := func(what string, sel Ref, want string) {
		t.Helper()
		if got := state(sel); got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	root := el(0, TagHTML)
	d.Append(d.Root, root)

	s := el(root, TagSelect)
	opt(s, "a")
	opt(el(s, TagDiv), "b")
	opt(el(s, TagDatalist), "c")
	opt(el(s, TagHr), "x")
	g := el(s, TagOptgroup)
	opt(g, "d")
	opt(el(g, TagOptgroup), "x")
	opt(opt(s, "e"), "x")
	opt(el(s, TagSelect), "x")
	check("options", s, "a*bcde")

	s = el(root, TagSelect)
	a := opt(s, "a", "disabled")
	check("disabled", s, "a")
	b := opt(s, "b")
	check("first enabled", s, "ab*")
	c := opt(s, "c", "selected")
	check("inserted selected", s, "abc*")
	d.Remove(c)
	check("selected removed", s, "ab*")
	d.InsertBefore(s, opt(0, "n"), a)
	check("inserted before", s, "nab*")
	d.SetSelectedIndex(s, -1)
	check("none", s, "nab")
	d.AddAttr(b, NSNone, []byte("label"), nil)
	check("none, attribute", s, "nab")
	d.Append(s, opt(0, "z"))
	check("none, inserted", s, "n*abz")
	d.AddAttr(b, NSNone, []byte("selected"), nil)
	check("selected attribute", s, "nab*z")
	d.SetSelected(b, false)
	check("deselected", s, "n*abz")
	d.RemoveAttr(b, len(d.Attrs(b))-1)
	d.AddAttr(b, NSNone, []byte("selected"), nil)
	check("dirty", s, "n*abz")

	s = el(root, TagSelect)
	opt(s, "a")
	b = opt(s, "b")
	d.SetSelectedIndex(s, -1)
	d.Remove(b)
	check("none, removed", s, "a")

	s = el(root, TagSelect, "multiple")
	opt(s, "a", "selected")
	opt(s, "b", "selected")
	opt(s, "c")
	check("multiple", s, "a*b*c")
	d.RemoveAttr(s, 0)
	check("not multiple", s, "a*bc")
	d.AddAttr(s, NSNone, []byte("size"), []byte("3"))
	d.SetSelected(d.firstOption(s), false)
	check("list box", s, "abc")

	move := d.Compact(pagemem.NewArena(m), pagemem.NewArena(m), nil)
	s = move(s)
	label2 := map[Ref]string{}
	for o, l := range label {
		if r := move(o); r != 0 {
			label2[r] = l
		}
	}
	label = label2
	check("compacted", s, "abc")
	d.SetSelectedIndex(s, 1)
	check("compacted, selected", s, "ab*c")
}

func (d *Document) firstOption(sel Ref) Ref {
	it := optionIter{sel: sel}
	return it.next(d)
}
