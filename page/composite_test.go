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
