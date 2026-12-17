package page

import (
	"image"
	"image/png"
	"os"
	"testing"

	"github.com/samyfodil/avrid/internal/refcpu"
)

// TestMixBlendModeChrome draws boxes with every mix-blend-mode, opaque and
// translucent, over opaque and translucent backdrops: gradients, images
// scaled and not, and text, nested in one another, in isolated groups,
// faded, inline, in SVG and on a page whose root they blend into, and
// checks them against Chrome's pixels, the text grayscale where Chrome
// loses LCD text in the layers it saves. The modes Skia blends with the
// CPU's estimate of a reciprocal are compared only on a CPU that gives the
// Intel one.
func TestMixBlendModeChrome(t *testing.T) {
	for _, c := range []struct {
		name string
		rcp  []image.Rectangle // what color-dodge, color-burn, hue, saturation, color and luminosity draw
	}{
		{"modes", []image.Rectangle{image.Rect(450, 0, 630, 80), image.Rect(270, 90, 630, 170)}},
		{"images", []image.Rectangle{image.Rect(240, 0, 320, 280), image.Rect(480, 0, 640, 280)}},
		{"text", []image.Rectangle{image.Rect(400, 30, 800, 60), image.Rect(400, 70, 800, 140)}},
		{"groups", []image.Rectangle{image.Rect(160, 0, 800, 150), image.Rect(490, 160, 530, 200)}},
		{"inline", []image.Rectangle{image.Rect(0, 60, 800, 100), image.Rect(0, 130, 800, 170)}},
		{"svg", []image.Rectangle{image.Rect(150, 110, 300, 190)}},
	} {
		src, err := os.ReadFile("testdata/blend/" + c.name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open("testdata/blend/" + c.name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		p, err := Load(src, Options{Width: 800, Height: 600, MinHeight: 600, Resources: goldenResources("testdata/blend")})
		if err != nil {
			t.Fatal(err)
		}
		got := p.Image()
		if !refcpu.IntelRcp() {
			for _, r := range c.rcp {
				for y := r.Min.Y; y < r.Max.Y; y++ {
					for x := r.Min.X; x < r.Max.X; x++ {
						r, g, b, _ := want.At(x, y).RGBA()
						got.Pix[got.PixOffset(x, y)], got.Pix[got.PixOffset(x, y)+1], got.Pix[got.PixOffset(x, y)+2] = uint8(r>>8), uint8(g>>8), uint8(b>>8)
					}
				}
			}
		}
		if n, at := unlikePixels(got, want); n > 0 {
			t.Errorf("%s: %d pixels unlike Chrome's, first at %v", c.name, n, at)
		}
		p.Close()
	}
}
