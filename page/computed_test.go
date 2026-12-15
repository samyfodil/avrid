package page

import (
	"fmt"
	"image/color"
	"os"
	"strings"
	"testing"
)

// unlike are the values ComputedStyle is known to give otherwise: it
// can't tell display: flow-root from block with overflow, and the UA
// style gives cells their table's gray border color rather than inherit
// it.
var unlike = map[string]bool{"e7 display": true, "e11 border-color": true, "e11 border-left-color": true}

// TestComputedStyle checks ComputedStyle against what Chrome's
// getComputedStyle gives in testdata/computed.html: lines "id prop = value".
func TestComputedStyle(t *testing.T) {
	src, err := os.ReadFile("testdata/computed.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/computed.txt")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open(src, Options{Width: 320, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for line := range strings.Lines(string(want)) {
		k, v, _ := strings.Cut(strings.TrimRight(line, "\n"), " = ")
		id, prop, _ := strings.Cut(k, " ")
		if unlike[k] {
			continue
		}
		if got := p.ElementByID(id).ComputedStyle(prop); got != v {
			t.Errorf("%s %s: %q, Chrome %q", id, prop, got, v)
		}
	}
}

// TestElementAt checks ElementAt against what Chrome's elementFromPoint
// gives in testdata/hit.html, on a grid: lines "x y id".
func TestElementAt(t *testing.T) {
	src, err := os.ReadFile("testdata/hit.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/hit.txt")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open(src, Options{Width: 320, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	bad := 0
	for line := range strings.Lines(string(want)) {
		var x, y float64
		var id string
		if _, err := fmt.Sscan(line, &x, &y, &id); err != nil {
			t.Fatal(err)
		}
		n := p.ElementAt(x, y)
		got := n.ID()
		if got == "" {
			got = n.LocalName()
		}
		if got != id {
			bad++
			t.Logf("(%v, %v): %s, Chrome %s", x, y, got, id)
		}
	}
	if bad > 0 {
		t.Errorf("%d points unlike Chrome's", bad)
	}
}

// TestComputedValues checks the values Chrome's getComputedStyle gives
// for grid track lists, gradients, font families and isolation.
func TestComputedValues(t *testing.T) {
	const src = `<style>body{margin:8px;font:16px Arial, sans-serif}
#g{display:grid;grid-template-rows:40px 1fr auto;grid-template-columns:100px 1fr;height:200px;gap:4px 10px}
#h{display:grid;grid-template-rows:repeat(2, 30px);grid-auto-rows:20px}
#n{grid-template-columns:minmax(10px, 1fr) fit-content(20%) 2fr min-content}
#f{font-family:"Helvetica Neue", Helvetica, 'Roboto', Open Sans, SERIF, "serif"}
#b{background-image:linear-gradient(to right, rgba(0,0,0,.5) 10%, #fff 50px, transparent), radial-gradient(circle closest-side at left 10px, red, blue 0%)}
#c{background:linear-gradient(45deg, red 0 20%, blue), radial-gradient(10px 20%, red, blue)}
#i{isolation:isolate}
#k{display:grid;grid-template-rows:[a] 10px [b c] auto [d];grid-template-columns:[x] 50px} #k i{grid-row:-5}
#l{grid-template-columns:[s] 1fr [e]} #o{display:grid;grid-template:"p q" 20px [z] / [y] 30px 40px}</style>
<div id=g><div>a</div><div>b</div><div>c</div></div><div id=h><div>a</div><div>b</div><div>c</div><div>d</div></div>
<div id=n></div><p id=f>f</p><div id=b></div><div id=c></div><div id=i></div><code id=m>m</code><p id=d style="font:menu">d</p>
<div id=k><b>1</b><i>2</i></div><div id=l></div><div id=o></div>`
	p, err := Open([]byte(src), Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct{ id, prop, want string }{
		{"g", "grid-template-rows", "40px 152px 0px"},
		{"g", "grid-template-columns", "100px 674px"},
		{"h", "grid-template-rows", "30px 30px 20px 20px"},
		{"h", "grid-auto-rows", "20px"},
		{"n", "grid-template-columns", "minmax(10px, 1fr) fit-content(20%) 2fr min-content"},
		{"n", "grid-template-rows", "none"},
		{"k", "grid-template-rows", "18px 18px [a] 10px [b c] 0px [d]"},
		{"k", "grid-template-columns", "[x] 50px"},
		{"l", "grid-template-columns", "[s] 1fr [e]"},
		{"o", "grid-template-rows", "20px [z]"},
		{"o", "grid-template-columns", "[y] 30px 40px"},
		{"f", "font-family", `"Helvetica Neue", Helvetica, Roboto, "Open Sans", serif, "serif"`},
		{"m", "font-family", "monospace"},
		{"d", "font-family", "Arial"},
		{"i", "font-family", "Arial, sans-serif"},
		{"b", "background-image", "linear-gradient(to right, rgba(0, 0, 0, 0.5) 10%, rgb(255, 255, 255) 50px, rgba(0, 0, 0, 0)), " +
			"radial-gradient(circle closest-side at 0% 10px, rgb(255, 0, 0), rgb(0, 0, 255) 0%)"},
		{"c", "background-image", "linear-gradient(45deg, rgb(255, 0, 0) 0px, rgb(255, 0, 0) 20%, rgb(0, 0, 255)), " +
			"radial-gradient(10px 20%, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"c", "isolation", "auto"},
		{"i", "isolation", "isolate"},
	} {
		if got := p.ElementByID(c.id).ComputedStyle(c.prop); got != c.want {
			t.Errorf("%s %s: %q, Chrome %q", c.id, c.prop, got, c.want)
		}
	}
}

// TestComputedConic checks the values Chrome's getComputedStyle gives for
// conic gradients, and for gradients' positions with edge offsets
// (zz_loc/conicom/probe.mjs, probe2.mjs).
func TestComputedConic(t *testing.T) {
	cases := []struct{ in, want string }{
		{"conic-gradient(red, blue)", "conic-gradient(rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(from 45deg at 30% 40%, #f00 0deg, #00f 90deg)", "conic-gradient(from 45deg at 30% 40%, rgb(255, 0, 0) 0deg, rgb(0, 0, 255) 90deg)"},
		{"conic-gradient(#000 25%, #fff 0 50%)", "conic-gradient(rgb(0, 0, 0) 25%, rgb(255, 255, 255) 0deg, rgb(255, 255, 255) 50%)"},
		{"repeating-conic-gradient(#f00 0 10deg, #00f 10deg 20deg)", "repeating-conic-gradient(rgb(255, 0, 0) 0deg, rgb(255, 0, 0) 10deg, rgb(0, 0, 255) 10deg, rgb(0, 0, 255) 20deg)"},
		{"conic-gradient(from 0.25turn at 10px 60px, red, blue 50%)", "conic-gradient(from 90deg at 10px 60px, rgb(255, 0, 0), rgb(0, 0, 255) 50%)"},
		{"conic-gradient(in oklch longer hue, red, blue)", "conic-gradient(in oklch longer hue, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(from 1rad, red 1grad, blue)", "conic-gradient(from 57.2958deg, rgb(255, 0, 0) 0.9deg, rgb(0, 0, 255))"},
		{"conic-gradient(at left top, red, blue)", "conic-gradient(at 0% 0%, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(from 0deg at center, red, blue)", "conic-gradient(rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(red 10px, blue)", "none"},
		{"conic-gradient(red calc(10deg + 5%), blue)", "none"},
		{"conic-gradient(from 90deg in hsl, red, blue)", "conic-gradient(from 90deg in hsl, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(at 20% 30% in srgb, red 0, blue 1turn)", "conic-gradient(at 20% 30%, rgb(255, 0, 0) 0deg, rgb(0, 0, 255) 360deg)"},
		{"conic-gradient(in srgb from 10deg, red, blue)", "conic-gradient(from 10deg, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(from 720deg, red, blue)", "conic-gradient(from 720deg, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(at right 10px bottom 20%, red, blue)", "conic-gradient(at calc(100% - 10px) 80%, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(from 10deg at right 10px bottom 20% in hsl, red, blue)", "conic-gradient(from 10deg at calc(100% - 10px) 80% in hsl, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"conic-gradient(at left 5px center in oklab, red, blue)", "none"},
		{"conic-gradient(at center bottom 3px, red, blue)", "none"},
		{"radial-gradient(at right 10px bottom 20%, red, blue)", "radial-gradient(at calc(100% - 10px) 80%, rgb(255, 0, 0), rgb(0, 0, 255))"},
		{"radial-gradient(circle at right 10px top, red, blue)", "none"},
		{"radial-gradient(at left 5px top 5px 1px, red, blue)", "none"},
	}
	var src strings.Builder
	for i, c := range cases {
		fmt.Fprintf(&src, "<div id=c%d style='background-image:%s'></div>", i, c.in)
	}
	p, err := Open([]byte(src.String()), Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i, c := range cases {
		if got := p.ElementByID(fmt.Sprintf("c%d", i)).ComputedStyle("background-image"); got != c.want {
			t.Errorf("%s: %q, Chrome %q", c.in, got, c.want)
		}
	}
	for _, c := range []struct {
		v    string
		want bool
	}{
		{"conic-gradient(red, blue)", true},
		{"repeating-conic-gradient(red, blue)", true},
		{"repeating-linear-gradient(red, blue)", true},
		{"repeating-radial-gradient(red, blue)", true},
		{`conic-gradient(red, blue) / "x"`, true},
		{"cross-fade(url(a.png), url(b.png))", false},
	} {
		if got := p.Supports("(content: " + c.v + ")"); got != c.want {
			t.Errorf("CSS.supports content %s: %v, Chrome %v", c.v, got, c.want)
		}
	}
}

// TestComputedHints checks gradients with color hints against Chrome
// 143's computed values (zz_loc/hints/cssom.mjs): a hint prints as its
// position alone, and one at either end or beside another is invalid.
func TestComputedHints(t *testing.T) {
	cases := []struct{ in, want string }{
		{"linear-gradient(red, 30%, blue)", "linear-gradient(rgb(255, 0, 0), 30%, rgb(0, 0, 255))"},
		{"linear-gradient(90deg, #000, 80%, #fff)", "linear-gradient(90deg, rgb(0, 0, 0), 80%, rgb(255, 255, 255))"},
		{"linear-gradient(red 20%, 20%, blue 60%, 60%, lime)", "linear-gradient(rgb(255, 0, 0) 20%, 20%, rgb(0, 0, 255) 60%, 60%, rgb(0, 255, 0))"},
		{"linear-gradient(red, 20px, blue)", "linear-gradient(rgb(255, 0, 0), 20px, rgb(0, 0, 255))"},
		{"linear-gradient(red, calc(10% + 5px), blue)", "linear-gradient(rgb(255, 0, 0), calc(10% + 5px), rgb(0, 0, 255))"},
		{"radial-gradient(circle, #ff0, 10%, #08f, 70%, #000)", "radial-gradient(circle, rgb(255, 255, 0), 10%, rgb(0, 136, 255), 70%, rgb(0, 0, 0))"},
		{"conic-gradient(red, 90deg, blue, 75%, lime)", "conic-gradient(rgb(255, 0, 0), 90deg, rgb(0, 0, 255), 75%, rgb(0, 255, 0))"},
		{"repeating-linear-gradient(45deg, #000 0, 2px, #f80 10px)", "repeating-linear-gradient(45deg, rgb(0, 0, 0) 0px, 2px, rgb(255, 136, 0) 10px)"},
		{"linear-gradient(in oklch, red, 30%, blue)", "linear-gradient(in oklch, rgb(255, 0, 0), 30%, rgb(0, 0, 255))"},
		{"conic-gradient(red, 0.25turn, blue)", "conic-gradient(rgb(255, 0, 0), 90deg, rgb(0, 0, 255))"},
		{"linear-gradient(red, 1em, blue)", "linear-gradient(rgb(255, 0, 0), 16px, rgb(0, 0, 255))"},
		{"linear-gradient(red, 10%, 20%, blue)", "none"},
		{"linear-gradient(red, 10%)", "none"},
		{"linear-gradient(10%, red, blue)", "none"},
		{"linear-gradient(red, 10% 20%, blue)", "none"},
		{"linear-gradient(red, blue,)", "none"},
	}
	var src strings.Builder
	for i, c := range cases {
		fmt.Fprintf(&src, "<div id=c%d style='background-image:%s'></div>", i, c.in)
	}
	p, err := Open([]byte(src.String()), Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i, c := range cases {
		if got := p.ElementByID(fmt.Sprintf("c%d", i)).ComputedStyle("background-image"); got != c.want {
			t.Errorf("%s: %q, Chrome %q", c.in, got, c.want)
		}
	}
}

// TestComputedMore checks more properties' values against Chrome's.
func TestComputedMore(t *testing.T) {
	const src = `<style>body{margin:8px;font:16px Arial, sans-serif}
#m1{border-radius:4px 10%;box-shadow:1px 2px 3px rgba(0,0,0,.2), inset 0 0 4px red;outline:2px solid blue;outline-offset:3px}
#m2{display:flex;justify-content:space-between;align-items:center;align-content:flex-start;gap:5px;flex-flow:row wrap}
#m3{order:2;flex:1 1 30px;align-self:flex-end;justify-self:center}
#m4{object-fit:cover;object-position:10px 20%;filter:blur(2px) brightness(.5)}
#m9{backface-visibility:hidden;transform-style:preserve-3d;perspective:100px}
#m13{fill:red;stroke-width:2px;rotate:45deg;scale:2;translate:10px 5px}</style>
<div id=m1>m1</div><div id=m2><span id=m3>m3</span><span>z</span></div><img id=m4 width=40 height=30><div id=m9>m9</div>
<svg width=20 height=20><rect id=m13 width=10 height=10 /><g vector-effect="non-scaling-stroke"><path id=m14 d="M0 0h1"/></g><path id=m15 style="vector-effect:non-scaling-stroke" d="M0 0h1"/><path id=m16 vector-effect="bogus" d="M0 0h1"/></svg>`
	p, err := Open([]byte(src), Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct{ id, prop, want string }{
		{"m1", "box-shadow", "rgba(0, 0, 0, 0.2) 1px 2px 3px 0px, rgb(255, 0, 0) 0px 0px 4px 0px inset"},
		{"m1", "border-top-left-radius", "4px"},
		{"m1", "border-top-right-radius", "10%"},
		{"m1", "outline-width", "2px"},
		{"m1", "outline-offset", "3px"},
		{"m1", "outline-color", "rgb(0, 0, 255)"},
		{"m1", "transform-origin", "392px 9px"},
		{"m1", "margin-inline-start", "0px"},
		{"m2", "justify-content", "space-between"},
		{"m2", "align-items", "center"},
		{"m2", "align-content", "flex-start"},
		{"m2", "row-gap", "5px"},
		{"m3", "order", "2"},
		{"m3", "flex-basis", "30px"},
		{"m3", "align-self", "flex-end"},
		{"m3", "justify-self", "center"},
		{"m4", "object-fit", "cover"},
		{"m4", "object-position", "10px 20%"},
		{"m4", "filter", "blur(2px) brightness(0.5)"},
		{"m9", "backface-visibility", "hidden"},
		{"m9", "transform-style", "preserve-3d"},
		{"m9", "perspective", "100px"},
		{"m13", "rotate", "45deg"},
		{"m13", "scale", "2"},
		{"m13", "translate", "10px 5px"},
		{"m13", "fill", "rgb(255, 0, 0)"},
		{"m14", "vector-effect", "none"},
		{"m15", "vector-effect", "non-scaling-stroke"},
		{"m16", "vector-effect", "none"},
		{"m13", "stroke-width", "2px"},
		{"m9", "mix-blend-mode", "normal"},
	} {
		if got := p.ElementByID(c.id).ComputedStyle(c.prop); got != c.want {
			t.Errorf("%s %s: %q, Chrome %q", c.id, c.prop, got, c.want)
		}
	}
}

// TestIsolationStacks checks that isolation: isolate makes a stacking
// context, which a child with a negative z-index paints in above the
// box's background, as Chrome paints it.
func TestIsolationStacks(t *testing.T) {
	p := openScrolled(t, `<body style="margin:0"><div style="isolation:isolate;width:40px;height:40px;background:red">`+
		`<div style="position:absolute;z-index:-1;width:20px;height:20px;background:lime"></div></div>`, 60, 60)
	if got := viewport(p).RGBAAt(10, 10); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("child of the isolated box drawn %v, Chrome lime", got)
	}
}

// TestComputedGap checks row-gap, column-gap and gap against what Chrome's
// getComputedStyle gives, which docker.com's feature list reads to step its
// progress line from card to card.
func TestComputedGap(t *testing.T) {
	src := `<style>:root{--s:24px}</style>
<div id=a style="display:flex;flex-direction:column;gap:var(--s)"></div><div id=b style="display:grid;gap:10% 5px"></div><div id=c></div><div id=d style="display:flex;row-gap:2em"></div><div id=e style="column-gap:normal;row-gap:0"></div><div id=f style="columns:2;column-gap:1.5em;font-size:10px"></div>`
	want := `a row-gap = 24px
a column-gap = 24px
a gap = 24px
b row-gap = 10%
b column-gap = 5px
b gap = 10% 5px
c row-gap = normal
c column-gap = normal
c gap = normal
d row-gap = 32px
d column-gap = normal
d gap = 32px normal
e row-gap = 0px
e column-gap = normal
e gap = 0px normal
f row-gap = normal
f column-gap = 15px
f gap = normal 15px`
	p, err := Open([]byte(src), Options{Width: 320, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for line := range strings.Lines(want) {
		k, v, _ := strings.Cut(strings.TrimRight(line, "\n"), " = ")
		id, prop, _ := strings.Cut(k, " ")
		if got := p.ElementByID(id).ComputedStyle(prop); got != v {
			t.Errorf("%s %s: %q, Chrome %q", id, prop, got, v)
		}
	}
}

// TestComputedCustom checks custom properties against what Chrome's
// getComputedStyle gives, in the light and the flat tree, which YouTube
// reads the guide's width from to fit its grid. Chrome keeps the text as written where ComputedStyle,
// keeping tokens, collapses whitespace and writes the shortest number.
func TestComputedCustom(t *testing.T) {
	src := `<style>
@property --reg { syntax: '<length>'; inherits: false; initial-value: 3px }
:root { --a: 1px; --sp:   x   y  ; --Case: up }
#p { --b: var(--a) 2px; --str: "q\"u"; --fn: calc( 1px + 2px ); --pct: 62.5%; --reg: 5px; --num: 1.50; --neg: -0.5em; --dim: 1.0px }
#c { --a: 7px; --cyc1: var(--cyc2); --cyc2: var(--cyc1); --fb: var(--nope, fall back); --hash: #fff; --url: url(a.png); --init: initial; --inh: inherit; --b2: var(--b) }
.h { display: none }
</style>
<div id=p><div id=c style="--inl: 4px 5px"><span id=g></span></div><div class=h><i id=hid></i></div></div>`
	want := `p --a = 1px
p --b = 1px 2px
c --b = 1px 2px
c --a = 7px
g --a = 7px
p --sp = x   y
p --Case = up
p --case = 
p --str = "q\"u"
p --fn = calc( 1px + 2px )
p --pct = 62.5%
p --num = 1.50
p --neg = -0.5em
p --dim = 1.0px
p --reg = 5px
c --reg = 3px
g --reg = 3px
c --cyc1 = 
c --fb = fall back
c --hash = #fff
c --url = url(a.png)
c --inl = 4px 5px
hid --a = 1px
p --nope = 
c --init = 
c --inh = 
c --b2 = 1px 2px
g --inl = 4px 5px`
	unlike := map[string]string{"p --sp": "x y", "p --dim": "1px"}
	p, err := Open([]byte(src), Options{Width: 320, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for line := range strings.Lines(want) {
		k, v, _ := strings.Cut(strings.TrimRight(line, "\n"), " = ")
		id, prop, _ := strings.Cut(k, " ")
		if u, ok := unlike[k]; ok {
			v = u
		}
		if got := p.ElementByID(id).ComputedStyle(prop); got != v {
			t.Errorf("%s %s: %q, want %q", id, prop, got, v)
		}
	}
	if got := p.ElementByID("p").ComputedStyle(" --a"); got != "" {
		t.Errorf("property \" --a\": %q, want none", got)
	}
	// A slotted element inherits from its slot.
	sh, err := Open([]byte(`<style>#h{--l: light}</style><div id=h><template shadowrootmode=open><style>:host{--host: 9px} slot{--s: slotted}</style><div><slot></slot></div></template><span id=k></span></div>`), Options{Width: 320, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Close()
	for k, v := range map[string]string{"h --l": "light", "k --l": "light", "h --host": "9px", "k --host": "9px", "h --s": "", "k --s": "slotted"} {
		id, prop, _ := strings.Cut(k, " ")
		if got := sh.ElementByID(id).ComputedStyle(prop); got != v {
			t.Errorf("shadow %s %s: %q, Chrome %q", id, prop, got, v)
		}
	}
}

// TestHiddenComputedStyleSVGImage checks that styling an SVG image, a
// document of its own with an element of display: none, leaves what the
// page's elements inside one with display: none are styled from.
func TestHiddenComputedStyleSVGImage(t *testing.T) {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><style>:root{--e:5}</style><g style="display:none"><rect width="1" height="1"/></g></svg>`
	p, err := Open([]byte(`<!doctype html><style>:root{--c:rgb(1, 2, 3);--d:4px} #a{color:var(--c);width:var(--d)}</style>
<div style="display:none"><span id=a>a</span></div><img src="x.svg">`), Options{Width: 300, Height: 200,
		Resources: func(string, Kind) ([]byte, error) { return []byte(svg), nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.Image()
	a := p.ElementByID("a")
	if got := a.ComputedStyle("color"); got != "rgb(1, 2, 3)" {
		t.Errorf("color = %q, want rgb(1, 2, 3)", got)
	}
	if got := a.ComputedStyle("width"); got != "4px" {
		t.Errorf("width = %q, want 4px", got)
	}
}

// TestHiddenComputedStyle checks that getComputedStyle gives the elements
// inside one with display: none the styles they would have, from the
// custom properties, rules and inherited values of their ancestors, after
// changes as well.
func TestHiddenComputedStyle(t *testing.T) {
	p := openLive(t, `<!doctype html><style>
:root{--c:rgb(1, 2, 3)} .box{color:var(--c);font-size:20px} .inner{--c:rgb(4, 5, 6);color:var(--c)}
#b{outline-color:var(--c)} #a{border-top-color:var(--c)} .x .y{font-weight:700} li:nth-child(2){color:rgb(7, 8, 9)} .on i{font-size:30px}
</style><div class=box style="display:none" id=h><span id=a>a</span>
<div class=inner id=in><b id=b>b</b><div style="display:none"><i id=c class=y>c</i></div></div>
<ul class=x><li>1</li><li id=d class=y>2</li></ul></div><div id=v>shown</div>`)
	p.Image()
	check := func(id, prop, want string) {
		t.Helper()
		if got := p.ElementByID(id).ComputedStyle(prop); got != want {
			t.Errorf("#%s %s = %q, want %q", id, prop, got, want)
		}
	}
	check("h", "display", "none")
	check("a", "color", "rgb(1, 2, 3)")
	check("a", "font-size", "20px")
	check("b", "color", "rgb(4, 5, 6)")
	check("b", "outline-color", "rgb(4, 5, 6)")
	check("c", "color", "rgb(4, 5, 6)")
	check("c", "font-weight", "400")
	check("c", "display", "inline")
	check("d", "color", "rgb(7, 8, 9)")
	check("d", "font-weight", "700")
	check("d", "display", "list-item")
	// Scopes come back and grow the custom properties kept for them past
	// what one restyle holds.
	for i := range 40 {
		v := fmt.Sprintf("rgb(%d, 2, 3)", i%20)
		p.DocumentElement().SetAttr("style", "--c:"+v+";--z"+fmt.Sprint(i)+":"+strings.Repeat("x", 5000))
		check("a", "border-top-color", v)
		check("c", "color", "rgb(4, 5, 6)")
	}
	p.DocumentElement().SetAttr("style", "")
	check("a", "border-top-color", "rgb(1, 2, 3)")
	p.DocumentElement().SetAttr("style", "--c:rgb(10, 11, 12)")
	check("a", "color", "rgb(10, 11, 12)")
	check("b", "color", "rgb(4, 5, 6)")
	p.ElementByID("in").SetClass("on", true)
	check("c", "font-size", "30px")
	p.ElementByID("h").SetAttr("style", "")
	check("a", "color", "rgb(10, 11, 12)")
	check("c", "font-size", "30px")
}

// TestComputedHas reads computed styles a :has() rule sets where elements
// are styled again on their own: a custom property, and a property of an
// element inside display: none, which has no style in the tree.
func TestComputedHas(t *testing.T) {
	p, err := Open([]byte(`<style>div:has(> span) { --x: 7px; color: rgb(1, 2, 3) }</style>
<div id=a><span></span></div><section style="display: none"><div id=b><span></span></div></section>`), Options{Width: 320, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := p.ElementByID("a").ComputedStyle("--x"); got != "7px" {
		t.Errorf("--x is %q, want 7px", got)
	}
	if got := p.ElementByID("b").ComputedStyle("color"); got != "rgb(1, 2, 3)" {
		t.Errorf("color inside display: none is %q, want rgb(1, 2, 3)", got)
	}
}
