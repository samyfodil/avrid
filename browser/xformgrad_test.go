package browser

import (
	"context"
	"os"
	"testing"
)

// TestTransformedGradientChrome checks gradients drawn under transforms
// against Chrome 143's pixels (zz_loc/xgrad/rec_test.mjs): linear, radial
// and conic gradients with hard stops, rotated, scaled, skewed and turned
// by matrices, in rounded boxes, and plain fills and single-color
// gradients beside them, which Chrome draws with the same edges.
func TestTransformedGradientChrome(t *testing.T) {
	for _, name := range []string{"turned", "edges", "skewed"} {
		t.Run(name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/xformgrad/" + name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": string(page)})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/xformgrad/"+name+".png", nil); d != "" {
				t.Error(d)
			}
		})
	}
}
