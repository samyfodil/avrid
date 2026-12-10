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
	// center is a block by its style alone, which isBlock does not see.
	`"<center>X</center>" @ "abc" t0:0`:                        "center",
	`"<center>X</center>" @ "abc" t0:1`:                        "center",
	`"<center>X</center>" @ "abc" t0:3`:                        "center",
	`"<center>X</center>" @ "<div>abc</div>" t0:1`:             "center",
	`"<center>X</center>" @ "<div>abc</div>" t0:3`:             "center",
	`"<center>X</center>" @ "<div>abc</div>" t0:0`:             "center",
	`"<center>X</center>" @ "ab<div>cd</div>" t1:2`:            "center",
	`"<center>X</center>" @ "<div>ab</div><div>cd</div>" t1:0`: "center",
	// Chrome keeps line breaks between blocks as text, and fails some.
	`"<div>X</div>\n<div>Y</div>\n" @ "abc" t0:0`:                        "white space",
	`"<div>X</div>\n<div>Y</div>\n" @ "abc" t0:3`:                        "white space",
	`"<div>X</div>\n<div>Y</div>\n" @ "<div>abc</div>" t0:1`:             "white space",
	`"<div>X</div>\n<div>Y</div>\n" @ "<div>abc</div>" t0:3`:             "white space",
	`"<div>X</div>\n<div>Y</div>\n" @ "<div>abc</div>" t0:0`:             "white space",
	`"<div>X</div>\n<div>Y</div>\n" @ "ab<div>cd</div>" t1:2`:            "white space",
	`"<div>X</div>\n<div>Y</div>\n" @ "<div>ab</div><div>cd</div>" t1:0`: "white space",
	`"\n<p>X</p>\n" @ "abc" t0:3`:                                        "white space",
	`"\n<p>X</p>\n" @ "<div>abc</div>" t0:3`:                             "white space",
	`"\n<p>X</p>\n" @ "ab<div>cd</div>" t1:2`:                            "white space",
	// Chrome keeps comments, in places of their own.
	`"<!--c-->X" @ "abc" t0:0`:                        "comment",
	`"<!--c-->X" @ "abc" t0:1`:                        "comment",
	`"<!--c-->X" @ "abc" t0:3`:                        "comment",
	`"<!--c-->X" @ "<div>abc</div>" t0:1`:             "comment",
	`"<!--c-->X" @ "<div>abc</div>" t0:3`:             "comment",
	`"<!--c-->X" @ "ab<div>cd</div>" t1:2`:            "comment",
	`"<!--c-->X" @ "<div>ab</div><div>cd</div>" t1:0`: "comment",
	// Text that markup came down to joins the text before it alone.
	`"<span>X</span>" @ "abc" t0:1`:                   "text",
	`"<style>b{}</style>X" @ "abc" t0:1`:              "text",
	`"<span>X</span>" @ "<a href=\"#\">abc</a>" t0:1`: "text",
	// Chrome puts blocks in a link as inline blocks in links of their
	// own, and writes a split element's style attribute anew.
	`"<div>X</div>" @ "<a href=\"#\">abc</a>" t0:1`:                "link",
	`"<div>X</div><div>Y</div>" @ "<a href=\"#\">abc</a>" t0:1`:    "link",
	`"<div>X</div>" @ "<span style=\"color:red\">abc</span>" t0:1`: "style",
	// Chrome selects the text after a script it drops.
	`"X<script>window.ran=1</script>Y" @ "<div>abc</div>" t0:1`: "script",
	// Empty blocks.
	`"<p></p>" @ "abc" t0:0`:                        "empty",
	`"<p></p>" @ "abc" t0:1`:                        "empty",
	`"<p></p>" @ "abc" t0:3`:                        "empty",
	`"<p></p>" @ "<div>abc</div>" t0:1`:             "empty",
	`"<p></p>" @ "<div>abc</div>" t0:3`:             "empty",
	`"<p></p>" @ "<div>abc</div>" t0:0`:             "empty",
	`"<p></p>" @ "ab<div>cd</div>" t1:2`:            "empty",
	`"<p></p>" @ "<div>ab</div><div>cd</div>" t1:0`: "empty",
	`"<div></div>X" @ "abc" t0:0`:                   "empty",
	`"<div></div>X" @ "abc" t0:1`:                   "empty",
	`"<div></div>X" @ "abc" t0:3`:                   "empty",
	`"<div></div>X" @ "<div>abc</div>" t0:1`:        "empty",
	`"<div></div>X" @ "<div>abc</div>" t0:3`:        "empty",
	`"<div></div>X" @ "ab<div>cd</div>" t1:2`:       "empty",
	// Chrome leaves a line break in bold, and takes apart a block a line
	// break is in.
	`"<div>X</div><div>Y</div>" @ "<b>abc</b>" t0:1`:                           "line break",
	`"<div>X</div><div>Y</div>" @ "<div>ab<br>cd</div>" t0:2`:                  "line break",
	`"<div>X</div><div>Y</div>" @ "<div>ab<br>cd</div>" t1:0`:                  "line break",
	`"<div>X</div><div>Y</div>" @ "x<b>abc</b>y" t1:3`:                         "line break",
	`"<div>X</div><div>Y</div>" @ "<span style=\"color:red\">abc</span>" t0:1`: "line break",
	`"<div>X</div><div>Y</div>" @ "<b><i>abc</i></b>" t0:1`:                    "line break",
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
