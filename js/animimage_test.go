package js

import (
	"image"
	"image/png"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestAnimatedImageChrome runs pages of animated GIFs and checks every
// frame at 60 Hz against Chrome 143's. In testdata/animimage.html they
// show in img elements, a background and a list marker while animation
// frames draw them on canvases, as images and as image bitmaps, and one
// is added to the page later: canvases and image bitmaps draw the first
// frame whatever the image shows, and an image starts animating at the
// frame that first draws it. In testdata/animmove.html images move out
// of the viewport and back: one out of view does not animate, and
// catches up when it comes back, starting again if it is behind at the
// end of its first play; in testdata/animclip.html they move out of the
// boxes that clip them instead. In testdata/animframe.html they are in
// an about:blank frame's document, and one moves out of the frame's
// viewport and back. Chrome's frames come from chrome-headless-shell
// 143 run with --enable-begin-frame-control, each begun by
// HeadlessExperimental.beginFrame at k/60 s past the first and
// screenshot; testdata/name.png stacks the w×h top left of those unlike
// the frame before, which begin at the frames starts lists.
func TestAnimatedImageChrome(t *testing.T) {
	for _, c := range []struct {
		name   string
		w, h   int
		starts []int
	}{
		{"animimage", 350, 30, []int{0, 5, 6, 12, 13, 24, 30, 36, 40, 43, 45, 49, 52, 55, 56, 57, 64, 75, 76, 86, 92, 98, 99}},
		{"animmove", 90, 30, []int{0, 6, 12, 13, 20, 30, 50, 57, 70, 75, 76, 82, 83}},
		{"animclip", 90, 30, []int{0, 6, 12, 13, 20, 30, 50, 57, 70, 75, 76, 82, 83}},
		{"animframe", 100, 40, []int{0, 6, 12, 13, 20, 30, 45, 50, 56, 57, 62, 63, 75, 93, 99, 105, 106}},
	} {
		t.Run(c.name, func(t *testing.T) { animatedImage(t, c.name, c.w, c.h, c.starts) })
	}
}

func animatedImage(t *testing.T, name string, w, h int, starts []int) {
	const n = 110
	src, err := os.ReadFile("testdata/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	strip, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	r, err := Open(src, page.Options{Width: 800, Height: 600, BaseURL: "http://x/", Resources: func(u string, _ page.Kind) ([]byte, error) {
		u, _, _ = strings.Cut(u, "?")
		return os.ReadFile("../page/testdata/anim/" + path.Base(u))
	}}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	row := 0
	var at time.Duration
	for k := range n {
		next := time.Duration(k) * time.Second / 60
		r.Advance(next - at)
		at = next
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		if row+1 < len(starts) && k == starts[row+1] {
			row++
		}
		got := r.Page().Image()
		bad, first := 0, image.Point{}
		for y := range h {
			for x := range w {
				want := strip.At(x, row*h+y)
				r0, g0, b0, _ := want.RGBA()
				if c := got.RGBAAt(x, y); c.R != uint8(r0>>8) || c.G != uint8(g0>>8) || c.B != uint8(b0>>8) {
					if bad == 0 {
						first = image.Pt(x, y)
					}
					bad++
				}
			}
		}
		if bad > 0 {
			t.Errorf("frame %d: %d pixels unlike Chrome's, first at %v", k, bad, first)
		}
	}
}
