package browser

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestControlRowChrome lays out the rows of testdata/controlrow/
// controlrow.html, buttons, inputs, selects, checkboxes and radios side by
// side at several font sizes, and boxes laid out where their content goes
// at fractional positions: atomic inlines after others, floats, flex
// items, block replaced elements, table cells and positioned boxes. It
// checks every element's box against Chrome 143's
// (zz_loc/controlrow/want.mjs): a box placed at a fraction of a pixel
// keeps it, a button-like input is as wide as its label rounded up to a
// 64th of a pixel, and a menu list's line is its font's ascent and
// descent, its line-height and that of a native push button input reset
// to normal.
func TestControlRowChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controlrow/controlrow.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/controlrow/controlrow.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 1200}, map[string]string{"/": string(src)})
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
