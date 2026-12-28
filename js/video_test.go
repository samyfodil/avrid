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
	"github.com/samyfodil/avrid/video"
)

// TestVideoChrome runs the pages of testdata/video and checks what they
// log and draw against Chrome 143's: name.chrome is what it logged,
// name.png the top left of its screenshot. In fit.html VP8 videos are
// paused where they seeked to or at their first frame, or show their
// posters: each shows the frame converted with libyuv's matrix for its
// color space, drawn into the rectangle object-fit and object-position
// give it, scaled as Chrome's compositor scales it. In canvas.html a
// video is drawn on 2D canvases, made an image bitmap and loaded into a
// WebGL texture. frames.html logs video frame callbacks and playback
// quality, and bad.html plays a clip whose sixth frame is corrupt; they
// have no screenshot. vp9.html shows VP9 from WebM and MP4: frames
// seeked to across hidden alt-ref frames, colour from the bitstream and
// the container, 4:2:2, 4:4:4, GBR, 10 and 12 bits, PQ and HLG, a stream
// that changes size between key frames, and the decode errors of 4:4:0
// and of a broken first frame. vp9mse.html plays VP9 WebM and fMP4
// through MediaSource, and alpha.html VP8 and VP9 with alpha, blended
// over the page at its size and scaled, and drawn on a canvas. av1.html
// shows AV1 from WebM and MP4 as vp9.html does VP9, with monochrome, film
// grain, superres and a stream that changes size; av1mse.html plays it
// through MediaSource, with and without colour in the container; and
// av1err.html logs what dav1d refuses as Chrome reports it: a broken
// first frame, one broken later, frames and containers over Chrome's
// size limits, and the spatial layers it outputs. h264err.html seeks in
// damaged H.264, which Chrome's FFmpeg does not conceal: slices cut short
// and bits flipped, CAVLC and CABAC, with B-frames and MBAFF, that decode
// on or fail; a slice lost, a frame dropped, a NAL unit length past its
// sample, and broken first and last frames and SEI. vp8big.html and
// h264big.html play VP8 and H.264 at and over the sizes Chrome's decoders
// take: VP8 16383 wide or tall, as large as its header codes, and over
// 8192x4352; H.264 16384 wide or tall and over 8192x4352, and past the
// bounds of FFmpeg's av_image_check_size, failing the decoder's
// initialization, the decoding, or the demuxer.
func TestVideoChrome(t *testing.T) {
	// Chrome gave the references on a machine of 20 processors. AV1's
	// and H.264's frame threads, and so the frame a stream with spatial
	// layers shows and the packet a decode error names, follow the count.
	defer func(n func() int) { video.NumCPU = n }(video.NumCPU)
	video.NumCPU = func() int { return 20 }
	for _, name := range []string{"fit", "canvas", "frames", "bad", "mse", "h264", "h264mse", "h264ts", "h264frames", "h264cont", "h264err", "vp9", "vp9mse", "alpha", "av1", "av1mse", "av1err", "vp8big", "h264big"} {
		t.Run(name, func(t *testing.T) { videoPage(t, name) })
	}
}

func videoPage(t *testing.T, name string) {
	const dir = "testdata/video"
	src, err := os.ReadFile(dir + "/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(dir + "/" + name + ".chrome")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = swServe(dir)
	r, err := Open(src, page.Options{Width: 800, Height: 600, BaseURL: "http://127.0.0.1:8792/" + name + ".html", Resources: func(u string, _ page.Kind) ([]byte, error) {
		return os.ReadFile(dir + "/" + path.Base(u))
	}}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	logged := func() []string {
		var out []string
		for _, o := range l.out {
			if strings.HasPrefix(o, "log: ") {
				out = append(out, o)
			}
		}
		return out
	}
	for i := 0; i < 1000 && len(logged()) == 0; i++ {
		r.Advance(4 * time.Millisecond)
		if i%4 == 3 {
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := strings.Join(logged(), "\n"); got != "log: "+strings.TrimSuffix(string(want), "\n") {
		t.Errorf("logged %q", l.out)
	}
	f, err := os.Open(dir + "/" + name + ".png")
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	shot, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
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
