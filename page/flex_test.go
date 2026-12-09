package page

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestFlexGeometry renders small flex layouts in solid colors and checks the
// color at points whose owner the algorithm decides.
func TestFlexGeometry(t *testing.T) {
	const (
		R = 0xff0000 // red
		G = 0x008000 // green
		B = 0x0000ff // blue
		W = 0xffffff // the page
		Y = 0xffff00 // the container
	)
	type probe struct {
		x, y int
		rgb  uint32
	}
	cases := []struct {
		name, html string
		probes     []probe
	}{
		{"grow", `<div class=f style="width:300px"><i style="flex:1" class=r></i><i style="flex:2" class=g></i></div>`,
			[]probe{{0, 5, R}, {99, 5, R}, {100, 5, G}, {299, 5, G}, {300, 5, W}}},
		{"shrink weighted by basis", `<div class=f style="width:300px"><i style="width:200px;min-width:0" class=r></i><i style="width:200px;flex-shrink:3;min-width:0" class=g></i></div>`,
			[]probe{{174, 5, R}, {175, 5, G}, {299, 5, G}}},
		{"calc basis", `<div class=f style="width:300px"><i style="flex:0 0 calc(50% - 20px)" class=r></i><i style="flex:0 0 calc(50% - 20px)" class=g></i></div>`,
			[]probe{{129, 5, R}, {130, 5, G}, {259, 5, G}, {260, 5, Y}}},
		{"min basis by a custom property", `<div class=f style="width:300px;--w:min(200px, 100% - 200px)"><i style="flex:0 0 var(--w)" class=r></i><i style="flex-basis:var(--w);flex-shrink:0" class=g></i></div>`,
			[]probe{{99, 5, R}, {100, 5, G}, {199, 5, G}, {200, 5, Y}}},
		{"inherited calc basis", `<div class=f style="width:300px;flex-basis:calc(50% - 50px)"><i style="flex-basis:inherit;flex-shrink:0" class=r></i></div>`,
			[]probe{{99, 5, R}, {100, 5, Y}}},
		{"max-width freezes", `<div class=f style="width:300px"><i style="flex:1;max-width:50px" class=r></i><i style="flex:1" class=g></i></div>`,
			[]probe{{49, 5, R}, {50, 5, G}, {299, 5, G}}},
		{"min-width auto keeps content", `<div class=f style="width:10px"><i class=r><i style="display:block;width:60px;height:10px"></i></i></div>`,
			[]probe{{59, 5, R}, {60, 5, W}}},
		{"justify center", `<div class=f style="width:100px;justify-content:center"><i class=r style="width:20px"></i><i class=g style="width:20px"></i><i class=b style="width:20px"></i></div>`,
			[]probe{{19, 5, Y}, {20, 5, R}, {40, 5, G}, {60, 5, B}, {80, 5, Y}}},
		{"space-between", `<div class=f style="width:100px;justify-content:space-between"><i class=r style="width:20px"></i><i class=g style="width:20px"></i><i class=b style="width:20px"></i></div>`,
			[]probe{{19, 5, R}, {20, 5, Y}, {40, 5, G}, {59, 5, G}, {80, 5, B}, {99, 5, B}}},
		{"row-reverse", `<div class=f style="width:100px;flex-direction:row-reverse"><i class=r style="width:20px"></i><i class=g style="width:20px"></i></div>`,
			[]probe{{99, 5, R}, {80, 5, R}, {79, 5, G}, {60, 5, G}, {59, 5, Y}}},
		{"order", `<div class=f style="width:100px"><i class=r style="width:20px;order:2"></i><i class=g style="width:20px;order:-1"></i><i class=b style="width:20px"></i></div>`,
			[]probe{{5, 5, G}, {25, 5, B}, {45, 5, R}}},
		{"stretch and align-self", `<div class=f style="width:100px;height:40px"><i class=r style="width:20px"></i><i class=g style="width:20px;align-self:center;height:10px"></i></div>`,
			[]probe{{5, 0, R}, {5, 39, R}, {25, 14, Y}, {25, 15, G}, {25, 24, G}, {25, 25, Y}}},
		{"auto margins", `<div class=f style="width:100px;height:40px"><i class=r style="width:20px;height:10px;margin:auto"></i></div>`,
			[]probe{{39, 20, Y}, {40, 15, R}, {59, 24, R}, {50, 14, Y}, {60, 20, Y}}},
		{"column flex", `<div class=f style="width:50px;height:100px;flex-direction:column"><i class=r style="flex:1"></i><i class=g style="flex:3"></i></div>`,
			[]probe{{5, 24, R}, {5, 25, G}, {49, 99, G}, {5, 100, W}}},
		{"column min-height grows", `<div class=f style="width:50px;height:auto;min-height:60px;flex-direction:column"><i class=r style="height:10px"></i><i class=g style="flex:1"></i></div>`,
			[]probe{{5, 9, R}, {5, 10, G}, {5, 59, G}, {5, 60, W}}},
		{"wrap and align-content", `<div class=f style="width:100px;height:100px;flex-wrap:wrap;align-content:flex-end;gap:10px"><i class=r style="width:60px;height:20px"></i><i class=g style="width:60px;height:20px"></i></div>`,
			[]probe{{5, 49, Y}, {5, 50, R}, {5, 69, R}, {5, 70, Y}, {5, 80, G}, {5, 99, G}}},
		{"wrap-reverse", `<div class=f style="width:100px;height:100px;flex-wrap:wrap-reverse;align-items:flex-start"><i class=r style="width:60px;height:20px"></i><i class=g style="width:60px;height:20px"></i></div>`,
			[]probe{{5, 99, R}, {5, 80, R}, {5, 79, Y}, {5, 49, G}, {5, 30, G}, {5, 29, Y}}},
		{"shrink-to-fit container", `<div class=f style="float:left;column-gap:5px"><i class=r style="width:20px"></i><i class=g style="width:30px"></i></div><i class=b style="width:10px;height:10px;float:left"></i>`,
			[]probe{{19, 5, R}, {20, 5, Y}, {25, 5, G}, {54, 5, G}, {55, 5, B}}},
		{"z-index on a static item", `<div class=f style="width:100px"><i class=r style="width:30px;z-index:1;margin-right:-10px"></i><i class=g style="width:30px"></i></div>`,
			[]probe{{25, 5, R}, {30, 5, G}}},
		{"order changes paint order", `<div class=f style="width:100px"><i class=r style="width:30px;order:1;margin-left:-10px"></i><i class=g style="width:30px"></i></div>`,
			[]probe{{25, 5, R}, {15, 5, G}}},
		{"absolute child static position", `<div class=f style="position:relative;width:100px;height:40px;justify-content:center;align-items:flex-end"><i class=r style="position:absolute;width:20px;height:10px"></i></div>`,
			[]probe{{39, 35, Y}, {40, 30, R}, {59, 39, R}, {50, 29, Y}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := `<!DOCTYPE html><style>body{margin:0} .f{display:flex;background:#ff0;height:10px} i{display:block}
.r{background:red} .g{background:green} .b{background:blue}</style>` + c.html + `<p style="clear:both;height:200px"></p>`
			p, err := Load([]byte(src), Options{Width: 400})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			img := p.Image()
			for _, pr := range c.probes {
				o := img.PixOffset(pr.x, pr.y)
				got := uint32(img.Pix[o])<<16 | uint32(img.Pix[o+1])<<8 | uint32(img.Pix[o+2])
				if got != pr.rgb {
					t.Errorf("(%d, %d) = %06x, want %06x", pr.x, pr.y, got, pr.rgb)
				}
			}
		})
	}
}

// TestFlexNestingIsLinear keeps nested flex containers from laying their
// items out a number of times exponential in the depth.
func TestFlexNestingIsLinear(t *testing.T) {
	const depth = 40
	var b strings.Builder
	for i := range depth {
		switch i % 3 {
		case 0:
			fmt.Fprintf(&b, `<div style="display:flex;padding:1px"><span>%d</span>`, i)
		case 1:
			fmt.Fprintf(&b, `<div style="display:flex;flex-direction:column;flex:1"><span>%d</span>`, i)
		default:
			fmt.Fprintf(&b, `<div style="height:%d%%">%d words of text`, 90+i%10, i)
		}
	}
	b.WriteString(strings.Repeat("</div>", depth))
	start := time.Now()
	p, err := Load([]byte(b.String()), Options{Width: 800})
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("%d nested flex containers took %v", depth, d)
	}
}

// TestFlexWhiteRuns checks that a run of a flex or grid container's child
// text that is all white space makes no anonymous item even where
// white-space keeps it, as Chrome lays it out: YouTube's view count, laid
// out with white-space: pre, has only its markup's indentation around its
// items, which made it five lines tall.
func TestFlexWhiteRuns(t *testing.T) {
	const src = `<!doctype html><body style="margin:0;font:16px/20px sans-serif">
<div style="display:flex"><div id=a style="display:flex;white-space:pre">
    <i style="display:none"></i>
    <b id=b style="display:flex">Ham</b>
  </div><div id=c>burg</div></div>
<div id=d style="display:flex;white-space:pre-wrap;width:200px">  <span>fo</span>  ns  <span>tiv</span>
</div>
<div id=g style="display:grid;white-space:pre;grid-auto-flow:column;justify-content:start">
  <span>A</span>
  <span>V</span>
</div>`
	p, err := Open([]byte(src), Options{Width: 400, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	box := func(id string) [4]float64 {
		x, y, w, h, _ := p.ElementByID(id).LayoutBounds()
		return [4]float64{x, y, w, h}
	}
	a, b, c, d, g := box("a"), box("b"), box("c"), box("d"), box("g")
	if a[3] != 20 || b[0] != a[0] || b[2] != a[2] || c[0] != a[0]+a[2] {
		t.Errorf("white-space: pre flex item %v around %v, before %v; Chrome's 20 px tall, as wide as the item inside", a, b, c)
	}
	if d[1] != 20 || d[3] != 20 {
		t.Errorf("pre-wrap flex container %v, Chrome's one line at 20", d)
	}
	if g[1] != 40 || g[3] != 20 {
		t.Errorf("white-space: pre grid %v, Chrome's one row at 40", g)
	}
}
