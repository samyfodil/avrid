package page

import (
	"image/png"
	"os"
	"testing"
)

// TestControlTextChrome draws text fields' placeholders in the styles
// their ::placeholder and ::-webkit-input-placeholder rules give, and the
// values, placeholders, button labels and select text of controls in their
// text-transform, button labels aligned in buttons wider than them, and
// checks them against Chrome's, pixel for pixel.
func TestControlTextChrome(t *testing.T) {
	for _, name := range []string{"placeholder", "texttransform"} {
		src, err := os.ReadFile("testdata/controls/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open("testdata/controls/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		p, err := Load(src, Options{Width: 320, Height: 200, MinHeight: 200})
		if err != nil {
			t.Fatal(err)
		}
		if n, at := unlikePixels(p.Image(), want); n > 0 {
			t.Errorf("%s: %d pixels unlike Chrome's, first at %v", name, n, at)
		}
		p.Close()
	}
}

// TestSliderChrome draws range inputs with no native look in the styles
// their ::-webkit-slider-runnable-track and ::-webkit-slider-thumb rules
// give, the track centered in the input and the thumb along it at the
// value, and checks them against Chrome's, pixel for pixel.
func TestSliderChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controls/slider.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/controls/slider.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 320, Height: 200, MinHeight: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}
