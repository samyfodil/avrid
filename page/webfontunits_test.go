package page

import (
	"bytes"
	"os"
	"testing"
)

// TestWebFontUnits checks that a live page, which loads each web font as
// what it lays out needs it, is drawn the first time, its fonts coming at
// once, as a page that loads them all first is: its lengths in the units
// of its fonts or the root's, the struts of its lines and its text, in
// the weights a variable font has.
func TestWebFontUnits(t *testing.T) {
	ttf, err := os.ReadFile("../font/testdata/vary/robotovf.ttf")
	if err != nil {
		t.Fatal(err)
	}
	const face = `@font-face{font-family:R;src:url(r.ttf)}`
	for _, src := range []string{
		`<style>` + face + `body{font:16px R, serif}</style><p>Hello AVTo fi</p><div style="width:10ex;height:3ch;background:red"></div>`,
		`<style>` + face + `html{font:20px R, serif}div{width:10rex;height:2rch;margin:1rlh;background:blue}</style><div></div><p>x</p>`,
		`<style>` + face + `body{font:16px R, serif}p{margin:1lh 0;border:1px solid}span{display:inline-block;height:2lh;width:3ic;background:green}</style><p>abc <span></span> def</p>`,
		`<style>` + face + `@font-face{font-family:Q;src:url(q.ttf);unicode-range:U+41-5A}body{font:16px Q, R, serif}</style><p>ABC abc</p><div style="font-family:R"><div style="font-family:serif">inner</div></div>`,
		`<style>` + face + `body{font:16px R, serif}</style><div style="height:2em;border:1px solid"></div><p>x<br>y</p><p><span style="font-size:30px"></span>z</p>`,
		`<style>` + face + `p{font:24px R, serif;border:1px solid}</style><p><span style="display:inline-block;width:10px;height:5px;background:red"></span></p>`,
		`<style>` + face + `p{font:24px R, serif}</style><p>plain <b>bold AVTo</b> <span style="font-weight:300">light</span></p>`,
	} {
		opt := Options{Width: 300, Height: 200, Resources: func(string, Kind) ([]byte, error) { return ttf, nil }}
		live, err := Open([]byte(src), opt)
		if err != nil {
			t.Fatal(err)
		}
		whole, err := Load([]byte(src), opt)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(live.Image().Pix, whole.Image().Pix) {
			t.Errorf("%s: drawn otherwise than with its fonts loaded first", src)
		}
		live.Close()
		whole.Close()
	}
}
