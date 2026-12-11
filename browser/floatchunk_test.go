package browser

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestFloatChunkChrome lays out the floats of testdata/floatchunk/
// floatchunk.html inside words and nowrap text, which Chrome 143 places
// on the line they are in if they fit beside what comes before them on
// it, even when the rest of the text then overflows, and after the line
// if they don't, and moves to the next line with the text when that
// line breaks before them (zz_loc/floatchunk/want.mjs). It checks the
// boxes of the floats and of the lines of text against Chrome's.
func TestFloatChunkChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/floatchunk/floatchunk.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/floatchunk/floatchunk.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": string(src)})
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
