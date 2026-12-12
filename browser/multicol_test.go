package browser

import (
	"context"
	"os"
	"testing"
)

// TestMulticolFragmentsChrome checks boxes broken across columns against
// Chrome 143's pixels (zz_loc/multicol/rec.mjs). Height breaks a box's
// own height, from height, min-height and aspect-ratio, anywhere but in
// its bottom padding and border, which go to a column whole: in balanced
// columns and filled ones, around lines, in a box broken across columns
// itself, and at fractions of a pixel. Decor paints each piece of a box as
// a fragment of its own: rounded corners square where it breaks, an
// outline around each piece, shadows cut off at the breaks, and an image
// placed on the whole box.
func TestMulticolFragmentsChrome(t *testing.T) {
	for _, c := range []struct {
		page string
		w, h int
	}{{"height", 420, 600}, {"nested", 420, 600}, {"decor", 420, 600}} {
		t.Run(c.page, func(t *testing.T) {
			page, err := os.ReadFile("testdata/multicol/" + c.page + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: c.w, Height: c.h}, map[string]string{"/": string(page)})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/multicol/"+c.page+".png", nil); d != "" {
				t.Error(d)
			}
		})
	}
}
