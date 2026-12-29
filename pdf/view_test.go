package pdf

import (
	"math"
	"os"
	"testing"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/pagemem"
)

// TestLinks reads multi.pdf's links: cairo's URI link, and its link to
// page 3 at (72, 72) from the top left, an XYZ destination.
func TestLinks(t *testing.T) {
	b, err := os.ReadFile("testdata/multi.pdf")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	ls := d.Links(0)
	if len(ls) != 2 {
		t.Fatalf("%d links, want 2: %+v", len(ls), ls)
	}
	u, g := ls[0], ls[1]
	if u.URI != "https://example.com/" || u.Page != -1 || u.X0 < 70 || u.X0 > 74 || u.Y1 < 556 || u.Y0 > 552 {
		t.Errorf("URI link %+v", u)
	}
	if g.URI != "" || g.Page != 2 || math.Abs(g.X-72) > 0.01 || math.Abs(g.Y-72) > 0.01 {
		t.Errorf("GoTo link %+v", g)
	}
	if n := len(d.Links(1)); n != 0 {
		t.Errorf("page 2 has %d links", n)
	}
}

// TestRenderView draws a part of a page, turned, as the whole page turned
// has it there.
func TestRenderView(t *testing.T) {
	b, err := os.ReadFile("testdata/multi.pdf")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	const scale = 0.5
	whole := canvas.NewSurface(mem, 396, 306)
	if err := d.RenderView(0, whole, fonts(t), mem, View{Scale: scale, Rotate: 1}); err != nil {
		t.Fatal(err)
	}
	part := canvas.NewSurface(mem, 100, 80)
	if err := d.RenderView(0, part, fonts(t), mem, View{Scale: scale, Rotate: 1, X: 200, Y: 40}); err != nil {
		t.Fatal(err)
	}
	// What crosses the surface's edge is clipped there, its coverage in
	// the pixels next to the edge cut.
	diff, ink := 0, 0
	for y := 3; y < 77; y++ {
		for x := 3; x < 97; x++ {
			a := whole.Pix()[(y+40)*whole.Stride()+(x+200)*4:]
			p := part.Pix()[y*part.Stride()+x*4:]
			if a[0] < 128 {
				ink++
			}
			if d := int(a[0]) - int(p[0]); d > 2 || d < -2 {
				diff++
			}
		}
	}
	if diff > 0 || ink == 0 {
		t.Errorf("%d pixels differ, %d inked", diff, ink)
	}
}
