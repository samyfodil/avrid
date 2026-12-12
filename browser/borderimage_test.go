package browser

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"
)

// TestCSSOMBorderImageChrome checks border-image in declaration blocks
// and computed styles against Chrome 143 (zz_loc/cssombimg/want.mjs):
// the shorthand kept as its longhands, each written back as Chrome
// writes it, and their computed values.
func TestCSSOMBorderImageChrome(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "cssombimg", result))
	defer srv.Close()
	compareLines(t, "cssombimg", pageResult(t, srv.URL+"/", result))
}

// TestBorderImageChrome checks border images against Chrome 143's
// pixels (zz_loc/bimg/rec.mjs): an image and gradients sliced, with and
// without fill, stretched, repeated, rounded and spaced, with border
// widths from numbers, lengths and auto, and outset; an image
// that fails to load, which leaves the borders; gradients' parts tiled
// each way, with percentage slices and spacing; an image's parts
// from fractional slices, a number rounded as Chrome rounds it, tiled
// and clamped where a piece fits in one tile, and widths scaled down to
// fit; radial gradients whose stops Blink spreads, tiled each way; and
// an image's parts scaled up from whole and fractional slices, spaced,
// rounded and repeated (zz_loc/bisplit/rec.mjs); and the whole image
// as the middle's part, repeated, rounded and clamped, scaled up and
// down (zz_loc/wf-2026-12-12/bimg/shot.mjs).
func TestBorderImageChrome(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("testdata/borderimage/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, c := range []struct {
		page string
		h    int
	}{{"page", 360}, {"gradients", 220}, {"fractions", 220}, {"radial", 220}, {"scaled", 280}, {"whole", 280}} {
		t.Run(c.page, func(t *testing.T) {
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: c.h}, map[string]string{"/": read(c.page + ".html"), "/nine.png": read("nine.png"), "/tile.png": read("tile.png")})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/borderimage/"+c.page+".png", nil); d != "" {
				t.Error(d)
			}
		})
	}
}
