package page

import (
	"bytes"
	"fmt"
	"image"
	"math/rand/v2"
	"testing"
	"time"
)

// TestMoving changes only the parameters of transforms between renders,
// as animations from scripts do, while an animation moves the gradients
// filling text, and checks that a live page moves the layers and
// gradients in its last layout to paint what laying out from scratch
// paints and hit tests the same, laying out again only when a change
// moves a box by whole pixels or otherwise needs it.
func TestMoving(t *testing.T) {
	opt := Options{Width: goldenWidth}
	p, err := Open([]byte(movingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(movingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	r := rand.New(rand.NewPCG(7, 7))
	moved := 0
	const steps = 60
	for step := range steps {
		pe, qe := moving(p), moving(q)
		var log []string
		for range 1 + r.IntN(3) {
			i := r.IntN(len(pe))
			base, _ := pe[i].Attr("data-base")
			var s string
			if pe[i].HasClass("a") {
				s = fmt.Sprintf("--ix:%.2fpx;--iy:%.1fpx", r.Float64()*20-10, r.Float64()*20-10)
			} else {
				s = fmt.Sprintf("transform:translate(%.2fpx,%.2fpx) rotate(%ddeg)", r.Float64()*6-3, r.Float64()*6-3, 1+r.IntN(8))
			}
			pe[i].SetAttr("style", base+s)
			qe[i].SetAttr("style", base+s)
			log = append(log, fmt.Sprintf("#%d %s", i, s))
		}
		at := time.Duration(step) * 37 * time.Millisecond
		p.SetTime(at)
		q.SetTime(at)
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
			t.Fatalf("step %d (%v, moved %v): %v differs from scratch %v first at (%d, %d)", step, log, p.Stats.Moved, got.Rect, want.Rect, o%w/4, o/w)
		}
		for range 8 {
			x, y := r.Float64()*float64(got.Rect.Dx()), r.Float64()*float64(got.Rect.Dy())
			if a, b := index(p, p.ElementAt(x, y)), index(q, q.ElementAt(x, y)); a != b {
				t.Fatalf("step %d: (%.1f, %.1f) hits element %d, from scratch %d", step, x, y, a, b)
			}
		}
	}
	if moved < steps*3/4 {
		t.Errorf("%d renders of %d moved layers", moved, steps)
	}
}

// moving are p's elements with classes a, r and t.
func moving(p *Page) []Node {
	var els []Node
	for _, e := range elements(p.Body()) {
		if e.HasClass("a") || e.HasClass("r") || e.HasClass("t") {
			els = append(els, e)
		}
	}
	return els
}

// TestFading changes only opacities between renders, by style and by an
// animation, and checks that a live page fades the layers in its last
// layout to paint what laying out from scratch paints.
func TestFading(t *testing.T) {
	opt := Options{Width: goldenWidth}
	p, err := Open([]byte(fadingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(fadingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	var pe, qe []Node
	for i, e := range elements(p.Body()) {
		if e.LocalName() == "div" && !e.HasClass("a") {
			pe, qe = append(pe, e), append(qe, elements(q.Body())[i])
		}
	}
	r := rand.New(rand.NewPCG(8, 8))
	faded := 0
	const steps = 40
	for step := range steps {
		i := r.IntN(len(pe))
		s := fmt.Sprintf("--o:%.3f", 0.05+r.Float64()*0.9)
		pe[i].SetAttr("style", s)
		qe[i].SetAttr("style", s)
		at := time.Duration(step) * 37 * time.Millisecond
		p.SetTime(at)
		q.SetTime(at)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if p.Stats.Moved {
			faded++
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
			t.Fatalf("step %d (#%d %s, faded %v): differs from scratch first at (%d, %d)", step, i, s, p.Stats.Moved, o%w/4, o/w)
		}
	}
	if faded < steps*3/4 {
		t.Errorf("%d renders of %d faded layers", faded, steps)
	}
}

// TestRepainting changes only corner radii and background colors between
// renders, of boxes plain, transformed, clipping their overflow to their
// corners and bordered, as scripts that round sections as they scroll do,
// and checks that a live page draws their backgrounds and clips again in
// its last layout to paint what laying out from scratch paints, laying
// out again only when a change needs it.
func TestRepainting(t *testing.T) {
	opt := Options{Width: goldenWidth}
	p, err := Open([]byte(repaintingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(repaintingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	var pe, qe []Node
	for i, e := range elements(p.Body()) {
		if e.HasClass("k") {
			pe, qe = append(pe, e), append(qe, elements(q.Body())[i])
		}
	}
	r := rand.New(rand.NewPCG(9, 9))
	repainted := 0
	const steps = 80
	for step := range steps {
		var log []string
		for range 1 + r.IntN(2) {
			i := r.IntN(len(pe))
			s := fmt.Sprintf("--r:%.1fpx;--b:#%02x%02x%02x;--y:%.2fpx", 0.5+r.Float64()*40, r.IntN(256), r.IntN(256), r.IntN(256), r.Float64()*4)
			if r.IntN(4) == 0 {
				s = fmt.Sprintf("--r:%dpx", 1+r.IntN(30))
			}
			pe[i].SetAttr("style", s)
			qe[i].SetAttr("style", s)
			log = append(log, fmt.Sprintf("#%d %s", i, s))
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if p.Stats.Moved {
			repainted++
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
			t.Fatalf("step %d (%v, moved %v): differs from scratch first at (%d, %d)", step, log, p.Stats.Moved, o%w/4, o/w)
		}
	}
	if repainted < steps/3 {
		t.Errorf("%d renders of %d drew again in the layout kept", repainted, steps)
	}
}

// repaintingPage has boxes whose radii and background colors come from
// their style attributes: plain, clipping overflowing content to their
// corners, transformed by fractions of a pixel, bordered, nested.
const repaintingPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} .k{margin:6px;padding:6px;height:50px;border-radius:var(--r,8px) var(--r,8px) 0 0;background:var(--b,#9cf)}
.o{overflow:hidden} .o i{display:block;width:120%;height:70px;background:#c63;margin:-10px} .x{transform:translateY(var(--y,.5px))}
.d{border:2px solid #333} .w{will-change:transform} .p{position:relative;z-index:1;display:block;background:#36c;height:30px;margin:-12px}
</style><div class=k>plain</div><div class="k o"><span class=p>positioned</span><i>clipped</i></div><section class="k o x"><i>moved</i> <span class=p>positioned</span></section>
<div class="k d">bordered</div><div class="k d o"><span class=p>positioned</span><i>bordered clipped</i></div><div class="k o x w"><div class="k">nested <b>bold</b></div></div><div class="k" style="--b:#3a3">last</div>`

// TestShifting changes transforms that move boxes by whole pixels to
// others that do, as carousels that slide by their slides' widths do, and
// checks that a live page moves the boxes' commands in its last layout to
// paint what laying out from scratch paints and hit tests the same.
func TestShifting(t *testing.T) {
	opt := Options{Width: goldenWidth}
	p, err := Open([]byte(shiftingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(shiftingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	var pe, qe []Node
	for i, e := range elements(p.Body()) {
		if e.HasClass("m") {
			pe, qe = append(pe, e), append(qe, elements(q.Body())[i])
		}
	}
	r := rand.New(rand.NewPCG(10, 10))
	shifted := 0
	const steps = 80
	for step := range steps {
		var log []string
		for range 1 + r.IntN(2) {
			i := r.IntN(len(pe))
			s := fmt.Sprintf("--x:%dpx;--y:%dpx", r.IntN(300)-150, r.IntN(40)-20)
			pe[i].SetAttr("style", s)
			qe[i].SetAttr("style", s)
			log = append(log, fmt.Sprintf("#%d %s", i, s))
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if p.Stats.Moved {
			shifted++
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
			t.Fatalf("step %d (%v, moved %v): %v differs from scratch %v first at (%d, %d)", step, log, p.Stats.Moved, got.Rect, want.Rect, o%w/4, o/w)
		}
		for range 8 {
			x, y := r.Float64()*float64(got.Rect.Dx()), r.Float64()*float64(got.Rect.Dy())
			if a, b := index(p, p.ElementAt(x, y)), index(q, q.ElementAt(x, y)); a != b {
				t.Fatalf("step %d: (%.1f, %.1f) hits element %d, from scratch %d", step, x, y, a, b)
			}
		}
	}
	if shifted < steps*3/4 {
		t.Errorf("%d renders of %d moved boxes in the layout kept", shifted, steps)
	}
}

// shiftingPage has boxes moved by whole pixels: a carousel's track in a
// box clipping it, a rounded shadowed box, text, nested moves, a flex
// item, a box with relatively positioned and absolute children and one
// that scrolls.
const shiftingPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} .m{transform:translate(var(--x,0px),var(--y,0px))}
.c{overflow:hidden;width:300px;border-radius:12px} .t{display:flex;width:900px} .t div{flex:0 0 300px;height:60px;background:linear-gradient(#fde,#36c)}
.s{width:120px;height:40px;margin:20px;background:#c63;border-radius:10px;box-shadow:2px 3px 6px #0008;border:2px solid #333}
.f{display:flex;gap:8px} .f>*{padding:4px;background:#9cf} .r{position:relative;top:3px;left:-2px} .a{position:absolute;right:0;top:0;background:#3a3}
.q{position:relative} .b{display:inline-block} .o{overflow:auto;height:50px;width:150px} .o p{height:120px;margin:0;background:linear-gradient(#fff,#999)}
</style><div class=c><div class="t m"><div>one</div><div>two</div><div>three</div></div></div>
<div class="s m">box <b>bold</b></div><p class=m>moving <i>text</i> <span class="m b">nested</span></p>
<div class=f><span class=m>item</span><span>still</span></div><div class="m q"><span class=r>rel</span><span class=a>abs</span></div>
<div class="o m"><p>scrolls</p></div>`

// TestRedecorating changes the corner radii and transforms of boxes with
// borders and outer, inset and spread shadows, as scripts that round and
// scale sections as they scroll do, reading their bounds between the
// changes, and checks that a live page draws their shadows and borders
// again in its last layout to paint and place what laying out from
// scratch does, laying out again only when a change needs it, and that
// reading bounds only places the boxes moved.
func TestRedecorating(t *testing.T) {
	opt := Options{Width: goldenWidth}
	p, err := Open([]byte(redecoratingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(redecoratingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	var pe, qe []Node
	for i, e := range elements(p.Body()) {
		if e.HasClass("k") {
			pe, qe = append(pe, e), append(qe, elements(q.Body())[i])
		}
	}
	r := rand.New(rand.NewPCG(11, 11))
	redrawn, placed, reads := 0, 0, 0
	const steps = 120
	for step := range steps {
		var log []string
		for range 1 + r.IntN(3) {
			i := r.IntN(len(pe))
			s := fmt.Sprintf("--r:%.2fpx;--s:%.4f;--y:%.2fpx", 0.5+r.Float64()*40, 0.9+r.Float64()*0.1, r.Float64()*6-3)
			if r.IntN(10) == 0 {
				s = fmt.Sprintf("--r:%dpx", r.IntN(3))
			}
			pe[i].SetAttr("style", s)
			qe[i].SetAttr("style", s)
			log = append(log, fmt.Sprintf("#%d %s", i, s))
			x0, y0, w0, h0, ok0 := pe[i].Bounds()
			x1, y1, w1, h1, ok1 := qe[i].Bounds()
			if reads++; p.Stats.Moved {
				placed++
			}
			if [4]float64{x0, y0, w0, h0} != [4]float64{x1, y1, w1, h1} || ok0 != ok1 {
				t.Fatalf("step %d (%v): bounds %v, from scratch %v", step, log, [4]float64{x0, y0, w0, h0}, [4]float64{x1, y1, w1, h1})
			}
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if p.Stats.Moved {
			redrawn++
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
			t.Fatalf("step %d (%v, moved %v): differs from scratch first at (%d, %d)", step, log, p.Stats.Moved, o%w/4, o/w)
		}
	}
	if redrawn < steps/2 || placed < reads*3/4 {
		t.Errorf("%d renders of %d drew again in the layout kept, %d of %d reads of bounds placed boxes in it", redrawn, steps, placed, reads)
	}
}

// TestRescrolling rounds, fades and recolors boxes in a box that scrolls
// them and scrolls it between the changes, and checks that a live page,
// which scrolls the box in its last layout, still draws the boxes as they
// changed, as laying out from scratch does.
func TestRescrolling(t *testing.T) {
	opt := Options{Width: goldenWidth, Height: 300, MinHeight: 300, Scrolled: true}
	p, err := Open([]byte(rescrollingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(rescrollingPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	var pe, qe []Node
	var ps, qs Node
	for i, e := range elements(p.Body()) {
		if e.HasClass("k") {
			pe, qe = append(pe, e), append(qe, elements(q.Body())[i])
		}
		if e.HasClass("s") {
			ps, qs = e, elements(q.Body())[i]
		}
	}
	got, want := image.NewRGBA(image.Rect(0, 0, goldenWidth, 300)), image.NewRGBA(image.Rect(0, 0, goldenWidth, 300))
	r := rand.New(rand.NewPCG(12, 12))
	for step := range 40 {
		i := r.IntN(len(pe))
		s := fmt.Sprintf("--r:%.2fpx;--o:%.3f;--b:#%02x%02x%02x", 1+r.Float64()*30, 0.1+r.Float64()*0.8, r.IntN(256), r.IntN(256), r.IntN(256))
		pe[i].SetAttr("style", s)
		qe[i].SetAttr("style", s)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if err := q.Render(); err != nil {
			t.Fatal(err)
		}
		y := r.Float64() * 600
		ps.ScrollBoxTo(0, y)
		qs.ScrollBoxTo(0, y)
		p.DrawViewport(got, image.Point{})
		q.DrawViewport(want, image.Point{})
		if !bytes.Equal(got.Pix, want.Pix) {
			o := 0
			for got.Pix[o] == want.Pix[o] {
				o++
			}
			t.Fatalf("step %d (#%d %s, scrolled to %.0f, moved %v): differs from scratch first at (%d, %d)", step, i, s, y, p.Stats.Moved, o%(4*goldenWidth)/4, o/(4*goldenWidth))
		}
	}
}

// rescrollingPage has a box that scrolls rounded, shadowed and faded
// boxes whose radii, opacity and color come from their style attributes.
const rescrollingPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} .s{height:260px;overflow:auto}
.k{margin:20px;height:120px;border-radius:var(--r,6px);background:var(--b,#9cf);box-shadow:0 4px 10px #0006;border:2px solid #333;opacity:var(--o,.9)}
</style><div class=s><div class=k>one</div><div class=k>two</div><div class=k>three</div><div class=k>four</div><div class=k>five</div></div>`

// redecoratingPage has boxes whose radii, scale and offset come from
// their style attributes: bordered, shadowed outside and inside, spread,
// in two colors, clipping their overflow, scaled and nested.
const redecoratingPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} .k{margin:14px;padding:8px;height:44px;border-radius:var(--r,8px);background:#e5f2fc}
.d{border:3px solid #0b214a} .h{box-shadow:0 6px 18px #0006} .i{box-shadow:inset 2px 3px 8px #036,1px 1px 0 4px #c63}
.c{border:2px solid;border-color:#c00 #0a0 #00c #888} .o{overflow:hidden} .o i{display:block;height:60px;margin:-12px;background:#9c6}
.x{transform:scale(var(--s,1))} .t{transform:translateY(var(--y,.5px))} .b{background:#1d63ed;color:#fff}
</style><section class="k d">bordered</section><section class="k h x">shadowed scaled</section><section class="k i">inset and spread</section>
<section class="k d h o x b"><i>clipped</i></section><section class="k c t">colored sides</section><div class="k h d t"><div class="k i x">nested</div></div>`

// TestStyleWithoutLayout reads computed styles between changes to the
// parameters of transforms and to colors, as scripts that animate a page
// do, and checks that a live page styles it for those that don't depend
// on layout without laying it out, and still paints, hit tests and
// answers what laying out from scratch does.
func TestStyleWithoutLayout(t *testing.T) {
	opt := Options{Width: goldenWidth}
	page := movingPage + `<style>.c{color:#a33}.d{color:#33a}@keyframes hue{from{color:#a33}to{color:#3a3}}.e{animation:hue .5s linear infinite}</style>
<div id=w><p class=c id=k>colored</p><p id=j>inherits</p></div>`
	p, err := Open([]byte(page), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(page), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	r := rand.New(rand.NewPCG(9, 9))
	styledOnly, unstyled := 0, 0
	const steps = 80
	for step := range steps {
		// Time moves first, as a frame's does before its callbacks run.
		at := time.Duration(step) * 37 * time.Millisecond
		p.SetTime(at)
		q.SetTime(at)
		pe, qe := moving(p), moving(q)
		var log []string
		for range 1 + r.IntN(3) {
			switch i := r.IntN(len(pe) + 4); {
			case i == len(pe):
				c := []string{"c", "d", "e"}[r.IntN(3)]
				p.ElementByID("k").SetAttr("class", c)
				q.ElementByID("k").SetAttr("class", c)
				log = append(log, "class "+c)
			case i == len(pe)+1:
				c := []string{"", "e"}[r.IntN(2)]
				p.ElementByID("w").SetAttr("class", c)
				q.ElementByID("w").SetAttr("class", c)
				log = append(log, "w class "+c)
			case i == len(pe)+2:
				s := []string{"", "color:#258", "--v:1"}[r.IntN(3)]
				p.ElementByID("w").SetAttr("style", s)
				q.ElementByID("w").SetAttr("style", s)
				log = append(log, "w style "+s)
			default:
				i = min(i, len(pe)-1)
				base, _ := pe[i].Attr("data-base")
				s := fmt.Sprintf("transform:translate(%.2fpx,%.2fpx) rotate(%ddeg)", r.Float64()*6-3, r.Float64()*6-3, 1+r.IntN(8))
				if pe[i].HasClass("a") {
					s = fmt.Sprintf("--ix:%.2fpx;--iy:%.1fpx", r.Float64()*20-10, r.Float64()*20-10)
				}
				pe[i].SetAttr("style", base+s)
				qe[i].SetAttr("style", base+s)
				log = append(log, fmt.Sprintf("#%d %s", i, s))
			}
			prop := []string{"color", "color", "opacity", "width"}[r.IntN(4)]
			id := []string{"k", "j"}[r.IntN(2)]
			log = append(log, "read "+id+" "+prop)
			kp, kq := p.ElementByID(id), q.ElementByID(id)
			if prop != "width" && p.dirty && p.styledFor(kp.ref()) {
				unstyled++
			}
			a, b := kp.ComputedStyle(prop), kq.ComputedStyle(prop)
			if a != b {
				t.Fatalf("step %d (%v): %s %q, from scratch %q", step, log, prop, a, b)
			}
			if p.Dirty() {
				styledOnly++
			}
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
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
			t.Fatalf("step %d (%v, moved %v): %v differs from scratch %v first at (%d, %d)", step, log, p.Stats.Moved, got.Rect, want.Rect, o%w/4, o/w)
		}
		for range 8 {
			x, y := r.Float64()*float64(got.Rect.Dx()), r.Float64()*float64(got.Rect.Dy())
			if a, b := index(p, p.ElementAt(x, y)), index(q, q.ElementAt(x, y)); a != b {
				t.Fatalf("step %d: (%.1f, %.1f) hits element %d, from scratch %d", step, x, y, a, b)
			}
		}
	}
	if styledOnly < steps/2 || unstyled < steps/8 {
		t.Errorf("styled without laying out %d times in %d steps, answered without styling %d times", styledOnly, steps, unstyled)
	}
}

func TestStyleOfUntouched(t *testing.T) {
	// A style read after only other elements' style attributes changed is
	// the one the document was last styled with, unless the time moved its
	// animations or an ancestor's, an ancestor's changed, or a selector
	// reads style attributes.
	const anim = `<style>@keyframes hue{from{color:#a33}to{color:#3a3}}.e{animation:hue 1s linear infinite}</style>`
	cases := []struct {
		name, page, touch, read, style string
		at                             time.Duration
		untouched                      bool
	}{
		{"elsewhere", `<p id=o>o</p><div id=w style="color:#258"><p id=k>k</p></div>`, "o", "k", "color:red", 0, true},
		{"ancestor", `<p id=o>o</p><div id=w style="color:#258"><p id=k>k</p></div>`, "w", "k", "color:#852", 0, false},
		{"self", `<p id=o>o</p><p id=k>k</p>`, "k", "k", "color:#852", 0, false},
		{"animated ancestor", anim + `<p id=o>o</p><div class=e><p id=k>k</p></div>`, "o", "k", "color:red", 300 * time.Millisecond, false},
		{"animated", anim + `<p id=o>o</p><p id=k class=e>k</p>`, "o", "k", "color:red", 300 * time.Millisecond, false},
		{"animated elsewhere", anim + `<p id=o class=e>o</p><p id=k>k</p>`, "o", "k", "color:red", 300 * time.Millisecond, true},
		{"selector", `<style>[style*=red]+p{color:#3a3}</style><p id=o>o</p><p id=k>k</p>`, "o", "k", "color:red", 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := Open([]byte(c.page), Options{Width: 300})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			q, err := Open([]byte(c.page), Options{Width: 300})
			if err != nil {
				t.Fatal(err)
			}
			defer q.Close()
			q.full = true
			p.Image()
			q.Image()
			p.SetTime(c.at)
			q.SetTime(c.at)
			p.ElementByID(c.touch).SetAttr("style", c.style)
			q.ElementByID(c.touch).SetAttr("style", c.style)
			k := p.ElementByID("k")
			if got := p.styledFor(k.ref()); got != c.untouched {
				t.Errorf("read as styled %v, want %v", got, c.untouched)
			}
			if a, b := k.ComputedStyle("color"), q.ElementByID("k").ComputedStyle("color"); a != b {
				t.Errorf("color %q, from scratch %q", a, b)
			}
		})
	}
}

// TestRedrawingSVG changes how the elements of inline SVGs are drawn, as
// scripts and animations that draw lines and fade shapes do: their dash
// offsets, colors, stroke widths, opacities, transforms, visibility and
// display, in SVGs placed across the page's tiles, at fractions of a
// pixel, faded, in a box that scrolls and in one moved by a transform,
// and checks that a live page, which draws the SVGs again in its last
// layout, paints what laying out from scratch does, reading bounds
// between the changes, and lays out again only for the elements another
// SVG or box references.
func TestRedrawingSVG(t *testing.T) {
	opt := Options{Width: goldenWidth, Height: 400, MinHeight: 400, Scrolled: true}
	p, err := Open([]byte(redrawingSVGPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(redrawingSVGPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	// Those referenced, which are changed less, come last.
	var pe, qe []Node
	refs := 0
	pa, qa := elements(p.Body()), elements(q.Body())
	for i, e := range pa {
		if e.HasClass("k") {
			pe, qe = append(pe, e), append(qe, qa[i])
			if e.HasClass("ref") {
				refs++
			}
		}
	}
	if len(pe) < 10 || refs == 0 || !pe[len(pe)-refs].HasClass("ref") {
		t.Fatalf("%d changing elements, %d referenced", len(pe), refs)
	}
	got, want := image.NewRGBA(image.Rect(0, 0, goldenWidth, 400)), image.NewRGBA(image.Rect(0, 0, goldenWidth, 400))
	r := rand.New(rand.NewPCG(13, 13))
	redrawn, laid := 0, 0
	const steps = 160
	for step := range steps {
		var log []string
		for range 1 + r.IntN(3) {
			i := r.IntN(len(pe) - refs)
			if r.IntN(12) == 0 {
				i = len(pe) - 1 - r.IntN(refs)
			}
			// Those that change what is drawn, not only how, are rare.
			var s string
			switch r.IntN(24) {
			case 0:
				s = fmt.Sprintf("fill:#%02x%02x%02x", r.IntN(256), r.IntN(256), r.IntN(256))
			case 1:
				s = fmt.Sprintf("opacity:%.3f", []float64{0, 1, r.Float64()}[r.IntN(3)])
			case 2:
				s = []string{"visibility:hidden", "display:none"}[r.IntN(2)]
			case 3, 4, 5, 6:
				s = fmt.Sprintf("stroke-dashoffset:%.3f", 0.05+r.Float64()*0.9)
			case 7, 8, 9:
				s = fmt.Sprintf("stroke:#%02x%02x%02x", r.IntN(256), r.IntN(256), r.IntN(256))
			case 10, 11, 12:
				s = fmt.Sprintf("stroke-width:%.2f", 0.5+r.Float64()*8)
			case 13, 14, 15:
				s = fmt.Sprintf("transform:translate(%.2fpx,%.2fpx) rotate(%.1fdeg)", r.Float64()*20-10, r.Float64()*20-10, r.Float64()*40-20)
			case 16, 17, 18:
				s = fmt.Sprintf("stroke-dasharray:%.2f %.2f;stroke-dashoffset:%.2f", 1+r.Float64()*20, 1+r.Float64()*10, r.Float64()*30)
			case 19, 20:
				// A dash cut to nothing, or one that covers it all.
				s = fmt.Sprintf("stroke-dashoffset:%d", r.IntN(2))
			case 21:
				s = []string{"opacity:0", "stroke-opacity:0", "fill-opacity:0;fill:#9cf"}[r.IntN(3)]
			default:
				s = fmt.Sprintf("stroke-opacity:%.3f", 0.05+r.Float64()*0.9)
			}
			if pe[i].HasClass("ref") {
				s = fmt.Sprintf("stop-color:#%02x%02x%02x;transform:translate(%.2fpx,%.2fpx)", r.IntN(256), r.IntN(256), r.IntN(256), r.Float64()*30, r.Float64()*20)
			}
			pe[i].SetAttr("style", s)
			qe[i].SetAttr("style", s)
			log = append(log, fmt.Sprintf("#%d %s", i, s))
			if r.IntN(3) == 0 {
				x0, y0, w0, h0, ok0 := pe[i].Bounds()
				x1, y1, w1, h1, ok1 := qe[i].Bounds()
				if [4]float64{x0, y0, w0, h0} != [4]float64{x1, y1, w1, h1} || ok0 != ok1 {
					t.Fatalf("step %d (%v): bounds %v, from scratch %v", step, log, [4]float64{x0, y0, w0, h0}, [4]float64{x1, y1, w1, h1})
				}
			}
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if p.Stats.Moved {
			redrawn++
		} else {
			laid++
		}
		if err := q.Render(); err != nil {
			t.Fatal(err)
		}
		y := float64(r.IntN(3) * 700)
		p.ScrollTo(0, y)
		q.ScrollTo(0, y)
		p.DrawViewport(got, image.Point{})
		q.DrawViewport(want, image.Point{})
		if !bytes.Equal(got.Pix, want.Pix) {
			o := 0
			for got.Pix[o] == want.Pix[o] {
				o++
			}
			t.Fatalf("step %d (%v, scrolled to %.0f, moved %v): differs from scratch first at (%d, %d)", step, log, y, p.Stats.Moved, o%(4*goldenWidth)/4, o/(4*goldenWidth))
		}
	}
	t.Logf("%d renders of %d drew again in the layout kept, %d laid out", redrawn, steps, laid)
	if redrawn < steps/2 {
		t.Errorf("%d renders of %d drew again in the layout kept, %d laid out", redrawn, steps, laid)
	}
}

// redrawingSVGPage has inline SVGs, tall enough to cross the page's tiles,
// at fractions of a pixel, faded, scrolled in a box and moved by a
// transform, whose paths, circles, groups, text, masks and gradients
// change, and one whose gradient, clip path and group another SVG, a box
// and a use reference.
const redrawingSVGPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} svg{display:block;margin:7.3px 11.6px} .f{opacity:.8} .s{height:240px;overflow:auto} .m{transform:translate(3.4px,.6px)}
.k{stroke:#0b214a;fill:none;stroke-width:3;stroke-dasharray:1;stroke-dashoffset:.4}
</style>
<svg width=600 height=300 viewBox="0 0 600 300"><g class=k style="fill:#9cf"><path class=k pathLength=1 d="M10 280C120 10 260 10 300 150S520 300 590 20"/><circle class=k cx=420 cy=90 r=60 /></g><text class=k x=40 y=60 style="stroke:none;fill:#333">reveal</text></svg>
<div style="height:120px"></div>
<div class=f><svg width=500 height=260><g class=k><rect class=k x=20 y=20 width=200 height=160 rx=18 pathLength=1 /><path class=k pathLength=1 d="M250 30L480 230"/></g></svg></div>
<div class=s><div style="height:60px"></div><svg width=400 height=300><polyline class=k pathLength=1 points="10,290 100,20 200,250 300,40 390,280"/><ellipse class=k cx=200 cy=150 rx=120 ry=40 /></svg><div style="height:300px"></div></div>
<div class=m><svg width=420 height=240><path class=k pathLength=1 d="M20 220Q210 -60 400 220"/><g class=k style="opacity:.6"><circle class=k cx=210 cy=140 r=50 style="fill:#c63"/></g></svg></div>
<svg width=480 height=260 viewBox="-20 -20 480 260" fill=none stroke=currentColor><defs><mask id=m0 maskUnits=userSpaceOnUse x=-20 y=-20 width=480 height=260><path class=k pathLength=1 style="stroke:#fff;stroke-width:12" d="M0 200C100 0 300 0 420 200"/></mask><linearGradient id=g0><stop offset=0 stop-color="#f60"/><stop class=k offset=1 stop-color="#06f"/></linearGradient></defs>
<g class=k mask="url(#m0)"><path class=k d="M0 200C100 0 300 0 420 200" style="stroke:url(#g0)"/></g></svg>
<svg width=420 height=200><defs><linearGradient id=gr><stop offset=0 stop-color="#f60"/><stop class="k ref" offset=1 stop-color="#06f"/></linearGradient><clipPath id=cp><circle class="k ref" cx=60 cy=40 r=36 /></clipPath></defs><g id=gg class="k ref"><rect x=10 y=10 width=180 height=120 style="fill:url(#gr)"/></g><use href="#gg" x=200 y=40 /></svg>
<svg width=200 height=100><rect x=4 y=4 width=190 height=90 style="fill:url(#gr)"/></svg><div style="clip-path:url(#cp);height:90px;background:#3a6"></div>
<div style="height:900px"></div>`

// TestLoweringShadows moves and turns boxes with blurred, spread and
// rounded shadows by fractions of a pixel, often back to where they were
// and within the pixels they covered, and checks that a live page, which
// keeps the shadows it lowered under a transform, draws them as laying
// out from scratch does.
func TestLoweringShadows(t *testing.T) {
	opt := Options{Width: goldenWidth}
	p, err := Open([]byte(loweringShadowsPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(loweringShadowsPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	var pe, qe []Node
	for i, e := range elements(p.Body()) {
		if e.HasClass("k") {
			pe, qe = append(pe, e), append(qe, elements(q.Body())[i])
		}
	}
	if len(pe) < 4 {
		t.Fatalf("%d boxes", len(pe))
	}
	r := rand.New(rand.NewPCG(14, 14))
	fr := []float64{0.1, 0.35, 0.6, 0.85, 1.2}
	moved := 0
	const steps = 80
	for step := range steps {
		i := r.IntN(len(pe))
		s := fmt.Sprintf("--x:%.2fpx;--y:%.2fpx;--a:%.2fdeg", fr[r.IntN(len(fr))], fr[r.IntN(len(fr))], []float64{0.5, 0.75, 2}[r.IntN(3)])
		pe[i].SetAttr("style", s)
		qe[i].SetAttr("style", s)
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
			t.Fatalf("step %d (#%d %s, moved %v): differs from scratch first at (%d, %d)", step, i, s, p.Stats.Moved, o%w/4, o/w)
		}
	}
	if moved < steps/2 {
		t.Errorf("%d renders of %d moved the boxes in the layout kept", moved, steps)
	}
}

// loweringShadowsPage has boxes with outer shadows, blurred, spread and
// rounded, turned and moved by fractions of a pixel.
const loweringShadowsPage = `<!doctype html><style>
body{font:16px sans-serif;margin:8px} .k{transform:translate(var(--x,.3px),var(--y,.6px)) rotate(var(--a,1deg));width:140px;height:50px;margin:28px;background:#9cf;border-radius:12px}
.a{box-shadow:0 4px 10px #0006} .b{box-shadow:3px 2px 0 4px #c63} .c{box-shadow:0 0 18px 2px #036a;border-radius:4px 20px} .d{box-shadow:-2px 6px 3px #0b214a}
</style><div class="k a">one</div><div class="k b">two</div><div class="k c">three</div><div class="k d">four</div>`

const hiddenPage = `<!DOCTYPE html><style>
body{margin:4px;font:12px sans-serif} .h{display:none} .box{width:80px;height:10px;background:#36c;margin:2px}
.on .box{background:#c63} [at-end] b{color:red} rect{fill:url(#gr)}
</style><body><div class=box id=v0></div>
<div class=h id=h0><span id=t0>tip</span><b>bold</b></div>
<div class=h id=h1><svg width=0 height=0><linearGradient id=gr><stop id=st offset=0 stop-color=red /><stop offset=1 stop-color=blue /></linearGradient></svg></div>
<svg width=60 height=20><rect width=60 height=20 /></svg>
<select><option id=o0 style=display:none>one</option><option>two</option></select>
<p id=v1>after</p>`

// TestHiddenChanges changes the subtrees of elements styled display: none
// between renders, and the elements and attributes that show them, and
// checks that a live page keeping its layout where they draw nothing
// paints what laying out from scratch paints, laying out again where they
// do, as for an option a select shows.
func TestHiddenChanges(t *testing.T) {
	opt := Options{Width: goldenWidth}
	p, err := Open([]byte(hiddenPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(hiddenPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	r := rand.New(rand.NewPCG(5, 9))
	kept := 0
	const steps = 200
	for step := range steps {
		var log []string
		for range 1 + r.IntN(3) {
			k := r.IntN(11)
			log = append(log, fmt.Sprint(k))
			for _, x := range []*Page{p, q} {
				switch h0 := x.ElementByID("h0"); k {
				case 0, 1:
					s, err := x.CreateElement("span")
					if err != nil {
						t.Fatal(err)
					}
					s.SetText(fmt.Sprint("s", step))
					h0.AppendChild(s)
				case 2:
					if c := h0.LastChild(); c.node() {
						h0.RemoveChild(c)
					}
				case 3:
					x.ElementByID("t0").SetText(fmt.Sprint("tip", step))
				case 4:
					h0.ToggleAttr("at-end")
				case 5:
					h0.SetClass("h", step%4 != 0)
				case 6:
					x.ElementByID("st").SetAttr("stop-color", []string{"red", "green", "yellow"}[step%3])
				case 7:
					x.ElementByID("o0").SetText(fmt.Sprint("o", step))
				case 8:
					s, err := x.CreateElement("script")
					if err != nil {
						t.Fatal(err)
					}
					s.SetAttr("type", "text/x-none")
					x.Head().AppendChild(s)
				case 9:
					x.Body().SetClass("on", step%2 == 0)
				case 10:
					if step%2 == 0 {
						h0.SetInnerHTML(`<i>in</i><svg><rect width=5 height=5 /></svg>`)
					} else {
						h0.SetInnerHTML(`<i>out</i>`)
					}
				}
			}
		}
		if step%3 == 0 {
			_, _, py, _, _ := p.ElementByID("v1").Offset()
			_, _, qy, _, _ := q.ElementByID("v1").Offset()
			if py != qy {
				t.Fatalf("step %d (%v): forced layout puts #v1 at %v, from scratch %v", step, log, py, qy)
			}
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if p.Stats.Moved {
			kept++
		}
		if err := q.Render(); err != nil {
			t.Fatal(err)
		}
		if got, want := p.Image(), q.Image(); got.Rect != want.Rect || !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("step %d (%v, kept %v): paints otherwise than from scratch", step, log, p.Stats.Moved)
		}
	}
	if kept < steps/5 {
		t.Errorf("%d renders of %d kept the layout", kept, steps)
	}
	t.Logf("%d of %d renders kept the layout", kept, steps)
}

// TestShiftsAfterRemoval checks the layout shifts of a list rendered
// before boxes in it were taken out of the document, as a screenshot's
// mask is, skip them: they have no style left to read.
func TestShiftsAfterRemoval(t *testing.T) {
	p := openScrolled(t, `<!doctype html><body style="margin:0"><div id=a style="height:50px;transform:scale(1)">a</div><div id=b style="height:50px;opacity:.5">b</div>`, 300, 200)
	p.LayoutShifts(0)
	p.ElementByID("a").Remove()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.ElementByID("b").Remove()
	if got := p.LayoutShifts(16); len(got) != 0 {
		t.Errorf("shifts %v, want none", got)
	}
	for _, b := range p.shift.boxes {
		if p.doc.Aux(b.node) == 0 {
			t.Errorf("the shifts read box %d, which has no style", b.node)
		}
	}
}
