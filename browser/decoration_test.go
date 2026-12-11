package browser

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"testing"
)

// TestDecorationChrome compares text decorations with Chrome 143's, recorded
// by zz_loc/decoration/rec.mjs into testdata/decoration: lines in their
// decorating box's color across children of other colors (color.html),
// solid, double, dotted and dashed lines (styles.html),
// text-decoration-thickness (thickness.html), text-underline-offset
// (offset.html), decorations stopped at inline-blocks, inline tables,
// floats and positioned boxes (atomic.html), ink skipped around
// descenders across a text fragment (skip.html), and wavy lines of whole
// thicknesses (wavy.html).
func TestDecorationChrome(t *testing.T) {
	names := []string{"color", "styles", "thickness", "offset", "atomic", "skip", "wavy"}
	pages := map[string]string{}
	for _, n := range names {
		b, err := os.ReadFile("testdata/decoration/" + n + ".html")
		if err != nil {
			t.Fatal(err)
		}
		pages["/"+n] = string(b)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 360, Height: 300}, pages)
	ctx := context.Background()
	for _, n := range names {
		if _, err := p.Goto(ctx, srv.URL+"/"+n, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		b, err := p.Screenshot(ctx, ScreenshotOptions{})
		if err != nil {
			t.Fatal(err)
		}
		g, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.ReadFile("testdata/decoration/" + n + ".png")
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		if d := differ(rgba(g), rgba(w)); d != "" {
			t.Errorf("%s: %s", n, d)
		}
	}
}
