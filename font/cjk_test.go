package font

import (
	"os"
	"testing"
)

// TestCJKCollection reads the faces of Noto Sans CJK's collection, if the
// machine has it, and their vertical glyphs.
func TestCJKCollection(t *testing.T) {
	b, err := os.ReadFile("/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc")
	if err != nil {
		t.Skip("no Noto Sans CJK")
	}
	c, err := NewCache(nil, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	k, err := c.AddFace(b, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.SetCJK(CJKBold, int(k)+1)
	if c.CJK(CJKBold) != int(k)+1 || c.CJK(0) != 0 {
		t.Fatalf("CJK faces %d %d", c.CJK(0), c.CJK(CJKBold))
	}
	if n := c.Faces(int(k)); n != 10 {
		t.Errorf("%d faces, want 10", n)
	}
	sc, err := c.CollectionFace(int(k), 2)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := c.CollectionFace(int(k), 2); sc == int(k) || again != sc {
		t.Errorf("face 2 is %d then %d, face 0 %d", sc, again, k)
	}
	if self, _ := c.CollectionFace(int(k), 0); self != int(k) {
		t.Errorf("face 0 is %d, want %d", self, k)
	}
	jp, cn := c.Face(int(k)), c.Face(sc)
	for _, r := range []rune{'、', '「', 'ー'} {
		if g := jp.Index(r); jp.VerticalGlyph(g) == g {
			t.Errorf("%q: no vertical glyph", r)
		}
	}
	if g := cn.Index('A'); cn.VerticalGlyph(g) != g {
		t.Errorf("A has a vertical glyph")
	}
}
