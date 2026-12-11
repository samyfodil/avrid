package browser

import (
	"context"
	"os"
	"testing"
)

// TestTransformedImageChrome checks images drawn under transforms against
// Chrome 143's pixels: scaled and moved by fractions of a pixel, across a
// raster tile's edge, padded, with an opacity cc folds into the image,
// scaled down far enough that cc decodes a smaller level of it, and
// turned, skewed and mapped by matrices. Four of the turned images are a
// level off at a few pixels. Boxes takes backgrounds and borders through
// the same transforms: upright, turned and stretched, rounded, padded,
// and bordered as wide all round or not. Backgrounds takes background
// images through them: repeated, one way or both, sized so cc decodes a
// smaller level, placed once at fractions of a pixel, and under an
// opacity. Rounded takes one background image over a rounded box, which
// Blink fills with the image's shader, turned, scaled, skewed and under
// an opacity; a few pixels of the turned ones are a level off, and two at
// a scaled corner two.
func TestTransformedImageChrome(t *testing.T) {
	img, err := os.ReadFile("testdata/ximg/t.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		near []nearBox
	}{
		{"scaled", nil},
		{"boxes", nil},
		{"backgrounds", nil},
		{"rounded", []nearBox{{[4]int{0, 0, 280, 93}, 1}, {[4]int{380, 0, 420, 40}, 2}, {[4]int{280, 93, 420, 190}, 1}, {[4]int{0, 190, 140, 280}, 1}}},
		{"mip", nil},
		{"turned", []nearBox{{[4]int{140, 0, 270, 100}, 1}, {[4]int{0, 100, 140, 190}, 1}, {[4]int{140, 100, 280, 190}, 1},
			{[4]int{280, 100, 420, 190}, 1}, {[4]int{0, 190, 140, 280}, 1}, {[4]int{280, 190, 420, 280}, 1}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/ximg/" + c.name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": string(page), "/t.png": string(img)})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/ximg/"+c.name+".png", c.near); d != "" {
				t.Error(d)
			}
		})
	}
}
