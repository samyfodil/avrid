package page

import (
	"image/png"
	"os"
	"testing"
)

// TestTextShadowChrome draws text shadows, blurred and not, in one color
// and several, under opaque, translucent and transparent text, over a
// word's neighbours and across directions and inline boxes, and checks
// them against Chrome's, pixel for pixel.
func TestTextShadowChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shadow/text.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/shadow/text.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 400, Height: 400, MinHeight: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}
