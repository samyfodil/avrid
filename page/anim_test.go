package page

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path"
	"slices"
	"testing"
	"time"
)

// TestAnimatedImagesChrome renders pages of animated GIF, APNG and WebP
// images, as img elements, backgrounds, tiled or not, border images and
// list markers, at every frame of 60 Hz from the first that draws them,
// and checks each against Chrome 143's: the last frame stays once the
// plays end, a frame disposed of to the previous canvas gives it back,
// frames blended over the canvas blend as Blink and Skia blend them, an
// APNG whose IDAT image is not a frame starts at its first frame,
// delays of 10 ms or less last 100 ms, as they do with no graphic
// control extension, a GIF's canvas grows to fit its first frame and
// later frames are cut to it, and images drawn scaled show each frame
// scaled. Chrome's frames come from chrome-headless-shell 143 run with
// --enable-begin-frame-control, each begun by
// HeadlessExperimental.beginFrame at k/60 s past the first and
// screenshot; testdata/anim/name.png stacks the w×h top left of those
// unlike the frame before, which begin at the frames starts lists.
// Where ks lists the frames, only those begin: an animation behind at
// the end of its first play starts again, and one over 5 minutes behind
// stays on its frame, as cc's ImageAnimationController has them.
func TestAnimatedImagesChrome(t *testing.T) {
	for _, c := range []struct {
		name       string
		w, h, n    int
		starts, ks []int
	}{
		{"gif", 280, 30, 110, []int{0, 6, 12, 13, 24, 30, 36, 43, 45, 49, 55, 56, 57, 75, 86, 92, 98, 99}, nil},
		{"apng", 200, 30, 140, []int{0, 12, 15, 21, 30, 39, 45, 57, 60, 66, 72, 75, 81, 84, 90, 99, 105, 120, 135}, nil},
		{"border", 100, 40, 110, []int{0, 6, 12, 13, 30, 43, 45, 49, 55, 56, 57, 75, 86, 92, 98, 99}, nil},
		{"edges", 50, 40, 140, []int{0, 9, 16, 31, 37, 49, 58, 65, 80, 86, 98, 107, 114, 129, 135}, nil},
		{"scaled", 200, 60, 140, []int{0, 12, 21, 24, 30, 36, 39, 45, 57, 60, 66, 72, 75, 81, 84, 99, 105}, nil},
		{"jumps", 90, 30, 0, []int{0, 6, 12, 40, 90, 120, 200, 230, 21730, 21760},
			[]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 40, 90, 91, 120, 200, 201, 230, 21700, 21701, 21706, 21730, 21731, 21760}},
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
			p, err := Open(src, Options{Width: 800, Height: 600, MinHeight: 600, BaseURL: "http://x/", Resources: res})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			// A page that is not live draws the first frame.
			first, err := Load(src, Options{Width: 800, Height: 600, MinHeight: 600, BaseURL: "http://x/", Resources: res})
			if err != nil {
				t.Fatal(err)
			}
			defer first.Close()
			if n, at := unlikePixels(first.Image(), strip.(interface {
				SubImage(image.Rectangle) image.Image
			}).SubImage(image.Rect(0, 0, c.w, c.h))); n > 0 {
				t.Errorf("first frame: %d pixels unlike Chrome's, first at %v", n, at)
			}
			ks := c.ks
			for k := range c.n {
				ks = append(ks, k)
			}
			row := 0
			for _, k := range ks {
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

// TestAnimatedImageRepaint paints again, for an animated image's next
// frame, only the bands the image covers, and stops rendering once its
// plays end.
func TestAnimatedImageRepaint(t *testing.T) {
	res := func(u string, _ Kind) ([]byte, error) { return os.ReadFile("testdata/anim/" + path.Base(u)) }
	p, err := Open([]byte(`<!doctype html><body style="margin: 0"><div style="height: 300px"></div><img src=loops.gif>`),
		Options{Width: 200, Height: 400, BaseURL: "http://x/", Resources: res})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.Image()
	before := slices.Clone(p.painted)
	p.SetTime(200 * time.Millisecond)
	if !p.Dirty() {
		t.Fatal("not dirty at the next frame")
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.Image()
	var bands []int
	for b, n := range p.painted {
		if n != before[b] {
			bands = append(bands, b)
		}
	}
	// The image's rows, 300 to 330, are in bands 9 and 10.
	if !slices.Equal(bands, []int{9, 10}) {
		t.Errorf("bands painted again %v, want [9 10]", bands)
	}
	for k := 13; k <= 120; k++ {
		p.SetTime(time.Duration(k) * time.Second / 60)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
	}
	if p.Animating() {
		t.Error("animating after the plays end")
	}
}

// TestAnimatedImageHidden renders no frames for an animated image that
// loops for ever once it is out of view or gone.
func TestAnimatedImageHidden(t *testing.T) {
	res := func(u string, _ Kind) ([]byte, error) { return os.ReadFile("testdata/anim/" + path.Base(u)) }
	p, err := Open([]byte(`<!doctype html><body style="margin: 0"><img id=a src=clamp.gif>`),
		Options{Width: 200, Height: 100, BaseURL: "http://x/", Resources: res})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	a := p.ElementByID("a")
	for _, c := range []struct {
		style     string
		animating bool
	}{{"", true}, {"margin-top: 100px", false}, {"margin-top: 70px", true}, {"display: none", false}} {
		a.SetAttr("style", c.style)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if p.Animating() != c.animating {
			t.Errorf("style %q: animating %v", c.style, p.Animating())
		}
	}
}

// TestAnimatedImageMemory plays an animated GIF of 60 different frames
// over and over and checks that the page's memory grows by far less than
// its frames would take, and not at all once it has played through: no
// frame but the one shown is kept decoded.
func TestAnimatedImageMemory(t *testing.T) {
	pal := color.Palette{color.Black, color.White, color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}, color.Transparent}
	g := &gif.GIF{}
	for i := range 60 {
		im := image.NewPaletted(image.Rect(0, 0, 300, 200), pal)
		for j := range im.Pix {
			im.Pix[j] = uint8((j/7 + i*3) % len(pal))
		}
		g.Image = append(g.Image, im)
		g.Delay = append(g.Delay, 2)
		g.Disposal = append(g.Disposal, byte(1+i%3))
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	p, err := Open([]byte(`<!doctype html><img src=a.gif>`), Options{Width: 400, Height: 300, BaseURL: "http://x/",
		Resources: func(string, Kind) ([]byte, error) { return b.Bytes(), nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var first, size uint64
	for k := range 200 {
		p.SetTime(time.Duration(k) * time.Second / 60)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		p.Image()
		switch k {
		case 0:
			first = p.mem.Size()
		case 100:
			size = p.mem.Size()
		}
	}
	// A frame's canvas is 301×201 pixels, under 256 KB.
	if got := p.mem.Size(); got != size || got-first > 4<<20 {
		t.Errorf("page memory grew from %d to %d bytes, then to %d", first, size, got)
	}
}
