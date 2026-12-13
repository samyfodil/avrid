package page

import (
	"image/color"
	"testing"
)

// TestCompositedLastRoundedClip checks a composited box whose last box
// drawn is in a layer of its own clipped to a rounded rectangle, as the
// labels of docker.com's stats are: the layers nest, so that box is drawn
// in its cell and nothing else of the row is drawn over.
func TestCompositedLastRoundedClip(t *testing.T) {
	src := []byte(`<body style="margin:0"><section style="will-change:opacity;background:#00f;padding:20px">
<div style="display:flex;gap:20px">
<div style="overflow:hidden;border-radius:8px;background:#0f0;width:100px;height:60px"><div style="position:relative;z-index:1;margin-top:30px;height:10px;background:#f00"></div></div>
<div style="overflow:hidden;border-radius:8px;background:#0f0;width:100px;height:60px"><div style="position:relative;z-index:1;margin-top:30px;height:10px;background:#f00"></div></div>
</div></section>`)
	p, err := Load(src, Options{Width: 300, Height: 120})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{
		{50, 55, color.RGBA{255, 0, 0, 255}},
		{170, 55, color.RGBA{255, 0, 0, 255}},
		{130, 55, color.RGBA{0, 0, 255, 255}},
		{270, 55, color.RGBA{0, 0, 255, 255}},
		{50, 30, color.RGBA{0, 255, 0, 255}},
	} {
		if got := img.RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("(%d,%d) is %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// TestRoundedClipTreeOrder checks absolute boxes in a box whose overflow
// is clipped to a rounded rectangle but which is not their stacking
// context, as the duration badges over YouTube's thumbnails are: they
// paint in tree order whether or not they transform, with z-index above
// them, as in Chrome's pixels.
func TestRoundedClipTreeOrder(t *testing.T) {
	src := []byte(`<!doctype html><style>
body{margin:0;background:#fff}
.r{height:80px}
.c{position:relative;width:200px;height:60px;overflow:hidden;border-radius:12px;margin-left:10px;top:10px}
.a{position:absolute}
.t{top:50%;transform:translateY(-50%)}
</style>
<div class=r><div class=c><div class="a t" style="left:0;width:200px;height:60px;background:#28a0dc"></div><div class=a style="right:4px;bottom:4px;width:50px;height:20px;border-radius:4px;background:rgba(0,0,0,.6)"></div></div></div>
<div class=r><div class=c><div class="a t" style="left:0;width:120px;height:50px;background:#c00"></div><div class=a style="left:40px;top:10px;width:100px;height:40px;background:#0a0"></div><div class="a t" style="left:80px;width:100px;height:30px;background:#00c"></div></div></div>
<div class=r><div class=c><div class="a t" style="left:0;width:200px;height:60px;background:#fc0"></div><div class=a style="left:20px;top:20px;width:60px;height:30px;background:#909"></div><div class=a style="left:60px;top:10px;width:60px;height:30px;background:#099;z-index:1"></div><div class="a t" style="left:100px;width:60px;height:40px;background:#555"></div></div></div>
<div class=r><div class=c style="border:3px solid #333"><div class=a style="left:0;top:0;width:200px;height:60px;background:#9cf"></div><div class="a t" style="left:30px;width:140px;height:40px;background:#f96;opacity:.8"></div><div class=a style="left:10px;bottom:6px;width:180px;height:12px;background:#333"></div></div></div>`)
	p, err := Load(src, Options{Width: 300, MinHeight: 320})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{
		{180, 56, color.RGBA{16, 64, 88, 255}},
		{20, 120, color.RGBA{204, 0, 0, 255}},
		{70, 120, color.RGBA{0, 170, 0, 255}},
		{120, 120, color.RGBA{0, 0, 204, 255}},
		{40, 215, color.RGBA{153, 0, 153, 255}},
		{80, 200, color.RGBA{0, 153, 153, 255}},
		{120, 200, color.RGBA{0, 153, 153, 255}},
		{150, 215, color.RGBA{85, 85, 85, 255}},
		{100, 267, color.RGBA{235, 163, 133, 255}},
		{100, 300, color.RGBA{51, 51, 51, 255}},
	} {
		if got := img.RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("(%d,%d) is %v, Chrome's %v", c.x, c.y, got, c.want)
		}
	}
}

// TestNestedAbsoluteTreeOrder checks positioned boxes inside an absolute
// box that is not their stacking context, laid out after what follows it
// as its containing block waits: they paint, and are hit, in tree order,
// under the boxes placed after it, as Chrome paints them.
func TestNestedAbsoluteTreeOrder(t *testing.T) {
	const label = `<span id=label style="position:absolute;left:100px;top:100px;width:40px;height:20px;background:#00f"></span>`
	const box = `width:200px;height:200px;background:#f00`
	for name, body := range map[string]string{
		"abs clipped": `<div style="position:absolute;left:0;top:0"><div id=box style="position:absolute;left:0;top:0;` + box + `;overflow:hidden"></div></div>` + label,
		"abs":         `<div style="position:absolute;left:0;top:0"><div id=box style="position:absolute;left:0;top:0;` + box + `"></div></div>` + label,
		"z-index 0":   `<div style="position:absolute;left:0;top:0;z-index:0"><div id=box style="position:absolute;left:0;top:0;` + box + `;overflow:hidden"></div></div>` + label,
		"relative":    `<div style="position:absolute;left:0;top:0;width:300px"><div id=box style="position:relative;` + box + `"></div></div>` + label,
		"z-index 1":   `<div style="position:absolute;left:0;top:0"><div id=box style="position:absolute;z-index:1;left:0;top:0;` + box + `"></div></div><span id=label style="position:absolute;z-index:1;left:100px;top:100px;width:40px;height:20px;background:#00f"></span>`,
		"mid-flow":    `<div style="position:relative;height:250px"><div style="position:absolute;left:0;top:0"><div id=box style="position:absolute;left:0;top:0;` + box + `"></div></div><span id=label style="position:relative;left:100px;top:100px;display:inline-block;width:40px;height:20px;background:#00f"></span></div>`,
		"fixed":       `<div style="position:absolute;left:0;top:0"><div id=box style="position:fixed;left:0;top:0;` + box + `"></div></div>` + label,
		"two deep":    `<div style="position:absolute;left:0;top:0"><div style="position:absolute;left:0;top:0"><div id=box style="position:absolute;left:0;top:0;` + box + `"></div></div><div id=green style="position:absolute;left:50px;top:50px;width:100px;height:100px;background:#0f0"></div></div>` + label,
	} {
		p, err := Open([]byte(`<!doctype html><body style="margin:0">`+body), Options{Width: 400, Height: 300})
		if err != nil {
			t.Fatal(err)
		}
		mid := "box"
		if name == "two deep" {
			mid = "green"
		}
		img := p.Image()
		colors := map[string]color.RGBA{"box": {255, 0, 0, 255}, "label": {0, 0, 255, 255}, "green": {0, 255, 0, 255}}
		for _, c := range []struct {
			x, y int
			id   string
		}{{120, 110, "label"}, {60, 60, mid}, {20, 20, "box"}} {
			if n := p.ElementAt(float64(c.x), float64(c.y)); n.ID() != c.id {
				t.Errorf("%s: (%d,%d) hits #%s, Chrome #%s", name, c.x, c.y, n.ID(), c.id)
			}
			if got := img.RGBAAt(c.x, c.y); got != colors[c.id] {
				t.Errorf("%s: (%d,%d) is %v, Chrome #%s's %v", name, c.x, c.y, got, c.id, colors[c.id])
			}
		}
		p.Close()
	}
}
