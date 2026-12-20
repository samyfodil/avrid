package page

import (
	"image/png"
	"os"
	"path"
	"testing"
)

// TestBgBlendChrome draws backgrounds with background-blend-mode against
// Chrome 143's screenshot of testdata/shapes/bgblend.html: each mode,
// gradients and an image over a color, lists, a mode with no color under
// it, rounded corners, content-box clips, opacity and a transform.
func TestBgBlendChrome(t *testing.T) { bgBlendChrome(t, "bgblend") }

// TestBgBlendRootChrome draws the root's background with blend modes and a
// translucent color, which Blink blends in a layer of their own over the
// canvas's base color, and a translucent box over it.
func TestBgBlendRootChrome(t *testing.T) { bgBlendChrome(t, "bgblendroot") }

func bgBlendChrome(t *testing.T, name string) {
	src, err := os.ReadFile("testdata/shapes/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 280, Height: 180, MinHeight: 180, BaseURL: "http://x/",
		Resources: func(u string, _ Kind) ([]byte, error) { return os.ReadFile("testdata/shapes/" + path.Base(u)) }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f, err := os.Open("testdata/shapes/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}
