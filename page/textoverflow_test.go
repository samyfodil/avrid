package page

import (
	"strings"
	"testing"
)

// TestTextOverflow checks text-overflow: ellipsis and -webkit-line-clamp
// against Chrome's pixels: a line too long for a box that clips it is cut
// after its last character that leaves room for the ellipsis, in the box's
// style, at its end, the left in right-to-left text; inline boxes keep
// their place, and an atomic inline that does not fit is hidden. A
// vertical -webkit-box is as tall as the lines it clamps to, the last of
// which ends in an ellipsis if content follows, after the line if it fits,
// which aligns as if it were not there.
func TestTextOverflow(t *testing.T) {
	const src = `<!doctype html><meta charset=utf-8><style>
@font-face{font-family:R1;font-weight:400;src:url(robotovf.ttf)}
body{margin:0;background:#fff;font:16px/20px R1}
.r{height:80px}
.e{white-space:nowrap;overflow:hidden;text-overflow:ellipsis;width:150px}
.c{display:-webkit-box;-webkit-box-orient:vertical;overflow:hidden;width:120px;-webkit-line-clamp:2}
.m{height:2px;background:#00f}
</style>
<div class=r><div class=e>Hamburgefonstiv 0123 fi AVTo</div><div class=e>Hambur<span style="color:#c00">gefonstiv 0123</span> fi</div><div class=e style="text-align:center">Hamburgefonstiv 0123 fi AVTo</div></div>
<div class=r><div class=e>Ham <span style="background:#fc0;border-right:3px solid #c00;padding:0 4px">burgefonstiv 0123</span> fi</div><div class=e>ab Hambur <span style="display:inline-block;width:60px;height:10px;background:#0a0"></span> cd</div><div class=e style="width:8px">Hamburg</div></div>
<div class=r><div class=e dir=rtl>Hamburgefonstiv 0123 fi AVTo</div><div class=e>Hamburgefonstiv 0123 fi<br>AVTo Hamburgefonstiv 0123</div><div class=e style="overflow:visible">Hamburgefonstiv 0123 fi AVTo</div></div>
<div class=r><div class=c>Go Programming – Golang Course with Bonus Projects and more</div><div class=m></div></div>
<div class=r><div class=c><p style="margin:0">Go Programming</p><p style="margin:0">Golang Course with Bonus</p></div><div class=m></div></div>
<div class=r><div class=c style="text-align:center">Go Programming – Golang Course with Bonus</div><div class=m></div></div>
<div class=r><div class=c style="-webkit-line-clamp:3">Go Programming – Golang Course</div><div class=m></div></div>
<div class=r><div class=c style="overflow:visible;-webkit-line-clamp:1">Go Programming – Golang Course</div><div class=m></div></div>
<div class=r><div style="display:flex;width:200px"><div class=c style="flex:1">Go Programming – Golang Course with Bonus</div><div style="width:60px;background:#ccc">x</div></div><div class=m></div></div>
<div class=r><div class=c style="width:100px">Supercalifragilisticexpialidocious word</div><div class=m></div></div>`
	p, err := Load([]byte(src), Options{Width: 300, MinHeight: 800, Resources: goldenResources("../font/testdata/vary")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chromeBands(t, p, 80, 0xb5bd1ff643cd680b, 0x8b1c69f792b3e37e, 0xf8adc8f8784b6420, 0xbcd1d1acc3362a9a, 0x47a834620d4b430e,
		0xa12f0d1bf3b63cdc, 0x3390525d8a5c7dbb, 0xe20755ab5c2bff03, 0x5ee5519d2d4577ba, 0x9b10f178e487cdc7)
}

// TestComputedLineClamp checks display, text-overflow, -webkit-line-clamp
// and -webkit-box-orient against what Chrome's getComputedStyle gives: a
// vertical -webkit-box that clamps its lines computes as a flow root.
func TestComputedLineClamp(t *testing.T) {
	const src = `<div id=a style="display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;text-overflow:ellipsis;overflow:hidden"></div>
<div id=b style="display:-webkit-inline-box;float:left"></div><span id=c style="display:-webkit-inline-box;-webkit-box-orient:block-axis;-webkit-line-clamp:none"></span>
<div id=d style="-webkit-box-orient:inline-axis;-webkit-line-clamp:0;text-overflow:clip"></div><div id=e style="position:absolute;display:-webkit-inline-box"></div>
<span id=f style="display:-webkit-inline-box;-webkit-box-orient:vertical;-webkit-line-clamp:2"></span>
<div id=g style="display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;float:left"></div><div id=h style="display:-webkit-box;-webkit-line-clamp:2"></div>`
	p, err := Open([]byte(src), Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var got []string
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		var v []string
		for _, prop := range []string{"display", "text-overflow", "-webkit-line-clamp", "-webkit-box-orient"} {
			v = append(v, p.ElementByID(id).ComputedStyle(prop))
		}
		got = append(got, strings.Join(v, ","))
	}
	for _, id := range []string{"f", "g", "h"} {
		got = append(got, p.ElementByID(id).ComputedStyle("display"))
	}
	const chrome = "flow-root,ellipsis,2,vertical | -webkit-box,clip,none,horizontal | -webkit-inline-box,clip,none,vertical | " +
		"block,clip,none,horizontal | -webkit-box,clip,none,horizontal | inline-block | flow-root | -webkit-box"
	if s := strings.Join(got, " | "); s != chrome {
		t.Errorf("got %s\nChrome %s", s, chrome)
	}
}
