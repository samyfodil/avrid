package page

import (
	"bytes"
	"strings"
	"testing"
)

// TestHoverRecolorsAtomicBoxes moves the mouse onto flex and grid items,
// inline blocks, floats and positioned boxes whose background color or
// corner radii a hover rule changes, and requires that the page is drawn
// again without laying it out, in the pixels of a page laid out whole with
// the box in that state.
func TestHoverRecolorsAtomicBoxes(t *testing.T) {
	const css = `<!DOCTYPE html><style>body{margin:0;font:10px sans-serif} .x{width:30px;height:20px;margin:2px;background:#ddd}
.f{display:flex} .g{display:grid;grid-template-columns:40px 40px} .i{display:inline-block} .l{float:left} .a{position:absolute;left:200px;top:100px}
.s{box-shadow:2px 2px 3px #000;border:2px solid #08c;border-radius:4px}
.x:hover,.x.h{background:#333} .r:hover,.r.h{border-radius:9px}</style>`
	for _, c := range []struct{ name, body string }{
		{"flex", `<div class=f><div class=x id=t></div><div class=x></div></div>`},
		{"grid", `<div class=g><div class=x></div><div class=x id=t></div></div>`},
		{"inline block", `<p>a <span class="x i" id=t></span> b</p>`},
		{"float", `<div class="x l" id=t></div><div class="x l"></div>`},
		{"positioned", `<div class="x a" id=t></div>`},
		{"rounded flex", `<div class=f><div class="x s" id=t></div></div>`},
		{"radius flex", `<div class=f><div class="x s r" id=t style="background:#ddd"></div></div>`},
	} {
		src := css + c.body
		p, err := Open([]byte(src), Options{Width: 400, Height: 200})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		r := p.ElementByID("t").Rects()[0]
		x, y := r[0]+r[2]/2, r[1]+r[3]/2
		laid := p.Stats.Laid
		for k, pt := range [][2]float64{{x, y}, {399, 199}, {x, y}} {
			p.MouseMove(pt[0], pt[1], Mods{})
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
			want := src
			if k != 1 {
				want = strings.Replace(src, `id=t`, `id=t data-h`, 1)
				want = strings.Replace(want, `.x.h{`, `.x[data-h]{`, 1)
				want = strings.Replace(want, `.r.h{`, `.r[data-h]{`, 1)
			}
			q, err := Load([]byte(want), Options{Width: 400, Height: 200})
			if err != nil {
				t.Fatal(err)
			}
			if a, b := p.Image(), q.Image(); !bytes.Equal(a.Pix, b.Pix) {
				n, at := unlikePixels(a, b)
				t.Errorf("%s, move %d: %d pixels unlike a page laid out whole, first at %v", c.name, k, n, at)
			}
			q.Close()
		}
		if p.Stats.Laid != laid {
			t.Errorf("%s: %d layouts for hover moves, want none", c.name, p.Stats.Laid-laid)
		}
		p.Close()
	}
}
