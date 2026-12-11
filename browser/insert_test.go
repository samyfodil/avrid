package browser

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// insertDiffers are the cases of testdata/paste/insert.json whose
// result differs from Chrome's, by why.
var insertDiffers = map[string]string{
	// Chrome puts blocks in a link as inline blocks in links of their
	// own.
	`"<div>X</div>" @ "<a href=\"#\">abc</a>" t0:1`:             "link",
	`"<div>X</div><div>Y</div>" @ "<a href=\"#\">abc</a>" t0:1`: "link",
	// Chrome keeps the comments of markup with blocks in it.
	`"<!--c--><div>X</div>" @ "abc" t0:0`:                        "comment",
	`"<!--c--><div>X</div>" @ "abc" t0:1`:                        "comment",
	`"<!--c--><div>X</div>" @ "abc" t0:3`:                        "comment",
	`"<!--c--><div>X</div>" @ "<div>abc</div>" t0:1`:             "comment",
	`"<!--c--><div>X</div>" @ "<div>abc</div>" t0:3`:             "comment",
	`"<!--c--><div>X</div>" @ "<div>abc</div>" t0:0`:             "comment",
	`"<!--c--><div>X</div>" @ "ab<div>cd</div>" t1:2`:            "comment",
	`"<!--c--><div>X</div>" @ "<div>ab</div><div>cd</div>" t1:0`: "comment",
	`"<!--c--><div>X</div>" @ "<b>abc</b>" t0:1`:                 "comment",
	`"<!--c--><div>X</div>" @ "<div>ab<br>cd</div>" t0:1`:        "comment",
	`"<!--c--><div>X</div>" @ "<div>ab<br>cd</div>" t1:1`:        "comment",
	`"<!--c--><div>X</div>" @ "<ul><li>abc</li></ul>" t0:1`:      "comment",
	`"<div>X</div><!--c-->" @ "abc" t0:0`:                        "comment",
	`"<div>X</div><!--c-->" @ "abc" t0:1`:                        "comment",
	`"<div>X</div><!--c-->" @ "abc" t0:3`:                        "comment",
	`"<div>X</div><!--c-->" @ "<div>abc</div>" t0:1`:             "comment",
	`"<div>X</div><!--c-->" @ "<div>abc</div>" t0:3`:             "comment",
	`"<div>X</div><!--c-->" @ "<div>abc</div>" t0:0`:             "comment",
	`"<div>X</div><!--c-->" @ "ab<div>cd</div>" t1:2`:            "comment",
	`"<div>X</div><!--c-->" @ "<div>ab</div><div>cd</div>" t1:0`: "comment",
	`"<div>X</div><!--c-->" @ "<b>abc</b>" t0:1`:                 "comment",
	`"<div>X</div><!--c-->" @ "<div>ab<br>cd</div>" t0:1`:        "comment",
	`"<div>X</div><!--c-->" @ "<div>ab<br>cd</div>" t1:1`:        "comment",
	`"<div>X</div><!--c-->" @ "<ul><li>abc</li></ul>" t0:1`:      "comment",
	`"<div><!--c-->X</div>" @ "<div>ab<br>cd</div>" t0:1`:        "comment",
	`"<div><!--c-->X</div>" @ "<div>ab<br>cd</div>" t1:1`:        "comment",
	// Chrome splits a block whose line markup that ends in a comment goes
	// into the middle of, and reports failure.
	`"X<!--c-->" @ "<div>abc</div>" t0:1`:              "comment",
	`"X<!--c-->" @ "<div>ab<br>cd</div>" t0:1`:         "comment",
	`"X<!--c-->" @ "<div>ab<br>cd</div>" t1:1`:         "comment",
	`"<!--a-->X<!--b-->" @ "<div>abc</div>" t0:1`:      "comment",
	`"<!--a-->X<!--b-->" @ "<div>ab<br>cd</div>" t0:1`: "comment",
	`"<!--a-->X<!--b-->" @ "<div>ab<br>cd</div>" t1:1`: "comment",
	// Chrome puts the caret into the text before what goes into a cell.
	`"<span>X</span>" @ "<table><tr><td>abc</td></tr></table>" t0:1`: "cell",
}

// TestInsertHTMLChrome inserts markup by execCommand's insertHTML, as
// each case of testdata/paste/insert.json puts it, at a place or over a
// selection in content, and compares the content and selection after
// with Chrome 143's (zz_loc/paste/insert.mjs), but for the cases
// insertDiffers names.
func TestInsertHTMLChrome(t *testing.T) {
	p, done := editPage(t, `<!doctype html><div id=e contenteditable></div>`)
	defer done()
	fn, err := os.ReadFile("testdata/paste/insert.js")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := os.ReadFile("testdata/paste/insert.json")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/paste/insert.want")
	if err != nil {
		t.Fatal(err)
	}
	var all []json.RawMessage
	if err := json.Unmarshal(cases, &all); err != nil {
		t.Fatal(err)
	}
	var got []string
	for len(all) > 0 {
		n := min(len(all), 100)
		batch, err := json.Marshal(all[:n])
		if err != nil {
			t.Fatal(err)
		}
		all = all[n:]
		v, err := p.Evaluate(context.Background(), "src => (0, eval)(src)", "("+string(fn)+")("+string(batch)+")")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		if err := json.Unmarshal(v, &out); err != nil {
			t.Fatal(err)
		}
		got = append(got, out...)
	}
	wants := strings.Split(strings.TrimSuffix(string(want), "\n"), "\n")
	if len(got) != len(wants) {
		t.Fatalf("got %d results, want %d", len(got), len(wants))
	}
	for i, w := range wants {
		c, _, _ := strings.Cut(w, " -> ")
		_, known := insertDiffers[c]
		switch {
		case got[i] != w && !known:
			t.Errorf("got  %s\nwant %s", got[i], w)
		case got[i] == w && known:
			t.Errorf("%s: as Chrome has it, no longer to be in insertDiffers", c)
		}
	}
}
