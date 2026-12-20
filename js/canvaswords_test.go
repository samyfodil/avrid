package js

import (
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestCanvasWordsChrome checks canvas text against Chrome 143's pixels in
// testdata/canvaswords.png: split into bidi runs and words as Blink's
// PlainTextNode splits it, no kerning pair reaches across a space, as
// Liberation Sans kerns T before one, and an LTR run in RTL text keeps
// its order.
func TestCanvasWordsChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/canvaswords.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/canvaswords.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	r, err := Open(src, page.Options{Width: 280, Height: 180, MinHeight: 180, BaseURL: "http://x/"}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	r.Advance(16 * time.Millisecond)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	got := r.Page().Image()
	n := 0
	for y := range 180 {
		for x := range 280 {
			gr, gg, gb, _ := got.At(x, y).RGBA()
			wr, wg, wb, _ := want.At(x, y).RGBA()
			if gr != wr || gg != wg || gb != wb {
				if n == 0 {
					t.Errorf("(%d,%d): got %d,%d,%d want %d,%d,%d", x, y, gr>>8, gg>>8, gb>>8, wr>>8, wg>>8, wb>>8)
				}
				n++
			}
		}
	}
	if n > 0 {
		t.Errorf("%d pixels differ", n)
	}
}
