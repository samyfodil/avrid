package page

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// inkPage has, among plain text, what draws an element's color otherwise
// than as its text's glyphs: borders, outlines, column rules, decorations
// and shadows in currentColor, markers, form controls, first lines,
// generated content, SVG, emoji and text filled by its background.
const inkPage = `<!DOCTYPE html><style>
body{margin:6px;font:13px sans-serif;color:#222}
p{margin:3px 0} .b{border:2px solid} .o{outline:1px dashed;outline-offset:1px} .cols{columns:2;column-rule:1px solid}
.u{text-decoration:underline} .sh{text-shadow:1px 1px} .bs{box-shadow:2px 2px 3px} .g{background:linear-gradient(currentcolor,#fff)}
.fl::first-line{color:teal} .bf::before{content:"» "} .clip{background:linear-gradient(red,blue);-webkit-background-clip:text;background-clip:text;color:transparent}
.h:hover{color:#c00} a:hover{color:#0a0} li:hover{color:#00c} .hb:hover{background:#ffd}
.hot{color:#f60} .x{transform:translateX(3px)} .f{opacity:.6} .sc{height:40px;overflow:auto}
table{border-collapse:collapse} td{border:1px solid;padding:2px}
.fx{position:fixed;right:4px;top:4px;background:#eef;color:#336}
.st{position:sticky;top:0;background:#fff}
</style><body>
<div class=st id=e0>sticky header <span id=e1>span</span></div>
<p id=e2 class=h>Hover paragraph with <b id=e3>bold</b> and <i id=e4>italic</i> text.</p>
<p id=e5 class=b>Bordered in currentColor.</p>
<p id=e6 class=o>Outlined paragraph.</p>
<div id=e7 class=cols>Two columns of text that wrap across the rule between them, long enough to fill both.</div>
<p id=e8 class=u>Underlined <span id=e9 style="color:#555">grey</span> words.</p>
<p id=e10 class=sh>Shadowed text.</p>
<p id=e11 class=bs>Box shadow.</p>
<p id=e12 class=g>Gradient in currentcolor.</p>
<ul id=e13><li id=e14>first item</li><li id=e15 style="list-style:none">no marker</li></ul>
<p id=e16 class=fl>First line styled apart from the rest of this paragraph, which wraps onto a second line here.</p>
<p id=e17 class=bf>Generated before.</p>
<p id=e18 class=clip>Clipped to text.</p>
<p id=e19>Emoji 😀 and <a href=# id=e20>a link</a>.</p>
<p id=e21><input id=e22 value=field> <button id=e23>button</button></p>
<p id=e24><svg width=40 height=12 id=e25><rect width=30 height=8 fill=currentColor id=e26></rect><text x=0 y=10 id=e27>s</text></svg> svg</p>
<table id=e28><tr><td id=e29>cell</td><td id=e30>cell two</td></tr></table>
<div id=e31 class=sc><p id=e32>scrolled box line one</p><p id=e33>line two</p><p id=e34>line three</p><p id=e35>line four</p></div>
<p id=e36 class=x>Transformed.</p>
<p id=e37 class=f>Faded <span id=e38>inner</span>.</p>
<div id=e39 class=fx>fixed <span id=e40>box</span></div>
<p id=e41 class=hb>Hover background.</p>
<p id=e42 style="color:rgba(0,0,0,.5)">Translucent text <span id=e43>inside</span>.</p>
<div id=e44 style="height:500px">tall filler <span id=e45>at the top</span></div>
<p id=e46 class=u>Underlined with <a href=# id=e47>a <span id=e48>nested</span> link</a> and <span id=e49 style="text-decoration:overline wavy red">explicit</span>.</p>
<p id=e50 class="fl u">Underlined first line, long enough to wrap over to a second line of text below.</p>
<div id=e51 style="width:90px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">Ellipsis cut text here</div>
<p id=e52 dir=rtl>שלום <span id=e53>עולם</span> mixed</p>
<div id=e54 style="writing-mode:vertical-rl;height:60px">縦書き <span id=e55>text</span></div>
<p id=e56>Ruby <ruby id=e57>漢<rt id=e58>kan</rt></ruby>, sup<sup id=e59>2</sup>, <span id=e60 style="display:inline-block;padding:2px">inline-block</span>.</p>
<div id=e61 style="display:flex;gap:4px"><span id=e62>flex</span><span id=e63 style="float:left">item</span></div>
<div id=e64 style="display:grid;grid-template-columns:1fr 1fr"><span id=e65>grid</span><span id=e66>cell</span></div>
<div id=e67 style="position:relative;height:16px"><span id=e68 style="position:absolute;left:30px">absolute</span></div>
<div id=e69 style="transform:rotate(1deg)">rotated <span id=e70>parent</span></div>
<div id=e71 style="opacity:.5"><span id=e72>x</span></div>
<div id=e73 style="filter:blur(1px)">blurred <span id=e74>text</span></div>
<div id=e75 style="clip-path:inset(2px);mix-blend-mode:multiply">clipped <span id=e76>blend</span></div>
<div id=e77 style="will-change:transform">composited <span id=e78>layer</span></div>
<pre id=e79>pre   formatted
<span id=e80>second</span> line</pre>
<p id=e81 style="font:italic bold 15px serif;letter-spacing:1px;word-spacing:3px">Serif <em id=e82>styled</em></p>
<p id=e83>The end.</p>
`

const inkIDs = 84

// inkStyles are style attributes set at random: colors of the same alpha,
// which repaint text alone, and changes that lay out again.
var inkColors = []string{"color:red", "color:#123456", "color:green", "color:rgba(0,0,255,.5)", "color:rgba(200,0,0,.5)", "color:inherit", ""}

var inkStyles = []string{
	"color:red", "color:#123456", "color:rgb(0,128,0)", "color:blue", "color:rgba(0,0,255,.5)", "color:rgba(200,0,0,.5)",
	"color:transparent", "color:currentcolor", "color:inherit",
	"background-color:#eee", "background-color:#fdd", "border-color:green", "outline:1px solid", "text-decoration:underline",
	"visibility:hidden", "box-shadow:1px 1px 2px", "text-shadow:0 0 2px", "opacity:.5", "transform:rotate(2deg)",
	"margin-left:5px", "font-size:15px", "font-weight:bold", "display:none", "width:120px", "",
}

// TestInkRandom makes random small changes to two copies of a page, one
// rendering each as a live page does, again only what can differ, the
// other laying out and painting every frame from scratch: colors, other
// styles, classes, hovering, scrolling and text. Every render must be the
// same, pixel for pixel, as must be where its boxes are.
func TestInkRandom(t *testing.T) {
	pa, pb := openSized(t, inkPage, 360, 240), openSized(t, inkPage, 360, 240)
	pb.full = true
	r := rand.New(rand.NewPCG(11, 12))
	inked := 0
	for step := range 1000 {
		id := fmt.Sprint("e", r.IntN(inkIDs))
		k := r.IntN(10)
		var decl string
		if k < 5 {
			decl = inkStyles[r.IntN(len(inkStyles))]
			if r.IntN(3) != 0 {
				decl = inkColors[r.IntN(len(inkColors))]
			}
			if r.IntN(4) == 0 {
				decl += ";" + inkStyles[r.IntN(len(inkStyles))]
			}
		}
		x, y := float64(r.IntN(360)), float64(r.IntN(240))
		sy := float64(r.IntN(1200))
		on := r.IntN(2) == 0
		for _, p := range []*Page{pa, pb} {
			n := p.ElementByID(id)
			switch {
			case k < 5:
				n.SetAttr("style", decl)
			case k == 5:
				n.SetClass("hot", on)
			case k < 8:
				p.MouseMove(x, y, Mods{})
			case k == 8:
				p.ScrollTo(0, sy)
			case id == "e44" || id == "e83":
				n.SetText(fmt.Sprint("text ", step))
			}
		}
		pb.changed()
		what := fmt.Sprintf("step %d: %d on %s %q at (%v, %v), scroll %v", step, k, id, decl, x, y, sy)
		for _, p := range []*Page{pa, pb} {
			if err := p.Render(); err != nil {
				t.Fatal(what, err)
			}
		}
		if len(pa.inked) > 0 && pa.Stats.Moved {
			inked++
		}
		a, b := pa.Image(), pb.Image()
		if a.Rect != b.Rect {
			t.Fatalf("%s: canvas %v, from scratch %v", what, a.Rect, b.Rect)
		}
		if !bytes.Equal(a.Pix, b.Pix) {
			o := 0
			for a.Pix[o] == b.Pix[o] {
				o++
			}
			t.Fatalf("%s: pixel (%d, %d) %v, from scratch %v", what, o%a.Stride/4, o/a.Stride, a.Pix[o&^3:o&^3+4], b.Pix[o&^3:o&^3+4])
		}
		for i := range inkIDs {
			id := fmt.Sprint("e", i)
			if ga, gb := boxesOf(pa.ElementByID(id)), boxesOf(pb.ElementByID(id)); ga != gb {
				t.Fatalf("%s: %s is at %s, from scratch %s", what, id, ga, gb)
			}
		}
	}
	t.Logf("inked %d", inked)
	if inked < 10 {
		t.Errorf("only %d renders recolored text without laying out again", inked)
	}
}

// TestInkRepaints checks that changes of text color alone, set or
// hovered, draw the layout kept again rather than laying out, and paint
// what laying out paints.
func TestInkRepaints(t *testing.T) {
	const src = `<style>a:hover{color:red} p{font:14px sans-serif}</style><p id=a>Some <span id=b>text</span> and <a href=# id=c>a link</a>.</p><p id=d>more</p>`
	pa, pb := openLive(t, src), openLive(t, src)
	pb.full = true
	x, y, w, h, _ := pa.ElementByID("c").Bounds()
	for i, step := range []func(p *Page){
		func(p *Page) { p.ElementByID("a").SetAttr("style", "color:blue") },
		func(p *Page) { p.ElementByID("b").SetAttr("style", "color:#0a0") },
		func(p *Page) { p.MouseMove(x+w/2, y+h/2, Mods{}) },
		func(p *Page) { p.ElementByID("a").SetAttr("style", "color:#333") },
		func(p *Page) { p.MouseMove(1, 1, Mods{}) },
		func(p *Page) { p.ElementByID("d").SetAttr("style", "color:rgb(9,9,9)") },
	} {
		pa.Image()
		laid := pa.Stats.Laid
		for _, p := range []*Page{pa, pb} {
			step(p)
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
		}
		if pa.Stats.Laid != laid {
			t.Errorf("step %d laid the page out again", i)
		}
		if !bytes.Equal(pa.Image().Pix, pb.Image().Pix) {
			t.Errorf("step %d paints otherwise than laying out again", i)
		}
	}
}

// TestInkIncremental makes the random changes of TestIncremental, with
// colors mostly, to the page of TestInkRandom.
func TestInkIncremental(t *testing.T) {
	for seed := range uint64(30) {
		incremental(t, []byte(inkPage), Options{Width: 360, Height: 240}, rand.New(rand.NewPCG(71, seed)), inkStyles)
	}
}

// boxesOf is what scripts can read of where n's boxes are.
func boxesOf(n Node) string {
	var b strings.Builder
	x, y, w, h, ok := n.Bounds()
	fmt.Fprint(&b, x, y, w, h, ok)
	_, ox, oy, ow, oh := n.Offset()
	cw, ch := n.Client()
	sw, sh := n.ScrollSize()
	fmt.Fprint(&b, " offset ", ox, oy, ow, oh, " client ", cw, ch, " scroll ", sw, sh, " rects ", n.Rects())
	return b.String()
}

func openSized(t *testing.T, html string, w, h int) *Page {
	t.Helper()
	p, err := Open([]byte(html), Options{Width: w, Height: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// recolorPage is 2000 paragraphs, about 190k display commands.
func recolorPage() string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><style>body{margin:8px;font:14px sans-serif} p{margin:4px 0} .b{background:#eef;border:1px solid #99c;padding:4px}</style><body>`)
	for i := range 2000 {
		fmt.Fprintf(&b, `<p class=b>Paragraph %d with some words to shape and paint, lorem ipsum dolor sit amet.</p>`, i)
	}
	return b.String()
}

// BenchmarkRecolor renders and paints a long page after each change of
// the color of one of its paragraphs, as a frame does.
func BenchmarkRecolor(b *testing.B) {
	p, err := Open([]byte(recolorPage()), Options{Width: 800, Height: 600})
	if err != nil {
		b.Fatal(err)
	}
	defer p.Close()
	p.Image()
	el := p.Body().FirstChild()
	for el.Type() != ElementNode {
		el = el.NextSibling()
	}
	i := 0
	for b.Loop() {
		el.SetAttr("style", []string{"color:red", "color:blue"}[i%2])
		if err := p.Render(); err != nil {
			b.Fatal(err)
		}
		p.Image()
		i++
	}
}
