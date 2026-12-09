package font

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// TestTTHint checks glyphs of the Arabic face, hinted by its TrueType
// instructions, against FreeType 2.13.2's v40 interpreter loading them
// with FT_LOAD_TARGET_NORMAL: each point in 26.6 with its on-curve bit,
// the contour ends and the hinted advance.
func TestTTHint(t *testing.T) {
	faces, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	f := faces[FaceArabic]
	for _, c := range []struct {
		ppem     float32
		g        uint32
		adv      int32
		contours string
		points   string
	}{
		{16, 46, 256, "3", // alef
			"94,0,1 74,704,1 157,704,1 177,0,1"},
		{16, 1488, 768, "54,66,78", // yeh
			"31,25,1 31,62,0 51,150,0 74,204,1 147,176,1 131,134,0 115,63,0 115,33,1 " +
				"115,-18,0 174,-89,0 275,-124,0 339,-124,1 413,-124,0 523,-93,0 597,-44,0 633,9,0 " +
				"633,29,1 633,46,0 584,71,0 512,97,0 440,130,0 391,181,0 391,218,1 391,260,0 " +
				"433,342,0 506,410,0 596,452,0 644,452,1 687,452,0 749,428,0 762,418,1 728,345,1 " +
				"711,353,0 668,368,0 644,368,1 614,368,0 554,344,0 504,303,0 473,255,0 473,230,1 " +
				"473,213,0 509,185,0 566,160,0 631,135,0 688,106,0 724,67,0 724,41,1 724,4,0 " +
				"673,-83,0 572,-159,0 428,-208,0 334,-208,1 248,-208,0 111,-158,0 31,-53,0 438,-464,1 " +
				"417,-464,0 387,-439,0 387,-422,1 387,-405,0 417,-380,0 438,-380,1 459,-380,0 488,-405,0 " +
				"488,-422,1 488,-439,0 459,-464,0 298,-464,1 276,-464,0 247,-439,0 247,-422,1 247,-405,0 " +
				"276,-380,0 298,-380,1 318,-380,0 348,-405,0 348,-422,1 348,-439,0 318,-464,0"},
		{16, 1270, 384, "16,29,41,53", // teh marbuta
			"207,0,1 132,0,0 31,79,0 31,162,1 31,203,0 89,324,0 162,392,1 132,419,1 " +
				"185,482,1 239,440,0 329,344,0 384,235,0 384,175,1 384,151,0 368,92,0 329,36,0 " +
				"259,0,0 207,84,1 258,84,0 311,136,0 311,179,1 311,203,0 297,254,0 254,314,0 " +
				"211,351,1 164,305,0 112,207,0 112,170,1 112,127,0 166,84,0 285,560,1 264,560,0 " +
				"234,585,0 234,602,1 234,619,0 264,644,0 285,644,1 306,644,0 335,619,0 335,602,1 " +
				"335,585,0 306,560,0 145,560,1 123,560,0 94,585,0 94,602,1 94,619,0 123,644,0 " +
				"145,644,1 165,644,0 195,619,0 195,602,1 195,585,0 165,560,0"},
		{16, 908, 256, "14", // digit one
			"226,6,1 142,-4,1 142,8,0 137,92,0 127,215,0 112,358,0 92,504,0 68,631,0 " +
				"52,675,1 133,697,1 153,638,0 183,481,0 205,313,0 218,157,0 225,36,0"},
		{16, 1381, 512, "30", // digit two
			"226,20,1 142,10,1 142,22,0 137,106,0 127,229,0 112,373,0 92,519,0 68,646,0 " +
				"52,690,1 133,712,1 141,687,0 157,629,0 163,597,1 210,580,0 264,580,1 298,580,0 " +
				"353,593,0 391,649,0 398,709,1 468,696,1 463,618,0 408,531,0 322,496,0 268,496,1 " +
				"244,496,0 199,503,0 179,508,1 191,436,0 209,286,0 220,150,0 225,47,0"},
		{18.71875, 46, 256, "3", // alef
			"110,0,1 86,832,1 183,832,1 207,0,1"},
		{18.71875, 1270, 512, "16,29,41,53", // teh marbuta
			"242,0,1 155,0,0 36,92,0 36,189,1 36,237,0 104,380,0 189,459,1 155,490,1 " +
				"217,564,1 279,515,0 385,402,0 449,275,0 449,205,1 449,177,0 430,108,0 385,42,0 " +
				"303,0,0 242,98,1 302,98,0 364,159,0 364,210,1 364,237,0 347,297,0 297,368,0 " +
				"247,411,1 192,357,0 131,242,0 131,199,1 131,148,0 194,98,0 333,704,1 308,704,0 " +
				"273,733,0 273,753,1 273,772,0 308,802,0 333,802,1 357,802,0 392,772,0 392,753,1 " +
				"392,733,0 357,704,0 169,704,1 144,704,0 109,733,0 109,753,1 109,772,0 144,802,0 " +
				"169,802,1 193,802,0 228,772,0 228,753,1 228,733,0 193,704,0"},
	} {
		var h ttHinter
		var l ahGlyfLoader
		if err := h.load(f, c.g, c.ppem, &l); err != nil {
			t.Fatalf("glyph %d at %v: %v", c.g, c.ppem, err)
		}
		var ends, pts []string
		for _, e := range h.contours[:h.ncont] {
			ends = append(ends, fmt.Sprint(e))
		}
		for i, q := range h.scaled[:h.npoints] {
			pts = append(pts, fmt.Sprintf("%d,%d,%d", q.x, q.y, h.flags[i]&1))
		}
		if got := strings.Join(ends, ","); got != c.contours {
			t.Errorf("glyph %d at %v: contours %s, want %s", c.g, c.ppem, got, c.contours)
		}
		if got := strings.Join(pts, " "); got != c.points {
			t.Errorf("glyph %d at %v: points\n%s\nwant\n%s", c.g, c.ppem, got, c.points)
		}
		if got := h.advance(); got != c.adv {
			t.Errorf("glyph %d at %v: advance %d, want %d", c.g, c.ppem, got, c.adv)
		}
	}
}

// TestTTHintPath checks the Hinter draws the Arabic face through the
// interpreter: the alef sits on the baseline, 11 pixels tall at 16px.
func TestTTHintPath(t *testing.T) {
	faces, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	var h Hinter
	var p scan.Path
	if !h.Outline(faces[FaceArabic], 46, 16, &p) {
		t.Fatal("alef not drawn")
	}
	lo, hi := p.Points[0].Y, p.Points[0].Y
	for _, q := range p.Points {
		lo, hi = min(lo, q.Y), max(hi, q.Y)
	}
	if lo != -11 || hi != 0 {
		t.Errorf("alef spans y %v to %v, want -11 to 0", lo, hi)
	}
}

// TestTTAdvance checks that Arabic letters shaped with whole-pixel
// advances advance by their hinted advance, as Skia takes it from Skrifa.
func TestTTAdvance(t *testing.T) {
	faces, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	f := faces[FaceArabic]
	m, err := pagemem.New(1 << 22)
	if err != nil {
		t.Fatal(err)
	}
	sh := NewShaper(pagemem.NewArena(m))
	var h ttHinter
	var l ahGlyfLoader
	wider := 0
	for _, size := range []float32{13, 16, 18, 18.71875, 22} {
		for r := rune(0x600); r <= 0x6ff; r++ {
			if f.Index(r) == 0 {
				continue
			}
			text := []byte(string(r))
			for _, g := range sh.Shape(f, text, 0, len(text), ShapeOptions{Scale: size / f.UnitsPerEm, Round: true, RTL: true, Script: ScriptOf(text)}) {
				if h.load(f, uint32(g.ID), size, &l) != nil {
					t.Fatalf("%U: glyph %d not loaded", r, g.ID)
				}
				if want := float32(h.advance() / 64); g.Adv != want {
					t.Errorf("%U at %vpx: advance %v, want %v", r, size, g.Adv, want)
				}
				if g.Adv > float32(math.Round(float64(f.Advance(g.ID)*size/f.UnitsPerEm))) {
					wider++
				}
			}
		}
	}
	if wider == 0 {
		t.Error("no letter's hinted advance is wider than its linear one rounded")
	}
}
