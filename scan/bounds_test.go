package scan

import "testing"

func TestTightBounds(t *testing.T) {
	var p Path
	p.MoveTo(0, 0)
	p.CubicTo(0, 100, 100, 100, 100, 0)
	p.MoveTo(10, -20)
	p.QuadTo(20, -40, 30, -20)
	x0, y0, x1, y1, ok := p.TightBounds()
	if !ok || x0 != 0 || y0 != -30 || x1 != 100 || y1 != 75 {
		t.Fatalf("got %v %v %v %v %v", x0, y0, x1, y1, ok)
	}
	var e Path
	if _, _, _, _, ok := e.TightBounds(); ok {
		t.Fatal("empty path has bounds")
	}
}
