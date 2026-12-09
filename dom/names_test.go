package dom

import (
	"math/rand/v2"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// TestNameCounts checks the counts of the names elements give their
// window, and the names WatchDocumentNames reports they give their
// document, against the tree after each of many random changes to it and
// to elements' attributes, in and out of the tree.
func TestNameCounts(t *testing.T) {
	m, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	d := New(pagemem.NewArena(m))
	watched := map[string]bool{}
	d.WatchDocumentNames(func(name []byte, added bool) {
		if watched[string(name)] == added {
			t.Fatalf("%q reported added %v twice", name, added)
		}
		watched[string(name)] = added
	})
	html := d.NewElement(NSHTML, TagHTML, nil)
	d.Append(d.Root, html)
	els := []Ref{html}
	names := []string{"a", "b", "c"}
	tags := []Tag{TagDiv, TagForm, TagImg, TagObject, TagIframe, TagEmbed, TagInput, TagSelect}
	rng := rand.New(rand.NewPCG(1, 2))
	pick := func() Ref { return els[rng.IntN(len(els))] }
	inside := func(n, of Ref) bool {
		for ; n != 0; n = d.Parent(n) {
			if n == of {
				return true
			}
		}
		return false
	}
	attr := func() string { return [...]string{"id", "name", "class"}[rng.IntN(3)] }
	for step := range 20000 {
		switch rng.IntN(9) {
		case 0:
			ns := NSHTML
			if rng.IntN(5) == 0 {
				ns = NSSVG
			}
			n := d.NewElement(ns, tags[rng.IntN(len(tags))], nil)
			for range rng.IntN(3) {
				d.AddAttr(n, NSNone, []byte(attr()), []byte(names[rng.IntN(3)]))
			}
			els = append(els, n)
		case 1:
			if c, p := pick(), pick(); c != html && !inside(p, c) {
				d.Remove(c)
				d.InsertBefore(p, c, d.FirstChild(p))
			}
		case 2:
			if c := pick(); c != html {
				d.Remove(c)
			}
		case 3:
			if from, to := pick(), pick(); !inside(to, from) {
				d.MoveChildren(from, to)
			}
		case 4:
			d.AddAttr(pick(), NSNone, []byte(attr()), []byte(names[rng.IntN(3)]))
		case 5:
			if n := pick(); len(d.Attrs(n)) > 0 {
				d.SetAttrValue(n, rng.IntN(len(d.Attrs(n))), []byte(names[rng.IntN(3)]))
			}
		case 6:
			if n := pick(); len(d.Attrs(n)) > 0 {
				d.RemoveAttr(n, rng.IntN(len(d.Attrs(n))))
			}
		case 7:
			n, c := pick(), 1+rng.IntN(2)
			d.SetAttrs(n, c)
			for i := range c {
				d.SetAttr(n, i, NSNone, []byte(attr()), []byte(names[rng.IntN(3)]))
			}
		case 8:
			n := pick()
			a, v := attr(), names[rng.IntN(3)]
			recs, base := d.NewAttrs(n, 1, []byte(a+v))
			recs[0] = Attr{Name: base, NameLen: uint32(len(a)), Value: base + uint32(len(a)), ValueLen: uint32(len(v))}
			d.AttrsSet(n)
		}
		for _, name := range names {
			var window, document, form bool
			for n := d.FirstChild(d.Root); n != 0; {
				id, nm := d.WindowNames(n)
				window = window || string(id) == name || string(nm) == name
				form = form || string(d.controlName(n)) == name
				id, nm = d.DocumentNames(n)
				document = document || string(id) == name || string(nm) == name
				if k := d.FirstChild(n); k != 0 {
					n = k
					continue
				}
				for n != 0 && d.Next(n) == 0 {
					n = d.Parent(n)
				}
				if n != 0 {
					n = d.Next(n)
				}
			}
			if d.HasWindowName(name) != window || watched[name] != document || d.HasFormName(name) != (window || form) {
				t.Fatalf("step %d: %q window %v document %v form %v, counted %v %v %v", step, name, window, document, window || form,
					d.HasWindowName(name), watched[name], d.HasFormName(name))
			}
		}
	}
}

// TestNamesTable checks the table of name counts against a map through
// many random additions and removals of hundreds of names, which grow it
// and free slots among others.
func TestNamesTable(t *testing.T) {
	m, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := pagemem.NewArena(m)
	var ns names
	want := map[string]int32{}
	rng := rand.New(rand.NewPCG(3, 4))
	for step := range 200000 {
		name := []byte{byte('a' + rng.IntN(26)), byte('a' + rng.IntN(26))}
		delta := int32(1)
		if want[string(name)] > 0 && rng.IntN(2) == 0 {
			delta = -1
		}
		was := want[string(name)]
		if got := ns.add(a, name, delta); got != (was == 0 || was+delta == 0) {
			t.Fatalf("step %d: add %q %d reported %v with count %d", step, name, delta, got, was)
		}
		if want[string(name)] += delta; want[string(name)] == 0 {
			delete(want, string(name))
		}
		if ns.n != len(want) {
			t.Fatalf("step %d: %d names, want %d", step, ns.n, len(want))
		}
		if step%997 == 0 {
			for i := range 26 * 26 {
				k := []byte{byte('a' + i/26), byte('a' + i%26)}
				if ns.has(nameHash(k)) != (want[string(k)] > 0) {
					t.Fatalf("step %d: has %q %v, want %v", step, k, ns.has(nameHash(k)), want[string(k)] > 0)
				}
			}
		}
	}
}
