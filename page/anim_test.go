package page

import (
	"image"
	"image/png"
	"os"
	"path"
	"testing"
	"time"
)

// TestAnimatedImagesChrome renders pages of animated GIF, APNG and WebP
// images, as img elements, backgrounds and list markers, at every frame
// of 60 Hz from the first that draws them, and checks each against
// Chrome 143's: the last frame stays once the plays end, a frame disposed
// of to the previous canvas gives it back, frames blended over the
// canvas blend as Blink and Skia blend them, an APNG whose IDAT image is
// not a frame starts at its first frame, and delays of 10 ms or less
// last 100 ms. Chrome's frames come from chrome-headless-shell 143 run with
// --enable-begin-frame-control, each begun by
// HeadlessExperimental.beginFrame at k/60 s past the first and
// screenshot; testdata/anim/name.png stacks the w×h top left of those
// unlike the frame before, which begin at the frames starts lists.
func TestAnimatedImagesChrome(t *testing.T) {
	for _, c := range []struct {
		name    string
		w, h, n int
		starts  []int
	}{
		{"gif", 280, 30, 110, []int{0, 6, 12, 13, 24, 30, 36, 43, 45, 49, 55, 56, 57, 75, 86, 92, 98, 99}},
		{"apng", 200, 30, 140, []int{0, 12, 15, 21, 30, 39, 45, 57, 60, 66, 72, 75, 81, 84, 90, 99, 105, 120, 135}},
	} {
		t.Run(c.name, func(t *testing.T) {
			src, err := os.ReadFile("testdata/anim/" + c.name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Open("testdata/anim/" + c.name + ".png")
			if err != nil {
				t.Fatal(err)
			}
			strip, err := png.Decode(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			res := func(u string, _ Kind) ([]byte, error) { return os.ReadFile("testdata/anim/" + path.Base(u)) }
			p, err := Open(src, Options{Width: 800, Height: 600, BaseURL: "http://x/", Resources: res})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			row := 0
			for k := range c.n {
				p.SetTime(time.Duration(k) * time.Second / 60)
				if err := p.Render(); err != nil {
					t.Fatal(err)
				}
				if row+1 < len(c.starts) && k == c.starts[row+1] {
					row++
				}
				want := strip.(interface {
					SubImage(image.Rectangle) image.Image
				}).SubImage(image.Rect(0, row*c.h, c.w, (row+1)*c.h))
				if n, at := unlikePixels(p.Image(), want); n > 0 {
					t.Errorf("frame %d: %d pixels unlike Chrome's, first at %v", k, n, at)
				}
			}
		})
	}
}
