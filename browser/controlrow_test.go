package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"os"
	"strings"
	"testing"
)

// TestControlRowChrome lays out the rows of testdata/controlrow/
// controlrow.html, buttons, inputs, selects, checkboxes, radios, progress
// bars, meters and images shown by their alt text side by side at several
// font sizes, and boxes laid out where their content goes at fractional
// positions: atomic inlines after others, floats, flex items, block
// replaced elements, table cells, positioned and relatively positioned
// boxes and lines below them. It checks every element's box against
// Chrome 143's (zz_loc/controlrow/want.mjs): a box placed at a fraction of
// a pixel keeps it, a button-like input and an alt text are as wide as
// their text rounded up to a 64th of a pixel, a vertical-align length is
// cut to one, and a menu list's line is its font's ascent and descent, its
// line-height and that of a native push button input reset to normal.
func TestControlRowChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controlrow/controlrow.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/controlrow/controlrow.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 1400}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	v, err := p.Evaluate(ctx, "() => probe()", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(v, &got); err != nil {
		t.Fatal(err)
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}

// TestControlPaintChrome screenshots testdata/controlrow/paint.html,
// buttons and inputs after controls and inline blocks a fraction of a
// pixel wide, and relatively positioned inline boxes offset by fractions
// of a pixel, nested and with backgrounds and borders, against Chrome
// 143's (zz_loc/controlrow/paint.mjs): each is painted from where it is
// placed, its glyphs on their subpixel steps and its boxes snapped there.
func TestControlPaintChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controlrow/paint.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/controlrow/paint.png")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 200}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := p.Screenshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	w, err := png.Decode(bytes.NewReader(want))
	if err != nil {
		t.Fatal(err)
	}
	if d := differ(rgba(g), rgba(w)); d != "" {
		t.Error(d)
	}
}
