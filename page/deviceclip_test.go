package page

import (
	"image/png"
	"os"
	"testing"
)

// TestDeviceClipChrome draws SVG strokes and rounded boxes that reach
// past the page's top or left edge, or out of an overflow: hidden box,
// against Chrome 143's screenshot of testdata/shapes/deviceclip.html, to
// the pixel: Skia chops a path's edges to the clip around it, the
// tile's cut to the clips and the canvas, and its analytic edges drift
// along them from there.
func TestDeviceClipChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shapes/deviceclip.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/shapes/deviceclip.png")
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
			t.Errorf("live %v: %d pixels unlike Chrome's, first at %v", live, n, at)
		}
		p.Close()
	}
}
