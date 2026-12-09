package page

import (
	"fmt"
	"testing"
)

// TestContentVisibility checks that content-visibility: hidden skips a
// box's contents, which are neither painted nor hit, the box sized by
// contain-intrinsic-size as if it had none and an inline-block standing on
// its bottom edge, and that auto lays out and paints the contents of the
// boxes near the viewport, clipped to their padding box and containing
// their absolute descendants, and skips those of the others, as Chrome
// lays them out and paints them.
func TestContentVisibility(t *testing.T) {
	p, err := Load([]byte(`<!DOCTYPE html><style>body{margin:8px;font:16px/20px sans-serif} .b{border:3px solid #c00;padding:4px;margin:6px 0;background:#eef}</style>
<div id=a class=b style="content-visibility:hidden"><p id=ap style="height:50px;margin:0;background:#0a0">inner</p></div>
<div id=b class=b style="content-visibility:hidden;contain-intrinsic-size:120px 40px;width:max-content"><p style="background:#00f;color:#fff">x</p></div>
<div id=c class=b style="contain-intrinsic-size:20px 25px;display:inline-block;content-visibility:hidden">abc</div> text after
<div id=d class=b style="content-visibility:auto;height:30px"><div id=dp style="background:#f80;height:60px;width:50%"></div></div>
<div id=e class=b style="content-visibility:auto"><span id=ep style="position:absolute;left:300px;top:0;width:40px;height:10px;background:#a0a"></span>shown</div>
<div style="height:1500px"></div>
<div id=f class=b style="content-visibility:auto;contain-intrinsic-size:auto 77px"><p style="height:20px;margin:0;background:#0a0"></p></div>`),
		Options{Width: 785, Height: 513})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's.
	want := "a:8,8,769,14 b:8,28,134,54 c:8,94,34,39 d:8,150,769,44 e:8,200,769,34 f:8,1746,769,91 ap:15,15,755,50 dp:15,157,377.5,60 ep:311,203,40,10"
	got := ""
	for i, id := range []string{"a", "b", "c", "d", "e", "f", "ap", "dp", "ep"} {
		x, y, w, h, _ := p.ElementByID(id).Bounds()
		if i > 0 {
			got += " "
		}
		got += fmt.Sprintf("%s:%v,%v,%v,%v", id, x, y, w, h)
	}
	if got != want {
		t.Errorf("bounds:\n%s\nwant\n%s", got, want)
	}
	img := p.Image()
	for _, c := range []struct {
		x, y int
		rgb  uint32
	}{
		{30, 17, 0xeeeeff}, {30, 170, 0xff8800}, {30, 189, 0xff8800}, {30, 196, 0xffffff},
		{320, 205, 0xaa00aa}, {30, 1760, 0xeeeeff}, {9, 100, 0xcc0000},
	} {
		o := img.PixOffset(c.x, c.y)
		if v := uint32(img.Pix[o])<<16 | uint32(img.Pix[o+1])<<8 | uint32(img.Pix[o+2]); v != c.rgb {
			t.Errorf("(%d, %d): %06x, want %06x", c.x, c.y, v, c.rgb)
		}
	}
	if n := p.ElementAt(30, 17); n != p.ElementByID("a") {
		t.Errorf("(30, 17) hits <%s id=%s>, want #a", n.LocalName(), n.ID())
	}
}

// TestContentVisibilityNested checks that boxes with content-visibility:
// auto inside one another all show their contents near the viewport, as
// Chrome comes to frame by frame.
func TestContentVisibilityNested(t *testing.T) {
	p, err := Load([]byte(`<!DOCTYPE html><style>body{margin:8px;font:16px/20px sans-serif} div{content-visibility:auto;border:2px solid #c00;padding:4px}</style>
<div id=a>one<div>two<div>three<div>four<div>five<div>six<div>seven<p style="margin:0">x</p></div></div></div></div></div></div></div>`),
		Options{Width: 640, Height: 513})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's.
	if _, _, _, h, _ := p.ElementByID("a").Bounds(); h != 244 {
		t.Errorf("height %v, want 244", h)
	}
}

// TestContentVisibilityReplaced checks that content-visibility skips what
// images show and sizes them without their natural size, as Chrome does.
func TestContentVisibilityReplaced(t *testing.T) {
	const img = `src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='40' height='30'%3E%3Crect width='40' height='30' fill='blue'/%3E%3C/svg%3E"`
	p, err := Load([]byte(`<!DOCTYPE html><style>body{margin:8px;font:16px/20px sans-serif} img,svg{border:2px solid #c00;background:#eef}</style>
<p>a <img id=a style="content-visibility:hidden" `+img+`> b
<img id=b style="content-visibility:hidden;contain-intrinsic-size:25px 15px" `+img+`> c
<img id=c style="content-visibility:auto" `+img+`> d</p>
<p><svg id=d width=40 height=30 style="content-visibility:hidden"><rect width=40 height=30 fill=green /></svg> e <svg id=e style="content-visibility:hidden"><rect width=40 height=30 fill=green /></svg> f</p>`),
		Options{Width: 640, Height: 513, Resources: func(string, Kind) ([]byte, error) { return nil, errNoResources }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's, x rounded to the whole pixels atomic inlines are placed at.
	want := "a:21,46,4,4 b:43,31,29,19 c:89,16,44,34 d:8,71,44,34 e:70,101,4,4"
	got := ""
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		x, y, w, h, _ := p.ElementByID(id).Bounds()
		if i > 0 {
			got += " "
		}
		got += fmt.Sprintf("%s:%v,%v,%v,%v", id, x, y, w, h)
	}
	if got != want {
		t.Errorf("bounds:\n%s\nwant\n%s", got, want)
	}
	pix := p.Image()
	for _, c := range []struct {
		x, y int
		rgb  uint32
	}{{100, 40, 0x0000ff}, {10, 85, 0xeeeeff}} {
		o := pix.PixOffset(c.x, c.y)
		if v := uint32(pix.Pix[o])<<16 | uint32(pix.Pix[o+1])<<8 | uint32(pix.Pix[o+2]); v != c.rgb {
			t.Errorf("(%d, %d): %06x, want %06x", c.x, c.y, v, c.rgb)
		}
	}
}

// TestContentVisibilityCell checks that a table cell whose contents
// content-visibility skips is sized as if it had none, neither its
// contents nor contain-intrinsic-size widening its column or heightening
// its row, which a row's content-visibility and a cell's contain: size
// leave alone, as Chrome lays them out.
func TestContentVisibilityCell(t *testing.T) {
	p, err := Open([]byte(`<!DOCTYPE html><style>body{margin:8px;font:16px/20px sans-serif} td{background:#eef;vertical-align:baseline}</style>
<table id=t><tr><td style="content-visibility:hidden" id=a>hidden td long text</td><td id=b style="font-size:30px">x</td></tr>
<tr><td style="contain:size" id=c>size td</td><td>y</td></tr>
<tr><td style="content-visibility:hidden;contain-intrinsic-size:100px 50px;height:30px" id=d>cis td</td><td id=e>z</td></tr></table>
<table style="width:300px"><tr style="content-visibility:hidden"><td>row hidden</td></tr><tr><td id=f style="content-visibility:auto">auto cell</td></tr></table>`),
		Options{Width: 785, Height: 513})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.Image()
	// Chrome's.
	want := "t:8,8,71.25,84 a:10,10,48.25,22 b:60.25,10,17,22 c:10,34,48.25,22 d:10,58,48.25,32 e:60.25,58,17,32 f:10,118,296,22"
	got := ""
	for i, id := range []string{"t", "a", "b", "c", "d", "e", "f"} {
		x, y, w, h, _ := p.ElementByID(id).Bounds()
		if i > 0 {
			got += " "
		}
		got += fmt.Sprintf("%s:%v,%v,%v,%v", id, x, y, w, h)
	}
	if got != want {
		t.Errorf("bounds:\n%s\nwant\n%s", got, want)
	}
}
