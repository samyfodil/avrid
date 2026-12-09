package layout

import "testing"

// TestMatchWeight checks font matching's weight step against the examples
// of CSS Fonts 4 §5.2: the faces a family has, and the one each weight
// asked for picks.
func TestMatchWeight(t *testing.T) {
	cases := []struct {
		faces [][2]uint16
		want  map[uint16]uint16 // weight asked for: Lo of the face picked
	}{
		{[][2]uint16{{300, 300}, {400, 400}, {500, 500}, {700, 700}},
			map[uint16]uint16{100: 300, 300: 300, 400: 400, 450: 500, 500: 500, 600: 700, 800: 700, 900: 700}},
		{[][2]uint16{{300, 300}, {600, 600}},
			map[uint16]uint16{400: 300, 450: 300, 500: 300, 550: 600, 200: 300, 700: 600}},
		{[][2]uint16{{100, 100}, {900, 900}},
			map[uint16]uint16{400: 100, 500: 100, 499: 100, 501: 900, 399: 100}},
		{[][2]uint16{{200, 300}, {550, 800}},
			map[uint16]uint16{250: 200, 400: 200, 500: 200, 600: 550, 350: 200, 900: 550}},
		{[][2]uint16{{450, 450}, {300, 300}},
			map[uint16]uint16{400: 450, 350: 300, 600: 450}},
	}
	for _, c := range cases {
		var fam WebFamily
		for _, f := range c.faces {
			fam = append(fam, WebRule{Lo: f[0], Hi: f[1]})
		}
		for w, lo := range c.want {
			if got := match(fam, w, false, 100); got.Lo != lo {
				t.Errorf("faces %v, weight %d: picked %d-%d, want %d", c.faces, w, got.Lo, got.Hi, lo)
			}
		}
	}
}

// TestMatchStyle checks that style narrows the faces before weight does,
// and that of faces alike the last declared is picked.
func TestMatchStyle(t *testing.T) {
	fam := WebFamily{
		{Lo: 400, Hi: 400, WebFace: WebFace{Face: 1}},
		{Lo: 700, Hi: 700, Italic: true, WebFace: WebFace{Face: 2}},
		{Lo: 400, Hi: 400, WebFace: WebFace{Face: 3}},
	}
	if r := match(fam, 400, true, 100); r.Face != 2 {
		t.Errorf("italic 400: face %d, want the italic 700", r.Face)
	}
	if r := match(fam, 700, false, 100); r.Face != 3 {
		t.Errorf("normal 700: face %d, want the last normal 400", r.Face)
	}
	if r := match(fam[:2], 400, false, 100); r.Face != 1 {
		t.Errorf("normal 400: face %d, want 1", r.Face)
	}
}

// TestMatchStretch checks that width narrows the faces before style and
// weight do, as Blink's FontSelectionAlgorithm ranks them: those whose
// widths include the width asked for, then for a width at or below normal
// narrower ones, nearest first, then wider ones, and above normal the
// other way round; and that a face whose width descriptor is auto is
// normal width.
func TestMatchStretch(t *testing.T) {
	fam := WebFamily{
		{Lo: 400, Hi: 400, SLo: 75, SHi: 75, WebFace: WebFace{Face: 1}},
		{Lo: 400, Hi: 400, SLo: 87.5, SHi: 87.5, Italic: true, WebFace: WebFace{Face: 2}},
		{Lo: 700, Hi: 700, SLo: 125, SHi: 150, WebFace: WebFace{Face: 3}},
		{Lo: 400, Hi: 400, SAuto: true, WebFace: WebFace{Face: 4}},
	}
	for _, c := range []struct {
		stretch float32
		italic  bool
		want    uint8
	}{
		{100, false, 4}, {90, false, 2}, {80, false, 1}, {50, false, 1}, {110, false, 3}, {130, true, 3}, {200, false, 3},
		{87.5, false, 2}, {75, true, 1},
	} {
		if r := match(fam, 400, c.italic, c.stretch); r.Face != c.want {
			t.Errorf("width %v, italic %v: face %d, want %d", c.stretch, c.italic, r.Face, c.want)
		}
	}
}
