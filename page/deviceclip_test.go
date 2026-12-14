package page

import (
	"image/png"
	"os"
	"testing"
)

// TestClipsChrome draws pages against Chrome 143's screenshots, to the
// pixel. deviceclip.html has SVG strokes and rounded boxes reach past the
// page's top or left edge, or out of an overflow: hidden box: Skia chops
// a path's edges to the clip around it, the tile's cut to the clips and
// the canvas, and its analytic edges drift along them from there.
// opacityclip.html has a box with opacity hold one draw through a clip
// opened inside it, an SVG's viewport or an overflow: hidden box, which
// keeps cc from folding the opacity into the draw, and SVGs with
// overflow: visible, unclipped but for that.
func TestClipsChrome(t *testing.T) {
	for _, name := range []string{"deviceclip", "opacityclip"} {
		src, err := os.ReadFile("testdata/shapes/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open("testdata/shapes/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, live := range []bool{false, true} {
			open := Load
			if live {
				open = Open
			}
			p, err := open(src, Options{Width: 500, Height: 400, MinHeight: 400})
			if err != nil {
				t.Fatal(err)
			}
			if n, at := unlikePixels(p.Image(), want); n > 0 {
				t.Errorf("%s, live %v: %d pixels unlike Chrome's, first at %v", name, live, n, at)
			}
			p.Close()
		}
	}
}

// TestSVGOverflow checks the overflow Chrome 143 computes for SVG
// elements: hidden for an inline root, and for an inner one, as its
// user-agent style sheet has it, unless set otherwise.
func TestSVGOverflow(t *testing.T) {
	p, err := Load([]byte(`<!doctype html><svg id=a width=100 height=80><rect id=r width=10 height=10 /><svg id=i width=10 height=10></svg></svg><svg id=v overflow=visible></svg><svg id=s style="overflow:visible"></svg>`), Options{Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for id, want := range map[string]string{"a": "hidden", "r": "visible", "i": "hidden", "v": "visible", "s": "visible"} {
		if got := p.ElementByID(id).ComputedStyle("overflow"); got != want {
			t.Errorf("#%s: overflow %q, Chrome's %q", id, got, want)
		}
	}
}
