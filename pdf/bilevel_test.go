package pdf

import (
	"os"
	"testing"
)

// TestBilevel draws CCITT fax images, Group 4, Group 3 one- and
// two-dimensional, with EndOfLine, EncodedByteAlign and BlackIs1, one
// taller than its data and one a stencil mask; an image under a CCITT
// stencil mask, and CCITT stencil masks filled with a shading and a tiling
// pattern; JBIG2 images of generic, refinement, text and halftone regions,
// MMR, arithmetic and Huffman coded, one with JBIG2Globals and one a
// stencil mask; against Chrome 143's viewer.
func TestBilevel(t *testing.T) {
	for _, c := range []struct{ file, chrome string }{
		{"ccitt.pdf", "chrome-ccitt.png"},
		{"masks.pdf", "chrome-masks.png"},
		{"jbig2.pdf", "chrome-jbig2.png"},
	} {
		b, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		img := render(t, b, 0, 96.0/72)
		if out := os.Getenv("ZZ_OUT"); out != "" {
			writePNG(out+c.file+".png", img)
		}
		near, far := chromeDiff(t, img, c.chrome)
		t.Logf("%s: %.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", c.file, 100*near, 100*far)
		if near < 0.97 || far > 0.01 {
			t.Errorf("%s: %.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 97%% and at most 1%%", c.file, 100*near, 100*far)
		}
	}
}
