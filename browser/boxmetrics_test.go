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
// it (scrollers, with Chrome's scroll bars shown).
func TestBoxMetricsChrome(t *testing.T) {
	read, err := os.ReadFile("testdata/boxmetrics/read.js")
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, name := range []string{"tables", "collapsed", "overflow", "scrollers"} {
		b, err := os.ReadFile("testdata/boxmetrics/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		pages["/"+name] = string(b)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 400}, pages)
	for _, name := range []string{"tables", "collapsed", "overflow", "scrollers"} {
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
