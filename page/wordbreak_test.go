package page

import (
	"image/png"
	"os"
	"testing"
)

// TestWordBreakChrome draws words broken by overflow-wrap and word-break
// in blocks, aligned lines, inline boxes, links, textareas, an
// inline-block at its min-content width, a flex item and a table cell,
// and checks them against Chrome's, pixel for pixel.
func TestWordBreakChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/wordbreak/wrap.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/wordbreak/wrap.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 500, Height: 420, MinHeight: 420})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}
