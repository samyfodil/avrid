package page

import (
	"image"
	"image/draw"
	"image/png"
	"os"
	"testing"
)

// TestShapeBleedChrome draws rounded boxes Skia fills in runs, wider or
// taller than 32 pixels, against Chrome 143's screenshot of
// testdata/shapes/bleed.html, to the pixel. Its runs cover a pixel just
// outside a box's side, at a row its corners curve through, as Chrome
// shows on the page, in a folded opacity, a whole-pixel transform, a clip
// away from it and a tile across it; but not in a layer Chrome saves or
// composites around the box, which cuts it off and the box's own edge
// with it, nor under a matrix.
func TestShapeBleedChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shapes/bleed.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 520, Height: 360, MinHeight: 360})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f, err := os.Open("testdata/shapes/bleed.png")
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

// TestFixedBleedChrome draws rounded boxes whose borders do not hide the
// edge of their background, which Blink paints in a bleed layer, in boxes
// Chrome composites apart from the page, against Chrome 143's screenshots
// of testdata/shapes/fixedbleed.html and fixedapart.html, to the pixel:
// buttons with a transparent or translucent border in boxes fixed at and
// away from the viewport's corner, a box in place of a button, a button
// itself fixed, and those it paints otherwise; then, scrolled, a sticky
// button, fixed ones moved and faded, and fixed boxes with a dashed
// border or an image over their color. Their text is grayscale, as Chrome
// keeps LCD text in a layer only on what it knows to be opaque.
func TestFixedBleedChrome(t *testing.T) {
	for _, c := range []struct {
		name   string
		scroll float64
	}{{"fixedbleed", 0}, {"fixedapart", 300}} {
		src, err := os.ReadFile("testdata/shapes/" + c.name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		p := openScrolled(t, string(src), 800, 600)
		if c.scroll != 0 {
			p.ScrollWindowTo(0, c.scroll)
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
		}
		if n, at := unlikePixels(viewport(p), chromePNG(t, "testdata/shapes/"+c.name+".png")); n > 0 {
			t.Errorf("%s: %d pixels unlike Chrome's, first at %v", c.name, n, at)
		}
	}
}

// TestPerspectiveBleedChrome draws a button whose transparent border does
// not hide the edge of its background under a perspective, in a viewport
// whose tiles change once the page is laid out, against Chrome 143's
// screenshot of testdata/shapes/perspbleed.html: its background, on either
// side of its text and away from its edges, which avrid antialiases
// otherwise under a perspective.
func TestPerspectiveBleedChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shapes/perspbleed.html")
	if err != nil {
		t.Fatal(err)
	}
	p := openScrolled(t, string(src), 300, 200)
	got, want := viewport(p), chromePNG(t, "testdata/shapes/perspbleed.png")
	for _, r := range []image.Rectangle{image.Rect(133, 44, 143, 68), image.Rect(174, 44, 183, 68)} {
		part := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
		draw.Draw(part, part.Bounds(), got, r.Min, draw.Src)
		if n, at := unlikePixels(part, want.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(r)); n > 0 {
			t.Errorf("%v: %d pixels unlike Chrome's, first at %v", r, n, at.Add(r.Min))
		}
	}
}

// TestFrameFixedChrome draws the text of a box fixed in the viewport of
// a frame whose document fits it, which Chrome paints with the frame
// rather than composite it, LCD antialiased, against Chrome 143's
// screenshot of testdata/shapes/framefixed.html, to the pixel.
func TestFrameFixedChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shapes/framefixed.html")
	if err != nil {
		t.Fatal(err)
	}
	p := openScrolled(t, string(src), 800, 600)
	if n, at := unlikePixels(viewport(p), chromePNG(t, "testdata/shapes/framefixed.png")); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

func chromePNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}
