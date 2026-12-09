package scan

import (
	"math"
	"testing"
)

func contourLengths(p *Path, forceClosed bool) []float32 {
	var m ContourMeasure
	m.Reset(p, forceClosed, 1)
	var out []float32
	for m.Next() {
		out = append(out, m.Length())
	}
	return out
}

func circle(cx, cy, r float32) *Path {
	var p Path
	w := float32(root2Over2)
	p.MoveTo(cx+r, cy)
	p.ConicTo(cx+r, cy+r, cx, cy+r, w)
	p.ConicTo(cx-r, cy+r, cx-r, cy, w)
	p.ConicTo(cx-r, cy-r, cx, cy-r, w)
	p.ConicTo(cx+r, cy-r, cx+r, cy, w)
	p.Close()
	return &p
}

func TestContourMeasureLengths(t *testing.T) {
	var line Path
	line.MoveTo(0, 0)
	line.LineTo(30, 40)
	if got := contourLengths(&line, false); len(got) != 1 || got[0] != 50 {
		t.Errorf("line: %v", got)
	}

	var poly Path
	poly.MoveTo(0, 0)
	poly.LineTo(3, 4)
	poly.LineTo(3, 10)
	poly.LineTo(3, 10)
	poly.MoveTo(100, 100)
	poly.MoveTo(0, 0)
	poly.LineTo(0, 7)
	if got := contourLengths(&poly, false); len(got) != 2 || got[0] != 11 || got[1] != 7 {
		t.Errorf("polyline: %v", got)
	}
	if got := contourLengths(&poly, true); len(got) != 2 || got[0] != 11+float32(math.Sqrt(109)) || got[1] != 14 {
		t.Errorf("forced closed polyline: %v", got)
	}

	// Chords within Skia's 0.5 tolerance fall short of a circle by at most
	// about pi/3, whatever its radius.
	for _, r := range []float32{10, 100, 1000} {
		got := contourLengths(circle(0, 0, r), false)
		want := 2 * math.Pi * float64(r)
		if len(got) != 1 || float64(got[0]) > want || want-float64(got[0]) > math.Pi/3 {
			t.Errorf("circle r=%g: %v, want about %g", r, got, want)
		}
	}
}

func TestContourMeasureCubicSegment(t *testing.T) {
	var p Path
	p.MoveTo(0, 0)
	p.CubicTo(0, 100, 100, 100, 100, 0)
	var m ContourMeasure
	m.Reset(&p, false, 1)
	if !m.Next() || m.IsClosed() {
		t.Fatal("no open contour")
	}
	half := m.Length() / 2
	var dst Path
	if !m.Segment(0, half, &dst, true) {
		t.Fatal("no segment")
	}
	if len(dst.Verbs) != 2 || dst.Verbs[0] != Move || dst.Verbs[1] != Cubic || dst.Points[0] != (Point{}) {
		t.Fatalf("segment %s", describe(&dst))
	}
	pos, tan, ok := m.PosTan(half)
	end := dst.Points[3]
	if !ok || abs(pos.X-end.X) > 1e-3 || abs(pos.Y-end.Y) > 1e-3 || abs(pos.X-50) > 1e-2 || abs(tan.X-1) > 1e-3 {
		t.Errorf("segment ends at %v, middle at %v tangent %v", end, pos, tan)
	}

	dst.Reset()
	m.Segment(half, m.Length(), &dst, true)
	if len(dst.Verbs) != 2 || dst.Verbs[1] != Cubic || dst.Points[3] != (Point{100, 0}) {
		t.Errorf("second half %s", describe(&dst))
	}
}

func dash(src *Path, intervals []float32, phase, width float32, c Cap, cull *Rect) (string, bool, bool) {
	var d Dasher
	var dst Path
	dashed, fill := d.Dash(&dst, src, intervals, phase, width, 4, c, MiterJoin, cull, 1)
	return describe(&dst), dashed, fill
}

func TestCalcDashParameters(t *testing.T) {
	for _, tc := range []struct {
		phase     float32
		length    float32
		index     int
		adjPhase  float32
		intervals []float32
	}{
		{0, 10, 0, 0, []float32{10, 5}},
		{3, 7, 0, 3, []float32{10, 5}},
		{12, 3, 1, 12, []float32{10, 5}},
		{-3, 3, 1, 12, []float32{10, 5}},
		{-18, 3, 1, 12, []float32{10, 5}},
		{40, 10, 0, 0, []float32{10, 5, 0, 5}},
		{10, 0, 1, 10, []float32{10, 0, 0, 5}},
	} {
		l, i, il, ph := calcDashParameters(tc.phase, tc.intervals)
		if l != tc.length || i != tc.index || ph != tc.adjPhase {
			t.Errorf("phase %g %v: %g %d %g %g", tc.phase, tc.intervals, l, i, il, ph)
		}
	}
}

func TestDashLine(t *testing.T) {
	var p Path
	p.MoveTo(0, 10)
	p.LineTo(100, 10)
	got, dashed, fill := dash(&p, []float32{10, 5}, 3, 0, ButtCap, nil)
	want := "M 0,10 L 7,10 M 12,10 L 22,10 M 27.000002,10 L 37,10 M 42,10 L 52,10 M 57,10 L 67,10 M 72,10 L 82,10 M 87,10 L 97,10"
	if got != want || !dashed || fill {
		t.Errorf("hairline dashes\n got %s\nwant %s", got, want)
	}

	got, dashed, fill = dash(&p, []float32{10, 5}, -12, 2, ButtCap, nil)
	want = "M 0,9 L 7,9 L 7,11 L 0,11 M 12,9 L 22,9 L 22,11 L 12,11"
	if len(got) < len(want) || got[:len(want)] != want || !dashed || !fill {
		t.Errorf("butt line dashes\n got %s\nwant %s...", got, want)
	}

	cull := Rect{40, 0, 60, 20}
	got, _, _ = dash(&p, []float32{10, 5}, 3, 2, RoundCap, &cull)
	want = "M 30,10 L 37,10 M 42,10 L 52,10 M 57,10 L 67,10"
	if got != want {
		t.Errorf("culled dashes\n got %s\nwant %s", got, want)
	}

	if _, dashed, _ := dash(&p, []float32{10, -5}, 0, 1, ButtCap, nil); dashed {
		t.Error("negative interval dashed")
	}
	if _, dashed, _ := dash(&p, []float32{10, 5, 3}, 0, 1, ButtCap, nil); dashed {
		t.Error("odd interval count dashed")
	}
}

func TestDashClosedSquare(t *testing.T) {
	var p Path
	p.MoveTo(0, 0)
	p.LineTo(10, 0)
	p.LineTo(10, 10)
	p.LineTo(0, 10)
	p.Close()
	got, _, _ := dash(&p, []float32{6, 4}, 2, 1, ButtCap, nil)
	want := "M 8,0 L 10,0 L 10,4 M 10,8 L 10,10 L 6,10 M 2,10 L 0,10 L 0,6 M 0,2 L 0,0 L 4,0"
	if got != want {
		t.Errorf("wrapped dashes\n got %s\nwant %s", got, want)
	}

	got, _, _ = dash(&p, []float32{6, 4}, 0, 1, ButtCap, nil)
	want = "M 10,0 L 10,0 L 10,6 M 10,10 L 10,10 L 4,10 M 0,10 L 0,10 L 0,4 M 0,0 L 6,0"
	if got != want {
		t.Errorf("unjoined dashes\n got %s\nwant %s", got, want)
	}

	cull := Rect{-100, -100, 100, 100}
	got, _, _ = dash(&p, []float32{6, 4}, 2, 1, ButtCap, &cull)
	want = "M 0,0 L 4,0 M 8,0 L 10,0 L 10,4 M 10,8 L 10,10 L 6,10 M 2,10 L 0,10 L 0,6 M 0,2 L 0,0 M 0,0.0024414062 L 0,0 L 0.0024414062,0"
	if got != want {
		t.Errorf("culled rect dashes\n got %s\nwant %s", got, want)
	}
}

func TestDashZeroLength(t *testing.T) {
	var p Path
	p.MoveTo(0, 10)
	p.LineTo(30, 10)
	got, _, _ := dash(&p, []float32{0, 10}, 0, 4, RoundCap, nil)
	want := "M 0,10 L 0,10 M 10,10 L 10,10 M 20,10 L 20,10"
	if got != want {
		t.Errorf("zero-length dashes\n got %s\nwant %s", got, want)
	}

	var dot Path
	dot.MoveTo(5, 5)
	dot.LineTo(5, 5)
	got, dashed, _ := dash(&dot, []float32{2, 2}, 0, 4, RoundCap, nil)
	want = "M 5,5 L 5.0012207,5"
	if got != want || !dashed {
		t.Errorf("zero-length line\n got %s\nwant %s", got, want)
	}
}

func TestDashCurves(t *testing.T) {
	var d Dasher
	var dst Path
	if dashed, _ := d.Dash(&dst, circle(50, 50, 40), []float32{5, 3}, 0, 2, 4, ButtCap, MiterJoin, nil, 1); !dashed {
		t.Fatal("circle not dashed")
	}
	var m ContourMeasure
	m.Reset(&dst, false, 1)
	n := 0
	var total float32
	for m.Next() {
		n++
		total += m.Length()
	}
	want := 2 * math.Pi * 40 * 5 / 8
	if n < 31 || n > 32 || math.Abs(float64(total)-want) > 2 {
		t.Errorf("circle: %d dashes of total length %g, want about %g", n, total, want)
	}

	if dashed, _ := d.Dash(&dst, circle(0, 0, 1e6), []float32{1e-3, 1e-3}, 0, 1, 4, ButtCap, MiterJoin, nil, 1); dashed || len(dst.Verbs) != 0 {
		t.Error("too many dashes made")
	}
}

func TestDashAllocs(t *testing.T) {
	var d Dasher
	var dst Path
	src := circle(50, 50, 40)
	var sq Path
	sq.MoveTo(0, 0)
	sq.LineTo(10, 0)
	sq.LineTo(10, 10)
	sq.LineTo(0, 10)
	sq.Close()
	cull := Rect{-5, -5, 200, 200}
	run := func() {
		d.Dash(&dst, src, []float32{5, 3}, 1, 2, 4, RoundCap, RoundJoin, nil, 2)
		d.Dash(&dst, &sq, []float32{6, 4}, 2, 2, 4, ButtCap, MiterJoin, &cull, 1)
	}
	run()
	if allocs := testing.AllocsPerRun(10, run); allocs != 0 {
		t.Errorf("%g allocations per dash", allocs)
	}
}
