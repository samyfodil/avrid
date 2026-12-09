package font

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// testdata/shape.txt.gz holds what HarfBuzz shapes a corpus of text into
// in the built-in fonts, in font units with 16.16 precision as Chrome sets
// it up: per line the font, the direction (l or r) with the features turned
// off, the text, and per glyph its index, cluster, advance and offset.
func TestShapeMatchesHarfBuzz(t *testing.T) {
	fz, err := os.Open("testdata/shape.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer fz.Close()
	z, err := gzip.NewReader(fz)
	if err != nil {
		t.Fatal(err)
	}
	fonts := map[string]*Font{}
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	sh := NewShaper(pagemem.NewArena(m))
	sc := bufio.NewScanner(z)
	sc.Buffer(nil, 1<<20)
	n, bad := 0, 0
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "|")
		if len(parts) != 4 {
			t.Fatalf("bad line %q", sc.Text())
		}
		f := fonts[parts[0]]
		if f == nil {
			if f, err = shapeFont(parts[0]); err != nil {
				t.Fatal(err)
			}
			fonts[parts[0]] = f
		}
		text, err := strconv.Unquote(`"` + parts[2] + `"`)
		if err != nil {
			t.Fatal(err)
		}
		o := ShapeOptions{Scale: 1, RTL: parts[1][0] == 'r', NoLiga: strings.Contains(parts[1], "noliga"), NoKern: strings.Contains(parts[1], "nokern")}
		gs := slices.Clone(sh.Shape(f, []byte(text), 0, len(text), o))
		if o.RTL {
			slices.Reverse(gs)
		}
		var got []string
		for _, g := range gs {
			got = append(got, fmt.Sprintf("%d,%d,%v,%v,%v", g.ID, g.Cluster, g.Adv, g.X, g.Y))
		}
		n++
		if want := parts[3]; strings.Join(got, ";") != want && !near(gs, want) {
			bad++
			if bad <= 30 {
				t.Errorf("%s %s %q:\n got %s\nwant %s", parts[0], parts[1], text, strings.Join(got, ";"), want)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d runs differ from HarfBuzz", bad, n)
	}
}

// shapeFont is a built-in font, or nogpos: DejaVu Sans with Latin,
// combining marks, Hebrew and Arabic but no GPOS or GDEF table, which
// HarfBuzz places the marks of by itself.
func shapeFont(name string) (*Font, error) {
	if name != "nogpos" {
		return load(name)
	}
	fz, err := os.Open("testdata/nogpos.ttf.gz")
	if err != nil {
		return nil, err
	}
	defer fz.Close()
	z, err := gzip.NewReader(fz)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(z)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// near reports whether gs is want to within the rounding HarfBuzz does in
// its 16.16 positions, which want was shaped in.
func near(gs []Shaped, want string) bool {
	ws := strings.Split(want, ";")
	if len(ws) != len(gs) {
		return false
	}
	for i, w := range ws {
		var id, cl int
		var adv, x, y float32
		if _, err := fmt.Sscanf(w, "%d,%d,%g,%g,%g", &id, &cl, &adv, &x, &y); err != nil {
			return false
		}
		g := gs[i]
		d := max(abs32(adv-g.Adv), abs32(x-g.X), abs32(y-g.Y))
		if id != int(g.ID) || cl != int(g.Cluster) || d > 0.01 {
			return false
		}
	}
	return true
}
