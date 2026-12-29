package page

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/paint"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

const scrollPage = `<!doctype html><style>body{margin:0}div{height:100px;border-bottom:1px solid #888}#w{height:10px}</style>` +
	`<div id=w></div>` + `<div>1</div><div>2</div><div>3</div><div>4</div><div>5</div><div>6</div><div>7</div><div>8</div><div>9</div><div>10</div>`

func openScrolled(t *testing.T, src string, w, h int) *Page {
	t.Helper()
	p, err := Open([]byte(src), Options{Width: w, Height: h, MinHeight: h, Scrolled: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	return p
}

func viewport(p *Page) *image.RGBA {
	w, h := p.Viewport()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	p.DrawViewport(img, image.Point{})
	return img
}

// TestViewportScrollBar checks that a scrolled page whose content
// overflows its viewport lays out narrower by a scroll bar, which it draws
// at the viewport's right as the layout draws the bar of a viewport whose
// overflow is scroll, and that scrolling shows the content further down.
func TestViewportScrollBar(t *testing.T) {
	const w, h = 300, 200
	p := openScrolled(t, scrollPage, w, h)
	if cw, _ := p.ClientSize(); cw != w-style.ScrollbarWidth {
		t.Fatalf("client width %d, want %d", cw, w-style.ScrollbarWidth)
	}
	if _, _, bw, _, _ := p.ElementByID("w").LayoutBounds(); bw != w-style.ScrollbarWidth {
		t.Fatalf("a block is %v wide, want %d", bw, w-style.ScrollbarWidth)
	}
	ref, err := Load([]byte(`<!doctype html><style>html{overflow-y:scroll}`+scrollPage[len(`<!doctype html><style>`):]), Options{Width: w, Height: h})
	if err != nil {
		t.Fatal(err)
	}
	defer ref.Close()
	want, got := ref.Image(), viewport(p)
	for y := range h {
		a := got.Pix[got.PixOffset(0, y):got.PixOffset(w, y)]
		b := want.Pix[want.PixOffset(0, y):want.PixOffset(w, y)]
		if !bytes.Equal(a, b) {
			t.Fatalf("row %d differs from a page with overflow-y: scroll", y)
		}
	}
	p.ScrollTo(0, 250)
	if _, y := p.ScrollPosition(); y != 250 || !p.Scrolled() {
		t.Fatalf("scrolled to %v", y)
	}
	got = viewport(p)
	img := p.Image()
	for y := range h {
		a := got.Pix[got.PixOffset(0, y):got.PixOffset(w-style.ScrollbarWidth, y)]
		b := img.Pix[img.PixOffset(0, y+250):img.PixOffset(w-style.ScrollbarWidth, y+250)]
		if !bytes.Equal(a, b) {
			t.Fatalf("row %d is not the page's row %d", y, y+250)
		}
	}
	p.ScrollTo(0, 1e6)
	if _, y := p.ScrollPosition(); int(y) != p.canvasHeight()-h {
		t.Fatalf("scrolled past the end, to %v of %d", y, p.canvasHeight()-h)
	}
}

// TestViewportShort checks that a page that fits its viewport has no bar
// and does not scroll.
func TestViewportShort(t *testing.T) {
	p := openScrolled(t, `<!doctype html><p>short`, 300, 200)
	if cw, _ := p.ClientSize(); cw != 300 {
		t.Fatalf("client width %d with no bar", cw)
	}
	p.ScrollTo(0, 50)
	if _, y := p.ScrollPosition(); y != 0 {
		t.Fatalf("scrolled to %v", y)
	}
}

// TestViewportResizedShort grows and shrinks the viewport of a page
// shorter than it: its canvas follows the viewport, painted with the
// canvas color, and scrolls no further, as Chrome 143 has it. Until it
// renders again, the viewport shows the canvas color past the old canvas.
func TestViewportResizedShort(t *testing.T) {
	for _, open := range []int{260, 460} {
		p := openScrolled(t, `<!doctype html><body style="background: #ccc">hello`, 400, open)
		at := func(when string, h int) {
			t.Helper()
			img := viewport(p)
			for _, y := range []int{5, h - 5} {
				if c := img.RGBAAt(150, y); c != (color.RGBA{0xcc, 0xcc, 0xcc, 0xff}) {
					t.Errorf("opened %d tall, %s: at %d of %d: %v", open, when, y, h, c)
				}
			}
		}
		p.SetViewport(400, 720-open)
		at("resized, not rendered", 720-open)
		for _, h := range []int{720 - open, open, 720 - open} {
			p.SetViewport(400, h)
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
			if d := p.Image().Rect.Dy(); d != h {
				t.Errorf("opened %d tall: canvas %d tall in a viewport %d tall", open, d, h)
			}
			if m, _ := p.UserScroll(); m != 0 {
				t.Errorf("opened %d tall: viewport %d tall scrolls %d", open, h, m)
			}
			at("rendered", h)
		}
	}
}

// TestViewportHidden checks that the user cannot scroll a viewport whose
// overflow is hidden, which has no bar, while scripts can.
func TestViewportHidden(t *testing.T) {
	p := openScrolled(t, `<!doctype html><style>html{overflow:hidden}</style>`+scrollPage[len(`<!doctype html>`):], 300, 200)
	if cw, _ := p.ClientSize(); cw != 300 {
		t.Fatalf("client width %d with no bar", cw)
	}
	p.Wheel(0, 100)
	if _, y := p.ScrollPosition(); y != 0 {
		t.Fatalf("the wheel scrolled to %v", y)
	}
	p.ScrollTo(0, 100)
	if _, y := p.ScrollPosition(); y != 100 {
		t.Fatalf("scrolled to %v", y)
	}
}

// TestViewportRootNone lays out a page whose root element has display:
// none, whose body is then not styled again: what its record held before,
// as with scroll bars here, must not give the viewport bars.
func TestViewportRootNone(t *testing.T) {
	p := openLive(t, `<!doctype html><body style="overflow:scroll">text</body>`)
	html := p.DocumentElement()
	body := p.Body().ref()
	scroll := p.doc.Aux(body)
	html.SetAttr("style", "display:none")
	sd := p.restyle(false)
	p.doc.SetAux(body, scroll)
	if err := p.layOut(sd); err != nil {
		t.Fatal(err)
	}
	if n := p.list.Len(); n != 0 || p.list.OverflowY != 0 {
		t.Fatalf("%d commands, overflow %v", n, p.list.OverflowY)
	}
}

// TestViewportBarInput checks the viewport's scroll bar as the mouse uses
// it: an arrow scrolls by a line, again while held, the track by a page
// towards the mouse, and dragging the thumb by the content it spans, the
// page seeing a mousedown for each press, as in Chrome (js TestBarPress).
func TestViewportBarInput(t *testing.T) {
	const w, h = 300, 200
	p := openScrolled(t, scrollPage, w, h)
	downs := 0
	p.Document().AddEventListener("mousedown", func(*Event) { downs++ }, ListenerOptions{})
	x := float64(w - 7)
	scroll := func() float64 { _, y := p.ScrollPosition(); return y }

	p.MouseDown(x, h-5, 0, 1, Mods{})
	if scroll() != lineStep {
		t.Fatalf("the down arrow scrolled to %v", scroll())
	}
	p.SetTime(repeatDelay - time.Millisecond)
	if scroll() != lineStep {
		t.Fatalf("held, it scrolled again too soon, to %v", scroll())
	}
	p.SetTime(repeatDelay + repeatEvery)
	if scroll() != 3*lineStep {
		t.Fatalf("held, it scrolled to %v, want %d", scroll(), 3*lineStep)
	}
	p.MouseUp(x, scroll()+h-5, 0, Mods{})
	if p.Animating() {
		t.Fatal("still animating after release")
	}

	p.ScrollTo(0, 0)
	p.MouseDown(x, h-30, 0, 1, Mods{})
	if scroll() != p.PageStep() {
		t.Fatalf("the track paged to %v, want %v", scroll(), p.PageStep())
	}
	p.MouseUp(x, scroll()+h-30, 0, Mods{})

	p.ScrollTo(0, 0)
	b := p.bar()
	at, n := b.Thumb()
	p.MouseDown(x, float64(at+n/2), 0, 1, Mods{})
	if scroll() != 0 {
		t.Fatalf("pressing the thumb scrolled to %v", scroll())
	}
	p.MouseMove(x, float64(at+n/2+20), Mods{})
	if want := float64(b.Dragged(at + 20)); scroll() != want || want == 0 {
		t.Fatalf("dragging the thumb 20px scrolled to %v, want %v", scroll(), want)
	}
	p.MouseUp(x, scroll()+float64(at+n/2+20), 0, Mods{})
	if downs != 3 {
		t.Fatalf("the page saw %d mousedowns over its scroll bar, want 3", downs)
	}
	p.MouseDown(10, 10, 0, 1, Mods{})
	if downs != 4 {
		t.Fatal("the page saw no mousedown over its content")
	}
}

// laidOut reports whether p laid out again since its Stats were cleared,
// rather than moving what it kept or drawing it where it scrolled to.
func laidOut(p *Page) bool { return p.Stats.Commands > 0 && !p.Stats.Moved }

// TestViewportPinned checks that boxes fixed in the viewport stay where
// they are in it as it scrolls, one placed by its insets, one at its
// static position, and that a sticky one sticks to its top once its place
// in the content scrolls past it, until its block ends.
func TestViewportPinned(t *testing.T) {
	const w, h = 300, 200
	const src = `<!doctype html><style>body{margin:0}
#top{position:fixed;top:0;left:0;right:0;height:20px;background:#c00}
#bottom{position:fixed;bottom:5px;left:10px;width:30px;height:10px;background:#0c0}
#static{position:fixed;left:50px;width:10px;height:10px;background:#00c}
#sec{height:600px}#stick{position:sticky;top:20px;height:10px;background:#cc0}
</style><div id=top></div><div id=bottom></div><div style="height:100px"></div><div id=static></div><div id=sec><div style="height:50px"></div><div id=stick></div></div><div style="height:2000px"></div>`
	p := openScrolled(t, src, w, h)
	at := func(id string) [2]float64 {
		x, y, _, _, ok := p.ElementByID(id).Bounds()
		if !ok {
			t.Fatalf("no box for %s", id)
		}
		_, s := p.ScrollPosition()
		return [2]float64{x, y - s}
	}
	top, bottom, static := at("top"), at("bottom"), at("static")
	if top != [2]float64{0, 0} || bottom != [2]float64{10, h - 15} || static != [2]float64{50, 100} {
		t.Fatalf("at the top: top %v, bottom %v, static %v", top, bottom, static)
	}
	if s := at("stick"); s != [2]float64{0, 150} {
		t.Fatalf("sticky box at %v before scrolling", s)
	}
	for _, y := range []float64{37, 131, 300, 650} {
		p.Stats = Stats{}
		p.ScrollTo(0, y)
		img := viewport(p)
		if laidOut(p) {
			t.Fatalf("scrolled %v: laid out again", y)
		}
		ref, err := Open([]byte(src), Options{Width: w, Height: h, MinHeight: h, Scrolled: true})
		if err != nil {
			t.Fatal(err)
		}
		ref.full = true
		ref.flow.Drop()
		if err := ref.Render(); err != nil {
			t.Fatal(err)
		}
		ref.ScrollTo(0, y)
		fresh := viewport(ref)
		ref.Close()
		if ref.Stats.Moved {
			t.Fatal("the page laid out from scratch kept its layout")
		}
		if !bytes.Equal(img.Pix, fresh.Pix) {
			t.Fatalf("scrolled %v: differs from a page laid out there", y)
		}
		if got := at("top"); got != top {
			t.Fatalf("scrolled %v: the top box is at %v", y, got)
		}
		if got := at("bottom"); got != bottom {
			t.Fatalf("scrolled %v: the bottom box is at %v", y, got)
		}
		if got := at("static"); got != static {
			t.Fatalf("scrolled %v: the box at its static position is at %v", y, got)
		}
		if c := img.RGBAAt(5, 5); c.R != 0xcc || c.G != 0 {
			t.Fatalf("scrolled %v: the top box is not drawn at the top, %v there", y, c)
		}
		want := 150 - y
		if want < 20 {
			// It sticks below the top box until its block's end.
			want = min(20, 100+600-10-y)
		}
		if got := at("stick"); got[1] != want {
			t.Fatalf("scrolled %v: the sticky box is at %v, want %v", y, got[1], want)
		}
	}
}

const boxPage = `<!doctype html><style>body{margin:0}#b{width:200px;height:150px;margin:20px;border:3px solid #444;padding:4px;overflow:%s}
#b div{height:40px;background:linear-gradient(#fa0,#0af)}#b div:nth-child(2n){background:#3c3}%s</style>
<div id=b>%s<div>1</div><div>2</div><div>3</div><div>4</div><div>5</div><div>6</div><div>7</div><div>8</div></div><div style="height:2000px"></div>`

func boxSrc(overflow, css, first string) string {
	return fmt.Sprintf(boxPage, overflow, css, first)
}

// fresh is src, opened and laid out from scratch with box id scrolled to
// (left, top) and the viewport to y.
func fresh(t *testing.T, src string, w, h int, id string, left, top, y float64) *image.RGBA {
	t.Helper()
	p, err := Open([]byte(src), Options{Width: w, Height: h, MinHeight: h, Scrolled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.full = true
	p.flow.Drop()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.ElementByID(id).ScrollBoxTo(left, top)
	p.ScrollTo(0, y)
	img := viewport(p)
	if p.Stats.Moved {
		t.Fatal("the page laid out from scratch kept its layout")
	}
	return img
}

// TestBoxScroll checks that a box whose overflow is hidden scrolls its
// content, as moving it up by a margin shows it, within the content, on
// the layout kept, and that its position survives a layout.
func TestBoxScroll(t *testing.T) {
	const w, h = 300, 250
	p := openScrolled(t, boxSrc("hidden", "", ""), w, h)
	b := p.ElementByID("b")
	sb, ok := b.ScrollBox()
	if !ok || sb.W != 208 || sb.H != 158 || sb.ScrollH != 328 || sb.Top != 0 {
		t.Fatalf("scroll box %+v, %v", sb, ok)
	}
	b.ScrollBoxTo(0, 30)
	got := viewport(p)
	if !p.Stats.Moved {
		t.Fatal("scrolling the box laid the page out again")
	}
	if sb, _ := b.ScrollBox(); sb.Top != 30 {
		t.Fatalf("scrolled to %d", sb.Top)
	}
	want := viewport(openScrolled(t, boxSrc("hidden", "#b div:first-child{margin-top:-30px}", ""), w, h))
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("differs from its content moved up by its margin")
	}
	b.ScrollBoxTo(0, 1e6)
	if sb, _ := b.ScrollBox(); sb.Top != sb.ScrollH-sb.H {
		t.Fatalf("scrolled past the end, to %d of %d", sb.Top, sb.ScrollH-sb.H)
	}
	if got := p.ScrolledBoxes(); len(got) != 1 || got[0].ref() != b.ref() {
		t.Fatalf("scrolled boxes %v", got)
	}
	b.ScrollBoxTo(0, 30)
	p.Body().AppendChild(p.CreateTextNode("more"))
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if sb, _ := b.ScrollBox(); sb.Top != 30 {
		t.Fatalf("a layout moved it to %d", sb.Top)
	}
}

// TestBoxScrollBars checks that a box whose overflow is scroll draws its
// bars where it is scrolled to, the same on the layout kept as from
// scratch, with a sticky box in it sticking to its top.
func TestBoxScrollBars(t *testing.T) {
	const w, h = 300, 250
	src := boxSrc("scroll", "#b #s{position:sticky;top:0;height:12px;background:#c00}", "<div id=s></div>")
	p := openScrolled(t, src, w, h)
	b := p.ElementByID("b")
	for _, top := range []float64{7, 60, 1000, 0} {
		b.ScrollBoxTo(0, top)
		got := viewport(p)
		sb, _ := b.ScrollBox()
		if want := fresh(t, src, w, h, "b", 0, top, 0); !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("scrolled to %v: differs from a page laid out there", top)
		}
		_, y, _, _, _ := p.ElementByID("s").Bounds()
		// Below the padding, where it is in the flow and where it sticks
		// within it, as Chrome 143 has it.
		if want := float64(sb.Y + 4); y != want {
			t.Fatalf("scrolled to %v: the sticky box is at %v, want %v", top, y, want)
		}
	}
}

// TestBoxWheel checks that the wheel scrolls the innermost box under the
// mouse that can scroll that way, then the viewport, but not a box whose
// overflow is hidden.
func TestBoxWheel(t *testing.T) {
	const w, h = 300, 250
	p := openScrolled(t, boxSrc("auto", "", ""), w, h)
	b := p.ElementByID("b")
	p.WheelAt(100, 100, 0, 100, Mods{})
	if sb, _ := b.ScrollBox(); sb.Top != 100 {
		t.Fatalf("the wheel scrolled the box to %d", sb.Top)
	}
	if _, y := p.ScrollPosition(); y != 0 {
		t.Fatalf("the wheel scrolled the viewport to %v", y)
	}
	p.WheelAt(100, 100, 0, 100, Mods{})
	p.WheelAt(100, 100, 0, 100, Mods{})
	sb, _ := b.ScrollBox()
	if sb.Top != sb.ScrollH-sb.H {
		t.Fatalf("the wheel scrolled the box to %d", sb.Top)
	}
	if _, y := p.ScrollPosition(); y != 100 {
		t.Fatalf("at the box's end, the wheel scrolled the viewport to %v", y)
	}
	q := openScrolled(t, boxSrc("hidden", "", ""), w, h)
	q.WheelAt(100, 100, 0, 100, Mods{})
	if sb, _ := q.ElementByID("b").ScrollBox(); sb.Top != 0 {
		t.Fatalf("the wheel scrolled a hidden box to %d", sb.Top)
	}
}

// TestBoxBarInput checks a box's scroll bar as the mouse uses it: an
// arrow scrolls it by a line, the track by a page, the thumb as dragged,
// and the page sees a mousedown for each press.
func TestBoxBarInput(t *testing.T) {
	const w, h = 300, 250
	p := openScrolled(t, boxSrc("scroll", "", ""), w, h)
	b := p.ElementByID("b")
	downs := 0
	p.Document().AddEventListener("mousedown", func(*Event) { downs++ }, ListenerOptions{})
	sb, _ := b.ScrollBox()
	top := func() int { s, _ := b.ScrollBox(); return s.Top }
	x := float64(sb.X + sb.W + 7)
	bottom := float64(sb.Y + sb.H - 5)
	p.MouseDown(x, bottom, 0, 1, Mods{})
	p.MouseUp(x, bottom, 0, Mods{})
	if top() != lineStep {
		t.Fatalf("the down arrow scrolled the box to %d", top())
	}
	if p.CursorAt(x, bottom) != "default" {
		t.Fatalf("cursor %q over the bar", p.CursorAt(x, bottom))
	}
	b.ScrollBoxTo(0, 0)
	p.MouseDown(x, bottom-25, 0, 1, Mods{})
	p.MouseUp(x, bottom-25, 0, Mods{})
	if want := pageStep(sb.H); top() != want {
		t.Fatalf("the track paged the box to %d, want %d", top(), want)
	}
	b.ScrollBoxTo(0, 0)
	v, _ := p.barFor(b.ref(), true)
	at, n := v.Thumb()
	y := float64(v.Y + at + n/2)
	p.MouseDown(x, y, 0, 1, Mods{})
	p.MouseMove(x, y+20, Mods{})
	if want := int(v.Dragged(at + 20)); top() != want || want == 0 {
		t.Fatalf("dragging the thumb 20px scrolled the box to %d, want %d", top(), want)
	}
	p.MouseUp(x, y+20, 0, Mods{})
	if downs != 3 {
		t.Fatalf("the page saw %d mousedowns over the box's bar, want 3", downs)
	}
}

// TestPinnedAfterLayout checks that a sticky box stuck to the viewport
// when the page was laid out moves right on the layout kept.
func TestPinnedAfterLayout(t *testing.T) {
	const w, h = 300, 200
	src := `<!doctype html><style>body{margin:0}#sec{height:600px}#stick{position:sticky;top:20px;height:10px;background:#cc0}</style>` +
		`<div style="height:100px"></div><div id=sec><div style="height:50px"></div><div id=stick></div></div><div id=f style="height:2000px"></div>`
	p := openScrolled(t, src, w, h)
	p.ScrollTo(0, 300)
	p.flow.Drop()
	p.changed()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if !p.flow.Kept() {
		t.Fatal("no layout kept")
	}
	p.Stats = Stats{}
	p.ScrollTo(0, 37)
	viewport(p)
	if laidOut(p) {
		t.Fatal("laid out again")
	}
	if _, y, _, _, _ := p.ElementByID("stick").Bounds(); y-37 != 113 {
		t.Fatalf("the sticky box is at %v, want 113", y-37)
	}
}

// TestBoxAutoBars checks that a box whose overflow is auto shows a scroll
// bar and makes room for it, as overflow-y: scroll does, only while its
// content overflows it.
func TestBoxAutoBars(t *testing.T) {
	const w, h = 300, 250
	p := openScrolled(t, boxSrc("auto", "", ""), w, h)
	b := p.ElementByID("b")
	if sb, _ := b.ScrollBox(); sb.W != 208-style.ScrollbarWidth {
		t.Fatalf("scrollport %d wide with a bar", sb.W)
	}
	scroll := viewport(openScrolled(t, boxSrc("auto", "#b{overflow-y:scroll}", ""), w, h))
	if got := viewport(p); !bytes.Equal(got.Pix, scroll.Pix) {
		t.Fatal("differs from overflow-y: scroll")
	}
	for !b.FirstChild().NextSibling().IsZero() {
		b.RemoveChild(b.LastChild())
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if sb, _ := b.ScrollBox(); sb.W != 208 {
		t.Fatalf("scrollport %d wide with no overflow", sb.W)
	}
	hidden := openScrolled(t, boxSrc("hidden", "", ""), w, h)
	hb := hidden.ElementByID("b")
	for !hb.FirstChild().NextSibling().IsZero() {
		hb.RemoveChild(hb.LastChild())
	}
	if err := hidden.Render(); err != nil {
		t.Fatal(err)
	}
	if got, want := viewport(p), viewport(hidden); !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("differs from overflow: hidden with no overflow")
	}
}

// TestRTLBoxScroll checks that a right-to-left box whose content
// overflows it to the left, a block, a line, flex items, with and without
// padding and borders and with its vertical bar at the left, scrolls as
// much as Chrome's does, from 0 at the right to negative scrollLeft at the
// left, showing its horizontal bar with the thumb where Chrome draws it.
func TestRTLBoxScroll(t *testing.T) {
	const src = `<html style="overflow:hidden"><body style="margin:0;background:#fff">
<style>.s{overflow:auto;width:200px;height:80px;margin:6px 0 0 20px;direction:rtl}
.g{background:linear-gradient(to right,#f00,#00f)}</style>
<div class=s id=a><div class=g style="width:500px;height:40px"></div></div>
<div class=s id=b style="border:3px solid #0a0;padding:10px 7px 5px 13px"><div class=g style="width:500px;height:30px"></div></div>
<div class=s id=c style="white-space:nowrap;font:16px sans-serif">abc <span style="display:inline-block;width:400px;height:20px" class=g></span> end</div>
<div class=s id=d style="display:flex;border:2px solid #000;padding:4px"><div class=g style="flex:none;width:150px;height:30px"></div><div style="flex:none;width:150px;height:30px;background:#0c0"></div></div>
<div class=s id=e style="height:100px;padding:5px"><div class=g style="width:400px;height:300px"></div></div>`
	p := openScrolled(t, src, 400, 600)
	// Chrome's scrollWidth and clientWidth, and the thumb's ends on a row
	// through each horizontal bar, scrolled to 0 and to -100.
	boxes := []struct {
		id      string
		sw, cw  int
		row     int
		at0, at []int
	}{
		{"a", 500, 200, 79, []int{137, 200}, []int{104, 167}},
		{"b", 520, 220, 183, []int{148, 223}, []int{112, 187}},
		{"c", 461, 200, 272, []int{132, 200}, []int{96, 164}},
		{"d", 308, 208, 368, []int{97, 210}, []int{41, 154}},
		{"e", 410, 195, 486, []int{137, 210}, []int{98, 171}},
	}
	thumb := func(img *image.RGBA, y int) []int {
		var run []int
		for x := 0; x < 260; x++ {
			if c := img.RGBAAt(x, y); c.R == 0x8b && c.G == 0x8b && c.B == 0x8b {
				if len(run) > 0 && run[1] == x-1 {
					run[1] = x
				} else if len(run) == 0 || run[1]-run[0] < 8 {
					run = []int{x, x}
				}
			}
		}
		return run
	}
	img := viewport(p)
	for _, b := range boxes {
		sb, _ := p.ElementByID(b.id).ScrollBox()
		if sb.ScrollW != b.sw || sb.W != b.cw || sb.Left != 0 {
			t.Errorf("%s: scrollWidth %d, clientWidth %d, scrollLeft %d, want %d, %d, 0", b.id, sb.ScrollW, sb.W, sb.Left, b.sw, b.cw)
		}
		if got := thumb(img, b.row); !slices.Equal(got, b.at0) {
			t.Errorf("%s: thumb at %v, want %v", b.id, got, b.at0)
		}
		p.ElementByID(b.id).ScrollBoxTo(-100, 0)
	}
	img = viewport(p)
	for _, b := range boxes {
		if got := thumb(img, b.row); !slices.Equal(got, b.at) {
			t.Errorf("%s: scrolled to -100, thumb at %v, want %v", b.id, got, b.at)
		}
	}
	a := p.ElementByID("a")
	for _, c := range [][2]float64{{50, 0}, {-1000, -300}} {
		a.ScrollBoxTo(c[0], 0)
		if sb, _ := a.ScrollBox(); float64(sb.Left) != c[1] {
			t.Errorf("scrolled to %v, scrollLeft %d, want %v", c[0], sb.Left, c[1])
		}
	}
}

// TestRTLOverflowChrome draws right-to-left boxes whose overflow is auto,
// holding an svg, a canvas, floats, a flex and a grid item and a block
// svg, and vertical ones holding an svg, against Chrome 143's screenshots
// of testdata/shapes/rtlsvg.html, the issue's page, and rtlplaced.html:
// none overflows, so none shows a scroll bar. Laid out at the origin
// before it was placed, each box took in the left edge of the page as
// the edge of its content.
func TestRTLOverflowChrome(t *testing.T) {
	for _, name := range []string{"rtlsvg", "rtlplaced"} {
		src, err := os.ReadFile("testdata/shapes/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		p := openScrolled(t, string(src), 600, 400)
		if n, at := unlikePixels(viewport(p), chromePNG(t, "testdata/shapes/"+name+".png")); n > 0 {
			t.Errorf("%s: %d pixels unlike Chrome's, first at %v", name, n, at)
		}
	}
}

// TestBarLooks checks that the thumb of the viewport's bar and of a box's
// darkens while the mouse is over it, back when it leaves, and that an
// arrow pressed is drawn smaller and darker.
func TestBarLooks(t *testing.T) {
	const w, h = 300, 250
	p := openScrolled(t, boxSrc("scroll", "", ""), w, h)
	ink := func(x, y int) [3]uint8 {
		// As the frame after the mouse moved renders it.
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		c := viewport(p).RGBAAt(x, y)
		return [3]uint8{c.R, c.G, c.B}
	}
	idle, dark := [3]uint8{0x8b, 0x8b, 0x8b}, [3]uint8{0x63, 0x63, 0x63}

	vb := p.bar()
	at, n := vb.Thumb()
	tx, ty := int(vb.X)+7, int(at+n/2)
	if c := ink(tx, ty); c != idle {
		t.Fatalf("viewport thumb %x idle", c)
	}
	p.MouseMove(float64(tx), float64(ty), Mods{})
	if !p.Dirty() {
		t.Fatal("hovering the viewport's thumb asks for no frame")
	}
	if c := ink(tx, ty); c != dark {
		t.Fatalf("viewport thumb %x hovered", c)
	}
	p.MouseMove(10, 10, Mods{})
	if c := ink(tx, ty); c != idle {
		t.Fatalf("viewport thumb %x after the mouse left", c)
	}

	b := p.ElementByID("b")
	v, _ := p.barFor(b.ref(), true)
	at, n = v.Thumb()
	bx, by := int(v.X)+7, int(v.Y+at+n/2)
	p.MouseMove(float64(bx), float64(by), Mods{})
	if c := ink(bx, by); c != dark {
		t.Fatalf("box thumb %x hovered", c)
	}
	p.MouseMove(10, 10, Mods{})
	if c := ink(bx, by); c != idle {
		t.Fatalf("box thumb %x after the mouse left", c)
	}

	// The down arrow's pixels, idle and pressed.
	arrow := func() (n int, c [3]uint8) {
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		img := viewport(p)
		for y := int(v.Y + v.Length - 18); y < int(v.Y+v.Length); y++ {
			for x := int(v.X); x < int(v.X+v.Thick); x++ {
				if k := img.RGBAAt(x, y); k.R < 0xc0 {
					n, c = n+1, [3]uint8{k.R, k.G, k.B}
				}
			}
		}
		return n, c
	}
	n0, c0 := arrow()
	ax, ay := float64(v.X+7), float64(v.Y+v.Length-5)
	p.MouseDown(ax, ay, 0, 1, Mods{})
	n1, c1 := arrow()
	p.MouseUp(ax, ay, 0, Mods{})
	if c0 != idle || c1 != dark || n1 >= n0 || n1 == 0 {
		t.Fatalf("down arrow %d px of %x idle, %d of %x pressed", n0, c0, n1, c1)
	}
}

// TestPinnedOverflow checks that boxes fixed in the viewport add nothing to
// how far it scrolls, as Chrome leaves them out of the root's scrollable
// overflow, so that scrolling to the end of a page with a fixed box taller
// than the viewport does not make the page longer.
func TestPinnedOverflow(t *testing.T) {
	const w, h = 300, 200
	const src = `<!doctype html><style>body{margin:0}
#menu{position:fixed;top:0;left:0;width:50px;height:150vh;background:#c00}
#off{position:fixed;top:100%;left:0;width:50px;height:400px}
</style><div id=menu></div><div id=off></div><div style="height:1000px"></div>`
	p := openScrolled(t, src, w, h)
	_, sh := p.ScrollSize()
	if sh != 1000 {
		t.Fatalf("scroll height %d, want 1000", sh)
	}
	for range 3 {
		p.ScrollTo(0, 1e6)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		p.changed()
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
	}
	if _, y := p.ScrollPosition(); y != 1000-h {
		t.Fatalf("scrolled to %v, want %d", y, 1000-h)
	}
	if _, sh := p.ScrollSize(); sh != 1000 {
		t.Fatalf("scroll height %d after scrolling, want 1000", sh)
	}
}

// TestFixedLayer checks that a scrolled page paints the boxes fixed in its
// viewport apart and draws them over the rest where it is scrolled to, as
// the page laid out with them there draws them, without laying out or
// ordering it again as it scrolls, finding them there; and that a page
// with a box painted over a fixed one paints them together.
func TestFixedLayer(t *testing.T) {
	const w, h = 300, 200
	const src = `<!doctype html><style>body{margin:0;font:14px sans-serif}
#bar{position:fixed;top:0;left:0;right:0;height:30px;background:#fff;box-shadow:0 2px 4px rgba(0,0,0,.4);z-index:5}
#glass{position:fixed;bottom:10px;right:20px;width:80px;height:40px;background:rgba(0,0,200,.3);border-radius:8px;opacity:.8}
.r{height:47px;border-bottom:1px solid #888;background:linear-gradient(#fa0,#0af)}
</style><div id=bar>Fixed bar text</div><div id=glass>glass</div>` + `<div class=r>1</div><div class=r>2</div><div class=r>3</div><div class=r>4</div><div class=r>5</div><div class=r>6</div><div class=r>7</div><div class=r>8</div><div class=r>9</div><div class=r>10</div>`
	p := openScrolled(t, src, w, h)
	if p.list.Fixed.Len() != 2 || p.list.FixedLayers.Len() == 0 {
		t.Fatalf("%d fixed boxes in %d layers apart", p.list.Fixed.Len(), p.list.FixedLayers.Len())
	}
	list := p.list
	for _, y := range []float64{0, 37, 131, 300} {
		p.ScrollTo(0, y)
		img := viewport(p)
		if p.list != list || p.Dirty() {
			t.Fatalf("scrolled %v: laid out again", y)
		}
		ref, err := Open([]byte(src), Options{Width: w, Height: h, MinHeight: h, Scrolled: true})
		if err != nil {
			t.Fatal(err)
		}
		ref.full, ref.unlayered = true, 1<<20
		ref.flow.Drop()
		ref.changed()
		if err := ref.Render(); err != nil {
			t.Fatal(err)
		}
		ref.ScrollTo(0, y)
		want := viewport(ref)
		if ref.list.Fixed.Len() != 0 {
			t.Fatal("the page laid out without layers keeps its fixed boxes apart")
		}
		ref.Close()
		// A translucent shadow drawn on the layer, then over the page,
		// is rounded twice, as Chrome rounds it.
		for i := range img.Pix {
			if d := int(img.Pix[i]) - int(want.Pix[i]); d < -1 || d > 1 {
				t.Fatalf("scrolled %v: pixel %d is %d, not %d, as painted on the page", y, i/4, img.Pix[i], want.Pix[i])
			}
		}
		_, y = p.ScrollPosition()
		if e := p.ElementAt(10, y+10); e.ID() != "bar" {
			t.Fatalf("scrolled %v: %q under the bar", y, e.ID())
		}
		if _, by, _, _, _ := p.ElementByID("bar").Bounds(); by != y {
			t.Fatalf("scrolled %v: the bar's bounds are at %v", y, by)
		}
		if _, by, _, _, _ := p.ElementByID("glass").LayoutBounds(); by != y+h-50 {
			t.Fatalf("scrolled %v: the glass's layout bounds are at %v", y, by)
		}
	}
	over := `<!doctype html><style>body{margin:0}#f{position:fixed;top:0;width:50px;height:50px;background:#c00}#o{position:absolute;top:10px;width:20px;height:20px;background:#0c0;z-index:1}</style>` +
		`<div id=f></div><div id=o></div><div style="height:1000px"></div>`
	q := openScrolled(t, over, w, h)
	// The box over it is on a plane over the fixed box's, as Chrome
	// composites it.
	if q.list.Fixed.Len() != 1 || q.list.Planes.Len() != 1 || !q.list.Planes.At(0).Content {
		t.Fatalf("a fixed box under another: %d apart, %d planes", q.list.Fixed.Len(), q.list.Planes.Len())
	}
	if c := viewport(q).RGBAAt(5, 15); c.G != 0xcc || c.R != 0 {
		t.Fatalf("the box over the fixed one is not over it: %v", c)
	}
	q.ScrollTo(0, 100)
	img := viewport(q)
	if c := img.RGBAAt(5, 15); c.R != 0xcc || c.G != 0 {
		t.Fatalf("the fixed box is not at the top scrolled: %v", c)
	}
}

// TestFixedScroller checks that a box that scrolls its overflow in a box
// fixed in the viewport, which the page paints apart, is where the scroll
// puts it: its scroll bar's arrow and the wheel over it scroll it, and it
// draws as the page laid out with it there draws it.
func TestFixedScroller(t *testing.T) {
	const w, h = 300, 200
	const src = `<!doctype html><style>body{margin:0}
#side{position:fixed;top:20px;left:0;width:100px;height:150px;overflow-y:scroll;background:#fff}
#side div{height:40px;background:linear-gradient(#fa0,#0af)}#side div:nth-child(2n){background:#3c3}
</style><div id=side><div></div><div></div><div></div><div></div><div></div><div></div><div></div><div></div></div><div style="height:2000px"></div>`
	p := openScrolled(t, src, w, h)
	if p.list.Fixed.Len() != 1 {
		t.Fatalf("%d fixed boxes apart", p.list.Fixed.Len())
	}
	side := p.ElementByID("side")
	top := func() int { s, _ := side.ScrollBox(); return s.Top }
	p.ScrollTo(0, 300)
	sb, _ := side.ScrollBox()
	if sb.Y != 300+20 {
		t.Fatalf("the scrollport is at %d in the page scrolled 300", sb.Y)
	}
	x, bottom := float64(sb.X+sb.W+7), float64(sb.Y+sb.H-5)
	p.MouseDown(x, bottom, 0, 1, Mods{})
	p.MouseUp(x, bottom, 0, Mods{})
	if top() != lineStep {
		t.Fatalf("the down arrow scrolled the box to %d", top())
	}
	p.WheelAt(50, 300+60, 0, 30, Mods{})
	if top() != lineStep+30 {
		t.Fatalf("the wheel scrolled the box to %d", top())
	}
	if _, y := p.ScrollPosition(); y != 300 {
		t.Fatalf("the wheel over the box scrolled the viewport to %v", y)
	}
	p.MouseMove(200, 300+100, Mods{})
	img := viewport(p)
	if p.list.Fixed.Len() != 1 {
		t.Fatal("scrolling the box laid the fixed one out with the page")
	}
	if !bytes.Equal(img.Pix, fresh(t, src, w, h, "side", 0, lineStep+30, 300).Pix) {
		t.Fatal("differs from the page laid out with the box scrolled")
	}
}

// TestFixedLayerOrigin checks that a box fixed in the viewport that the
// page paints apart is drawn in the tiles of its own layer, from its
// corner, as Chrome rasterizes it: the dither of its gradient is the same
// wherever it is.
func TestFixedLayerOrigin(t *testing.T) {
	const w, h = 300, 200
	box := func(x, y int) []byte {
		src := fmt.Sprintf(`<!doctype html><style>body{margin:0}#f{position:fixed;left:%dpx;top:%dpx;width:64px;height:64px;background:linear-gradient(90deg,#808080,#818181)}</style><div id=f></div><div style="height:2000px"></div>`, x, y)
		p := openScrolled(t, src, w, h)
		p.ScrollTo(0, 300)
		img := viewport(p)
		if p.list.FixedLayers.Len() != 1 {
			t.Fatalf("%d fixed layers", p.list.FixedLayers.Len())
		}
		var px []byte
		for r := y; r < y+64; r++ {
			px = append(px, img.Pix[img.PixOffset(x, r):img.PixOffset(x+64, r)]...)
		}
		return px
	}
	at0 := box(0, 0)
	for _, at := range [][2]int{{5, 0}, {0, 5}, {10, 13}, {3, 22}} {
		if !bytes.Equal(box(at[0], at[1]), at0) {
			t.Fatalf("the box at %v draws otherwise than at the corner", at)
		}
	}
}

// TestStickyLayer checks that boxes sticky in the viewport, painting over
// the rest, are drawn apart and placed where they stick as it scrolls,
// without laying the page out again, drawing as boxes fixed where they
// are do, as Chrome draws both in layers of their own: text grayscale
// antialiased but over an opaque fill, an opaque gradient's included, and
// gradients dithered from the corner of each box. Hit tests and bounds
// find them where they stick.
func TestStickyLayer(t *testing.T) {
	const w, h = 640, 400
	page := func(head, foot string, room int) string {
		return `<!doctype html><style>body{margin:0;font:16px sans-serif}
#s{` + head + `z-index:5;height:60px;width:300px;background:linear-gradient(90deg,#123,#9ab)}
#t{` + foot + `z-index:5;height:40px;width:300px}
</style><div style="height:13px"></div><div id=s>stuck gradient</div><div id=t>clear text here</div>` +
			fmt.Sprintf(`<div style="height:%dpx"></div>`, room) + `<div style="height:2000px">body</div>`
	}
	sticky := page("position:sticky;top:0;", "position:sticky;top:60px;", 0)
	p := openScrolled(t, sticky, w, h)
	if n := p.list.Stickies.Len(); n != 2 {
		t.Fatalf("%d sticky boxes drawn apart", n)
	}
	for _, k := range p.list.Stickies.Slice() {
		lcd := false
		for i := k.Lo; i < k.Hi; i++ {
			lcd = lcd || p.list.Cmds.At(int(i)).Kind == layout.CmdGlyphLCD
		}
		if want := k.H == 60; lcd != want {
			t.Fatalf("the %vpx high sticky box draws LCD text: %v", k.H, lcd)
		}
	}
	for _, y := range []int{0, 7, 200} {
		p.Stats = Stats{}
		p.ScrollTo(0, float64(y))
		got := viewport(p)
		if laidOut(p) {
			t.Fatalf("scrolled %d: laid out again", y)
		}
		top := max(13-y, 0)
		fixed := openScrolled(t, page(fmt.Sprintf("position:fixed;left:0;top:%dpx;", top), fmt.Sprintf("position:fixed;left:0;top:%dpx;", top+60), 100), w, h)
		fixed.ScrollTo(0, float64(y))
		if want := viewport(fixed); !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("scrolled %d: differs from the boxes fixed where they stick", y)
		}
		s := p.ElementByID("s")
		if _, by, _, _, _ := s.Bounds(); int(by)-y != top {
			t.Fatalf("scrolled %d: the sticky box is at %v in the viewport, want %d", y, int(by)-y, top)
		}
		if hit := p.ElementAt(150, float64(y+top+30)); hit != s {
			t.Fatalf("scrolled %d: the sticky box is not hit where it sticks", y)
		}
	}
	// A box painting over them is drawn on a plane over theirs, as Chrome
	// composites it, and over them where they stick.
	q := openScrolled(t, sticky+`<div style="position:relative;z-index:9;margin-top:-2090px;height:10px;background:#0a0"></div>`, w, h)
	if q.list.Stickies.Len() != 2 || q.list.Planes.Len() != 1 || !q.list.Planes.At(0).Content {
		t.Fatalf("%d sticky boxes drawn apart under a box painting over them, %d planes", q.list.Stickies.Len(), q.list.Planes.Len())
	}
	if c := viewport(q).RGBAAt(5, 28); c.R != 0 || c.G != 0xaa || c.B != 0 {
		t.Fatalf("the box over the sticky ones is not over them: %v", c)
	}
}

// TestCompositedLayer checks that a sticky box painted with the page, as
// a box over it keeps it there, is drawn in a layer of its own, where
// Chrome composites it, its pixels rounded there and again over the page.
func TestCompositedLayer(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;font:16px sans-serif}
#s{position:sticky;top:120px;margin-left:300px;width:250px;height:50px;background:linear-gradient(#c84,#48c);border-radius:12px}
#z{position:relative;z-index:9;left:10px;width:30px;height:10px;background:#0a0}
</style><div style="height:150px"></div><div id=s>sticky text</div><div style="height:3000px;background:#eef">body<div id=z></div></div>`
	p := openScrolled(t, src, 640, 400)
	p.ScrollTo(0, 100)
	img := viewport(p)
	if p.list.Stickies.Len() != 1 {
		t.Fatalf("%d sticky boxes drawn apart", p.list.Stickies.Len())
	}
	// Chrome's pixels.
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{
		{308, 120, 225, 200, 186}, {310, 120, 208, 152, 97}, {538, 120, 205, 142, 79}, {305, 121, 234, 228, 238},
		{303, 123, 217, 187, 166}, {301, 126, 23, 19, 15}, {300, 128, 210, 191, 184}, {549, 127, 232, 227, 239},
	} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestCompositedHidden checks that a sticky box drawn in a layer of its
// own is bounded by what it paints, not by the commands of a group in it
// that paints nothing (opacity: 0), whose clips are never found.
func TestCompositedHidden(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;font:16px sans-serif}
#s{position:sticky;top:120px;margin-left:300px;width:250px;height:50px;background:#c84}
#z{position:relative;z-index:9;left:10px;width:30px;height:10px;background:#0a0}
</style><div style="height:150px"></div><div id=s>sticky<div style="opacity:0;margin-left:-200px"><div style="overflow:hidden;width:40px;height:10px">menu item</div></div></div>
<div style="height:3000px;background:#eef">body<div id=z></div></div>`
	p := openScrolled(t, src, 640, 400)
	p.ScrollTo(0, 100)
	viewport(p)
	if p.list.FixedLayers.Len() != 1 {
		t.Fatalf("%d sticky boxes apart", p.list.FixedLayers.Len())
	}
	if f := p.list.FixedLayers.At(0); f.Rect[2]-f.Org[0] != 250 || f.Rect[3]-f.Org[1] != 50 {
		t.Errorf("sticky box layer %v from %v, want 250x50", f.Rect, f.Org)
	}
}

// TestLegacyBlits checks that solid colors are drawn as Skia's legacy
// blitters draw them, as Chrome does: a translucent color premultiplied
// and rounded before it is laid over what is under it, and through
// coverage, a border side of its own color meeting another at a corner.
func TestLegacyBlits(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;background:#eef}div{position:absolute;width:120px;height:60px}</style>
<div style="left:20px;top:20px;border:3px solid;border-color:#236 #a33 #236 #a33;border-radius:17px"></div>
<div style="left:200px;top:20px;border:3px solid;border-color:#236 #a33 #236 #a33"></div>
<div style="left:380px;top:20px;border:6px solid;border-color:#236 #a33 #3a3 #33a;border-radius:20px"></div>
<div style="left:20px;top:150px;border:3px solid rgba(34,51,102,.6);border-radius:17px"></div>
<div style="left:200px;top:150px;border:3px solid rgba(34,51,102,.6)"></div>
<div style="left:380px;top:150px;width:200px;height:100px;background:#c8c8c8"></div>
<div style="left:390px;top:155px;width:50px;height:40px;background:rgba(100,150,200,.39)"></div>
<div style="left:445px;top:155px;width:50px;height:40px;background:rgba(0,0,0,.5)"></div>
<div style="left:500px;top:155px;width:50px;height:40px;background:rgba(3,200,77,.7);border-radius:9px"></div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	// Chrome's pixels.
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{
		{32, 20, 160, 166, 197}, {35, 20, 56, 71, 118}, {29, 21, 186, 190, 216}, {200, 20, 102, 50, 76}, {202, 83, 102, 50, 76},
		{396, 20, 125, 135, 171}, {392, 21, 130, 139, 174}, {20, 167, 115, 126, 163}, {250, 150, 115, 126, 163},
		{400, 170, 161, 180, 200}, {460, 170, 100, 100, 100}, {520, 170, 62, 200, 114},
	} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestSavedLayers checks opacity layers against Chrome's pixels: where
// two of a layer's draws reach one of Chrome's tiles, grown by a pixel, it
// saves the layer and restores it as Skia's sprite blitter does, and
// where one does, it draws that one with the layer's opacity.
func TestSavedLayers(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;background:#f2f2f2}div{position:absolute}</style>
<div style="left:0;top:240px;width:20px;opacity:.5"><div style="width:20px;height:10px;background:#c00"></div><div style="top:16px;width:20px;height:10px;background:#c00"></div></div>
<div style="left:30px;top:240px;width:20px;opacity:.5"><div style="width:20px;height:10px;background:#c00"></div><div style="top:17px;width:20px;height:10px;background:#c00"></div></div>
<div style="left:60px;top:60px;width:70px;height:70px;background:orange;transform:rotate(45deg);opacity:.6"><div style="width:30px;height:30px;background:purple;transform:rotate(-45deg) translate(8px,8px)"></div></div>
<div style="left:200px;top:40px;width:120px;height:40px;opacity:.3;background:#36c;color:#fff;font:16px sans-serif">x</div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{{10, 245, 222, 120, 120}, {40, 245, 223, 121, 121}, {95, 95, 249, 195, 96}, {95, 80, 173, 96, 173}, {260, 45, 184, 200, 231}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestRotatedBlits checks a rotated box's edge against Chrome's pixels,
// where Skia's filler drew them with blitAntiH2.
func TestRotatedBlits(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;background:#f2f2f2}</style>
<div style="position:absolute;left:60px;top:60px;width:70px;height:70px;background:orange;transform:rotate(45deg)"></div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range [][2]int{{94, 46}, {74, 66}, {57, 106}} {
		if got := img.RGBAAt(c[0], c[1]); got.R != 253 || got.G != 174 || got.B != 30 {
			t.Errorf("(%d, %d) is %d,%d,%d, want 253,174,30", c[0], c[1], got.R, got.G, got.B)
		}
	}
}

// TestFoldedLayer checks the edge of a rotated box with opacity, the one
// draw in its layer, against Chrome's pixels: cc folds the opacity into
// the draw's color.
func TestFoldedLayer(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;height:400px;background:#cde}div{position:absolute}</style>
<div style="left:20px;top:20px;width:300px;height:150px;background:#36c;opacity:.6;transform:rotate(3deg)"></div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range [][2]int{{322, 42}, {318, 118}, {315, 175}} {
		if got := img.RGBAAt(c[0], c[1]); got.R != 116 || got.G != 152 || got.B != 218 {
			t.Errorf("(%d, %d) is %d,%d,%d, want 116,152,218", c[0], c[1], got.R, got.G, got.B)
		}
	}
}

// TestFoldedAlpha checks rotated boxes of a translucent color with
// opacity against Chrome's pixels: cc scales the color's alpha by the
// opacity, not by the byte it rounds to.
func TestFoldedAlpha(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;height:400px;background:#fff}div{position:absolute;top:20px;width:120px;height:60px;background:rgba(51,102,204,.5);transform:rotate(4deg)}</style>
<div style="left:165px;opacity:.3"></div><div style="left:320px;opacity:.77"></div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{{225, 50, 225, 232, 247}, {380, 50, 176, 196, 235}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestRotatedSides checks a rotated box with opacity and an inset border
// against Chrome's pixels: Blink fills each mitered side's polygon under
// the matrix, as it does the box's rectangles, into the layer.
func TestRotatedSides(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;height:400px;background:#cde}div{position:absolute}</style>
<div style="left:20px;top:20px;width:300px;height:150px;border:2px inset #ccc;opacity:.6;transform:rotate(3deg)"><div style="position:static;margin:40px 10px;height:20px;width:150px;background:#36c"></div></div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{{24, 12, 162, 171, 179}, {327, 29, 193, 201, 209}, {181, 62, 146, 176, 225}, {37, 74, 111, 149, 217}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestBackdropContent checks a box with a backdrop filter against Chrome's
// pixels: its border, background and text drawn in a layer of their own,
// the text grayscale antialiased, over what the filter draws.
func TestBackdropContent(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;height:400px;font:bold 20px sans-serif}div{position:absolute}</style>
<div style="left:0;top:0;width:640px;height:340px;background:repeating-linear-gradient(45deg,#c33 0 20px,#fff 20px 40px,#36c 40px 60px)"></div>
<div style="left:20px;top:20px;width:200px;height:120px;border:2px solid rgba(0,0,0,.3);backdrop-filter:blur(6px);border-radius:16px;background:rgba(255,255,255,.2)">Glass</div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{{42, 20, 151, 71, 71}, {100, 21, 71, 90, 141}, {29, 26, 11, 6, 8}, {64, 31, 216, 189, 189}, {75, 37, 160, 154, 154}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestSpreadShadow checks a shadow spread around a box without a blur
// against Chrome's pixels: its rectangle drawn clipped out of the box,
// the clip's coverage filled as one path and merged into the
// rectangle's as Skia's clip blitter merges it.
func TestSpreadShadow(t *testing.T) {
	src := `<!doctype html><style>body{margin:0;background:#eef}
div{position:absolute}
#c{left:400px;top:140px;width:90px;height:90px;border-radius:50%;box-shadow:0 0 0 2px #090}
#d{left:100px;top:140px;width:90px;height:90px;border-radius:50%;box-shadow:0 0 0 2px #090;background:#fd8}
#e{left:250px;top:140px;width:90px;height:60px;border-radius:20px;box-shadow:0 0 0 2px #090}
#f{left:100px;top:280px;width:91px;height:91px;border-radius:50%;box-shadow:0 0 0 5px rgba(0,153,0,.5)}
</style><div id=c></div><div id=d></div><div id=e></div><div id=f></div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{
		{428, 226, 180, 217, 193}, {426, 226, 0, 153, 0}, {398, 176, 178, 216, 191}, {400, 179, 157, 209, 168}, {438, 138, 133, 200, 143},
		{269, 138, 13, 158, 13}, {188, 311, 211, 227, 227}, {136, 275, 221, 231, 237}, {98, 176, 178, 216, 191},
	} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestLayerTiles checks the size of the tiles Chrome rasterizes layers in
// on the CPU.
func TestLayerTiles(t *testing.T) {
	for _, c := range []struct{ w, h, tw, th int }{
		{300, 60, 320, 64}, {640, 2113, 256, 256}, {1000, 100, 512, 128}, {100, 1000, 128, 512}, {511, 511, 512, 512}, {512, 300, 256, 256}, {1, 1, 64, 64},
	} {
		if got := scan.TileSize(c.w, c.h); got != [2]int{c.tw, c.th} {
			t.Errorf("%d×%d: tiles %v, want %d×%d", c.w, c.h, got, c.tw, c.th)
		}
	}
}

// TestLayerCorners checks that the rounded corners of boxes fixed in a
// scrolled viewport are filled in their layers' tiles, from their own
// corners, as Chrome fills them: a box across the page's tiles at x = 254
// and y = 254 draws as one clear of them, which draws as the same box at
// the page's corner on a page of its own.
func TestLayerCorners(t *testing.T) {
	const w, h = 640, 400
	box := func(x, y int) string {
		return fmt.Sprintf(`<div style="position:fixed;left:%dpx;top:%dpx;width:100px;height:60px;border-radius:30px 17px;background:#c33"></div>`, x, y)
	}
	src := `<!doctype html><style>body{margin:0}</style>` + box(30, 20) + box(230, 226) + `<div style="height:3000px;background:#eef"></div>`
	p := openScrolled(t, src, w, h)
	p.ScrollTo(0, 100)
	if p.list.FixedLayers.Len() != 2 {
		t.Fatalf("%d fixed layers", p.list.FixedLayers.Len())
	}
	img := viewport(p)
	at := func(img *image.RGBA, x, y int) []byte {
		var px []byte
		for r := range 60 {
			i := img.PixOffset(x, y+r)
			px = append(px, img.Pix[i:i+4*100]...)
		}
		return px
	}
	if !bytes.Equal(at(img, 30, 20), at(img, 230, 226)) {
		t.Error("a box across the page's tiles draws differently from one clear of them")
	}
	q := openScrolled(t, `<!doctype html><style>body{margin:0}</style>`+box(0, 0)+`<div style="height:3000px;background:#eef"></div>`, w, h)
	q.ScrollTo(0, 100)
	if !bytes.Equal(at(viewport(q), 0, 0), at(img, 30, 20)) {
		t.Error("a box draws differently from the same box at the page's corner")
	}
}

// TestShortPageTiles checks that a page no taller than a viewport under
// 512 pixels each way is filled in one tile the viewport's size, as Chrome
// rasterizes it, and a taller one in tiles of 256.
func TestShortPageTiles(t *testing.T) {
	box := func(x int) string {
		return fmt.Sprintf(`<div style="position:absolute;left:%dpx;top:20px;width:110px;height:75px;border-radius:37px;background:#2a6"></div>`, x)
	}
	src := `<!doctype html><style>body{margin:0}</style>` + box(20) + box(200)
	at := func(img *image.RGBA, x int) []byte {
		var px []byte
		for r := range 75 {
			i := img.PixOffset(x, 20+r)
			px = append(px, img.Pix[i:i+4*110]...)
		}
		return px
	}
	for _, c := range []struct {
		tall string
		tile [2]int
	}{{"", [2]int{448, 320}}, {`<div style="height:600px"></div>`, [2]int{256, 256}}} {
		p := openScrolled(t, src+c.tall, 400, 300)
		if p.list.Tile != c.tile {
			t.Fatalf("a page %d tall in tiles %v, want %v", p.list.Height, p.list.Tile, c.tile)
		}
		img := viewport(p)
		if same := bytes.Equal(at(img, 20), at(img, 200)); same != (c.tile[0] > 256) {
			t.Errorf("a page %d tall: a box across x = 255 draws as one clear of it: %v", p.list.Height, same)
		}
	}
}

// TestLayerRing checks that a rounded border Blink strokes along its
// middle is clipped at the corner of the layer it is drawn in, as Skia
// clips the stroke's outline, its curves cut where they reach past it:
// a box fixed in a scrolled viewport draws it as one at the page's
// corner does, which differs from one clear of the corner.
func TestLayerRing(t *testing.T) {
	const w, h = 640, 400
	ring := func(pos string, x, y int) string {
		return fmt.Sprintf(`<div style="position:%s;left:%dpx;top:%dpx;width:120px;height:60px;border:3px solid #236;border-radius:17px 23px"></div>`, pos, x, y)
	}
	at := func(img *image.RGBA, x, y int) []byte {
		var px []byte
		for r := range 66 {
			i := img.PixOffset(x, y+r)
			px = append(px, img.Pix[i:i+4*126]...)
		}
		return px
	}
	p := openScrolled(t, `<!doctype html><style>body{margin:0}</style>`+ring("fixed", 20, 226)+`<div style="height:3000px"></div>`, w, h)
	p.ScrollTo(0, 100)
	layer := at(viewport(p), 20, 226)
	q := openScrolled(t, `<!doctype html><style>body{margin:0}</style>`+ring("absolute", 0, 0)+ring("absolute", 20, 100), w, h)
	page := viewport(q)
	if !bytes.Equal(layer, at(page, 0, 0)) {
		t.Error("a ring in a layer draws differently from one at the page's corner")
	}
	if bytes.Equal(at(page, 0, 0), at(page, 20, 100)) {
		t.Error("a ring at the page's corner is not clipped there")
	}
}

// TestFaderPlanes checks that a scrolled page draws the boxes Chrome
// composites for their opacity on planes of their own, over the page
// painted without them, to the pixels the page laid out without layers
// paints them with, and that fading one draws it again with its new
// opacity without painting the page or its plane again.
func TestFaderPlanes(t *testing.T) {
	const w, h = 640, 240
	src, err := os.ReadFile("../testdata/render/composite.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(src) + `<div style="height:600px"></div>`
	p := openScrolled(t, page, w, h)
	if n := p.list.Planes.Len(); n < 5 {
		t.Fatalf("%d boxes drawn apart for their opacity", n)
	}
	same := func(at string, o string) {
		t.Helper()
		ref, err := Open([]byte(strings.Replace(page, "</style>", o+"</style>", 1)), Options{Width: w, Height: h, MinHeight: h, Scrolled: true})
		if err != nil {
			t.Fatal(err)
		}
		defer ref.Close()
		ref.full, ref.unlayered = true, 1<<20
		ref.flow.Drop()
		ref.changed()
		if err := ref.Render(); err != nil {
			t.Fatal(err)
		}
		_, y := p.ScrollPosition()
		ref.ScrollTo(0, y)
		if ref.list.Planes.Len() != 0 {
			t.Fatal("the page laid out without layers draws boxes apart")
		}
		img, want := viewport(p), viewport(ref)
		for i := range img.Pix {
			if img.Pix[i] != want.Pix[i] {
				t.Fatalf("%s: pixel (%d, %d) is %v, not %v", at, i/4%w, i/4/w, img.Pix[i&^3:i&^3+4], want.Pix[i&^3:i&^3+4])
			}
		}
	}
	for _, y := range []float64{0, 41, 120} {
		p.ScrollTo(0, y)
		same(fmt.Sprint("scrolled ", y), "")
	}
	p.ScrollTo(0, 0)
	viewport(p)
	painted := slices.Clone(p.painted)
	fades := slices.Clone(p.faders)
	for i := range fades {
		fades[i].pix = slices.Clone(fades[i].pix)
	}
	box, _ := p.Document().QuerySelector(".z.w.o77")
	box.SetAttr("style", "opacity:.4")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if !p.Stats.Moved {
		t.Fatal("fading a box laid the page out again")
	}
	same("faded", ".z.w.o77{opacity:.4}")
	if !slices.Equal(painted, p.painted) {
		t.Error("fading a box painted the page again")
	}
	for i := range fades {
		if !bytes.Equal(fades[i].pix, p.faders[i].pix) {
			t.Errorf("fading a box painted plane %d again", i)
		}
	}
}

// TestFaderPlanesResize checks that a scrolled page whose viewport widens
// or narrows, its boxes drawn apart for their opacity kept where they were,
// draws them as a page opened that wide does.
func TestFaderPlanesResize(t *testing.T) {
	const w, h = 640, 240
	src, err := os.ReadFile("../testdata/render/composite.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(src) + `<div style="height:600px"></div>`
	p := openScrolled(t, page, w, h)
	if p.list.Planes.Len() == 0 {
		t.Fatal("no box drawn apart for its opacity")
	}
	viewport(p)
	for _, nw := range []int{w + 10, w - 30, w} {
		p.SetViewport(nw, h)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		img, want := viewport(p), viewport(openScrolled(t, page, nw, h))
		if !bytes.Equal(img.Pix, want.Pix) {
			t.Errorf("the page resized to %d draws otherwise than one opened that wide", nw)
		}
	}
	// The scroll bar going and coming back as the page's height changes.
	tall := strings.Replace(page, `<div style="height:600px">`, `<div id=tall style="height:600px">`, 1)
	p = openScrolled(t, tall, w, h)
	viewport(p)
	for _, height := range []string{"0", "600px"} {
		p.ElementByID("tall").SetAttr("style", "height:"+height)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		cw, _ := p.ClientSize()
		img := viewport(p)
		want := viewport(openScrolled(t, strings.Replace(tall, "height:600px", "height:"+height, 1), w, h))
		if !bytes.Equal(img.Pix, want.Pix) {
			t.Errorf("with the spacer %s high (client width %d) the page draws otherwise than one opened so", height, cw)
		}
	}
}

// TestScrollbarWidth checks the room scrollbar-width gives the scroll bars
// of a box and of the viewport, whose the root's sets, not body's, and the
// pixels of a thin bar, as Chrome draws them.
func TestScrollbarWidth(t *testing.T) {
	const box = `<style>body{margin:0} .b{width:200px;height:100px;overflow-y:scroll;margin:10px;background:#9cf} .b div{height:300px}</style>`
	p := openScrolled(t, box+`<div class=b id=a><div></div></div><div class=b id=b style="scrollbar-width:thin"><div></div></div><div class=b id=c style="scrollbar-width:none"><div></div></div>`, 400, 400)
	for id, want := range map[string][2]int{"a": {185, 100}, "b": {190, 100}, "c": {200, 100}} {
		if sb, ok := p.ElementByID(id).ScrollBox(); !ok || sb.W != want[0] || sb.H != want[1] {
			t.Errorf("#%s's scrollport is %dx%d, want %dx%d", id, sb.W, sb.H, want[0], want[1])
		}
	}
	img := viewport(p)
	for _, c := range []struct {
		x, y int
		v    uint8
	}{{204, 124, 0x8b}, {203, 124, 0xfc}, {202, 126, 0x8b}, {202, 132, 0xf1}, {203, 132, 0xb4}, {204, 132, 0x95}, {203, 133, 0x8b}, {200, 130, 0xfc}, {209, 130, 0xfc}, {204, 215, 0x8b}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.v || got.G != c.v || got.B != c.v {
			t.Errorf("thin bar pixel (%d,%d) is %v, want %#x", c.x, c.y, got, c.v)
		}
	}
	for css, want := range map[string]int{"": 385, "html{scrollbar-width:thin}": 390, "html{scrollbar-width:none}": 400, "body{scrollbar-width:none}": 385} {
		p := openScrolled(t, `<style>body{margin:0;height:2000px} `+css+`</style>`, 400, 400)
		if cw, _ := p.ClientSize(); cw != want {
			t.Errorf("%q: viewport is %d wide, want %d", css, cw, want)
		}
	}
}

// TestPaintAhead checks that PaintAhead paints the bands about the
// viewport, nearest first, until none is left, again after the page
// changes there, and that the viewport scrolled to them shows what a page
// opened there shows.
func TestPaintAhead(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!doctype html><style>body{margin:0;font:16px sans-serif}p{height:90px;margin:0;background:linear-gradient(#fff,#cde)}` +
		`#f{position:fixed;top:0;right:0;width:40px;height:20px;background:#c00}#o{opacity:.5;will-change:opacity;height:300px;background:#08f}</style><div id=f></div>`)
	for i := range 60 {
		if i == 22 {
			b.WriteString(`<div id=o>faded</div>`)
		}
		fmt.Fprintf(&b, `<p id=p%d>line %d</p>`, i, i)
	}
	src := b.String()
	p := openScrolled(t, src, 300, 200)
	viewport(p)
	if p.list.Planes.Len() == 0 {
		t.Fatal("the faded box has no plane of its own")
	}
	paintAll := func() {
		t.Helper()
		n := 0
		for p.PaintAhead(3000, 8*time.Millisecond) {
			if n++; n > 1000 {
				t.Fatal("PaintAhead never ends")
			}
		}
		if n == 0 {
			t.Fatal("PaintAhead painted nothing")
		}
	}
	paintAll()
	for row := 2000; row < 2200; row += 32 {
		if b := row / 32; p.valid[b>>6]&(1<<(b&63)) == 0 {
			t.Fatalf("band at row %d not painted ahead", row)
		}
	}
	if b := 3600 / 32; p.valid[b>>6]&(1<<(b&63)) != 0 {
		t.Error("band 3400 rows below the viewport painted ahead")
	}
	p.ElementByID("p21").SetAttr("style", "color:#0a0;background:#ffe")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	viewport(p)
	paintAll()
	p.ScrollTo(0, 2000)
	got := viewport(p)
	q := openScrolled(t, src, 300, 200)
	q.ElementByID("p21").SetAttr("style", "color:#0a0;background:#ffe")
	if err := q.Render(); err != nil {
		t.Fatal(err)
	}
	q.ScrollTo(0, 2000)
	if want := viewport(q); !bytes.Equal(got.Pix, want.Pix) {
		t.Error("viewport painted ahead differs from one painted where it is scrolled to")
	}
}

// TestPaintAheadUp checks that PaintAhead paints first the band past the
// viewport the way it last scrolled, above it once it scrolled up, and
// counts the time it takes.
func TestPaintAheadUp(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!doctype html><style>body{margin:0}p{height:90px;margin:0;background:linear-gradient(#fff,#cde)}</style>`)
	for i := range 80 {
		fmt.Fprintf(&b, `<p>line %d</p>`, i)
	}
	p := openScrolled(t, b.String(), 300, 200)
	painted := func(row int) bool { b := row / 32; return p.valid[b>>6]&(1<<(b&63)) != 0 }
	for _, y := range []float64{6000, 2900} {
		p.ScrollTo(0, y)
		viewport(p)
	}
	if !p.PaintAhead(3000, 0) {
		t.Fatal("PaintAhead painted nothing")
	}
	if !painted(2870) || painted(3110) {
		t.Errorf("painted above the viewport %t, below it %t; want above only", painted(2870), painted(3110))
	}
	if p.Stats.Ahead <= 0 {
		t.Error("the time painting ahead took is not counted")
	}
	p.ScrollTo(0, 2950)
	viewport(p)
	p.PaintAhead(3000, 0)
	if !painted(3170) {
		t.Error("scrolled down, the band below the viewport is not painted first")
	}
}

// TestDiscardFar checks that a live page gives back the bands of its canvas
// far from the viewport as it scrolls down a long page, and that, scrolled
// back to them, it shows what a page opened there shows.
func TestDiscardFar(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!doctype html><style>body{margin:0;font:16px sans-serif}p{height:90px;margin:0;background:linear-gradient(#fff,#cde)}</style>`)
	for i := range 300 {
		fmt.Fprintf(&b, `<p>line %d</p>`, i)
	}
	src := b.String()
	p := openScrolled(t, src, 300, 200)
	viewport(p)
	for y := 0; y <= 20000; y += 150 {
		p.ScrollTo(0, float64(y))
		viewport(p)
	}
	set := func(bits []uint64, b int) bool { return bits[b>>6]&(1<<(b&63)) != 0 }
	for row := 0; row < 15000; row += paint.BandRows {
		if b := row / paint.BandRows; set(p.kept, b) || set(p.valid, b) {
			t.Fatalf("band at row %d, far above the viewport at 20000, kept", row)
		}
	}
	if b := 20000 / paint.BandRows; !set(p.kept, b) || !set(p.valid, b) {
		t.Fatal("band in the viewport not kept")
	}
	p.ScrollTo(0, 300)
	got := viewport(p)
	q := openScrolled(t, src, 300, 200)
	q.ScrollTo(0, 300)
	if want := viewport(q); !bytes.Equal(got.Pix, want.Pix) {
		t.Error("viewport scrolled back to discarded bands differs from one opened there")
	}
}

// TestStickyScroller checks that a sticky box that scrolls sticks by its
// own box, whatever it is scrolled to, and a sticky box in a scrolled box
// by its scrollport, at the places Chrome gives them: MDN's sidebar,
// scrolled to its current link, stays beside the article when the page is
// laid out again.
func TestStickyScroller(t *testing.T) {
	const src = `<!doctype html><style>body{margin:0}
.side{position:sticky;top:30px;height:120px;overflow:auto;scrollbar-width:none}
.box{height:100px;overflow:auto;margin-top:10px;scrollbar-width:none}
.head{position:sticky;top:0;height:20px}</style>
<div style="display:grid;grid-template-columns:100px 200px;margin-top:50px">
<aside class=side id=side><div style="height:600px"><a id=cur style="display:block;margin-top:300px;height:20px">current</a></div></aside>
<main style="height:600px"></main></div>
<div class=box id=box><div style="height:40px"></div><div class=head id=head>h</div><div style="height:600px"></div></div>
<div style="height:400px"></div>`
	p, err := Open([]byte(src), Options{Width: 320, Height: 200, MinHeight: 200, Scrolled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Laid out from scratch each time, the boxes already scrolled.
	p.full = true
	p.flow.Drop()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.ElementByID("side").ScrollBoxTo(0, 250)
	p.ElementByID("box").ScrollBoxTo(0, 80)
	y := func(id string) float64 {
		_, y, _, _, _ := p.ElementByID(id).Bounds()
		return y
	}
	// Where the page is scrolled to, as Chrome's getBoundingClientRect
	// has them, plus the scroll.
	for _, c := range []struct{ scroll, side, cur, head float64 }{{0, 50, 100, 660}, {100, 130, 180, 660}} {
		p.ScrollTo(0, c.scroll)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if got := [3]float64{y("side"), y("cur"), y("head")}; got != [3]float64{c.side, c.cur, c.head} {
			t.Errorf("scrolled to %v: side, current link and header at %v, want %v", c.scroll, got, [3]float64{c.side, c.cur, c.head})
		}
	}
}

// TestStickyPaddedScroller checks that boxes sticky in a scrolled box
// stick within its scrollport less its padding, where Chrome 143's
// getBoundingClientRect has them.
func TestStickyPaddedScroller(t *testing.T) {
	src := `<!doctype html><style>body{margin:0}
.page{position:absolute;left:8px;top:8px;width:400px;height:200px;overflow:auto;padding:12px 18px 7px 5px;border:1px solid #555;border-radius:8px}
.head{position:sticky;top:-12px;height:20px;background:#a00}
.foot{position:sticky;bottom:3px;height:10px;background:#0a0}
.side{position:sticky;left:2px;width:30px;height:10px;background:#00a}
.row{height:40px;margin:4px 0;width:600px}</style>
<div class=page id=p><div class=head id=head></div><div class=side id=side></div><div>` + strings.Repeat("<div class=row></div>", 12) + `</div><div class=foot id=foot></div></div>`
	p, err := Open([]byte(src), Options{Width: 600, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	at := func(id string) [2]float64 {
		x, y, _, _, _ := p.ElementByID(id).Bounds()
		return [2]float64{x, y}
	}
	for _, c := range []struct {
		left, top        int
		head, foot, side [2]float64
	}{
		{0, 0, [2]float64{14, 21}, [2]float64{14, 193}, [2]float64{16, 41}},
		{0, 100, [2]float64{14, 9}, [2]float64{14, 193}, [2]float64{16, -59}},
		{50, 300, [2]float64{-36, 9}, [2]float64{-36, 193}, [2]float64{16, -259}},
	} {
		p.ElementByID("p").ScrollBoxTo(float64(c.left), float64(c.top))
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if got := [3][2]float64{at("head"), at("foot"), at("side")}; got != [3][2]float64{c.head, c.foot, c.side} {
			t.Errorf("scrolled to %d, %d: head, foot and side at %v, want %v", c.left, c.top, got, [3][2]float64{c.head, c.foot, c.side})
		}
	}
}

// TestStickyInRoundedScroller checks that a box sticky in a scrolled box
// with rounded corners stays drawn when the page is laid out again: the
// mask of the corners that clips it stays over the scroller as it
// sticks, not moved with it.
func TestStickyInRoundedScroller(t *testing.T) {
	const style = `<!doctype html><style>body{margin:0}
.page{position:absolute;left:8px;top:8px;width:400px;height:200px;overflow:auto;padding:12px 18px;background:#222;border:1px solid #555;border-radius:8px}
.head{position:sticky;top:-12px;height:20px;background:#a00}
.row{height:40px;margin:4px 0;background:#335}</style>`
	// Rows rows, scrolled: its layout moved, not laid out again.
	open := func(rows int) *Page {
		src := style + `<div class=page id=p><div class=head></div><div id=rows>` + strings.Repeat("<div class=row></div>", rows) + `</div></div>`
		p, err := Open([]byte(src), Options{Width: 500, Height: 300})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		p.ElementByID("p").ScrollBoxTo(0, 100)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		return p
	}
	relaid, want := open(12), open(13)
	d, _ := relaid.CreateElement("div")
	d.SetAttr("class", "row")
	relaid.ElementByID("rows").AppendChild(d)
	if err := relaid.Render(); err != nil {
		t.Fatal(err)
	}
	if c := relaid.Image().RGBAAt(40, 15); c != (color.RGBA{0xaa, 0, 0, 0xff}) {
		t.Errorf("the stuck header laid out again is %v under the scroller's top", c)
	}
	if a, b := relaid.Image(), want.Image(); !bytes.Equal(a.Pix, b.Pix) {
		t.Error("the scroller laid out again draws unlike it scrolled")
	}
}
