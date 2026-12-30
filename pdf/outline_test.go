package pdf

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestOutline reads outline.pdf's nested outline (pdf-notes/v2/A/mkpdfs.py)
// as Chrome 143's viewer lists it, and where its items go: only an XYZ
// destination's point and zoom, a Fit or FitH one going to its page's top.
func TestOutline(t *testing.T) {
	b, err := os.ReadFile("testdata/outline.pdf")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	var dump func([]Bookmark, int)
	dump = func(bs []Bookmark, depth int) {
		for _, b := range bs {
			fmt.Fprintf(&out, "%s%s p%d %v %v %v\n", strings.Repeat(" ", depth), b.Title, b.Page, b.X, b.Y, b.Zoom)
			dump(b.Children, depth+1)
		}
	}
	dump(d.Outline(), 0)
	want := `Chapter 1 p0 NaN NaN NaN
 1.1 Introduction p1 NaN NaN NaN
 1.2 Details p2 0 392 NaN
  1.2.1 Deep item p2 72 592 2
  1.2.2 A very long outline title that should wrap or be truncated in the sidebar tree p3 NaN NaN NaN
Chapter 2 (collapsed) p3 NaN NaN NaN
 2.1 Hidden child p4 NaN NaN NaN
 2.2 Hidden child with kids p4 0 492 NaN
  2.2.1 Grandchild p5 NaN NaN NaN
Appendix p5 NaN NaN NaN
`
	if out.String() != want {
		t.Errorf("got\n%swant\n%s", out.String(), want)
	}
}

// TestInfo reads the information dictionary of files, one whose XMP
// metadata says otherwise, which Chrome's viewer ignores (pdf-notes/v2/A
// facts: the properties show the Info values).
func TestInfo(t *testing.T) {
	for _, c := range []struct{ file, want string }{
		{"outline.pdf", `map[Author:Jane Q. Author CreationDate:D:20240315143005+02'00' Creator:mkpdfs.py creator Keywords:pdf, outline, chrome ModDate:D:20251201090807Z Producer:mkpdfs.py producer Subject:Sidebar measurement Title:Outline Test Doc] 1.7 false`},
		{"xmp.pdf", `map[Author:Info Author CreationDate:D:19990101000000Z Creator:Info Creator Keywords:info kw ModDate:D:19990202000000Z Producer:Info Producer Subject:Info Subject Title:Info Title] 1.7 false`},
	} {
		b, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		d, err := Open(b, Limits{})
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(d.Info(), " ", d.Version(), " ", d.Linearized()); got != c.want {
			t.Errorf("%s: %s, want %s", c.file, got, c.want)
		}
	}
	for _, c := range []struct {
		s    String
		want string
	}{
		{String("\xfe\xff\x00A\x20\xac"), "A€"},
		{String("a\x84b\xa0"), "a—b€"},
		{String("\xef\xbb\xbfé"), "é"},
	} {
		if got := TextString(c.s); got != c.want {
			t.Errorf("TextString(%q) = %q, want %q", c.s, got, c.want)
		}
	}
}
