package css

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/pagemem"
)

var testProps = Props{
	Lookup: func(name []byte) (uint16, bool) {
		if equalFold(name, "color") {
			return 1, true
		}
		return 0, false
	},
	Valid: func(uint16, *pagemem.Memory, []Token) bool { return true },
}

func parseDoc(t testing.TB, a *pagemem.Arena, src string) *dom.Document {
	d := dom.New(a)
	html.Parse(d, []byte(src), a)
	return d
}

// ids lists the ids of the elements rule i of s matches, in tree order.
func ids(d *dom.Document, s *Sheet, i int) string {
	m := Matcher{Doc: d, Mem: s.Mem, Sel: s.Sels.Slice()}
	r := s.Rules.At(i)
	var out []string
	for n := d.FirstChild(d.Root); n != 0; n = nextInTree(d, n, d.Root) {
		if d.Kind(n) != dom.KindElement {
			continue
		}
		id, ok := d.Attr(n, "id")
		if ok && m.Match(r.Sel, n) {
			out = append(out, string(id))
		}
	}
	return strings.Join(out, " ")
}

const selectDoc = `<!doctype html>
<html id=html lang=en-US><body id=body>
<div id=d1 class="a b" title="hello world" data-x="Foo-bar">
  <p id=p1 class=a>one</p>
  <p id=p2 lang=fr-CA>two</p>
  <span id=s1></span>
  <p id=p3 class="b"><em id=e1>three</em></p>
</div>
<ul id=u1><li id=l1><li id=l2 class=x><li id=l3><li id=l4 class=x><li id=l5></ul>
<a id=a1 href="/x">link</a><a id=a2>anchor</a>
<input id=i1 type=checkbox checked><input id=i2 disabled><input id=i3 required placeholder=x>
<div id=d2 dir=rtl><span id=s2></span></div>
<svg id=svg1><foreignObject id=fo1></foreignObject></svg>
</body></html>`

func TestSelectorMatch(t *testing.T) {
	cases := []struct{ sel, want string }{
		{"p", "p1 p2 p3"},
		{"P", "p1 p2 p3"},
		{"*.a", "d1 p1"},
		{".a.b", "d1"},
		{"#p2", "p2"},
		{"div p", "p1 p2 p3"},
		{"div > em", ""},
		{"p > em", "e1"},
		{"p + p", "p2"},
		{"p ~ p", "p2 p3"},
		{"#p1 ~ *", "p2 s1 p3"},
		{"[title]", "d1"},
		{"[title='hello world']", "d1"},
		{"[title~=world]", "d1"},
		{"[data-x|=foo i]", "d1"},
		{"[data-x|=foo]", ""},
		{"[data-x^=Foo]", "d1"},
		{"[data-x$=bar]", "d1"},
		{"[data-x*=o-b]", "d1"},
		{"[data-x='foo-bar' s]", ""},
		{"[TYPE=CHECKBOX]", "i1"},
		{"li:first-child", "l1"},
		{"li:last-child", "l5"},
		{"li:nth-child(2n+1)", "l1 l3 l5"},
		{"li:nth-child(odd of .x)", "l2"},
		{"li:nth-last-child(2)", "l4"},
		{"li:nth-of-type(even)", "l2 l4"},
		{"span:only-of-type", "s1 s2"},
		{"span:empty", "s1 s2"},
		{"p:not(.a, .b)", "p2"},
		{"p:is(.a, #p3)", "p1 p3"},
		{":where(#p1, #p2)", "p1 p2"},
		{"div:has(> em)", ""},
		{"div:has(em)", "d1"},
		{"p:has(+ span)", "p2"},
		{"p:has(~ p)", "p1 p2"},
		{":root", "html"},
		{":link", "a1"},
		{":any-link", "a1"},
		{":visited", ""},
		{"a:hover", ""},
		{":checked", "i1"},
		{"input:disabled", "i2"},
		{"input:enabled", "i1 i3"},
		{":required", "i3"},
		{":placeholder-shown", "i3"},
		{"p:lang(fr)", "p2"},
		{"p:lang(en)", "p1 p3"},
		{"span:dir(rtl)", "s2"},
		{"foreignObject", "fo1"},
		{"foreignobject", ""},
		{"*|p", "p1 p2 p3"},
		{"p:is(:not(*))", ""},
		{"p::before", "p1 p2 p3"},
		{"p:is(, .a)", "p1"},
	}
	a := newArena(t)
	d := parseDoc(t, a, selectDoc)
	s := NewSheet(a, Media{Width: 800, Height: 600}, testProps)
	var src strings.Builder
	for _, c := range cases {
		fmt.Fprintf(&src, "%s { color: red }\n", c.sel)
	}
	s.Add([]byte(src.String()), "")
	if s.Rules.Len() != len(cases) {
		t.Fatalf("%d rules for %d selectors", s.Rules.Len(), len(cases))
	}
	for i, c := range cases {
		if got := ids(d, s, i); got != c.want {
			t.Errorf("%s: matched %q, want %q", c.sel, got, c.want)
		}
	}
}

func TestInvalidSelectors(t *testing.T) {
	bad := []string{"p:nope", "p::nope", "a[", "#1a", "p >", "> p", "p:not()", "p:has()",
		"ns|p", "p::before span", ":nth-child(n+)", "p:has(:has(a))", "p,", "..a"}
	a := newArena(t)
	for _, sel := range bad {
		s := NewSheet(a, Media{}, testProps)
		s.Add([]byte(sel+" { color: red }"), "")
		if s.Rules.Len() != 0 {
			t.Errorf("%q parsed as a selector", sel)
		}
	}
}

func TestQuirksCase(t *testing.T) {
	a := newArena(t)
	d := parseDoc(t, a, `<p id=Foo class=Bar>x</p>`)
	if d.Mode != dom.Quirks {
		t.Fatal("expected quirks mode")
	}
	s := NewSheet(a, Media{}, testProps)
	s.Add([]byte("#foo {color:red} .bar {color:red} [class=bar] {color:red}"), "")
	for i, want := range []string{"Foo", "Foo", ""} {
		if got := ids(d, s, i); got != want {
			t.Errorf("rule %d: %q, want %q", i, got, want)
		}
	}
}

func TestSpecificity(t *testing.T) {
	spec := func(a, b, c uint32) uint32 { return a<<20 | b<<10 | c }
	cases := []struct {
		sel  string
		want uint32
	}{
		{"*", 0},
		{"li", spec(0, 0, 1)},
		{"ul li", spec(0, 0, 2)},
		{"ul ol+li", spec(0, 0, 3)},
		{"h1 + *[rel=up]", spec(0, 1, 1)},
		{"ul ol li.red", spec(0, 1, 3)},
		{"li.red.level", spec(0, 2, 1)},
		{"#x34y", spec(1, 0, 0)},
		{"#s12:not(FOO)", spec(1, 0, 1)},
		{".foo :is(.bar, #baz)", spec(1, 1, 0)},
		{":where(#a, .b) p", spec(0, 0, 1)},
		{"p:has(#a, .b)", spec(1, 0, 1)},
		{"li:nth-child(2n of .x, #y)", spec(1, 1, 1)},
		{"p::before", spec(0, 0, 2)},
		{"a:hover", spec(0, 1, 1)},
	}
	a := newArena(t)
	s := NewSheet(a, Media{}, testProps)
	for _, c := range cases {
		s.Add([]byte(c.sel+" { color: red }"), "")
	}
	for i, c := range cases {
		if got := s.Rules.At(i).Spec; got != c.want {
			t.Errorf("%s: specificity (%d,%d,%d), want (%d,%d,%d)", c.sel,
				got>>20, got>>10&1023, got&1023, c.want>>20, c.want>>10&1023, c.want&1023)
		}
	}
}

func TestMediaQueries(t *testing.T) {
	cases := []struct {
		q    string
		want bool
	}{
		{"", true},
		{"all", true},
		{"screen", true},
		{"print", false},
		{"not print", true},
		{"only screen and (min-width: 800px)", true},
		{"(min-width: 801px)", false},
		{"(max-width: 50em)", true},
		{"(width >= 800px)", true},
		{"(400px < width < 900px)", true},
		{"(600px > height)", false},
		{"(orientation: landscape)", true},
		{"(prefers-color-scheme: dark)", false},
		{"(prefers-color-scheme: light)", true},
		{"(prefers-reduced-motion: no-preference)", true},
		{"(hover: hover) and (pointer: fine)", true},
		{"(any-hover: none)", false},
		{"screen, print", true},
		{"print, (max-width: 100px)", false},
		{"not (min-width: 1000px)", true},
		{"(min-width: 100px) or (max-width: 10px)", true},
		{"(min-width: calc(400px + 25em))", true},
		{"(min-width: calc(400px + 25.1em))", false},
		{"(width < max(10px, 2 * (100vw - 1px)))", true},
		{"(width <= clamp(1px, 50vw, 2px))", false},
		{"(min-aspect-ratio: calc(2 / 1))", false},
		{"(min-width: calc(1px * 2px))", false},
		{"(min-width: calc(1px + 2))", false},
		{"(min-width: calc(1px / 0))", false},
		{"(min-width: min(1px 2px))", false},
		{"(min-width: calc(1px +", false},
		{"(unknown-feature)", false},
		{"not (unknown-feature)", false},
		{"(aspect-ratio: 4/3)", true},
		{"(min-resolution: 2dppx)", false},
		{"garbage(", false},
	}
	a := newArena(t)
	md := Media{Width: 800, Height: 600}
	for _, c := range cases {
		if got := md.MatchMediaText(a, a.Bytes([]byte(c.q)), uint32(len(c.q))); got != c.want {
			t.Errorf("%q: %v, want %v", c.q, got, c.want)
		}
	}
	md.Dark = true
	for q, want := range map[string]bool{"(prefers-color-scheme: dark)": true, "(prefers-color-scheme: light)": false, "(prefers-color-scheme)": true} {
		if got := md.MatchMediaText(a, a.Bytes([]byte(q)), uint32(len(q))); got != want {
			t.Errorf("dark %q: %v, want %v", q, got, want)
		}
	}
}

func TestRules(t *testing.T) {
	src := `
@charset "utf-8";
@import url(x.css);
p { color: a }
@media print { p { color: b } }
@media screen { p { color: c } }
@supports (color: red) and (not (display: nope)) { p { color: d } }
@supports selector(:has(a)) { p { color: e } }
@layer base, top;
@layer top { p { color: f } }
@layer base { p { color: g } }
@layer { p { color: h } }
@font-face { font-family: x }
p { color: i; nope: j; color: k !important; }
p { color: }
p { --x: {a}; color: l }
`
	a := newArena(t)
	s := NewSheet(a, Media{Width: 800, Height: 600}, Props{
		Lookup: testProps.Lookup,
		Valid: func(_ uint16, m *pagemem.Memory, v []Token) bool {
			return len(v) != 1 || !equalFold(Text(m, &v[0]), "nope")
		},
	})
	var imported []string
	s.Import = func(base string, href []byte) (string, []byte, bool) {
		imported = append(imported, string(href))
		return "x.css", []byte("p { color: imported }"), true
	}
	s.Add([]byte(src), "")
	s.Finish()
	// The memory the parse freed is reused: the rules must not read it.
	junk := pagemem.NewArena(s.Mem)
	for range 64 {
		b := junk.Alloc(pagemem.PageSize/2, 8)
		for i := range s.Mem.Slice(b, pagemem.PageSize/2) {
			s.Mem.SetU8(b+uint32(i), 0xff)
		}
	}
	if !slices.Equal(imported, []string{"x.css"}) {
		t.Errorf("imports %q", imported)
	}
	var got []string
	for i := range s.Rules.Len() {
		r := s.Rules.At(i)
		var b strings.Builder
		for j := range r.NDecls {
			dc := s.Decls.At(int(r.Decls + j))
			v := s.Values(dc)
			for k := range v {
				b.Write(Text(s.Mem, &v[k]))
			}
			if dc.Important != 0 {
				b.WriteString("!")
			}
			if dc.Prop == PropCustom {
				b.WriteString("(custom)")
			}
			b.WriteString(" ")
		}
		got = append(got, fmt.Sprintf("%s@%d", strings.TrimSpace(b.String()), s.Layers.At(int(r.Layer)).Rank))
	}
	want := []string{"imported@4", "a@4", "c@4", "d@4", "e@4", "f@2", "g@1", "h@3", "i k!@4", "a(custom) l@4"}
	if !slices.Equal(got, want) {
		t.Errorf("rules\n got %q\nwant %q", got, want)
	}
}

// A rule whose subject is keyed only by an :is() or :where() of tagged
// selectors is indexed under each tag, once, and nowhere else.
func TestIndexTagAlternatives(t *testing.T) {
	s := NewSheet(newArena(t), Media{}, testProps)
	s.Add([]byte(`:where(h2, h3) {color:red} .a :is(h2, h2.x, H3) {color:red} :is(h2, .x) {color:red} p:is(h2) {color:red}`), "")
	s.Finish()
	count := func(list []Entry, r uint32) int {
		n := 0
		for _, e := range list {
			if e.Rule == r {
				n++
			}
		}
		return n
	}
	h2, h3, p := s.Bucket(KeyTag, HashName([]byte("h2"))), s.Bucket(KeyTag, HashName([]byte("h3"))), s.Bucket(KeyTag, HashName([]byte("p")))
	for r, want := range [][4]int{{1, 1, 0, 0}, {1, 1, 0, 0}, {0, 0, 0, 1}, {0, 0, 1, 0}} {
		got := [4]int{count(h2, uint32(r)), count(h3, uint32(r)), count(p, uint32(r)), count(s.Universal(), uint32(r))}
		if got != want {
			t.Errorf("rule %d: in h2, h3, p, universal %v times, want %v", r, got, want)
		}
	}
}

func TestSheetBOM(t *testing.T) {
	a := newArena(t)
	d := parseDoc(t, a, `<!DOCTYPE html><p id=a>x</p>`)
	s := NewSheet(a, Media{}, testProps)
	s.Add([]byte("\xef\xbb\xbfp {color:red}"), "")
	if got := ids(d, s, 0); got != "a" {
		t.Errorf("matched %q, want a", got)
	}
}

func TestNamespaces(t *testing.T) {
	a := newArena(t)
	d := parseDoc(t, a, selectDoc)
	cases := []struct{ sheet, want string }{
		{`@namespace url(http://www.w3.org/1999/xhtml); [id^=s] { color: red }`, "s1 s2"},
		{`@namespace "http://www.w3.org/2000/svg"; * { color: red }`, "svg1 fo1"},
		{`@namespace svg url("http://www.w3.org/2000/svg"); svg|* { color: red }`, "svg1 fo1"},
		{`@namespace svg "http://www.w3.org/2000/svg"; svg|svg { color: red }`, "svg1"},
		{`@namespace svg "http://www.w3.org/2000/svg"; nope|svg { color: red }`, "(invalid)"},
		{`@namespace h "http://www.w3.org/1999/xhtml"; h|li.x { color: red }`, "l2 l4"},
		{`@namespace "urn:x"; *|svg { color: red }`, "svg1"},
		{`@namespace "urn:x"; svg { color: red }`, ""},
		// The default namespace applies to the subject compound outside
		// :is() and to the others inside it, but not to its own subjects.
		{`@namespace "http://www.w3.org/1999/xhtml"; :is(*|svg *) { color: red }`, ""},
		{`@namespace "http://www.w3.org/1999/xhtml"; *|*:is(*|svg [id]) { color: red }`, "fo1"},
		{`@namespace "http://www.w3.org/1999/xhtml"; *|*:is(*|svg *) { color: red }`, ""},
		{`@namespace "http://www.w3.org/1999/xhtml"; *|*:is(svg *) { color: red }`, ""},
		{`@namespace "http://www.w3.org/1999/xhtml"; *|*:not(.x) > .x { color: red }`, "l2 l4"},
		{`@namespace "http://www.w3.org/1999/xhtml"; *|*:is(.nope, *|svg) { color: red }`, "svg1"},
		// Too late: @namespace must come before every other rule.
		{`p { color: red } @namespace "urn:x"; #p1 { color: red }`, "p1"},
		{`@namespace "http://www.w3.org/2000/svg"; @namespace "http://www.w3.org/1999/xhtml"; #fo1, #p1 { color: red }`, "p1"},
	}
	for _, c := range cases {
		s := NewSheet(a, Media{}, testProps)
		s.Add([]byte(c.sheet), "")
		got := "(invalid)"
		if n := s.Rules.Len(); n > 0 && !strings.HasPrefix(c.sheet, "p ") {
			got = ids(d, s, n-1)
		} else if n == 2 {
			got = ids(d, s, 1)
		}
		if got != c.want {
			t.Errorf("%s matched %q, want %q", c.sheet, got, c.want)
		}
	}
}
