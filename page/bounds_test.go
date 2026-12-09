package page

import "testing"

// TestBoundsLeavesOutGenerated checks that an element's bounds are its
// border box without the boxes generated for it, and that an element of
// display: contents has none, as Chrome's getBoundingClientRect gives
// them: docker.com's globe badges hang an absolutely positioned ::after dot
// below themselves, and its hero's lead column is display: contents.
func TestBoundsLeavesOutGenerated(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>body{margin:0;font:13px/18.2px sans-serif}
#a{position:absolute;left:10px;top:10px;display:inline-flex;padding:8px 12px;align-items:center}
#a::after{content:'';position:absolute;left:50%;top:calc(100% + 8px);width:10px;height:10px;background:red}
#b::before{content:'x';display:block;height:30px}
</style><div id=a><span>Frankfurt</span></div><div id=b style="position:absolute;top:100px;width:50px;height:20px"></div>
<div id=c style="display:contents"><p>x</p></div>`),
		Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's.
	for _, c := range []struct {
		id         string
		x, y, w, h float64
	}{
		{"a", 10, 10, 76.015625, 34.203125},
		{"b", 0, 100, 50, 20},
	} {
		x, y, w, h, ok := p.ElementByID(c.id).Bounds()
		if !ok || x != c.x || y != c.y || w != c.w || h != c.h {
			t.Errorf("#%s: %v %v %v %v %v, want %v %v %v %v", c.id, x, y, w, h, ok, c.x, c.y, c.w, c.h)
		}
	}
	if x, y, w, h, ok := p.ElementByID("c").Bounds(); ok {
		t.Errorf("#c: %v %v %v %v, want none", x, y, w, h)
	}
}

// TestButtonCentersContent checks that a button not laid out as a flex or
// grid container centers its content down its content box when it fits,
// and leaves it at the top when not, as Chrome does: google.com's AI Mode
// button is 36px high around a 20px row.
func TestButtonCentersContent(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>body{margin:0;font:14px/20px sans-serif} button{margin:0;border:0;padding:0 8px;vertical-align:top} .c{height:20px;width:30px;background:red}</style>
<div style="height:60px"><button id=b1 style="display:block;height:36px"><div id=c1 class=c style="display:flex"></div></button></div>
<div style="height:60px"><button id=b3 style="display:flex;height:50px"><div id=c3 class=c></div></button></div>
<div style="height:60px"><button id=b4 style="display:block;min-height:50px"><div id=c4 class=c></div></button></div>
<div style="height:80px"><button id=b5 style="display:block;height:36px"><div id=c5 class=c style="height:60px"></div></button></div>
<div style="height:60px"><button id=b6 style="display:block;height:40px;padding:4px 8px 0"><div id=c6 class=c></div><div id=c6b class=c></div></button></div>
<div style="height:60px"><button id=b7 style="display:grid;height:50px"><div id=c7 class=c></div></button></div>
<div style="height:60px"><button id=b8 style="display:block;height:50px;overflow:hidden"><div id=c8 class=c></div></button></div>
<div style="height:60px"><button id=b9 style="display:block;height:50px"><div id=c9 class=c style="margin-top:6px"></div></button></div>
<div style="height:60px"><button id=ba style="height:50px;line-height:20px"><div id=ca class=c style="display:inline-block;vertical-align:top"></div></button></div>`),
		Options{Width: 400, Height: 700})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's, from the button's top.
	for _, c := range []struct {
		id string
		y  float64
	}{
		{"c1", 8}, {"c3", 0}, {"c4", 15}, {"c5", 0}, {"c6", 4}, {"c6b", 24}, {"c7", 0}, {"c8", 15}, {"c9", 18}, {"ca", 15},
	} {
		_, y, _, _, _ := p.ElementByID(c.id).Bounds()
		_, by, _, _, _ := p.ElementByID("b" + c.id[1:2]).Bounds()
		if y-by != c.y {
			t.Errorf("#%s: %v down its button, want %v", c.id, y-by, c.y)
		}
	}
}

// TestOverflowingLineAlignsStart checks that a line too long for its box
// is aligned to its start whatever text-align says, overflowing at the
// end, as Chrome aligns it: reCAPTCHA centers the 3×3 image each tile of
// its challenge clips, shifted by a percentage left of its wrapper, which
// would lose its last column centered.
func TestOverflowingLineAlignsStart(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>body{margin:0} div{position:absolute;left:100px;width:50px;height:20px} i{display:inline-block;width:150px;height:10px;vertical-align:top}</style>
<div style="top:0;text-align:center"><i id=a></i></div>
<div style="top:30px;text-align:right"><i id=b></i></div>
<div style="top:60px;text-align:center;direction:rtl"><i id=c></i></div>
<div style="top:90px;text-align:center"><img id=d style="width:150px;height:10px;position:relative;left:-100%"></div>
<div style="top:120px;text-align:center"><i id=e style="width:20px"></i></div>`),
		Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's.
	for id, want := range map[string]float64{"a": 100, "b": 100, "c": 0, "d": 50, "e": 115} {
		if x, _, _, _, ok := p.ElementByID(id).Bounds(); !ok || x != want {
			t.Errorf("#%s at x %v %v, want %v", id, x, ok, want)
		}
	}
}

// TestTablePercentHeight checks that a table's percentage height resolves
// against a definite containing block height, through an inline-block's
// own, and is auto against an indefinite one, as Chrome has it: the
// label beside reCAPTCHA's checkbox is a middle-aligned cell of a table
// 100% the height of the 74px box it is in.
func TestTablePercentHeight(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>body{margin:0;font:14px/17px sans-serif} .o{display:inline-block;height:74px;vertical-align:top} .ib{display:inline-block;height:100%} .t{display:table;height:100%} .c{display:table-cell;vertical-align:middle}</style>
<div class=o><div class=ib><div class=t id=a><span class=c>x</span></div></div></div>
<div class=o><div class=t id=b><span class=c>x</span></div></div>
<div class=o><div style="display:inline-block"><div class=t id=c><span class=c>x</span></div></div></div>`),
		Options{Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's.
	for id, want := range map[string]float64{"a": 74, "b": 74, "c": 17} {
		if _, _, _, h, ok := p.ElementByID(id).Bounds(); !ok || h != want {
			t.Errorf("#%s %v high %v, want %v", id, h, ok, want)
		}
	}
}
