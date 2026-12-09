package page

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/paint"
)

// TestIncremental makes the same random changes, several between renders,
// to two live pages of each reference page, one of them rendering every
// frame from scratch, and checks that they paint the same pixels and place
// boxes where the other does, after every render and every layout a read
// forces in between.
func TestIncremental(t *testing.T) {
	styles := []string{"opacity:.5", "transform:rotate(3deg)", "color:green", "background:#fc0", "margin-left:7px",
		"display:none", "width:50%", "font-size:21px", "--x:3px", "--y:9px", "translate:var(--x) var(--y)",
		"position:absolute", "visibility:hidden", "content-visibility:auto", "float:left", "display:flex",
		"content-visibility:hidden", "contain-intrinsic-size:auto 40px"}
	pages := goldenPages(t)
	if testing.Short() {
		pages = pages[:min(len(pages), 20)]
	}
	for k, path := range pages {
		name := strings.TrimSuffix(filepath.Base(path), ".html")
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			opt := Options{Width: goldenWidth, Resources: goldenResources(filepath.Dir(path))}
			for seed := range uint64(3) {
				incremental(t, src, opt, rand.New(rand.NewPCG(uint64(k), seed)), styles)
			}
		})
	}
	t.Run("selectors", func(t *testing.T) {
		for seed := range uint64(20) {
			incremental(t, []byte(selectorsPage), Options{Width: goldenWidth}, rand.New(rand.NewPCG(99, seed)), styles)
		}
	})
	t.Run("invalidation", func(t *testing.T) {
		for seed := range uint64(40) {
			incremental(t, []byte(invalidationPage), Options{Width: goldenWidth}, rand.New(rand.NewPCG(92, seed)), styles)
		}
	})
	t.Run("rem", func(t *testing.T) {
		for seed := range uint64(20) {
			incremental(t, []byte(remPage), Options{Width: goldenWidth}, rand.New(rand.NewPCG(96, seed)), styles)
		}
	})
	t.Run("animations", func(t *testing.T) {
		for seed := range uint64(20) {
			incremental(t, []byte(animationsPage), Options{Width: goldenWidth}, rand.New(rand.NewPCG(97, seed)), styles)
		}
	})
	t.Run("moving", func(t *testing.T) {
		moves := []string{"--ix:1.7px", "--ix:-3.25px", "--iy:4.6px", "--iy:0px", "transform:translate(2.5px,1.25px)",
			"transform:translate(-4.3px,7.1px) rotate(4deg)", "transform:rotate(-7deg)", "translate:3.5px 1.5px", "rotate:9deg",
			"scale:1.1", "transform:translate(50%,2.5px)", "opacity:.5", "width:40px"}
		moved := 0
		for seed := range uint64(30) {
			moved += incremental(t, []byte(movingPage), Options{Width: goldenWidth}, rand.New(rand.NewPCG(95, seed)), moves)
		}
		if moved == 0 {
			t.Error("no render moved layers")
		}
	})
	t.Run("fading", func(t *testing.T) {
		fades := []string{"opacity:.5", "opacity:.31", "opacity:.999", "opacity:.002", "opacity:1", "opacity:0",
			"transform:translate(1.5px,2px)", "--o:.7"}
		faded := 0
		for seed := range uint64(30) {
			faded += incremental(t, []byte(fadingPage), Options{Width: goldenWidth}, rand.New(rand.NewPCG(94, seed)), fades)
		}
		if faded == 0 {
			t.Error("no render faded layers")
		}
	})
	t.Run("filtered", func(t *testing.T) {
		moves := []string{"--ix:1.7px", "--ix:-3.25px", "--iy:4.6px", "--iy:0px", "--ix:2px", "transform:rotate(-7deg)",
			"filter:url(#b)", "filter:drop-shadow(2px 3px 2px #0008)", "opacity:.5"}
		moved, used := 0, 0
		for seed := range uint64(30) {
			moved += incremental(t, []byte(filteredPage), Options{Width: goldenWidth}, rand.New(rand.NewPCG(93, seed)), moves)
		}
		p, err := Open([]byte(filteredPage), Options{Width: goldenWidth})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		p.Image()
		for i := range 4 {
			p.ElementByID("m").SetAttr("style", fmt.Sprintf("--x:.2;--ix:%.1fpx", 1.5+float64(i)))
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
			p.Image()
			used = max(used, p.keptLayers.Used())
		}
		if moved == 0 || used == 0 {
			t.Errorf("%d renders moved layers, %d layers drawn from those kept", moved, used)
		}
	})
	t.Run("containers", func(t *testing.T) {
		for seed := range uint64(20) {
			incremental(t, []byte(containersPage), Options{Width: goldenWidth}, rand.New(rand.NewPCG(98, seed)), styles)
		}
	})
}

// filteredPage has boxes their transforms move by fractions of pixels,
// with SVG and CSS filters, over a gradient.
const filteredPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} .z{position:relative;height:120px;background:linear-gradient(#fde,#cef)}
.a{position:absolute;left:calc(var(--x)*100%);top:20px;will-change:transform;transform:translate(var(--ix,.5px),var(--iy,.25px))}
.f{filter:url(#d)} .g{filter:drop-shadow(1px 2px 3px #0006) blur(.5px)}
</style><svg width=0 height=0><filter id=d><feDropShadow dx=2 dy=3 stdDeviation=2 flood-color=#036 flood-opacity=.5 /></filter>
<filter id=b><feGaussianBlur stdDeviation=1.5 /><feColorMatrix type=saturate values=.3 /></filter></svg>
<div class=z><svg id=m class="a f" style="--x:.2" width=40 height=30><circle cx=20 cy=15 r=12 fill=#36c /></svg>
<svg class="a g" style="--x:.6;--ix:2.5px" width=40 height=30><rect x=4 y=4 width=30 height=20 rx=5 fill=#3a3 /></svg>
<div class="a f" style="--x:.4;top:70px">text <b>moves</b></div></div><p>after</p>`

// containersPage has nested query containers.
const containersPage = `<!doctype html><style>
body{font:16px sans-serif} .c{container-type:inline-size;padding:4px;border:1px solid}
.n{container:inner/inline-size} p{margin:2px}
@container (min-width:300px){p{color:blue} .n{width:60%}}
@container (max-width:299px){p{background:#ffd}}
@container inner (min-width:200px){span{font-size:22px}}
b{display:inline-block;width:50cqw;background:#9cf}
</style><div class=c><p>a <b>b</b></p><div class=n><p>c <span>d</span></p><div class=c><p>e <b>f</b></p></div></div></div>
<div class=c style="width:250px"><p>g</p><div class=n><span>h</span></div></div>`

// movingPage has boxes their transforms move, some by custom properties,
// over and under others, with text and SVG in them.
const movingPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} .z{position:relative;height:140px;background:linear-gradient(#fde,#cef)}
.a{position:absolute;left:calc(var(--x)*100%);top:30px;transform:translate(calc(var(--fx,0px) + var(--ix,0px)),var(--iy,0px))}
.r{transform:rotate(5deg) translate(1.5px,.5px);width:60px;height:24px;background:#c63;border-radius:6px}
p{margin:4px} .t{transform:translate(.5px,.25px);display:inline-block;padding:2px;border:1px solid}
.z::before{content:"zone";position:absolute;right:4px} .a::after{content:"!"} p::before{content:counter(n) ". ";counter-increment:n}
.s{background:linear-gradient(100deg,#555 0%,#555 38%,#36c 49%,#9cf 53%,#555 66%);background-size:350% 100%;background-position:100% 0;background-clip:text;color:transparent;animation:sh 2s ease-in-out infinite}
@keyframes sh{0%{background-position:100% 0}100%{background-position:-100% 0}}
</style><div class=z><svg class=a style="--x:.2" data-base="--x:.2;" width=40 height=30><circle cx=20 cy=15 r=12 fill=#36c /></svg>
<svg class=a style="--x:.6;--ix:2.5px" data-base="--x:.6;" width=40 height=30><rect x=4 y=4 width=30 height=20 rx=5 fill=#3a3 /></svg>
<div class=a style="--x:.4;top:80px" data-base="--x:.4;top:80px;">text <b>moves</b></div></div>
<div class=r></div><p>before <span class=t>inline</span> after</p><p class=t>block</p><h2><span class=s>text a shimmer crosses</span></h2><div class=s>block shimmer</div>`

// fadingPage has translucent boxes, some nested, transformed, filtered,
// positioned, clipped or with backdrops, and SVG and inline boxes with
// opacity, and an opacity animation.
const fadingPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} div{margin:3px;padding:4px;background:#9cf;opacity:var(--o,.6)}
.n{background:#fc6} .r{transform:rotate(4deg);background:#c63} .p{position:absolute;left:150px;top:20px;width:80px;height:40px}
.f{filter:blur(1px)} .c{clip-path:circle(40%)} .b{backdrop-filter:blur(2px);background:#fff4}
.i{opacity:.4;background:#3a3} .a{animation:fd 1s linear infinite alternate} @keyframes fd{from{opacity:.2}to{opacity:.9}}
</style><div>one <span class=i style="position:relative">inline</span><div class=n>nested <b>text</b></div></div>
<div class=r>rotated</div><div class=p>abs</div><div class=f>blurred</div><div class=c>clipped circle text</div>
<div class=b>backdrop</div><svg width=60 height=30 style="opacity:.5"><rect width=50 height=20 fill=#36c opacity=.5 /></svg>
<div class=a>animated</div><p style="opacity:.8">paragraph <i>text</i></p>`

// invalidationPage has rules reading classes, ids and attributes as
// subjects, ancestors and siblings, elements' places and their text.
const invalidationPage = `<!doctype html><style>
body{font:16px sans-serif} div,p,section{margin:2px;padding:2px}
.a .b{color:red} .a>.c{background:#9cf} .a+.b{outline:2px solid green} .c~.a{font-weight:bold}
li:nth-child(2n of .a){background:#fc6} li:first-child{border-left:4px solid #36c} p:last-of-type{text-decoration:underline}
div:empty{height:6px;background:#c33} #k .b{font-style:italic} [data-n] span{letter-spacing:2px}
:is(.a,.c) i{color:green} :not(.b)>b{color:purple} :lang(ar){font-size:20px} p:dir(rtl){background:#ddd}
[title]~p{border-top:2px solid} .x-new+*{color:orange} section .x-new{background:#eef} [hidden]+div{width:50%}
</style><div id=k class=a><p class=b>one <i>i</i> <b>b</b></p><p>two</p><div></div><span class=c>s</span></div>
<ul><li class=a>1</li><li>2</li><li class=a>3</li><li class=c>4</li><li class=a>5</li></ul>
<section dir=auto><p>abc <span>x</span></p><p class=c lang=en>t</p><div class=b>d</div><bdi>e</bdi></section>`

// remPage has elements sized relative to the root that don't inherit its
// font size.
const remPage = `<!doctype html><style>
body{font:16px sans-serif} p{margin:0 0 0 2rem;width:10rem;height:1rem;background:#9cf}
</style><p></p><p></p>`

// animationsPage has animated elements among others alike.
const animationsPage = `<!doctype html><style>
@keyframes m{from{margin-left:0;background:#c33}to{margin-left:90px;background:#36c}}
div{height:14px;margin:2px;background:#9c9} .a{animation:m 1s linear infinite alternate}
section div:nth-child(odd){width:60%}
</style><section><div></div><div class=a></div><div></div><div></div><div class=a></div><div></div></section>
<section><div></div><div></div><div class=a></div></section>`

// selectorsPage has rules reading what the changes TestIncremental makes
// change.
const selectorsPage = `<!doctype html><style>
body{font:16px sans-serif} div{padding:4px;margin:2px}
[title]{color:red} [title=x]+*{background:#9cf} [data-n]{outline:2px solid green}
[data-n$="7"] span{font-weight:bold} :not([style]){border-left:3px solid #c33}
[style*=green]{text-decoration:underline} div:has(> [data-n]){background:#fde}
[lang|=ar]{font-style:italic} :dir(rtl){color:purple} .x-new ~ b{color:orange}
</style><div><p>one <span>two</span></p><p title=y>three</p></div>
<div dir=auto><span>four</span> <b>five</b></div><section><p data-n=1>six</p><p>seven</p></section>`

// incremental makes 12 rounds of r's random changes to two pages of src,
// one rendering from scratch, comparing them after each, and returns how
// many renders moved layers rather than laying out.
func incremental(t *testing.T, src []byte, opt Options, r *rand.Rand, styles []string) (moved int) {
	t.Helper()
	p, err := Open(src, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open(src, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	var classes []string
	for _, e := range elements(p.Body()) {
		classes = append(classes, e.Classes()...)
	}
	classes = append(classes, "x-new")
	var log []string
	fail := func(step int, before, f string, args ...any) {
		t.Helper()
		t.Fatalf("step %d: %s\n%s\nbefore the step:\n%s\nafter:\n%s", step, fmt.Sprintf(f, args...), strings.Join(log, "\n"), before,
			p.DocumentElement().OuterHTML())
	}
	for step := range 12 {
		before := p.DocumentElement().OuterHTML()
		for range 1 + r.IntN(3) {
			pe, qe := elements(p.Document()), elements(q.Document())
			if len(pe) == 0 || len(pe) != len(qe) {
				break
			}
			i := r.IntN(len(pe))
			seed := r.Uint64()
			what := change(rand.New(rand.NewPCG(seed, 0)), pe[i], styles, classes)
			change(rand.New(rand.NewPCG(seed, 0)), qe[i], styles, classes)
			log = append(log, fmt.Sprintf("<%s>#%d %s", pe[i].LocalName(), i, what))
			if r.IntN(4) == 0 {
				pe, qe = elements(p.Document()), elements(q.Document())
				if len(pe) == 0 {
					continue
				}
				j := r.IntN(len(pe))
				px, py, pw, ph, pok := pe[j].LayoutBounds()
				qx, qy, qw, qh, qok := qe[j].LayoutBounds()
				if [5]any{px, py, pw, ph, pok} != [5]any{qx, qy, qw, qh, qok} {
					fail(step, before, "<%s>#%d at %v,%v %vx%v, from scratch %v,%v %vx%v", pe[j].LocalName(), j, px, py, pw, ph, qx, qy, qw, qh)
				}
			}
		}
		if r.IntN(2) == 0 {
			at := time.Duration(step) * 170 * time.Millisecond
			p.SetTime(at)
			q.SetTime(at)
			log = append(log, fmt.Sprint("at ", at))
		}
		log = append(log, "render")
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if p.Stats.Moved {
			moved++
		}
		if err := q.Render(); err != nil {
			t.Fatal(err)
		}
		got, want := p.Image(), q.Image()
		if got.Rect != want.Rect || !bytes.Equal(got.Pix, want.Pix) {
			o := 0
			for o < min(len(got.Pix), len(want.Pix)) && got.Pix[o] == want.Pix[o] {
				o++
			}
			w := 4 * max(want.Rect.Dx(), 1)
			fail(step, before, "%v differs from scratch %v first at (%d, %d)", got.Rect, want.Rect, o%w/4, o/w)
		}
		for range 4 {
			x, y := r.Float64()*float64(got.Rect.Dx()), r.Float64()*float64(got.Rect.Dy())
			if a, b := index(p, p.ElementAt(x, y)), index(q, q.ElementAt(x, y)); a != b {
				fail(step, before, "(%.1f, %.1f) hits element %d, from scratch %d", x, y, a, b)
			}
		}
	}
	return moved
}

// index is el's place among p's elements, -1 if it is not one.
func index(p *Page, el Node) int {
	if el.IsZero() {
		return -1
	}
	for i, e := range elements(p.Document()) {
		if e == el {
			return i
		}
	}
	return -2
}

// elements are the elements under root in document order.
func elements(root Node) []Node {
	var els []Node
	var walk func(n Node)
	walk = func(n Node) {
		for c := n.FirstChild(); !c.IsZero(); c = c.NextSibling() {
			if c.Type() == ElementNode {
				els = append(els, c)
				walk(c)
			}
		}
	}
	walk(root)
	return els
}

// change makes a random change to el, and says what it was. The same r
// state makes the same change.
func change(r *rand.Rand, el Node, styles, classes []string) string {
	switch r.IntN(9) {
	case 0, 1:
		old, _ := el.Attr("style")
		s := styles[r.IntN(len(styles))]
		el.SetAttr("style", old+";"+s)
		return "style " + s
	case 2:
		c := classes[r.IntN(len(classes))]
		on := r.IntN(2) == 0
		el.SetClass(c, on)
		return fmt.Sprint("class ", c, " ", on)
	case 3:
		s := fmt.Sprint("text ", r.IntN(1000))
		if el.FirstChild().IsZero() || el.FirstChild().Type() == TextNode && el.FirstChild().NextSibling().IsZero() {
			el.SetText(s)
			return s
		}
		el.SetAttr("data-n", s)
		return "data-n " + s
	case 4:
		el.RemoveAttr("style")
		return "no style"
	case 5:
		if el.LocalName() == "body" || el.LocalName() == "html" {
			return "kept"
		}
		el.Remove()
		return "removed"
	case 7, 8:
		names := []string{"dir", "hidden", "lang", "title", "data-n", "type", "href", "open"}
		values := []string{"rtl", "auto", "ar", "", "x", "checkbox", "#a"}
		name := names[r.IntN(len(names))]
		if r.IntN(3) == 0 {
			el.RemoveAttr(name)
			return "no " + name
		}
		v := values[r.IntN(len(values))]
		el.SetAttr(name, v)
		return name + "=" + v
	}
	if el.LocalName() == "html" || el.LocalName() == "head" {
		return "kept"
	}
	el.SetInnerHTML(fmt.Sprintf("<span class=x-new>new %d</span><b>b</b>", r.IntN(100)))
	return "inner html"
}

// TestSteadyBands renders each reference page again after a change that
// draws nothing otherwise and checks that its bands hash as before: a
// band hashing otherwise is painted again for nothing.
func TestSteadyBands(t *testing.T) {
	for _, path := range goldenPages(t) {
		t.Run(strings.TrimSuffix(filepath.Base(path), ".html"), func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			p, err := Open(src, Options{Width: goldenWidth, Resources: goldenResources(filepath.Dir(path))})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			p.Image()
			before := slices.Clone(p.hashes)
			p.DocumentElement().SetAttr("data-steady", "1")
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
			p.Image()
			// Bands drawing what hashes can't tell apart hash otherwise
			// every time.
			again := make([]uint64, len(p.hashes))
			paint.Hashes(p.list, p.mem, p.fbW, p.fbH, again)
			var moved []int
			for b := range min(len(before), len(p.hashes)) {
				if before[b] != p.hashes[b] && again[b] == p.hashes[b] {
					moved = append(moved, b)
				}
			}
			if len(before) != len(p.hashes) || len(moved) > 0 {
				t.Errorf("%d bands, then %d; bands %v hash otherwise", len(before), len(p.hashes), moved)
			}
		})
	}
}
