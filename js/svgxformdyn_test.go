package js

import (
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestDynamicSVGTransform draws SVG content whose CSS transform and
// transform-origin a script sets after the first frame, a class toggled
// and a style changed, as it draws the same styles written in the page.
func TestDynamicSVGTransform(t *testing.T) {
	const svg = `<svg width="200" height="100"><rect id="a" x="10" y="10" width="20" height="20" fill="teal"/>` +
		`<rect id="b" class="k" x="60" y="10" width="20" height="20" fill="navy"/><g id="g"><circle cx="150" cy="50" r="10" fill="red"/></g></svg>`
	const css = `<style>body{margin:0} .on{transform:translate(20px,30px) scale(1.5)} .k{transform-box:fill-box;transform-origin:center}</style>`
	want := useFrames(t, `<!doctype html>`+css+`<body>`+
		`<svg width="200" height="100"><rect id="a" class="on" x="10" y="10" width="20" height="20" fill="teal"/>`+
		`<rect id="b" class="k" style="transform:rotate(45deg)" x="60" y="10" width="20" height="20" fill="navy"/>`+
		`<g id="g" style="transform:translateX(-50%)"><circle cx="150" cy="50" r="10" fill="red"/></g></svg>`, "")
	got := useFrames(t, `<!doctype html>`+css+`<body>`+svg, `
document.getElementById('a').classList.add('on');
document.getElementById('b').style.transform = 'rotate(45deg)';
document.getElementById('g').style.transform = 'translateX(-50%)';
`)
	if p := want.RGBAAt(60, 70); p.R != 0 || p.G != 128 || p.B != 128 {
		t.Fatalf("static page at 60,70 is %v", p)
	}
	bad := 0
	for y := range 100 {
		for x := range 200 {
			if got.RGBAAt(x, y) != want.RGBAAt(x, y) {
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d pixels unlike the static page's", bad)
	}
}

// TestAnimatedSVGTransform draws SVG content a CSS animation of transform
// moves where the animation has it as the clock moves on.
func TestAnimatedSVGTransform(t *testing.T) {
	src := `<!doctype html><style>body{margin:0} @keyframes m{from{transform:translateX(0)}to{transform:translateX(100px)}}
#a{animation:m 1s linear}</style><svg width="200" height="100"><rect id="a" x="10" y="10" width="20" height="20" fill="teal"/></svg>`
	r, err := Open([]byte(src), page.Options{Width: 200, Height: 100, BaseURL: "http://x/"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	r.Advance(500 * time.Millisecond)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	img := r.Page().Image()
	if p := img.RGBAAt(70, 20); p.G != 128 || p.B != 128 {
		t.Errorf("rect not moved halfway: %v at 70,20", p)
	}
	if p := img.RGBAAt(20, 20); p.R != 255 {
		t.Errorf("rect still at its start: %v at 20,20", p)
	}
}
