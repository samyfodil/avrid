package page

import (
	"fmt"
	"math"
	"testing"
)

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

// TestTableMinMaxWidth checks that a table's min-width and max-width bound
// the width its width property or its content gives, but not below what
// its columns need, in the automatic and fixed table layouts and in the
// width a float or inline block shrinks to around it, with Chrome 143's
// widths of each table and its first cell: a 100%-wide table with a
// min-width scrolls sideways in a narrower box.
func TestTableMinMaxWidth(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>body{margin:8px} td{padding:1px} .b{border:1px solid} .s{width:300px;overflow:auto;border:1px solid} .w{width:600px}</style>
<div id=c1 class=s><table id=t1 style="width:100%;min-width:500px"><tr><td>Mechanical keyboard<td>Mechanical keyboard</table></div>
<div id=c2 class=s><table id=t2 style="width:100%;min-width:500px;table-layout:fixed"><tr><td>Mechanical keyboard<td>Mechanical keyboard</table></div>
<div id=c3 class=s><table id=t3 style="min-width:500px;table-layout:fixed"><tr><td>Mechanical keyboard<td>Mechanical keyboard</table></div>
<div class=w><table id=t4 style="width:100%;max-width:200px"><tr><td>a<td>b</table></div>
<div class=w><table id=t5 style="max-width:50px"><tr><td>Mechanical keyboard<td>b</table></div>
<div class=w><table id=t6 style="min-width:50%"><tr><td>a<td>b</table></div>
<div class=w><table id=t7 class=b style="min-width:300px;padding:5px;border-width:4px"><tr><td>a<td>b</table></div>
<div class=w><table id=t8 class=b style="min-width:300px;padding:5px;border-width:4px;box-sizing:content-box"><tr><td>a<td>b</table></div>
<div class=w><table id=t9 style="width:100px;min-width:200px;max-width:150px"><tr><td>a<td>b</table></div>
<div class=w><table id=t10 style="max-width:300px;table-layout:fixed;width:500px"><tr><td>a<td>b</table></div>
<div class=w><table id=t11 style="width:300px;max-width:30%"><tr><td>a<td>b</table></div>
<div class=w><span style="float:left" id=f12><table id=t12 style="min-width:250px"><tr><td>a<td>b</table></span></div><div style="clear:both"></div>
<div class=w><span style="display:inline-block" id=f13><table id=t13 style="max-width:40px"><tr><td>Mechanical keyboard<td>b</table></span></div>
<div class=w><table id=t14 style="min-width:300px"><caption>cap</caption><tr><td style="width:50px">a<td>b</table></div>
<div class=w><table id=t16 style="min-width:300px;border-spacing:10px"><tr><td style="width:50px">a<td>b</table></div>`),
		Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's: the table's width and its first cell's, to the hundredth.
	for id, want := range map[string][2]float64{
		"t1": {500, 247}, "t2": {500, 247}, "t3": {500, 247}, "t4": {200, 92.47}, "t5": {92.625, 76.63},
		"t6": {300, 140.14}, "t7": {300, 131.56}, "t8": {318, 140.14}, "t9": {200, 92.47}, "t10": {300, 147},
		"t11": {180, 82.94}, "t12": {250, 116.31}, "t13": {92.625, 76.63}, "t14": {300, 52}, "t16": {300, 52},
	} {
		tb := p.ElementByID(id)
		_, _, w, _, ok := tb.Bounds()
		td, err := tb.QuerySelector("td")
		if err != nil {
			t.Fatal(err)
		}
		_, _, cw, _, cok := td.Bounds()
		if !ok || !cok || w != want[0] || math.Abs(cw-want[1]) > 0.005 {
			t.Errorf("#%s %v wide, its first cell %v, want %v", id, w, cw, want)
		}
	}
	for id, want := range map[string]float64{"c1": 500, "c2": 500, "c3": 500} {
		if w, _ := p.ElementByID(id).ScrollSize(); w != want {
			t.Errorf("#%s scrolls %v wide, want %v", id, w, want)
		}
	}
	for id, want := range map[string]float64{"f12": 250, "f13": 92.625} {
		if _, _, w, _, ok := p.ElementByID(id).Bounds(); !ok || w != want {
			t.Errorf("#%s %v wide, want %v", id, w, want)
		}
	}
}

// TestControlMinHeightFlex checks that the min-height and max-height of an
// input, select or textarea hold when it is a flex or grid item sized from
// its content, as in a block, with the heights Chrome 143 gives the
// control and its container: before, the control stayed small or its
// container did.
func TestControlMinHeightFlex(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style>body{margin:0} input,select,textarea,button{min-height:44px;box-sizing:border-box;border:1px solid;margin:0} .mx{max-height:10px;min-height:0}</style>
<input id=i0>
<div id=d1 style="display:flex;flex-direction:column"><input id=i1></div>
<div id=d2 style="display:flex"><input id=i2></div>
<div id=d3 style="display:flex;align-items:start"><input id=i3></div>
<div id=d4 style="display:grid"><input id=i4></div>
<div id=d5 style="display:flex;flex-direction:column"><select id=i5><option>a</select></div>
<div id=d6 style="display:flex"><select id=i6><option>a</select></div>
<div id=d7 style="display:flex"><textarea id=i7 rows=1></textarea></div>
<div id=d8 style="display:flex"><input id=i8 style="height:44px"></div>
<div id=d9 style="display:flex;flex-direction:column"><button id=i9>b</button></div>
<div id=d10 style="display:grid;align-items:start"><select id=i10><option>a</select></div>
<div id=d11 style="display:grid"><textarea id=i11 rows=1></textarea></div>
<div id=d12 style="display:flex"><input id=i12 class=mx></div>
<div id=d13 style="display:flex;flex-direction:column"><input id=i13 class=mx></div>
<div id=d14 style="display:grid"><input id=i14 class=mx></div>
<div id=d15 style="display:flex"><input id=i15 style="min-width:300px"></div>
<div id=d16 style="display:flex;flex-direction:column;align-items:start"><input id=i16 style="max-width:50px"></div>
<div id=d17 style="display:grid"><input id=i17 style="min-height:0;height:10px"></div>
<div id=d18 style="display:flex"><input id=i18 type=checkbox style="min-height:30px"></div>
<div id=d19 style="display:grid;grid-template-rows:20px"><input id=i19></div>`),
		Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Chrome's: the control's height and its container's.
	for i, want := range [][2]float64{
		{44, 0}, {44, 44}, {44, 44}, {44, 44}, {44, 44}, {44, 44}, {44, 44}, {44, 44}, {44, 44}, {44, 44},
		{44, 44}, {44, 44}, {10, 10}, {10, 10}, {10, 10}, {44, 44}, {44, 44}, {10, 10}, {30, 30}, {44, 20},
	} {
		_, _, _, h, ok := p.ElementByID(fmt.Sprintf("i%d", i)).Bounds()
		dh := float64(0)
		if i > 0 {
			_, _, _, dh, _ = p.ElementByID(fmt.Sprintf("d%d", i)).Bounds()
		}
		if !ok || h != want[0] || dh != want[1] {
			t.Errorf("#i%d %v high in %v, want %v", i, h, dh, want)
		}
	}
}
