package page

import (
	"image/png"
	"os"
	"testing"
)

// TestUseStyleChrome draws <use> copies against Chrome 143's screenshot of
// testdata/shapes/use.html: each element of a copy matches selectors as
// the element it copies, where it is, and inherits from the <use>; the
// copy leaves out the elements a copy does not take, as foreignObject.
func TestUseStyleChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shapes/use.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 320, Height: 80, MinHeight: 80})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f, err := os.Open("testdata/shapes/use.png")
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
