package font

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// varyFace is testdata/vary's face name at location loc, axis=value
// settings joined by commas, or - for the default.
func varyFace(t *testing.T, name, loc string) *Font {
	b, err := os.ReadFile("testdata/vary/" + name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	f.hintNormal = true
	var vs []Variation
	if loc != "-" {
		for _, s := range strings.Split(loc, ",") {
			k, v, _ := strings.Cut(s, "=")
			x, err := strconv.ParseFloat(v, 32)
			if err != nil {
				t.Fatal(err)
			}
			vs = append(vs, Variation{k, float32(x)})
		}
	}
	return f.Vary(vs)
}

func varyRef(t *testing.T) []string {
	b, err := os.ReadFile("testdata/vary.txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// TestVary checks variable faces at locations against Skrifa: every
// glyph's hinted outline at a few sizes, its unscaled outline, and its
// advance.
func TestVary(t *testing.T) {
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	a := pagemem.NewArena(m)
	var sizes []string
	var h Hinter
	var p scan.Path
	var b bytes.Buffer
	for _, l := range varyRef(t) {
		k, v, _ := strings.Cut(l, " ")
		switch k {
		case "sizes":
			sizes = strings.Split(v, ",")
			continue
		case "face":
		default:
			continue
		}
		fs := strings.Fields(v)
		f := varyFace(t, fs[0], fs[1])
		want := fs[2:]
		var got []string
		for _, s := range sizes {
			ppem, err := strconv.ParseFloat(s, 32)
			if err != nil {
				t.Fatal(err)
			}
			sum := fnv.New64a()
			for g := range f.numGlyphs {
				b.Reset()
				ahLine(&b, &h, f, g, float32(ppem), &p)
				sum.Write(b.Bytes())
			}
			got = append(got, fmt.Sprintf("%016x", sum.Sum64()))
		}
		adv, segs := fnv.New64a(), fnv.New64a()
		for g := range f.numGlyphs {
			fmt.Fprintf(adv, "%d %08x\n", g, math.Float32bits(f.Advance(uint16(g))))
			a.Reset()
			o := NewOutliner(a)
			f.Outline(uint16(g), &o)
			b.Reset()
			fmt.Fprintf(&b, "%d ", g)
			for _, sg := range o.Segs.Slice() {
				switch {
				case sg.Quad:
					fmt.Fprintf(&b, "Q%v,%v,%v,%v,%v,%v ", sg.P0.X, sg.P0.Y, sg.C.X, sg.C.Y, sg.P1.X, sg.P1.Y)
				case sg.P0 != sg.P1:
					fmt.Fprintf(&b, "L%v,%v,%v,%v ", sg.P0.X, sg.P0.Y, sg.P1.X, sg.P1.Y)
				}
			}
			b.WriteByte('\n')
			segs.Write(b.Bytes())
		}
		got = append(got, fmt.Sprintf("%016x", adv.Sum64()), fmt.Sprintf("%016x", segs.Sum64()))
		names := append(slices.Clone(sizes), "advances", "unscaled")
		for i := range want {
			if i < len(got) && got[i] != want[i] {
				t.Errorf("%s %s %s: hash %s, want %s", fs[0], fs[1], names[i], got[i], want[i])
			}
		}
	}
}

// TestVaryShape checks runs shaped in variable faces against HarfBuzz:
// HVAR advances, GPOS variation deltas and GSUB feature variations.
func TestVaryShape(t *testing.T) {
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	sh := NewShaper(pagemem.NewArena(m))
	fonts := map[string]*Font{}
	for _, l := range varyRef(t) {
		v, ok := strings.CutPrefix(l, "shape ")
		if !ok {
			continue
		}
		parts := strings.Split(v, "|")
		f := fonts[parts[0]]
		if f == nil {
			name, loc, _ := strings.Cut(parts[0], "@")
			f = varyFace(t, name, loc)
			fonts[parts[0]] = f
		}
		o := ShapeOptions{Scale: 1, NoKern: strings.Contains(parts[1], "nokern")}
		gs := sh.Shape(f, []byte(parts[2]), 0, len(parts[2]), o)
		if !near(gs, parts[3]) {
			var got []string
			for _, g := range gs {
				got = append(got, fmt.Sprintf("%d,%d,%v,%v,%v", g.ID, g.Cluster, g.Adv, g.X, g.Y))
			}
			t.Errorf("%s %s %q:\n got %s\nwant %s", parts[0], parts[1], parts[2], strings.Join(got, ";"), parts[3])
		}
	}
}

// TestInstance checks that a cache makes a face at a location once, and
// gives the face itself at its default.
func TestInstance(t *testing.T) {
	b, err := os.ReadFile("testdata/vary/robotovf.ttf")
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCache(nil, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	k, err := c.Add(b)
	if err != nil {
		t.Fatal(err)
	}
	if i, err := c.Instance(k, []Variation{{"wght", 400}}); err != nil || i != k {
		t.Errorf("default: face %d %v, want %d", i, err, k)
	}
	i, err := c.Instance(k, []Variation{{"wght", 700}})
	if err != nil || i == k {
		t.Fatalf("wght 700: face %d %v", i, err)
	}
	if j, _ := c.Instance(k, []Variation{{"wght", 700}, {"opsz", 12}}); j != i {
		t.Errorf("wght 700 again: face %d, want %d", j, i)
	}
	if a, d := c.Face(int(k)).Advance(c.Face(int(k)).Index('H')), c.Face(int(i)).Advance(c.Face(int(i)).Index('H')); a == d {
		t.Errorf("H is %v wide at 400 and 700", a)
	}
}
