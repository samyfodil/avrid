package page

import (
	"image/png"
	"os"
	"testing"
)

// TestBarsOverPositioned checks that a box's scroll bars are drawn over the
// positioned boxes it scrolls, sticky and relative, as Chrome 143 draws
// them.
func TestBarsOverPositioned(t *testing.T) {
	src, err := os.ReadFile("testdata/sticky-table/blockbar.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/sticky-table/blockbar.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	p := openScrolled(t, string(src), 800, 600)
	p.ElementByID("box").ScrollBoxTo(0, 100)
	if n, first := unlikePixels(viewport(p), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, first)
	}
}
