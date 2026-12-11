package browser

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"testing"
)

// TestCollapsedBorderStylesChrome checks testdata/collapsestyle/page.html
// pixel for pixel against Chrome 143's screenshot (zz_loc/tblinset/rec.mjs):
// collapsed inset and outset borders drawn as ridge and groove, and
// ranked as those styles too, so inset beats outset, and inset against
// ridge, or outset against groove, of the same width is a tie, both where
// edges meet and at the joints between them.
func TestCollapsedBorderStylesChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/collapsestyle/page.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 200}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	shot, err := p.Screenshot(ctx, ScreenshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	g, err := png.Decode(bytes.NewReader(shot))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.ReadFile("testdata/collapsestyle/page.png")
	if err != nil {
		t.Fatal(err)
	}
	w, err := png.Decode(bytes.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	if d := differ(rgba(g), rgba(w)); d != "" {
		t.Error(d)
		if dir := os.Getenv("AVRID_SHOTS"); dir != "" {
			os.WriteFile(dir+"/collapsestyle.png", shot, 0o644)
		}
	}
}
