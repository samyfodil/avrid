package scan

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// describe prints a path as M/L/Q/K/C/Z commands with their points, a
// conic's weight after its points.
func describe(p *Path) string {
	var b strings.Builder
	pi, wi := 0, 0
	for _, v := range p.Verbs {
		b.WriteByte("MLQCZK"[v])
		for i := 0; i < ptsInVerb(v); i++ {
			fmt.Fprintf(&b, " %g,%g", p.Points[pi].X, p.Points[pi].Y)
			pi++
		}
		if v == Conic {
			fmt.Fprintf(&b, " w%g", p.Weights[wi])
			wi++
		}
		b.WriteByte(' ')
	}
	return strings.TrimSpace(b.String())
}

func stroke(src *Path, width, miter float32, c Cap, j Join) string {
	var s Stroker
	var dst Path
	s.Stroke(&dst, src, width, miter, c, j, 1)
	return describe(&dst)
}

func TestStrokeLineCaps(t *testing.T) {
	var p Path
	p.MoveTo(10, 20)
	p.LineTo(50, 20)
	for _, c := range []struct {
		cap  Cap
		want string
	}{
		{ButtCap, "M 10,15 L 50,15 L 50,25 L 10,25 L 10,15 Z"},
		{SquareCap, "M 10,15 L 55,15 L 55,25 L 5,25 L 5,15 Z"},
		{RoundCap, "M 10,15 L 50,15 K 55,15 55,20 w0.70710677 K 55,25 50,25 w0.70710677 L 10,25 " +
			"K 5,25 5,20 w0.70710677 K 5,15 10,15 w0.70710677 Z"},
	} {
		if got := stroke(&p, 10, 4, c.cap, MiterJoin); got != c.want {
			t.Errorf("cap %d:\n got %s\nwant %s", c.cap, got, c.want)
		}
	}
}

func TestStrokeJoins(t *testing.T) {
	var p Path
	p.MoveTo(10, 10)
	p.LineTo(50, 10)
	p.LineTo(50, 50)
	const tail = "L 55,50 L 45,50 L 45,10 L 50,10 L 50,15 L 10,15 L 10,5 Z"
	for _, c := range []struct {
		join  Join
		miter float32
		want  string
	}{
		{MiterJoin, 4, "M 10,5 L 55,5 " + tail},
		{MiterJoin, 1.4, "M 10,5 L 50,5 L 55,10 " + tail},
		{BevelJoin, 4, "M 10,5 L 50,5 L 55,10 " + tail},
		{RoundJoin, 4, "M 10,5 L 50,5 K 55,5 55,10 w0.70710677 " + tail},
	} {
		if got := stroke(&p, 10, c.miter, ButtCap, c.join); got != c.want {
			t.Errorf("join %d miter %g:\n got %s\nwant %s", c.join, c.miter, got, c.want)
		}
	}
}

func TestStrokeClosedSquare(t *testing.T) {
	var p Path
	p.MoveTo(10, 10)
	p.LineTo(50, 10)
	p.LineTo(50, 50)
	p.LineTo(10, 50)
	p.Close()
	const hole = "M 15,15 L 15,45 L 45,45 L 45,15 Z"
	if got, want := stroke(&p, 10, 4, ButtCap, MiterJoin), "M 5,5 L 55,5 L 55,55 L 5,55 Z "+hole; got != want {
		t.Errorf("miter:\n got %s\nwant %s", got, want)
	}
	want := "M 10,5 L 50,5 L 55,10 L 55,50 L 50,55 L 10,55 L 5,50 L 5,10 Z " + hole
	if got := stroke(&p, 10, 4, ButtCap, BevelJoin); got != want {
		t.Errorf("bevel:\n got %s\nwant %s", got, want)
	}

	var f Filler
	var dst Path
	var s Stroker
	s.Stroke(&dst, &p, 10, 4, ButtCap, MiterJoin, 1)
	mask := make([]byte, 60*60)
	f.Fill(&dst, NonZero, mask, 60, 60, 60)
	for _, c := range []struct{ x, y, want int }{{30, 30, 0}, {7, 30, 255}, {30, 52, 255}, {2, 30, 0}, {16, 30, 0}} {
		if got := int(mask[c.y*60+c.x]); got != c.want {
			t.Errorf("square ring coverage at %d,%d = %d, want %d", c.x, c.y, got, c.want)
		}
	}
}

// TestStrokeClosedPolygon strokes a closed contour that is not a
// rectangle, which goes through the joins rather than strokeRect.
func TestStrokeClosedPolygon(t *testing.T) {
	var p Path
	p.MoveTo(10, 10)
	p.LineTo(50, 10)
	p.LineTo(50, 50)
	p.Close()
	got := stroke(&p, 2, 4, ButtCap, BevelJoin)
	if !strings.HasPrefix(got, "M 10,9 L 50,9 L 51,10 L 51,50 ") || strings.Count(got, "Z") != 2 {
		t.Errorf("closed triangle outline %s", got)
	}
}

func TestStrokeConicCircle(t *testing.T) {
	var p Path
	const cx, cy, r = 50, 50, 20
	p.MoveTo(cx+r, cy)
	p.ConicTo(cx+r, cy+r, cx, cy+r, root2Over2)
	p.ConicTo(cx-r, cy+r, cx-r, cy, root2Over2)
	p.ConicTo(cx-r, cy-r, cx, cy-r, root2Over2)
	p.ConicTo(cx+r, cy-r, cx+r, cy, root2Over2)
	p.Close()
	var s Stroker
	var dst Path
	s.Stroke(&dst, &p, 4, 4, ButtCap, RoundJoin, 1)
	if strings.Count(describe(&dst), "Z") != 2 {
		t.Fatalf("circle outline should be two closed contours: %s", describe(&dst))
	}
	pi := 0
	for _, v := range dst.Verbs {
		n := ptsInVerb(v)
		if n > 0 {
			q := dst.Points[pi+n-1]
			d := math.Hypot(float64(q.X-cx), float64(q.Y-cy))
			if math.Abs(d-22) > 0.01 && math.Abs(d-18) > 0.01 {
				t.Errorf("on-curve point %v is %g from the center", q, d)
			}
		}
		pi += n
	}
	var f Filler
	mask := make([]byte, 100*100)
	f.Fill(&dst, NonZero, mask, 100, 100, 100)
	for _, c := range []struct{ x, y, want int }{{50, 50, 0}, {70, 50, 255}, {50, 29, 255}, {40, 40, 0}, {50, 25, 0}} {
		if got := int(mask[c.y*100+c.x]); got != c.want {
			t.Errorf("ring coverage at %d,%d = %d, want %d", c.x, c.y, got, c.want)
		}
	}
}

func TestStrokeDiagonalSquareCap(t *testing.T) {
	var p Path
	p.MoveTo(10, 10)
	p.LineTo(110, 90)
	var s Stroker
	var dst Path
	s.Stroke(&dst, &p, 10, 4, SquareCap, MiterJoin, 1)

	a, b := Point{10, 10}, Point{110, 90}
	dmag := math.Sqrt(100*100 + 80*80)
	u := Point{float32(100 / dmag), float32(80 / dmag)}
	n := Point{mul(u.Y, 5), mul(-u.X, 5)}
	pp := Point{mul(u.X, 5), mul(u.Y, 5)}
	want := Path{
		Verbs:  []Verb{Move, Line, Line, Line, Line, Close},
		Points: []Point{add(a, n), add(add(b, n), pp), add(sub(b, n), pp), sub(sub(a, n), pp), sub(add(a, n), pp)},
	}
	if got, w := describe(&dst), describe(&want); got != w {
		t.Fatalf("outline\n got %s\nwant %s", got, w)
	}

	var f Filler
	mask := make([]byte, 120*100)
	f.Fill(&dst, NonZero, mask, 120, 100, 120)
	for _, c := range []struct{ x, want int }{{39, 255 - 234}, {40, 255 - 56}, {55, 255 - 19}, {56, 255 - 194}} {
		if got := int(mask[40*120+c.x]); got != c.want {
			t.Errorf("coverage at %d,40 = %d, want %d", c.x, got, c.want)
		}
	}
}

func TestStrokeZeroLength(t *testing.T) {
	var p Path
	p.MoveTo(20, 20)
	p.LineTo(20, 20)
	if got := stroke(&p, 4, 4, ButtCap, MiterJoin); got != "" {
		t.Errorf("butt zero-length line: %s", got)
	}
	if got, want := stroke(&p, 4, 4, SquareCap, MiterJoin), "M 22,20 L 22,22 L 18,22 L 18,18 L 22,18 Z"; got != want {
		t.Errorf("square zero-length line:\n got %s\nwant %s", got, want)
	}
	p.Reset()
	p.MoveTo(20, 20)
	p.Close()
	if got := stroke(&p, 4, 4, RoundCap, MiterJoin); strings.Count(got, "K") != 4 {
		t.Errorf("round cap on move-close should be a dot: %s", got)
	}
}

func TestStrokeCurves(t *testing.T) {
	var s Stroker
	var dst Path
	var f Filler
	mask := make([]byte, 100*100)
	var p Path
	p.MoveTo(10, 50)
	p.QuadTo(50, 0, 90, 50)
	p.MoveTo(10, 80)
	p.CubicTo(40, 40, 60, 120, 90, 80)
	p.MoveTo(10, 95)
	p.CubicTo(90, 60, 10, 60, 90, 95)
	s.Stroke(&dst, &p, 3, 4, RoundCap, RoundJoin, 1)
	f.Fill(&dst, NonZero, mask, 100, 100, 100)
	for _, c := range []struct{ x, y, want int }{{50, 25, 255}, {50, 40, 0}, {50, 80, 255}, {50, 60, 0}} {
		if got := int(mask[c.y*100+c.x]); got != c.want {
			t.Errorf("curve coverage at %d,%d = %d, want %d", c.x, c.y, got, c.want)
		}
	}
	allocs := testing.AllocsPerRun(10, func() {
		s.Stroke(&dst, &p, 3, 4, RoundCap, RoundJoin, 1)
	})
	if allocs != 0 {
		t.Errorf("reused Stroker allocates %g times", allocs)
	}
}

func FuzzStroke(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 1, 40, 0, 0, 0, 30, 0, 0, 0}, uint8(4), uint8(0))
	f.Add([]byte("some longer seed with \xff\x7f\x80 bytes in it, 0123456789abcdef"), uint8(1), uint8(7))
	var s Stroker
	var fl Filler
	var dst Path
	mask := make([]byte, 64*64)
	f.Fuzz(func(t *testing.T, data []byte, width, style uint8) {
		var p Path
		for len(data) >= 9 {
			v := Verb(data[0] % 6)
			x := float32(int8(data[1])) + float32(data[2])/256
			y := float32(int8(data[5])) + float32(data[6])/256
			if data[0]&0x80 != 0 {
				x = math.Float32frombits(uint32(data[1]) | uint32(data[2])<<8 | uint32(data[3])<<16 | uint32(data[4])<<24)
			}
			data = data[9:]
			p.Verbs = append(p.Verbs, v)
			for i := 0; i < ptsInVerb(v); i++ {
				p.Points = append(p.Points, Point{x + float32(i*7), y - float32(i*3)})
			}
			if v == Conic {
				p.Weights = append(p.Weights, float32(data0(data))/64)
			}
		}
		s.Stroke(&dst, &p, float32(width)/4, 1+float32(style>>4), Cap(style%3), Join(style/3%3), 1)
		fl.Fill(&dst, NonZero, mask, 64, 64, 64)
	})
}

func data0(b []byte) byte {
	if len(b) == 0 {
		return 0
	}
	return b[0]
}

// TestStrokeAndFill checks the three shapes SkStroke's stroke-and-fill
// takes: a rectangle is its outset alone, a convex polygon its outer
// contour alone, and anything else the stroke followed by the path, made
// clockwise.
func TestStrokeAndFill(t *testing.T) {
	saf := func(p *Path) string {
		var s Stroker
		var dst Path
		s.StrokeAndFill(&dst, p, 4, 4, ButtCap, MiterJoin, 1)
		return describe(&dst)
	}
	var rect Path
	rect.MoveTo(10, 10)
	rect.LineTo(50, 10)
	rect.LineTo(50, 50)
	rect.LineTo(10, 50)
	rect.Close()
	if got, want := saf(&rect), "M 8,8 L 52,8 L 52,52 L 8,52 Z"; got != want {
		t.Errorf("rectangle:\n got %s\nwant %s", got, want)
	}

	var tri Path
	tri.MoveTo(10, 10)
	tri.LineTo(50, 10)
	tri.LineTo(10, 50)
	tri.Close()
	got := saf(&tri)
	if strings.Count(got, "M") != 1 || !strings.HasSuffix(got, "Z") {
		t.Errorf("convex polygon: want its outer contour alone, got %s", got)
	}

	var cw, ccw Path
	cw.MoveTo(10, 10)
	cw.QuadTo(30, 0, 50, 10)
	cw.LineTo(30, 50)
	cw.Close()
	ccw.MoveTo(10, 10)
	ccw.LineTo(30, 50)
	ccw.QuadTo(30, 0, 50, 10)
	ccw.Close()
	for _, c := range []struct {
		name string
		p    *Path
		fill string
	}{
		{"clockwise", &cw, "M 10,10 Q 30,0 50,10 L 30,50 Z"},
		{"counterclockwise", &ccw, "M 50,10 Q 30,0 30,50 L 10,10 Z"},
	} {
		want := stroke(c.p, 4, 4, ButtCap, MiterJoin) + " " + c.fill
		if got := saf(c.p); got != want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, want)
		}
	}
}
