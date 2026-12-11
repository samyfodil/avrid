package browser

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestFracRectsChrome gives the client rects, bounding rects and offsets
// of the floats, lines, blocks, inline blocks, flex and grid items, table
// parts and text of testdata/fracrects/fracrects.html, which Chrome 143
// lays out at fractions of a pixel, in 64ths, and reports there, and what
// a point beside a table's cells hits (zz_loc/fracrects/want.mjs).
func TestFracRectsChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/fracrects/fracrects.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/fracrects/fracrects.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 2000}, map[string]string{"/": string(src)})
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
