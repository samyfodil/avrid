package page

import (
	"image/png"
	"os"
	"testing"
)

// TestSVGTransformChrome draws SVG content with CSS transforms against
// Chrome 143's screenshot of testdata/shapes/svgxform.html: the transform
// property over the attribute, transform-origin about the view box or,
// with transform-box: fill-box, the shape's box, translate and scale.
func TestSVGTransformChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shapes/svgxform.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 320, Height: 160, MinHeight: 160})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f, err := os.Open("testdata/shapes/svgxform.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}
