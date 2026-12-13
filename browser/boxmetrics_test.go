package browser

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestBoxMetricsChrome checks the rects and the offset, client and scroll
// sizes of the boxes in testdata/boxmetrics, read by read.js, against
// Chrome 143's (zz_loc/tblgeo/want.mjs): tables whose box holds their
// captions and whose client size is that box, rows and groups with and
// without backgrounds, tables and cells in the collapsing border model,
// measured by half their edges, boxes that do not scroll their overflow,
// whose scroll size takes in what overflows them, and scroll containers,
// block, flex and grid, which scroll their content's boxes and lines
// where they overflow, and their in-flow content with their padding after
// it (scrollers, with Chrome's scroll bars shown); boxes that do not
// scroll grown down over the line boxes overflowing them, but those of a
// lone <br> and where relative offsets move their text (lines); and
// inline-level flex and grid scroll containers, and scroll containers
// aligned as flex and grid items, by their content's baseline kept within
// their border boxes (baselines).
func TestBoxMetricsChrome(t *testing.T) {
	read, err := os.ReadFile("testdata/boxmetrics/read.js")
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, name := range []string{"tables", "collapsed", "overflow", "scrollers", "lines", "baselines"} {
		b, err := os.ReadFile("testdata/boxmetrics/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		pages["/"+name] = string(b)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 400}, pages)
	for _, name := range []string{"tables", "collapsed", "overflow", "scrollers", "lines", "baselines"} {
		want, err := os.ReadFile("testdata/boxmetrics/" + name + ".want")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Goto(context.Background(), srv.URL+"/"+name, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		got := evalString(t, p, "() => "+strings.TrimSpace(string(read)), nil)
		gl, wl := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		if len(gl) != len(wl) {
			t.Errorf("%s: got %d lines, want %d:\n%s", name, len(gl), len(wl), got)
			continue
		}
		for i := range wl {
			if gl[i] != wl[i] {
				t.Errorf("%s:\n got %s\nwant %s", name, gl[i], wl[i])
			}
		}
	}
}

// TestBoxScriptsChrome checks pages against what Chrome 143 answers to
// a script of their own, each of testdata/boxmetrics/<name>.{html,js,want}:
// scroll containers that scroll from their bottom or right, their
// scrollTop or scrollLeft counting below 0, flex containers reversed or
// wrapped in reverse, whose overflow on the other side is out of reach,
// and scrollIntoView, scrollBy, scrollTo and scroll in them (reversed);
// <br>, laid out as a line break in the text around it, with the metrics
// of the box it is in, whatever display, position or float it computes
// to (breaks); the space left in a grid container shared out to its auto
// tracks in 64ths of a pixel (tracks); a grid's runs of text aligned by
// its align-items and justify-items (gridtext); and the indexed
// properties of DOMTokenList (tokens).
func TestBoxScriptsChrome(t *testing.T) {
	for _, name := range []string{"reversed", "breaks", "tracks", "gridtext", "tokens"} {
		t.Run(name, func(t *testing.T) {
			read := func(ext string) string {
				b, err := os.ReadFile("testdata/boxmetrics/" + name + ext)
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			page, script, want := read(".html"), read(".js"), read(".want")
			p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 400}, map[string]string{"/": page})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			got := evalString(t, p, "() => "+strings.TrimSpace(script), nil)
			gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
			if len(gl) != len(wl) {
				t.Fatalf("got %d lines, want %d:\n%s", len(gl), len(wl), got)
			}
			for i := range wl {
				if gl[i] != wl[i] {
					t.Errorf("got  %s\nwant %s", gl[i], wl[i])
				}
			}
		})
	}
}
