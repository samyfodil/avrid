package browser

import (
	"context"
	"os"
	"testing"
)

// TestConicGradientChrome checks conic gradients against Chrome 143's
// pixels (zz_loc/conic/rec.mjs): turning through hues, rotated and moved,
// hard stops in tiles, repeating, translucent, interpolated in oklch and
// hsl the longer way, centered off the box, with stops out of order or
// past a turn, in rounded boxes, as border images and masks.
func TestConicGradientChrome(t *testing.T) {
	for _, name := range []string{"basic", "more"} {
		t.Run(name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/conic/" + name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": string(page)})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/conic/"+name+".png", nil); d != "" {
				t.Error(d)
			}
		})
	}
}
