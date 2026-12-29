package layout

import (
	"testing"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/pagemem"
)

// TestObjectContent checks what an object or embed loads by its type, or
// by its URL's extension when it has none, as Chrome's MIME tables tell
// them apart.
func TestObjectContent(t *testing.T) {
	mem, err := pagemem.New(1 << 22)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	for _, c := range []struct {
		html string
		want uint8
	}{
		{`<object data="a.png">`, ObjectImage},
		{`<object data="a.PNG?x=1#y">`, ObjectImage},
		{`<object data="a.bmp">`, ObjectImage},
		{`<object data="a.svg">`, ObjectFrame},
		{`<object data="a.html">`, ObjectFrame},
		{`<object data="a.txt">`, ObjectFrame},
		{`<object data="a">`, ObjectFrame},
		{`<object data="a.foo">`, ObjectFrame},
		{`<object data="a.png/b">`, ObjectFrame},
		{`<object data="a.pdf">`, ObjectFrame},
		{`<embed src="x" type="application/pdf">`, ObjectFrame},
		{`<object data="a.zip">`, ObjectPlugin},
		{`<object data="a.csv">`, ObjectPlugin},
		{`<object data="a.tiff">`, ObjectPlugin},
		{`<embed src="a.mp4">`, ObjectPlugin},
		{`<object data="a.png" type="text/html">`, ObjectFrame},
		{`<object data="a.html" type="IMAGE/PNG; q=1">`, ObjectImage},
		{`<object type="image/svg+xml">`, ObjectFrame},
		{`<object type="application/rss+xml">`, ObjectFrame},
		{`<object type="text/csv">`, ObjectPlugin},
		{`<embed type="application/x-foo" src="a.png">`, ObjectPlugin},
	} {
		d := dom.New(pagemem.NewArena(mem))
		html.Parse(d, []byte(c.html), pagemem.NewArena(mem))
		n := d.Root
		for n != 0 && !d.IsHTML(n, dom.TagObject) && !d.IsHTML(n, dom.TagEmbed) {
			if f := d.FirstChild(n); f != 0 {
				n = f
				continue
			}
			for n != 0 && d.Next(n) == 0 {
				n = d.Parent(n)
			}
			if n != 0 {
				n = d.Next(n)
			}
		}
		if n == 0 {
			t.Fatalf("%s: no element", c.html)
		}
		if got := ObjectContent(d, n); got != c.want {
			t.Errorf("%s: %d, want %d", c.html, got, c.want)
		}
	}
}
