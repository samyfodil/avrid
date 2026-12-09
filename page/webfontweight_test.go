package page

import (
	"bytes"
	"fmt"
	"html"
	"strings"
	"testing"
)

// TestWebFontWeight checks which face and weight a variable web font draws
// text in, as Chrome draws it: font matching picks the rule, and the face
// is put at the weight asked for within the rule's weights, or the font's
// own where the rule names none.
func TestWebFontWeight(t *testing.T) {
	const src = `<!doctype html><style>
@font-face{font-family:R4;font-weight:300;src:url(robotovf.ttf)}
@font-face{font-family:R4;font-weight:400;src:url(robotovf.ttf)}
@font-face{font-family:R4;font-weight:500;src:url(robotovf.ttf)}
@font-face{font-family:R4;font-weight:700;src:url(robotovf.ttf)}
@font-face{font-family:RR;font-weight:100 900;src:url(robotovf.ttf)}
@font-face{font-family:RA;src:url(robotovf.ttf)}
@font-face{font-family:R1;font-weight:400;src:url(robotovf.ttf)}
body{margin:0;background:#fff}p{margin:0;font-size:16px;line-height:20px}</style>
<p style="font-family:R4;font-weight:600">Hamburgefonstiv</p>
<p style="font-family:R4;font-weight:700">Hamburgefonstiv</p>
<p style="font-family:RR;font-weight:700">Hamburgefonstiv</p>
<p style="font-family:RA;font-weight:700">Hamburgefonstiv</p>
<p style="font-family:R4;font-weight:400">Hamburgefonstiv</p>
<p style="font-family:R4;font-weight:450">Hamburgefonstiv</p>
<p style="font-family:RR;font-weight:500">Hamburgefonstiv</p>
<p style="font-family:R1;font-weight:700">Hamburgefonstiv</p>`
	p, err := Load([]byte(src), Options{Width: 200, MinHeight: 160, Resources: goldenResources("../font/testdata/vary")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	line := func(i int) []byte {
		var b []byte
		for y := 20 * i; y < 20*i+20; y++ {
			b = append(b, img.Pix[img.PixOffset(0, y):img.PixOffset(200, y)]...)
		}
		return b
	}
	same := func(a, b int, want bool, why string) {
		if bytes.Equal(line(a), line(b)) != want {
			t.Errorf("lines %d and %d: %s", a, b, why)
		}
	}
	same(0, 1, true, "600 picks the 700 rule of 300, 400, 500 and 700")
	same(1, 2, true, "700 is 700 in a rule of 100 to 900")
	same(2, 3, true, "a rule without a weight takes the font's")
	same(4, 5, false, "450 picks the 500 rule")
	same(5, 6, true, "the 500 rule draws at 500")
	same(1, 7, false, "a 400 rule is drawn bolder, not at 700")
	same(4, 7, false, "a 400 rule is emboldened for 700")
}

// TestSyntheticStyles checks a web font's synthetic bold and italic
// against Chrome's pixels: Skia strokes and fills the hinted outline with a
// mitered stroke a size-dependent fraction of the text size wide, and
// slants Skrifa's unhinted outline, then strokes it for a bold italic.
func TestSyntheticStyles(t *testing.T) {
	const src = `<!doctype html><style>
@font-face{font-family:R1;font-weight:400;src:url(robotovf.ttf)}
body{margin:0;background:#fff}p{margin:0;font-family:R1;font-weight:700;line-height:40px;white-space:nowrap}</style>
<p style="font-size:12px">Hamburgefonstiv 0123 fi AVTo</p>
<p style="font-size:16px">Hamburgefonstiv 0123 fi AVTo</p>
<p style="font-size:21px">Hamburgefonstiv 0123</p>
<p style="font-size:36px">Hamburgefonstiv</p>
<p style="font-size:16px;font-weight:400;font-style:italic">Hamburgefonstiv 0123 fi AVTo</p>
<p style="font-size:16px;font-style:italic">Hamburgefonstiv 0123 fi AVTo</p>`
	p, err := Load([]byte(src), Options{Width: 300, MinHeight: 240, Resources: goldenResources("../font/testdata/vary")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chromeBands(t, p, 40, 0x167ddf39d6a94b0c, 0x76691c331d680d95, 0xada6921bf1ebb33d, 0xacef22fab86595d7, 0xff7942a735e6f04a, 0x30fa0e8d017c68b)
}

// TestTransformedWebFont checks a web font's text under transforms against
// Chrome's pixels: its glyphs keep whole-pixel origins in device space,
// a right-angle rotation keeps them hinted, and any other is drawn from
// Skrifa's unhinted outline.
func TestTransformedWebFont(t *testing.T) {
	const src = `<!doctype html><style>
@font-face{font-family:R1;src:url(robotovf.ttf)}
html{overflow:hidden}body{margin:0;background:#fff;height:240px;overflow:hidden;position:relative}p{margin:0;font:16px R1;height:40px;white-space:nowrap}</style>
<p style="transform:scale(1.5,1);transform-origin:0 0">Hamburgefonstiv 0123</p>
<p style="transform:scale(1.25);transform-origin:0 0">Hamburgefonstiv 0123</p>
<p style="transform:rotate(90deg) translateY(-40px);transform-origin:0 0">Hamburgefonstiv</p>
<p style="transform:rotate(-90deg) translate(-110px,180px);transform-origin:0 0">Hamburgefonstiv</p>`
	p, err := Load([]byte(src), Options{Width: 300, MinHeight: 240, Resources: goldenResources("../font/testdata/vary")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chromeBands(t, p, 60, 0xc7bcfc471c3a57db, 0xd389c9215647dd70, 0xc3bf624bbd5a3cf5, 0x264110625cf97d21)
}

// chromeBands checks the FNV-1a hashes of the RGB pixels of p's 300 px
// wide bands of rows h high, from the top, against Chrome's.
func chromeBands(t *testing.T, p *Page, h int, want ...uint64) {
	t.Helper()
	img := p.Image()
	for i, w := range want {
		f := uint64(0xcbf29ce484222325)
		for y := h * i; y < h*i+h; y++ {
			for x := 0; x < 300; x++ {
				o := img.PixOffset(x, y)
				for _, b := range img.Pix[o : o+3] {
					f = (f ^ uint64(b)) * 0x100000001b3
				}
			}
		}
		if f != w {
			t.Errorf("band %d: hash %#x, Chrome's %#x", i, f, w)
		}
	}
}

// TestWebFontLCDHinting checks a web font whose instructions ask GETINFO
// whether hinting is for grayscale ClearType against Chrome's pixels:
// Chrome hints LCD text fully, in Skrifa's LCD mode, which says it is not.
func TestWebFontLCDHinting(t *testing.T) {
	const src = `<!doctype html><style>
@font-face{font-family:M;src:url(varytestmono.ttf)}
body{margin:0;background:#fff}p{margin:0;font-family:M;height:30px;white-space:nowrap}</style>
<p style="font-size:12px">Hamburgefonstiv 0123 $ AVTo</p>
<p style="font-size:13px">Hamburgefonstiv 0123 $ AVTo</p>
<p style="font-size:16px">Hamburgefonstiv 0123 $ AVTo</p>
<p style="font-size:21px">Hamburgefonstiv 0123</p>`
	p, err := Load([]byte(src), Options{Width: 300, MinHeight: 120, Resources: goldenResources("../font/testdata/vary")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chromeBands(t, p, 30, 0x868340362f7489df, 0x2bc0e5e2887637dc, 0x6f4f97898bbbf89e, 0x41851aa53188f075)
}

// TestUnhintedVariableFont checks a variable web font without hinting
// instructions, as YouTube serves Roboto, against Chrome's pixels: each
// weight's outlines, a composite glyph's too, are moved by gvar's deltas
// before Skrifa's autohinter hints them, in its LCD mode for the glyphs
// drawn, and the glyphs advance by their outlines hinted in its normal
// mode, as Skia measures them.
func TestUnhintedVariableFont(t *testing.T) {
	const src = `<!doctype html><meta charset=utf-8><style>
@font-face{font-family:R;src:url(robotovf-unhinted.ttf);font-weight:100 900}
body{margin:0;background:#fff;font:16px/30px R}p{margin:0;white-space:nowrap}</style>
<p style="font-weight:300">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p>Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-weight:500">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-weight:700">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-size:14px">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-size:20px;font-weight:500">Hamburgefonstiv 0123 $éÅ fi</p>
<p style="font-size:12px">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-size:13px;font-weight:600">Hamburgefonstiv 0123 $éÅ fi AVTo</p>`
	p, err := Load([]byte(src), Options{Width: 300, MinHeight: 240, Resources: goldenResources("../font/testdata/vary")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chromeBands(t, p, 30, 0xb6da67c17c306ebc, 0x42ab78c2f6b149a7, 0x6d6c6201231737d5, 0x3575041136928bb9,
		0xd5d7bb4f0c1acabb, 0xb2306a1b5778d4df, 0x80460c33e7d973f1, 0x60f4d183933a16e)
}

// TestFontStretch checks font-stretch and font-variation-settings against
// Chrome's pixels: a variable font is drawn at the width asked for, within
// its @font-face rule's widths or, where they are auto, its own, then at
// the values font-variation-settings gives its axes, wght too; font
// matching ranks faces by width first, narrower ones first for a width
// below normal and wider ones above; and the font shorthand sets the
// width and resets the variation settings.
func TestFontStretch(t *testing.T) {
	const src = `<!doctype html><meta charset=utf-8><style>
@font-face{font-family:R;src:url(robotowdth.ttf)}
@font-face{font-family:G;src:url(robotowdth.ttf);font-stretch:85% 100%}
@font-face{font-family:M;src:url(robotovf.ttf);font-stretch:100%}
@font-face{font-family:M;src:url(robotowdth.ttf);font-stretch:75%}
body{margin:0;background:#fff;font:16px/30px R}
p{margin:0;height:30px;white-space:nowrap}
</style>
<p>Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-stretch:75%">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-stretch:semi-condensed">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-stretch:50%">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-variation-settings:'wdth' 80">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-weight:700;font-stretch:75%">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-weight:700;font-variation-settings:'wght' 300,'wdth' 90">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-family:G;font-stretch:75%">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-family:M;font-stretch:87.5%">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-family:M;font-stretch:110%">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font:condensed 16px/30px R">Hamburgefonstiv 0123 $éÅ fi AVTo</p>
<p style="font-variation-settings:'wdth' 80"><span style="font:16px/30px R">Hamburgefonstiv</span> 0123 $éÅ fi AVTo</p>`
	p, err := Load([]byte(src), Options{Width: 300, MinHeight: 360, Resources: goldenResources("../font/testdata/vary")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chromeBands(t, p, 30, 0x9733ea07e9104607, 0x6868771341f4473f, 0xf6f0d4268b51da8d, 0x6868771341f4473f, 0x819ad06bb01429b,
		0xbb88e93482b67efc, 0x9ad75a4521d6c907, 0x9b9546ef10e2b677, 0x6868771341f4473f, 0x9733ea07e9104607, 0x6868771341f4473f, 0x71b85effb696f48f)
}

// TestComputedFontStretch checks font-stretch and font-variation-settings
// against what Chrome's getComputedStyle gives: a width as a percentage,
// and the variation settings sorted by tag, each once with the last value
// given it, both inherited, and reset by the font shorthand.
func TestComputedFontStretch(t *testing.T) {
	vs := []string{`"wght" 300, "wdth" 25, "wght" 400`, `"wdth" 25.50`, `"abcd" -1e3`, `"ab" 3`, `"wdth" 25 , "opsz" 9`, `normal`, `"wdth" calc(10 + 5)`, `'wdth' 25`}
	ss := []string{"condensed", "75%", "ultra-expanded", "semi-condensed", "150.5%", "0%", "-5%", "normal", "calc(50% + 10%)"}
	fs := []string{"condensed 16px Arial", "16px Arial", "bold expanded 12px serif", "75% 12px serif"}
	var src strings.Builder
	for i, v := range vs {
		fmt.Fprintf(&src, `<div id=v%d style="font-variation-settings:%s"><span></span></div>`, i, html.EscapeString(v))
	}
	for i, v := range ss {
		fmt.Fprintf(&src, `<div id=s%d style="font-stretch:%s"><span></span></div>`, i, html.EscapeString(v))
	}
	for i, v := range fs {
		fmt.Fprintf(&src, `<div id=f%d style="font-variation-settings:&quot;wdth&quot; 25;font-stretch:expanded;font:%s"></div>`, i, html.EscapeString(v))
	}
	p, err := Open([]byte(src.String()), Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var got []string
	for i := range vs {
		e := p.ElementByID(fmt.Sprintf("v%d", i))
		got = append(got, e.ComputedStyle("font-variation-settings")+" ; "+e.FirstChild().ComputedStyle("font-variation-settings"))
	}
	for i := range ss {
		e := p.ElementByID(fmt.Sprintf("s%d", i))
		got = append(got, e.ComputedStyle("font-stretch")+" ; "+e.FirstChild().ComputedStyle("font-stretch"))
	}
	for i := range fs {
		e := p.ElementByID(fmt.Sprintf("f%d", i))
		got = append(got, e.ComputedStyle("font-stretch")+" ; "+e.ComputedStyle("font-variation-settings"))
	}
	chrome := []string{`"wdth" 25, "wght" 400 ; "wdth" 25, "wght" 400`, `"wdth" 25.5 ; "wdth" 25.5`, `"abcd" -1000 ; "abcd" -1000`, `normal ; normal`,
		`"opsz" 9, "wdth" 25 ; "opsz" 9, "wdth" 25`, `normal ; normal`, `"wdth" 15 ; "wdth" 15`, `"wdth" 25 ; "wdth" 25`,
		`75% ; 75%`, `75% ; 75%`, `200% ; 200%`, `87.5% ; 87.5%`, `150.5% ; 150.5%`, `0% ; 0%`, `100% ; 100%`, `100% ; 100%`, `60% ; 60%`,
		`75% ; normal`, `100% ; normal`, `125% ; normal`, `125% ; "wdth" 25`}
	for i := range chrome {
		if got[i] != chrome[i] {
			t.Errorf("case %d: got %s, Chrome %s", i, got[i], chrome[i])
		}
	}
}
