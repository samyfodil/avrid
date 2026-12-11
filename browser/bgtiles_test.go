package browser

import (
	"context"
	"os"
	"testing"
)

// TestBackgroundTilesChrome checks gradient backgrounds against Chrome
// 143's pixels (zz_loc/bgtiles/rec.mjs): tiles of fractional sizes at
// fractional positions, repeated, spaced and rounded each way, with
// percentage sizes and edge offsets; one tile of a fractional size, its
// last column and row partly covered; a repeated tile whose size is
// within half a pixel of the box's; tiles in rounded corners and under
// borders; repeating gradients; and spacing that leaves room for only
// one tile, which is then not repeated. It checks an image's tiles too
// (zz_loc/bgimg/rec.mjs), spaced and rounded each way, at their natural
// size and scaled, in a rounded padding box and centered.
func TestBackgroundTilesChrome(t *testing.T) {
	for _, c := range []struct {
		page string
		h    int
	}{{"fractions", 220}, {"more", 280}, {"images", 280}} {
		t.Run(c.page, func(t *testing.T) {
			page, err := os.ReadFile("testdata/bgtiles/" + c.page + ".html")
			if err != nil {
				t.Fatal(err)
			}
			tile, err := os.ReadFile("testdata/bgtiles/tile.png")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: c.h}, map[string]string{"/": string(page), "/tile.png": string(tile)})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/bgtiles/"+c.page+".png", nil); d != "" {
				t.Error(d)
			}
		})
	}
}
