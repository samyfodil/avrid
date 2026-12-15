package page

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/paint"
)

func same(t *testing.T, p *Page, html string) {
	t.Helper()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	want, err := Load([]byte(html), Options{Width: p.opt.Width, Height: p.opt.Height, Resources: p.opt.Resources})
	if err != nil {
		t.Fatal(err)
	}
	defer want.Close()
	a, b := p.Image(), want.Image()
	if a.Rect != b.Rect || !bytes.Equal(a.Pix, b.Pix) {
		t.Fatalf("live page renders unlike %q: %v vs %v", html, a.Rect, b.Rect)
	}
}

func openLive(t *testing.T, html string) *Page {
	t.Helper()
	p, err := Open([]byte(html), Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

const liveStyle = `<style>body{margin:8px;font:16px sans-serif} .box{width:50px;height:30px;background:teal} .on{background:orange}</style>`

func TestLiveBuild(t *testing.T) {
	p := openLive(t, liveStyle+`<body><p id=a>hello</p></body>`)
	body := p.Body()
	div, err := p.CreateElement("DIV")
	if err != nil {
		t.Fatal(err)
	}
	div.SetAttr("class", "box")
	if err := body.AppendChild(div); err != nil {
		t.Fatal(err)
	}
	span, _ := p.CreateElement("span")
	span.AppendChild(p.CreateTextNode("world"))
	a := p.ElementByID("a")
	a.AppendChild(p.CreateTextNode(" "))
	a.AppendChild(span)
	same(t, p, liveStyle+`<body><p id=a>hello <span>world</span></p><div class="box"></div></body>`)

	div.SetClass("on", true)
	a.Remove()
	same(t, p, liveStyle+`<body><div class="box on"></div></body>`)

	if err := body.SetInnerHTML(`<ul><li>one<li>two</ul><b>x</b>`); err != nil {
		t.Fatal(err)
	}
	same(t, p, liveStyle+`<body><ul><li>one<li>two</ul><b>x</b></body>`)
	if got := body.InnerHTML(); got != `<ul><li>one</li><li>two</li></ul><b>x</b>` {
		t.Fatalf("innerHTML %q", got)
	}
	lis, err := body.QuerySelectorAll("ul > li:last-child, b")
	if err != nil || len(lis) != 2 || lis[0].Text() != "two" || lis[1].LocalName() != "b" {
		t.Fatalf("querySelectorAll: %v %v", lis, err)
	}
	if _, err := body.QuerySelector("ul >"); err != ErrSyntax {
		t.Fatalf("bad selector: %v", err)
	}
	lis[1].SetText("y & z")
	same(t, p, liveStyle+`<body><ul><li>one<li>two</ul><b>y &amp; z</b></body>`)
}

func TestLiveGenerated(t *testing.T) {
	// Styling changes the tree: first letters, generated content,
	// display: contents and anonymous table boxes. The DOM never sees them.
	css := `<style>p::first-letter{color:red;font-size:30px} p::before{content:"[" attr(id) "]"} .c{display:contents} .t{display:table-cell}</style>`
	p := openLive(t, css+`<body><p id=x>Hello there</p><div class=c><span>in</span></div><div class=t>cell</div></body>`)
	x := p.ElementByID("x")
	if n := len(x.ChildNodes()); n != 1 || x.Text() != "Hello there" {
		t.Fatalf("first letter left %d children %q", n, x.Text())
	}
	if got := p.Body().InnerHTML(); got != `<p id="x">Hello there</p><div class="c"><span>in</span></div><div class="t">cell</div>` {
		t.Fatalf("tree %q", got)
	}
	x.FirstChild().SetText("Bye")
	same(t, p, css+`<body><p id=x>Bye</p><div class=c><span>in</span></div><div class=t>cell</div></body>`)
	for range 3 {
		p.SetViewport(301, 200)
		p.Render()
		p.SetViewport(300, 200)
		same(t, p, css+`<body><p id=x>Bye</p><div class=c><span>in</span></div><div class=t>cell</div></body>`)
	}
}

func TestLiveCanvasGenerated(t *testing.T) {
	// A canvas with a context is drawn into the render after styling,
	// which must leave the generated content in place for layout.
	src := `<style>p::before{content:"before "} p::after{content:" after"}</style><body><p>text</p><canvas id=c width=20 height=10></canvas></body>`
	p := openLive(t, src)
	if p.ElementByID("c").Canvas2D() == nil {
		t.Fatal("no context")
	}
	same(t, p, src)
}

func TestLiveCanvasRepaint(t *testing.T) {
	// A canvas drawn on paints again without laying out again, unless
	// layout drew it from a copy, here the mip level it is drawn
	// at half size from.
	for _, size := range []string{"", "width:10px;height:5px"} {
		p := openLive(t, `<body style="margin:0"><canvas id=c width=20 height=10 style="display:block;`+size+`"></canvas></body>`)
		c := p.ElementByID("c").Canvas2D()
		for _, col := range []uint32{0xff0000ff, 0xffff0000} {
			c.SetFill(canvas.Paint{Color: col})
			c.FillRect(0, 0, 20, 10)
			if !p.Dirty() {
				t.Fatalf("%q: not dirty after drawing", size)
			}
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
			got := p.Image().RGBAAt(2, 2)
			want := color.RGBA{uint8(col), uint8(col >> 8), uint8(col >> 16), 255}
			if got != want {
				t.Fatalf("%q: pixel %v, want %v", size, got, want)
			}
			if p.Dirty() {
				t.Fatalf("%q: dirty after rendering", size)
			}
		}
	}
}

func TestLiveMips(t *testing.T) {
	// The mip levels of an image drawn smaller are kept from render to
	// render, one for each size it is drawn at.
	m := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 37)
	}
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	u := "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
	page := func(n int) string {
		return fmt.Sprintf(`<body style="margin:0"><img src="%s" width=%d height=%d><div style="width:8px;height:8px;background:url(%s) 0 0/4px 4px"></div></body>`, u, n, n, u)
	}
	opt := Options{Width: 300, Height: 200, Resources: func(string, Kind) ([]byte, error) { return nil, errNoResources }}
	p, err := Open([]byte(page(8)), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img, err := p.Document().QuerySelector("img")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{8, 4, 8, 2, 4} {
		img.SetAttr("width", strconv.Itoa(n))
		img.SetAttr("height", strconv.Itoa(n))
		same(t, p, page(n))
	}
}

func TestLiveNavigate(t *testing.T) {
	p, err := Open([]byte(`<body style="margin:0"><a id=a href="../b/c.html?q#f"><span>go</span></a> <a id=n href=x>no</a> <a id=s>none</a></body>`),
		Options{Width: 300, Height: 200, BaseURL: "https://e.test/d/p.html"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var got []string
	p.OnNavigate(func(_ Node, u, _ string) { got = append(got, u) })
	p.ElementByID("n").AddEventListener("click", func(e *Event) { e.PreventDefault() }, ListenerOptions{})
	for _, id := range []string{"a", "n", "s"} {
		x, y, w, h, ok := p.ElementByID(id).Bounds()
		if !ok {
			t.Fatal("no box for", id)
		}
		p.Click(x+w/2, y+h/2, Mods{})
	}
	if len(got) != 1 || got[0] != "https://e.test/b/c.html?q#f" {
		t.Fatalf("navigated to %q", got)
	}
}

func TestLiveEvents(t *testing.T) {
	p := openLive(t, liveStyle+`<body><div id=outer style="padding:10px;background:#eee"><button id=b>Press</button><a id=l href=#>link text</a></div><input id=i value=ab><input id=c type=checkbox><label for=c>check</label></body>`)
	var log []string
	rec := func(e *Event) {
		log = append(log, e.Type+":"+e.CurrentTarget.ID()+":"+e.Target.ID()+":"+string(rune('0'+e.Phase)))
	}
	outer, b := p.ElementByID("outer"), p.ElementByID("b")
	outer.AddEventListener("click", rec, ListenerOptions{Capture: true})
	outer.AddEventListener("click", rec, ListenerOptions{})
	id := b.AddEventListener("click", rec, ListenerOptions{})
	x, y, w, h, ok := b.Bounds()
	if !ok || w <= 0 || h <= 0 {
		t.Fatalf("button bounds %v %v %v %v %v", x, y, w, h, ok)
	}
	if got := p.ElementAt(x+w/2, y+h/2); got != b {
		t.Fatalf("hit %s, want the button", got.NodeName())
	}
	p.Click(x+w/2, y+h/2, Mods{})
	if got := strings.Join(log, " "); got != "click:outer:b:1 click:b:b:2 click:outer:b:3" {
		t.Fatalf("dispatch: %s", got)
	}
	if p.Focused() != b {
		t.Fatalf("focus on %s", p.Focused().NodeName())
	}
	log = nil
	b.RemoveEventListener(id)
	b.AddEventListener("click", func(e *Event) { e.StopPropagation() }, ListenerOptions{})
	p.Click(x+w/2, y+h/2, Mods{})
	if got := strings.Join(log, " "); got != "click:outer:b:1" {
		t.Fatalf("stopped: %s", got)
	}

	// Text in an inline element hits the element.
	l := p.ElementByID("l")
	lx, ly, lw, lh, _ := l.Bounds()
	if got := p.ElementAt(lx+lw/2, ly+lh/2); got != l {
		t.Fatalf("hit %s, want the link", got.NodeName())
	}
	ox, oy, _, _, _ := outer.Bounds()
	if got := p.ElementAt(ox+2, oy+2); got != outer {
		t.Fatalf("hit %s, want the padding's div", got.NodeName())
	}

	in := p.ElementByID("i")
	ix, iy, iw, ih, _ := in.Bounds()
	p.Click(ix+iw/2, iy+ih/2, Mods{})
	inputs := 0
	in.AddEventListener("input", func(*Event) { inputs++ }, ListenerOptions{})
	p.Type("cd")
	p.KeyDown("Backspace", "Backspace", Mods{})
	if v := in.Value(); v != "abc" || inputs != 3 {
		t.Fatalf("typed %q, %d input events", v, inputs)
	}

	p.KeyDown("Tab", "Tab", Mods{})
	if p.Focused() != p.ElementByID("c") {
		t.Fatalf("tab from the input reached %s", p.Focused().NodeName())
	}
	p.KeyDown("Tab", "Tab", Mods{Shift: true})
	p.KeyDown("Tab", "Tab", Mods{Shift: true})
	if p.Focused() != p.ElementByID("l") {
		t.Fatalf("shift-tab twice reached %s", p.Focused().NodeName())
	}

	c := p.ElementByID("c")
	lab, _ := p.Body().QuerySelector("label")
	bx, by, bw, bh, _ := lab.Bounds()
	p.Click(bx+bw/2, by+bh/2, Mods{})
	if !c.Checked() {
		t.Fatal("label click left the checkbox unchecked")
	}
	c.AddEventListener("click", func(e *Event) { e.PreventDefault() }, ListenerOptions{})
	p.Click(bx+bw/2, by+bh/2, Mods{})
	if !c.Checked() {
		t.Fatal("canceled click unchecked the checkbox")
	}
}

// TestBoundsFollow reads the bounds of boxes that a transform, moved
// between reads, and the scroll move, with hit tests in between.
func TestBoundsFollow(t *testing.T) {
	p := openLive(t, liveStyle+`<body><div style="height:2000px"></div>
<div id=m style="position:absolute;left:20px;top:10px;width:40px;height:30px;transform:translate(.5px,0)"></div>
<div id=f style="position:fixed;left:200px;top:50px;width:30px;height:20px;transform:rotate(90deg)"></div></body>`)
	m, f := p.ElementByID("m"), p.ElementByID("f")
	for i := range 6 {
		dx := float64(i)*7.25 + .5
		m.SetAttr("style", fmt.Sprintf("position:absolute;left:20px;top:10px;width:40px;height:30px;transform:translate(%vpx,0)", dx))
		if x, _, _, _, _ := m.Bounds(); math.Abs(x-20-dx) > 0.01 {
			t.Fatalf("step %d: moved box at x %v, want %v", i, x, 20+dx)
		}
		p.ElementAt(25, 25)
		p.ScrollTo(0, float64(10*i))
		if x, y, w, h, _ := f.Bounds(); math.Abs(x-205) > 0.01 || math.Abs(y-45) > 0.01 || math.Abs(w-20) > 0.01 || math.Abs(h-30) > 0.01 {
			t.Fatalf("step %d: fixed box at %v %v %v×%v", i, x, y, w, h)
		}
		if _, y, _, _, _ := m.Bounds(); math.Abs(y-10) > 0.01 {
			t.Fatalf("step %d: scrolled box at y %v", i, y)
		}
	}
}

// TestLiveHitTransformed hits a page below its first screen and boxes
// that transforms move, where Bounds says they are.
func TestLiveHitTransformed(t *testing.T) {
	p := openLive(t, liveStyle+`<body><div style="height:400px"></div><button id=low>low</button>
<div id=d style="position:absolute;left:150px;top:10px;transform:translateX(-50%);display:flex;gap:20px"><a id=a href=#>one</a><a id=b href=#>two</a></div>
<div id=r style="position:absolute;left:40px;top:100px;width:60px;height:20px;transform:rotate(90deg)"></div></body>`)
	for _, id := range []string{"low", "a", "b", "r"} {
		n := p.ElementByID(id)
		x, y, w, h, ok := n.Bounds()
		if !ok {
			t.Fatalf("%s has no bounds", id)
		}
		if got := p.ElementAt(x+w/2, y+h/2); got != n {
			t.Errorf("%s at %v %v %v %v: hit %s", id, x, y, w, h, got.ID())
		}
	}
	if x, _, _, _, _ := p.ElementByID("a").Bounds(); !(x < 150) {
		t.Errorf("translated link at x %v", x)
	}
	if _, _, w, h, _ := p.ElementByID("r").Bounds(); math.Abs(w-20) > 0.01 || math.Abs(h-60) > 0.01 {
		t.Errorf("rotated box %v×%v, want 20×60", w, h)
	}
	// A flex item measured before it is laid out moves its box once.
	p = openLive(t, liveStyle+`<body><div style="display:flex;align-items:center;gap:32px"><div style="flex-grow:1;width:66%"><div><div style="position:relative;overflow:hidden;border-radius:12px;aspect-ratio:16/10">
<div id=mp style="position:absolute;inset:0"><div id=m style="position:absolute;left:50%;top:50%;translate:-50% -50%;width:100%;max-width:101px"><button>in</button></div></div></div></div></div><div style="flex-grow:1">text</div></div></body>`)
	px, py, pw, ph, _ := p.ElementByID("mp").Bounds()
	if x, y, w, h, _ := p.ElementByID("m").Bounds(); math.Abs(x+w/2-px-pw/2) > 0.5 || math.Abs(y+h/2-py-ph/2) > 0.5 {
		t.Errorf("centered box at %v %v %v×%v in %v %v %v×%v", x, y, w, h, px, py, pw, ph)
	}
}

func TestLiveMemory(t *testing.T) {
	p := openLive(t, liveStyle+`<body><div class=box></div><img src="data:image/gif;base64,R0lGODlhAQABAIAAAP///wAAACwAAAAAAQABAAACAkQBADs="></body>`)
	var first uint64
	for i := range 50 {
		p.SetViewport(300+i%2, 200)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if i == 5 {
			first = p.Stats.PageBytes
		}
	}
	if p.Stats.PageBytes > first {
		t.Fatalf("page memory grew from %d to %d over renders", first, p.Stats.PageBytes)
	}
}

func TestLiveFocusRing(t *testing.T) {
	p := openLive(t, liveStyle+`<body><button id=a>A</button> <button id=b>B</button></body>`)
	p.KeyDown("Tab", "Tab", Mods{})
	same(t, p, liveStyle+`<body><button id=a autofocus>A</button> <button id=b>B</button></body>`)
	x, y, w, h, _ := p.ElementByID("b").Bounds()
	p.Click(x+w/2, y+h/2, Mods{})
	if p.Focused() != p.ElementByID("b") {
		t.Fatal("the click did not focus b")
	}
	// Away from b, which would look hovered.
	p.MouseMove(x+w+40, y+h/2, Mods{})
	same(t, p, liveStyle+`<body><button id=a>A</button> <button id=b>B</button></body>`)
}

func TestLiveHover(t *testing.T) {
	css := `<style>body{margin:8px} div{width:60px;height:40px;background:teal} div:hover{background:orange} p:active span{color:red}</style>`
	p := openLive(t, css+`<body><div id=d></div><p><span>x</span></p></body>`)
	x, y, w, h, _ := p.ElementByID("d").Bounds()
	p.MouseMove(x+w/2, y+h/2, Mods{})
	same(t, p, `<style>body{margin:8px} div{width:60px;height:40px;background:orange}</style><body><div id=d></div><p><span>x</span></p></body>`)
	sp, _ := p.Body().QuerySelector("span")
	sx, sy, sw, sh, _ := sp.Bounds()
	p.MouseMove(sx+sw/2, sy+sh/2, Mods{})
	p.MouseDown(sx+sw/2, sy+sh/2, 0, 1, Mods{})
	same(t, p, `<style>body{margin:8px} div{width:60px;height:40px;background:teal} span{color:red}</style><body><div id=d></div><p><span>x</span></p></body>`)
	p.MouseUp(sx+sw/2, sy+sh/2, 0, Mods{})
	same(t, p, css+`<body><div id=d></div><p><span>x</span></p></body>`)
}

func TestLiveCursor(t *testing.T) {
	p := openLive(t, `<style>body{margin:8px;font:16px sans-serif} div{height:30px;cursor:move} i{pointer-events:none}</style><body><a id=a href=x>link</a><div id=d><i>under</i></div><p id=p>text</p></body>`)
	at := func(id string) string {
		x, y, _, h, _ := p.ElementByID(id).Bounds()
		return p.CursorAt(x+3, y+h/2) + "/" + p.CursorAt(150, y+h/2)
	}
	if got := at("a") + " " + at("d") + " " + at("p"); got != "pointer/default move/move text/default" {
		t.Fatalf("cursors %s", got)
	}
	p = openLive(t, `<body><input id=i style="width:200px"> <textarea id=t></textarea> <input id=b type=button value=b> <input id=c style="cursor:pointer"></body>`)
	for id, want := range map[string]string{"i": "text", "t": "text", "b": "default", "c": "pointer"} {
		x, y, w, h, _ := p.ElementByID(id).Bounds()
		if got := p.CursorAt(x+w-4, y+h/2); got != want {
			t.Errorf("cursor over the empty end of %s: %q, want %q", id, got, want)
		}
	}
}

// TestLiveAnimationClock styles CSS animations at the time SetTime gives,
// renders again while one runs, and paints only the rows SetVisible asks
// for.
func TestLiveAnimationClock(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>
@keyframes fade { from { opacity: 0 } to { opacity: 1 } }
#a { animation: fade 1s linear both; height: 20px; background: #000 }
body { margin: 0; height: 2000px }
</style><div id=a></div>`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	a := p.ElementByID("a")
	for _, c := range []struct {
		at        time.Duration
		opacity   string
		animating bool
	}{{0, "0", true}, {500 * time.Millisecond, "0.5", true}, {2 * time.Second, "1", false}} {
		p.SetTime(c.at)
		if !p.Dirty() && c.at > 0 {
			t.Errorf("at %v: not dirty", c.at)
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if got := a.ComputedStyle("opacity"); got != c.opacity {
			t.Errorf("at %v: opacity %q, want %q", c.at, got, c.opacity)
		}
		if p.Animating() != c.animating {
			t.Errorf("at %v: animating %v", c.at, p.Animating())
		}
	}
	p.SetTime(3 * time.Second)
	if p.Dirty() {
		t.Error("dirty with no animation running")
	}

	p.SetVisible(0, 50)
	img := p.Image()
	if got := img.RGBAAt(5, 5); got != (color.RGBA{0, 0, 0, 0xff}) {
		t.Errorf("visible pixel %v", got)
	}
	want := func(when string, bands ...int) {
		t.Helper()
		var got []int
		for b := range paint.Bands(p.fbH) {
			if p.valid[b>>6]&(1<<(b&63)) != 0 {
				got = append(got, b)
			}
		}
		if !slices.Equal(got, bands) {
			t.Errorf("%s: bands painted %v, want %v", when, got, bands)
		}
	}
	want("first", 0, 1)
	p.SetVisible(1000, 1100)
	p.Image()
	want("after scrolling", 0, 1, 31, 32, 33, 34)
	p.SetVisible(1050, 1150)
	p.Image()
	want("after scrolling on", 0, 1, 31, 32, 33, 34, 35)

	// A change paints again only the bands it draws in.
	a.SetAttr("style", "background: #00f")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.Image()
	want("a changed out of view", 1, 31, 32, 33, 34, 35)
	p.SetVisible(0, 50)
	if got := p.Image().RGBAAt(5, 5); got != (color.RGBA{0, 0, 0xff, 0xff}) {
		t.Errorf("changed pixel %v", got)
	}
	want("a changed in view", 0, 1, 31, 32, 33, 34, 35)
}

// TestLiveAnimationNotShown runs no animation of an element not shown, as
// reCAPTCHA's spinner, which spins forever under display: none once the
// challenge opens: the page does not render again for it.
func TestLiveAnimationNotShown(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>
@keyframes spin { to { transform: rotate(360deg) } }
#s { animation: spin 1s linear infinite; font-size: 20px; width: 1em; height: 1em }
</style><div id=s style="display: none"></div>`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if p.Animating() {
		t.Error("animating an element with display: none")
	}
	p.ElementByID("s").SetAttr("style", "")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if !p.Animating() {
		t.Error("not animating once shown")
	}
}

// TestAnimateTranslateList blends translate's two-length lists item by
// item when one end is a calc(), as Chrome does, rather than jumping
// between the ends halfway.
func TestAnimateTranslateList(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>
@keyframes across { 0% { translate: -200px 0 } to { translate: calc(100vw + 80px) 10px } }
#a { animation: across 1s linear both; position: absolute; left: 0; top: 0; width: 20px; height: 20px; background: #000 }
body { margin: 0 }
</style><div id=a></div>`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct {
		at   time.Duration
		x, y int // the box's top-left
	}{{250 * time.Millisecond, -105, 2}, {500 * time.Millisecond, -10, 5}, {750 * time.Millisecond, 85, 7}} {
		p.SetTime(c.at)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		img := p.Image()
		for _, x := range []int{c.x - 1, c.x, c.x + 19, c.x + 20} {
			if x < 0 || x >= 100 {
				continue
			}
			in := x >= c.x && x < c.x+20
			if got := img.RGBAAt(x, c.y+8).R == 0; got != in {
				t.Errorf("at %v: pixel %d covered %v, want %v", c.at, x, got, in)
			}
		}
	}
}

// TestAnimationPlayState keeps each animation's own clock: one paused
// holds its current time until it runs again, from where it stopped, and
// one given to an element later starts then, as in Chrome.
// TestAnimationBesideSVGImage checks that styling an SVG image the page
// shows leaves the clocks of the document's animations be.
func TestAnimationBesideSVGImage(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>
@keyframes fade { from { opacity: 0 } to { opacity: 1 } }
#a { animation: fade 10s linear both }
#b { width: 10px; height: 10px; background: url("data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' width='10' height='10'><rect width='10' height='10'/></svg>") }
</style><div id=a></div><div id=b></div>`), Options{Width: 100, Height: 100, Resources: func(string, Kind) ([]byte, error) { return nil, errNoResources }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, at := range []time.Duration{0, time.Second, 3 * time.Second} {
		p.SetTime(at)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
	}
	if got := p.ElementByID("a").ComputedStyle("opacity"); got != "0.3" {
		t.Errorf("opacity %q at 3s, want 0.3", got)
	}
}

func TestAnimationPlayState(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>
@keyframes fade { from { opacity: 0 } to { opacity: 1 } }
#a { animation: fade 10s linear both }
#a.held { animation-play-state: paused }
#b { animation: fade 10s linear paused both }
.late { animation: fade 10s linear both }
</style><div id=a></div><div id=b></div><div id=c></div>`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	a, b, c := p.ElementByID("a"), p.ElementByID("b"), p.ElementByID("c")
	step := func(at time.Duration, change func()) {
		t.Helper()
		p.SetTime(at)
		if change != nil {
			change()
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
	}
	want := func(n Node, id, opacity string) {
		t.Helper()
		if got := n.ComputedStyle("opacity"); got != opacity {
			t.Errorf("#%s: opacity %q, want %q", id, got, opacity)
		}
	}
	step(0, nil)
	step(2*time.Second, func() { a.SetAttr("class", "held") })
	want(a, "a", "0.2")
	step(5*time.Second, func() { c.SetAttr("class", "late") })
	want(a, "a", "0.2")
	want(b, "b", "0")
	want(c, "c", "0")
	step(6*time.Second, func() { a.SetAttr("class", "") })
	want(a, "a", "0.2")
	want(c, "c", "0.1")
	step(9*time.Second, nil)
	want(a, "a", "0.5")
	want(c, "c", "0.4")
	want(b, "b", "0")
}

// TestRemovedUnstyled checks that a subtree taken out of the document
// keeps no styles, which the page may free before it is put back.
func TestRemovedUnstyled(t *testing.T) {
	p := openLive(t, `<div id=p><div id=a><b>x</b><i>y</i></div></div>`)
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	a := p.ElementByID("a")
	if p.doc.Aux(a.ref()) == 0 {
		t.Fatal("not styled")
	}
	if err := p.ElementByID("p").RemoveChild(a); err != nil {
		t.Fatal(err)
	}
	for n := a.ref(); n != 0; n = nextNode(p.doc, n, a.ref()) {
		if p.doc.Aux(n) != 0 {
			t.Fatalf("node %d keeps style %d", n, p.doc.Aux(n))
		}
	}
}

func TestReclaim(t *testing.T) {
	p := openLive(t, liveStyle+`<div class=box></div>`)
	a := pagemem.NewArena(p.mem)
	const n = 1 << 20
	r := a.AllocUninit(n, 8)
	b := p.mem.Slice(r, n)
	for i := range b {
		b[i] = 1
	}
	a.Reset()
	p.SetTime(reclaimInterval)
	r = a.AllocUninit(n, 8)
	if bytes.Count(p.mem.Slice(r, n), []byte{0}) != n {
		t.Error("pages given back to the page's memory still hold what they held after a reclaim")
	}
}

// TestLiveChurnMemory keeps 200 rows, replacing 10 of them an update:
// the document keeps its size, so the page's memory must stop growing
// once it has made a few thousand nodes it no longer has. The Nodes of
// the rows removed are dropped, and Go's collector runs before each
// render, as the page keeps every node a Node is held of.
func TestLiveChurnMemory(t *testing.T) {
	p, err := Open([]byte(`<body></body>`), Options{Width: 1280, Height: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	body := p.Body()
	var rows []Node
	add := func(i int) {
		d, err := p.CreateElement("div")
		if err != nil {
			t.Fatal(err)
		}
		if err := d.SetInnerHTML(fmt.Sprintf("<b>row</b> <i>%d</i>", i)); err != nil {
			t.Fatal(err)
		}
		if err := body.AppendChild(d); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, d)
	}
	for i := range 200 {
		add(i)
	}
	var at200 uint64
	for u := 1; u <= 1000; u++ {
		for range 10 {
			rows[0].Remove()
			rows[0] = Node{}
			rows = rows[1:]
			add(u)
		}
		runtime.GC()
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if u == 200 {
			at200 = p.mem.Size()
		}
	}
	if p.mem.Size() > at200 {
		t.Errorf("page memory grew from %d MiB after 200 updates to %d MiB after 1000", at200>>20, p.mem.Size()>>20)
	}
}
