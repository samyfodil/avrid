package style

import (
	"math"
	"slices"
	"testing"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/pagemem"
)

const (
	red   = 0xff0000ff
	green = 0xff008000
	blue  = 0xffff0000
	black = 0xff000000
)

// styled computes the styles of src (its <style> elements as author sheets)
// and returns a lookup of elements by id.
func styled(t *testing.T, src string) func(id string) *Style {
	f := styledFull(t, src)
	return func(id string) *Style { return f(id).Style }
}

// full is a style with its Ext fields alongside.
type full struct {
	*Style
	*Ext
	m *pagemem.Memory
}

func styledFull(t *testing.T, src string) func(id string) full {
	return styledWith(t, src, nil)
}

func styledWith(t *testing.T, src string, families []Family) func(id string) full {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	a := pagemem.NewArena(m)
	d := dom.New(a)
	html.Parse(d, []byte(src), a)
	sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
	byID := map[string]dom.Ref{}
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.Kind(n) != dom.KindElement {
			continue
		}
		if d.IsHTML(n, dom.TagStyle) {
			sh.ScopeRoot = d.Parent(n)
			sh.Add(d.Data(d.FirstChild(n)), "")
		}
		if id, ok := d.Attr(n, "id"); ok {
			byID[string(id)] = n
		}
	}
	Compute(d, a, a, Env{Author: sh, Width: 800, Height: 600, Families: families})
	return func(id string) full {
		n, ok := byID[id]
		if !ok {
			t.Fatalf("no element %q", id)
		}
		st := Of(d, n)
		return full{st, st.X(d.Mem), d.Mem}
	}
}

func next(d *dom.Document, n dom.Ref) dom.Ref {
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for ; n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

func TestCascadeOrder(t *testing.T) {
	s := styled(t, `<!doctype html><style>
#a { color: red } p { color: green }
p.b { color: green } p { color: red }
#c { color: green !important } #c { color: red }
p.d { color: green !important } #d { color: red }
#e { color: red !important }
@layer one { #f { color: red } } p { color: green }
@layer one { #g { color: green !important } } #g { color: red !important }
@layer x, y; @layer y { #h { color: green } } @layer x { #h { color: red } }
@layer x, y; @layer y { #i { color: red !important } } @layer x { #i { color: green !important } }
#j { color: green } #j { color: re }
p#k { color: red } p#k { color: green }
</style>
<p id=a style="color: green">a</p>
<p id=b class=b>b</p>
<p id=c>c</p>
<p id=d class=d>d</p>
<p id=e style="color: green !important">e</p>
<p id=f>f</p>
<p id=g>g</p>
<p id=h>h</p>
<p id=i>i</p>
<p id=j>j</p>
<p id=k>k</p>
`)
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"} {
		if c := s(id).Color; c != green {
			t.Errorf("#%s: color %08x, want green", id, c)
		}
	}
}

func TestScope(t *testing.T) {
	s := styled(t, `<!doctype html><style>
p { color: green }
@scope (.card) to (.slot) {
  p { color: red }
  :scope > p.top { color: green }
}
@scope (.inner) { p.prox { color: green } }
@scope (.outer) { p.prox { color: red } }
@scope (.n1) { @scope (.n2) { p { color: red } } }
@scope (.card) { .x > p { color: green } }
@scope (#ex) { body :scope p { color: green } }
@scope (body :scope) { p { color: red } }
</style>
<div class=card><p id=a class=top>a</p><div class=slot><p id=b>b</p></div><p id=c>red</p></div>
<div class=outer><div class=inner><p id=d class=prox>d</p></div></div>
<div class=n1><div class=n2><p id=e>red</p></div></div>
<div class=n2><p id=f>f</p></div>
<div class=x><div class=card><p id=g>red</p></div></div>
<div id=ex><p id=h>h</p></div>
<div><style>@scope { p { color: green } }</style><p id=i>i</p></div><p id=j>j</p>
`)
	for id, want := range map[string]uint32{"a": green, "b": green, "c": red, "d": green, "e": red, "f": green, "g": red, "h": green, "i": green, "j": green} {
		if c := s(id).Color; c != want {
			t.Errorf("#%s: color %08x, want %08x", id, c, want)
		}
	}
}

func TestKeywords(t *testing.T) {
	s := styled(t, `<!doctype html><style>
div { color: green; margin-left: 7px; border-left: 3px solid blue }
#a { color: initial } #b { color: inherit } #c { color: unset; margin-left: unset }
#d { margin-left: inherit } #e { display: revert !important } #f { all: unset }
#g { color: red; color: revert }
h1#h { margin-top: 1px; margin-top: revert }
</style>
<div><span id=a></span><span id=b></span><span id=c></span><span id=d></span>
<p id=e style="display: inline"></p><p id=f></p><a href=x id=g></a><h1 id=h></h1></div>`)
	if c := s("a").Color; c != black {
		t.Errorf("initial: %08x", c)
	}
	if c := s("b").Color; c != green {
		t.Errorf("inherit: %08x", c)
	}
	if st := s("c"); st.Color != green || st.Margin[Left] != 0 {
		t.Errorf("unset: %08x %v", st.Color, st.Margin)
	}
	if m := s("d").Margin[Left]; m != 7 {
		t.Errorf("inherit margin: %v", m)
	}
	if d := s("e").Display; d != DisplayBlock {
		t.Errorf("revert display: %v", d)
	}
	if st := s("f"); st.Display != DisplayInline || st.Color != green || st.Margin != [4]float32{} {
		t.Errorf("all: unset: display %v color %08x margin %v", st.Display, st.Color, st.Margin)
	}
	if c := s("g").Color; c != 0xffee0000 {
		t.Errorf("revert to the UA link color: %08x", c)
	}
	if m := s("h").Margin[Top]; m != 21.4375 {
		t.Errorf("revert margin: %v", m)
	}
}

func TestVariables(t *testing.T) {
	s := styled(t, `<!doctype html><style>
:root { --g: green; --size: 10px; --pair: 1px 2px }
#a { color: var(--g) }
#b { color: var(--nope, green) }
#c { --x: var(--y); --y: var(--x); color: red; color: var(--x, green) }
#d { color: var(--nope) }
#e { --c: var(--g); color: var(--c) }
#f { margin: var(--pair) var(--size) }
#g { font-size: var(--size); margin-left: calc(var(--size) * 2 + 1em) }
#h { --empty:; color: red; color: var(--empty) }
#i { --G: red; color: var(--g) }
#j { color: var(--nope, var(--g)) }
#k { --a: var(--g) !important; color: var(--a) }
</style>
<div style="color: green">
<p id=a></p><p id=b></p><p id=c></p><p id=d></p><p id=e></p><p id=f></p>
<p id=g></p><p id=h></p><p id=i></p><p id=j></p><p id=k></p>
</div>`)
	for _, id := range []string{"a", "b", "c", "d", "e", "h", "i", "j", "k"} {
		if c := s(id).Color; c != green {
			t.Errorf("#%s: color %08x, want green", id, c)
		}
	}
	if m := s("f").Margin; m != [4]float32{1, 2, 10, 2} {
		t.Errorf("var() in a shorthand: margin %v", m)
	}
	if st := s("g"); st.Size != 10 || st.Margin[Left] != 30 {
		t.Errorf("var() in calc(): size %v margin-left %v", st.Size, st.Margin[Left])
	}
}

// TestCacheKeys styles elements alike but for the custom properties in
// scope or their attributes, and elements that declare custom properties
// where the cache or a sibling gives the style.
func TestCacheKeys(t *testing.T) {
	full := styledFull(t, `<!doctype html><style>
.t { --c: green } p { color: var(--c, red) }
.x { --d: green } .y { --d: blue } span { color: var(--d) }
[data-w] { width: attr(data-w px) }
</style>
<div><div class=t><p id=a></p></div><div class=t><p id=b></p></div></div>
<section><div class=t><p id=c></p></div></section><section><div class=t><p id=d></p></div></section>
<div><div class=x><span id=e></span></div><div class=y><span id=f></span></div></div>
<div><div data-w=10 id=g></div></div><div><div data-w=20 id=h></div></div>
<div><p style="color: olive" id=i></p></div><div><p style="color: green" id=j></p></div>
<div class=x><b style="color: var(--d)" id=k></b></div><div class=y><b style="color: var(--d)" id=l></b></div>
<div class=t><i style="--c: blue"><p id=m></p></i></div><div class=t><i style="--c: blue"><p id=n></p></i></div>
<svg><rect fill=lime id=o /></svg><svg><rect fill=blue id=p /></svg>`)
	s := func(id string) *Style { return full(id).Style }
	for _, id := range []string{"a", "b", "c", "d", "e", "j", "k"} {
		if c := s(id).Color; c != green {
			t.Errorf("#%s: color %08x, want green", id, c)
		}
	}
	for _, id := range []string{"f", "l", "m", "n"} {
		if c := s(id).Color; c != blue {
			t.Errorf("#%s: color %08x, want blue", id, c)
		}
	}
	if f := full("p").Paint.Fill; f != blue {
		t.Errorf("#p: fill %08x, want blue", f)
	}
	if w := s("h").Width; w != 20 {
		t.Errorf("attr(): width %v", w)
	}
}

// TestCacheContents styles a document again with the styles retained, so
// that its element of display: contents comes from the cache, and checks
// it is still taken out of the tree.
func TestCacheContents(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := pagemem.NewArena(m)
	d := dom.New(a)
	html.Parse(d, []byte(`<!doctype html><style>.c { display: contents }</style><div><span class=c><b>x</b></span></div>`), a)
	sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
	var b dom.Ref
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		switch {
		case d.IsHTML(n, dom.TagStyle):
			sh.Add(d.Data(d.FirstChild(n)), "")
		case d.IsHTML(n, dom.TagB):
			b = n
		}
	}
	var k Computer
	for i := range 2 {
		k.Compute(d, a, a, Env{Author: sh, Width: 800, Height: 600, Retain: true})
		if p := d.Parent(b); !d.IsHTML(p, dom.TagDiv) {
			t.Fatalf("styling %d: <b> in <%s>, want <div>", i, d.Name(p))
		}
		d.Rewrap()
	}
}

// TestRetainedRefs styles a document again with the styles retained, its
// elements uncached and cached, with values kept in records of their own,
// and checks each gets the style ref it had and nothing is allocated.
func TestRetainedRefs(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a, st, scratch := pagemem.NewArena(m), pagemem.NewArena(m), pagemem.NewArena(m)
	d := dom.New(a)
	html.Parse(d, []byte(`<!doctype html><style>
html, td { box-shadow: 1px 2px 3px red; filter: blur(2px); grid-template-columns: 1fr [a] 20px;
  grid-template-areas: "x y"; clip-path: circle(40%); mask: url(#mask); transform: rotateX(10deg);
  background: linear-gradient(red, blue), url(a.png); background-position: 1px 2px, 3px 4px }
.s { box-shadow: 0 0 4px blue, 1px 1px green } .f { filter: drop-shadow(1px 1px 2px red) brightness(0.5) }
.g { display: grid; grid-template-columns: 1fr [a] 20px; grid-template-areas: "x y" }
.c { clip-path: circle(40%) } .u { clip-path: url(#clip); mask: url(#mask) }
.b { background: linear-gradient(red, blue), url(a.png); background-position: 1px 2px, 3px 4px }
.t { transform: rotateX(10deg) translateZ(4px) } .v { --x: 3px; margin: var(--x) }
</style><div class="s f g"><p class=c>x</p><p class=u>y</p></div><div class="s f g"><p class=c>x</p></div>
<div class=b><span class=t></span></div><div class=v><b class=s></b></div>
<svg><rect stroke-dasharray="2 3" class=u /></svg><table><tr><td class=s>z</td></tr></table>`), a)
	sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
	var els []dom.Ref
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.Kind(n) != dom.KindElement {
			continue
		}
		if d.IsHTML(n, dom.TagStyle) {
			sh.Add(d.Data(d.FirstChild(n)), "")
		}
		els = append(els, n)
	}
	var k Computer
	env := Env{Author: sh, Width: 800, Height: 600, Retain: true}
	k.Compute(d, st, scratch, env)
	scratch.Reset()
	refs := make([]pagemem.Ref, len(els))
	for i, n := range els {
		refs[i] = d.Aux(n)
	}
	mark := st.Mark()
	k.Compute(d, st, scratch, env)
	for i, n := range els {
		if r := d.Aux(n); r != refs[i] {
			t.Errorf("<%s> styled again: ref %d, was %d", d.Name(n), r, refs[i])
		}
	}
	if st.Mark() != mark {
		t.Errorf("styling again allocated: %+v, was %+v", st.Mark(), mark)
	}
}

// TestColorMix checks color-mix() against the colors Chrome paints.
func TestColorMix(t *testing.T) {
	s := styled(t, `<!doctype html><style>
#a { color: color-mix(in srgb, red, blue) }
#b { color: color-mix(in oklab, red 30%, blue) }
#c { color: color-mix(in oklch, red, blue) }
#d { color: color-mix(in oklch longer hue, red, blue) }
#e { color: color-mix(in lch, white, blue) }
#f { color: color-mix(in hsl, red 20%, lime 20%) }
#g { color: color-mix(in srgb, red 40%, transparent) }
#h { color: green; color: color-mix(in oklab, red 150%, blue) }
#i { --c: red; color: color-mix(in srgb, var(--c) 40%, #fff) }
</style><p id=a></p><p id=b></p><p id=c></p><p id=d></p><p id=e></p><p id=f></p><p id=g></p><p id=h></p><p id=i></p>`)
	for id, want := range map[string]uint32{
		"a": 0xff800080, "b": 0xffc84b5d, "c": 0xffc200ba, "d": 0xff009300, "e": 0xffff89af,
		"f": 0x6600ffff, "g": 0x660000ff, "h": green, "i": 0xff9999ff,
	} {
		if c := s(id).Color; c != want {
			t.Errorf("#%s: color %08x, want %08x", id, c, want)
		}
	}
}

// TestColorMixCurrentColor checks currentColor in color-mix(): the
// element's color, or in color its parent's, as Chrome resolves it, so
// that docker.com's boxed eyebrows keep their 1px border.
func TestColorMixCurrentColor(t *testing.T) {
	s := styled(t, `<!doctype html><style>
#a { color: #101010; border: 1px solid color-mix(in oklab, currentColor 32%, transparent) }
#b { color: blue; background: color-mix(in srgb, currentColor, red) }
#p { color: red } #c { color: color-mix(in srgb, currentColor 40%, transparent) }
#d { border-color: color-mix(in srgb, currentColor, white); color: blue }
</style><p id=a></p><p id=b></p><div id=p><p id=c></p></div><p id=d></p>`)
	if a := s("a"); a.Border != [4]float32{1, 1, 1, 1} || a.BorderColor[0] != 0x52101010 {
		t.Errorf("#a: border %v color %08x, want 1px of 52101010", a.Border, a.BorderColor[0])
	}
	if c := s("b").Background; c != 0xff800080 {
		t.Errorf("#b: background %08x, want ff800080", c)
	}
	if c := s("c").Color; c != 0x660000ff {
		t.Errorf("#c: color %08x, want 660000ff", c)
	}
	if c := s("d").BorderColor[0]; c != 0xffff8080 {
		t.Errorf("#d: border color %08x, want ffff8080", c)
	}
}

// TestFormControlText checks that form controls take normal letter and
// word spacing, no text-transform and no text-shadow from the UA sheet, as
// Chrome's computes them, where meter and progress inherit them: docker.com's
// footer view toggle sets its buttons' parent's letter-spacing.
func TestFormControlText(t *testing.T) {
	s := styled(t, `<!doctype html><div style="letter-spacing:2px;word-spacing:3px;text-transform:uppercase;text-shadow:1px 1px red">
<button id=b>ab</button><input id=i><select id=s></select><textarea id=t></textarea><meter id=m></meter></div>`)
	for _, id := range []string{"b", "i", "s", "t"} {
		if st := s(id); st.LetterSpacing != 0 || st.WordSpacing != 0 || st.TextTransform != TransformNone || st.TextShadow != 0 {
			t.Errorf("#%s: letter-spacing %v word-spacing %v text-transform %v text-shadow %v", id, st.LetterSpacing, st.WordSpacing, st.TextTransform, st.TextShadow)
		}
	}
	if st := s("m"); st.LetterSpacing != 2 || st.WordSpacing != 3 || st.TextTransform == TransformNone || st.TextShadow == 0 {
		t.Errorf("#m: letter-spacing %v word-spacing %v text-transform %v text-shadow %v", st.LetterSpacing, st.WordSpacing, st.TextTransform, st.TextShadow)
	}
}

func TestValues(t *testing.T) {
	s := styled(t, `<!doctype html><style>
html { font-size: 20px }
#a { font-size: 2em; margin-left: 1rem; padding-left: 10vw; margin-top: 1in; margin-right: 12pt; margin-bottom: 2.54cm }
#b { width: calc(100px - 2em); height: clamp(10px, 50vh, 100px); min-width: max(1px, 3px) }
#c { color: rgb(0 128 0) } #d { color: hsl(120deg 100% 25%) } #e { color: #008000 }
#f { color: rgba(0, 128, 0, 1) } #g { color: oklch(51.975% 0.17686 142.495) }
#h { font: italic bold 12px/2 monospace }
#i { border: 2px dashed currentColor; color: green }
#j { font-weight: bolder } #k { text-transform: uppercase; visibility: hidden; opacity: 0.5 }
#l { display: flow-root; float: left; position: relative; top: 3px; z-index: 2 }
</style>
<div id=a></div><div id=b></div><p id=c></p><p id=d></p><p id=e></p><p id=f></p>
<p id=g></p><p id=h></p><p id=i></p><b><span id=j></span></b><p id=k></p><p id=l></p>`)
	if st := s("a"); st.Size != 40 || st.Margin != [4]float32{96, 16, 96, 20} || st.Pad[Left] != 80 {
		t.Errorf("lengths: size %v margin %v padding %v", st.Size, st.Margin, st.Pad)
	}
	if st := s("b"); st.Width != 60 || st.Height != 100 || st.MinWidth != 3 {
		t.Errorf("math: width %v height %v min %v", st.Width, st.Height, st.MinWidth)
	}
	for _, id := range []string{"c", "d", "e", "f", "g", "i"} {
		if c := s(id).Color; c != green {
			t.Errorf("#%s: color %08x, want green", id, c)
		}
	}
	if st := s("h"); st.Size != 12 || st.Weight != 700 || st.Face&(italic|mono) != italic|mono || st.LineHeight != 2 {
		t.Errorf("font shorthand: size %v weight %v face %v line-height %v", st.Size, st.Weight, st.Face, st.LineHeight)
	}
	if st := s("i"); st.Border[Left] != 2 || st.BorderColor[Left] != 0 || st.SideStyle[Left] == BorderNone {
		t.Errorf("border: %v %08x %v", st.Border, st.BorderColor, st.SideStyle)
	}
	if w := s("j").Weight; w != 900 {
		t.Errorf("bolder: %v", w)
	}
	if st := s("k"); st.TextTransform == 0 || st.Flags&Hidden == 0 || st.Opacity != 0.5 {
		t.Errorf("text-transform %v flags %x opacity %v", st.TextTransform, st.Flags, st.Opacity)
	}
	if st := s("l"); st.Flags&NewBFC == 0 || st.Float == 0 || st.Position == 0 || st.Inset[Top] != 3 || st.ZIndex != 2 {
		t.Errorf("flow-root/float/position: %+v", st)
	}
}

func TestTagAlternativesCascade(t *testing.T) {
	s := styled(t, `<!doctype html><style>
:where(h2, h3) { color: red } h2, h3 { color: green }
.k :is(h2, p) { color: green }
:is(h3, h4) { color: blue }
</style>
<h2 id=a>a</h2><h3 id=b>b</h3><div class=k><p id=c>c</p></div><h4 id=d>d</h4>
`)
	for id, want := range map[string]uint32{"a": green, "b": blue, "c": green, "d": blue} {
		if c := s(id).Color; c != want {
			t.Errorf("#%s: color %08x, want %08x", id, c, want)
		}
	}
}

// ::before and ::after rules that don't set content create no boxes, and
// leave sibling style sharing and the style cache on; one that does still
// gets its box, with the other rules applied.
func TestPseudoWithoutContent(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := pagemem.NewArena(m)
	d := dom.New(a)
	html.Parse(d, []byte(`<!doctype html><p>a</p><p>b</p><p class=x>c</p><div>d</div>`), a)
	sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
	sh.Add([]byte(`*, *::before, *::after { box-sizing: border-box } p::after { color: red }
.x::before { content: "y" } *::before { color: green } div::before { all: inherit }`), "")
	Compute(d, a, a, Env{Author: sh, Width: 800, Height: 600})
	var got []string
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.Kind(n) != dom.KindElement || d.NS(n) != dom.NSNone {
			continue
		}
		got = append(got, string(d.Name(d.Parent(n)))+string(d.Name(n)))
		if string(d.Name(n)) == "::before" && Of(d, n).Color != green {
			t.Errorf("%s::before color %08x, want green", d.Name(d.Parent(n)), Of(d, n).Color)
		}
	}
	if want := []string{"p::before"}; !slices.Equal(got, want) {
		t.Errorf("pseudo-elements %q, want %q", got, want)
	}
}

func TestFlexProperties(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#c { display: flex; flex-flow: column wrap-reverse; justify-content: space-between;
     align-items: baseline; align-content: safe center; gap: 10px 5% }
#a { flex: 2; order: -3; align-self: flex-end; min-width: 0 }
#b { flex: 1 0 30px; display: inline; float: left }
#d { flex: none; display: inline-flex }
#e { flex: auto; flex-basis: content; min-height: 10px }
#f { flex: 0 1; flex-grow: -1; justify-content: left }
#g { flex: 1 1 0; display: inline flex }
</style>
<div id=c><p id=a>a</p><span id=b>b</span><span id=d>d</span><i id=e>e</i><i id=f>f</i></div>
<div id=g></div>`)
	c := s("c")
	if c.Flags&FlexBox == 0 || c.Flags&NewBFC == 0 || c.Display != DisplayBlock {
		t.Errorf("display: flex = %d %#x", c.Display, c.Flags)
	}
	if c.Flex&FlexDirection != FlexColumn || c.Flex&(FlexWrap|FlexWrapReverse) != FlexWrap|FlexWrapReverse {
		t.Errorf("flex-flow = %#x", c.Flex)
	}
	if c.Justify != BoxSpaceBetween || c.AlignItems != BoxBaseline || c.AlignContent != BoxCenter {
		t.Errorf("alignment = %d %d %d", c.Justify, c.AlignItems, c.AlignContent)
	}
	if c.RowGap != 10 || c.ColumnGap != 5 || c.Flex&FlexPctColumnGap == 0 || c.Flex&FlexPctRowGap != 0 {
		t.Errorf("gap = %v %v %#x", c.RowGap, c.ColumnGap, c.Flex)
	}
	if c.Flags&(AutoMinWidth|AutoMinHeight) != AutoMinWidth|AutoMinHeight {
		t.Errorf("min sizes not auto: %#x", c.Flags)
	}
	a := s("a")
	if a.Grow != 2 || a.Shrink != 1 || a.Basis != 0 || a.Flex&FlexPctBasis == 0 || a.Order != -3 ||
		a.AlignSelf != BoxFlexEnd || a.Flags&AutoMinWidth != 0 || a.Flags&FlexItem == 0 {
		t.Errorf("#a: %+v %+v", *a.Style, *a.Ext)
	}
	b := s("b")
	if b.Grow != 1 || b.Shrink != 0 || b.Basis != 30 || b.Flex&FlexPctBasis != 0 ||
		b.Display != DisplayBlock || b.Float != FloatNone {
		t.Errorf("#b: %+v %+v", *b.Style, *b.Ext)
	}
	d := s("d")
	if d.Grow != 0 || d.Shrink != 0 || d.Basis != Auto || d.Display != DisplayBlock || d.Flags&FlexBox == 0 {
		t.Errorf("#d: %+v %+v", *d.Style, *d.Ext)
	}
	e := s("e")
	if e.Grow != 1 || e.Shrink != 1 || e.Basis != BasisContent || e.Flags&AutoMinHeight != 0 || e.MinHeight != 10 {
		t.Errorf("#e: %+v %+v", *e.Style, *e.Ext)
	}
	f := s("f")
	if f.Grow != 0 || f.Shrink != 1 || f.Basis != 0 || f.Justify != BoxStart {
		t.Errorf("#f: %+v %+v", *f.Style, *f.Ext)
	}
	g := s("g")
	if g.Display != DisplayInlineBlock || g.Flags&FlexBox == 0 || g.Flags&NewBFC == 0 ||
		g.Grow != 1 || g.Basis != 0 || g.Flex&FlexPctBasis != 0 {
		t.Errorf("#g: %+v %+v", *g.Style, *g.Ext)
	}
}

func TestDisplayKeywords(t *testing.T) {
	s := styled(t, `<!doctype html><style>
#a { display: flow-root list-item }
#b { display: list-item block flow }
#c { display: block flow-root }
#d { display: inline table }
#e { display: inline flow-root }
#f { display: list-item flex }
#g { display: block inline }
#h { display: list-item list-item }
</style><p id=a><p id=b><p id=c><p id=d><p id=e><p id=f><p id=g><p id=h>`)
	for _, c := range []struct {
		id  string
		d   Display
		bfc bool
	}{
		{"a", DisplayListItem, true}, {"b", DisplayListItem, false}, {"c", DisplayBlock, true},
		{"d", DisplayInlineTable, false}, {"e", DisplayInlineBlock, false},
		{"f", DisplayBlock, false}, {"g", DisplayBlock, false}, {"h", DisplayBlock, false},
	} {
		st := s(c.id)
		if st.Display != c.d || (st.Flags&NewBFC != 0) != c.bfc {
			t.Errorf("#%s: display %d flags %#x, want %d bfc %v", c.id, st.Display, st.Flags, c.d, c.bfc)
		}
	}
}

func TestIntrinsicSizes(t *testing.T) {
	s := styled(t, `<!doctype html><style>
#a { height: 9px; height: fit-content; max-height: 5px; max-height: min-content; min-width: 3px; min-width: max-content }
#b { width: 50%; width: stretch; max-height: fit-content(4px); max-height: stretch; min-height: 2px; min-height: -webkit-fill-available }
</style><p id=a><p id=b>`)
	a, b := s("a"), s("b")
	if a.Height != Auto || a.MaxHeight != MaxContent || a.MinWidth != 0 || a.Flags&AutoMinWidth == 0 {
		t.Errorf("#a: height %v max-height %v min-width %v flags %#x", a.Height, a.MaxHeight, a.MinWidth, a.Flags)
	}
	if b.Width != Auto || b.Flags&(PctWidth|FitContent|AutoMinHeight) != 0 || b.MaxHeight != Auto || b.MinHeight != 0 {
		t.Errorf("#b: width %v max-height %v min-height %v flags %#x", b.Width, b.MaxHeight, b.MinHeight, b.Flags)
	}
}

func TestVerticalAlignShift(t *testing.T) {
	s := styled(t, `<!doctype html><style>
#a { vertical-align: 10px }
#b { vertical-align: calc(50% - 2px); line-height: 20px }
#c { display: inline-block; vertical-align: -1em; font-size: 10px }
#e { vertical-align: 50% }
</style><p><span id=a><i id=d>x</i></span><span id=b>y</span><sup><span id=c><b id=f>z</b></span></sup><span id=e>w</span><span id=g style="display:block">v</span>`)
	for _, c := range []struct {
		id    string
		shift float32
	}{
		{"a", -10}, {"d", -10}, {"b", -8}, {"c", 10 - float32(16*64/3+64)/64}, {"f", 0}, {"e", 0}, {"g", 0},
	} {
		if got := s(c.id).Shift; math.Abs(float64(got-c.shift)) > 1e-4 {
			t.Errorf("#%s: shift %v, want %v", c.id, got, c.shift)
		}
	}
}

func TestTableLayout(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#a { table-layout: fixed }
#b { table-layout: fixed; table-layout: fixed auto }
#c { table-layout: fixed; table-layout: auto }
</style><table id=a></table><table id=b></table><table id=c></table>`)
	if a := s("a"); a.Ext == nil || !a.Ext.TableFixed {
		t.Errorf("#a: table-layout: fixed not set")
	}
	if b := s("b"); b.Ext == nil || !b.Ext.TableFixed {
		t.Errorf("#b: an invalid table-layout overrode fixed")
	}
	if c := s("c"); c.Ext != nil && c.Ext.TableFixed {
		t.Errorf("#c: table-layout: auto left it fixed")
	}
}

func TestDirection(t *testing.T) {
	s := styled(t, `<!doctype html><style>
#r { direction: rtl; margin-inline-start: 5px; padding-inline: 1px 2px; border-inline-end: 3px solid; float: inline-start; text-align: end }
#l { direction: ltr; margin-inline-start: 5px; padding-inline: 1px 2px; float: inline-start }
#m { text-align: match-parent }
#n { direction: sideways; text-align: start }
</style>
<div id=r><p id=i>x</p><p id=m>y</p><p id=n>z</p></div><div id=l></div><div dir=RTL id=a></div><bdo dir=ltr id=b></bdo>`)
	r := s("r")
	if !r.RTL() || r.Align&AlignText != AlignEnd {
		t.Errorf("#r align %#x", r.Align)
	}
	if r.Margin[Right] != 5 || r.Margin[Left] != 0 || r.Pad[Right] != 1 || r.Pad[Left] != 2 || r.Border[Left] != 3 || r.Border[Right] != 0 {
		t.Errorf("#r logical sides: margin %v pad %v border %v", r.Margin, r.Pad, r.Border)
	}
	if r.Float != FloatRight {
		t.Errorf("#r float: inline-start = %d", r.Float)
	}
	l := s("l")
	if l.RTL() || l.Margin[Left] != 5 || l.Pad[Left] != 1 || l.Pad[Right] != 2 || l.Float != FloatLeft {
		t.Errorf("#l: align %#x margin %v pad %v float %d", l.Align, l.Margin, l.Pad, l.Float)
	}
	if i := s("i"); !i.RTL() || i.Align&AlignText != AlignEnd {
		t.Errorf("#i inherits %#x", i.Align)
	}
	if m := s("m"); m.Align != AlignRTL|AlignLeft {
		t.Errorf("match-parent of end in rtl = %#x", m.Align)
	}
	if n := s("n"); n.Align != AlignRTL|AlignStart {
		t.Errorf("invalid direction kept? %#x", n.Align)
	}
	if !s("a").RTL() || s("b").RTL() {
		t.Errorf("dir attribute: %#x %#x", s("a").Align, s("b").Align)
	}
}

func TestUnicodeBidi(t *testing.T) {
	s := styled(t, `<!doctype html><style>
#o { direction: rtl; unicode-bidi: bidi-override; text-align: center }
#c { text-align: left }
#n { unicode-bidi: normal }
#e { unicode-bidi: embed }
</style>
<div id=o><b id=c>c</b><i id=n>n</i><i id=e>e</i><span dir=ltr id=d>d</span><bdo dir=ltr id=b>b</bdo></div>`)
	const rtlOverride = AlignOverride | AlignOverrideRTL
	if o := s("o"); o.Align&rtlOverride != rtlOverride || o.Align&AlignText != AlignCenter {
		t.Errorf("#o %#x", o.Align)
	}
	if c := s("c"); c.Align&rtlOverride != rtlOverride || c.Align&AlignText != AlignLeft {
		t.Errorf("text-align dropped the inherited override: %#x", c.Align)
	}
	if n := s("n"); n.Align&rtlOverride != rtlOverride {
		t.Errorf("unicode-bidi: normal ended the override: %#x", n.Align)
	}
	for _, id := range []string{"e", "d"} {
		if a := s(id).Align; a&(AlignOverride|AlignOverrideRTL) != 0 {
			t.Errorf("#%s still overridden: %#x", id, a)
		}
	}
	if b := s("b").Align; b&(AlignOverride|AlignOverrideRTL) != AlignOverride {
		t.Errorf("bdo dir=ltr = %#x", b)
	}
	for id, want := range map[string]Bidi{"o": BidiOverride, "c": BidiNormal, "e": BidiEmbed, "d": BidiIsolate, "b": BidiIsolateOverride} {
		if got := s(id).Bidi; got != want {
			t.Errorf("#%s unicode-bidi %d, want %d", id, got, want)
		}
	}
}

func TestSVGPaint(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
.c { fill: currentColor; color: #00ff00 }
#u { stroke: url(#g) blue }
#i { fill: initial; stroke-width: inherit }
</style>
<svg id=r fill="red" stroke="#00f" stroke-width="3" fill-opacity="50%"><g id=g><rect id=c class=c stroke="none"/></g>
<rect id=u stroke-opacity=".25" stroke-width="2px"/><rect id=i fill="blue"/><rect id=bad fill="nonsense" stroke-width="-1"/>
<path id=j fill-rule="evenodd" stroke-linecap="round" stroke-linejoin="bevel" stroke-miterlimit="10"/><path id=k stroke-linejoin="arcs" stroke-miterlimit=".5"/>
<rect id=sv fill="url(#g) red" stroke="url('#h')"/><stop id=st stop-color="blue" stop-opacity=".5"><g id=stc></g></stop>
<path id=da stroke-dasharray="5, 2 1" stroke-dashoffset="3px"/><path id=db stroke-dasharray="0 0"/><path id=dc stroke-dasharray="1 -2"/></svg>
<p id=p>`)
	if p := s("r").Paint; p.Fill != 0xff0000ff || p.Stroke != 0xffff0000 || p.StrokeWidth != 3 || p.FillOpacity != .5 {
		t.Errorf("svg = %+v", p)
	}
	if p := s("g").Paint; p != s("r").Paint {
		t.Errorf("g didn't inherit: %+v", p)
	}
	if p := s("c").Paint; p.Fill != 0xff00ff00 || p.Stroke != 0 || p.StrokeWidth != 3 {
		t.Errorf("currentColor fill, no stroke = %+v", p)
	}
	if p := s("u").Paint; p.Stroke != 0xffff0000 || p.StrokeOpacity != .25 || p.StrokeWidth != 2 {
		t.Errorf("url() fallback = %+v", p)
	}
	if p := s("i").Paint; p.Fill != 0xff000000 || p.StrokeWidth != 3 {
		t.Errorf("initial and inherit beat the attributes: %+v", p)
	}
	if p := s("bad").Paint; p.Fill != 0xff0000ff || p.StrokeWidth != 3 {
		t.Errorf("invalid attributes = %+v", p)
	}
	if p := s("j").Paint; p.Flags&^StrokePainted != EvenOdd|CapRound|JoinBevel || p.MiterLimit != 10 {
		t.Errorf("rule, cap, join and miter limit = %+v", p)
	}
	if p := s("k").Paint; p.Flags&^StrokePainted != 0 || p.MiterLimit != 4 {
		t.Errorf("unsupported join and miter limit under 1 = %+v", p)
	}
	if p := s("da"); len(Dashes(p.m, p.Paint.Dash)) != 6 || Dashes(p.m, p.Paint.Dash)[4] != 2 || p.Paint.DashOffset != 3 {
		t.Errorf("odd dash list = %v, offset %v", Dashes(p.m, p.Paint.Dash), p.Paint.DashOffset)
	}
	if s("db").Paint.Dash != 0 || s("dc").Paint.Dash != 0 {
		t.Error("zero or negative dash lists aren't solid")
	}
	if p := s("sv"); string(Server(p.m, p.Paint.FillServer)) != "g" || p.Paint.Fill != 0xff0000ff ||
		string(Server(p.m, p.Paint.StrokeServer)) != "h" || p.Paint.Stroke != 0 {
		t.Errorf("paint servers = %+v", p.Paint)
	}
	if p := s("st").Paint; p.StopColor != 0xffff0000 || p.StopOpacity != .5 {
		t.Errorf("stop = %+v", p)
	}
	if p := s("stc").Paint; p.StopColor != 0xff000000 || p.StopOpacity != 1 {
		t.Errorf("stop-color inherited: %+v", p)
	}
	if s("p").Style.Ext != 0 {
		t.Error("an HTML element outside the svg has an Ext record")
	}
}

func TestSVGTextHints(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>#o { font-size: 30px } svg { font-size: 10px }</style>
<svg><text id=a font-size="20" text-anchor="middle" letter-spacing="2"><tspan id=b font-size="2em" font-weight="bold">x</tspan>
<tspan id=e text-anchor="end" word-spacing="3px"/><tspan id=bad text-anchor="left" font-size="-4"/></text><text id=o font-size="12"/></svg>`)
	if a := s("a"); a.Style.Size != 20 || a.Paint.Flags&AnchorMask != AnchorMiddle || a.Style.LetterSpacing != 2 {
		t.Errorf("text = size %v, anchor %v, spacing %v", a.Style.Size, a.Paint.Flags, a.Style.LetterSpacing)
	}
	if b := s("b"); b.Style.Size != 40 || b.Style.Weight != 700 || b.Paint.Flags&AnchorMask != AnchorMiddle {
		t.Errorf("tspan = size %v, weight %v, anchor %v", b.Style.Size, b.Style.Weight, b.Paint.Flags)
	}
	if e := s("e"); e.Paint.Flags&AnchorMask != AnchorEnd || e.Style.WordSpacing != 3 {
		t.Errorf("end anchor = %v, word spacing %v", e.Paint.Flags, e.Style.WordSpacing)
	}
	if b := s("bad"); b.Paint.Flags&AnchorMask != AnchorMiddle || b.Style.Size != 20 {
		t.Errorf("invalid anchor and size = %v, %v", b.Paint.Flags, b.Style.Size)
	}
	if o := s("o"); o.Style.Size != 30 {
		t.Errorf("author rule under presentation attribute: size %v", o.Style.Size)
	}
}

func TestSVGClipPath(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>#c { clip-path: url("#b") } #n { clip-path: none }</style>
<svg><g id=g clip-path="url(#a)" clip-rule="evenodd"><rect id=r /></g><rect id=c clip-path="url(#a)"/><rect id=n clip-path="url(#a)"/>
<rect id=bad clip-path="circle(5px)"/></svg>`)
	if g := s("g"); string(Server(g.m, g.Paint.ClipPath)) != "a" || g.Paint.Flags&ClipEvenOdd == 0 {
		t.Errorf("g = clip %q, flags %v", Server(g.m, g.Paint.ClipPath), g.Paint.Flags)
	}
	if r := s("r"); r.Paint.ClipPath != 0 || r.Paint.Flags&ClipEvenOdd == 0 {
		t.Errorf("clip-path inherited or clip-rule not: %+v", r.Paint)
	}
	if c := s("c"); string(Server(c.m, c.Paint.ClipPath)) != "b" {
		t.Errorf("author clip-path = %q", Server(c.m, c.Paint.ClipPath))
	}
	if s("n").Paint.ClipPath != 0 || s("bad").Paint.ClipPath != 0 {
		t.Error("none or a basic shape kept a clip path")
	}
}
