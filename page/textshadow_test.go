package page

import (
	"image/png"
	"os"
	"testing"
)

// TestTextShadowChrome draws text shadows, blurred and not, in one color
// and several, under opaque, translucent and transparent text, over a
// word's neighbours and across directions and inline boxes, then scaled,
// rotated and skewed, with blurs of fractions of a pixel, which Chrome
// blurs on the canvas, and checks them against Chrome's, pixel for
// pixel.
func TestTextShadowChrome(t *testing.T) {
	for _, c := range []struct {
		name string
		h    int
	}{{"text", 400}, {"transformed", 640}} {
		src, err := os.ReadFile("testdata/shadow/" + c.name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open("testdata/shadow/" + c.name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		p, err := Load(src, Options{Width: 400, Height: c.h, MinHeight: c.h})
		if err != nil {
			t.Fatal(err)
		}
		if n, at := unlikePixels(p.Image(), want); n > 0 {
			t.Errorf("%s: %d pixels unlike Chrome's, first at %v", c.name, n, at)
		}
		p.Close()
	}
}
