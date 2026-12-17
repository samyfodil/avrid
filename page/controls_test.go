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

// TestTextAreaChrome lays out text areas that overflow down, across, both
// ways or not at all, with no wrapping, hidden overflow, scroll bars they
// always show and a given size, two of them scrolled, and checks their
// sizes against Chrome's and their text, scroll bars, corners and resizers
// against Chrome's pixels.
func TestTextAreaChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controls/textarea.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/controls/textarea.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open(src, Options{Width: 800, Height: 400, MinHeight: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct {
		id    string
		sizes [6]float64
	}{
		{"a", [6]float64{182, 36, 165, 34, 165, 94}},
		{"b", [6]float64{182, 51, 165, 49, 165, 184}},
		{"c", [6]float64{198, 67, 181, 65, 181, 125}},
		{"d", [6]float64{182, 51, 165, 49, 165, 199}},
		{"e", [6]float64{182, 36, 180, 19, 1711, 19}},
		{"f", [6]float64{167, 51, 165, 49, 165, 139}},
		{"g", [6]float64{182, 36, 165, 34, 165, 94}},
		{"h", [6]float64{186, 56, 169, 54, 169, 94}},
		{"i", [6]float64{102, 51, 85, 34, 85, 34}},
	} {
		n := p.ElementByID(c.id)
		_, _, _, ow, oh := n.Offset()
		b, ok := n.ScrollBox()
		if !ok {
			t.Errorf("#%s does not scroll", c.id)
			continue
		}
		if got := [6]float64{ow, oh, float64(b.W), float64(b.H), float64(b.ScrollW), float64(b.ScrollH)}; got != c.sizes {
			t.Errorf("#%s: offset, client and scroll sizes %v, Chrome %v", c.id, got, c.sizes)
		}
	}
	p.ElementByID("d").ScrollBoxTo(0, 25)
	p.ElementByID("e").ScrollBoxTo(30, 0)
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestTextAreaPlaceholderChrome draws text areas' placeholders in their
// ::placeholder and ::-webkit-input-placeholder styles, wrapped, aligned,
// right to left, across line breaks, in a padded box, hidden by a value
// or an empty placeholder attribute, after a text area without one whose
// style it must not share, and overflowing, which gives a text area its
// scroll bar, and scrolled, and checks the text areas' scroll sizes and
// scroll positions against Chrome's, and their pixels.
func TestTextAreaPlaceholderChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controls/areaplaceholder.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/controls/areaplaceholder.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open(src, Options{Width: 800, Height: 200, MinHeight: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct {
		id    string
		sizes [6]float64
	}{
		{"z", [6]float64{182, 36, 180, 34, 180, 34}},
		{"a", [6]float64{182, 36, 180, 34, 180, 34}},
		{"b", [6]float64{182, 36, 165, 34, 165, 94}},
		{"c", [6]float64{182, 36, 180, 34, 180, 34}},
		{"d", [6]float64{198, 52, 196, 50, 196, 50}},
		{"e", [6]float64{182, 36, 180, 34, 180, 34}},
		{"f", [6]float64{182, 36, 180, 34, 180, 34}},
		{"g", [6]float64{186, 40, 169, 38, 169, 55}},
		{"h", [6]float64{182, 36, 180, 34, 180, 34}},
		{"j", [6]float64{182, 36, 180, 34, 180, 34}},
		{"k", [6]float64{86, 21, 69, 19, 69, 34}},
	} {
		n := p.ElementByID(c.id)
		_, _, _, ow, oh := n.Offset()
		b, ok := n.ScrollBox()
		if !ok {
			t.Errorf("#%s does not scroll", c.id)
			continue
		}
		if got := [6]float64{ow, oh, float64(b.W), float64(b.H), float64(b.ScrollW), float64(b.ScrollH)}; got != c.sizes {
			t.Errorf("#%s: offset, client and scroll sizes %v, Chrome %v", c.id, got, c.sizes)
		}
	}
	p.ElementByID("b").ScrollBoxTo(0, 20)
	p.ElementByID("k").ScrollBoxTo(0, 100)
	for id, top := range map[string]int{"b": 20, "k": 15} {
		if b, _ := p.ElementByID(id).ScrollBox(); b.Top != top {
			t.Errorf("#%s scrolled to %d, Chrome %d", id, b.Top, top)
		}
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestTextAreaPlaceholderChangeChrome shows and hides text areas'
// placeholders as scripts set their values and add, change and remove
// their placeholder attributes, and checks their pixels against Chrome
// 143's (zz_loc/aph2.mjs).
func TestTextAreaPlaceholderChangeChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controls/areaplaceholder2.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/controls/areaplaceholder2.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open(src, Options{Width: 800, Height: 100, MinHeight: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.ElementByID("a").SetValue("a value")
	p.ElementByID("b").SetValue("")
	if err := p.ElementByID("c").SetAttr("placeholder", "a new placeholder"); err != nil {
		t.Fatal(err)
	}
	p.ElementByID("c").SetValue("")
	p.ElementByID("d").RemoveAttr("placeholder")
	if err := p.ElementByID("e").SetAttr("placeholder", "added"); err != nil {
		t.Fatal(err)
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}
