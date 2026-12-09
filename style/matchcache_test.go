package style

import (
	"slices"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/pagemem"
)

// TestMatchCache styles a document again with its rules cached, which
// must give each element the style it had, and checks that the cache is
// kept while the document is unchanged and emptied once it changes.
func TestMatchCache(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	a := pagemem.NewArena(m)
	d := dom.New(a)
	html.Parse(d, []byte(`<style>p{color:red} p:nth-child(2n){color:blue} .x+p{color:green} p:empty::before{content:"e"} div:has(.x) p{font-size:20px} p:first-letter{color:black}</style>
<div><p class=x>a</p><p>b</p><p></p><p id=last>c</p></div>`), a)
	sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
	var last dom.Ref
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.IsHTML(n, dom.TagStyle) {
			sh.Add(d.Data(d.FirstChild(n)), "")
		}
		if id, ok := d.Attr(n, "id"); ok && string(id) == "last" {
			last = n
		}
	}
	sh.Finish()
	var mc MatchCache
	mc.Init(pagemem.NewArena(m))
	type look struct {
		color        uint32
		size         float32
		display      Display
		pseudo, aux0 bool
	}
	styles := func(cached bool) []look {
		Ungenerate(d)
		sa, scratch := pagemem.NewArena(m), pagemem.NewArena(m)
		env := Env{Author: sh}
		if cached {
			env.Matches = &mc
		}
		var k Computer
		k.Compute(d, sa, scratch, env)
		var out []look
		for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
			if d.Kind(n) != dom.KindElement {
				continue
			}
			l := look{pseudo: css.IsPseudo(d, n), aux0: d.Aux(n) == 0}
			if !l.aux0 {
				s := Get(m, d.Aux(n))
				l.color, l.size, l.display = s.Color, s.Size, s.Display
			}
			out = append(out, l)
		}
		return out
	}
	check := func(step string) {
		want := styles(false)
		for i := range 2 {
			got := styles(true)
			if len(got) != len(want) {
				t.Fatalf("%s, pass %d: %d elements, want %d", step, i, len(got), len(want))
			}
			for j := range got {
				if got[j] != want[j] {
					t.Fatalf("%s, pass %d: element %d styled %+v, want %+v", step, i, j, got[j], want[j])
				}
			}
		}
	}
	check("first")
	key, used := mc.key, mc.used
	if used == 0 {
		t.Fatal("nothing cached")
	}
	styles(true)
	if mc.key != key || mc.used != used {
		t.Fatalf("cache not kept: key %+v used %d, was %+v %d", mc.key, mc.used, key, used)
	}
	ua, err := UA()
	if err != nil {
		t.Fatal(err)
	}
	sheets := []*css.Sheet{ua, sh}
	Ungenerate(d)
	d.AddAttr(last, dom.NSNone, []byte("style"), []byte("color:red"))
	d.AddAttr(last, dom.NSNone, []byte("data-x"), []byte("1"))
	if !mc.invalidate(d, sheets) {
		t.Fatal("cache emptied for attributes no selector reads")
	}
	check("style added")
	if mc.key != key || mc.used != used {
		t.Fatalf("cache not kept across style: key %+v used %d, was %+v %d", mc.key, mc.used, key, used)
	}
	Ungenerate(d)
	d.AddAttr(last, dom.NSNone, []byte("class"), []byte("x"))
	if !mc.invalidate(d, sheets) {
		t.Fatal("cache emptied for a class change a :has() reads")
	}
	for p := d.FirstChild(d.Parent(last)); p != 0; p = d.Next(p) {
		if d.Kind(p) == dom.KindElement && mc.find(p) != nil {
			t.Fatal("rules kept of an element whose match reads the :has() the class change reaches")
		}
	}
	check("class added")
	Ungenerate(d)
	d.Hover = last
	check("hovered")
}

// TestMatchInvalidation checks that a change to an element drops the
// rules kept of the elements whose matches it may change, as the
// selectors read what changed, and keeps the others'.
func TestMatchInvalidation(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	a := pagemem.NewArena(m)
	d := dom.New(a)
	html.Parse(d, []byte(`<style>.a .b{color:red} .x{color:blue} .s+p{color:green} li:first-child{color:gray} [data-k]{color:navy}</style>
<div id=d1 class=a><p id=p1 class=b>t</p></div><div id=d2><p id=p2>u</p><p id=p3>v</p></div><ul id=u><li id=l1>1</li><li id=l2>2</li></ul>`), a)
	sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
	ids := map[string]dom.Ref{}
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.IsHTML(n, dom.TagStyle) {
			sh.Add(d.Data(d.FirstChild(n)), "")
		}
		if id, ok := d.Attr(n, "id"); ok {
			ids[string(id)] = n
		}
	}
	sh.Finish()
	var mc MatchCache
	mc.Init(pagemem.NewArena(m))
	style := func() {
		Ungenerate(d)
		var k Computer
		k.Compute(d, pagemem.NewArena(m), pagemem.NewArena(m), Env{Author: sh, Matches: &mc})
		Ungenerate(d)
	}
	style()
	ua, err := UA()
	if err != nil {
		t.Fatal(err)
	}
	sheets := []*css.Sheet{ua, sh}
	step := func(what string, change func(), dropped ...string) {
		t.Helper()
		change()
		if !mc.invalidate(d, sheets) {
			t.Fatalf("%s: cache emptied", what)
		}
		for id, n := range ids {
			if gone := mc.find(n) == nil; gone != slices.Contains(dropped, id) {
				t.Errorf("%s: #%s dropped %v", what, id, gone)
			}
		}
		style()
	}
	class := func(n dom.Ref, v string) {
		for i, at := range d.Attrs(n) {
			if string(d.AttrName(&at)) == "class" {
				d.SetAttrValue(n, i, []byte(v))
				return
			}
		}
		d.AddAttr(n, dom.NSNone, []byte("class"), []byte(v))
	}
	step("class read as subject", func() { class(ids["p2"], "x") }, "p2")
	step("class read by nothing", func() { class(ids["p2"], "x y") })
	step("class read as ancestor", func() { class(ids["d2"], "a") }, "d2", "p2", "p3")
	step("class read as sibling", func() { class(ids["p2"], "x y s") }, "p2", "p3")
	step("class read as sibling taken", func() { class(ids["p2"], "y") }, "p2", "p3")
	step("attribute", func() { d.AddAttr(ids["p1"], dom.NSNone, []byte("data-k"), []byte("1")) }, "p1")
	step("style attribute", func() { d.AddAttr(ids["p1"], dom.NSNone, []byte("style"), []byte("color:red")) })
	step("text", func() { d.SetData(d.FirstChild(ids["p1"]), []byte("w")) })
	step("child", func() { d.Remove(ids["l1"]) }, "l1", "l2")
}

// TestHasInvalidation checks that a change a :has() argument reads drops
// the rules kept of the elements whose matches read the argument from
// the element's ancestors, or from its earlier siblings or theirs for an
// argument that starts with a sibling combinator, and keeps the others'.
func TestHasInvalidation(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	a := pagemem.NewArena(m)
	d := dom.New(a)
	html.Parse(d, []byte(`<style>.card:has(.badge) .title{color:red} .row:has(+ .hot){color:blue} .box:has(> i:empty){color:green}</style>
<div id=o1><p id=o2>z</p></div><div id=c1 class=card><p id=t1 class=title>a</p><span id=s1>x</span></div><div id=c2 class=card><p id=t2 class=title>b</p></div><div id=r1 class=row>r</div><div id=r2 class=row>s</div><div id=b1 class=box><i id=i1>k</i></div>`), a)
	sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
	ids := map[string]dom.Ref{}
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.IsHTML(n, dom.TagStyle) {
			sh.Add(d.Data(d.FirstChild(n)), "")
		}
		if id, ok := d.Attr(n, "id"); ok {
			ids[string(id)] = n
		}
	}
	sh.Finish()
	var mc MatchCache
	mc.Init(pagemem.NewArena(m))
	type look struct {
		id    string
		color uint32
	}
	styles := func(cached bool) []look {
		Ungenerate(d)
		env := Env{Author: sh}
		if cached {
			env.Matches = &mc
		}
		var k Computer
		k.Compute(d, pagemem.NewArena(m), pagemem.NewArena(m), env)
		var out []look
		for id, n := range ids {
			out = append(out, look{id, Get(m, d.Aux(n)).Color})
		}
		Ungenerate(d)
		slices.SortFunc(out, func(x, y look) int { return strings.Compare(x.id, y.id) })
		return out
	}
	styles(true)
	ua, err := UA()
	if err != nil {
		t.Fatal(err)
	}
	sheets := []*css.Sheet{ua, sh}
	step := func(what string, change func(), dropped ...string) {
		t.Helper()
		change()
		if !mc.invalidate(d, sheets) {
			t.Fatalf("%s: cache emptied", what)
		}
		for id, n := range ids {
			if gone := mc.find(n) == nil; gone != slices.Contains(dropped, id) {
				t.Errorf("%s: #%s dropped %v", what, id, gone)
			}
		}
		if got, want := styles(true), styles(false); !slices.Equal(got, want) {
			t.Errorf("%s: styled %v, want %v", what, got, want)
		}
	}
	el := func(name, class string) dom.Ref {
		n := d.NewElement(dom.NSHTML, dom.TagUnknown, []byte(name))
		if class != "" {
			d.AddAttr(n, dom.NSNone, []byte("class"), []byte(class))
		}
		return n
	}
	step("class an argument reads", func() { d.AddAttr(ids["s1"], dom.NSNone, []byte("class"), []byte("badge")) }, "t1")
	step("element put in an anchor", func() { d.Append(ids["c2"], el("b", "badge")) }, "t2")
	step("class a sibling argument reads", func() {
		for i, at := range d.Attrs(ids["r2"]) {
			if string(d.AttrName(&at)) == "class" {
				d.SetAttrValue(ids["r2"], i, []byte("row hot"))
			}
		}
	}, "r1")
	step("text taken from an argument's element", func() { d.Remove(d.FirstChild(ids["i1"])) }, "b1")
	// The UA sheet's structural pseudo-classes reach the children of the
	// element whose children change.
	step("element put where no argument reads", func() { d.Append(ids["o1"], el("b", "")) }, "o2")
	step("element taken from an anchor", func() { d.Remove(ids["s1"]) }, "s1", "t1")
}
