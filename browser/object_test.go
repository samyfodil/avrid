package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestObjectEmbedChrome lays out <object> and <embed> elements with and
// without data or src, type and fallback content, showing images, SVG
// and HTML documents, a plugin type Chrome has no plugin for, and URLs
// that are not found, sized by their attributes and by CSS, and compares
// their boxes and the screenshot with Chrome 143's
// (zz_loc/object/rec.mjs). In the placeholders that show their message
// (worded), Chrome antialiases the icon's edges otherwise than where the
// placeholder's document has no text, and avrid as in the latter: there
// a pixel may be a level apart.
func TestObjectEmbedChrome(t *testing.T) {
	for _, c := range []struct {
		name   string
		w, h   int
		worded []string
	}{
		{"object", 1000, 1500, []string{"o5", "o19", "o22", "o27"}},
		{"types", 1000, 1700, []string{"o11", "e4", "e6", "e16"}},
		{"plugin", 1000, 500, []string{"p1", "p3", "p5", "p8"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			want, err := os.ReadFile("testdata/object/" + c.name + ".want")
			if err != nil {
				t.Fatal(err)
			}
			b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			ctx := context.Background()
			bc, err := b.NewContext(ContextOptions{Width: c.w, Height: c.h})
			if err != nil {
				t.Fatal(err)
			}
			if err := bc.Route(ctx, Glob("http://t.test/**"), objectFile); err != nil {
				t.Fatal(err)
			}
			p, err := bc.NewPage()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Goto(ctx, "http://t.test/"+c.name+".html", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(evalString(t, p, "() => probe()", nil), "\n"))
			var near [][4]int
			if err := json.Unmarshal([]byte(evalString(t, p, `ids => JSON.stringify(ids.map(id => {
				const r = document.getElementById(id).getBoundingClientRect();
				return [r.left, r.top, r.right, r.bottom].map(Math.round);
			}))`, c.worded)), &near); err != nil {
				t.Fatal(err)
			}
			if d := nearShot(t, p, "testdata/object/"+c.name+".png", near); d != "" {
				t.Error(d)
			}
		})
	}
}

// nearShot says how p's screenshot differs from PNG file want: where a
// pixel differs but for a level of each channel inside one of the boxes
// near, or nothing.
func nearShot(t *testing.T, p *Page, want string, near [][4]int) string {
	t.Helper()
	boxes := make([]nearBox, len(near))
	for i, r := range near {
		boxes[i] = nearBox{r, 1}
	}
	return nearShotBy(t, p, want, boxes)
}

// nearBox is a box of a screenshot whose pixels may be off by up to
// levels in each channel.
type nearBox struct {
	r      [4]int
	levels uint8
}

// nearShotBy is nearShot for boxes that each allow their own levels.
func nearShotBy(t *testing.T, p *Page, want string, near []nearBox) string {
	t.Helper()
	got, err := p.Screenshot(context.Background(), ScreenshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return nearPNG(t, got, want, near)
}

// nearPNG is nearShotBy for the PNG got.
func nearPNG(t *testing.T, got []byte, want string, near []nearBox) string {
	t.Helper()
	w, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	gi, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	wi, err := png.Decode(bytes.NewReader(w))
	if err != nil {
		t.Fatal(err)
	}
	g, wr := rgba(gi), rgba(wi)
	if g.Rect.Size() != wr.Rect.Size() {
		return fmt.Sprintf("%s: %v, want %v", want, g.Rect.Size(), wr.Rect.Size())
	}
	allowed := func(x, y int) uint8 {
		for _, b := range near {
			if r := b.r; x >= r[0] && x < r[2] && y >= r[1] && y < r[3] {
				return b.levels
			}
		}
		return 0
	}
	for y := range g.Rect.Dy() {
		for x := range g.Rect.Dx() {
			a, b := g.RGBAAt(x, y), wr.RGBAAt(x, y)
			if a == b {
				continue
			}
			n := allowed(x, y)
			level := func(u, v uint8) bool { return u-v <= n || v-u <= n }
			if n > 0 && level(a.R, b.R) && level(a.G, b.G) && level(a.B, b.B) && a.A == b.A {
				continue
			}
			return fmt.Sprintf("%s: at %d,%d %v, want %v", want, x, y, a, b)
		}
	}
	return ""
}

// objectFile answers with the file of testdata/object the URL names, a
// name without an extension naming its .png or .html file, or with a
// 404 page.
func objectFile(r *Route) {
	name := filepath.Join("testdata/object", strings.TrimPrefix(r.Request().URL[len("http://t.test"):], "/"))
	if filepath.Ext(name) == "" {
		for _, ext := range []string{".png", ".html"} {
			if _, err := os.Stat(name + ext); err == nil {
				name += ext
				break
			}
		}
	}
	types := map[string]string{".html": "text/html", ".png": "image/png", ".svg": "image/svg+xml"}
	b, err := os.ReadFile(name)
	if err != nil {
		r.Fulfill(FulfillOptions{Status: 404, ContentType: "text/html", Body: []byte("<!doctype html><p>not found")})
		return
	}
	r.Fulfill(FulfillOptions{ContentType: types[filepath.Ext(name)], Body: b})
}
