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

// TestVideoChrome draws the VP8 videos of testdata/video, each paused
// where it seeked to or at its first frame, or showing its poster, and
// checks their sizes and pixels against Chrome 143's: the frame each
// shows, converted with libyuv's matrix for its color space, drawn into
// the rectangle object-fit and object-position give it, scaled as Chrome's
// compositor scales it. testdata/video.png is the top left of Chrome's
// screenshot, testdata/video.chrome what the page logged.
func TestVideoChrome(t *testing.T) {
	const dir = "testdata/video"
	src, err := os.ReadFile(dir + "/index.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/video.chrome")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/video.png")
	if err != nil {
		t.Fatal(err)
	}
	shot, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = swServe(dir)
	r, err := Open(src, page.Options{Width: 800, Height: 600, BaseURL: "http://127.0.0.1:8792/index.html", Resources: func(u string, _ page.Kind) ([]byte, error) {
		return os.ReadFile(dir + "/" + path.Base(u))
	}}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < 1000 && len(l.out) == 0; i++ {
		r.Advance(4 * time.Millisecond)
		if i%4 == 3 {
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := strings.Join(l.out, "\n"); got != "log: "+strings.TrimSuffix(string(want), "\n") {
		t.Fatalf("logged %q", l.out)
	}
	img := r.Page().Image()
	b := shot.Bounds()
	n, first := 0, image.Point{}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			wr, wg, wb, _ := shot.At(x, y).RGBA()
			c := img.RGBAAt(x, y)
			if uint8(wr>>8) != c.R || uint8(wg>>8) != c.G || uint8(wb>>8) != c.B {
				if n == 0 {
					first = image.Pt(x, y)
				}
				n++
			}
		}
	}
	if n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, first)
	}
}
