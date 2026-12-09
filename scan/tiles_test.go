package scan

import (
	"slices"
	"testing"
)

// The coverage Chrome gives a bar crossing the tile boundary at y = 255,
// at its left and right edges on rows where cutting its edges at the
// tile changes them.
func TestFillTiles(t *testing.T) {
	var p Path
	p.MoveTo(10, 200)
	p.LineTo(20, 195)
	p.LineTo(120, 305)
	p.LineTo(110, 310)
	p.Close()
	const w, h = 200, 320
	dst := make([]byte, w*h)
	var f Filler
	f.FillTiles(&p, NonZero, dst, w, h, w, 0, 0)
	want := map[int][2][2]byte{
		244: {{144, 255}, {229, 26}},
		255: {{136, 255}, {229, 26}},
		257: {{4, 177}, {201, 8}},
		272: {{44, 236}, {255, 112}},
		284: {{54, 247}, {253, 92}},
		300: {{2, 163}, {211, 19}},
	}
	for y, e := range want {
		row := dst[y*w : (y+1)*w]
		lo := slices.IndexFunc(row, func(v byte) bool { return v != 0 })
		hi := len(row) - 1
		for row[hi] == 0 {
			hi--
		}
		got := [2][2]byte{{row[lo], row[lo+1]}, {row[hi-1], row[hi]}}
		if got != e {
			t.Errorf("row %d: edges %v, want %v", y, got, e)
		}
	}

	// Moved by the canvas origin of the buffer, the same.
	other := make([]byte, w*h)
	p.ScaleTranslate(1, 1, -7, -150)
	f.FillTiles(&p, NonZero, other[150*w:], w-7, h-150, w, 7, 150)
	for y := 150; y < h; y++ {
		if !slices.Equal(other[y*w:y*w+w-7], dst[y*w+7:(y+1)*w]) {
			t.Fatalf("row %d differs when the buffer starts at (7, 150)", y)
		}
	}
}

// The bottom side's clip of a 110×60 dotted ellipse at (234, 394), whose
// left corner Chrome's tile at x = 0 cuts at 256: Skia makes the polygon
// a region within that tile's clip, and its slanted edge, cut there,
// leaves out the pixel at (249, 438), which the whole polygon holds.
func TestFillMaskedAliased(t *testing.T) {
	var p Path
	p.MoveTo(344, 454)
	p.LineTo(321.89041, 431.89041)
	p.LineTo(256.109589, 431.89041)
	p.LineTo(234, 454)
	p.Close()
	const x0, y0, w, h = 233, 393, 112, 62
	mask := make([]byte, w*h)
	for i := range mask {
		mask[i] = 255
	}
	var f Filler
	dst := make([]byte, w*h)
	f.FillMaskedAliased(&p, NonZero, dst, w, h, w, x0, y0, mask, w)
	whole := make([]byte, w*h)
	p.ScaleTranslate(1, 1, -x0, -y0)
	f.FillAliased(&p, NonZero, whole, w, h, w)
	at := (438-y0)*w + 249 - x0
	if dst[at] != 0 || whole[at] != 255 {
		t.Errorf("pixel (249, 438) is %d in the tiles and %d whole, want 0 and 255", dst[at], whole[at])
	}
}

// A layer's tiles start from its corner, and the last one runs to its
// end, as cc's TilingData makes them.
func TestGrid(t *testing.T) {
	var page Grid
	for _, c := range []struct{ v, o int }{{0, 0}, {254, 0}, {255, 254}, {508, 254}, {509, 508}} {
		if got := page.TileOrigin(0, c.v); got != c.o {
			t.Errorf("page pixel %d: tile from %d, want %d", c.v, got, c.o)
		}
	}
	// 128 wide in 128 pixel tiles: one tile, its last pixel in it.
	g := Grid{X: 30, Y: 20, W: 128, H: 60, TW: 128, TH: 64}
	if !g.OneTile(30, 20, 128, 60) {
		t.Error("a layer as big as its tile is cut")
	}
	if got := g.TileCoreEnd(0, 157); got < 158 {
		t.Errorf("the layer's last tile ends at %d", got)
	}
	// 600 wide in 256 pixel tiles from 100: cut at 100+254 and 100+508.
	g = Grid{X: 100, W: 600}
	for _, c := range []struct{ v, o int }{{100, 100}, {354, 100}, {355, 354}, {609, 608}, {699, 608}} {
		if got := g.TileOrigin(0, c.v); got != c.o {
			t.Errorf("layer pixel %d: tile from %d, want %d", c.v, got, c.o)
		}
	}
	if !g.TileCut(0, 350, 360) || g.TileCut(0, 120, 350) {
		t.Error("cuts not where the layer's tiles meet")
	}

	// A path filled in a layer's tiles is filled as at the page's corner.
	tri := func(x, y float32) *Path {
		var p Path
		p.MoveTo(x+3, y)
		p.LineTo(x+40, y+5)
		p.LineTo(x+30, y+50)
		p.Close()
		return &p
	}
	const w, h = 48, 56
	at0, at := make([]byte, w*h), make([]byte, w*h)
	var f Filler
	f.FillDevice(tri(0, 0), NonZero, at0, w, h, w, 0, 0)
	f.Grid = Grid{X: 230, Y: 240, W: w, H: h, TW: 64, TH: 64}
	f.FillDevice(tri(230, 240), NonZero, at, w, h, w, 230, 240)
	if !slices.Equal(at, at0) {
		t.Error("a path in a layer across the page's tiles fills differently from one at its corner")
	}
}
