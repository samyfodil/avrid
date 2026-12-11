package browser

import (
	"context"
	"os"
	"testing"
)

// TestColorHintsChrome checks gradients with color hints against Chrome
// 143's pixels (zz_loc/hints/rec.mjs): linear, radial, conic and
// repeating ones, hints near either stop, on one, halfway, in lengths and
// calc(), between translucent colors, and in each interpolation space,
// hues going the longer way and a modern color mixed in legacy sRGB.
func TestColorHintsChrome(t *testing.T) {
	for _, name := range []string{"basic", "spaces"} {
		t.Run(name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/hints/" + name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": string(page)})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/hints/"+name+".png", nil); d != "" {
				t.Error(d)
			}
		})
	}
}
