package scan

import (
	"slices"
	"testing"
)

// A circle of radius 4 as four conics: each is within a quarter pixel of
// a single quad, so Chrome fills it as four quads. Its top left quarter,
// as Chrome covers it.
func TestSmallCircle(t *testing.T) {
	const k = root2Over2
	var p Path
	p.MoveTo(12, 8)
	p.ConicTo(12, 12, 8, 12, k)
	p.ConicTo(4, 12, 4, 8, k)
	p.ConicTo(4, 4, 8, 4, k)
	p.ConicTo(12, 4, 12, 8, k)
	p.Close()
	dst := make([]byte, 16*16)
	var f Filler
	f.Fill(&p, NonZero, dst, 16, 16, 16)
	want := [][]byte{
		{0, 0, 76, 196, 239, 239},
		{0, 80, 255, 255, 255, 255},
		{0, 199, 255, 255, 255, 255},
		{0, 240, 255, 255, 255, 255},
	}
	for i, w := range want {
		y := 4 + i
		if got := dst[y*16+3 : y*16+9]; !slices.Equal(got, w) {
			t.Errorf("row %d: %v, want %v", y, got, w)
		}
	}
}
