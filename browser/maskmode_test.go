package browser

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestMaskModeChrome checks masks by SVG mask elements and mask-mode
// against Chrome 143 (zz_loc/maskmode/rec2.mjs): boxes and SVG shapes
// masked by a mask element, by its luminance or its alpha as mask-type
// and mask-mode say, and the computed mask values of url() references
// and layers; a box whose mask names no mask element is hidden, an SVG
// shape's drawn. A box's mask is scaled by its luminance stored to 8 bits
// (zz_loc/wf-2026-12-12/mask/rec.mjs): mask elements of flat colors and
// gradients, which Chrome dithers in a layer from the box's corner. Mask
// image layers each have their own origin, clip and mode, and one may
// name a mask element, drawn in its positioning area; mask-composite
// draws a layer over those below with its blend mode, over all the box.
func TestMaskModeChrome(t *testing.T) {
	pages := map[string]string{}
	for _, name := range []string{"page", "lum", "layers", "composite", "missing", "computed"} {
		b, err := os.ReadFile("testdata/maskmode/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		pages["/"+name] = string(b)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 200}, pages)
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/page", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if d := nearShot(t, p, "testdata/maskmode/page.png", nil); d != "" {
		t.Error(d)
	}
	if _, err := p.Goto(ctx, srv.URL+"/lum", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	// The boxes masked by mask elements filled with SVG gradients are
	// 1 level off in places.
	if d := nearShot(t, p, "testdata/maskmode/lum.png", [][4]int{{13, 165, 77, 195}, {85, 163, 235, 196}}); d != "" {
		t.Error(d)
	}
	if _, err := p.Goto(ctx, srv.URL+"/layers", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if d := nearShot(t, p, "testdata/maskmode/layers.png", nil); d != "" {
		t.Error(d)
	}
	if _, err := p.Goto(ctx, srv.URL+"/composite", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if d := nearShot(t, p, "testdata/maskmode/composite.png", nil); d != "" {
		t.Error(d)
	}
	if _, err := p.Goto(ctx, srv.URL+"/missing", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if d := nearShot(t, p, "testdata/maskmode/missing.png", nil); d != "" {
		t.Error(d)
	}
	if _, err := p.Goto(ctx, srv.URL+"/computed", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/maskmode/computed.want")
	if err != nil {
		t.Fatal(err)
	}
	got := evalString(t, p, "() => document.getElementById('out').textContent", nil)
	gl, wl := strings.Split(got, "\n"), strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	if len(gl) != len(wl) {
		t.Fatalf("got %d lines, want %d:\n%s", len(gl), len(wl), got)
	}
	for i := range wl {
		if gl[i] != wl[i] {
			t.Errorf("\n got %s\nwant %s", gl[i], wl[i])
		}
	}
}
