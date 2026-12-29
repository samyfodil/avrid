package page

import (
	"image"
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
