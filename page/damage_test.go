package page

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDamage changes elements of each reference page and checks that
// painting again only the bands that changed gives the pixels painting
// them all does.
func TestDamage(t *testing.T) {
	changes := []string{"opacity:.5", "transform:rotate(3deg)", "background:linear-gradient(red,blue)",
		"filter:blur(2px)", "outline:2px solid red", "visibility:hidden", "backdrop-filter:blur(3px)",
		"box-shadow:0 0 8px red", "border-radius:9px;overflow:hidden", "margin-left:7px", "color:green",
		"clip-path:circle(40%)", "translate:0 5px", "background-position:3px 2px"}
	for k, path := range goldenPages(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".html")
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			p, err := Open(src, Options{Width: goldenWidth, Resources: goldenResources(filepath.Dir(path))})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			p.Image()
			var els []Node
			var walk func(n Node)
			walk = func(n Node) {
				for c := n.FirstChild(); !c.IsZero(); c = c.NextSibling() {
					if c.Type() == ElementNode {
						els = append(els, c)
						walk(c)
					}
				}
			}
			walk(p.Body())
			if len(els) == 0 {
				return
			}
			for i := range 6 {
				el := els[(i*7919+k*31)%len(els)]
				old, _ := el.Attr("style")
				change := changes[(i+k)%len(changes)]
				el.SetAttr("style", old+";"+change)
				if err := p.Render(); err != nil {
					t.Fatal(err)
				}
				got := bytes.Clone(p.Image().Pix)
				clear(p.valid)
				want := p.Image().Pix
				if !bytes.Equal(got, want) {
					o := 0
					for got[o] == want[o] {
						o++
					}
					w := 4 * p.img.Rect.Dx()
					t.Errorf("%s on <%s> %d: pixel (%d, %d) %v, painting all %v", change, el.LocalName(), i, o%w/4, o/w, got[o&^3:o&^3+4], want[o&^3:o&^3+4])
				}
			}
		})
	}
}
