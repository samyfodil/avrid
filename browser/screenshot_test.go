package browser

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"testing"
)

// TestScreenshotsChrome takes screenshots of testdata/shot/shot.html, of
// the viewport, the full page, clips of both and elements, and checks
// them pixel for pixel against those Chrome 143 takes for Playwright 1.58
// with its scroll bars shown, as avrid shows them.
func TestScreenshotsChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shot/shot.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Evaluate(ctx, "() => scrollTo(0, 500)", nil); err != nil {
		t.Fatal(err)
	}
	same := func(name string, got []byte) {
		t.Helper()
		g, err := png.Decode(bytes.NewReader(got))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		f, err := os.ReadFile("testdata/shot/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		if d := differ(rgba(g), rgba(w)); d != "" {
			t.Errorf("%s: %s", name, d)
		}
	}
	shot := func(name string, o ScreenshotOptions) {
		t.Helper()
		b, err := p.Screenshot(ctx, o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		same(name, b)
	}
	shot("viewport", ScreenshotOptions{})
	shot("full", ScreenshotOptions{FullPage: true})
	shot("clip", ScreenshotOptions{Clip: &Box{10.5, 20.25, 100.5, 50.5}})
	shot("fullclip", ScreenshotOptions{FullPage: true, Clip: &Box{0, 250, 120, 100}})
	if err := p.Locator("#t").Focus(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, sel string }{{"box", "#box"}, {"input", "#t"}} {
		b, err := p.Locator(c.sel).Screenshot(ctx)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		same(c.name, b)
	}
	b, err := p.Screenshot(ctx, ScreenshotOptions{FullPage: true, MaxHeight: 600, ImageOptions: ImageOptions{JPEG: true, Quality: 90}})
	if err != nil {
		t.Fatal(err)
	}
	j, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if r := j.Bounds(); r.Dx() != 385 || r.Dy() != 600 {
		t.Errorf("a full page JPEG capped at 600 px is %v, want 385x600", r)
	}
	if _, err := p.Screenshot(ctx, ScreenshotOptions{Clip: &Box{500, 0, 10, 10}}); err == nil {
		t.Error("a clip outside the viewport did not fail")
	}
}

func rgba(m image.Image) *image.RGBA {
	r := image.NewRGBA(m.Bounds())
	draw.Draw(r, r.Rect, m, m.Bounds().Min, draw.Src)
	return r
}

// differ says how got differs from want, the first pixel and how many,
// or nothing if they are the same.
func differ(got, want *image.RGBA) string {
	if got.Rect.Size() != want.Rect.Size() {
		return fmt.Sprintf("%v, want %v", got.Rect.Size(), want.Rect.Size())
	}
	n, first := 0, ""
	for y := 0; y < got.Rect.Dy(); y++ {
		for x := 0; x < got.Rect.Dx(); x++ {
			a, b := got.RGBAAt(x, y), want.RGBAAt(x, y)
			if a != b {
				if n == 0 {
					first = fmt.Sprintf("at %d,%d %v, want %v", x, y, a, b)
				}
				n++
			}
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d pixels differ, first %s", n, first)
}
