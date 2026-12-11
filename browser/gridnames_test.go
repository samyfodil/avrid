package browser

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestGridNamesComputedChrome checks getComputedStyle's grid lines,
// areas and container names in testdata/gridnames/page.html, read by
// read.js, against Chrome 143's (zz_loc/gridnames/want.mjs): lines named
// alone, with a number or a span, the placement shorthands, areas with
// unnamed cells, grid-template and grid with areas, and container names
// with their case and beyond the four avrid matches by.
func TestGridNamesComputedChrome(t *testing.T) {
	page, err := os.ReadFile("testdata/gridnames/page.html")
	if err != nil {
		t.Fatal(err)
	}
	read, err := os.ReadFile("testdata/gridnames/read.js")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/gridnames/page.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/": string(page)})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	got := evalString(t, p, "() => "+strings.TrimSpace(string(read)), nil)
	gl, wl := strings.Split(got, "\n"), strings.Split(string(want), "\n")
	if len(gl) != len(wl) {
		t.Fatalf("got %d lines, want %d:\n%s", len(gl), len(wl), got)
	}
	el := ""
	for i := range wl {
		if !strings.HasPrefix(wl[i], " ") {
			el = wl[i]
		}
		if gl[i] != wl[i] {
			t.Errorf("%s:\n got %s\nwant %s", el, gl[i], wl[i])
		}
	}
}
