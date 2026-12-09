package font

import (
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func TestBuiltin(t *testing.T) {
	faces, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := pagemem.NewArena(m)
	for i, f := range faces[:BuiltinFaces] {
		for _, r := range "Ag€•" {
			g := f.Index(r)
			if g == 0 {
				t.Errorf("face %d: no glyph for %q", i, r)
				continue
			}
			a.Reset()
			o := NewOutliner(a)
			if f.Outline(g, &o); o.Segs.Len() == 0 {
				t.Errorf("face %d: empty outline for %q", i, r)
			}
			if f.Advance(g) <= 0 {
				t.Errorf("face %d: zero advance for %q", i, r)
			}
		}
	}
	reg := faces[0]
	if reg.Advance(reg.Index('W')) <= reg.Advance(reg.Index('i')) {
		t.Error("proportional face: W should be wider than i")
	}
	for _, fam := range []int{FamilyMono, FamilyDejaVuMono} {
		mono := faces[fam*4]
		if mono.Advance(mono.Index('W')) != mono.Advance(mono.Index('i')) {
			t.Errorf("mono family %d: advances differ", fam)
		}
	}
}

func TestGlyphMask(t *testing.T) {
	faces, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCache(faces, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	g := c.Glyph(0, faces[0].Index('O'), 32, 0)
	if g.W < 10 || g.H < 15 || g.Top >= 0 {
		t.Fatalf("O at 32px: %+v", g)
	}
	mask := c.Memory().Slice(g.Mask, uint32(g.W)*uint32(g.H))
	// The middle row of an O crosses ink, then the empty counter, then ink.
	row := mask[int(g.H)/2*int(g.W) : (int(g.H)/2+1)*int(g.W)]
	var runs int
	inInk := false
	for _, a := range row {
		if ink := a > 128; ink != inInk {
			if ink {
				runs++
			}
			inInk = ink
		}
	}
	if runs != 2 {
		t.Fatalf("middle row of O has %d ink runs, want 2: %v", runs, row)
	}
	if again := c.Glyph(0, faces[0].Index('O'), 32, 0); again != g {
		t.Fatal("cache miss on the same key")
	}
}

func TestASCIIIndex(t *testing.T) {
	faces, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range faces {
		for r := rune(-1); r < 0x300; r++ {
			if got, want := f.Index(r), f.lookup(r); got != want {
				t.Errorf("face %d: Index(%q) = %d, cmap has %d", i, r, got, want)
			}
		}
	}
}

// TestLeftEdge checks a glyph with ink at x = 0: rounding must not drop its
// left edge, which would fill the rows beside it.
func TestLeftEdge(t *testing.T) {
	faces, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCache(faces, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	f := faces[FamilyNoto*4]
	g := c.Glyph(FamilyNoto*4, f.Index('A'), 100, 0)
	if g.Left != 0 || g.W < 20 || g.H < 20 {
		t.Fatalf("A at 100px: %+v", g)
	}
	mask := c.Memory().Slice(g.Mask, uint32(g.W)*uint32(g.H))
	if v := mask[int(g.H-2)*int(g.W)+int(g.W)/2]; v != 0 {
		t.Errorf("between the legs of A: coverage %d, want 0", v)
	}
}
