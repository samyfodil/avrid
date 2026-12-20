package browser

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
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

// straightPix is m's pixels as straight, not premultiplied, RGBA bytes,
// in an RGBA image for differ: as a PNG holds them.
func straightPix(m image.Image) *image.RGBA {
	n := image.NewNRGBA(m.Bounds())
	draw.Draw(n, n.Rect, m, m.Bounds().Min, draw.Src)
	return &image.RGBA{Pix: n.Pix, Stride: n.Stride, Rect: n.Rect}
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

// TestScreenshotOptionsChrome checks Playwright's mask, maskColor, style
// and omitBackground options against what Playwright 1.58 takes of Chrome
// 143, and that the page is as it was after.
func TestScreenshotOptionsChrome(t *testing.T) {
	ctx := context.Background()
	load := func(name string) *Page {
		src, err := os.ReadFile("testdata/shot/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": string(src)})
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		return p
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
		if d := differ(straightPix(g), straightPix(w)); d != "" {
			t.Errorf("%s: %s", name, d)
		}
	}
	// after checks what the page has after a shot: an animation played
	// again from the start is running in its first second, as frames may
	// tick before the check runs.
	after := func(name string, p *Page, want string) {
		t.Helper()
		if got := evalString(t, p, `() => document.documentElement.children.length + ' ' + document.getAnimations().map(a => a.playState + ':' + (a.playState == 'running' ? Math.floor(a.currentTime / 1000) : Math.round(a.currentTime))).join() + ' ' + scrollY`, nil); got != want {
			// The scroll events seen tell a scroll undone from none made; a
			// crash page tells why the page crashed.
			seen := evalString(t, p, `() => 'scroll height ' + document.scrollingElement.scrollHeight + ', viewport ' + innerHeight + ', scrolled to [' + window.scrolls + ']' + (document.title == 'Aw, Snap!' ? ', crashed: ' + document.querySelector('pre').textContent : '')`, nil)
			t.Errorf("%s: after, %s, want %s (%s)", name, got, want, seen)
		}
	}
	for _, c := range []struct {
		name  string
		shot  func(p *Page) ([]byte, error)
		after string
	}{
		{"mask", func(p *Page) ([]byte, error) {
			return p.Screenshot(ctx, ScreenshotOptions{ImageOptions: ImageOptions{Mask: []*Locator{p.Locator("#a"), p.Locator(".b"), p.Locator("#c")}}})
		}, "2  0"},
		{"maskcolor", func(p *Page) ([]byte, error) {
			return p.Screenshot(ctx, ScreenshotOptions{ImageOptions: ImageOptions{Mask: []*Locator{p.Locator("#a"), p.Locator("#c")}, MaskColor: "rgba(0,128,255,0.5)"}})
		}, "2  0"},
		{"style", func(p *Page) ([]byte, error) {
			return p.Screenshot(ctx, ScreenshotOptions{ImageOptions: ImageOptions{Style: "#a{visibility:hidden} p{color:red}"}})
		}, "2  0"},
		{"maskfull", func(p *Page) ([]byte, error) {
			return p.Screenshot(ctx, ScreenshotOptions{FullPage: true, ImageOptions: ImageOptions{Mask: []*Locator{p.Locator("#a"), p.Locator("#tall")}}})
		}, "2  0"},
		{"maskel", func(p *Page) ([]byte, error) {
			return p.Locator("body").Screenshot(ctx, ImageOptions{Mask: []*Locator{p.Locator("#a"), p.Locator("#c")}})
		}, "2  16"},
		{"omit", func(p *Page) ([]byte, error) {
			return p.Screenshot(ctx, ScreenshotOptions{ImageOptions: ImageOptions{OmitBackground: true}})
		}, "2  0"},
		{"omitfull", func(p *Page) ([]byte, error) {
			return p.Screenshot(ctx, ScreenshotOptions{FullPage: true, ImageOptions: ImageOptions{OmitBackground: true}})
		}, "2  0"},
		{"omitel", func(p *Page) ([]byte, error) {
			return p.Locator("#c").Screenshot(ctx, ImageOptions{OmitBackground: true})
		}, "2  0"},
	} {
		p := load("opts")
		if _, err := p.Evaluate(ctx, `() => { window.scrolls = []; addEventListener('scroll', () => scrolls.push(scrollY)) }`, nil); err != nil {
			t.Fatal(err)
		}
		b, err := c.shot(p)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		same("opts-"+c.name, b)
		after(c.name, p, c.after)
	}
	// A background of the page's own shows as it is over nothing, and the
	// page is white again after.
	for _, name := range []string{"omit-tbg", "omit-body", "omit-dark"} {
		p := load(name)
		b, err := p.Screenshot(ctx, ScreenshotOptions{ImageOptions: ImageOptions{OmitBackground: true}})
		if err != nil {
			t.Fatal(err)
		}
		same(name, b)
	}
	// A full-page shot of a scrolled page shows what boxes fixed in the
	// viewport draw above and left of it, as far as it is scrolled: a
	// mask over what it is scrolled past too.
	for _, c := range []struct {
		name string
		mask []string
	}{{"fixedabove-full", nil}, {"fixedabove-mask", []string{"#t"}}} {
		fp := load("fixedabove")
		evalString(t, fp, `() => { scrollTo(50, 200); return '' }`, nil)
		var ls []*Locator
		for _, m := range c.mask {
			ls = append(ls, fp.Locator(m))
		}
		b, err := fp.Screenshot(ctx, ScreenshotOptions{FullPage: true, ImageOptions: ImageOptions{Mask: ls}})
		if err != nil {
			t.Fatal(err)
		}
		same(c.name, b)
	}
	// With animations disabled, the CSS animations and transitions that
	// end are finished and the rest cancelled, then played again after.
	ap := load("anim")
	if _, err := ap.WaitForFunction(ctx, `() => document.getElementById('tr').getAnimations().length > 0`, nil); err != nil {
		t.Fatal(err)
	}
	b, err := ap.Screenshot(ctx, ScreenshotOptions{ImageOptions: ImageOptions{DisableAnimations: true}})
	if err != nil {
		t.Fatal(err)
	}
	same("anim", b)
	after("anim", ap, "2 running:0,finished:20000 0")
	p := load("opts")
	if _, err := p.Screenshot(ctx, ScreenshotOptions{ImageOptions: ImageOptions{OmitBackground: true}}); err != nil {
		t.Fatal(err)
	}
	b, err = p.Screenshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := png.Decode(bytes.NewReader(b)); err != nil || rgba(m).RGBAAt(300, 250) != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("after a shot that omits the background, the page is not white: %v", err)
	}
	b, err = p.Screenshot(ctx, ScreenshotOptions{ImageOptions: ImageOptions{OmitBackground: true, JPEG: true, Quality: 100}})
	if err != nil {
		t.Fatal(err)
	}
	if m, err := jpeg.Decode(bytes.NewReader(b)); err != nil || m.At(300, 250).(color.YCbCr).Y < 250 {
		t.Errorf("a JPEG that omits the background is not white where the page has none: %v", err)
	}
}
