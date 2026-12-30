package pdf

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestInkOutline checks that a stroke's outline covers what its tip
// sweeps and nothing more: inside along the points, outside past them.
func TestInkOutline(t *testing.T) {
	s := InkStroke{Size: 4, Points: [][2]float64{{10, 10}, {30, 10}, {30, 30}, {12, 14}}}
	o := s.Outline()
	inside := func(x, y float64) bool {
		w := 0
		for k := range o {
			a, b := o[k], o[(k+1)%len(o)]
			if a[1] <= y {
				if b[1] > y && (b[0]-a[0])*(y-a[1])-(x-a[0])*(b[1]-a[1]) > 0 {
					w++
				}
			} else if b[1] <= y && (b[0]-a[0])*(y-a[1])-(x-a[0])*(b[1]-a[1]) < 0 {
				w--
			}
		}
		return w != 0
	}
	for x := 0.0; x < 40; x += 0.37 {
		for y := 0.0; y < 40; y += 0.41 {
			near, far := s.Near(x, y, -0.1), !s.Near(x, y, 0.1)
			if got := inside(x, y); near && !got || far && got {
				t.Fatalf("%.2f,%.2f: inside %v", x, y, got)
			}
		}
	}
}

// TestAddInk saves a pen and a highlighter stroke into hello.pdf as
// Chrome 143 did (pdf-notes/v2/B/d-saved-ANNOTATION.pdf): the page's
// Contents an array of its stream and the ink's, ExtGStates FXE1 and FXE2
// in its resources, and the strokes drawn where they were.
func TestAddInk(t *testing.T) {
	b, err := os.ReadFile("testdata/hello.pdf")
	if err != nil {
		t.Skip(err)
	}
	d, err := Open(b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	d.AddInk(0, []InkStroke{
		{Color: [3]uint8{0, 0, 0}, Size: 2.25, Points: [][2]float64{{70, 40}, {120, 60}, {160, 72}}},
		{Highlighter: true, Color: [3]uint8{0xf2, 0x8b, 0x82}, Size: 6, Points: [][2]float64{{40, 50}, {160, 50}}},
	})
	var out bytes.Buffer
	if err := d.Write(&out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, re := range []string{`/Contents \d+ 0 R `, `/ExtGState<</FXE1 \d+ 0 R /FXE2 \d+ 0 R >>`, `<</BM/Normal/CA 1/ca 1>>`, `<</ca \.40000001>>`, `\[ \d+ 0 R  \d+ 0 R \]`} {
		if !regexp.MustCompile(re).MatchString(s) {
			t.Errorf("saved file lacks %s", re)
		}
	}
	d2, err := Open(out.Bytes(), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	pg, _ := d2.Object(d2.PageObject(0)).(Dict)
	c := string(d2.contents(pg["Contents"]))
	for _, w := range []string{"0 0 0 RG 0 0 0 rg 1 w 0 J 0 j\n/FXE1 gs /GOOG:INKIsInker BMC\nq 0 0 0 rg 0 0 0 RG ", "EMC\n/GOOG:INKIsInker BMC\nq .94901961 .54509807 .50980395 rg 0 0 0 RG /FXE2 gs ", " h f Q\nEMC\nQ\n"} {
		if !strings.Contains(c, w) {
			t.Errorf("content lacks %q", w)
		}
	}
	img := render(t, out.Bytes(), 0, 1)
	px := func(x, y int) [3]uint8 {
		c := img.RGBAAt(x, 100-y)
		return [3]uint8{c.R, c.G, c.B}
	}
	if got := px(120, 60); got[0] > 40 {
		t.Errorf("pen stroke: %v", got)
	}
	if got := px(50, 50); got[0] < 245 || got[1] < 200 || got[1] > 215 {
		t.Errorf("highlighter: %v, want about 250,209,205", got)
	}
}
